import test from "node:test";
import assert from "node:assert/strict";
import { analysisTarget, dateRange } from "../src/lib/analysis.ts";

test("全局分析独立于当前选中的会话", () => {
  const current = { source: "wechat", account: "a", id: "123" };
  assert.deepEqual(analysisTarget("all", "", "", current), {
    scope: "all",
    source: undefined,
    account: undefined,
  });
  assert.deepEqual(analysisTarget("all", "dingtalk", "a", current), {
    scope: "all",
    source: "dingtalk",
    account: "a",
  });
  assert.deepEqual(analysisTarget("session", "", "", current), {
    scope: "session",
    source: "wechat",
    account: "a",
    session: "123",
  });
  assert.equal(analysisTarget("session", "", "", null), null);
  assert.deepEqual(analysisTarget("session", "", "", { source: "mix", id: "朋友" }), {
    scope: "session",
    source: "mix",
    account: undefined,
    session: "朋友",
  });
});

test("按本地日期包含首尾毫秒，拒绝错误范围", () => {
  assert.deepEqual(dateRange("custom", "2024-02-29", "2024-02-29"), {
    from: +new Date(2024, 1, 29),
    to: +new Date(2024, 2, 1) - 1,
  });
  assert.equal(dateRange("custom", "", ""), null);
  assert.equal(dateRange("custom", "2024-03-02", "2024-02-29"), null);
  assert.deepEqual(dateRange("all", "", ""), { from: 0, to: 0 });
  assert.deepEqual(dateRange("1y", "", "", new Date(2024, 1, 29)), {
    from: +new Date(2023, 2, 1),
    to: +new Date(2024, 2, 1) - 1,
  });
});
