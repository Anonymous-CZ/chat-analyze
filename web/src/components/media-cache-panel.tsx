import { useQuery } from "@tanstack/react-query";
import { ImageDown, Square } from "lucide-react";
import { useEffect, useRef, useState } from "react";
import { api } from "../lib/api";
import type { TranscodeSnapshot } from "../lib/types";
import { Button, Panel, Select, Spinner } from "./ui";

// MediaCachePanel 是「整个账号补转码」的入口：只写本机缓存，
// 适合导出时选了「稍后按需转码」、又不想逐个会话点一遍的情况。
export function MediaCachePanel() {
  const env = useQuery({ queryKey: ["transcode-env"], queryFn: api.transcodeEnv });
  const accounts = useQuery({ queryKey: ["accounts"], queryFn: api.accounts });

  const list = accounts.data?.accounts ?? [];
  const [pick, setPick] = useState("");
  const [snap, setSnap] = useState<TranscodeSnapshot | null>(null);
  const [err, setErr] = useState("");
  const [note, setNote] = useState("");
  const sinceRef = useRef(0);

  useEffect(() => {
    if (pick || list.length === 0) return;
    setPick(`${list[0].source}:${list[0].account}`);
  }, [list, pick]);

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
          setNote(s.failed > 0 ? `完成，失败 ${s.failed} 张` : `已完成 ${s.done} 张`);
        }
      } catch (e) {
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

  const start = async () => {
    setErr("");
    setNote("");
    const i = pick.indexOf(":");
    if (i <= 0) {
      setErr("请选择一个账号");
      return;
    }
    sinceRef.current = 0;
    try {
      const s = await api.transcodeStart({
        source: pick.slice(0, i),
        account: pick.slice(i + 1),
      });
      setSnap(s);
    } catch (e) {
      setErr(e instanceof Error ? e.message : String(e));
    }
  };

  const total = snap?.total ?? 0;
  const finished = (snap?.done ?? 0) + (snap?.failed ?? 0);
  const percent = total > 0 ? Math.min(100, Math.round((finished / total) * 100)) : 0;

  return (
    <Panel className="mt-4 p-5">
      <div className="mb-3 flex flex-wrap items-center justify-between gap-2">
        <h2 className="text-subhead text-primary">媒体缓存</h2>
        <span className="text-micro text-tertiary">
          {env.data?.ffmpegOk === false ? "未找到 ffmpeg，无法转码" : "只写本机缓存，不改归档"}
        </span>
      </div>

      <div className="flex flex-wrap items-end gap-2">
        <label className="flex min-w-[220px] flex-1 flex-col gap-1.5">
          <span className="text-small text-secondary">账号</span>
          <Select value={pick} onChange={(e) => setPick(e.target.value)} disabled={running}>
            {list.length === 0 ? <option value="">还没有归档账号</option> : null}
            {list.map((a) => (
              <option key={`${a.source}:${a.account}`} value={`${a.source}:${a.account}`}>
                {a.source === "dingtalk" ? "钉钉" : "微信"} · {a.account}
              </option>
            ))}
          </Select>
        </label>

        {running ? (
          <Button variant="danger" size="md" onClick={() => api.transcodeCancel()}>
            <Square className="h-3 w-3" />
            取消
          </Button>
        ) : (
          <Button
            variant="primary"
            size="md"
            onClick={start}
            disabled={!pick || env.data?.ffmpegOk === false}
          >
            <ImageDown className="h-4 w-4" />
            整账号补转码
          </Button>
        )}
      </div>

      {running || (snap && total > 0) ? (
        <div className="mt-3">
          <div className="mb-1.5 flex items-center gap-2 text-micro text-tertiary tnum">
            {running ? <Spinner className="h-3 w-3" /> : null}
            <span>
              {snap?.message || (running ? "查找未转码图片…" : "完成")}
              {total > 0 ? ` · ${finished}/${total}` : ""}
              {snap && snap.failed > 0 ? ` · 失败 ${snap.failed}` : ""}
            </span>
            <span className="ml-auto">{total > 0 ? `${percent}%` : ""}</span>
          </div>
          <div className="h-1.5 overflow-hidden rounded-full bg-elevated">
            <div
              className="h-full rounded-full bg-accent transition-[width] duration-300 ease-calm"
              style={{ width: `${percent}%` }}
            />
          </div>
        </div>
      ) : null}

      {err ? <p className="mt-2 text-micro text-danger">{err}</p> : null}
      {note && !running ? <p className="mt-2 text-micro text-success">{note}</p> : null}

      <p className="mt-3 break-all text-micro text-tertiary">
        缓存位置：{env.data?.cacheDir ?? "—"}。删除缓存不影响归档，只是下次查看要重新转码。
      </p>
    </Panel>
  );
}
