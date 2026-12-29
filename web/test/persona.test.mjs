import test from "node:test";
import assert from "node:assert/strict";
import { calendarRange, matchingSamples } from "../src/lib/persona.ts";

test("时期截止包含闰日，当前年和月不越过今天", () => {
  assert.deepEqual(calendarRange("2024-02", "2025-01-12"), { start: "2024-02-01", end: "2024-02-29" });
  assert.equal(calendarRange("2024", "2025-01-12").end, "2024-12-31");
  for (const period of ["2025", "2025-01"]) assert.equal(calendarRange(period, "2025-01-12").end, "2025-01-12");
  assert.equal(calendarRange("", "2025-01-12").end, "");
});

test("证据可按原句或会话筛选，排除范围不受分页影响", () => {
  const samples = Array.from({ length: 20 }, (_,i) => ({ session: "group", text: "敏感词" + i }));
  assert.equal(matchingSamples(samples,"敏感词").length,20);
  assert.equal(matchingSamples(samples,"GROUP").length,20);
  assert.equal(matchingSamples(samples,"无关").length,0);
});
