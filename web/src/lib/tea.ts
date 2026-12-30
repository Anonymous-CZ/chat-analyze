import type { Plan, Evidence } from "./persona-chat";

export type Member = { id: string; model: string };
export type Reply = { id: string; name: string; start: string; end: string; version: number;
  at: string; answer: string; provider: string; evidence: Evidence[] | null };
export type Round = { question: string; at: string; queue: string[]; stopped: boolean; replies: Reply[] };
export type Room = { id: string; topic: string; members: Member[]; rounds: Round[]; revision: number };
export type RoomInfo = Omit<Room,"rounds">;
export type Speaker = Plan & { id: string; revision: number };
export type Options = { discuss: boolean; quotes: boolean; retry: string };

export function remaining(round?: Round) {
  return !round || round.stopped ? [] : round.queue.slice(round.replies.length);
}

export function validBatch(plans: Speaker[], ids: string[], revision: number) {
  return plans.length > 0 && plans.length <= 6 && new Set(plans.map(p => p.id)).size === plans.length &&
    plans.every((p,i) => p.id === ids[i] && p.revision === revision + i && !!p.ticket);
}

export async function tea<T>(action: string, fields: Record<string,unknown> = {}, signal?: AbortSignal) {
  const response = await fetch("/api/personas/tea", {
    method: "POST", headers: { "Content-Type": "application/json" },
    body: JSON.stringify({ ...fields, action }), signal,
  });
  const value = await response.json();
  if (!response.ok) throw new Error(value.error || "茶话会操作失败");
  return value as T;
}
