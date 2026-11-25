import test from "node:test";
import assert from "node:assert/strict";
import { exportLogLine } from "../src/lib/export-log.ts";

test("phase 事件的 progress.message 应该显示为日志", () => {
  const line = exportLogLine({
    id: 2,
    at: "2026-11-24T18:01:00Z",
    kind: "phase",
    progress: {
      phase: "decrypt",
      current: 0,
      total: 0,
      message: "正在解密钉钉数据库",
    },
  });

  assert.equal(line, "· 正在解密钉钉数据库");
});

test("带计数的 parse 进度应该显示消息与计数", () => {
  const line = exportLogLine({
    id: 4,
    at: "2026-11-24T18:01:00Z",
    kind: "phase",
    progress: {
      phase: "parse",
      current: 63,
      total: 231,
      message: "验收地图修改",
    },
  });

  assert.equal(line, "· 验收地图修改 (63/231)");
});
