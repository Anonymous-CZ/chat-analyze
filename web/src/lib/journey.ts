export type Month = { month: string; messages: number; days: number };
export type NodeMessage = { at: number; source: string; session: string; sender: string; preview: string };
type Interval = { start: number; end: number; last: NodeMessage };
export type JourneyData = {
  messages: number;
  months: Month[];
  first: NodeMessage;
  last: NodeMessage;
  longest: Interval & { messages: number };
  silence: Interval | null;
};

export function spanDays(first: string, last: string) {
  // 使用日期键计算自然日，不受本地夏令时切换影响。
  return (Date.parse(last) - Date.parse(first)) / 86400000 + 1;
}

export function summarize(months: Month[]) {
  const byMonth = new Map(months.map((m) => [m.month, m]));
  const first = months[0].month;
  const last = months[months.length - 1].month;
  const years = [];
  let span = 0;
  let activeDays = 0;
  let peak = months[0];
  for (let year = Number(first.slice(0, 4)); year <= Number(last.slice(0, 4)); year++) {
    const cells: (Month | null)[] = [];
    let busiest: Month | null = null;
    let days = 0, messages = 0, active = 0;
    for (let i = 1; i <= 12; i++) {
      const month = year + "-" + String(i).padStart(2, "0");
      if (month < first || month > last) {
        cells.push(null);
        continue;
      }
      span++;
      const m = byMonth.get(month) ?? { month, messages: 0, days: 0 };
      cells.push(m);
      days += m.days;
      messages += m.messages;
      if (m.messages) {
        active++;
        if (!busiest || m.messages > busiest.messages) busiest = m;
        if (m.messages > peak.messages) peak = m;
      }
    }
    activeDays += days;
    years.push({ year, cells, days, messages, active, busiest });
  }
  return { years, span, activeDays, peak };
}

export function elapsed(ms: number) {
  if (ms < 60000) return ms === 0 ? "0 分钟" : "不足 1 分钟";
  const minutes = Math.floor(ms / 60000);
  return [
    Math.floor(minutes / 1440) + " 天",
    Math.floor(minutes / 60) % 24 + " 小时",
    minutes % 60 + " 分钟",
  ].filter((s) => !s.startsWith("0 ")).join(" ");
}
