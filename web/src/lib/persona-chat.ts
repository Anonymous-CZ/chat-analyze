import type { ModelView } from "./types";

export type Evidence = { key: string; session: string; at: string; text: string };
export type Plan = { provider: string; local: boolean; context: number; payload: string; evidence: Evidence[] | null; ticket: string };
export type Turn = { question: string; answer: string; model: string; version: number; provider: string; at: string; quotes: boolean; evidence: Evidence[] | null };
export type ChatRequest = { id: string; version: number; model: string; question: string; quotes: boolean; retry: boolean };

export function localModel(m: Pick<ModelView, "baseUrl">) {
  try {
    const host = new URL(m.baseUrl).hostname;
    return ["localhost", "[::1]"].includes(host) || /^127\.\d+\.\d+\.\d+$/.test(host);
  } catch { return false; }
}

export function preferredModel(models: Pick<ModelView, "baseUrl" | "id">[], chosen: string) {
  if (chosen) return models.find(m => m.id === chosen)?.id ?? "";
  return models.find(localModel)?.id ?? "";
}

export async function chatRequest<T>(action: string, body: Partial<ChatRequest>, signal?: AbortSignal) {
  const response = await fetch("/api/personas/chat", {
    method: "POST", headers: { "Content-Type": "application/json" },
    body: JSON.stringify({ ...body, action }), signal,
  });
  const value = await response.json();
  if (!response.ok) throw new Error(value.error || "对话操作失败");
  return value as T;
}
