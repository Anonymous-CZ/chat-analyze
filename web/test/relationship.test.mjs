import test from "node:test";
import assert from "node:assert/strict";
import { average, completeMonths, duration, percent, totals } from "../src/lib/relationship.ts";

const empty = { messages: 0, starts: 0, ends: 0, replies: 0, returns: 0, replyMillis: 0, followups: null };
const rows = [
  { month: "2025-12", peer: empty, self: { ...empty, replies: 1, replyMillis: 60000, followups: { 5: 1 } } },
  { month: "2026-02", peer: empty, self: { ...empty, replies: 3, replyMillis: 20000, followups: { 5: 2 } } },
];

test("按响应次数加权，连发按阈值独立累计", () => {
  const sum = totals(rows, "self");
  assert.equal(average(sum), 20);
  assert.equal(sum.followups[5], 3);
  assert.equal(sum.followups[1], 0);
  assert.equal(duration(0), "0 秒");
  assert.equal(duration(61), "1 分 1 秒");
});

test("跨年空月保留零次与缺少样本的区别", () => {
  const result = completeMonths(rows);
  assert.equal(result[1].month, "2026-01");
  assert.equal(result[1].self.starts, 0);
  assert.equal(duration(average(result[1].peer)), "—");
  assert.equal(percent(0, 0), null);
  assert.equal(percent(0, 1), 0);
  assert.equal(percent(2, 3), 66.7);
  assert.deepEqual(completeMonths([]), []);
});
