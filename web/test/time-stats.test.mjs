import test from "node:test";
import assert from "node:assert/strict";
import { summarizeTime } from "../src/lib/time-stats.ts";

test("含首尾空日期、闰日及跨年缺月，最高并列取最早", () => {
  const s = summarizeTime({
    messages: 4, daily: { "2024-02-29": 2, "2023-12-31": 2 }, slots: { 167: 2, 72: 2 },
  }, "2023-12-30", "2024-03-01");
  assert.equal(s.active, 2);
  assert.equal(s.days, 63);
  assert.equal(s.weekend, 2);
  assert.equal(s.hours[0], 2);
  assert.equal(s.hours[23], 2);
  assert.equal(s.peak, "2023-12-31");
  assert.deepEqual(s.months.map((m) => m.count), [2, 0, 2, 0]);
});

test("夏令时跨日按自然日，区分范围外星期、零值和空数据", () => {
  const counts = { messages: 1, daily: { "2024-03-10": 1 }, slots: { 145: 1 } };
  const s = summarizeTime(counts, "2024-03-09", "2024-03-11");
  assert.equal(s.days, 3);
  assert.deepEqual(s.week, [0, null, null, null, null, 0, 1]);
  assert.equal(summarizeTime(counts, "2024-03-10", "2024-03-10").days, 1);
  assert.equal(summarizeTime({ messages: 0 }, "", ""), null);
});
