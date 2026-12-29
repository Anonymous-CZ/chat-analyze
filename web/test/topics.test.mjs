import test from "node:test";
import assert from "node:assert/strict";
import { filterTerms } from "../src/lib/topics.ts";

const words = [
  { word: "我们", pos: "代词", stop: true, count: 8, byMember: { 0: 4, 1: 4 } },
  { word: "项目", pos: "名词", count: 6, byMember: { 0: 2, 1: 3 } },
  { word: "go", pos: "未标注", count: 4, byMember: { 0: 4 } },
  { word: "周末", pos: "时间词", count: 3, byMember: {} },
];

test("共同词只计不同的已知身份，选择成员后显示该成员的次数", () => {
  const result = filterTerms(words, 1, "", "", true, "", true);
  assert.equal(result.length, 1);
  assert.deepEqual([result[0].word, result[0].count, result[0].people], ["项目", 3, 2]);
  assert.equal(filterTerms(words, 2, "", "", false, "", true).length, 0);
  assert.deepEqual(filterTerms(words, 0, "", "", true, "", false).map((t) => t.word), ["go", "项目"]);
});

test("关键词、词性和停用词可组合且不改动原词频", () => {
  assert.equal(filterTerms(words, -1, "代词", "", false, "", false)[0].word, "我们");
  assert.equal(filterTerms(words, -1, "名词", "项", true, "", false)[0].count, 6);
  assert.equal(filterTerms(words, -1, "", "GO", true, "", false)[0].word, "go");
  assert.deepEqual(filterTerms(words, -1, "", "", true, "项目， GO、周末", false), []);
});
