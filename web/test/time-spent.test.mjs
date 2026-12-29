import test from "node:test";
import assert from "node:assert/strict";
import { summarizeSpent, formatDuration, totalMs } from "../src/lib/time-spent.ts";

const footprint = Object.fromEntries(["2023-12-31", "2024-01-01", "2024-02-29", "2024-03-01"].map(d => [d, { messages: 1 }]));
const data = {
  "2023-12-31": { privateMs: 120000, groupMs: 0 },
  "2024-01-01": { privateMs: 180000, groupMs: 180000 },
  "2024-02-29": { privateMs: 0, groupMs: 60000 },
};

test("年度只取当年区间，活跃日含单条消息日，按周一到周日归并", () => {
  const s = summarizeSpent(data, footprint, 2024, 0);
  assert.deepEqual(s.total, { privateMs: 180000, groupMs: 240000 });
  assert.equal(s.average, 140000);
  assert.equal(s.active, 3);
  assert.equal(s.measured, 2);
  assert.equal(s.peak, "2024-01-01");
  assert.equal(totalMs(s.week[0]), 360000);
  assert.equal(totalMs(s.week[3]), 60000);
  assert.equal(s.trend.length, 12);
  assert.equal(totalMs(s.trend[2]), 0);
});

test("闰日、单条与空周期，不虚构最高投入日", () => {
  const feb = summarizeSpent(data, footprint, 2024, 2);
  assert.equal(feb.trend.length, 29);
  assert.equal(feb.trend[28].groupMs, 60000);
  const single = summarizeSpent(data, footprint, 2024, 3);
  assert.equal(single.average, 0);
  assert.equal(single.peak, "");
  assert.equal(summarizeSpent(data, footprint, 2024, 4).average, null);
  assert.equal(formatDuration(0.5), "不足 1 秒");
  assert.equal(formatDuration(3723000), "1 小时 2 分 3 秒");
});
