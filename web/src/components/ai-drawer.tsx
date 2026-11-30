import { useQuery } from "@tanstack/react-query";
import { Sparkles, Square, X } from "lucide-react";
import { useMemo, useRef, useState } from "react";
import { api } from "../lib/api";
import { analyzeStream, type StreamEvent } from "../lib/sse";
import { useApp } from "../lib/state";
import { cn } from "../lib/utils";
import type { ModelView } from "../lib/types";
import { Button, Input } from "./ui";

type Mode = "context" | "agent";
type RangePreset = "7d" | "30d" | "all" | "custom";

interface IncludeFlags {
  image: boolean;
  emoji: boolean;
  video: boolean;
  file: boolean;
  voice: boolean;
}

interface ToolNote {
  text: string;
  detail?: string;
}

const RANGE_PRESETS: Array<{ key: RangePreset; label: string }> = [
  { key: "7d", label: "近7天" },
  { key: "30d", label: "近30天" },
  { key: "all", label: "全部" },
  { key: "custom", label: "自定义" },
];

// 送进模型的字符预算。单位是字符而不是 token：中文 1 字约 1.5 token，
// 后端还会再按「模型窗口 × 0.6」收敛一次。
const DEPTHS: Array<{ chars: number; label: string; hint: string }> = [
  { chars: 24000, label: "精简", hint: "2.4 万字" },
  { chars: 60000, label: "标准", hint: "6 万字" },
  { chars: 150000, label: "深度", hint: "15 万字" },
  { chars: 300000, label: "极限", hint: "30 万字" },
];

const INCLUDE_OPTIONS: Array<{ key: keyof IncludeFlags; label: string }> = [
  { key: "image", label: "图片" },
  { key: "emoji", label: "表情" },
  { key: "video", label: "视频" },
  { key: "file", label: "文件" },
  { key: "voice", label: "语音" },
];

const dayString = (offsetDays: number) =>
  new Date(Date.now() - offsetDays * 86400000).toISOString().slice(0, 10);

// AiDrawer 从右侧滑入，流式展示分析结果。
export function AiDrawer() {
  const { aiOpen, setAiOpen, current } = useApp();
  const models = useQuery({ queryKey: ["models"], queryFn: api.models, enabled: aiOpen });

  const [modelId, setModelId] = useState("");
  const [mode, setMode] = useState<Mode>("context");
  const [question, setQuestion] = useState("");
  const [output, setOutput] = useState("");
  const [running, setRunning] = useState(false);
  const [notes, setNotes] = useState<ToolNote[]>([]);
  const [error, setError] = useState("");
  const abortRef = useRef<AbortController | null>(null);

  // 上下文选项：时间范围 / 预算 / 压缩 / 纳入哪些非文本消息。
  const [preset, setPreset] = useState<RangePreset>("30d");
  const [fromDate, setFromDate] = useState(dayString(30));
  const [toDate, setToDate] = useState(dayString(0));
  const [depth, setDepth] = useState(60000);
  const [compress, setCompress] = useState(true);
  const [include, setInclude] = useState<IncludeFlags>({
    image: true,
    emoji: true,
    video: true,
    file: true,
    voice: true,
  });

  const list = models.data?.models ?? [];
  const activeModel: ModelView | undefined = useMemo(
    () => list.find((m) => m.id === modelId) ?? list[0],
    [list, modelId],
  );

  // 后端按毫秒接收；0 表示该端不限（「全部」）。
  const range = useMemo(() => {
    if (preset === "all") return { from: 0, to: 0 };
    if (preset === "custom") {
      return {
        from: new Date(`${fromDate}T00:00:00`).getTime(),
        to: new Date(`${toDate}T23:59:59`).getTime(),
      };
    }
    const days = preset === "7d" ? 7 : 30;
    return {
      from: new Date(`${dayString(days)}T00:00:00`).getTime(),
      to: new Date(`${dayString(0)}T23:59:59`).getTime(),
    };
  }, [preset, fromDate, toDate]);

  if (!aiOpen) return null;

  const start = async () => {
    if (!current && mode === "context") {
      setError("请先选择一个会话，再发起上下文分析");
      return;
    }
    const controller = new AbortController();
    abortRef.current = controller;
    setRunning(true);
    setOutput("");
    setNotes([]);
    setError("");

    await analyzeStream(
      {
        modelId: activeModel?.id ?? "",
        mode,
        source: current?.source === "mix" ? undefined : current?.source,
        account: current?.account,
        sessionId: current?.id,
        question,
        from: range.from,
        to: range.to,
        budgetChars: depth,
        compress,
        include,
      },
      {
        signal: controller.signal,
        onEvent: (ev: StreamEvent) => {
          if (ev.type === "delta" && ev.text) {
            setOutput((prev) => prev + ev.text);
          } else if (ev.type === "tool") {
            setNotes((prev) => [...prev, { text: ev.text ?? "检索", detail: JSON.stringify(ev.data) }]);
          } else if (ev.type === "error") {
            setError(ev.text ?? "分析失败");
          } else if (ev.type === "done") {
            setRunning(false);
          }
        },
      },
    );
    setRunning(false);
  };

  const stop = () => {
    abortRef.current?.abort();
    setRunning(false);
  };

  const toggleInclude = (key: keyof IncludeFlags) =>
    setInclude((prev) => ({ ...prev, [key]: !prev[key] }));

  return (
    <>
      <button
        type="button"
        aria-label="关闭分析面板"
        onClick={() => setAiOpen(false)}
        className="fixed inset-0 top-topbar z-30 bg-black/40"
      />
      <aside className="fixed bottom-0 right-0 top-topbar z-40 flex w-[420px] flex-col border-l border-line bg-panel shadow-overlay">
        <header className="flex h-12 shrink-0 items-center gap-2 border-b border-line px-4">
          <Sparkles className="h-4 w-4 text-accent-hover" />
          <span className="text-subhead text-primary">AI 分析</span>
          <button
            type="button"
            onClick={() => setAiOpen(false)}
            className="ml-auto flex h-7 w-7 items-center justify-center rounded-sm text-tertiary transition-colors hover:bg-elevated hover:text-primary"
            aria-label="关闭"
          >
            <X className="h-4 w-4" />
          </button>
        </header>

        <div className="shrink-0 space-y-3 border-b border-line p-4">
          <div className="flex items-center gap-2">
            <div className="flex rounded-md border border-line bg-elevated p-0.5">
              <ModeTab active={mode === "context"} onClick={() => setMode("context")} label="上下文" />
              <ModeTab active={mode === "agent"} onClick={() => setMode("agent")} label="深度检索" />
            </div>
            <select
              value={activeModel?.id ?? ""}
              onChange={(e) => setModelId(e.target.value)}
              className="h-7 min-w-0 flex-1 cursor-pointer rounded-md border border-line-strong bg-inset px-2 text-small text-secondary focus:border-accent focus:outline-none"
            >
              {list.length === 0 ? <option value="">未配置模型</option> : null}
              {list.map((m) => (
                <option key={m.id} value={m.id}>
                  {m.name}（{m.model}）
                </option>
              ))}
            </select>
          </div>

          <Input
            value={question}
            onChange={(e) => setQuestion(e.target.value)}
            placeholder="想让 AI 做什么？例如：按项目列出结论和负责人"
            onKeyDown={(e) => {
              if (e.key === "Enter" && !running) start();
            }}
          />

          {mode === "context" ? (
            <div className="space-y-2 rounded-md border border-line bg-inset p-2.5">
              <div className="flex items-center gap-1.5">
                <span className="w-7 shrink-0 text-micro text-tertiary">时间</span>
                {RANGE_PRESETS.map((p) => (
                  <Chip
                    key={p.key}
                    active={preset === p.key}
                    onClick={() => setPreset(p.key)}
                    label={p.label}
                  />
                ))}
              </div>

              {preset === "custom" ? (
                <div className="flex items-center gap-1.5 pl-[34px]">
                  <Input
                    type="date"
                    value={fromDate}
                    onChange={(e) => setFromDate(e.target.value)}
                    className="h-7 text-micro"
                  />
                  <span className="text-micro text-tertiary">至</span>
                  <Input
                    type="date"
                    value={toDate}
                    onChange={(e) => setToDate(e.target.value)}
                    className="h-7 text-micro"
                  />
                </div>
              ) : null}

              <div className="flex items-center gap-1.5">
                <span className="w-7 shrink-0 text-micro text-tertiary">规模</span>
                <select
                  value={depth}
                  onChange={(e) => setDepth(Number(e.target.value))}
                  className="h-7 cursor-pointer rounded-md border border-line-strong bg-inset px-2 text-micro text-secondary focus:border-accent focus:outline-none"
                >
                  {DEPTHS.map((d) => (
                    <option key={d.chars} value={d.chars}>
                      {d.label} · {d.hint}
                    </option>
                  ))}
                </select>
                <span className="ml-1 text-micro text-tertiary">处理</span>
                <Chip active={compress} onClick={() => setCompress(true)} label="压缩" />
                <Chip active={!compress} onClick={() => setCompress(false)} label="原文" />
              </div>

              <div className="flex items-center gap-1.5">
                <span className="w-7 shrink-0 text-micro text-tertiary">包含</span>
                <div className="flex flex-wrap gap-x-3 gap-y-1">
                  {INCLUDE_OPTIONS.map((o) => (
                    <label
                      key={o.key}
                      className="flex cursor-pointer items-center gap-1 text-micro text-secondary"
                    >
                      <input
                        type="checkbox"
                        checked={include[o.key]}
                        onChange={() => toggleInclude(o.key)}
                        className="h-3 w-3 cursor-pointer accent-[#6366F1]"
                      />
                      {o.label}
                    </label>
                  ))}
                </div>
              </div>
            </div>
          ) : null}

          <div className="flex items-center gap-2">
            <span className="truncate text-micro text-tertiary">
              {mode === "context"
                ? current
                  ? `范围：${current.remark || current.name}`
                  : "未选择会话"
                : "模型会自行检索聊天记录"}
            </span>
            <div className="ml-auto flex gap-2">
              {running ? (
                <Button variant="danger" size="sm" onClick={stop}>
                  <Square className="h-3 w-3" />
                  停止
                </Button>
              ) : (
                <Button variant="primary" size="sm" onClick={start} disabled={list.length === 0}>
                  开始分析
                </Button>
              )}
            </div>
          </div>

          {list.length === 0 ? (
            <p className="rounded-md bg-warning/10 px-2.5 py-1.5 text-micro text-warning">
              还没有可用模型，请到「设置」添加一个 OpenAI 兼容服务（本地 Ollama 也可以）。
            </p>
          ) : null}
        </div>

        <div className="flex-1 overflow-y-auto p-4">
          {notes.length > 0 ? (
            <div className="mb-3 space-y-1.5">
              {notes.map((n, i) => (
                <div
                  key={`${n.text}-${i}`}
                  className="rounded-md bg-elevated px-2.5 py-1.5 text-micro text-secondary"
                >
                  {n.text}
                </div>
              ))}
            </div>
          ) : null}

          {error ? (
            <div className="mb-3 border-l-2 border-danger bg-danger/10 px-3 py-2 text-small text-danger">
              {error}
            </div>
          ) : null}

          {output ? (
            <div className="prose-msg whitespace-pre-wrap text-body text-primary">
              {output}
              {running ? <span className="ml-0.5 inline-block h-4 w-0.5 animate-pulse bg-accent align-middle" /> : null}
            </div>
          ) : (
            <div className="text-small text-tertiary">
              {running ? "正在分析…" : "结果会在这里逐字流出。分析内容会发送到你配置的模型服务。"}
            </div>
          )}
        </div>
      </aside>
    </>
  );
}

function Chip({
  active,
  onClick,
  label,
}: {
  active: boolean;
  onClick: () => void;
  label: string;
}) {
  return (
    <button
      type="button"
      onClick={onClick}
      className={cn(
        "h-6 rounded-sm border px-2 text-micro transition-colors duration-150 ease-calm",
        active
          ? "border-accent/40 bg-accent/15 text-accent-hover"
          : "border-transparent text-tertiary hover:bg-elevated hover:text-primary",
      )}
    >
      {label}
    </button>
  );
}

function ModeTab({
  active,
  onClick,
  label,
}: {
  active: boolean;
  onClick: () => void;
  label: string;
}) {
  return (
    <button
      type="button"
      onClick={onClick}
      className={cn(
        "h-6 rounded-sm px-2 text-micro transition-colors duration-150 ease-calm",
        active ? "bg-accent/15 text-accent-hover" : "text-tertiary hover:text-primary",
      )}
    >
      {label}
    </button>
  );
}
