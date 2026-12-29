import type { Identity } from "./type-stats";

export type TimeCounts = {
  messages: number;
  daily: Record<string, number>;
  slots: Record<number, number>;
};
export type TimeStats = {
  start: string;
  end: string;
  all: TimeCounts;
  members: (Identity & TimeCounts)[];
};

export const weekdays = ["周一", "周二", "周三", "周四", "周五", "周六", "周日"];

export function summarizeTime(counts: TimeCounts, start: string, end: string) {
  if (!counts.messages) return null;
  // 后端已经按所选时区生成日期键。用 UTC 计算自然日序号，避免夏令时误差。
  const first = Date.parse(start);
  const days = (Date.parse(end) - first) / 86400000 + 1;
  const startWeekday = (new Date(first).getUTCDay() + 6) % 7;
  const dates = Object.keys(counts.daily).sort();
  const peak = dates.reduce((a, b) => counts.daily[b] > counts.daily[a] ? b : a);
  const totals = new Map<string, number>();
  for (const d of dates) {
    const month = d.slice(0, 7);
    totals.set(month, (totals.get(month) ?? 0) + counts.daily[d]);
  }
  const months = [];
  const cursor = new Date(first);
  cursor.setUTCDate(1);
  while (+cursor <= Date.parse(end)) {
    const month = cursor.toISOString().slice(0, 7);
    months.push({ month, count: totals.get(month) ?? 0 });
    cursor.setUTCMonth(cursor.getUTCMonth() + 1);
  }
  const hours = Array<number>(24).fill(0);
  const week = weekdays.map((_, i) => {
    if ((i - startWeekday + 7) % 7 >= days) return null;
    let n = 0;
    for (let h = 0; h < 24; h++) {
      const value = counts.slots[i * 24 + h] ?? 0;
      hours[h] += value;
      n += value;
    }
    return n;
  });
  return {
    days, active: dates.length, peak, hours, week, months,
    weekend: (week[5] ?? 0) + (week[6] ?? 0),
  };
}
