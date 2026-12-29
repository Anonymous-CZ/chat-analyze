import { useLayoutEffect, useRef, useState } from "react";
import { CalendarDays, Clock3, Flame, Moon } from "lucide-react";
import { dayKey, formatDateTime, sourceLabel } from "../lib/format";
import { elapsed, spanDays, summarize, type JourneyData, type Month, type NodeMessage } from "../lib/journey";
import { EmptyState, Panel } from "./ui";

const count = new Intl.NumberFormat("zh-CN");
const compact = new Intl.NumberFormat("zh-CN", { notation: "compact", maximumFractionDigits: 1 });
const date = (ms: number) => dayKey(new Date(ms).toISOString());
const time = (ms: number) => formatDateTime(new Date(ms).toISOString());
const origin = (msg: NodeMessage) => sourceLabel(msg.source) + " · " + msg.session;
const monthLabel = (m: Month) => m.month + " · " + count.format(m.messages) + " 条 · 活跃 " + m.days + " 天";

export function Journey({ data, from, to }: { data: JourneyData; from: number; to: number }) {
  const range = from || to ? date(from) + " 至 " + date(to) : "全部时间";
  if (!data.messages) return (
    <div className="py-16">
      <EmptyState title="当前范围没有可统计的消息"
        desc={range + " · 请调整日期或会话。未注明时间的记录、系统、撤回、通话和未知类型不计入历程。"} />
    </div>
  );
  const { first, last, longest, silence, months } = data;
  const { years, span, activeDays, peak } = summarize(months);
  const start = date(first.at);
  const end = date(last.at);
  const single = data.messages === 1;
  const duration = longest.messages === 1 ? "单条消息" : elapsed(longest.end - longest.start);
  const cards = [
    { title: "活跃月份", icon: CalendarDays, value: months.length + " / " + span + " 个月", note: "活跃 " + count.format(activeDays) + " 天" },
    { title: "最热闹月份", icon: Flame, value: peak.month, note: count.format(peak.messages) + " 条 · 活跃 " + peak.days + " 天" },
    { title: "最长对话段", icon: Clock3, value: duration, note: date(longest.start) + " · " + count.format(longest.messages) + " 条" },
    { title: "最长沉默", icon: Moon, value: silence ? elapsed(silence.end - silence.start) : "—",
      note: silence ? silence.last.sender + " 再次发言" : single ? "仅一条消息" : "没有超过 24 小时的间隔" },
  ];
  return (
    <div className="grid min-w-0 grid-cols-1 gap-4">
      <Panel className="min-w-0 bg-gradient-to-br from-info/5 via-panel to-accent/5 p-4 sm:p-6">
        <div className="flex flex-wrap items-start justify-between gap-3">
          <div>
            <h3 className="text-small text-secondary">实际记录跨度</h3>
            <div className="my-1 flex flex-wrap items-baseline gap-x-3">
              <strong className="text-3xl font-semibold tnum">{count.format(spanDays(start, end))} 天</strong>
              <span className="text-small text-secondary tnum">{start} 至 {end} · {count.format(data.messages)} 条有效消息</span>
            </div>
          </div>
          <span className="rounded-md bg-inset px-3 py-2 text-small text-secondary tnum">筛选范围　{range}</span>
        </div>
        <div className="mt-5 grid grid-cols-[repeat(auto-fit,minmax(min(100%,210px),1fr))] gap-3">
          {cards.map(({ title, icon: Icon, value, note }) => (
            <div key={title} className="min-w-0 rounded-lg border border-line bg-panel p-4">
              <div className="flex items-center gap-2 text-small text-secondary">
                <Icon size={16} className="text-accent" />{title}
              </div>
              <div className="my-1 text-title tnum">{value}</div>
              <div className="truncate text-small text-secondary" title={note}>{note}</div>
            </div>
          ))}
        </div>
        <details className="mt-4 text-small leading-relaxed text-secondary">
          <summary className="cursor-pointer text-accent-hover">统计口径</summary>
          <p className="mt-2">实际跨度从筛选后首条到末条，按本地自然日计入首尾。活跃日、月按有消息的日期去重。排除缺失时间、系统、撤回、通话和未知类型。</p>
          <p>在同一平台、账号和原始会话内，相邻消息间隔超过 30 分钟另起一段，跨日不拆分。按持续时间选最长段，时长相同时优先消息更多的段。仅将超过 24 小时的间隔计为沉默。</p>
          <p>群聊按全体成员发言统计。融合及全局视图合计消息量，各会话独立计算对话与沉默。并列高峰取最早月份。</p>
        </details>
      </Panel>
      <Footprint years={years} peak={peak} />
      <div className="grid grid-cols-[repeat(auto-fit,minmax(min(100%,400px),1fr))] items-start gap-4">
        <Milestones data={data} peak={peak} />
        <Panel className="min-w-0 p-4 sm:p-6">
          <h3 className="mb-3 text-subhead">年度汇总</h3>
          <ol className="divide-y divide-line">
            {years.map((y) => (
              <li key={y.year} className="py-3 tnum">
                <div className="flex flex-wrap justify-between gap-1 font-medium">
                  <span>{y.year} 年</span><span>{count.format(y.messages)} 条</span>
                </div>
                <div className="my-2 h-1.5 rounded-full bg-line">
                  <div className="h-full rounded-full bg-accent" style={{ width: y.messages / data.messages * 100 + "%" }} />
                </div>
                <div className="flex flex-wrap justify-between gap-x-3 text-small text-secondary">
                  {y.busiest ? <>
                    <span>活跃 {y.active} 个月 · {y.days} 天</span>
                    <span>高峰 {Number(y.busiest.month.slice(5))} 月 · {count.format(y.busiest.messages)} 条</span>
                  </> : "全年无消息"}
                </div>
              </li>
            ))}
          </ol>
        </Panel>
      </div>
    </div>
  );
}

function Footprint({ years, peak }: { years: ReturnType<typeof summarize>["years"]; peak: Month }) {
  const [chosen, choose] = useState(peak.month);
  const [hover, setHover] = useState<string | null>(null);
  const scroller = useRef<HTMLDivElement>(null);
  const selected = useRef<HTMLButtonElement>(null);
  useLayoutEffect(() => {
    const box = scroller.current;
    const cell = selected.current;
    if (!box || !cell) return;
    // 只移动网格自身，避免切换会话时把整页滚到足迹区域。
    const reveal = () => {
      const left = cell.getBoundingClientRect().left - box.getBoundingClientRect().left;
      if (left < 64 || left + cell.offsetWidth > box.clientWidth)
        box.scrollLeft += left - (box.clientWidth - cell.offsetWidth) / 2;
    };
    reveal();
    const observer = new ResizeObserver(reveal);
    observer.observe(box);
    return () => observer.disconnect();
  }, [chosen]);
  const current = years.flatMap((y) => y.cells).find((m) => m?.month === (hover ?? chosen)) ?? peak;
  return (
    <Panel className="min-w-0 p-4 sm:p-6">
      <div className="mb-4 flex flex-wrap items-center justify-between gap-2">
        <h3 className="text-subhead">每月消息足迹</h3>
        <span className="text-small font-medium text-accent-hover tnum" aria-live="polite">{monthLabel(current)}</span>
      </div>
      <div ref={scroller} className="overflow-x-auto pb-1">
        <div className="grid min-w-[700px] grid-cols-[3.5rem_repeat(12,minmax(0,1fr))] items-center gap-1.5 p-1 text-center text-small tnum"
          onMouseLeave={() => setHover(null)}>
          <span />
          {Array.from({ length: 12 }, (_, i) => <span key={i} className="text-secondary">{i + 1}月</span>)}
          {years.map((y) => (
            <div className="contents" key={y.year}>
              <span className="sticky left-0 z-10 rounded bg-panel py-2 font-medium">{y.year}</span>
              {y.cells.map((m, i) => {
                if (!m) return <span key={i} className="text-tertiary">—</span>;
                const intensity = Math.sqrt(m.messages / peak.messages);
                return (
                  <button key={i} type="button" aria-label={monthLabel(m)} aria-pressed={m.month === chosen}
                    ref={m.month === chosen ? selected : undefined}
                    onMouseEnter={() => setHover(m.month)} onMouseLeave={() => setHover(null)}
                    onClick={() => choose(m.month)}
                    className="h-10 rounded-md bg-inset font-medium hover:ring-1 hover:ring-accent aria-pressed:ring-2 aria-pressed:ring-accent aria-pressed:ring-offset-1 aria-pressed:ring-offset-panel"
                    style={m.messages ? { backgroundColor: "rgb(var(--accent) / " + (0.1 + intensity * 0.42) + ")" } : undefined}>
                    {compact.format(m.messages)}
                  </button>
                );
              })}
            </div>
          ))}
        </div>
      </div>
      <div className="mt-2 flex flex-wrap items-center justify-between gap-2 text-small text-secondary">
        <span>点选月份查看明细　·　0 无消息　·　— 跨度外</span>
        <span className="flex items-center gap-2">少<span className="h-2 w-20 rounded bg-gradient-to-r from-accent/10 to-accent/50" />多</span>
      </div>
    </Panel>
  );
}

function Milestones({ data, peak }: { data: JourneyData; peak: Month }) {
  const { first, last, longest, silence } = data;
  const message = (m: NodeMessage, title: string) => ({
    title, when: time(m.at), detail: origin(m) + " · " + m.sender, preview: m.preview,
  });
  const events = [message(first, data.messages === 1 ? "唯一一条消息" : "首条消息")];
  if (data.messages > 1) {
    const middle = [{
      title: "最热闹月份", when: peak.month, detail: count.format(peak.messages) + " 条消息 · 活跃 " + peak.days + " 天", preview: "",
    }];
    if (longest.messages > 1) middle.push({
      title: "最长对话段", when: time(longest.start) + " 至 " + time(longest.end),
      detail: origin(longest.last) + " · " + elapsed(longest.end - longest.start) + " · " + count.format(longest.messages) + " 条", preview: "",
    });
    if (silence) middle.push({
      title: "沉默后再次发言", when: time(silence.end),
      detail: origin(silence.last) + " · 自 " + time(silence.start) + " 起间隔 " + elapsed(silence.end - silence.start)
        + " · " + silence.last.sender, preview: silence.last.preview,
    });
    events.push(...middle.sort((a, b) => a.when.localeCompare(b.when)), message(last, "末条消息"));
  }
  return (
    <Panel className="min-w-0 p-4 sm:p-6">
      <h3 className="mb-5 text-subhead">关键节点</h3>
      <ol className="ml-1">
        {events.map((event) => (
          <li key={event.title} className="relative border-l border-line pb-5 pl-5 last:border-transparent last:pb-0">
            <span className="absolute -left-1.5 top-1 size-3 rounded-full border-2 border-panel bg-accent" />
            <div className="flex flex-wrap items-baseline justify-between gap-x-2">
              <strong className="text-body font-medium">{event.title}</strong>
              <span className="text-small text-secondary tnum">{event.when}</span>
            </div>
            <div className="mt-1 break-words text-small text-secondary">{event.detail}</div>
            {event.preview && <p className="mt-2 whitespace-pre-wrap break-words rounded-md bg-inset px-3 py-2 text-small">{event.preview}</p>}
          </li>
        ))}
      </ol>
    </Panel>
  );
}
