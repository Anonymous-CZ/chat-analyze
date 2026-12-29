import type { Topics } from "./topics";

export type LanguageCounts = {
  particles: Record<string, number>;
  punctuation: Record<string, number>;
  phrases: { phrase: string; messages: number }[];
};

export function languageProfile(data: Topics, index: number) {
  const member = data.members[index];
  let tokens = 0;
  let unique = 0;
  const pos: Record<string, number> = {};
  for (const term of data.terms) {
    const n = term.byMember[index];
    if (!n) continue;
    tokens += n;
    unique++;
    pos[term.pos] = (pos[term.pos] ?? 0) + n;
  }
  const sum = (counts: Record<string, number>) => Object.values(counts).reduce((a, b) => a + b, 0);
  return {
    ...member, tokens, unique, pos,
    diversity: tokens ? unique / tokens : null,
    sparse: member.messages < 10 || tokens < 50,
    marks: sum(member.punctuation),
    endings: sum(member.particles),
  };
}

export type Profile = ReturnType<typeof languageProfile>;

export function comparison(profiles: Profile[], metric: "pos" | "particles" | "punctuation") {
  const keys = new Set(profiles.flatMap((p) => Object.keys(p[metric])));
  return Array.from(keys, (label) => {
    const values = profiles.map((p) => {
      const count = p[metric][label] ?? 0;
      const denominator = metric === "pos" ? p.tokens : p.messages;
      return { count, rate: denominator ? 100 * count / denominator : 0 };
    });
    return { label, values, max: Math.max(...values.map((v) => v.rate)) };
  }).sort((a, b) => b.max - a.max || a.label.localeCompare(b.label));
}
