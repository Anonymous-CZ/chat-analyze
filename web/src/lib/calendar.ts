// 只在 UTC 中运算日期键，不用当地时间戳加减 24 小时。筛选边界仍由各业务按原时区转换。
export function localDay(now = new Date()) {
  return key(now.getFullYear(), now.getMonth() + 1, now.getDate());
}

function key(year: number, month: number, day: number) {
  return new Date(Date.UTC(year, month - 1, day)).toISOString().slice(0, 10);
}

export function validDay(day: string) {
  if (!/^\d{4}-\d{2}-\d{2}$/.test(day)) return false;
  const [y, m, d] = day.split("-").map(Number);
  return y >= 1970 && key(y, m, d) === day;
}

export function shiftDay(day: string, days: number) {
  const [y, m, d] = day.split("-").map(Number);
  return key(y, m, d + days);
}

export function shiftMonth(day: string, months: number) {
  const [y, m, d] = day.split("-").map(Number);
  const last = new Date(Date.UTC(y, m + months, 0)).getUTCDate();
  return key(y, m + months, Math.min(d, last));
}

export function monthGrid(day: string) {
  const first = day.slice(0, 7) + "-01";
  const offset = (new Date(first + "T00:00:00Z").getUTCDay() + 6) % 7;
  return Array.from({ length: 42 }, (_, i) => shiftDay(first, i - offset));
}

export function quickRanges(today: string): [string, string, string][] {
  const first = today.slice(0, 7) + "-01";
  return [
    ["近7天", shiftDay(today, -6), today],
    ["近30天", shiftDay(today, -29), today],
    ["本月", first, today],
    ["上月", shiftMonth(first, -1), shiftDay(first, -1)],
    ["今年", today.slice(0, 4) + "-01-01", today],
  ];
}

export function dateError(start: string, end: string, max: string, required: boolean) {
  if (required && (!start || !end)) return "请选择完整日期";
  if ((start && !validDay(start)) || (end && !validDay(end))) return "请输入有效日期，例如 2024-02-29";
  if (start > max || end > max) return "日期不能晚于 " + max;
  if (start && end && start > end) return "开始日期不能晚于结束日期";
  return "";
}
