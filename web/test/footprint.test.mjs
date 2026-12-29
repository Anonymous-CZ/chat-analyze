import test from "node:test";
import assert from "node:assert/strict";
import { movePeriod, summarize } from "../src/lib/footprint.ts";

const day = { messages: 2, contacts: 1 };
const data = {
  "2023-12-31": day,
  "2024": { messages: 8, contacts: 1 },
  "2024-01": day, "2024-01-01": day,
  "2024-02": { messages: 4, contacts: 1 }, "2024-02-28": day, "2024-02-29": day,
  "2024-03": day, "2024-03-01": day,
};

test("年视图补齐空月，连续天数可跨月，人数不累加各月", () => {
  const s = summarize(data, 2024, 0);
  assert.equal(s.days, 366);
  assert.equal(s.active, 4);
  assert.equal(s.points.length, 12);
  assert.equal(s.points[11].messages, 0);
  assert.equal(s.total.contacts, 1);
  assert.equal(s.peakMonth.date, "2024-02");
  assert.equal(s.peak, "2024-01-01");
  assert.deepEqual([s.longest, s.streakStart, s.streakEnd], [3, "2024-02-28", "2024-03-01"]);
});

test("月视图截断跨月连续天数，缺失周期不虚构高峰", () => {
  const feb = summarize(data, 2024, 2);
  assert.equal(feb.days, 29);
  assert.equal(feb.points.length, 29);
  assert.equal(feb.longest, 2);
  assert.equal(summarize(data, 2024, 1).longest, 1);
  assert.equal(summarize(data, 2024, 4).peak, "");
  assert.equal(summarize({}, 2025, 0).peakMonth, null);
  assert.equal(summarize({}, 2025, 2).days, 28);
});

test("年度和月份翻页跨越年界", () => {
  assert.deepEqual(movePeriod(2024, 0, 1), { year: 2025, month: 0 });
  assert.deepEqual(movePeriod(2024, 1, -1), { year: 2023, month: 12 });
  assert.deepEqual(movePeriod(2023, 12, 1), { year: 2024, month: 1 });
});
