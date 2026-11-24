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

interface ToolNote {
  text: string;
  detail?: string;
}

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

  const list = models.data?.models ?? [];
  const activeModel: ModelView | undefined = useMemo(
    () => list.find((m) => m.id === modelId) ?? list[0],
    [list, modelId],
  );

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

          <div className="flex items-center gap-2">
            <span className="text-micro text-tertiary">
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
