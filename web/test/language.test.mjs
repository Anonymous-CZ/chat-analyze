import test from "node:test";
import assert from "node:assert/strict";
import { languageProfile, comparison } from "../src/lib/language.ts";

const members = [
  { messages: 10, particles: { 呀: 3 }, punctuation: { 问号: 5 }, phrases: [] },
  { messages: 2, particles: { 吗: 2 }, punctuation: {}, phrases: [] },
];
const data = { members, terms: [
  { word: "我们", pos: "代词", stop: true, byMember: { 0: 10 } },
  { word: "项目", pos: "名词", byMember: { 0: 30, 1: 1 } },
  { word: "星河", pos: "未标注", byMember: { 0: 10, 1: 3 } },
] };

test("按成员计算 TTR，包含停用词、未标注及重复出现的词项", () => {
  const a = languageProfile(data, 0);
  assert.equal(a.tokens, 50);
  assert.equal(a.unique, 3);
  assert.equal(a.diversity, 0.06);
  assert.equal(a.sparse, false);
  assert.equal(languageProfile(data, 1).sparse, true);
  assert.equal(languageProfile({ members, terms: [] }, 0).diversity, null);
});

test("词性按词次归一化，语气词和标点按每百条文本比较，缺项为零", () => {
  const profiles = [0, 1].map((i) => languageProfile(data, i));
  const rates = (metric, key) => comparison(profiles, metric).find((r) => r.label === key).values.map((v) => v.rate);
  assert.deepEqual(rates("pos", "未标注"), [20, 75]);
  assert.deepEqual(rates("particles", "呀"), [30, 0]);
  assert.deepEqual(rates("punctuation", "问号"), [50, 0]);
  assert.equal(comparison([profiles[1]], "punctuation").length, 0);
});
