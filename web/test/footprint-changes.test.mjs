import test from "node:test";
import assert from "node:assert/strict";
import { compareChanges, history } from "../src/lib/footprint-changes.ts";

const bucket = messages => ({ messages, days: 1, starts: 1, replies: 0, last: 1 });
const account = {
  source: "wechat", account: "a", first: "2023-01-01", last: "2025-01-31",
  groups: { "2025-01": { messages: 12, sent: 2, quotes: 1 } },
  contacts: [
    { "2025-01": bucket(1) },
    { "2023-01": bucket(2), "2025-01": bucket(3) },
    { "2024-12": bucket(20), "2025-01": bucket(30) },
    { "2024-12": bucket(2), "2025-01": bucket(1) },
    { "2024-12": bucket(1) },
    { "2024-12": bucket(21), "2025-01": bucket(31) },
  ].map((months, id) => ({ months, id: String(id), name: "同名" })),
};

test("跨年比较区分首次、恢复、零值与明显增加边界", () => {
  const { prior, rows, group } = compareChanges([account], 2025, 1);
  assert.equal(prior, "2024-12");
  assert.deepEqual(group, account.groups["2025-01"]);
  assert.deepEqual(rows.sort((a,b) => Number(a.id)-Number(b.id)).map(r => r.category),
    ["首次观察", "恢复互动", "明显增加", "减少", "暂未互动", "其他"]);
  assert.equal(rows[4].y, -1);
  assert.equal(rows[2].x, 10);
  assert.equal(rows[1].before.messages, 0);
  assert.equal(compareChanges([account], 2025, 0).prior, "2024");
  assert.equal(compareChanges([account], 2025, 0).rows[0].current, "部分覆盖");
});

test("覆盖外月份不可当作零，按身份隔离同名联系人", () => {
  const short = { ...account, first: "2025-01-02", contacts: account.contacts.slice(0, 1) };
  const { rows } = compareChanges([short, { ...short, account: "b" }, { ...short, source: "dingtalk" }], 2025, 1);
  assert.equal(new Set(rows.map(r => r.uid)).size, 3);
  assert.equal(rows[0].comparable, false);
  assert.equal(rows[0].previous, "缺失");
  assert.deepEqual(history(rows[0], 2025, 1, 2).map(p => p.value), [null, 1]);
  assert.equal(compareChanges([short], 2025, 2).rows[0].category, "覆盖不足");
  assert.deepEqual(compareChanges([], 2025, 1).rows, []);
});
