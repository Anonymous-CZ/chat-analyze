export type Count = { messages: number; contacts: number };
export type Footprint = Record<string, Count>;
const empty: Count = { messages: 0, contacts: 0 };
const two = (n: number) => String(n).padStart(2, "0");

// 月份用 1–12 表示，0 表示整年。日期键来自服务端所选时区，只按公历推进。
export function periodKey(year: number, month: number) {
  return String(year) + (month ? "-" + two(month) : "");
}

export function movePeriod(year: number, month: number, step: number) {
  if (!month) return { year: year + step, month: 0 };
  const date = new Date(Date.UTC(year, month - 1 + step, 1));
  return { year: date.getUTCFullYear(), month: date.getUTCMonth() + 1 };
}

export function summarize(data: Footprint, year: number, month: number) {
  const key = periodKey(year, month);
  const total = data[key] ?? empty;
  const start = Date.UTC(year, month ? month - 1 : 0, 1);
  const days = (Date.UTC(year, month || 12, 1) - start) / 86400000;
  const points = Array.from({ length: month ? days : 12 }, (_, i) => {
    const date = key + "-" + two(i + 1);
    return { date, ...(data[date] ?? empty) };
  });
  let active = 0, run = 0, longest = 0, peakCount = 0;
  let peak = "", streakStart = "", streakEnd = "";
  const day = (i: number) => new Date(start + i * 86400000).toISOString().slice(0, 10);
  for (let i = 0; i < days; i++) {
    const date = day(i);
    const count = data[date]?.messages ?? 0;
    if (!count) {
      run = 0;
      continue;
    }
    active++;
    run++;
    if (run > longest) {
      longest = run;
      streakStart = day(i - run + 1);
      streakEnd = date;
    }
    if (count > peakCount) {
      peakCount = count;
      peak = date;
    }
  }
  const peakMonth = !month && active ? points.reduce((a, b) => a.messages >= b.messages ? a : b) : null;
  return { total, days, active, longest, streakStart, streakEnd, peak, peakCount, peakMonth, points };
}
