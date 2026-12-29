import { useQuery } from "@tanstack/react-query";
import { useMemo } from "react";
import { api } from "../lib/api";
import type { Footprint } from "../lib/footprint";
import { useTheme } from "../lib/theme";
import { weekdays } from "../lib/time-stats";
import { formatDuration, summarizeSpent, totalMs, type Duration } from "../lib/time-spent";
import { chartTokens, chartTooltip, cssRGB, EChart, type ChartOption } from "./echart";
import { Button, EmptyState, Panel, Spinner } from "./ui";

type Props = {
  footprint: Footprint;
  params: { source: string; account: string; timezone: string };
  year: number;
  month: number;
};

export function TimeSpentView({ footprint, params, year, month }: Props) {
  const query = useQuery({
    queryKey: ["insights", "footprintTime", params],
    queryFn: ({ signal }) => api.footprintTime(params, signal),
    staleTime: 5 * 60_000,
  });
  const s = useMemo(() => query.data && summarizeSpent(query.data, footprint, year, month),
    [query.data, footprint, year, month]);
  if (query.isError) return (
    <div role="alert" className="py-16">
      <EmptyState title="无法加载时间投入" desc={query.error.message}
        action={<Button onClick={() => query.refetch()}>重试</Button>} />
    </div>
  );
  if (!s) return <div role="status" className="flex justify-center gap-2 py-16"><Spinner />正在合并聊天时段…</div>;
  const total = totalMs(s.total);
  const title = year + " 年" + (month ? " " + month + " 月" : "");
  const privateShare = total ? 100 * s.total.privateMs / total : 0;
  return (
    <>
      <Panel className="min-w-0 rounded-lg bg-gradient-to-br from-info/10 via-panel to-accent/10 p-5 sm:p-8">
        <div className="grid grid-cols-[repeat(auto-fit,minmax(min(100%,330px),1fr))] items-center gap-6">
          <div>
            <h1 className="text-subhead text-secondary">{title} · 我的聊天时间</h1>
            <div className="my-2 flex flex-wrap items-baseline gap-2">
              <strong className="text-3xl font-semibold tracking-tight text-accent-hover tnum sm:text-4xl">
                {total ? formatDuration(total) : "暂无可估算时长"}
              </strong>
              {!!total && <span className="text-small text-secondary">估算时长</span>}
            </div>
            <p className="text-small text-secondary">由本人发出的相邻消息估算，不代表实际屏幕使用时长。</p>
          </div>
          <div className="min-w-0">
            <h2 className="text-subhead">私聊与群聊构成</h2>
            <div className="my-3 flex h-3 overflow-hidden rounded-full bg-line">
              {!!total && <>
                <div className="bg-accent" style={{ width: privateShare + "%" }} />
                <div className="flex-1 bg-success" />
              </>}
            </div>
            <dl className="grid gap-2 text-small tnum">
              {[s.total.privateMs, s.total.groupMs].map((ms, i) => (
                <div key={i} className="flex flex-wrap items-center justify-between gap-x-2">
                  <dt className="flex items-center gap-2">
                    <span className={"size-2.5 rounded-full " + (i ? "bg-success" : "bg-accent")} />
                    {i ? "群聊" : "私聊"}
                  </dt>
                  <dd>{total ? formatDuration(ms) + " · " + (100 * ms / total).toFixed(1) + "%" : "—"}</dd>
                </div>
              ))}
            </dl>
          </div>
        </div>
        {!total && <p role="status" className="mt-4 text-small text-secondary">
          {s.active ? "本周期没有符合条件的相邻消息，单条消息与长间隔不计时。" : "本周期没有本人发出的有效消息，请切换日期或账号。"}
        </p>}
        <details className="mt-4 text-small leading-relaxed text-secondary">
          <summary className="cursor-pointer text-accent-hover">估算方法 · 5 分钟间隔 · {params.timezone}</summary>
          <p className="mt-2">仅统计有本人标记、带发送时间的有效私聊与群聊消息。同一平台、账号和原始会话内，相邻两条本人消息相隔超过 0 且不超过 5 分钟时，计入实际间隔。单条、同一时刻及更长间隔不补时。</p>
          <p>跨午夜按当地日期拆分，翻页只计所选周期内的部分。多个会话重叠只计一次，私聊与群聊重合的时间各分一半。</p>
          <p>活跃日与“关于我”一致，包括只发一条消息的日期。活跃日均为去重总时长除以全部活跃日。最高投入日并列取最早。图中的零值表示未测得符合规则的区间。</p>
        </details>
      </Panel>
      <dl className="grid grid-cols-[repeat(auto-fit,minmax(min(100%,230px),1fr))] gap-4">
        {[
          ["活跃日均", total && s.average !== null ? formatDuration(s.average) : "—", "按 " + s.active + " 个活跃日计算"],
          ["可估算天数", s.measured + " 天", "有符合条件的聊天区间"],
          ["最高投入日", s.peak || "—", s.peak ? formatDuration(s.peakMs) : "没有可比较的时长"],
        ].map(([name, value, note]) => (
          <div key={name} className="rounded-lg border border-line bg-panel p-4 sm:p-5">
            <dt className="text-small text-secondary">{name}</dt>
            <dd className="my-2 text-title tnum">{value}</dd>
            <dd className="text-small text-secondary">{note}</dd>
          </div>
        ))}
      </dl>
      {!!total && <>
        <DurationChart title={month ? "每日趋势" : "月度趋势"} values={s.trend}
          labels={s.trend.map((p) => p.date)} suffix={month ? "日" : "月"} />
        <DurationChart title="星期分布" values={s.week} labels={weekdays} />
      </>}
    </>
  );
}

function DurationChart({ title, values, labels, suffix }: {
  title: string;
  values: Duration[];
  labels: string[];
  suffix?: string;
}) {
  const { resolved } = useTheme();
  const max = Math.max(...values.map(totalMs));
  const [unit, divisor] = max >= 3600000 ? ["小时", 3600000] as const
    : max >= 60000 ? ["分钟", 60000] as const : ["秒", 1000] as const;
  const option = useMemo<ChartOption>(() => {
    const t = chartTokens();
    return {
      animation: false,
      grid: { left: 4, right: 8, top: 16, bottom: 4, containLabel: true },
      tooltip: {
        ...chartTooltip(t), confine: true, trigger: "axis",
        axisPointer: { type: "shadow", shadowStyle: { color: t.accentArea } },
        valueFormatter: (v: number) => formatDuration(Math.round(v * divisor * 2) / 2),
      },
      xAxis: {
        type: "category", data: labels, axisTick: { show: false },
        axisLine: { lineStyle: { color: t.border } },
        axisLabel: { color: t.secondary, hideOverlap: true,
          formatter: (v: string) => suffix ? Number(v.slice(-2)) + suffix : v },
      },
      yAxis: {
        type: "value", min: 0, axisLabel: { color: t.secondary },
        splitLine: { lineStyle: { color: t.border, type: "dashed" } },
      },
      series: (["privateMs", "groupMs"] as const).map((key, i) => ({
        name: i ? "群聊" : "私聊", type: "bar", stack: "duration", barMaxWidth: 52,
        data: values.map((v) => v[key] / divisor),
        itemStyle: { color: i ? cssRGB("--success") : t.accent },
      })),
    };
  }, [values, labels, suffix, resolved, divisor]);
  return (
    <Panel className="min-w-0 p-4 sm:p-6">
      <div className="mb-4 flex flex-wrap items-center justify-between gap-2">
        <h2 className="text-subhead">{title} <span className="text-small text-secondary">（{unit}）</span></h2>
        <span className="flex items-center gap-2 text-small text-secondary">
          <span className="size-2.5 rounded-full bg-accent" />私聊
          <span className="ml-2 size-2.5 rounded-full bg-success" />群聊
        </span>
      </div>
      <EChart className="h-56 overflow-hidden sm:h-64" option={option} />
    </Panel>
  );
}
