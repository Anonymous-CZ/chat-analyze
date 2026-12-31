import { useMemo, useRef, useEffect, useState } from "react";
import { compareChanges, history, type ChangeAccount, type ChangeRow } from "../lib/footprint-changes";
import { sourceLabel } from "../lib/format";
import { useApp } from "../lib/state";
import { useTheme } from "../lib/theme";
import { chartTokens, chartTooltip, cssRGB, EChart, type ChartOption } from "./echart";
import { Button, EmptyState, Input, Panel, Select } from "./ui";

const signed = (n: number) => n > 0 ? "+" + n : String(n);
const label = (r: ChangeRow) => [sourceLabel(r.source), r.account, r.id].join(" · ");
const categories = ["全部", "首次观察", "恢复互动", "明显增加", "减少", "暂未互动", "其他", "覆盖不足"];
type Period = { year: number; month: number };

export function ChangesView({ accounts, year, month, timezone }: Period & { accounts: ChangeAccount[]; timezone: string }) {
  const [search, setSearch] = useState("");
  const [filter, setFilter] = useState("全部");
  const [person, setPerson] = useState("");
  const [selected, select] = useState("");
  const [limit, setLimit] = useState(20);
  const { rows, group, key, prior, observed, full } = useMemo(() => compareChanges(accounts, year, month), [accounts, year, month]);
  const matching = rows.filter(r => (r.name + " " + label(r)).toLowerCase().includes(search.trim().toLowerCase()));
  const filtered = matching.filter(r => (!person || r.uid === person) && (filter === "全部" || r.category === filter));
  const active = filtered.find(r => r.uid === selected);
  const count = (category: string) => rows.filter(r => r.category === category).length;
  const cards = [
    ["本期有来往", rows.filter(r => r.now.messages).length, "私聊收发至少 1 条"],
    ["首次观察", count("首次观察"), "归档首条私聊在本期"],
    ["恢复互动", count("恢复互动"), "上期为零，更早有记录"],
    ["减少", count("减少"), "少于上期，仍有消息"],
    ["暂未互动", count("暂未互动"), "上期有记录，本期为零"],
  ];
  function reset() { select(""); setLimit(20); }
  if (!accounts.length) return <EmptyState title="没有可用的互动记录" desc="请切换来源或账号，或检查导入范围。" />;
  return <>
    <Panel className="min-w-0 bg-gradient-to-br from-info/10 via-panel to-accent/10 p-4 sm:p-6">
      <h1 className="text-title">{key} · 私聊互动变化</h1>
      <p className="mt-1 text-small text-secondary">对比上一自然{month ? "月" : "年"} {prior} · {timezone} · 仅统计已导入记录，数量变化不代表关系好坏。</p>
      {full < accounts.length && <p role="status" className="mt-2 text-small text-accent-hover">
        {observed ? `有 ${accounts.length - full} 个账号未覆盖完整两期，变化仅供参考。` : "本期超出所有账号的记录跨度，无法判断互动变化。"}
      </p>}
      <dl className="my-5 grid grid-cols-2 gap-4 md:grid-cols-5">
        {cards.map(([name, value, note]) => <div key={name}>
          <dt className="text-small text-secondary">{name}</dt>
          <dd className="my-1 text-3xl font-semibold text-accent-hover tnum">{observed ? value : "—"}</dd>
          <dd className="text-small text-secondary">{note}</dd>
        </div>)}
      </dl>
      <details className="text-small leading-relaxed text-secondary">
        <summary className="cursor-pointer text-accent-hover">统计口径与账号覆盖 · {accounts.length} 个账号 · 记录可能不完整</summary>
        <p>按平台、账号和私聊 ID 区分。首次观察仅指归档中首次出现。账号首末有效私聊或群聊之外记为缺失，跨度内无私聊记录记 0，无法确认中途断档。部分覆盖按实有条数比较，任一期缺失不计算差值。</p>
        <p>明显增加需比上期多至少 10 条且增长至少 50%。两期合计不足 10 条标为小样本。相隔超过 30 分钟重新开场，段内从对方切换到本人算本人回复，跨月连续计算。</p>
        {accounts.map(a => <p key={JSON.stringify([a.source,a.account])} className="break-all">{sourceLabel(a.source)} · {a.account}　{a.first} 至 {a.last}　排除身份不明的私聊 {a.skipped} 个</p>)}
      </details>
    </Panel>
    <Panel className="min-w-0 p-4 sm:p-6">
      <div className="flex flex-wrap items-center gap-2">
        <h2 className="mr-auto text-subhead">互动变化图 · {filtered.length} 人</h2>
        <Input className="w-full sm:w-60" aria-label="搜索联系人" placeholder="搜索姓名、账号或 ID" value={search}
          onChange={e => { setSearch(e.target.value); setPerson(""); reset(); }} />
        <Select aria-label="选择联系人" className="w-full max-w-full sm:w-64" value={person}
          onValueChange={nextValue => { setPerson(nextValue); reset(); }}>
          <option value="">全部联系人</option>
          {matching.map(r => <option key={r.uid} value={r.uid}>{r.name} · {label(r)}</option>)}
        </Select>
      </div>
      <div className="my-3 flex flex-wrap gap-1">
        {categories.map(c => <Button key={c} size="sm" variant={filter === c ? "primary" : "ghost"}
          aria-pressed={filter === c} onClick={() => { setFilter(c); reset(); }}>{c}</Button>)}
      </div>
      {filtered.length ? <>
        <p className="text-small text-secondary">横轴为消息条数变化，纵轴为活跃天数变化。零线表示持平，右侧或上方表示增加。气泡面积随本期条数增大，空心表示本期为零。点击气泡查看历史，重叠点可从明细选择。</p>
        <ChangeMap rows={filtered.filter(r => r.comparable)} pick={select} />
        {filtered.some(r => !r.comparable) && <p className="text-small text-secondary">缺失对比期的联系人仅列在明细中。</p>}
        {active && <Detail row={active} year={year} month={month} close={() => select("")} />}
      </> : <EmptyState title="没有符合条件的私聊" desc="请检查两期的记录范围或调整联系人筛选。" />}
    </Panel>
    {!!filtered.length && <Panel className="min-w-0 p-4 sm:p-6">
      <h2 className="mb-3 text-subhead">联系人明细 · 本期 / 上期</h2>
      <p className="text-small text-secondary">近 12 个月截至所选周期末，缺失月份留空。点击联系人查看历史及会话。</p>
      {filtered.slice(0, limit).map(r => <div key={r.uid} className="border-b border-line">
        <button className="grid w-full grid-cols-2 items-center gap-3 rounded-md py-4 text-left text-small hover:bg-inset md:grid-cols-[2fr_1fr_1fr_1fr_1.3fr_1fr]"
          aria-expanded={active === r} onClick={() => select(active === r ? "" : r.uid)}>
          <span className="col-span-2 min-w-0 break-all md:col-span-1"><strong>{r.name}</strong> · {r.category}
            <span className="block text-secondary">{label(r)}</span>
            {r.now.messages + r.before.messages < 10 && <span className="text-accent-hover">小样本　</span>}
            <span className="text-secondary">{r.current} / {r.previous}</span>
          </span>
          <Metric title="消息（条）" r={r} field="messages" />
          <Metric title="活跃（天）" r={r} field="days" />
          <span>本人开场 / 回复<br />{r.current === "缺失" ? "—" : r.now.starts + " / " + r.now.replies}</span>
          <span>最近互动<br />{new Date(r.now.last || r.before.last).toLocaleDateString()}</span>
          <Spark row={r} year={year} month={month} />
        </button>
      </div>)}
      {limit < filtered.length && <Button className="mt-4" onClick={() => setLimit(limit + 20)}>显示更多</Button>}
    </Panel>}
    <Panel className="min-w-0 p-4 sm:p-6">
      <h2 className="text-subhead">本期群聊 · 单独统计</h2>
      {observed ? <p className="my-2 tnum">群消息 {group.messages} 条　本人发出 {group.sent} 条　含引用 {group.quotes} 条</p>
        : <p>本期缺少记录</p>}
      <p className="text-small text-secondary">引用按群消息的引用字段计数。索引没有可靠的被引用或被提及人 ID，无法确认定向互动，群消息不计入私聊人数。上方联系人筛选仅作用于图表和明细。</p>
    </Panel>
  </>;
}

function Metric({ title, r, field }: { title: string; r: ChangeRow; field: "messages" | "days" }) {
  return <span className="tnum">{title}<br />{r.current === "缺失" ? "—" : r.now[field]} / {r.previous === "缺失" ? "—" : r.before[field]}</span>;
}

function ChangeMap({ rows, pick }: { rows: ChangeRow[]; pick: (uid: string) => void }) {
  useTheme();
  if (!rows.length) return null;
  const t = chartTokens();
  const max = rows.reduce((m, r) => Math.max(m, r.now.messages), 1);
  function axis(field: "x" | "y", name: string) {
    const bound = Math.ceil(rows.reduce((m, r) => Math.max(m, Math.abs(r[field])), 1) * 1.3);
    return { type: "value", name, nameLocation: "middle", nameGap: field === "x" ? 30 : 42,
      nameTextStyle: { color: t.secondary }, min: -bound, max: bound, minInterval: 1, splitNumber: 4,
      axisLine: { show: true, onZero: true, lineStyle: { color: t.secondary } },
      axisLabel: { color: t.secondary, hideOverlap: true }, splitLine: { lineStyle: { color: t.border, type: "dashed" } } };
  }
  const option: ChartOption = {
    animation: false, grid: { left: 60, right: 28, top: 24, bottom: 52 },
    xAxis: axis("x", "消息变化（条）"), yAxis: axis("y", "活跃变化（天）"),
    tooltip: { ...chartTooltip(t), confine: true, renderMode: "richText",
      formatter: ({ dataIndex }: { dataIndex: number }) => {
        const r = rows[dataIndex];
        return [r.name, label(r), r.category, "消息 " + signed(r.x) + " 条 · 活跃 " + signed(r.y) + " 天",
          "本期 " + r.now.messages + " 条 / 上期 " + r.before.messages + " 条", r.current + " / " + r.previous].join("\n");
      } },
    series: [{ type: "scatter", data: rows.map(r => ({
      value: [r.x, r.y], symbolSize: r.now.messages ? Math.max(9, 48 * Math.sqrt(r.now.messages / max)) : 12,
      itemStyle: { color: !r.now.messages ? t.panel : r.x < 0 ? cssRGB("--info") : t.accent,
        opacity: 0.75, borderColor: r.now.messages ? t.panel : t.secondary, borderWidth: 1.5 },
    })) }],
  };
  return <EChart className="h-80 w-full" option={option} onPoint={i => pick(rows[i].uid)} />;
}

function Spark({ row, year, month }: Period & { row: ChangeRow }) {
  const points = history(row, year, month, 12);
  const max = Math.max(1, ...points.map(p => p.value ?? 0));
  return <svg className="w-full max-w-36 text-accent-hover" viewBox="0 0 120 36" role="img" aria-label="近十二个月消息趋势">
    {points.map(({ date, value }, i) => value !== null && <rect key={date} x={i * 10} width="7" rx="1"
      y={35 - value / max * 33} height={1 + value / max * 33} fill="currentColor" opacity={value ? 1 : 0.35}>
      <title>{date} · {value} 条</title></rect>)}
  </svg>;
}

function Detail({ row, year, month, close }: Period & { row: ChangeRow; close: () => void }) {
  const { setCurrent, setTab, navigate } = useApp();
  const ref = useRef<HTMLDivElement>(null);
  useEffect(() => { ref.current?.scrollIntoView({ block: "nearest" }); }, [row.uid]);
  useTheme();
  const length = Math.max(12, (year - Number(row.first.slice(0, 4))) * 12 + (month || 12) - Number(row.first.slice(5, 7)) + 1);
  const series = history(row, year, month, length);
  const tokens = chartTokens();
  const option: ChartOption = {
    animation: false, grid: { left: 6, top: 14, right: 16, bottom: 10, containLabel: true },
    tooltip: { ...chartTooltip(tokens), trigger: "axis", confine: true },
    xAxis: { type: "category", data: series.map(p => p.date), axisLabel: { color: tokens.secondary, hideOverlap: true } },
    yAxis: { type: "value", minInterval: 1, axisLabel: { color: tokens.secondary }, splitLine: { lineStyle: { color: tokens.border } } },
    series: [{ type: "line", name: "私聊消息", data: series.map(p => p.value), color: tokens.accent, areaStyle: { color: tokens.accentArea } }],
  };
  function open(analysis: boolean) {
    const counts = Object.values(row.months);
    setCurrent({ source: row.source, account: row.account, id: row.id, type: "private", name: row.name,
      messages: counts.reduce((s, v) => s + v.messages, 0), lastAt: new Date(Math.max(...counts.map(v => v.last))).toISOString(),
      initialInsight: analysis ? "关系" : undefined });
    setTab(analysis ? "insights" : "messages");
    navigate("chat");
  }
  return <div ref={ref} className="mt-3 rounded-lg bg-inset p-3 text-small">
    <div className="flex flex-wrap items-center gap-2">
      <strong className="mr-auto break-all">{row.name} · 月度历史至所选期末</strong>
      <Button size="sm" onClick={() => open(false)}>打开会话</Button>
      <Button size="sm" variant="primary" onClick={() => open(true)}>关系分析</Button>
      <Button size="sm" variant="ghost" onClick={close}>收起</Button>
    </div>
    <p className="my-2 break-all text-secondary">{label(row)} · 账号记录 {row.first} 至 {row.last} · 本期{row.current} / 上期{row.previous}</p>
    <EChart className="h-48 w-full" option={option} />
  </div>;
}
