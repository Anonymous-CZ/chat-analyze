import test from "node:test";
import assert from "node:assert/strict";
import { groupBadge, groupCounts, selectGroups } from "../src/lib/group-filter.ts";

const groups = ["demoA", "demoB"].map((account, i) => ({
  session: { source: "wechat", account, id: "sale", name: "福利群" },
  choice: i ? "keep" : "auto", matched: true, hidden: !i,
}));

test("同名群按账号和隐藏状态独立查找", () => {
  assert.deepEqual(selectGroups(groups, "all", " 福利 "), groups);
  assert.deepEqual(selectGroups(groups, "hidden", "demob"), []);
  assert.deepEqual(selectGroups(groups, "keep", "SALE"), [groups[1]]);
  assert.deepEqual(groups.map(groupBadge), ["自动隐藏", "白名单"]);
  assert.equal(groupBadge({ ...groups[0], hidden: false }), "命中规则 · 自动筛选已关");
  assert.equal(groupBadge({ ...groups[0], choice: "hide" }), "手动隐藏");
});

test("包含隐藏群仅改变全局统计口径", () => {
  const r = { total: 6, hidden: 1, messages: 2820, hiddenMessages: 1700, include: true };
  assert.equal(groupCounts(r, false), "群聊 6 → 5 · 群消息 2,820 → 1,120");
  assert.equal(groupCounts(r, true), "群聊 6 → 6 · 群消息 2,820 → 2,820");
  assert.equal(groupCounts({ ...r, include: false }, true), groupCounts(r, false));
});
