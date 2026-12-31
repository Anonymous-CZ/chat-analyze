import { useInfiniteQuery, useQuery } from "@tanstack/react-query";
import { SearchAssist } from "./search-assist";
import { Search, Sparkles } from "lucide-react";
import { memo, useEffect, useLayoutEffect, useMemo, useRef, useState } from "react";
import { categories, searchFilters } from "../lib/session-search";
import { memberKey } from "../lib/type-stats";
import { api } from "../lib/api";
import { formatDateTime, highlight, sourceLabel } from "../lib/format";
import { filterParams, useApp } from "../lib/state";
import type { Hit, Message } from "../lib/types";
import { cn } from "../lib/utils";
import { Button, Input, Select, Spinner } from "./ui";

// 从命中词附近截取，避免长消息或仅引用命中时看不到关键词。
const Snippet = memo(function Snippet({ message: m, query }: { message: Message; query: string }) {
  const fields = [
    m.text,
    m.voiceText && `[语音转写] ${m.voiceText}`,
    m.quote?.text && `[引用] ${m.quote.text}`,
  ];
  const text = fields.filter(Boolean).join(" · ") || `[${m.kind}]`;
  const lower = text.toLowerCase();
  const offsets = query
    .toLowerCase()
    .split(/\s+/)
    .map((word) => lower.indexOf(word))
    .filter((n) => n >= 0);
  const start = offsets.length ? Math.max(0, Math.min(...offsets) - 20) : 0;
  const excerpt =
    (start ? "…" : "") + text.slice(start, start + 140) + (start + 140 < text.length ? "…" : "");
  return highlight(excerpt, query).map((seg, idx) =>
    seg.hit ? (
      <mark key={idx} className="rounded-sm bg-warning/25 px-0.5 text-primary">
        {seg.text}
      </mark>
    ) : (
      seg.text
    ),
  );
});

// 挂载在页面外层，查看原文后仍能回到之前的筛选、分页和选中项。
export function SearchPalette({ inline = false }: { inline?: boolean }) {
  const { searchOpen: modalOpen, setSearchOpen, source: platform, account: archive,
    clearScope, setCurrent, setAnchor, navigate, current, tab, setTab } = useApp();
  const session = inline ? current : null;
  const searchOpen = inline ? tab === "search" && !!session : modalOpen;
  const source = session ? (session.source === "mix" ? "" : session.source) : platform;
  const account = session ? session.account : archive;
  const [assist, setAssist] = useState(false);
  const [text, setText] = useState("");
  const [debounced, setDebounced] = useState("");
  const [kind, setKind] = useState("");
  const [from, setFrom] = useState("");
  const [to, setTo] = useState("");
  const [order, setOrder] = useState("recent");
  const [sender, setSender] = useState("");
  const results = useRef<HTMLDivElement>(null);
  const restore = useRef<number | null>(null);
  const [active, setActive] = useState(0);
  const dialog = useRef<HTMLDialogElement>(null);
  const selected = useRef<HTMLButtonElement>(null);
  const pointerSelection = useRef(false);
  const query = text.trim();
  const invalid = Boolean(from && to && from > to);
  const showMembers = session?.type === "group" || session?.source === "mix";
  const members = useQuery({
    queryKey: ["search", "members", source, account, session?.id],
    queryFn: ({ signal }) => api.searchMembers(source, account, session!.id, signal),
    enabled: searchOpen && showMembers, staleTime: 300_000, retry: false,
  });
  const member = members.data?.find(m => memberKey(m) === sender);
  const sort = !query && order === "rank" ? "recent" : order;
  const ready = (inline || !!query) && query === debounced && !invalid && (!sender || !!member);
  const meta = useQuery({ queryKey: ["meta"], queryFn: api.meta, staleTime: Infinity, enabled: searchOpen });

  useEffect(() => {
    const id = window.setTimeout(() => setDebounced(query), 220);
    return () => window.clearTimeout(id);
  }, [query]);

  const q = useInfiniteQuery({
    // 离开或继续输入时立刻解除对旧请求的订阅，React Query 会取消 fetch。
    queryKey: ["search", "hits", ready ? query : null, source, account, session?.id, kind, from, to, sender, sort],
    enabled: ready && searchOpen && !assist,
    initialPageParam: "",
    queryFn: ({ pageParam, signal }) =>
      api.search(
        {
          ...filterParams(source, account),
          session: session?.id,
          q: query,
          kind: kind || undefined,
          ...searchFilters(from, to, member),
          order: sort,
          cursor: pageParam || undefined,
          limit: 60,
        },
        signal,
      ),
    getNextPageParam: (page) => page.nextCursor || undefined,
    staleTime: 60_000,
    retry: false,
  });
  const hits = useMemo(() => q.data?.pages.flatMap((page) => page.hits) ?? [], [q.data]);
  useEffect(() => {
    const modal = dialog.current;
    if (!searchOpen || !modal) return;
    modal.showModal();
    return () => modal.close();
  }, [searchOpen]);
  useEffect(() => {
    pointerSelection.current = false;
    setActive(0);
    restore.current = null;
    if (results.current) results.current.scrollTop = 0;
  }, [query, source, account, session?.id, kind, from, to, sender, sort]);
  useLayoutEffect(() => {
    if (!searchOpen || !results.current || restore.current === null || !hits.length) return;
    results.current.scrollTop = restore.current;
    restore.current = null;
    pointerSelection.current = true;
  }, [searchOpen, hits, assist]);
  const activeHit = hits[active];
  useEffect(() => {
    if (!searchOpen || !activeHit) return;
    if (!pointerSelection.current) selected.current?.scrollIntoView({ block: "nearest" });
    pointerSelection.current = false;
  }, [searchOpen, activeHit, assist]);
  useEffect(() => {
    if (hits.length && active >= hits.length) setActive(hits.length - 1);
  }, [active, hits.length]);

  if (!searchOpen && !assist) return null;

  const jump = ({ message, sessionName }: Hit) => {
    // 使用命中的真实会话键。原文接口会补齐会话类型、备注和消息总数。
    if (!inline) setCurrent({
      id: message.sessionId,
      source: message.source,
      account: message.account,
      name: sessionName || message.sessionId,
      type: "",
      messages: 0,
      lastAt: message.sentAt,
    });
    if (inline && !assist) restore.current = results.current?.scrollTop ?? 0;
    const { id, source, account, sessionId } = message;
    setAnchor({ id, source, account, sessionId, local: inline });
    setTab("messages");
    if (inline) return;
    navigate("chat");
    setSearchOpen(false);
  };

  if (session && assist) return (
    <SearchAssist session={session} visible={searchOpen} back={() => setAssist(false)}
      members={members.data ?? []} jump={jump} snippet={(message, terms) => <Snippet message={message} query={terms} />} />
  );

  const content = (
    <div className={inline
      ? "flex h-full flex-col overflow-hidden bg-base"
      : "flex max-h-[80vh] flex-col overflow-hidden rounded-xl border border-line"}>
      <div className="flex h-14 shrink-0 items-center gap-3 border-b border-line px-4">
        <Search className="h-4 w-4 text-tertiary" />
        <input
          autoFocus
          type="search"
          aria-label={inline ? "搜索当前会话" : "检索聊天内容"}
          value={text}
          onChange={(e) => setText(e.target.value)}
          onKeyDown={(e) => {
            if (e.nativeEvent.isComposing) {
              e.stopPropagation();
              return;
            }
            pointerSelection.current = false;
            if (!inline && e.key === "Escape") e.preventDefault();
            if (!hits.length) return;
            if (e.key === "ArrowDown") {
              e.preventDefault();
              if (active === hits.length - 1 && q.hasNextPage) {
                if (!q.isFetching) void q.fetchNextPage();
              } else setActive((i) => Math.min(i + 1, hits.length - 1));
            } else if (e.key === "ArrowUp") {
              e.preventDefault();
              setActive((i) => Math.max(i - 1, 0));
            } else if (e.key === "Enter" && hits[active]) jump(hits[active]);
          }}
          placeholder="检索聊天正文、语音转写和引用"
          className="h-full min-w-0 flex-1 border-0 bg-transparent text-body text-primary placeholder:text-tertiary focus:outline-none"
        />
        {q.isFetching ? <Spinner /> : null}
        {inline && <Button size="sm" variant="secondary" onClick={() => {
          restore.current = results.current?.scrollTop ?? 0;
          setAssist(true);
        }}><Sparkles size={15} />AI 辅助搜索</Button>}
        {!inline && <button
          type="button"
          aria-label="关闭检索"
          onClick={() => setSearchOpen(false)}
          className="rounded-sm bg-panel px-1.5 py-0.5 text-micro text-tertiary"
        >
          Esc
        </button>}
      </div>
      {inline && <div className="flex shrink-0 gap-1 overflow-x-auto border-b border-line px-3 py-2" aria-label="快捷分类">
        {categories.map(([key, label]) => <button key={key} type="button" aria-pressed={kind === key}
          onClick={() => setKind(key)}
          className="shrink-0 rounded-md px-3 py-1.5 text-small text-secondary hover:bg-panel aria-pressed:bg-accent/15 aria-pressed:text-accent-hover">{label}</button>)}
      </div>}
      <div className="flex shrink-0 flex-wrap items-center gap-2 border-b border-line bg-panel px-4 py-2 text-micro text-tertiary">
        <div className="flex min-w-0 flex-1 basis-40 items-center gap-2">
          <span className="truncate">
            {session ? "当前会话" : source ? sourceLabel(source) : "全部平台"} · {account || "全部账号"}
          </span>
          {!inline && (source || account) ? (
            <button type="button" className="shrink-0 text-accent-hover" onClick={clearScope}>
              切回全部
            </button>
          ) : null}
        </div>
        <Select
          className="h-7 w-auto max-w-32 px-1 text-small"
          aria-label="消息类型"
          value={kind}
          onChange={(e) => setKind(e.target.value)}
        >
          <option value="">全部类型</option>
          {inline && <option value="visual">图片与视频</option>}
          {meta.data?.kinds?.map((k) => (
            <option key={k.kind} value={k.kind}>
              {k.kind === "other" ? "其他（不支持细分）" : k.label}
            </option>
          ))}
        </Select>
        {showMembers && <Select aria-label="群成员" value={sender} onChange={e => setSender(e.target.value)} className="h-7 max-w-48 px-1 text-small">
          <option value="">{members.isLoading ? "加载成员…" : "全部成员"}</option>
          {members.data?.map(m => <option key={memberKey(m)} value={memberKey(m)}>
            {m.name || m.sender} · {m.sender || m.account}{session?.source === "mix" ? ` · ${m.source}/${m.account}` : ""}
          </option>)}
          {sender && !member && <option value={sender}>原成员不可用</option>}
        </Select>}
        {showMembers && members.isError && <button className="text-danger" onClick={() => members.refetch()}>成员加载失败，重试</button>}
        {inline && <Select aria-label="结果排序" value={sort} onChange={e => setOrder(e.target.value)} className="h-7 w-auto px-1 text-small">
          <option value="recent">最新在前</option><option value="oldest">最早在前</option>
          <option value="rank" disabled={!query}>相关度</option>
        </Select>}
        <div className="flex min-w-0 items-center gap-1">
          <Input
            type="date"
            className="h-7 min-w-0 max-w-36 px-1 text-small"
            aria-label="开始日期"
            value={from}
            onChange={(e) => setFrom(e.target.value)}
          />
          至
          <Input
            type="date"
            className="h-7 min-w-0 max-w-36 px-1 text-small"
            aria-label="结束日期"
            value={to}
            onChange={(e) => setTo(e.target.value)}
          />
        </div>
        {inline && (from || to || sender || kind || query) && <button className="text-accent-hover" onClick={() => {
          setText(""); setFrom(""); setTo(""); setKind(""); setSender(""); setOrder("recent");
        }}>清空筛选</button>}
      </div>
      <div ref={results} aria-label="搜索结果" className="min-h-0 flex-1 overflow-y-auto overscroll-contain">
        {invalid || !ready || (!hits.length && !q.isError) ? (
          <div className="px-4 py-8 text-center text-small text-tertiary" role="status">
            {invalid
              ? "开始日期不能晚于结束日期"
              : sender && !member ? "请重新选择成员"
              : !query && !inline
                ? "输入关键词，搜索范围内的所有会话"
                : q.isSuccess
                  ? "没有命中，试试其他关键词或筛选条件"
                  : "正在检索…"}
          </div>
        ) : (
          <ul>
            {hits.map((hit, i) => {
              const m = hit.message;
              return (
                <li key={JSON.stringify([m.source, m.account, m.id])}>
                  <button
                    ref={i === active ? selected : null}
                    type="button"
                    onMouseMove={() => {
                      if (i === active) return;
                      pointerSelection.current = true;
                      setActive(i);
                    }}
                    onClick={() => {
                      setActive(i);
                      jump(hit);
                    }}
                    className={cn(
                      "relative flex w-full flex-col gap-1 px-4 py-2.5 text-left transition-colors",
                      i === active ? "bg-accent/10" : "hover:bg-panel",
                    )}
                  >
                    {i === active ? <span className="absolute inset-y-0 left-0 w-0.5 bg-accent" /> : null}
                    <span className="flex w-full items-center gap-2 text-micro text-tertiary">
                      {inline && <span className="shrink-0 rounded bg-elevated px-1 text-secondary">{meta.data?.kinds.find(k => k.kind === m.kind)?.label ?? "未知类型"}</span>}
                      <span className="shrink-0 text-accent-hover">{sourceLabel(m.source)}</span>
                      <span className="max-w-[30%] truncate" title={m.account}>
                        {m.account}
                      </span>
                      <span className="truncate font-medium text-primary">
                        {hit.sessionName || m.sessionId}
                      </span>
                      <span className="ml-auto shrink-0 tnum">{formatDateTime(m.sentAt)}</span>
                    </span>
                    <span className="line-clamp-2 break-all text-small text-secondary">
                      <span className="text-tertiary">
                        {m.isSelf ? "我" : m.senderName || m.senderId || "未知发送者"}：
                      </span>
                      <Snippet message={m} query={query} />
                    </span>
                  </button>
                </li>
              );
            })}
          </ul>
        )}
        {q.isError ? (
          <div role="alert" className="p-3 text-center text-small text-danger">
            {q.error.message}{" "}
            <Button size="sm" onClick={() => (q.isFetchNextPageError ? q.fetchNextPage() : q.refetch())}>
              重试
            </Button>
          </div>
        ) : q.hasNextPage ? (
          <Button
            variant="ghost"
            className="w-full"
            disabled={q.isFetching}
            onClick={() => q.fetchNextPage()}
          >
            {q.isFetchingNextPage ? "加载中…" : "加载更多"}
          </Button>
        ) : null}
      </div>
      <div className="flex shrink-0 items-center gap-4 border-t border-line px-4 py-2 text-micro text-tertiary">
        <span>↑↓ 选择</span>
        <span>Enter 定位原文</span>
        {!inline && <span>Esc 关闭</span>}
        <span className="ml-auto" aria-live="polite">
          {inline && q.data ? `共 ${q.data.pages[0].total} 条 · ` : ""}{hits.length ? `已加载 ${hits.length} 条` : ""}
        </span>
      </div>
    </div>
  );
  if (inline) return content;

  return (
    <dialog
      ref={dialog}
      aria-label="全局检索"
      onCancel={() => setSearchOpen(false)}
      onClick={(e) => {
        if (e.target === e.currentTarget) setSearchOpen(false);
      }}
      className="mx-auto mt-[10vh] w-[min(720px,94vw)] overflow-hidden rounded-xl bg-elevated p-0 shadow-overlay backdrop:bg-black/50"
    >
      {content}
    </dialog>
  );
}
