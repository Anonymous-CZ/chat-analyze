import { GroupScope } from "../components/group-filter";
import { useQuery } from "@tanstack/react-query";
import { ArrowRight, Database, Download, MessagesSquare, RefreshCw, Users } from "lucide-react";
import { useMemo } from "react";
import { api } from "../lib/api";
import { formatCount, formatSize, formatTime } from "../lib/format";
import { useApp } from "../lib/state";
import { useTheme } from "../lib/theme";
import { cn } from "../lib/utils";
import { CHART_COLORS, chartTooltip, chartTokens, EChart, type ChartOption } from "../components/echart";
import { Badge, Button, EmptyState, Panel, Spinner } from "../components/ui";

export function OverviewRoute() {
  const { source, account, navigate, setCurrent, setSource, setAccount } = useApp();

  const q = useQuery({
    queryKey: ["overview", source, account],
    queryFn: () => api.overview({ source: source || undefined, account: account || undefined }),
  });

  const sync = useQuery({ queryKey: ["accounts"], queryFn: api.accounts });
  const ov = q.data;

  // 跨度大时（例如 7 年 84 个月）标签只显示「年-月」太挤，这里用简写：
  // 只在 1 月或第一个点标年份，其余标月份，X 轴的 interval 由 ECharts 控制间距。
  const monthly = useMemo(() => {
    const list = ov?.monthly ?? [];
    return list.map((m) => ({
      ...m,
      // 统一用「年-月」短格式：混用「2020年1月」和「7月」会让轴看起来像乱序。
      label: `${m.month.slice(2, 4)}-${m.month.slice(5)}`,
    }));
  }, [ov]);
  const kinds = useMemo(() => (ov?.kinds ?? []).filter((k) => k.count > 0).slice(0, 6), [ov]);
  const { resolved } = useTheme();
  const monthlyOption = useMemo<ChartOption>(() => {
    const t = chartTokens();
    return {
      animation: false,
      grid: { left: 4, right: 10, top: 12, bottom: 0, containLabel: true },
      xAxis: {
        type: "category",
        data: monthly.map((m) => m.label),
        axisTick: { show: false },
        axisLine: { lineStyle: { color: t.border } },
        axisLabel: {
          color: t.tertiary,
          fontSize: 11,
          interval: Math.max(0, Math.ceil(monthly.length / 9) - 1),
        },
      },
      yAxis: { type: "value", splitLine: { lineStyle: { color: t.border } } },
      tooltip: {
        ...chartTooltip(t),
        trigger: "axis",
        axisPointer: { type: "shadow", shadowStyle: { color: t.accentArea } },
        valueFormatter: (value: number) => formatCount(value),
      },
      series: [
        {
          type: "bar",
          name: "消息",
          data: monthly.map((m) => m.count),
          barMaxWidth: 36,
          itemStyle: {
            borderRadius: [3, 3, 0, 0],
            color: {
              type: "linear",
              x: 0,
              y: 0,
              x2: 0,
              y2: 1,
              colorStops: [
                { offset: 0, color: "#818CF8" },
                { offset: 1, color: "#4F46E5" },
              ],
            },
          },
        },
      ],
    };
  }, [monthly, resolved]);
  const kindsOption = useMemo<ChartOption>(() => {
    const t = chartTokens();
    return {
      animation: false,
      tooltip: {
        ...chartTooltip(t),
        trigger: "item",
        valueFormatter: (value: number) => `${formatCount(value)} 条`,
      },
      series: [
        {
          type: "pie",
          radius: ["44", "66"],
          center: ["50%", "50%"],
          padAngle: 2,
          itemStyle: { borderColor: "transparent", borderWidth: 0 },
          label: { show: false },
          data: kinds.map((k, i) => ({
            name: k.label,
            value: k.count,
            itemStyle: { color: CHART_COLORS[i % CHART_COLORS.length] },
          })),
        },
      ],
    };
  }, [kinds, resolved]);

  if (q.isLoading) {
    return (
      <div className="flex h-full items-center justify-center">
        <Spinner className="h-5 w-5" />
      </div>
    );
  }

  if (!ov) return null;

  // 空结果有两种完全不同的原因，不能混成一个提示：
  //   1. 真的没有任何归档 → 引导去导出；
  //   2. 只是当前筛选（来源/账号）没有数据 → 引导清除筛选。
  if (ov.messages === 0) {
    const hasAny = (sync.data?.accounts?.length ?? 0) > 0;
    return (
      <div className="h-full">
        <GroupScope />
        <EmptyState
          title={hasAny ? "当前筛选下没有消息" : "还没有数据"}
          desc={
            hasAny
              ? `已选：${source || "全部来源"} / ${account || "全部账号"}。换一个来源，或清除筛选看全部数据。`
              : "点下面的按钮，程序会列出本机可导出的账号，勾选后一键导出。"
          }
          action={
            <div className="flex gap-2">
              {hasAny ? (
                <Button
                  variant="primary"
                  size="sm"
                  onClick={() => {
                    setSource("");
                    setAccount("");
                  }}
                >
                  清除筛选
                </Button>
              ) : (
                <Button variant="primary" size="sm" onClick={() => navigate("export")}>
                  <Download className="h-3.5 w-3.5" />
                  去导出
                </Button>
              )}
              <Button variant="secondary" size="sm" onClick={() => api.sync(true)}>
                <RefreshCw className="h-3.5 w-3.5" />
                重建索引
              </Button>
            </div>
          }
        />
      </div>
    );
  }

  return (
    <div className="mx-auto max-w-[1200px] px-6 py-6">
      <div className="mb-6 flex items-end gap-3">
        <div>
          <h1 className="text-display text-primary">数据概览</h1>
          <p className="mt-1 text-small text-secondary">
            {formatTime(ov.firstAt)} 起，共 {formatCount(ov.messages)} 条消息
          </p>
        </div>
        <div className="ml-auto flex items-center gap-2">
          {sync.data?.accounts.map((a) => (
            <Badge key={`${a.source}-${a.account}`} tone={a.source === "dingtalk" ? "info" : "success"}>
              {a.source === "dingtalk" ? "钉钉" : "微信"} {a.account}
            </Badge>
          ))}
        </div>
      </div>

      <GroupScope />
      <div className="grid grid-cols-2 gap-4 md:grid-cols-4">
        <Metric
          icon={<MessagesSquare className="h-4 w-4" />}
          label="消息总数"
          value={formatCount(ov.messages)}
        />
        <Metric icon={<Users className="h-4 w-4" />} label="会话数" value={formatCount(ov.sessions)} />
        <Metric
          icon={<ArrowRight className="h-4 w-4" />}
          label="时间跨度"
          value={spanText(ov.firstAt, ov.lastAt)}
        />
        <Metric
          icon={<Database className="h-4 w-4" />}
          label="索引体积"
          value={formatSize(ov.indexSizeKb * 1024)}
        />
      </div>

      <div className="mt-4 grid grid-cols-3 gap-4">
        <Panel className="col-span-2 p-5">
          <div className="mb-4 flex items-center justify-between">
            <h2 className="text-subhead text-primary">月度消息量</h2>
            <span className="text-micro text-tertiary">全部时间 · 按发送时间统计</span>
          </div>
          <div className="h-[220px]">
            <EChart className="h-full" option={monthlyOption} />
          </div>
        </Panel>

        <Panel className="p-5">
          <h2 className="mb-2 text-subhead text-primary">类型分布</h2>
          <div className="h-[150px]">
            <EChart className="h-full" option={kindsOption} />
          </div>
          <ul className="mt-2 space-y-1">
            {kinds.map((k, i) => (
              <li key={k.kind} className="flex items-center gap-2 text-small">
                <span
                  className="h-2 w-2 rounded-sm"
                  style={{ background: CHART_COLORS[i % CHART_COLORS.length] }}
                />
                <span className="text-secondary">{k.label}</span>
                <span className="ml-auto text-tertiary tnum">{formatCount(k.count)}</span>
              </li>
            ))}
          </ul>
        </Panel>
      </div>

      <Panel className="mt-4 p-5">
        <h2 className="mb-3 text-subhead text-primary">活跃会话</h2>
        <ul className="divide-y divide-line">
          {(ov.topSessions ?? []).map((s) => (
            <li key={`${s.source}-${s.account}-${s.id}`}>
              <button
                type="button"
                onClick={() => {
                  setCurrent(s);
                  navigate("chat");
                }}
                className="group flex w-full items-center gap-3 py-2.5 text-left transition-colors hover:bg-elevated/60"
              >
                <span
                  className={cn(
                    "h-1.5 w-1.5 rounded-full",
                    s.source === "dingtalk" ? "bg-info" : s.source === "mix" ? "bg-accent" : "bg-success",
                  )}
                />
                <span className="truncate text-body text-primary">{s.remark || s.name}</span>
                <span className="truncate text-small text-tertiary">{s.lastText}</span>
                <span className="ml-auto shrink-0 text-micro text-tertiary tnum">
                  {formatCount(s.messages)} 条 · {formatTime(s.lastAt)}
                </span>
                <ArrowRight className="h-3.5 w-3.5 text-tertiary opacity-0 transition-opacity group-hover:opacity-100" />
              </button>
            </li>
          ))}
        </ul>
      </Panel>
    </div>
  );
}

function Metric({ icon, label, value }: { icon: React.ReactNode; label: string; value: string }) {
  return (
    <Panel className="p-5">
      <div className="flex items-center gap-2 text-tertiary">
        {icon}
        <span className="text-micro">{label}</span>
      </div>
      <div className="mt-2 font-mono text-display text-primary tnum">{value}</div>
    </Panel>
  );
}

function spanText(first: string, last: string): string {
  if (!first || !last) return "—";
  const a = new Date(first);
  const b = new Date(last);
  const days = Math.max(1, Math.round((b.getTime() - a.getTime()) / 86400000));
  if (days > 365) return `${(days / 365).toFixed(1)} 年`;
  if (days > 60) return `${Math.round(days / 30)} 个月`;
  return `${days} 天`;
}
