import { useMemo, useState } from "react";
import {
  average, completeMonths, duration, percent, thresholds, totals,
  type Month, type RelationshipData, type Side,
} from "../lib/relationship";
import { useTheme } from "../lib/theme";
import { chartTokens, chartTooltip, cssRGB, EChart, type ChartOption } from "./echart";
import { Button, EmptyState, Panel, Select } from "./ui";

const views = ["对话频率", "回复速度", "连续发送"] as const;
type View = typeof views[number] | "开场占比";
const sides = ["self", "peer"] as const;
const labels = { self: "我", peer: "对方" };

function value(row: Month, side: typeof sides[number], view: View, minutes: number) {
  const s = row[side];
  switch (view) {
    case "开场占比": return percent(s.starts, row.self.starts + row.peer.starts);
    case "对话频率": return s.starts;
    case "回复速度": return average(s);
    case "连续发送": return s.followups?.[minutes] ?? 0;
  }
}

function display(v: number | null, view: View) {
  if (v == null || !Number.isFinite(v)) return "—";
  if (view === "回复速度") return duration(v);
  return v + (view === "开场占比" ? "%" : " 次");
}

function Comparison({ months, view, minutes }: { months: Month[]; view: View; minutes: number }) {
  const { resolved } = useTheme();
  const option = useMemo<ChartOption>(() => {
    const t = chartTokens();
    const ratio = view === "开场占比";
    const bars = view === "对话频率" || view === "连续发送";
    const colors = [t.accent, cssRGB("--success")];
    return {
      animation: false,
      grid: { top: 16, left: 6, right: 12, bottom: 4, containLabel: true },
      tooltip: {
        ...chartTooltip(t), trigger: "axis", confine: true,
        valueFormatter: (v: number) => display(v, view),
      },
      xAxis: {
        type: "category", data: months.map((m) => m.month),
        axisTick: { show: false }, axisLine: { lineStyle: { color: t.border } },
        axisLabel: { color: t.secondary, hideOverlap: true },
      },
      yAxis: {
        type: "value", min: 0, max: ratio ? 100 : undefined, minInterval: 1,
        splitLine: { lineStyle: { color: t.border, type: "dashed" } },
        axisLabel: { color: t.secondary, formatter: ratio ? "{value}%" : view === "回复速度" ? "{value} 秒" : "{value}" },
      },
      series: sides.map((side, i) => ({
        type: bars ? "bar" : "line", name: labels[side],
        data: months.map((row) => value(row, side, view, minutes)),
        barMaxWidth: 32, symbol: i ? "diamond" : "circle", symbolSize: i ? 8 : 10,
        itemStyle: { color: colors[i], borderRadius: [4, 4, 0, 0] },
        lineStyle: { type: i ? "dashed" : "solid" },
      })),
    };
  }, [resolved, months, minutes, view]);
  const noSamples = !months.some((m) => sides.some((side) => value(m, side, view, minutes) !== null));
  return (
    <>
      <div className="my-3 flex gap-4 text-small text-secondary">
        <span><span className="text-accent">●</span> 我</span>
        <span><span className="text-success">◆</span> 对方</span>
      </div>
      {noSamples ? <p className="py-16 text-center text-small text-secondary">没有同段内双方交替发言的记录</p>
        : <EChart className="h-56 overflow-hidden" option={option} />}
    </>
  );
}

function peak(months: Month[], side: typeof sides[number], view: View, minutes: number) {
  let best: number | null = null;
  let month = "";
  for (const row of months) {
    const n = value(row, side, view, minutes);
    if (n === null || (view !== "回复速度" && !n)) continue;
    if (best === null || (view === "回复速度" ? n < best : n > best)) {
      best = n;
      month = row.month;
    }
  }
  return best === null ? "—" : month + " · " + display(best, view);
}

export function Relationship({ data }: { data: RelationshipData }) {
  if (data.status === "empty")
    return <EmptyState title="当前范围没有有效消息" desc="请尝试扩大日期范围。系统、撤回、通话和未知类型均不计入对话。" />;
  if (data.status === "ambiguous")
    return <EmptyState title="无法确认双方身份" desc="记录中存在缺失或多个对方 ID，已暂停双人统计。可缩小日期范围或查看总览。" />;
  if (data.status !== "ok")
    return <EmptyState title="请选择单个平台下的私聊" desc="群聊、全局和融合会话无法可靠划分双方。请在总览查看消息分布及排行，或从会话列表选择私聊。" />;
  return <Details rows={data.months} />;
}

function Details({ rows }: { rows: Month[] }) {
  const [minutes, setMinutes] = useState(5);
  const [view, setView] = useState<typeof views[number]>("对话频率");
  const months = useMemo(() => completeMonths(rows), [rows]);
  const self = totals(rows, "self");
  const peer = totals(rows, "peer");
  const count = self.starts + peer.starts;
  const ratio = percent(self.starts, count)!;
  const metrics: [string, (s: Side) => string | number][] = [
    ["发起对话", (s) => s.starts],
    ["结束对话", (s) => s.ends],
    ["重新开口", (s) => s.returns],
    ["平均响应", (s) => duration(average(s))],
    ["响应次数", (s) => s.replies],
    [minutes + " 分钟内连发", (s) => s.followups?.[minutes] ?? 0],
  ];
  return (
    <div className="grid min-w-0 grid-cols-1 gap-4">
      <Panel className="min-w-0 bg-gradient-to-br from-accent/5 via-panel to-success/5 p-4 sm:p-6">
        <div className="flex flex-wrap items-center justify-between gap-2">
          <h3 className="text-subhead">主动开场占比</h3>
          <span className="text-small text-secondary tnum">{self.messages + peer.messages} 条有效消息 · {count} 次对话</span>
        </div>
        <div className="mt-5 flex justify-between text-title tnum">
          <span className="text-accent-hover">我 {ratio}%</span>
          <span className="text-success">{percent(peer.starts, count)}% 对方</span>
        </div>
        <div className="my-3 h-3 overflow-hidden rounded-full bg-success">
          <div className="h-full bg-accent" style={{ width: ratio + "%" }} />
        </div>
        {(!self.messages || !peer.messages) && (
          <p className="my-3 text-small text-secondary">范围内只有一方发言，无法计算双方响应时间。</p>
        )}
        <div className="mt-5 grid grid-cols-[repeat(auto-fit,minmax(min(100%,150px),1fr))] gap-3">
          {metrics.map(([name, read]) => (
            <div key={name} className="rounded-lg border border-line bg-panel p-3 text-small tnum">
              <div className="mb-2 font-medium">{name}</div>
              <div className="flex justify-between"><span className="text-accent-hover">我</span>{read(self)}</div>
              <div className="mt-1 flex justify-between"><span className="text-success">对方</span>{read(peer)}</div>
            </div>
          ))}
        </div>
        <div className="mt-4 flex flex-wrap items-center justify-between gap-2 text-small text-secondary">
          <span>相邻消息间隔超过 30 分钟另起一段，超过 24 小时另计一次重新开口。</span>
          <label className="flex items-center gap-2">连续发送间隔
            <Select aria-label="连续发送间隔" className="w-auto" value={minutes} onValueChange={nextValue => setMinutes(Number(nextValue))}>
              {thresholds.map((n) => <option key={n} value={n}>{n} 分钟</option>)}
            </Select>
          </label>
        </div>
        <details className="mt-3 text-small leading-relaxed text-secondary">
          <summary className="cursor-pointer text-accent-hover">统计口径</summary>
          <p className="mt-2">只计选定范围内的有效消息，排除系统、撤回、通话和未知类型。仅按本人标记和发送者 ID 区分双方，微信发送者 ID 与账号相同也记为本人。</p>
          <p>每段首条为发起，末条为结束，单条也成段。范围首条不算重新开口。跨日不自动分段，事件按各自发生的本地月份统计。</p>
          <p>同段换人发言时，从上一条到当前条的间隔计为当前方的一次响应，按次数求平均。同一人相邻消息间隔不超过所选时长，每多一条计一次连发。无样本显示“—”。</p>
          <p>统计描述消息顺序和时间，无法判断实际回复对象、情感或动机。</p>
        </details>
      </Panel>
      <Panel className="min-w-0 p-4 sm:p-6">
        <h3 className="text-subhead">每月主动开场占比</h3>
        <p className="mt-1 text-small text-secondary">各方发起次数占当月对话次数的比例，无开场月份留空。</p>
        <Comparison months={months} view="开场占比" minutes={minutes} />
      </Panel>
      <Panel className="min-w-0 p-4 sm:p-6">
        <div className="flex flex-wrap items-center justify-between gap-3">
          <h3 className="text-subhead">互动轨迹</h3>
          <div className="flex flex-wrap gap-1">
            {views.map((name) => (
              <Button key={name} size="sm" variant={view === name ? "primary" : "ghost"}
                aria-pressed={view === name} onClick={() => setView(name)}>{name}</Button>
            ))}
          </div>
        </div>
        <p className="mt-2 text-small text-secondary">
          {view === "回复速度" ? "各月平均响应耗时，单位为秒" : view === "连续发送" ? minutes + " 分钟内的连续发送次数" : "按每段首条消息统计各月发起次数"}
        </p>
        <Comparison months={months} view={view} minutes={minutes} />
        <div className="mt-4 flex flex-wrap gap-x-6 gap-y-2 rounded-lg bg-inset p-3 text-small tnum">
          <strong>{view === "回复速度" ? "平均响应最短月份" : view === "连续发送" ? "连发最多月份" : "发起最多月份"}</strong>
          {sides.map((s) => <span key={s}>{labels[s]}　{peak(months, s, view, minutes)}</span>)}
        </div>
        <details className="mt-5">
          <summary className="cursor-pointer text-small font-medium">每月明细 · {months.length} 个月</summary>
          <div className="mt-3 overflow-x-auto">
            <table className="w-full whitespace-nowrap text-right text-small tnum">
              <thead className="text-secondary"><tr>
                {["月份", "发送方", "对话次数", "开场占比", ...metrics.map(([n]) => n)].map((name) =>
                  <th key={name} className="px-3 py-2 font-medium">{name}</th>)}
              </tr></thead>
              <tbody>{months.map((row) => sides.map((s, i) => (
                <tr key={row.month + s} className={i ? "border-b border-line" : "bg-inset"}>
                  <td className="px-3 py-2">{row.month}</td>
                  <td className="px-3">{labels[s]}</td>
                  <td className="px-3">{row.self.starts + row.peer.starts}</td>
                  <td className="px-3">{display(value(row, s, "开场占比", minutes), "开场占比")}</td>
                  {metrics.map(([name, read]) => <td key={name} className="px-3">{read(row[s])}</td>)}
                </tr>
              )))}</tbody>
            </table>
          </div>
        </details>
      </Panel>
    </div>
  );
}
