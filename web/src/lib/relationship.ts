export type Side = {
  messages: number;
  starts: number;
  ends: number;
  returns: number;
  replies: number;
  replyMillis: number;
  followups: Record<number, number> | null;
};

export type Month = { month: string; self: Side; peer: Side };
export type RelationshipData =
  | { status: "ok"; months: Month[] }
  | { status: "scope" | "empty" | "ambiguous" };

export const thresholds = [1, 5, 15];

function blank(): Side {
  return { messages: 0, starts: 0, ends: 0, returns: 0, replies: 0, replyMillis: 0, followups: {} };
}

export function totals(months: Month[], side: "self" | "peer") {
  const sum = blank();
  for (const row of months) {
    const item = row[side];
    for (const key of ["messages", "starts", "ends", "returns", "replies", "replyMillis"] as const)
      sum[key] += item[key];
    for (const n of thresholds)
      sum.followups![n] = (sum.followups![n] ?? 0) + (item.followups?.[n] ?? 0);
  }
  return sum;
}

// 只补齐首尾活跃月份之间的空档。没有开场或回复时，比例与均值保持缺失。
export function completeMonths(rows: Month[]) {
  const result: Month[] = [];
  for (const row of rows) {
    const last = result.at(-1);
    if (last) {
      const cursor = new Date(last.month + "-01T00:00:00Z");
      for (;;) {
        cursor.setUTCMonth(cursor.getUTCMonth() + 1);
        const month = cursor.toISOString().slice(0, 7);
        if (month >= row.month) break;
        result.push({ month, self: blank(), peer: blank() });
      }
    }
    result.push(row);
  }
  return result;
}

export function average(s: Side) {
  return s.replies ? s.replyMillis / s.replies / 1000 : null;
}

export function duration(seconds: number | null) {
  if (seconds === null) return "—";
  if (seconds > 0 && seconds < 1) return "不足 1 秒";
  const n = Math.round(seconds);
  return n < 60 ? n + " 秒" : Math.floor(n / 60) + " 分 " + n % 60 + " 秒";
}

export function percent(n: number, total: number) {
  return total ? Math.round(n * 1000 / total) / 10 : null;
}
