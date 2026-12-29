import type { Session } from "./types";

export type Scope = "all" | "session";
export type Period = "all" | "7d" | "30d" | "1y" | "2y" | "5y" | "custom";

export function analysisTarget(scope: Scope, source: string, account: string, current: Session | null) {
  if (scope === "all") return { scope, source: source || undefined, account: account || undefined };
  if (!current?.id) return null;
  return { scope, source: current.source, account: current.account || undefined, session: current.id };
}

export function dateRange(period: Period, start: string, end: string, now = new Date()) {
  if (period === "all") return { from: 0, to: 0 };
  const until = period === "custom" ? new Date(`${end}T00:00:00`) : new Date(now);
  until.setHours(0, 0, 0, 0);
  until.setDate(until.getDate() + 1);
  const first = new Date(until);
  if (period === "custom") first.setTime(Date.parse(`${start}T00:00:00`));
  else if (period.endsWith("d")) first.setDate(first.getDate() - parseInt(period));
  else first.setFullYear(first.getFullYear() - parseInt(period));
  return +first < +until ? { from: +first, to: +until - 1 } : null;
}

export type AnalysisParams = NonNullable<ReturnType<typeof analysisTarget>> & {
  from: number;
  to: number;
  timezone: string;
};
