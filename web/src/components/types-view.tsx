import { useQuery } from "@tanstack/react-query";
import { useMemo, useState } from "react";
import { api } from "../lib/api";
import { sourceLabel } from "../lib/format";
import { useTheme } from "../lib/theme";
import {
  bins, describe, histogram, memberKey, type Counts, type Histogram, type TypeStats,
} from "../lib/type-stats";
import { chartTokens, chartTooltip, cssRGB, EChart, type ChartOption } from "./echart";
import { Button, EmptyState, Panel, Select } from "./ui";

const fmt = new Intl.NumberFormat("zh-CN", { maximumFractionDigits: 2 });
function rate(n: number, total: number) {
  const value = n / total * 100;
  return value > 0 && value < 0.01 ? "<0.01%" : fmt.format(value) + "%";
}

export function TypesView({ data }: { data: TypeStats }) {
  const [key, setKey] = useState("");
  const [includeVoice, setIncludeVoice] = useState(false);
  const [threshold, setThreshold] = useState("30");
  const member = data.members.find((m) => memberKey(m) === key);
  const current = member ?? data.all;
  const unknown = data.all.messages - data.members.reduce((sum, m) => sum + m.messages, 0);
  const hist = useMemo(() => histogram(current, includeVoice), [current, includeVoice]);
  const limit = Number(threshold);
  const valid = Number.isSafeInteger(limit) && limit > 5;
  const stats = useMemo(() => describe(hist, limit), [hist, limit]);

  if (!data.all.messages) return (
    <div className="py-16">
      <EmptyState title="当前范围没有消息" desc="请调整日期范围或选择其他会话。" />
    </div>
  );
  return (
    <div className="grid min-w-0 grid-cols-1 gap-4">
      <Panel className="min-w-0 p-4 sm:p-6">
        <div className="flex flex-wrap items-center justify-between gap-3">
          <h3 className="text-subhead">消息类型分布</h3>
          <Select aria-label="类型统计成员" className="min-w-0 max-w-full sm:w-80"
            value={member ? key : ""} onValueChange={nextValue => setKey(nextValue)}>
            <option value="">全部成员 · {fmt.format(data.all.messages)} 条</option>
            {data.members.map((m) => (
              <option key={memberKey(m)} value={memberKey(m)}>
                {m.name || m.sender}{!m.self && m.name ? " (" + m.sender + ")" : ""} · {sourceLabel(m.source)} / {m.account} · {fmt.format(m.messages)} 条
              </option>
            ))}
          </Select>
        </div>
        <Distribution counts={current} />
        {unknown > 0 && <p className="mt-3 text-small text-secondary">
          {fmt.format(unknown)} 条消息缺少可靠的成员标识，仅计入全部成员。
        </p>}
      </Panel>
      <Panel className="min-w-0 p-4 sm:p-6">
        <div className="flex flex-wrap items-center justify-between gap-3">
          <h3 className="text-subhead">文字深度</h3>
          <div className="flex flex-wrap items-center gap-x-5 gap-y-2 text-small">
            <label className="flex items-center gap-2">
              <input type="checkbox" checked={includeVoice} onChange={(e) => setIncludeVoice(e.target.checked)} />
              计入语音转写
            </label>
            <label className="flex items-center gap-2">长消息阈值
              <input type="number" min={6} step={1} className="h-8 w-24 rounded-md border border-line bg-inset px-2 tnum"
                value={threshold} aria-invalid={!valid} onChange={(e) => setThreshold(e.target.value)} />
              字
            </label>
          </div>
        </div>
        {!valid && <p role="alert" className="mt-2 text-small text-danger">长消息阈值应为大于 5 的整数。</p>}
        {stats ? (
          <>
            <dl className="mt-4 grid grid-cols-[repeat(auto-fit,minmax(min(100%,155px),1fr))] gap-3">
              {[
                [includeVoice ? "文本与转写条数" : "文本条数", fmt.format(stats.total) + " 条"],
                ["平均字数", fmt.format(stats.mean) + " 字"],
                ["中位字数", fmt.format(stats.percentiles[1].length) + " 字"],
                ["最长字数", fmt.format(stats.max) + " 字"],
                ["短消息 ≤ 5 字", fmt.format(stats.short) + " 条", rate(stats.short, stats.total)],
                [valid ? "长消息 ≥ " + fmt.format(limit) + " 字" : "长消息", valid ? fmt.format(stats.long) + " 条" : "—",
                  valid ? rate(stats.long, stats.total) : ""],
              ].map(([title, value, note]) => (
                <div key={title} className="rounded-lg border border-line bg-inset p-3">
                  <dt className="text-small text-secondary">{title}</dt>
                  <dd className="mt-1 text-title tnum">{value} <span className="text-small text-accent-hover">{note}</span></dd>
                </div>
              ))}
            </dl>
            <h4 className="mb-2 mt-5 text-small font-medium">字数分位数</h4>
            <dl className="grid grid-cols-2 gap-3 sm:grid-cols-4">
              {stats.percentiles.map(({ p, length }) => (
                <div key={p} className="rounded-md bg-accent/5 px-3 py-2 tnum">
                  <dt className="text-small text-accent-hover">P{p}</dt>
                  <dd className="mt-1 font-medium">{fmt.format(length)} 字</dd>
                </div>
              ))}
            </dl>
          </>
        ) : <p className="py-10 text-center text-small text-secondary">
          当前成员和日期范围内没有可统计的文字{!includeVoice && current.voice ? "，可勾选计入语音转写" : ""}。
        </p>}
        <details className="mt-4 text-small leading-relaxed text-secondary">
          <summary className="cursor-pointer text-accent-hover">统计口径</summary>
          <p className="mt-2">圆环按原始消息类型统计。文字深度与长度分布只计文本正文，可另计已有的语音转写。排除空白、媒体占位符和未转写语音。</p>
          <p>去除首尾空白后按 Unicode 码点计数，保留内部空格与换行。组合表情可能占多个码点。分位数按长度升序排列，从 0 开始按（条数 − 1）× 百分位定位，相邻值之间线性插值。</p>
        </details>
      </Panel>
      {stats && <LengthChart hist={hist} total={stats.total} />}
    </div>
  );
}

function Distribution({ counts }: { counts: Counts }) {
  const { resolved } = useTheme();
  const meta = useQuery({ queryKey: ["meta"], queryFn: api.meta, staleTime: Infinity });
  const { rows, option } = useMemo(() => {
    const t = chartTokens();
    const labels = new Map(meta.data?.kinds.map((k) => [k.kind, k.label]));
    const colors = [t.accent, cssRGB("--success"), "#F59E0B", "#38BDF8", "#F472B6", "#A78BFA"];
    const rows = Object.entries(counts.kinds).sort((a, b) => b[1] - a[1]).map(([kind, value], i) => ({
      kind, value, name: labels.get(kind) ?? kind,
      itemStyle: { color: colors[i] ?? "hsl(" + (i * 137 % 360) + ",60%,55%)" },
    }));
    const option: ChartOption = {
      animation: false,
      tooltip: {
        ...chartTooltip(t), trigger: "item", confine: true,
        valueFormatter: (n: number) => fmt.format(n) + " 条 · " + rate(n, counts.messages),
      },
      series: [{
        type: "pie", radius: ["60%", "87%"], label: { show: false },
        itemStyle: { borderColor: cssRGB("--bg-panel"), borderWidth: 2 },
        data: rows,
      }],
    };
    return { rows, option };
  }, [counts, meta.data, resolved]);
  return (
    <div className="mt-3 grid grid-cols-[repeat(auto-fit,minmax(min(100%,310px),1fr))] items-center gap-4">
      <div className="relative min-w-0">
        <EChart className="h-64 overflow-hidden" option={option} />
        <div className="pointer-events-none absolute inset-0 flex flex-col items-center justify-center">
          <strong className="text-title tnum">{fmt.format(counts.messages)}</strong>
          <span className="text-small text-secondary">条消息</span>
        </div>
      </div>
      <div className="max-h-72 overflow-y-auto">
        <table className="w-full text-right text-small tnum">
          <thead className="sticky top-0 bg-panel text-secondary">
            <tr><th className="py-2 text-left">类型</th><th>条数</th><th>占比</th></tr>
          </thead>
          <tbody>{rows.map((r) => (
            <tr key={r.kind} className="border-t border-line">
              <td className="py-2.5 text-left">
                <span className="mr-2 inline-block size-2.5 rounded-full" style={{ backgroundColor: r.itemStyle.color }} />
                {r.name}
              </td>
              <td>{fmt.format(r.value)}</td><td>{rate(r.value, counts.messages)}</td>
            </tr>
          ))}</tbody>
        </table>
      </div>
    </div>
  );
}

function LengthChart({ hist, total }: { hist: Histogram; total: number }) {
  const [exact, setExact] = useState(false);
  const { resolved } = useTheme();
  const groups = useMemo(() => bins(hist, exact), [hist, exact]);
  const samples = groups.reduce((sum, g) => sum + g.count, 0);
  const option = useMemo<ChartOption>(() => {
    const t = chartTokens();
    return {
      animation: false,
      grid: { left: 6, right: 10, top: 15, bottom: 5, containLabel: true },
      xAxis: {
        type: "category", data: groups.map((g) => g.label + " 字"),
        axisLabel: { color: t.secondary, hideOverlap: true, formatter: (v: string) => v.replace(" 字", "") },
        axisLine: { lineStyle: { color: t.border } }, axisTick: { show: false },
      },
      yAxis: {
        type: "value", minInterval: 1, axisLabel: { color: t.secondary },
        splitLine: { lineStyle: { color: t.border, type: "dashed" } },
      },
      tooltip: {
        ...chartTooltip(t), trigger: "axis", confine: true,
        axisPointer: { type: "shadow", shadowStyle: { color: t.accentArea } },
        valueFormatter: (n: number) => fmt.format(n) + " 条 · " + rate(n, total),
      },
      series: [{
        name: "消息", type: "bar", barMaxWidth: 48, data: groups.map((g) => g.count),
        itemStyle: { color: t.accent, borderRadius: [4, 4, 0, 0] },
      }],
    };
  }, [groups, resolved, total]);
  return (
    <Panel className="min-w-0 p-4 sm:p-6">
      <div className="flex flex-wrap items-center justify-between gap-2">
        <h3 className="text-subhead">长度分布</h3>
        <div className="flex flex-wrap gap-1">
          {["按区间", "逐字 · 1–25 字"].map((name, i) => (
            <Button key={name} size="sm" variant={exact === !!i ? "primary" : "ghost"}
              aria-pressed={exact === !!i} onClick={() => setExact(!!i)}>{name}</Button>
          ))}
        </div>
      </div>
      <p className="my-2 text-small text-secondary">横轴为字数，纵轴为条数 · 显示 {fmt.format(samples)} / {fmt.format(total)} 条</p>
      <EChart className="h-60 overflow-hidden" option={option} />
    </Panel>
  );
}
