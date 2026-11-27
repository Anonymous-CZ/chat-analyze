import type { ExportEvent } from "./types";

type LoggableEvent = Pick<ExportEvent, "kind" | "text" | "progress">;

const PHASE_LABEL: Record<string, string> = {
  start: "开始导出",
  keys: "提取密钥",
  decrypt: "解密数据库",
  parse: "解析会话",
  media: "处理附件",
  done: "完成",
  index: "更新索引",
  stickers: "下载表情",
  partial: "片段快照",
  cancel: "已取消",
  error: "出错",
};

/** phaseLabel 把后端阶段标识转成界面文案，别把 parse / decrypt 直接抛给用户。 */
export function phaseLabel(phase?: string): string {
  if (!phase) return "";
  return PHASE_LABEL[phase] ?? phase;
}

export function exportLogLine(e: LoggableEvent): string {
  const body = e.text || e.progress.message || "";
  if (!body) return "";
  const counter = e.progress.total > 0 ? ` (${e.progress.current}/${e.progress.total})` : "";
  return `${e.kind === "error" ? "!" : "·"} ${body}${counter}`;
}
