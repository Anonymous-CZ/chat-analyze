import { GroupScope } from "./group-filter";
import { ArrowLeft, ChartNoAxesCombined, MessagesSquare } from "lucide-react";
import { useState } from "react";
import { analysisTarget, dateRange, type Period } from "../lib/analysis";
import { dayKey, sourceLabel } from "../lib/format";
import { useApp } from "../lib/state";
import { AiPanel } from "./ai-drawer";
import { Insights } from "./insights";
import { Button } from "./ui";

const periods: [Period, string][] = [
  ["7d", "近7天"],
  ["30d", "近30天"],
  ["1y", "近一年"],
  ["2y", "近两年"],
  ["5y", "近五年"],
  ["all", "全部"],
  ["custom", "自定义"],
];

export function AnalysisView(props: { scope: "all" } | { scope: "session"; ai: boolean }) {
  const { source, account, current, openAnalysis } = useApp();
  const { scope } = props;
  const [globalAi, setAi] = useState(false);
  const ai = props.scope === "session" ? props.ai : globalAi;
  const [period, setPeriod] = useState<Period>("all");
  const [start, setStart] = useState(() => dayKey(new Date(Date.now() - 29 * 86400000).toISOString()));
  const [end, setEnd] = useState(() => dayKey(new Date().toISOString()));
  const target = analysisTarget(scope, source, account, current);
  const range = dateRange(period, start, end);
  const params = target &&
    range && { ...target, ...range, timezone: Intl.DateTimeFormat().resolvedOptions().timeZone };
  const label = `${source ? sourceLabel(source) : "全部平台"} · ${account || "全部账号"} · 全局分析`;

  return (
    <section className="absolute inset-0 flex flex-col bg-base" aria-label="聊天分析">
      {scope === "all" && (
        <header className="flex flex-wrap items-center gap-3 border-b border-line bg-panel px-4 py-2">
          <Button size="sm" variant="secondary" onClick={() => openAnalysis(null)}>
            <ArrowLeft className="h-3.5 w-3.5" />
            返回聊天
          </Button>
          <h2 className="min-w-0 truncate text-small font-semibold text-primary" title={label}>
            {label}
          </h2>
          <div className="ml-auto flex gap-1">
            <Button
              size="sm"
              variant={!ai ? "primary" : "secondary"}
              aria-pressed={!ai}
              onClick={() => setAi(false)}
            >
              <ChartNoAxesCombined className="h-4 w-4" />
              洞察
            </Button>
            <Button
              size="sm"
              variant={ai ? "primary" : "secondary"}
              aria-pressed={ai}
              onClick={() => setAi(true)}
            >
              <MessagesSquare className="h-4 w-4" />
              AI 分析
            </Button>
          </div>
        </header>
      )}
      <div className="min-h-0 flex-1 overflow-y-auto">
        <div className={`mx-auto w-full px-3 pb-8 sm:px-6 ${ai ? "max-w-6xl" : "2xl:px-8"}`}>
          {scope === "all" && <GroupScope />}
          <div className="flex flex-wrap items-center justify-end gap-1 py-3 text-small text-secondary">
            {period === "custom" && (
              <div className="mr-auto flex flex-wrap items-center gap-2">
                <input
                  type="date"
                  aria-label="开始日期"
                  className="rounded-md border border-line bg-panel p-1"
                  value={start}
                  onChange={(e) => setStart(e.target.value)}
                />
                至
                <input
                  type="date"
                  aria-label="结束日期"
                  className="rounded-md border border-line bg-panel p-1"
                  value={end}
                  onChange={(e) => setEnd(e.target.value)}
                />
              </div>
            )}
            {periods.map(([key, title]) => (
              <button
                key={key}
                type="button"
                aria-pressed={period === key}
                onClick={() => setPeriod(key)}
                className="rounded-md px-2 py-1 hover:bg-elevated aria-pressed:bg-accent/15 aria-pressed:text-accent-hover"
              >
                {title}
              </button>
            ))}
          </div>
          {!params ? (
            <p role="alert" className="text-small text-danger">
              {!target ? "请选择会话" : "请选择有效的起止日期"}
            </p>
          ) : ai ? (
            <AiPanel key={JSON.stringify(params)} params={params} />
          ) : (
            <Insights params={params} initialTab={scope === "session" ? current?.initialInsight : undefined} />
          )}
        </div>
      </div>
    </section>
  );
}
