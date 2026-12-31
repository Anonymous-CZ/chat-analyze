import test from "node:test";
import assert from "node:assert/strict";
import { dateError, localDay, monthGrid, quickRanges, shiftDay, shiftMonth, validDay } from "../src/lib/calendar.ts";
import { searchFilters } from "../src/lib/session-search.ts";
import { dateRange } from "../src/lib/analysis.ts";

test("周一开头的六行日历覆盖闰日与跨年", () => {
  const days = monthGrid("2023-01-31");
  assert.equal(days.length, 42);
  assert.equal(days[0], "2022-12-26");
  assert.equal(days[6], "2023-01-01");
  assert.ok(monthGrid("2024-02-10").includes("2024-02-29"));
  assert.equal(shiftDay("2024-02-29", 1), "2024-03-01");
  assert.equal(shiftMonth("2024-02-29", 12), "2025-02-28");
  assert.equal(shiftMonth("2025-01-31", -1), "2024-12-31");
  assert.equal(validDay("2023-02-29"), false);
});

test("快捷选择包含今天，单边搜索与必填资料范围分别校验", () => {
  assert.deepEqual(quickRanges("2025-01-01")[0], ["近7天", "2024-12-26", "2025-01-01"]);
  assert.deepEqual(quickRanges("2024-03-01")[3], ["上月", "2024-02-01", "2024-02-29"]);
  const max = "2025-01-01";
  assert.equal(dateError("", max, max, false), "");
  assert.equal(dateError("", "", max, false), "");
  assert.ok(dateError("", max, max, true));
  assert.ok(dateError(max, "2024-12-31", max, true));
  assert.ok(dateError(max, "2025-01-02", max, true));
});

test("日期键保持本地日期，纽约夏令时起止日与搜索和洞察边界一致", () => {
  const zone = process.env.TZ;
  try {
    process.env.TZ = "America/New_York";
    assert.equal(localDay(new Date("2025-01-01T03:00:00Z")), "2024-12-31");
    for (const [day, hours] of [["2025-03-09", 23], ["2025-11-02", 25]]) {
      const { from, to } = searchFilters(day, day);
      assert.equal(to - from + 1, hours * 3600000);
      assert.deepEqual(dateRange("custom", day, day), { from, to });
    }
  } finally {
    if (zone === undefined) delete process.env.TZ;
    else process.env.TZ = zone;
  }
});
