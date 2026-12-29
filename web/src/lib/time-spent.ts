import { periodKey, type Footprint } from "./footprint.ts";

export type Duration = { privateMs: number; groupMs: number };
export type TimeSpent = Record<string, Duration>;
const empty = (): Duration => ({ privateMs: 0, groupMs: 0 });
export const totalMs = (d: Duration) => d.privateMs + d.groupMs;

export function formatDuration(ms: number) {
  if (!ms) return "0 分钟";
  if (ms < 1000) return "不足 1 秒";
  const seconds = Math.floor(ms / 1000);
  const h = Math.floor(seconds / 3600);
  const m = Math.floor(seconds / 60) % 60;
  const s = seconds % 60;
  return [h && h + " 小时", m && m + " 分", s && s + " 秒"].filter(Boolean).join(" ");
}

export function summarizeSpent(data: TimeSpent, footprint: Footprint, year: number, month: number) {
  const start = Date.UTC(year, month ? month - 1 : 0, 1);
  const days = (Date.UTC(year, month || 12, 1) - start) / 86400000;
  const week = Array.from({ length: 7 }, empty);
  const trend = Array.from({ length: month ? days : 12 }, (_, i) => ({
    date: periodKey(year, month) + "-" + String(i + 1).padStart(2, "0"), ...empty(),
  }));
  const total = empty();
  let active = 0, peak = "", peakMs = 0, measured = 0;
  for (let i = 0; i < days; i++) {
    // UTC 仅用于枚举公历日期，估算区间已由后端按本地午夜切分。
    const date = new Date(start + i * 86400000);
    const key = date.toISOString().slice(0, 10);
    if (footprint[key]?.messages) active++;
    const d = data[key];
    if (!d || !totalMs(d)) continue;
    measured++;
    if (totalMs(d) > peakMs) {
      peak = key;
      peakMs = totalMs(d);
    }
    for (const bucket of [total, week[(date.getUTCDay() + 6) % 7], trend[month ? i : date.getUTCMonth()]]) {
      bucket.privateMs += d.privateMs;
      bucket.groupMs += d.groupMs;
    }
  }
  return { total, active, measured, peak, peakMs, trend, week, average: active ? totalMs(total) / active : null };
}
