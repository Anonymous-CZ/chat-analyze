import { useQuery } from "@tanstack/react-query";
import { useEffect } from "react";
import { SessionList } from "../components/session-list";
import { AnalysisView } from "../components/analysis-view";
import { MessageStream } from "../components/message-stream";
import { api } from "../lib/api";
import { useApp } from "../lib/state";

export function ChatRoute() {
  const { analysis, anchor, current, setCurrent, source, account } = useApp();

  // 进入会话页但还没选中时，自动打开最近一个会话：
  // 空着中栏对用户没有信息量，而「最近一个」几乎总是他想看的。
  const q = useQuery({
    queryKey: ["sessions", source, account],
    queryFn: () =>
      api.sessions({ source: source || undefined, account: account || undefined, limit: 500 }),
  });

  useEffect(() => {
    if (current) return;
    const first = q.data?.sessions?.[0];
    if (first) setCurrent(first);
  }, [current, q.data, setCurrent]);

  return (
    <div className="relative h-full">
      <div className={`flex h-full ${analysis ? "invisible" : ""}`} inert={!!analysis}>
        <SessionList />
        <MessageStream />
      </div>
      {(analysis || anchor?.fromDay === "all") && (
        <div className={`absolute inset-0 ${analysis ? "" : "invisible"}`} inert={!analysis}>
          <AnalysisView scope="all" />
        </div>
      )}
    </div>
  );
}
