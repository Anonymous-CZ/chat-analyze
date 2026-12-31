import { GroupScope } from "../components/group-filter";
import { useQuery } from "@tanstack/react-query";
import { CalendarDays, ChevronLeft, ChevronRight, Flame, MessagesSquare, Users } from "lucide-react";
import { useMemo, useState } from "react";
import { chartTokens, chartTooltip, cssRGB, EChart, type ChartOption } from "../components/echart";
import { Button, EmptyState, Panel, Select, Spinner } from "../components/ui";
import { api } from "../lib/api";
import { movePeriod, summarize, type Footprint } from "../lib/footprint";
import { useApp } from "../lib/state";
import { useTheme } from "../lib/theme";
import { TimeSpentView } from "../components/time-spent-view";
import { ChangesView } from "../components/changes-view";

const fmt = new Intl.NumberFormat("zh-CN", { maximumFractionDigits: 2 });
type Period = { year: number; month: number };

export function FootprintRoute() {
  const { source, account } = useApp();
  const timezone = Intl.DateTimeFormat().resolvedOptions().timeZone;
  const params = { source, account, timezone };
  const [chosen, setPeriod] = useState<Period | null>(null);
  const [tab, setTab] = useState("关于我");
  const comparing = tab === "关系变化";
  const changes = useQuery({
    queryKey: ["insights", "footprintChanges", params],
    queryFn: ({ signal }) => api.footprintChanges(params, signal),
    enabled: comparing,
    staleTime: 5 * 60_000,
    retry: false,
  });
  const query = useQuery({
    enabled: !comparing,
    queryKey: ["insights", "footprint", params],
    queryFn: ({ signal }) => api.footprint(params, signal),
    staleTime: 5 * 60_000,
  });
  const months = useMemo(() => comparing
    ? changes.data?.flatMap(a => [a.first.slice(0, 7), a.last.slice(0, 7), ...Object.keys(a.groups),
      ...a.contacts.flatMap(c => Object.keys(c.months))]).sort() ?? []
    : Object.keys(query.data ?? {}).filter((s) => s.length === 7).sort(), [query.data, comparing, changes.data]);
  const latest = months.at(-1);
  const year = chosen?.year ?? (latest ? Number(latest.slice(0, 4)) : new Date().getFullYear());
  const month = chosen?.month ?? 0;
  const firstYear = Math.min(year, Number(months[0]?.slice(0, 4) ?? year));
  const lastYear = Math.max(year, Number(latest?.slice(0, 4) ?? year), comparing ? new Date().getFullYear() : year);
  const lastMonth = months.filter((s) => s.startsWith(year + "-")).at(-1);
  return (
    <section className="mx-auto grid w-full min-w-0 grid-cols-1 gap-4 px-3 py-4 sm:px-6 2xl:px-8" aria-label="足迹">
      <div className="flex flex-wrap items-center justify-between gap-3">
        <nav aria-label="足迹视图" className="flex flex-wrap items-center gap-x-4 gap-y-2 text-small">
          {["关于我", "时间投入", "关系变化"].map((name) => (
            <button key={name} type="button" aria-current={tab === name ? "page" : undefined}
              className="border-b-2 border-transparent px-1 py-2 text-secondary hover:text-primary aria-[current=page]:border-accent aria-[current=page]:font-semibold aria-[current=page]:text-accent-hover"
              onClick={() => setTab(name)}>
              {name}
            </button>
          ))}
        </nav>
        <div className="flex flex-wrap items-center gap-2">
          <div className="flex gap-1 rounded-md border border-line bg-panel p-1">
            {["按年", "按月"].map((label, i) => {
              const selected = !!i === !!month;
              return <Button key={label} size="sm" variant={selected ? "primary" : "ghost"} aria-pressed={selected}
                onClick={() => !selected && setPeriod({ year, month: i ? Number(lastMonth?.slice(5) ?? 1) : 0 })}>
                {label}
              </Button>;
            })}
          </div>
          <div className="flex items-center gap-1">
            <Button size="sm" className="px-2" aria-label={month ? "上个月" : "上一年"}
              disabled={year === firstYear && month <= 1} onClick={() => setPeriod(movePeriod(year, month, -1))}>
              <ChevronLeft size={16} />
            </Button>
            <Select aria-label="足迹年份" className="w-auto" value={year}
              onValueChange={nextValue => setPeriod({ year: Number(nextValue), month })}>
              {Array.from({ length: lastYear - firstYear + 1 }, (_, i) =>
                <option value={lastYear - i} key={i}>{lastYear - i} 年</option>)}
            </Select>
            {!!month && <Select aria-label="足迹月份" className="w-auto" value={month}
              onValueChange={nextValue => setPeriod({ year, month: Number(nextValue) })}>
              {Array.from({ length: 12 }, (_, i) => <option value={i + 1} key={i}>{i + 1} 月</option>)}
            </Select>}
            <Button size="sm" className="px-2" aria-label={month ? "下个月" : "下一年"}
              disabled={year === lastYear && (!month || month === 12)} onClick={() => setPeriod(movePeriod(year, month, 1))}>
              <ChevronRight size={16} />
            </Button>
          </div>
        </div>
      </div>
      <GroupScope />
      {comparing ? changes.isError ? (
        <div role="alert"><EmptyState title="无法加载互动变化" desc={changes.error.message}
          action={<Button onClick={() => changes.refetch()}>重试</Button>} /></div>
      ) : !changes.data ? <div role="status"><Spinner />正在本地汇总互动记录…</div>
        : <ChangesView key={JSON.stringify([source, account, year, month])} accounts={changes.data}
            year={year} month={month} timezone={timezone} />
      : query.isError ? (
        <div role="alert" className="py-16"><EmptyState title="无法加载个人足迹" desc={query.error.message}
          action={<Button onClick={() => query.refetch()}>重试</Button>} /></div>
      ) : !query.data ? (
        <div role="status" className="flex justify-center gap-2 py-16"><Spinner />正在本地汇总本人消息…</div>
      ) : !latest ? (
        <div className="py-16"><EmptyState title="没有可确认的本人消息"
          desc="当前来源或账号没有带本人标记的有效消息，请切换筛选或检查导入记录。" /></div>
      ) : tab === "时间投入" ? (
        <TimeSpentView footprint={query.data} params={params} year={year} month={month} />
      ) : <AboutMe data={query.data} year={year} month={month} timezone={timezone} />}
    </section>
  );
}

function AboutMe({ data, year, month, timezone }: Period & { data: Footprint; timezone: string }) {
  const { resolved } = useTheme();
  const [contacts, setContacts] = useState(false);
  const s = useMemo(() => summarize(data, year, month), [data, year, month]);
  const title = year + " 年" + (month ? " " + month + " 月" : "");
  const unit = contacts ? " 人" : " 条";
  const option = useMemo<ChartOption>(() => {
    const t = chartTokens();
    const color = contacts ? cssRGB("--success") : t.accent;
    return {
      animation: false,
      grid: { left: 4, right: 10, top: 20, bottom: 4, containLabel: true },
      tooltip: {
        ...chartTooltip(t), trigger: "axis", confine: true,
        axisPointer: { type: "shadow", shadowStyle: { color: t.accentArea } },
        valueFormatter: (n: number) => fmt.format(n) + unit,
      },
      xAxis: {
        type: "category", data: s.points.map((p) => p.date),
        axisLine: { lineStyle: { color: t.border } }, axisTick: { show: false },
        axisLabel: { color: t.secondary, hideOverlap: true,
          formatter: (v: string) => Number(v.slice(-2)) + (month ? "日" : "月") },
      },
      yAxis: {
        type: "value", minInterval: 1, min: 0, axisLabel: { color: t.secondary },
        splitLine: { lineStyle: { color: t.border, type: "dashed" } },
      },
      series: [{
        name: contacts ? "直接互动人数" : "发出消息", type: "bar", barMaxWidth: 56,
        data: s.points.map((p) => contacts ? p.contacts : p.messages),
        itemStyle: { color, borderRadius: [5, 5, 0, 0] },
      }],
    };
  }, [contacts, s, resolved, month, unit]);
  const average = s.total.messages / s.days;
  const cards = [
    { icon: MessagesSquare, title: "日均消息", value: (average > 0 && average < 0.01 ? "<0.01" : fmt.format(average)) + " 条", hint: "按完整周期 " + s.days + " 天计算" },
    { icon: CalendarDays, title: "活跃天数", value: s.active + " 天", hint: "占周期 " + fmt.format(s.active * 100 / s.days) + "%" },
    { icon: Users, title: "直接互动人数", value: fmt.format(s.total.contacts) + " 人", hint: "按周期内私聊对象去重" },
    { icon: Flame, title: "最长连续活跃", value: s.longest + " 天", hint: s.streakStart === s.streakEnd ? s.streakStart : s.streakStart + " 至 " + s.streakEnd },
  ];
  return (
    <>
      <Panel className="min-w-0 rounded-lg bg-gradient-to-br from-info/10 via-panel to-accent/10 p-5 sm:p-8">
        <div className="flex flex-wrap items-center justify-between gap-5">
          <div>
            <h1 className="text-subhead text-secondary">{title}，我发出了</h1>
            <div className="mt-2 flex flex-wrap items-baseline gap-2">
              <strong className="text-4xl font-semibold tracking-tight text-accent-hover tnum sm:text-5xl">{fmt.format(s.total.messages)}</strong>
              <span className="text-title">条消息</span>
            </div>
          </div>
          {s.active > 0 && <dl className="flex flex-wrap gap-x-12 gap-y-4">
            {s.peakMonth && <div>
              <dt className="text-small text-secondary">最活跃月份</dt>
              <dd className="my-1 text-title">{Number(s.peakMonth.date.slice(-2))} 月</dd>
              <dd className="text-small text-secondary">{fmt.format(s.peakMonth.messages)} 条</dd>
            </div>}
            <div>
              <dt className="text-small text-secondary">最活跃日期</dt>
              <dd className="my-1 text-title tnum">{s.peak}</dd>
              <dd className="text-small text-secondary">{fmt.format(s.peakCount)} 条</dd>
            </div>
          </dl>}
        </div>
        {!s.active && <p className="mt-4 text-small text-secondary">本周期没有本人发出的有效消息，可切换其他年份或月份。</p>}
      </Panel>
      <dl className="grid grid-cols-[repeat(auto-fit,minmax(min(100%,230px),1fr))] gap-4">
        {cards.map(({ icon: Icon, title, value, hint }) => (
          <div key={title} className="rounded-lg border border-line bg-panel p-4 sm:p-5">
            <dt className="flex items-center gap-2 text-small text-secondary"><Icon size={16} className="text-accent" />{title}</dt>
            <dd className="my-2 text-2xl font-semibold tnum">{value}</dd>
            <dd className="text-small text-secondary tnum">{hint || "暂无连续记录"}</dd>
          </div>
        ))}
      </dl>
      <Panel className="min-w-0 p-4 sm:p-6">
        <div className="mb-4 flex flex-wrap items-center justify-between gap-2">
          <h2 className="text-subhead">{month ? "每日足迹" : "每月足迹"}</h2>
          <div className="flex gap-1">
            {["消息量", "互动人数"].map((label, i) => (
              <Button key={label} size="sm" aria-pressed={contacts === !!i}
                variant={contacts === !!i ? "primary" : "ghost"} onClick={() => setContacts(!!i)}>{label}</Button>
            ))}
          </div>
        </div>
        <EChart className="h-64 overflow-hidden sm:h-80" option={option} />
        <p className="mt-2 text-small text-secondary">{contacts
          ? "按各时段独立去重。同一人在多个时段出现，周期总人数只计一次。"
          : "统计本人发出的有效消息，包含群聊。无消息的时段记为 0。"}</p>
      </Panel>
      <details className="text-small leading-relaxed text-secondary">
        <summary className="cursor-pointer text-accent-hover">统计口径 · {timezone}</summary>
        <p className="mt-2">只计已导入、带发送时间且索引标记为本人的消息，排除系统、撤回、通话和未知类型。按本地自然日统计，活跃日指至少发出一条消息。日均包含整个周期的零消息日，连续活跃不跨所选周期，峰值并列取最早。</p>
        <p>直接互动指本人向私聊对象发过消息，不要求对方回复。群聊成员不计入。按平台、账号和私聊会话 ID 去重，不依据名称合并。同一人使用不同账号可能分别计数。</p>
      </details>
    </>
  );
}
