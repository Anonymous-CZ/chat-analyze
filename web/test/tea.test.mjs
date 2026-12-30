import test from "node:test";
import assert from "node:assert/strict";
import { remaining, validBatch } from "../src/lib/tea.ts";

test("只续接未发言的人物，结束后不再自动续接", () => {
  const round = { queue:["a","b","c"], replies:[{id:"a"}] };
  assert.deepEqual(remaining(),[]);
  assert.deepEqual(remaining(round),["b","c"]);
  assert.deepEqual(remaining({...round,stopped:true}),[]);
  assert.deepEqual(remaining({...round,replies:[1,2,3]}),[]);
});

test("确认列表必须顺序匹配、版本连续、每位一次且最多六人", () => {
  const plan = (id,i) => ({id,revision:4+i,ticket:"nonce"});
  const ids = ["a","b","c"];
  assert.ok(validBatch(ids.map(plan),ids,4));
  assert.ok(!validBatch(ids.map(plan).reverse(),ids,4));
  assert.ok(!validBatch(ids.map(plan),ids,3));
  assert.ok(!validBatch(["a","a"].map(plan),["a","a"],4));
  assert.ok(!validBatch([{...plan("a",0),ticket:""}],ids,4));
  const many = [..."abcdefg"];
  assert.ok(!validBatch(many.map(plan),many,4));
});
