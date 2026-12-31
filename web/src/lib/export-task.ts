import type { ExportEvent, ExportSnapshot } from "./types";
import { exportLogLine } from "./export-log.ts";

export type ExportFeed = { snapshot: ExportSnapshot; logs: string[] };

export function mergeExportFeed(prev: ExportFeed | undefined, snapshot: ExportSnapshot, events: ExportEvent[]): ExportFeed {
  const last = prev?.snapshot.jobId === snapshot.jobId ? prev : undefined;
  const cursor = last?.snapshot.nextId ?? 0;
  const fresh = events.filter(e => e.id > cursor);
  const lines = fresh.map(e => {
    const line = exportLogLine(e);
    return line && e.account ? line[0] + " [" + e.account + "] " + line.slice(1) : line;
  }).filter(Boolean);
  if (fresh.length && fresh[0].id > cursor + 1) lines.unshift("…仅显示最近的日志");
  return {
    snapshot: { ...snapshot, request: snapshot.request ?? last?.snapshot.request },
    logs: lines.length ? [...(last?.logs ?? []), ...lines].slice(-400) : last?.logs ?? [],
  };
}

export function exportLabel(s: ExportSnapshot) {
  switch (s.status) {
    case "running": return "导出中";
    case "cancelling": return "正在取消";
    case "finalizing": return "正在收尾";
    case "cancelled": return "已取消";
    case "failed": return s.done ? "部分账号导出失败" : "导出失败";
    case "warning": return "导出结束（有异常）";
    case "succeeded": return s.done === s.total && !s.failed ? "已完成" : "结果异常";
    default: return "等待任务状态";
  }
}
