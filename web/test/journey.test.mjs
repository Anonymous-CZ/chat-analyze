import test from "node:test";
import assert from "node:assert/strict";
import { elapsed, spanDays, summarize } from "../src/lib/journey.ts";

test("跨年足迹保留空白年和缺月，区分跨度外，并列取最早月份", () => {
  const a = { month: "2024-12", messages: 20, days: 2 };
  const b = { month: "2026-02", messages: 20, days: 1 };
  const { years, peak, activeDays, span } = summarize([a, b]);
  assert.equal(span, 15);
  assert.equal(activeDays, 3);
  assert.equal(peak, a);
  assert.equal(years[0].cells[10], null);
  assert.equal(years[1].active, 0);
  assert.equal(years[1].busiest, null);
  assert.equal(years[2].cells[0].messages, 0);
  assert.equal(years[2].busiest, b);
  assert.equal(years[2].cells[2], null);
});

test("单日、闰日和夏令时跨度按本地日期包含首尾", () => {
  assert.equal(spanDays("2026-11-01", "2026-11-01"), 1);
  assert.equal(spanDays("2024-02-28", "2024-03-01"), 3);
  assert.equal(spanDays("2026-03-07", "2026-03-09"), 3);
  assert.equal(elapsed(90060000), "1 天 1 小时 1 分钟");
  assert.equal(elapsed(100), "不足 1 分钟");
  assert.equal(summarize([{ month: "2024-02", messages: 1, days: 1 }]).span, 1);
});
