import type { ExportEvent } from "./types";

type LoggableEvent = Pick<ExportEvent, "kind" | "text" | "progress">;

export function exportLogLine(e: LoggableEvent): string {
  const body = e.text || e.progress.message || "";
  if (!body) return "";
  const counter = e.progress.total > 0 ? ` (${e.progress.current}/${e.progress.total})` : "";
  return `${e.kind === "error" ? "!" : "·"} ${body}${counter}`;
}
