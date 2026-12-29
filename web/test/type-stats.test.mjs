import test from "node:test";
import assert from "node:assert/strict";
import { describe, histogram, bins, memberKey } from "../src/lib/type-stats.ts";

test("长度频数按样本数加权并采用线性插值", () => {
  const result = describe({ 1: 2, 5: 1, 30: 1 }, 30);
  assert.equal(result.total, 4);
  assert.equal(result.mean, 9.25);
  assert.equal(result.short, 3);
  assert.equal(result.long, 1);
  assert.deepEqual(result.percentiles.map((v) => +v.length.toFixed(2)), [1, 3, 11.25, 22.5]);
  assert.equal(describe({ 30: 1 }, 31).long, 0);
  assert.equal(describe({ 30: 1 }, 30).percentiles[1].length, 30);
  assert.equal(describe({}, 30), null);
});

test("转写按需合并，逐字分布只展示 1 至 25 字，区间完整覆盖所有长度", () => {
  const data = { text: { 1: 1, 25: 2, 26: 1, 200: 1, 201: 2 }, voice: { 1: 2 } };
  const hist = histogram(data, true);
  assert.equal(histogram(data, false)[1], 1);
  assert.deepEqual(histogram({ text: null, voice: null }, true), {});
  const exact = bins(hist, true);
  assert.equal(exact.length, 25);
  assert.equal(exact[0].count, 3);
  assert.equal(exact[1].count, 0);
  assert.equal(exact[24].count, 2);
  const groups = bins(hist, false);
  assert.equal(groups.at(-1).count, 2);
  assert.equal(groups.reduce((a, b) => a + b.count, 0), 9);
});

test("成员选择键区分平台、账号和发送者，昵称变化不影响选择", () => {
  const a = { name: "同名", source: "wechat", account: "a", sender: "u", self: false };
  assert.equal(memberKey(a), memberKey({ ...a, name: "改名" }));
  for (const key of ["source", "account", "sender"])
    assert.notEqual(memberKey(a), memberKey({ ...a, [key]: "other" }));
});
