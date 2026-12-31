import { useMemo, useState } from "react";
import { sourceLabel } from "../lib/format";
import { comparison, languageProfile, type Profile } from "../lib/language";
import { useTheme } from "../lib/theme";
import type { Topics } from "../lib/topics";
import { memberKey, type Identity } from "../lib/type-stats";
import { chartTokens, chartTooltip, cssRGB, EChart, type ChartOption } from "./echart";
import { Button, EmptyState, Panel, Select } from "./ui";

const number = new Intl.NumberFormat("zh-CN", { maximumFractionDigits: 2 });
const fmt = (n: number) => n > 0 && n < 0.01 ? "<0.01" : number.format(n);
const columns = "grid min-w-0 grid-cols-[repeat(auto-fit,minmax(min(100%,360px),1fr))] gap-4";
const tones = ["bg-accent", "bg-success"];
const name = (m: Identity) => m.name || m.sender;
const identity = (m: Identity) => [sourceLabel(m.source), m.account, m.sender].filter(Boolean).join(" · ");

export function LanguageView({ data }: { data: Topics }) {
  const choices = useMemo(() => data.members.map((m, i) => ({ ...m, i, key: memberKey(m) }))
    .sort((a, b) => Number(b.self) - Number(a.self) || b.messages - a.messages || a.key.localeCompare(b.key)), [data]);
  const [pair, setPair] = useState(choices.length >= 2);
  const [first, setFirst] = useState(choices[0]?.key);
  const [second, setSecond] = useState(choices[1]?.key);
  const a = choices.find((m) => m.key === first) ?? choices[0];
  const b = choices.find((m) => m.key === second && m !== a) ?? choices.find((m) => m !== a);
  const profiles = useMemo(() => {
    if (!a) return [];
    const result = [languageProfile(data, a.i)];
    if (pair && b) result.push(languageProfile(data, b.i));
    return result;
  }, [a, b, pair, data]);
  if (!a) return (
    <div className="py-16">
      <EmptyState title={data.messages ? "没有可识别的发言成员" : "当前范围没有可分析的文本"}
        desc="请调整日期或会话。没有可靠成员标识的文本不用于个人统计。" />
    </div>
  );

  const unknown = data.messages - choices.reduce((sum, m) => sum + m.messages, 0);
  const comparing = profiles.length === 2;
  return (
    <div className="grid min-w-0 grid-cols-1 gap-4">
      <Panel className="min-w-0 p-4 sm:p-6">
        <div className="mb-4 flex flex-wrap items-center justify-between gap-2">
          <h3 className="text-subhead">语言偏好</h3>
          <div className="flex gap-1">
            <Button size="sm" variant={!comparing ? "primary" : "ghost"} aria-pressed={!comparing}
              onClick={() => setPair(false)}>单人</Button>
            <Button size="sm" variant={comparing ? "primary" : "ghost"} aria-pressed={comparing}
              disabled={!b} onClick={() => setPair(true)}>双人对比</Button>
          </div>
        </div>
        <div className={columns}>
          {profiles.map((p, i) => (
            <div key={memberKey(p)} className="min-w-0">
              <label className="flex items-center gap-2">
                <span className={"size-3 shrink-0 rounded-full " + tones[i]} />
                <Select aria-label={i ? "对比成员" : "分析成员"} className="min-w-0" value={memberKey(p)}
                  onValueChange={nextValue => {
                    const key = nextValue;
                    if (i) setSecond(key);
                    else {
                      if (key === b?.key) setSecond(a.key);
                      setFirst(key);
                    }
                  }}>
                  {choices.map((m) => (
                    <option key={m.key} value={m.key} disabled={i === 1 && m.key === a.key}>
                      {name(m)} · {identity(m)} · {fmt(m.messages)} 条
                    </option>
                  ))}
                </Select>
              </label>
              <div className="mt-3 rounded-lg border border-line bg-inset p-4">
                <div className="flex flex-wrap items-center justify-between gap-2 text-small">
                  <span>词汇多样性 · TTR</span>
                  {p.sparse && <span className="text-warning">样本不足，仅供参考</span>}
                </div>
                <div className="mt-2 text-2xl font-semibold tnum">
                  {p.diversity === null ? "—" : fmt(p.diversity * 100) + "%"}
                </div>
                <div className="mt-2 h-2 overflow-hidden rounded-full bg-line">
                  <div className={"h-full rounded-full " + tones[i]} style={{ width: (p.diversity ?? 0) * 100 + "%" }} />
                </div>
                <p className="mt-2 text-small text-secondary tnum">
                  {fmt(p.unique)} 个不同词项 / {fmt(p.tokens)} 总词次 · {fmt(p.messages)} 条文本
                </p>
              </div>
            </div>
          ))}
        </div>
        <p className="mt-3 text-small text-secondary">
          样本长度会影响 TTR。少于 10 条文本或 50 词次时标记样本不足。仅描述当前范围的表达频率，不推断人格或情感。
        </p>
        {!b && <p className="mt-2 text-small text-secondary">当前范围只有一位可识别成员，暂不能双人对比。</p>}
        <details className="mt-3 text-small leading-relaxed text-secondary">
          <summary className="cursor-pointer text-accent-hover">统计口径</summary>
          <p className="mt-2">仅统计话题页能提取词项的文本。按平台、账号和发送者区分成员，排除 {fmt(unknown)} 条身份不明的文本。默认优先本人，再按文本条数排序。</p>
          <p>词汇多样性为不同词项数除以全部词次，计入停用词，独立于话题页的显示筛选。中文按内置小词表匹配，未知连续汉字拆为相邻双字片段，单字单独保留。词性只作词表提示，不做语境消歧。</p>
          <p>按标点或换行分句，去除首尾空白。语气词仅匹配句末的“吗呢吧啊呀啦嘛哦哇哟诶呗哎噢喽哩耶”，不判断说话意图。标点按字符逐个计数，连续标点分别计入。</p>
        </details>
      </Panel>
      <Panel className="min-w-0 p-4 sm:p-6">
        <h3 className="text-subhead">常用短语与口头禅</h3>
        <p className="mb-4 mt-1 text-small text-secondary">
          保留含文字的 2–12 字完整短句，至少出现于两条不同消息。每人展示前 10 项，同条重复只计一次。
        </p>
        <div className={columns}>
          {profiles.map((p, i) => (
            <div key={memberKey(p)} className="min-w-0">
              <MemberLabel profile={p} index={i} />
              {!p.phrases.length ? <p className="mt-3 text-small text-secondary">没有达到重复条件的短句</p> : (
                <ol className="mt-2 divide-y divide-line">
                  {p.phrases.map((item) => {
                    const shared = profiles[1 - i]?.phrases.some((other) => other.phrase === item.phrase);
                    return (
                      <li key={item.phrase} className="flex items-center gap-2 py-2 text-small">
                        <span className="min-w-0 break-all font-medium">{item.phrase}</span>
                        {shared && <span className="shrink-0 rounded bg-accent/10 px-1.5 text-accent-hover">双方前十</span>}
                        <span className="ml-auto shrink-0 text-secondary tnum">
                          {fmt(item.messages)} 条 · {fmt(100 * item.messages / p.messages)}%
                        </span>
                      </li>
                    );
                  })}
                </ol>
              )}
            </div>
          ))}
        </div>
      </Panel>
      <div className={columns}>
        <Panel className="min-w-0 p-4 sm:p-6">
          <h3 className="text-subhead">词性分布</h3>
          <p className="mt-1 text-small text-secondary">占本人总词次的比例，未标注项保留在分母内。</p>
          <Compare profiles={profiles} metric="pos" />
        </Panel>
        <Panel className="min-w-0 p-4 sm:p-6">
          <h3 className="text-subhead">句末语气词</h3>
          <p className="mt-1 text-small text-secondary">每百条文本出现次数，一条文本可含多个句子。</p>
          <Compare profiles={profiles} metric="particles" />
        </Panel>
      </div>
      <Panel className="min-w-0 p-4 sm:p-6">
        <h3 className="text-subhead">标点使用频率</h3>
        <p className="mt-1 text-small text-secondary">圆环显示各类标点的构成，下方按每百条文本比较出现次数。</p>
        <div className={columns}>
          {profiles.map((p, i) => <Marks key={memberKey(p)} profile={p} index={i} />)}
        </div>
        <Compare profiles={profiles} metric="punctuation" />
      </Panel>
    </div>
  );
}

function MemberLabel({ profile, index }: { profile: Profile; index: number }) {
  const title = name(profile) + " · " + identity(profile);
  return (
    <div className="flex min-w-0 items-center gap-2 text-small" title={title}>
      <span className={"size-2.5 shrink-0 rounded-full " + tones[index]} />
      <span className="truncate">{title}</span>
    </div>
  );
}

function Compare({ profiles, metric }: { profiles: Profile[]; metric: "pos" | "particles" | "punctuation" }) {
  const rows = comparison(profiles, metric);
  if (!rows.length) return <p className="py-8 text-center text-small text-secondary">
    {metric === "particles" ? "未匹配到句末语气词" : "没有标点记录"}
  </p>;
  const percent = metric === "pos";
  const scale = percent ? 100 : Math.max(1, ...rows.map((r) => r.max));
  return (
    <div className="mt-4">
      <div className="mb-4 flex flex-wrap gap-x-4 gap-y-1">
        {profiles.map((p, i) => <MemberLabel key={memberKey(p)} profile={p} index={i} />)}
      </div>
      <dl className="grid gap-3">
        {rows.map((row) => (
          <div key={row.label} className="grid grid-cols-[5rem_minmax(0,1fr)] items-center gap-1 text-small">
            <dt>{row.label}</dt>
            <dd className="grid gap-1">
              {row.values.map(({ count, rate }, i) => (
                <div key={i} className="flex items-center gap-2" aria-label={name(profiles[i]) + " " + row.label}>
                  <div className="h-2 min-w-0 flex-1 overflow-hidden rounded-full bg-line">
                    <div className={"h-full rounded-full " + tones[i]} style={{ width: 100 * rate / scale + "%" }} />
                  </div>
                  <span className="w-32 shrink-0 text-right tnum">
                    {fmt(rate)}{percent ? "%" : ""} <span className="text-secondary">({fmt(count)} 次)</span>
                  </span>
                </div>
              ))}
            </dd>
          </div>
        ))}
      </dl>
    </div>
  );
}

const markColors: Record<string, string> = {
  "逗号与顿号": "#6384ef", "句号": "#16ad97", "问号": "#e79b26", "感叹号": "#e9698c",
  "省略号": "#9476df", "波浪号": "#35a7d5", "其他标点": "#8994a6",
};

function Marks({ profile, index }: { profile: Profile; index: number }) {
  const { resolved } = useTheme();
  const { option, slices } = useMemo(() => {
    const slices = Object.entries(profile.punctuation).sort((a, b) => b[1] - a[1])
      .map(([name, value]) => ({ name, value, itemStyle: { color: markColors[name] } }));
    const option: ChartOption = {
      animation: false,
      tooltip: {
        ...chartTooltip(chartTokens()), trigger: "item", confine: true,
        valueFormatter: (n: number) => fmt(n) + " 次 · " + fmt(100 * n / profile.marks) + "%",
      },
      series: [{
        type: "pie", radius: ["61%", "89%"], data: slices, label: { show: false },
        itemStyle: { borderWidth: 2, borderColor: cssRGB("--bg-panel") },
      }],
    };
    return { option, slices };
  }, [profile, resolved]);
  return (
    <div className="mt-4 min-w-0 rounded-lg border border-line p-3">
      <MemberLabel profile={profile} index={index} />
      {profile.marks ? (
        <div className="mt-2 grid grid-cols-[repeat(auto-fit,minmax(min(100%,150px),1fr))] items-center gap-2">
          <div className="relative min-w-0">
            <EChart className="h-44 overflow-hidden" option={option} />
            <div className="pointer-events-none absolute inset-0 flex flex-col items-center justify-center">
              <strong className="text-subhead tnum">{fmt(profile.marks)}</strong>
              <span className="text-small text-secondary">个标点</span>
            </div>
          </div>
          <ul className="grid gap-2 text-small">
            {slices.map((s) => (
              <li key={s.name} className="flex items-center gap-2">
                <span className="size-2.5 rounded-full" style={{ background: s.itemStyle.color }} />
                {s.name}<span className="ml-auto tnum">{fmt(100 * s.value / profile.marks)}%</span>
              </li>
            ))}
          </ul>
        </div>
      ) : <p className="py-8 text-center text-small text-secondary">未使用标点</p>}
    </div>
  );
}
