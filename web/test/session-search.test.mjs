import test from "node:test";
import assert from "node:assert/strict";
import { categories, searchFilters } from "../src/lib/session-search.ts";

test("日期使用本地日界，成员按来源账号和稳定 ID 筛选", () => {
  const a = searchFilters("2025-03-09", "2025-03-09", {source:"wechat",account:"a",sender:"1",name:"同名"});
  assert.equal(a.from, +new Date(2025, 2, 9));
  assert.equal(a.to + 1, +new Date(2025, 2, 10));
  assert.equal(a.sender, "1");
  assert.equal(a.senderAccount, "a");
  assert.equal(searchFilters("", "").from, undefined);
  assert.deepEqual(categories.map(([k]) => k), ["", "text", "file", "visual", "link", "music", "mini_program", "channel"]);
});
