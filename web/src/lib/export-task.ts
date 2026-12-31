import type { ExportEvent, ExportSnapshot, ExportSpeed } from "./types";
import { exportLogLine } from "./export-log.ts";

export type ExportFeed = { snapshot: ExportSnapshot; logs: string[] };

export function mergeExportFeed(prev: ExportFeed | undefined, snapshot: ExportSnapshot, events: ExportEvent[]): ExportFeed {
  const last = prev?.snapshot.jobId === snapshot.jobId ? prev : undefined;
  const reset = (last?.snapshot.nextId ?? 0) > snapshot.nextId;
  const cursor = reset ? 0 : last?.snapshot.nextId ?? 0;
  const fresh = events.filter(e => e.id > cursor);
  const lines = fresh.map(e => {
    const line = exportLogLine(e);
    return line && e.account ? line[0] + " [" + e.account + "] " + line.slice(1) : line;
  }).filter(Boolean);
  if (fresh.length && fresh[0].id > cursor + 1) lines.unshift("…仅显示最近的日志");
  const request = snapshot.request ?? last?.snapshot.request;
  const old = reset ? [] : last?.logs ?? [];
  return {
    snapshot: {
      ...snapshot,
      request: request && snapshot.selectedSpeed && request.speed !== snapshot.selectedSpeed
        ? { ...request, speed: snapshot.selectedSpeed } : request,
    },
    logs: lines.length ? [...old, ...lines].slice(-400) : old,
  };
}

export function exportLabel(s: ExportSnapshot) {
  switch (s.status) {
    case "paused": return "已暂停";
    case "pausing": return "正在暂停";
    case "resuming": return "正在恢复";
    case "interrupted": return "任务中断，等待手动恢复";
    case "blocked": return "断点无法读取";
    case "running": return "导出中";
    case "cancelling": return "正在取消";
    case "finalizing": return "正在收尾";
    case "cancelled": return "已取消";
    case "failed": return s.done === s.total ? "收尾失败" : s.done ? "部分账号导出失败" : "导出失败";
    case "warning": return "导出结束（有异常）";
    case "succeeded": return s.done === s.total && !s.failed ? "已完成" : "结果异常";
    default: return "等待任务状态";
  }
}

export function resumable(s?: ExportSnapshot) {
  return !!s && !s.running && ["paused", "interrupted", "failed"].includes(s.status);
}

export const speedNames: Record<ExportSpeed, string> = { safe: "保守", balanced: "均衡", max: "极速" };

export function canTune(s?: ExportSnapshot) {
  return !!s && s.done < s.total && ["running", "resuming", "pausing", "paused", "interrupted", "failed"].includes(s.status);
}

export function speedStatus(s: ExportSnapshot) {
  const selected = s.selectedSpeed ?? s.request?.speed ?? "safe";
  const current = s.appliedSpeed && s.appliedWorkers
    ? `${s.batchActive ? "当前生效" : "最近一批"} · ${speedNames[s.appliedSpeed]}（${s.appliedWorkers} 路）`
    : "尚未处理媒体批次";
  let note = "";
  if (!canTune(s)) {
    if (selected !== s.appliedSpeed) note = "没有后续批次，所选档位未生效";
  } else if (resumable(s) || s.status === "pausing") {
    note = "已保存，继续后在下一批使用";
  } else if (selected !== s.appliedSpeed) {
    note = "待生效，将在下一批切换";
  }
  return { selected, current, note };
}
