import { useQuery } from "@tanstack/react-query";
import { CalendarDays, Clock3, Flame, TrendingUp } from "lucide-react";
import { useMemo, useState } from "react";
import { api } from "../lib/api";
import { dayKey, pad, sourceLabel } from "../lib/format";
import { useTheme } from "../lib/theme";
import { chartTooltip, chartTokens, EChart, type ChartOption } from "./echart";
import { DayJump, type DaySelection } from "./day-jump";
import { calendarYear } from "./insights-calendar";
import { Relationship } from "./relationship";
import { Journey } from "./journey";
import { TypesView } from "./types-view";
import { TimeView } from "./time-view";
import { TopicsView } from "./topics-view";
import { LanguageView } from "./language-view";
import type { Topics, TopicHit } from "../lib/topics";
import type { TimeStats } from "../lib/time-stats";
import type { TypeStats } from "../lib/type-stats";
import type { JourneyData } from "../lib/journey";
import { Button, EmptyState, Panel, Select, Spinner } from "./ui";

type Params = Record<string, string | number | undefined>;
type Rank = { name: string; messages: number };
type DaySender = Rank;
type CalendarHover = {
  date: string;
  count: number;
  senders: DaySender[];
  x: number;
  y: number;
  below: boolean;
};
interface InsightData {
  messages: number;
  sessions: number;
  sessionType: string;
  spanDays: number;
  activeDays: number;
  dailyAverage: number;
  longestStreak: number;
  daily: Record<string, number>;
  dailyByKind: Record<string, Record<string, number>>;
  dailySenders: Record<string, DaySender[]>;
  hours: number[];
  kinds: Record<string, number>;
  sources: Record<string, number>;
  topSessions: (Rank & { source: string; account: string; id: string })[];
  senders: Rank[];
  selfMessages: number;
}

async function loadInsights<T>(params: Params, signal: AbortSignal, path = "/api/insights"): Promise<T> {
  const search = new URLSearchParams();
  for (const [key, value] of Object.entries(params)) {
    if (value !== undefined && value !== "") search.set(key, String(value));
  }
  const response = await fetch(`${path}?${search}`, { signal });
  if (!response.ok) {
    const reason = await response.json().catch(() => null);
    throw new Error(reason?.error || `统计失败（${response.status}）`);
  }
  return response.json();
}

const number = new Intl.NumberFormat("zh-CN", { maximumFractionDigits: 1 });
function share(count: number, total: number) {
  const percent = (count * 100) / total;
  return percent > 0 && percent < 0.1 ? "<0.1%" : `${number.format(percent)}%`;
}

export function Insights({ params, initialTab }: { params: Params; initialTab?: string }) {
  const [tab, setTab] = useState(initialTab ?? "总览");
  const relation = tab === "关系";
  const topics = useQuery({
    queryKey: ["insights", "topics", params],
    queryFn: ({ signal }) => loadInsights<Topics>(params, signal, "/api/insights/topics"),
    enabled: tab === "话题" || tab === "语言偏好",
    staleTime: 5 * 60_000,
    retry: false,
  });
  const time = useQuery({
    queryKey: ["insights", "time", params],
    queryFn: ({ signal }) => loadInsights<TimeStats>(params, signal, "/api/insights/time"),
    enabled: tab === "时间",
    staleTime: 5 * 60_000,
    retry: false,
  });
  const types = useQuery({
    queryKey: ["insights", "types", params],
    queryFn: ({ signal }) => loadInsights<TypeStats>(params, signal, "/api/insights/types"),
    enabled: tab === "类型",
    staleTime: 5 * 60_000,
    retry: false,
  });
  const journey = useQuery({
    queryKey: ["journey", params],
    queryFn: ({ signal }) => loadInsights<JourneyData>(params, signal, "/api/insights/journey"),
    enabled: tab === "历程",
    retry: false,
  });
  const query = useQuery({
    queryKey: ["relationship", params],
    queryFn: ({ signal }) => loadInsights<import("../lib/relationship").RelationshipData>(
      params, signal, "/api/insights/relationship"
    ),
    enabled: relation,
    retry: false,
  });
  return (
    <>
      <nav aria-label="洞察视图" className="mb-4 flex flex-wrap gap-x-5 gap-y-2 border-b border-line">
        {["总览", "关系", "历程", "类型", "时间", "话题", "语言偏好"].map((name) => (
          <button key={name} type="button" aria-pressed={tab === name} onClick={() => setTab(name)}
            className="border-b-2 border-transparent px-2 pb-2 text-body font-medium text-secondary hover:text-primary aria-pressed:border-accent aria-pressed:text-accent-hover">
            {name}
          </button>
        ))}
      </nav>
      {tab === "话题" || tab === "语言偏好" ? (
        topics.isError ? (
          <EmptyState title={tab === "话题" ? "无法加载话题统计" : "无法加载语言偏好"} desc={topics.error.message}
            action={<Button onClick={() => topics.refetch()}>重试</Button>} />
        ) : topics.data && tab === "语言偏好" ? (
          <LanguageView key={JSON.stringify(params)} data={topics.data} />
        ) : topics.data ? (
          <TopicsView key={JSON.stringify(params)} data={topics.data} scope={params}
            read={(word, member, signal) => loadInsights<TopicHit[]>({
              ...params, word, memberSource: member?.source, memberAccount: member?.account,
              sender: member?.sender, self: member?.self ? 1 : undefined,
            }, signal, "/api/insights/topics/messages")} />
        ) : <div className="flex justify-center gap-2 py-16" role="status"><Spinner /> 正在本地统计词频…</div>
      ) : tab === "时间" ? (
        time.isError ? (
          <EmptyState title="无法加载时间统计" desc={time.error.message}
            action={<Button onClick={() => time.refetch()}>重试</Button>} />
        ) : time.data ? (
          <TimeView key={JSON.stringify(params)} data={time.data} timezone={String(params.timezone)} />
        ) : <div className="flex justify-center gap-2 py-16" role="status"><Spinner /> 正在统计消息时间…</div>
      ) : tab === "类型" ? (
        types.isError ? (
          <EmptyState title="无法加载类型统计" desc={types.error.message}
            action={<Button onClick={() => types.refetch()}>重试</Button>} />
        ) : types.data ? (
          <TypesView key={JSON.stringify(params)} data={types.data} />
        ) : <div className="flex justify-center gap-2 py-16" role="status"><Spinner /> 正在统计消息类型…</div>
      ) : tab === "历程" ? (
        journey.isError ? (
          <EmptyState title="无法加载历程" desc={journey.error.message}
            action={<Button onClick={() => journey.refetch()}>重试</Button>} />
        ) : journey.data ? (
          <Journey key={JSON.stringify(params)} data={journey.data} from={Number(params.from)} to={Number(params.to)} />
        ) : <div className="flex justify-center gap-2 py-16" role="status"><Spinner /> 正在整理历程…</div>
      ) : !relation ? <Overview params={params} /> : query.isError ? (
        <EmptyState title="无法加载关系统计" desc={query.error.message}
          action={<Button onClick={() => query.refetch()}>重试</Button>} />
      ) : query.data ? <Relationship data={query.data} /> : (
        <div className="flex justify-center gap-2 py-16" role="status"><Spinner /> 正在统计对话…</div>
      )}
    </>
  );
}

function Overview({ params }: { params: Params }) {
  const { data, isError, error, refetch } = useQuery({
    queryKey: ["insights", params],
    queryFn: ({ signal }) => loadInsights<InsightData>(params, signal),
    retry: false,
  });
  const meta = useQuery({ queryKey: ["meta"], queryFn: api.meta, staleTime: Infinity });
  if (isError)
    return (
      <div className="py-16" role="alert">
        <EmptyState
          title="无法加载洞察"
          desc={error.message}
          action={<Button onClick={() => refetch()}>重试</Button>}
        />
      </div>
    );
  if (!data)
    return (
      <div className="flex items-center justify-center gap-2 py-16 text-small text-secondary" role="status">
        <Spinner /> 正在统计消息…
      </div>
    );
  if (!data.messages)
    return (
      <div className="py-16">
        <EmptyState title="当前范围没有消息" desc="请调整日期或筛选条件，或检查聊天记录是否已导入。" />
      </div>
    );

  const global = params.scope !== "session";
  const group = data.sessionType === "group";
  const labels = new Map(meta.data?.kinds.map((k) => [k.kind, k.label]));
  const kinds = Object.entries(data.kinds)
    .sort((a, b) => b[1] - a[1])
    .map(([kind, messages]) => ({ kind, name: labels.get(kind) ?? kind, messages }));
  const platforms = Object.entries(data.sources)
    .sort((a, b) => b[1] - a[1])
    .map(([source, messages]) => ({ name: sourceLabel(source), messages }));

  return (
    <div key={JSON.stringify(params)} className="grid min-w-0 grid-cols-1 gap-4">
      <Summary data={data} params={params} />
      <DailyTrend data={data} params={params} kinds={kinds} />
      <div className="grid grid-cols-[repeat(auto-fit,minmax(min(100%,340px),1fr))] gap-4">
        <Breakdown title="消息类型分布" rows={kinds} total={data.messages} />
        <HourChart hours={data.hours} />
      </div>
      {global ? (
        <div className="grid grid-cols-[repeat(auto-fit,minmax(min(100%,340px),1fr))] items-start gap-4">
          <Breakdown title="平台占比" rows={platforms} total={data.messages} />
          <Breakdown
            title="活跃会话排行"
            rows={data.topSessions.map((s) => ({
              name: s.name || s.id,
              detail: `${sourceLabel(s.source)} · ${s.account}`,
              messages: s.messages,
            }))}
            total={data.messages}
            ranked
          />
        </div>
      ) : group ? (
        <Breakdown title="成员发言排行" rows={data.senders} total={data.messages} ranked />
      ) : (
        <Breakdown
          title="双方消息占比"
          total={data.messages}
          rows={[
            { name: "我", messages: data.selfMessages },
            { name: "对方", messages: data.messages - data.selfMessages },
          ]}
        />
      )}
    </div>
  );
}

function DailyTrend({ data, params, kinds }: {
  data: InsightData;
  params: Params;
  kinds: (Rank & { kind: string })[];
}) {
  const { resolved } = useTheme();
  const [kind, setKind] = useState("");
  const counts = kind ? data.dailyByKind[kind] : data.daily;
  const dates = useMemo(() => {
    // 范围端点按浏览器本地日历取值，日期键按 UTC 递增，避免夏令时跳日。
    const active = Object.keys(data.daily).sort();
    const localDay = (ms: number) => dayKey(new Date(ms).toISOString());
    const first = params.from ? localDay(Number(params.from)) : active[0];
    const last = params.to ? localDay(Number(params.to)) : active[active.length - 1];
    const start = Date.parse(first);
    return Array.from({ length: (Date.parse(last) - start) / 86400000 + 1 }, (_, i) =>
      new Date(start + i * 86400000).toISOString().slice(0, 10)
    );
  }, [data.daily, params.from, params.to]);
  const option = useMemo<ChartOption>(() => {
    const t = chartTokens();
    const single = dates.length === 1;
    return {
      animation: false,
      grid: { top: 18, left: 8, right: 32, bottom: single ? 8 : 64, containLabel: true },
      tooltip: {
        ...chartTooltip(t),
        trigger: "axis",
        confine: true,
        valueFormatter: (v: number) => `${number.format(v)} 条`,
      },
      xAxis: {
        type: "category",
        data: dates,
        boundaryGap: single,
        axisTick: { show: false },
        axisLine: { lineStyle: { color: t.border } },
        axisLabel: { color: t.secondary, hideOverlap: true, fontSize: 11 },
      },
      yAxis: {
        type: "value", min: 0, minInterval: 1,
        axisLabel: { color: t.secondary },
        splitLine: { lineStyle: { color: t.border, type: "dashed" } },
      },
      dataZoom: single ? [] : [{
        type: "slider", xAxisIndex: 0, bottom: 10, height: 32, minValueSpan: 1,
        showDataShadow: true, brushSelect: false,
        borderColor: t.border, fillerColor: t.accentArea,
        handleStyle: { color: t.panel, borderColor: t.accent },
        textStyle: { color: t.secondary },
        dataBackground: { lineStyle: { color: t.secondary }, areaStyle: { color: t.border } },
        selectedDataBackground: { lineStyle: { color: t.accent }, areaStyle: { color: t.accentSoft } },
      }],
      series: [{
        name: "消息数", type: "line",
        data: dates.map((date) => counts[date] ?? 0),
        symbol: "circle", symbolSize: 6, showSymbol: dates.length <= 31,
        itemStyle: { color: t.accent },
        areaStyle: { color: {
          type: "linear", x: 0, y: 0, x2: 0, y2: 1,
          colorStops: [{ offset: 0, color: t.accentSoft }, { offset: 1, color: t.accentArea }],
        } },
      }],
    };
  }, [counts, dates, resolved]);
  return (
    <Panel className="min-w-0 p-4 sm:p-6">
      <div className="mb-3 flex flex-wrap items-center justify-between gap-2">
        <h3 className="text-subhead">每日消息趋势</h3>
        <Select aria-label="趋势消息类型" className="h-8 w-auto text-small" value={kind}
          onValueChange={nextValue => setKind(nextValue)}>
          <option value="">全部类型</option>
          {kinds.map((k) => <option key={k.kind} value={k.kind}>{k.name}</option>)}
        </Select>
      </div>
      <EChart className="h-64 overflow-hidden sm:h-80" option={option} />
    </Panel>
  );
}

function Summary({ data, params }: { data: InsightData; params: Params }) {
  const dates = useMemo(() => Object.keys(data.daily).sort(), [data.daily]);
  const first = dates[0];
  const last = dates.at(-1);
  const peak = dates.reduce((a, b) => (data.daily[b] > data.daily[a] ? b : a), first);
  const peakHour = data.hours.indexOf(Math.max(...data.hours));
  const metrics = [
    ["会话数", data.sessions],
    ["跨度天数", data.spanDays],
    ["活跃天数", data.activeDays],
    ["日均消息", data.dailyAverage],
  ] as const;
  const highlights = [
    {
      icon: CalendarDays,
      label: "最活跃日期",
      value: peak,
      hint: `${number.format(data.daily[peak])} 条`,
      tone: "text-info",
    },
    {
      icon: Clock3,
      label: "最活跃时段",
      value: `${pad(peakHour)}:00 – ${pad(peakHour + 1)}:00`,
      hint: `${number.format(data.hours[peakHour])} 条`,
      tone: "text-accent-hover",
    },
    {
      icon: Flame,
      label: "最长连续活跃",
      value: `${number.format(data.longestStreak)} 天`,
      hint: "每天都有消息",
      tone: "text-warning",
    },
    {
      icon: TrendingUp,
      label: "活跃率",
      value: share(data.activeDays, data.spanDays),
      hint: "活跃天数 / 跨度天数",
      tone: "text-success",
    },
  ];
  return (
    <Panel className="min-w-0 rounded-lg bg-gradient-to-br from-info/5 via-panel to-accent/5 p-4 sm:p-6">
      <div className="flex flex-wrap items-center gap-x-8 gap-y-4">
        <div>
          <div className="flex items-baseline gap-2">
            <strong className="text-3xl font-semibold tracking-tight tnum">
              {number.format(data.messages)}
            </strong>
            <span className="text-small text-secondary">条消息</span>
          </div>
          <div className="mt-1 text-small text-secondary tnum">
            {first} 至 {last}
          </div>
        </div>
        <dl className="grid grow grid-cols-2 gap-3 sm:grid-cols-4">
          {metrics.map(([label, value]) => (
            <div key={label} className="flex flex-col-reverse gap-1 sm:text-center">
              <dt
                className="text-small text-secondary"
                title={label === "日均消息" ? "消息总数除以跨度天数，包含没有消息的日期" : undefined}
              >
                {label}
              </dt>
              <dd className="text-title tnum">{value > 0 && value < 0.1 ? "<0.1" : number.format(value)}</dd>
            </div>
          ))}
        </dl>
      </div>
      {first && last && (
        <Heatmap
          key={JSON.stringify([first, last, params])}
          params={params}
          first={first}
          last={last}
          daily={data.daily}
          senders={data.dailySenders ?? {}}
        />
      )}
      <dl className="grid grid-cols-2 gap-4 border-t border-line pt-5 sm:grid-cols-4">
        {highlights.map(({ icon: Icon, label, value, hint, tone }) => (
          <div key={label}>
            <dt className="flex items-center gap-1.5 text-small text-secondary">
              <Icon size={15} className={tone} />
              {label}
            </dt>
            <dd className="mt-1 text-subhead tnum">{value}</dd>
            <dd className="text-micro text-secondary">{hint}</dd>
          </div>
        ))}
      </dl>
    </Panel>
  );
}

function Heatmap({
  params, first,
  last,
  daily,
  senders,
}: {
  params: Params;
  first: string;
  last: string;
  daily: InsightData["daily"];
  senders: InsightData["dailySenders"];
}) {
  const start = Number(first.slice(0, 4));
  const end = Number(last.slice(0, 4));
  const [year, setYear] = useState(end);
  const today = dayKey(new Date().toISOString());
  const [selected, select] = useState<DaySelection | null>(null);
  const [hover, setHover] = useState<CalendarHover | null>(null);
  const { days, weeks } = useMemo(() => calendarYear(year, daily), [year, daily]);
  const max = Math.max(...days.map((d) => d.count));
  const total = days.reduce((sum, d) => sum + d.count, 0);
  const showHover = (event: React.PointerEvent<HTMLButtonElement>, date: string, count: number) => {
    const cell = event.currentTarget;
    const wrap = cell.closest("[data-heatmap]") as HTMLElement | null;
    if (!wrap) return;
    const cellRect = cell.getBoundingClientRect();
    const wrapRect = wrap.getBoundingClientRect();
    const localX = cellRect.left - wrapRect.left + cellRect.width / 2;
    const localY = cellRect.top - wrapRect.top;
    setHover({
      date,
      count,
      senders: senders[date] ?? [],
      x: Math.min(Math.max(localX, 128), Math.max(128, wrap.clientWidth - 128)),
      y: localY < 72 ? localY + cellRect.height + 6 : localY - 6,
      below: localY < 72,
    });
  };
  return (
    <section className="my-6" aria-label="每日消息热力图">
      <div className="mb-3 flex flex-wrap items-center gap-2">
        <h3 className="text-subhead">每日消息</h3>
        <span className="text-small text-secondary tnum">
          {year} 年 · {number.format(total)} 条
        </span>
        {start !== end && (
          <Select
            aria-label="热力图年份"
            className="ml-auto h-7 w-auto text-small"
            value={year}
            onValueChange={nextValue => {
              setYear(Number(nextValue));
              setHover(null);
            }}
          >
            {Array.from({ length: end - start + 1 }, (_, i) => (
              <option key={i} value={end - i}>
                {end - i} 年
              </option>
            ))}
          </Select>
        )}
      </div>
      <div data-heatmap="true" className="relative">
        <div className="overflow-x-auto pb-1" onScroll={() => setHover(null)}>
          <div
            className="grid items-center gap-[3px] text-small text-secondary"
            style={{ gridTemplateColumns: `2.25rem repeat(${weeks}, minmax(15px, 1fr))` }}
            onMouseLeave={() => setHover(null)}
          >
            {days
              .filter((d) => d.date.endsWith("-01"))
              .map((d) => (
                <span
                  key={d.date}
                  className="whitespace-nowrap pb-1 font-medium"
                  style={{ gridColumn: `${d.week + 2} / span 3`, gridRow: 1 }}
                >
                  {Number(d.date.slice(5, 7))}月
                </span>
              ))}
            {["周一", "周三", "周五", "周日"].map((label, i) => (
              <span key={label} className="sticky left-0 z-10 rounded bg-panel leading-none" style={{ gridColumn: 1, gridRow: 2 + i * 2 }}>
                {label}
              </span>
            ))}
            {days.map(({ date, row, week, count }) => {
              const inRange = date >= first && date <= last;
              const label = inRange ? `${date} · ${number.format(count)} 条` : `${date} · 消息跨度外`;
              return (
                <button
                  key={date}
                  type="button"
                  disabled={!inRange || count === 0 || date > today}
                  aria-label={label}
                  aria-haspopup="dialog"
                  onClick={e => {
                    setHover(null);
                    select({ cell: e.currentTarget, date, count });
                  }}
                  onPointerEnter={(e) => showHover(e, date, count)}
                  className="aspect-square w-full rounded-[4px] enabled:cursor-pointer enabled:hover:ring-1 enabled:hover:ring-accent focus-visible:ring-2 focus-visible:ring-accent"
                  style={{
                    gridColumn: week + 2,
                    gridRow: row + 2,
                    background: count
                      ? `rgb(var(--accent) / ${0.2 + 0.8 * Math.sqrt(count / max)})`
                      : `rgb(var(--border-subtle) / ${inRange ? 1 : 0.32})`,
                  }}
                />
              );
            })}
          </div>
        </div>
        {selected && <DayJump selection={selected} params={params} close={() => select(null)} />}
        {hover && !selected && (
          <div
            aria-hidden="true"
            className="pointer-events-none absolute z-20 w-max max-w-64 rounded-md border border-line bg-elevated px-2.5 py-2 text-small shadow-overlay"
            style={{
              left: hover.x,
              top: hover.y,
              transform: hover.below ? "translate(-50%,0)" : "translate(-50%,-100%)",
            }}
          >
            <div className="font-medium text-primary tnum">
              {hover.date} · {number.format(hover.count)} 条
            </div>
            {hover.senders.length ? (
              <ul className="mt-1 space-y-0.5 text-secondary">
                {hover.senders.map((s) => (
                  <li key={s.name} className="flex items-center gap-2">
                    <span className="max-w-40 truncate" title={s.name}>
                      {s.name || "未知成员"}
                    </span>
                    <span className="ml-auto text-tertiary tnum">{number.format(s.messages)} 条</span>
                  </li>
                ))}
              </ul>
            ) : (
              <div className="mt-1 text-tertiary">没有可归到成员的消息</div>
            )}
          </div>
        )}
      </div>
      <div className="mt-2 flex flex-wrap items-center gap-x-3 gap-y-1 text-small text-secondary tnum">
        <span>{hover ? `${hover.date} · ${number.format(hover.count)} 条` : "每格代表一天"}</span>
        {max > 0 && (
          <span className="ml-auto flex items-center gap-2">
            0
            <span className="flex gap-1" aria-hidden="true">
              {[0, 0.25, 0.5, 0.75, 1].map((opacity) => (
                <span key={opacity} className="size-3.5 rounded-sm bg-line"
                  style={opacity ? { background: `rgb(var(--accent) / ${opacity})` } : undefined} />
              ))}
            </span>
            {number.format(max)} 条
          </span>
        )}
      </div>
    </section>
  );
}

function Breakdown({
  title,
  rows,
  total,
  ranked,
}: {
  title: string;
  rows: (Rank & { detail?: string })[];
  total: number;
  ranked?: boolean;
}) {
  return (
    <Panel className="min-w-0 p-5">
      <h3 className="mb-4 text-subhead">{title}</h3>
      <ol className="max-h-60 space-y-3 overflow-y-auto pr-1 text-small">
        {rows.map(({ name, detail, messages }, i) => (
          <li key={i}>
            <div className="mb-1 flex items-baseline gap-2">
              {ranked && <span className="text-micro text-accent-hover tnum">{pad(i + 1)}</span>}
              <span className="truncate" title={name}>
                {name || "未知成员"}
              </span>
              {detail && (
                <span className="truncate text-micro text-secondary" title={detail}>
                  {detail}
                </span>
              )}
              <span className="ml-auto shrink-0 tnum">{number.format(messages)} 条</span>
              <span className="w-14 shrink-0 text-right text-secondary tnum">{share(messages, total)}</span>
            </div>
            <div className="h-1.5 overflow-hidden rounded-full bg-line">
              <div
                className="h-full rounded-full bg-accent/80"
                style={{ width: `${(messages / total) * 100}%` }}
              />
            </div>
          </li>
        ))}
      </ol>
    </Panel>
  );
}

function HourChart({ hours }: { hours: number[] }) {
  const peak = Math.max(...hours);
  const items = hours.map((count, i) => ({ count, hour: `${pad(i)}:00` }));
  const { resolved } = useTheme();
  const option = useMemo<ChartOption>(() => {
    const t = chartTokens();
    return {
      animation: false,
      grid: { left: 4, right: 10, top: 16, bottom: 0, containLabel: true },
      xAxis: {
        type: "category",
        data: items.map((i) => i.hour),
        axisTick: { show: false },
        axisLine: { show: false },
        axisLabel: { color: t.tertiary, fontSize: 11, interval: 3 },
      },
      yAxis: { type: "value", splitLine: { lineStyle: { color: t.border } } },
      tooltip: {
        ...chartTooltip(t),
        trigger: "axis",
        axisPointer: { type: "shadow", shadowStyle: { color: t.accentArea } },
        valueFormatter: (value: number) => `${number.format(value)} 条`,
      },
      series: [
        {
          type: "bar",
          name: "消息",
          barMaxWidth: 22,
          itemStyle: { borderRadius: [3, 3, 0, 0] },
          data: items.map((i) => ({
            value: i.count,
            itemStyle: { color: i.count === peak ? t.accent : t.accentSoft },
          })),
        },
      ],
    };
  }, [items, peak, resolved]);
  return (
    <Panel className="min-w-0 p-5">
      <h3 className="mb-4 text-subhead">聊天时段分布</h3>
      <div className="h-48">
        <EChart className="h-full" option={option} />
      </div>
    </Panel>
  );
}
