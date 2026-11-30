import { useQuery } from "@tanstack/react-query";
import { Search } from "lucide-react";
import { useEffect, useMemo, useState } from "react";
import { api } from "../lib/api";
import { formatDateTime, highlight } from "../lib/format";
import { useApp } from "../lib/state";
import { cn } from "../lib/utils";
import type { Hit } from "../lib/types";
import { Spinner } from "./ui";

// SearchPalette 是 ⌘K 浮层：输入即搜、方向键选择、回车跳转。
export function SearchPalette() {
  const { searchOpen, setSearchOpen, source, account, setCurrent, navigate } = useApp();
  const [text, setText] = useState("");
  const [active, setActive] = useState(0);

  const q = useQuery({
    queryKey: ["search", text, source, account],
    queryFn: () =>
      api.search({
        q: text,
        source: source || undefined,
        account: account || undefined,
        limit: 60,
      }),
    enabled: searchOpen && text.trim().length > 0,
  });

  const hits = useMemo(() => q.data?.hits ?? [], [q.data]);

  useEffect(() => {
    setActive(0);
  }, [text]);

  useEffect(() => {
    if (!searchOpen) setText("");
  }, [searchOpen]);

  if (!searchOpen) return null;

  const jump = (hit: Hit) => {
    setCurrent({
      id: hit.message.sessionId,
      source: hit.source,
      account: hit.message.account,
      name: hit.sessionName || hit.message.sessionId,
      type: "private",
      messages: 0,
      lastAt: hit.message.sentAt,
    });
    navigate("chat");
    setSearchOpen(false);
  };

  return (
    <div className="fixed inset-0 z-50 flex items-start justify-center bg-black/50 pt-[15vh]">
      <button
        type="button"
        aria-label="关闭检索"
        className="absolute inset-0"
        onClick={() => setSearchOpen(false)}
      />
      <div className="relative z-10 flex max-h-[70vh] w-[min(640px,90vw)] flex-col overflow-hidden rounded-xl border border-line bg-elevated shadow-overlay">
        <div className="flex h-14 shrink-0 items-center gap-3 border-b border-line px-4">
          <Search className="h-4 w-4 text-tertiary" />
          <input
            autoFocus
            value={text}
            onChange={(e) => setText(e.target.value)}
            onKeyDown={(e) => {
              if (e.key === "ArrowDown") {
                e.preventDefault();
                setActive((i) => Math.min(i + 1, hits.length - 1));
              } else if (e.key === "ArrowUp") {
                e.preventDefault();
                setActive((i) => Math.max(i - 1, 0));
              } else if (e.key === "Enter" && hits[active]) {
                jump(hits[active]);
              }
            }}
            placeholder="搜索聊天内容，两个汉字即可命中"
            className="h-full flex-1 border-0 bg-transparent text-body text-primary placeholder:text-tertiary focus:outline-none"
          />
          {q.isFetching ? <Spinner /> : null}
          <kbd className="rounded-sm bg-panel px-1.5 py-0.5 text-micro text-tertiary">Esc</kbd>
        </div>

        <div className="flex-1 overflow-y-auto">
          {text.trim() === "" ? (
            <div className="px-4 py-8 text-center text-small text-tertiary">
              试试搜索一个人名，或一句话里的关键词
            </div>
          ) : hits.length === 0 && q.isFetched ? (
            <div className="px-4 py-8 text-center text-small text-tertiary">
              没有命中，换个关键词试试
            </div>
          ) : (
            <ul>
              {hits.map((hit, i) => (
                <li key={`${hit.message.source}-${hit.message.id}`}>
                  <button
                    type="button"
                    onMouseEnter={() => setActive(i)}
                    onClick={() => jump(hit)}
                    className={cn(
                      "relative flex w-full flex-col gap-1 px-4 py-2.5 text-left transition-colors",
                      i === active ? "bg-accent/10" : "hover:bg-panel",
                    )}
                  >
                    {i === active ? (
                      <span className="absolute inset-y-0 left-0 w-0.5 bg-accent" />
                    ) : null}
                    <span className="flex items-center gap-2 text-micro text-tertiary">
                      <span
                        className={cn(
                          "h-1.5 w-1.5 rounded-full",
                          hit.source === "dingtalk" ? "bg-info" : "bg-success",
                        )}
                      />
                      <span className="truncate">{hit.sessionName}</span>
                      <span className="ml-auto tnum">{formatDateTime(hit.message.sentAt)}</span>
                    </span>
                    <span className="line-clamp-2 text-small text-secondary">
                      <span className="text-tertiary">{hit.message.senderName}：</span>
                      {hit.message.text ? null : hit.message.voiceText ? (
                        <span className="text-tertiary">[语音转写] </span>
                      ) : null}
                      {highlight(hit.message.text || hit.message.voiceText || "", text).map((seg, idx) =>
                        seg.hit ? (
                          <mark
                            key={idx}
                            className="rounded-sm bg-warning/25 px-0.5 text-primary"
                          >
                            {seg.text}
                          </mark>
                        ) : (
                          <span key={idx}>{seg.text}</span>
                        ),
                      )}
                    </span>
                  </button>
                </li>
              ))}
            </ul>
          )}
        </div>

        <div className="flex shrink-0 items-center gap-4 border-t border-line px-4 py-2 text-micro text-tertiary">
          <span>↑↓ 选择</span>
          <span>Enter 跳转</span>
          <span>Esc 关闭</span>
          <span className="ml-auto">{q.data ? `${q.data.count} 条命中` : ""}</span>
        </div>
      </div>
    </div>
  );
}
