import { ImageDown } from "lucide-react";
import { useEffect, useRef, useState } from "react";
import { api } from "../lib/api";
import type { TranscodeSnapshot } from "../lib/types";
import { Spinner } from "./ui";

// TranscodeButton 在会话页给「这一整个会话」补转码 .wxgf 图片。
// 只写本机缓存，不动归档；进度用与导出页一致的轮询方式，避免长连接。
export function TranscodeButton({
  source,
  account,
  sessionId,
}: {
  source: string;
  account: string;
  sessionId: string;
}) {
  const [snap, setSnap] = useState<TranscodeSnapshot | null>(null);
  const [note, setNote] = useState("");
  const [err, setErr] = useState("");
  const sinceRef = useRef(0);
  const noteTimer = useRef<number | undefined>(undefined);

  const running = snap?.running ?? false;

  useEffect(() => {
    if (!running) return;
    let stop = false;
    const tick = async () => {
      try {
        const res = await api.transcodeEvents(sinceRef.current);
        if (stop) return;
        sinceRef.current = res.snapshot.nextId;
        setSnap(res.snapshot);
        if (!res.snapshot.running) {
          const s = res.snapshot;
          setNote(s.failed > 0 ? `失败 ${s.failed} 张` : `已缓存 ${s.done} 张`);
          window.clearTimeout(noteTimer.current);
          noteTimer.current = window.setTimeout(() => setNote(""), 5000);
        }
      } catch (e) {
        if (stop) return;
        console.error("补转码进度轮询失败", e);
      }
    };
    const timer = window.setInterval(tick, 700);
    void tick();
    return () => {
      stop = true;
      window.clearInterval(timer);
    };
  }, [running]);

  useEffect(() => () => window.clearTimeout(noteTimer.current), []);

  const start = async () => {
    setErr("");
    setNote("");
    sinceRef.current = 0;
    try {
      const s = await api.transcodeStart({ source, account, sessionId });
      setSnap(s);
    } catch (e) {
      setErr(e instanceof Error ? e.message : String(e));
    }
  };

  if (!source || !account || !sessionId) return null;

  const label = running
    ? `转码 ${(snap?.done ?? 0) + (snap?.failed ?? 0)}/${snap?.total || "…"}`
    : err || note || "补转码";

  return (
    <button
      type="button"
      onClick={start}
      disabled={running}
      title={
        running
          ? snap?.message || "正在把 wxgf 转成 JPEG 并写入本机缓存"
          : "把这个会话里未转码的图片转成 JPEG（只写本机缓存，不改归档）"
      }
      className={
        running
          ? "inline-flex h-7 cursor-wait items-center gap-1.5 rounded-md px-2.5 text-small text-secondary"
          : "inline-flex h-7 items-center gap-1.5 rounded-md px-2.5 text-small text-secondary transition-colors duration-150 ease-calm hover:bg-elevated hover:text-primary"
      }
    >
      {running ? <Spinner className="h-3 w-3" /> : <ImageDown className="h-3.5 w-3.5" />}
      <span className={err && !running ? "max-w-[160px] truncate text-danger" : "tnum"}>{label}</span>
    </button>
  );
}
