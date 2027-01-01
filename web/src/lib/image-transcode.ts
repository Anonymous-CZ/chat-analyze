import type { Message } from "./types";

export function imageTarget(msg: Message, attachment: number) {
  const path = msg.attachments?.[attachment]?.path || "";
  return { source: msg.source, account: msg.account, session: msg.sessionId, message: msg.id, attachment, path };
}
export type ImageTarget = ReturnType<typeof imageTarget>;
export type ImageResult = { state: "running" | "failed" | "native" | "done"; code?: string; reason?: string };

export function imageDiagnostic(t: ImageTarget, result: ImageResult) {
  return [
    "来源：" + t.source, "账号：" + t.account, "会话 ID：" + t.session,
    "消息 ID：" + t.message, "附件 ID：#" + (t.attachment + 1) + "（消息内序号）",
    "错误码：" + result.code, "原因：" + result.reason,
  ].join("\n");
}

export async function transcodeImage(target: ImageTarget, check: boolean): Promise<ImageResult> {
  try {
    const response = await fetch("/api/transcode/image", {
      method: "POST", headers: { "Content-Type": "application/json" },
      body: JSON.stringify({ ...target, check }), signal: AbortSignal.timeout(12000),
    });
    if (response.ok) return await response.json();
  } catch { /* 不把底层异常或请求路径放进可复制信息 */ }
  return { state: "failed", code: "NETWORK", reason: "无法确认任务状态，请检查本地服务后重试" };
}
