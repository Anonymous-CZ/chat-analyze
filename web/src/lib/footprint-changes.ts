type Counts = { messages: number; days: number; starts: number; replies: number; last: number };
type Group = { messages: number; sent: number; quotes: number };
export type ChangeAccount = {
  source: string; account: string; first: string; last: string; skipped: number;
  groups: Record<string, Group>;
  contacts: { id: string; name: string; months: Record<string, Counts> }[];
};

export function periodKey(year: number, month: number) {
  return month ? year + "-" + String(month).padStart(2, "0") : String(year);
}

function coverage(a: ChangeAccount, key: string) {
  const start = key.length === 4 ? key + "-01-01" : key + "-01";
  const end = key.length === 4 ? key + "-12-31" :
    new Date(Date.UTC(Number(key.slice(0, 4)), Number(key.slice(5)), 0)).toISOString().slice(0, 10);
  if (a.first > end || a.last < start) return "缺失";
  return a.first > start || a.last < end ? "部分覆盖" : "跨度覆盖";
}

function totals(months: Record<string, Counts>, key: string) {
  const result = { messages: 0, days: 0, starts: 0, replies: 0, last: 0 };
  for (const [date, v] of Object.entries(months)) {
    if (!date.startsWith(key)) continue;
    result.messages += v.messages;
    result.days += v.days;
    result.starts += v.starts;
    result.replies += v.replies;
    result.last = Math.max(result.last, v.last);
  }
  return result;
}

export function compareChanges(accounts: ChangeAccount[], year: number, month: number) {
  const key = periodKey(year, month);
  const prior = month > 1 ? periodKey(year, month - 1) : periodKey(year - 1, month ? 12 : 0);
  const group = { messages: 0, sent: 0, quotes: 0 };
  const rows = accounts.flatMap(a => {
    for (const [date, v] of Object.entries(a.groups)) {
      if (!date.startsWith(key)) continue;
      group.messages += v.messages;
      group.sent += v.sent;
      group.quotes += v.quotes;
    }
    const current = coverage(a, key);
    const previous = coverage(a, prior);
    return a.contacts.flatMap(c => {
      const now = totals(c.months, key);
      const before = totals(c.months, prior);
      if (!now.messages && !before.messages) return [];
      const first = Object.keys(c.months).sort()[0];
      const comparable = current !== "缺失" && previous !== "缺失";
      const x = now.messages - before.messages;
      const y = now.days - before.days;
      const category = first.startsWith(key) ? "首次观察" :
        !comparable ? "覆盖不足" : !now.messages ? "暂未互动" :
        !before.messages ? "恢复互动" :
        x >= 10 && x >= before.messages * 0.5 ? "明显增加" :
        x < 0 ? "减少" : "其他";
      return [{ ...c, uid: JSON.stringify([a.source, a.account, c.id]), source: a.source, account: a.account,
        first: a.first, last: a.last, current, previous, now, before, comparable, category, x, y }];
    });
  }).sort((a, b) => b.now.messages - a.now.messages || b.before.messages - a.before.messages);
  const observed = accounts.filter(a => coverage(a, key) !== "缺失").length;
  const full = accounts.filter(a => [key, prior].every(k => coverage(a, k) === "跨度覆盖")).length;
  return { rows, key, prior, group, observed, full };
}

export type ChangeRow = ReturnType<typeof compareChanges>["rows"][number];

export function history(row: ChangeRow, year: number, month: number, length: number) {
  const end = year * 12 + (month || 12) - 1;
  const { first, last } = row;
  return Array.from({ length }, (_, i) => {
    const n = end - length + 1 + i;
    const date = periodKey(Math.floor(n / 12), n % 12 + 1);
    return { date, value: date < first.slice(0, 7) || date > last.slice(0, 7) ? null : row.months[date]?.messages ?? 0 };
  });
}
