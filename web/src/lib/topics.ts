import type { Identity } from "./type-stats";
import type { LanguageCounts } from "./language";

export type Term = {
  word: string;
  pos: string;
  stop: boolean;
  count: number;
  byMember: Record<number, number>;
};
export type Topics = {
  messages: number;
  members: (Identity & LanguageCounts & { messages: number })[];
  terms: Term[];
};
export type TopicHit = {
  id: string;
  source: string;
  account: string;
  sessionId: string;
  session: string;
  sender: string;
  sentAt: string;
  text: string;
};

export function filterTerms(terms: Term[], member: number, pos: string, keyword: string,
  hideStop: boolean, excluded: string, shared: boolean) {
  const query = keyword.trim().toLowerCase();
  const blocked = new Set(excluded.toLowerCase().split(/[\s,，、;；]+/));
  const result = [];
  for (const t of terms) {
    if ((hideStop && t.stop) || blocked.has(t.word) || (pos && t.pos !== pos) || !t.word.includes(query)) continue;
    const count = member < 0 ? t.count : t.byMember[member];
    if (!count) continue;
    const people = Object.keys(t.byMember).length;
    if (shared && people < 2) continue;
    result.push({ ...t, count, people });
  }
  if (member >= 0) result.sort((a, b) => b.count - a.count || a.word.localeCompare(b.word));
  return result;
}
