import { useMemo, useState } from "react";
import { pad, sourceLabel } from "../lib/format";
import { useTheme } from "../lib/theme";
import { memberKey } from "../lib/type-stats";
import { summarizeTime, weekdays, type TimeCounts, type TimeStats } from "../lib/time-stats";
import { chartTokens, chartTooltip, EChart, type ChartOption } from "./echart";
import { EmptyState, Panel, Select } from "./ui";

const number = new Intl.NumberFormat("zh-CN", { maximumFractionDigits: 2 });
const format = (n: number) => n > 0 && n < 0.01 ? "<0.01" : number.format(n);
const hours = Array.from({ length: 24 }, (_, i) => pad(i) + ":00");

export function TimeView({ data, timezone }: { data: TimeStats; timezone: string }) {
  const [key, setKey] = useState("");
  const member = data.members.find((m) => memberKey(m) === key);
  const current = member ?? data.all;
  const summary = useMemo(() => summarizeTime(current, data.start, data.end), [current, data.start, data.end]);
  if (!summary) return (
    <div className="py-16">
      <EmptyState title="当前范围没有带时间的消息" desc="请调整日期或选择其他会话。" />
    </div>
  );
  const unknown = data.all.messages - data.members.reduce((sum, m) => sum + m.messages, 0);
  const { days, active, peak, weekend, week, months } = summary;
  const cards = [
    ["活跃天数", format(active) + " 天", "共 " + format(days) + " 个自然日"],
    ["活跃率", format(active / days * 100) + "%", "活跃天数 ÷ 自然日数"],
    ["日均消息", format(current.messages / days) + " 条", "计入零消息日"],
    ["最活跃日期", peak, format(current.daily[peak]) + " 条消息"],
    ["周末消息占比", format(weekend / current.messages * 100) + "%", "周六、周日共 " + format(weekend) + " 条"],
  ];
  return (
    <div className="grid min-w-0 grid-cols-1 gap-4">
      <Panel className="min-w-0 bg-gradient-to-br from-info/5 via-panel to-accent/5 p-4 sm:p-6">
        <div className="mb-5 flex flex-wrap items-center justify-between gap-3">
          <div>
            <h3 className="text-subhead">时间概况 · {format(current.messages)} 条消息</h3>
            <p className="mt-1 text-small text-secondary tnum">{data.start} 至 {data.end} · {timezone}</p>
          </div>
          <Select aria-label="时间统计成员" className="min-w-0 max-w-full sm:w-80"
            value={member ? key : ""} onValueChange={nextValue => setKey(nextValue)}>
            <option value="">全部成员 · {format(data.all.messages)} 条</option>
            {data.members.map((m) => (
              <option key={memberKey(m)} value={memberKey(m)}>
                {m.name || m.sender}{!m.self && m.name ? " (" + m.sender + ")" : ""} · {sourceLabel(m.source)} / {m.account} · {format(m.messages)} 条
              </option>
            ))}
          </Select>
        </div>
        <dl className="grid grid-cols-[repeat(auto-fit,minmax(min(100%,170px),1fr))] gap-3">
          {cards.map(([title, value, hint]) => (
            <div key={title} className="rounded-lg border border-line bg-panel p-4">
              <dt className="text-small text-secondary">{title}</dt>
              <dd className="my-1 text-title tnum">{value}</dd>
              <dd className="text-small text-secondary">{hint}</dd>
            </div>
          ))}
        </dl>
        <details className="mt-4 text-small leading-relaxed text-secondary">
          <summary className="cursor-pointer text-accent-hover">统计口径</summary>
          <p className="mt-2">统计有发送时间的全部消息类型。按上方时区划分日期与小时，夏令时回拨重复的小时合并统计。无可靠身份的 {format(unknown)} 条消息只计入全部成员。</p>
          <p>筛选日期包含首尾。全部时间取当前范围内所有成员首末消息之间的自然日，切换成员不改变分母。日均为消息数除以自然日数。每天至少一条计为活跃，并列高峰取最早日期。</p>
          <p>周末占比为周六、周日消息数除以当前选择的全部消息数。未覆盖的星期用“—”表示，覆盖范围内无消息计为 0。</p>
        </details>
      </Panel>
      <div className="grid grid-cols-[repeat(auto-fit,minmax(min(100%,360px),1fr))] gap-4">
        <TimeChart title="小时分布" labels={hours} counts={summary.hours} />
        <TimeChart title="星期分布" labels={weekdays} counts={week} />
      </div>
      <TimeChart title="月度趋势" labels={months.map((m) => m.month)} counts={months.map((m) => m.count)} trend />
      <WeekGrid key={key} slots={current.slots} week={week} />
    </div>
  );
}

function TimeChart({ title, labels, counts, trend = false }: {
  title: string;
  labels: string[];
  counts: (number | null)[];
  trend?: boolean;
}) {
  const { resolved } = useTheme();
  const option = useMemo<ChartOption>(() => {
    const t = chartTokens();
    const zoom = trend && counts.length > 12;
    return {
      animation: false,
      grid: { left: 4, right: 10, top: 18, bottom: zoom ? 50 : 4, containLabel: true },
      xAxis: {
        type: "category", data: labels,
        axisLine: { lineStyle: { color: t.border } }, axisTick: { show: false },
        axisLabel: {
          color: t.secondary, hideOverlap: true, fontSize: 11,
          formatter: (s: string) => s.replace(":00", ""),
        },
      },
      yAxis: {
        type: "value", min: 0, minInterval: 1, axisLabel: { color: t.secondary },
        splitLine: { lineStyle: { color: t.border, type: "dashed" } },
      },
      tooltip: {
        ...chartTooltip(t), trigger: "axis", confine: true,
        axisPointer: trend ? { type: "line" } : { type: "shadow", shadowStyle: { color: t.accentArea } },
        valueFormatter: (n: number | null) => n == null || !Number.isFinite(n) ? "—" : format(n) + " 条",
      },
      dataZoom: zoom ? [{
        type: "slider", bottom: 6, height: 26, minValueSpan: 1, brushSelect: false,
        borderColor: t.border, fillerColor: t.accentArea, textStyle: { color: t.secondary },
        handleStyle: { color: t.panel, borderColor: t.accent },
      }] : [],
      series: [{
        name: "消息数", type: trend ? "line" : "bar", data: counts,
        barMaxWidth: 44, symbol: "circle", symbolSize: 7, showSymbol: counts.length <= 36,
        itemStyle: { color: t.accent, borderRadius: [4, 4, 0, 0] },
        areaStyle: trend ? { color: t.accentArea } : undefined,
      }],
    };
  }, [resolved, labels, counts, trend]);
  return (
    <Panel className="min-w-0 p-4 sm:p-6">
      <h3 className="mb-3 text-subhead">{title}</h3>
      <EChart className={trend ? "h-64 overflow-hidden" : "h-52 overflow-hidden"} option={option} />
      {!trend && counts.includes(null) && <p className="mt-2 text-small text-secondary">
        范围未覆盖 {labels.filter((_, i) => counts[i] == null).join("、")}
      </p>}
    </Panel>
  );
}

function WeekGrid({ slots, week }: { slots: TimeCounts["slots"]; week: (number | null)[] }) {
  const [selected, setSelected] = useState<number | null>(null);
  const [hover, setHover] = useState<number | null>(null);
  const values = Array.from({ length: 168 }, (_, i) => week[Math.floor(i / 24)] === null ? null : slots[i] ?? 0);
  const max = Math.max(...Object.values(slots));
  const label = (i: number) => weekdays[Math.floor(i / 24)] + " " + hours[i % 24] + "–" + pad(i % 24 + 1)
    + ":00 · " + (values[i] === null ? "范围外" : format(values[i]!) + " 条");
  return (
    <Panel className="min-w-0 p-4 sm:p-6">
      <div className="mb-4 flex flex-wrap items-center justify-between gap-2">
        <h3 className="text-subhead">星期 × 小时热力图</h3>
        <span className="text-small font-medium text-accent-hover tnum" aria-live="polite">
          {label(hover ?? selected ?? values.indexOf(max))}
        </span>
      </div>
      <div className="grid grid-cols-[3rem_minmax(0,1fr)] items-start text-center text-small tnum">
        <div className="grid grid-rows-[1.5rem_repeat(7,2rem)] items-center gap-1 py-1 font-medium">
          <span aria-hidden="true" />
          {weekdays.map((day) => <span key={day}>{day}</span>)}
        </div>
        <div className="overflow-x-auto pb-1">
          <div className="grid min-w-[660px] grid-cols-[repeat(24,minmax(0,1fr))] grid-rows-[1.5rem_repeat(7,2rem)] items-center gap-1 p-1">
            {hours.map((h) => <span key={h} className="text-secondary">{h.slice(0, 2)}</span>)}
            {weekdays.map((day, d) => (
              <div key={day} className="contents">
                {hours.map((hour, h) => {
                  const i = d * 24 + h;
                  const n = values[i];
                  if (n === null) return <span key={hour} className="text-tertiary">—</span>;
                  return (
                    <button key={hour} type="button" aria-label={label(i)} aria-pressed={selected === i}
                      onClick={() => setSelected(i)} onMouseEnter={() => setHover(i)} onMouseLeave={() => setHover(null)}
                      onFocus={() => setHover(i)} onBlur={() => setHover(null)}
                      className="h-8 rounded bg-line hover:ring-1 hover:ring-accent aria-pressed:ring-2 aria-pressed:ring-accent aria-pressed:ring-offset-1 aria-pressed:ring-offset-panel"
                      style={n ? { backgroundColor: "rgb(var(--accent) / " + (0.2 + 0.8 * Math.sqrt(n / max)) + ")" } : undefined}
                    />
                  );
                })}
              </div>
            ))}
          </div>
        </div>
      </div>
      <div className="mt-2 flex flex-wrap items-center justify-between gap-2 text-small text-secondary">
        <span>点选格子查看条数 · — 范围外</span>
        <span className="flex items-center gap-2">0<span className="h-2 w-24 rounded bg-gradient-to-r from-line via-accent/50 to-accent" />{format(max)} 条</span>
      </div>
    </Panel>
  );
}
