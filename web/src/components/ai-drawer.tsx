import { useQuery } from "@tanstack/react-query";
import { Square } from "lucide-react";
import { useEffect, useMemo, useRef, useState } from "react";
import type { AnalysisParams } from "../lib/analysis";
import { api } from "../lib/api";
import { renderMarkdown } from "../lib/markdown";
import { analyzeStream, type StreamEvent } from "../lib/sse";
import { cn } from "../lib/utils";
import type { ModelView } from "../lib/types";
import { Button, Input } from "./ui";

type Mode = "context" | "agent";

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

const AI_PREFS_KEY = "ca.aiOptions";
const DEFAULT_INCLUDE: IncludeFlags = { image: true, emoji: true, video: true, file: true, voice: true };

type SavedAIPrefs = {
  modelId: string;
  mode: Mode;
  depth: number;
  compress: boolean;
  include: IncludeFlags;
};

function loadAIPrefs(): Partial<SavedAIPrefs> {
  try {
    const raw = JSON.parse(localStorage.getItem(AI_PREFS_KEY) ?? "null") as Record<string, unknown> | null;
    if (!raw) return {};
    const include =
      raw.include && typeof raw.include === "object" ? (raw.include as Record<string, unknown>) : {};
    return {
      modelId: typeof raw.modelId === "string" ? raw.modelId : undefined,
      mode: raw.mode === "context" || raw.mode === "agent" ? raw.mode : undefined,
      depth: DEPTHS.some((d) => d.chars === raw.depth) ? (raw.depth as number) : undefined,
      compress: typeof raw.compress === "boolean" ? raw.compress : undefined,
      include: {
        image: typeof include.image === "boolean" ? include.image : DEFAULT_INCLUDE.image,
        emoji: typeof include.emoji === "boolean" ? include.emoji : DEFAULT_INCLUDE.emoji,
        video: typeof include.video === "boolean" ? include.video : DEFAULT_INCLUDE.video,
        file: typeof include.file === "boolean" ? include.file : DEFAULT_INCLUDE.file,
        voice: typeof include.voice === "boolean" ? include.voice : DEFAULT_INCLUDE.voice,
      },
    };
  } catch {
    return {};
  }
}

function saveAIPrefs(prefs: SavedAIPrefs) {
  try {
    localStorage.setItem(AI_PREFS_KEY, JSON.stringify(prefs));
  } catch {
    // 存储不可用时只影响下次默认值，不打断分析。
  }
}

export function AiPanel({ params }: { params: AnalysisParams }) {
  const models = useQuery({ queryKey: ["models"], queryFn: api.models });
  const { session, ...scope } = params;
  const saved = useMemo(loadAIPrefs, []);
  const [mode, setMode] = useState<Mode>(() =>
    params.scope === "all" ? "agent" : saved.mode === "agent" ? "agent" : "context",
  );
  const [modelId, setModelId] = useState(() => saved.modelId ?? "");
  const [question, setQuestion] = useState("");
  const [output, setOutput] = useState("");
  const [renderedOutput, setRenderedOutput] = useState("");
  const [running, setRunning] = useState(false);
  const [notes, setNotes] = useState<ToolNote[]>([]);
  const [error, setError] = useState("");
  const abortRef = useRef<AbortController | null>(null);

  useEffect(() => () => abortRef.current?.abort(), []);
  const [depth, setDepth] = useState(() => saved.depth ?? 60000);
  const [compress, setCompress] = useState(() => saved.compress ?? true);
  const [include, setInclude] = useState<IncludeFlags>(() => saved.include ?? DEFAULT_INCLUDE);

  const list = models.data?.models ?? [];
  const activeModel: ModelView | undefined = useMemo(
    () => list.find((m) => m.id === modelId) ?? list[0],
    [list, modelId],
  );
  useEffect(() => {
    saveAIPrefs({
      mode,
      modelId: activeModel?.id ?? modelId,
      depth,
      compress,
      include,
    });
  }, [activeModel?.id, compress, depth, include, mode, modelId]);
  useEffect(() => {
    const timer = window.setTimeout(() => setRenderedOutput(output), running ? 180 : 0);
    return () => window.clearTimeout(timer);
  }, [output, running]);
  const outputHtml = useMemo(() => renderMarkdown(renderedOutput), [renderedOutput]);

  const start = async () => {
    if (!activeModel || running) return;
    const controller = new AbortController();
    abortRef.current = controller;
    setRunning(true);
    setOutput("");
    setRenderedOutput("");
    setNotes([]);
    setError("");

    await analyzeStream(
      {
        modelId: activeModel?.id ?? "",
        mode,
        ...scope,
        sessionId: session,
        question,
        budgetChars: depth,
        compress,
        include,
      },
      {
        signal: controller.signal,
        onEvent: (ev: StreamEvent) => {
          if (controller.signal.aborted) return;
          if (ev.type === "delta" && ev.text) {
            setOutput((prev) => prev + ev.text);
          } else if (ev.type === "tool") {
            setNotes((prev) => [...prev, { text: ev.text ?? "检索", detail: JSON.stringify(ev.data) }]);
          } else if (ev.type === "error") {
            setError(ev.text ?? "分析失败");
          }
        },
      },
    ).catch((error: unknown) => {
      if (!controller.signal.aborted) setError(error instanceof Error ? error.message : "分析失败");
    });
    if (!controller.signal.aborted) setRunning(false);
  };

  const stop = () => {
    abortRef.current?.abort();
    setRunning(false);
  };

  const toggleInclude = (key: keyof IncludeFlags) => setInclude((prev) => ({ ...prev, [key]: !prev[key] }));

  return (
    <section className="rounded-xl border border-line bg-panel shadow-sm">
      <div className="shrink-0 space-y-3 border-b border-line p-4">
        <fieldset disabled={running} className="flex items-center gap-2">
          {params.scope === "session" ? (
            <div className="flex rounded-md border border-line bg-elevated p-0.5">
              <ModeTab active={mode === "context"} onClick={() => setMode("context")} label="上下文" />
              <ModeTab active={mode === "agent"} onClick={() => setMode("agent")} label="深度检索" />
            </div>
          ) : (
            <span className="text-small font-semibold text-primary">深度检索</span>
          )}
          <select
            aria-label="分析模型"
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
        </fieldset>

        <Input
          value={question}
          onChange={(e) => setQuestion(e.target.value)}
          placeholder="想让 AI 做什么？例如：按项目列出结论和负责人"
          onKeyDown={(e) => {
            if (e.key === "Enter" && !e.nativeEvent.isComposing && !running) start();
          }}
        />

        {mode === "context" ? (
          <div className="space-y-2 rounded-md border border-line bg-inset p-2.5">
            <div className="flex items-center gap-1.5">
              <span className="w-7 shrink-0 text-micro text-tertiary">规模</span>
              <select
                aria-label="分析规模"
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
          <span className="text-micro text-secondary">
            {mode === "agent" ? "全量统计摘要和按需检索的聊天片段" : "所选会话的聊天内容"}
            将发送到所选模型服务。请确认上方范围和日期。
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

        {models.isError ? (
          <p role="alert" className="text-small text-danger">
            模型列表加载失败，<button onClick={() => models.refetch()}>点击重试</button>
          </p>
        ) : !models.isPending && list.length === 0 ? (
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
          <div>
            <div className="prose-msg md-body" dangerouslySetInnerHTML={{ __html: outputHtml }} />
            {running ? (
              <span className="ml-0.5 inline-block h-4 w-0.5 animate-pulse bg-accent align-middle" />
            ) : null}
          </div>
        ) : (
          <div className="text-small text-tertiary">{running ? "正在分析…" : "分析结果将在这里显示。"}</div>
        )}
      </div>
    </section>
  );
}

function Chip({ active, onClick, label }: { active: boolean; onClick: () => void; label: string }) {
  return (
    <button
      type="button"
      aria-pressed={active}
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

function ModeTab({ active, onClick, label }: { active: boolean; onClick: () => void; label: string }) {
  return (
    <button
      type="button"
      aria-pressed={active}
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
