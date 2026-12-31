import test from "node:test";
import assert from "node:assert/strict";
import { mergeExportFeed, exportLabel, resumable, canTune, speedStatus } from "../src/lib/export-task.ts";

const event = id => ({ id, account: "demo:a", text: "解析 " + id, progress: {} });
test("重连按任务补日志，不重复，保留原始导出参数", () => {
  const request = { sessions: ["one"], dest: "copy" };
  const a = mergeExportFeed(undefined, { jobId: "a", nextId: 1, request }, [event(1)]);
  const b = mergeExportFeed(a, { jobId: "a", nextId: 2 }, [event(1), event(2)]);
  assert.equal(b.logs.length, 2);
  assert.equal(b.snapshot.request, request);
  const c = mergeExportFeed(b, { jobId: "b", nextId: 1 }, [event(1)]);
  assert.equal(c.logs.length, 1);
  assert.equal(c.snapshot.request, undefined);
  assert.match(c.logs[0], /demo:a/);
});

test("收尾、失败、取消及不完整计数不能显示已完成", () => {
  for (const status of ["finalizing", "cancelled", "failed", "warning", "succeeded"]) {
    assert.notEqual(exportLabel({status, total: 2, done: 1}), "已完成");
  }
  assert.equal(exportLabel({status:"succeeded", total:2, done:2}), "已完成");
})

test("中断与暂停仅在停止运行后允许手动恢复，取消后不能恢复", () => {
  for (const status of ["paused", "interrupted", "failed"]) {
    assert.ok(resumable({ status, running: false }));
    assert.ok(!resumable({ status, running: true }));
  }
  for (const status of ["cancelled", "succeeded", "pausing", "resuming", "blocked"]) {
    assert.ok(!resumable({ status, running: false }));
  }
  const before = mergeExportFeed(undefined, { jobId: "a", nextId: 5 }, [event(5)]);
  const after = mergeExportFeed(before, { jobId: "a", nextId: 1 }, [event(1)]);
  assert.equal(after.logs.length, 1);
  assert.match(after.logs[0], /解析 1/);
});

test("切换档位时增量快照更新选择，不冒充正在执行的批次", () => {
  const request = { speed: "safe", sessions: ["s"], dest: "demo" };
  const start = { jobId: "x", status: "running", running: true, done: 0, total: 1, nextId: 0,
    batchActive: true, appliedSpeed: "safe", appliedWorkers: 1, selectedSpeed: "safe" };
  const prev = mergeExportFeed(undefined, { ...start, request }, []);
  const next = mergeExportFeed(prev, { ...start, selectedSpeed: "max" }, []);
  assert.equal(prev.snapshot.request.speed, "safe");
  assert.deepEqual(next.snapshot.request, { ...request, speed: "max" });
  assert.equal(speedStatus(next.snapshot).selected, "max");
  assert.match(speedStatus(next.snapshot).current, /保守.*1 路/);
  assert.match(speedStatus(next.snapshot).note, /待生效/);
  assert.equal(speedStatus({ ...next.snapshot, appliedSpeed: "max", appliedWorkers: 6 }).note, "");
});

test("暂停可调，收尾和取消时锁定，最后一批不误报已切换", () => {
  const paused = { status: "paused", running: false, selectedSpeed: "balanced", total: 2, done: 1 };
  assert.ok(canTune(paused));
  assert.match(speedStatus(paused).note, /继续后/);
  assert.ok(!canTune({ ...paused, done: 2 }));
  for (const status of ["cancelling", "cancelled", "finalizing", "succeeded", "blocked"]) {
    const ended = { ...paused, status };
    assert.ok(!canTune(ended));
    assert.match(speedStatus(ended).note, /未生效/);
  }
});
