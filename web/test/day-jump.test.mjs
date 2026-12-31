import test from "node:test";
import assert from "node:assert/strict";
import { dayPosition } from "../src/lib/day-jump.ts";

test("热力图确认框避开视窗边缘并在底部向上展开", () => {
  const cell = {left: 345, width: 15, top: 560, bottom: 575};
  assert.deepEqual(dayPosition(cell, 320, 160, 360, 600), {left: 32, top: 392});
  assert.deepEqual(dayPosition({...cell, left: 0, top: 10, bottom: 25}, 300, 160, 320, 600), {left: 8, top: 33});
});
