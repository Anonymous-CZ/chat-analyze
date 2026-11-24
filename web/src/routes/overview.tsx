import { useQuery } from "@tanstack/react-query";
import { ArrowRight, Database, Download, MessagesSquare, RefreshCw, Users } from "lucide-react";
import { useMemo } from "react";
import {
  Bar,
  BarChart,
  Cell,
  Pie,
  PieChart,
  ResponsiveContainer,
  Tooltip,
  XAxis,
} from "recharts";
import { api } from "../lib/api";
import { formatCount, formatSize, formatTime } from "../lib/format";
import { useApp } from "../lib/state";
import { cn } from "../lib/utils";
import { Badge, Button, EmptyState, Panel, Spinner } from "../components/ui";

const PIE_COLORS = ["#6366F1", "#818CF8", "#4F46E5", "#60A5FA", "#34D399", "#FBBF24"];

export function OverviewRoute() {
  const { source, account, navigate, setCurrent } = useApp();

  const q = useQuery({
    queryKey: ["overview", source, account],
    queryFn: () => api.overview({ source: source || undefined, account: account || undefined }),
  });

  const sync = useQuery({ queryKey: ["accounts"], queryFn: api.accounts });
  const ov = q.data;

  const monthly = useMemo(
    () => (ov?.monthly ?? []).map((m) => ({ ...m, label: m.month.slice(5) + "月" })),
    [ov],
  );
  const kinds = useMemo(
    () => (ov?.kinds ?? []).filter((k) => k.count > 0).slice(0, 6),
    [ov],
  );

  if (q.isLoading) {
    return (
      <div className="flex h-[calc(100vh-48px)] items-center justify-center">
        <Spinner className="h-5 w-5" />
      </div>
    );
  }

  if (!ov || ov.messages === 0) {
    return (
      <div className="h-[calc(100vh-48px)]">
        <EmptyState
          title="还没有数据"
          desc="点下面的按钮，程序会列出本机可导出的账号，勾选后一键导出。"
          action={
            <div className="flex gap-2">
              <Button variant="primary" size="sm" onClick={() => navigate("export")}>
                <Download className="h-3.5 w-3.5" />
                去导出
              </Button>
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

      <div className="grid grid-cols-4 gap-4">
        <Metric icon={<MessagesSquare className="h-4 w-4" />} label="消息总数" value={formatCount(ov.messages)} />
        <Metric icon={<Users className="h-4 w-4" />} label="会话数" value={formatCount(ov.sessions)} />
        <Metric
          icon={<ArrowRight className="h-4 w-4" />}
          label="时间跨度"
          value={spanText(ov.firstAt, ov.lastAt)}
        />
        <Metric icon={<Database className="h-4 w-4" />} label="索引体积" value={formatSize(ov.indexSizeKb * 1024)} />
      </div>

      <div className="mt-4 grid grid-cols-3 gap-4">
        <Panel className="col-span-2 p-5">
          <div className="mb-4 flex items-center justify-between">
            <h2 className="text-subhead text-primary">近 12 个月消息量</h2>
            <span className="text-micro text-tertiary">按发送时间统计</span>
          </div>
          <div className="h-[220px]">
            <ResponsiveContainer width="100%" height="100%">
              <BarChart data={monthly} margin={{ top: 4, right: 4, bottom: 0, left: 0 }}>
                <defs>
                  <linearGradient id="barFill" x1="0" y1="0" x2="0" y2="1">
                    <stop offset="0%" stopColor="#818CF8" stopOpacity={0.95} />
                    <stop offset="100%" stopColor="#4F46E5" stopOpacity={0.45} />
                  </linearGradient>
                </defs>
                <XAxis
                  dataKey="label"
                  tick={{ fill: "#6B7280", fontSize: 11 }}
                  axisLine={{ stroke: "#232938" }}
                  tickLine={false}
                />
                <Tooltip
                  cursor={{ fill: "rgba(99,102,241,0.08)" }}
                  contentStyle={{
                    background: "#1A1F2B",
                    border: "1px solid #232938",
                    borderRadius: 10,
                    fontSize: 12,
                  }}
                  labelStyle={{ color: "#9BA3B4" }}
                  formatter={(v: number) => [formatCount(v), "消息"]}
                />
                {/* 关闭入场动画：首屏直接出图，也避免无头截图/低性能机器上出现空白帧 */}
                <Bar
                  dataKey="count"
                  fill="url(#barFill)"
                  radius={[3, 3, 0, 0]}
                  maxBarSize={36}
                  isAnimationActive={false}
                />
              </BarChart>
            </ResponsiveContainer>
          </div>
        </Panel>

        <Panel className="p-5">
          <h2 className="mb-2 text-subhead text-primary">类型分布</h2>
          <div className="h-[150px]">
            <ResponsiveContainer width="100%" height="100%">
              <PieChart>
                <Pie
                  data={kinds}
                  dataKey="count"
                  nameKey="label"
                  innerRadius={44}
                  outerRadius={66}
                  paddingAngle={2}
                  stroke="none"
                  isAnimationActive={false}
                >
                  {kinds.map((_, i) => (
                    <Cell key={i} fill={PIE_COLORS[i % PIE_COLORS.length]} />
                  ))}
                </Pie>
                <Tooltip
                  contentStyle={{
                    background: "#1A1F2B",
                    border: "1px solid #232938",
                    borderRadius: 10,
                    fontSize: 12,
                  }}
                  formatter={(v: number) => [formatCount(v), "条"]}
                />
              </PieChart>
            </ResponsiveContainer>
          </div>
          <ul className="mt-2 space-y-1">
            {kinds.map((k, i) => (
              <li key={k.kind} className="flex items-center gap-2 text-small">
                <span
                  className="h-2 w-2 rounded-sm"
                  style={{ background: PIE_COLORS[i % PIE_COLORS.length] }}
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

function Metric({
  icon,
  label,
  value,
}: {
  icon: React.ReactNode;
  label: string;
  value: string;
}) {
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
