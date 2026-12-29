export type Scope = { source: string; account: string; start: string; end: string; timezone: string; excluded: string[] };
export type Notes = Record<"phrases" | "words" | "style" | "interests" | "events", string>;
type Stats = { count: number; days: number; first: string; last: string; limited: boolean; fingerprint: string };
export type Card = { id: string; version: number; name: string; model: string; scope: Scope; notes: Notes; stats: Stats };
export type Preview = Pick<Card, "notes" | "stats"> & {
  samples: { key: string; at: string; session: string; text: string }[];
};

export function calendarRange(period: string, today: string) {
  if (!/^\d{4}(-(?:0[1-9]|1[0-2]))?$/.test(period)) return { start: "", end: "" };
  const start = period.length === 4 ? period + "-01-01" : period + "-01";
  const end = period.length === 4 ? period + "-12-31" :
    new Date(Date.UTC(Number(period.slice(0, 4)), Number(period.slice(5)), 0)).toISOString().slice(0, 10);
  return { start, end: end > today ? today : end };
}

export function matchingSamples(samples: Preview["samples"], text: string) {
  const query = text.trim().toLowerCase();
  return samples.filter(s => (s.text + " " + s.session).toLowerCase().includes(query));
}

export async function personaRequest<T>(action: string, card: Partial<Card>) {
  const response = await fetch("/api/personas", {
    method: "POST", headers: { "Content-Type": "application/json" },
    body: JSON.stringify({ action, card }),
  });
  const value = await response.json();
  if (!response.ok) throw new Error(value.error || "资料操作失败");
  return value as T;
}
