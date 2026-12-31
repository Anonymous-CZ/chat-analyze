// 手写 SSE 解析：分析接口返回的是 data: {...}\n\n 流，
// 用原生 fetch + ReadableStream 读取，避免为了一个接口引入 SDK。

export interface StreamEvent {
  type: "start" | "delta" | "tool" | "usage" | "done" | "error";
  text?: string;
  // eslint-disable-next-line @typescript-eslint/no-explicit-any
  data?: any;
}

export interface StreamOptions {
  signal?: AbortSignal;
  onEvent: (ev: StreamEvent) => void;
}

// analyzeStream 向 /api/ai/analyze 发起请求并逐个回调事件。
export async function analyzeStream(
  body: Record<string, unknown>,
  opts: StreamOptions,
  endpoint: "/api/search/assist" | "/api/ai/analyze" | "/api/personas/chat" | "/api/personas/tea" = "/api/ai/analyze",
): Promise<void> {
  const resp = await fetch(endpoint, {
    method: "POST",
    headers: { "Content-Type": "application/json", Accept: "text/event-stream" },
    body: JSON.stringify(body),
    signal: opts.signal,
  });

  if (!resp.ok || !resp.body) {
    const text = await resp.text();
    if (endpoint !== "/api/ai/analyze") {
      let message = "对话请求失败";
      try { message = JSON.parse(text).error || message; } catch { /* Non-JSON error page */ }
      opts.onEvent({ type: "error", text: message });
      return;
    }
    console.error("分析请求失败", resp.status, text);
    opts.onEvent({ type: "error", text: `分析请求失败（${resp.status}）` });
    return;
  }

  const reader = resp.body.getReader();
  const decoder = new TextDecoder("utf-8");
  let buffer = "";

  for (;;) {
    const { done, value } = await reader.read();
    if (done) break;
    buffer += decoder.decode(value, { stream: true });

    // 事件以空行分隔；最后一段可能不完整，留在 buffer 里等下一块。
    let idx = buffer.indexOf("\n\n");
    while (idx >= 0) {
      const raw = buffer.slice(0, idx);
      buffer = buffer.slice(idx + 2);
      handleChunk(raw, opts.onEvent);
      idx = buffer.indexOf("\n\n");
    }
  }
  if (buffer.trim()) handleChunk(buffer, opts.onEvent);
}

function handleChunk(raw: string, emit: (ev: StreamEvent) => void) {
  for (const line of raw.split("\n")) {
    const t = line.trim();
    if (!t.startsWith("data:")) continue;
    const payload = t.slice(5).trim();
    if (!payload || payload === "[DONE]") continue;
    const parsed = JSON.parse(payload) as StreamEvent;
    emit(parsed);
  }
}
