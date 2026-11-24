import { useQuery } from "@tanstack/react-query";
import { useEffect } from "react";
import { SessionList } from "../components/session-list";
import { MessageStream } from "../components/message-stream";
import { api } from "../lib/api";
import { useApp } from "../lib/state";

// 会话页固定为两栏：会话列表 + 消息流；AI 抽屉是全局覆盖层，不占布局。
export function ChatRoute() {
  const { aiOpen, current, setCurrent, source, account } = useApp();

  // 进入会话页但还没选中时，自动打开最近一个会话：
  // 空着中栏对用户没有信息量，而「最近一个」几乎总是他想看的。
  const q = useQuery({
    queryKey: ["sessions", source, account],
    queryFn: () =>
      api.sessions({ source: source || undefined, account: account || undefined, limit: 100 }),
  });

  useEffect(() => {
    if (current) return;
    const first = q.data?.sessions?.[0];
    if (first) setCurrent(first);
  }, [current, q.data, setCurrent]);

  return (
    <div className="flex h-[calc(100vh-48px)]">
      <SessionList />
      <div
        className={
          aiOpen
            ? "min-w-0 flex-1 pr-[420px] transition-[padding] duration-200 ease-calm"
            : "min-w-0 flex-1"
        }
      >
        <MessageStream />
      </div>
    </div>
  );
}
