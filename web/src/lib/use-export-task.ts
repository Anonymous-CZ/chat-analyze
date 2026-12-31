import { useEffect, useRef } from "react";
import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query";
import { api } from "./api";
import { mergeExportFeed, type ExportFeed } from "./export-task";
import { invalidateIndex } from "./index-cache";
import type { ExportStartInput } from "./types";

type Command = ExportStartInput | "pause" | "resume" | "cancel";
const queryKey = ["export-task"];

// 订阅跟随应用。只有显式操作才发 POST，断线和重新挂载只补读事件。
export function useExportTask(visible: boolean) {
  const qc = useQueryClient();
  const feed = useQuery({
    queryKey,
    queryFn: async ({ signal }) => {
      const prev = qc.getQueryData<ExportFeed>(queryKey);
      const { snapshot, events } = await api.exportEvents(
        prev?.snapshot.nextId ?? 0, prev?.snapshot.jobId ?? "",
        AbortSignal.any([signal, AbortSignal.timeout(10000)]),
      );
      return mergeExportFeed(prev, snapshot, events);
    },
    retry: false,
    refetchInterval: q => q.state.status === "error" ? 2000 :
      q.state.data?.snapshot.running ? 600 : visible ? 3000 : 15000,
    refetchIntervalInBackground: true,
  });
  const snap = feed.data?.snapshot;
  const finished = useRef("");
  useEffect(() => {
    if (visible) void qc.invalidateQueries({ queryKey });
  }, [visible, qc]);
  useEffect(() => {
    const version = snap?.jobId + "/" + snap?.revision;
    if (!snap?.jobId || snap.running || finished.current === version) return;
    finished.current = version;
    void invalidateIndex(qc);
    for (const key of ["export-env", "export-accounts", "export-sessions"]) {
      void qc.invalidateQueries({ queryKey: [key] });
    }
  }, [qc, snap]);

  const lock = useRef(false);
  const action = useMutation({
    retry: false,
    networkMode: "always",
    mutationFn: async (input: Command) => {
      if (!snap || feed.isError) throw new Error("请等待任务状态恢复");
      if (typeof input === "string") await api.exportControl(input, snap.jobId, snap.revision);
      else await api.exportStart(input, snap.jobId);
    },
    onSettled: async () => {
      await qc.invalidateQueries({ queryKey });
    },
  });
  async function submit(input: Command) {
    if (lock.current) return;
    lock.current = true;
    try {
      await action.mutateAsync(input);
    } finally {
      lock.current = false;
    }
  }
  return { data: feed.data, offline: feed.isError || feed.isPaused, pending: action.isPending, submit };
}
