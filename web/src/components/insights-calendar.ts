// 后端已按本地日期分桶。用 UTC 推进日历格，避免夏令时或浏览器时区改变日期键。
export function calendarYear(year: number, daily: Record<string, number>) {
  const start = Date.UTC(year, 0, 1);
  const offset = (new Date(start).getUTCDay() + 6) % 7;
  const length = (Date.UTC(year + 1, 0, 1) - start) / 86400000;
  const days = Array.from({ length }, (_, i) => {
    const date = new Date(start + i * 86400000).toISOString().slice(0, 10);
    return {
      date,
      count: daily[date] ?? 0,
      row: (i + offset) % 7,
      week: Math.floor((i + offset) / 7),
    };
  });
  return { days, weeks: Math.ceil((length + offset) / 7) };
}
