import { useQuery } from "@tanstack/react-query";
import { useLayoutEffect, useRef, useState } from "react";
import { api } from "../lib/api";
import { dayPosition } from "../lib/day-jump";
import { sourceLabel } from "../lib/format";
import { useApp } from "../lib/state";
import { Button, Select } from "./ui";

export type DaySelection = { cell: HTMLButtonElement; date: string; count: number };

export function DayJump({ selection, params, close }: {
  selection: DaySelection;
  params: Record<string, string | number | undefined>;
  close: () => void;
}) {
  const { cell, date, count } = selection;
  const dialog = useRef<HTMLDialogElement>(null);
  const { setCurrent, setAnchor, setTab, openAnalysis } = useApp();
  const [choice, choose] = useState("");
  const global = params.scope === "all";
  const q = useQuery({
    queryKey: ["insights", "day", params, date],
    queryFn: ({ signal }) => api.dayTargets(params, date, signal),
    retry: false, gcTime: 0, refetchOnWindowFocus: false,
  });
  const targets = q.data ?? [];
  const multiple = global && targets.length > 1;
  const target = multiple ? targets.find(t => key(t.session) === choice) : targets[0];
  function key(s: { source: string; account: string; id: string }) {
    return JSON.stringify([s.source, s.account, s.id]);
  }
  useLayoutEffect(() => {
    const el = dialog.current!;
    const place = () => {
      const { left, top } = dayPosition(cell.getBoundingClientRect(), el.offsetWidth, el.offsetHeight, innerWidth, innerHeight);
      el.style.left = left + "px";
      el.style.top = top + "px";
    };
    el.showModal();
    place();
    const observer = new ResizeObserver(place);
    observer.observe(el);
    window.addEventListener("resize", place);
    window.addEventListener("scroll", place, true);
    return () => {
      observer.disconnect();
      window.removeEventListener("resize", place);
      window.removeEventListener("scroll", place, true);
      el.close();
    };
  }, [cell]);

  function jump() {
    if (!target?.id || q.isFetching || q.isError) return;
    const { id, session } = target;
    close();
    if (global) {
      setCurrent(session);
      openAnalysis(null);
    }
    setAnchor({ id, sessionId: session.id, source: session.source, account: session.account,
      local: true, fromDay: global ? "all" : "session" });
    setTab("messages");
  }

  return (
    <dialog ref={dialog} aria-label="定位当日消息" onCancel={close}
      className="fixed inset-auto m-0 max-h-[calc(100dvh-16px)] w-80 max-w-[calc(100vw-16px)] overflow-auto rounded-lg border border-line bg-elevated p-4 text-small text-primary shadow-overlay backdrop:bg-black/10"
      onClick={e => {
        if (e.target !== e.currentTarget) return;
        const r = e.currentTarget.getBoundingClientRect();
        if (e.clientX < r.left || e.clientX > r.right || e.clientY < r.top || e.clientY > r.bottom) close();
      }}>
      <h3 className="font-semibold tnum">{date} · {count.toLocaleString("zh-CN")} 条消息</h3>
      <div className="my-3 text-secondary" role="status">
        {q.isFetching ? "正在定位…" : q.isError ? (
          <button className="text-danger" onClick={() => q.refetch()}>无法读取当日消息，重试</button>
        ) : multiple ? (
          <Select aria-label="当日会话" className="w-full min-w-0" value={choice} onValueChange={nextValue => choose(nextValue)}>
            <option value="">选择当日会话（{targets.length}）</option>
            {targets.map(({ session: s, messages, id }) => (
              <option key={key(s)} value={key(s)} disabled={!id}>
                {s.remark || s.name || s.id} · {sourceLabel(s.source)} / {s.account} / {s.id} · {messages} 条{!id && "（无有效消息）"}
              </option>
            ))}
          </Select>
        ) : target?.id ? <p className="break-all">跳至当天首条有效消息 · {target.session.remark || target.session.name || target.session.id} · {sourceLabel(target.session.source)} / {target.session.account}</p>
          : "当前范围已无可定位的有效消息"}
      </div>
      <div className="flex justify-end gap-2">
        <Button size="sm" variant="ghost" onClick={close}>取消</Button>
        <Button size="sm" disabled={!target?.id || q.isFetching || q.isError} onClick={jump}>跳转</Button>
      </div>
    </dialog>
  );
}
