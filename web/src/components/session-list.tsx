import { GroupManager, useGroupReport } from "./group-filter";
import { PanelLeftClose, PanelLeftOpen } from "lucide-react";
import { useQuery } from "@tanstack/react-query";
import { useMemo, useState } from "react";
import { api } from "../lib/api";
import { formatCount, formatTime, sourceLabel } from "../lib/format";
import { useApp } from "../lib/state";
import { cn } from "../lib/utils";
import type { Session } from "../lib/types";
import { EmptyState, Spinner } from "./ui";

const KIND_OPTIONS: { key: KindFilter; label: string }[] = [
  { key: "all", label: "全部" },
  { key: "private", label: "单聊" },
  { key: "group", label: "群聊" },
];

// SessionList 是左栏：280–360px 可拖拽宽度，选中态用 2px 左竖条而非整块高亮。
type KindFilter = "all" | "private" | "group" | "hidden";

export function SessionList() {
  const { source, account, current, setCurrent, navigate } = useApp();
  const [collapsed, setCollapsed] = useState(false);
  const Toggle = collapsed ? PanelLeftOpen : PanelLeftClose;
  const toggleLabel = collapsed ? "展开会话列表" : "收起会话列表";
  const [keyword, setKeyword] = useState("");
  // 单聊 / 群聊过滤只影响左栏列表；来源、账号仍沿用顶栏的全局筛选。
  const [kind, setKind] = useState<KindFilter>("all");

  const [manage, setManage] = useState(false);
  const hidden = kind === "hidden";
  const report = useGroupReport(hidden || manage);
  const q = useQuery({
    queryKey: ["sessions", source, account],
    queryFn: () =>
      api.sessions({
        source: source || undefined,
        account: account || undefined,
        limit: 500,
      }),
  });

  const sessions = useMemo(() => {
    const list = hidden
      ? report.data?.groups?.filter(g => g.hidden).map(g => g.session) ?? []
      : q.data?.sessions ?? [];
    const k = keyword.trim().toLowerCase();
    return list.filter((s) => {
      // 公众号/系统会话归在「全部」里，单聊只留 private（老数据 type 为空时按单聊处理）。
      if (kind === "group" && s.type !== "group") return false;
      if (kind === "private" && s.type !== "private" && s.type !== "") return false;
      if (!k) return true;
      return (
        s.name.toLowerCase().includes(k) ||
        (s.remark ?? "").toLowerCase().includes(k)
      );
    });
  }, [q.data, keyword, kind, hidden, report.data]);

  return (
    <aside className={cn(
      "relative flex h-full shrink-0 flex-col border-r border-line bg-panel",
      collapsed ? "w-16" : "w-[clamp(150px,30vw,320px)]",
    )}>
      <button
        type="button"
        aria-expanded={!collapsed}
        aria-label={toggleLabel}
        title={toggleLabel}
        onClick={() => setCollapsed(!collapsed)}
        className={cn(
          "absolute grid h-8 w-8 place-items-center rounded-md text-secondary hover:bg-elevated hover:text-primary",
          collapsed ? "left-1/2 top-2 -translate-x-1/2" : "right-2 top-3",
        )}
      >
        <Toggle className="h-4 w-4" />
      </button>
      <div hidden={collapsed} className="border-b border-line p-3">
        <input
          value={keyword}
          onChange={(e) => setKeyword(e.target.value)}
          placeholder="过滤会话"
          className="h-8 w-[calc(100%-2rem)] min-w-0 rounded-md border border-line-strong bg-inset px-3 text-small text-primary placeholder:text-tertiary focus:border-accent focus:outline-none"
        />
        <div className="mt-2 flex gap-1" role="group" aria-label="会话类型">
          {KIND_OPTIONS.map((o) => (
            <button
              key={o.key}
              type="button"
              aria-pressed={kind === o.key}
              onClick={() => setKind(o.key)}
              className={cn(
                "h-6 flex-1 whitespace-nowrap rounded px-1 text-micro transition-colors duration-150 ease-calm md:flex-none md:px-2",
                kind === o.key
                  ? "bg-accent/15 text-accent-hover"
                  : "text-secondary hover:bg-elevated hover:text-primary",
              )}
            >
              {o.label}
            </button>
          ))}
        </div>
        <div className="mt-2 flex flex-wrap items-center justify-between gap-1 text-micro">
          <button type="button" className="rounded px-1 py-1 text-accent hover:bg-accent/10"
            onClick={() => setManage(true)}>智能筛群{report.data?.automatic === false ? " · 关" : ""}</button>
          <button type="button" aria-pressed={hidden} onClick={() => setKind(hidden ? "all" : "hidden")}
            className="rounded px-1 py-1 text-secondary hover:bg-elevated aria-pressed:bg-accent/15 aria-pressed:text-accent-hover">
            {hidden ? "返回会话" : `已隐藏群 ${report.data?.hidden ?? "…"}`}
          </button>
        </div>
        <div className="mt-2 flex items-center justify-between px-0.5">
          <span className="section-label">{hidden ? "已隐藏群" : "会话"}</span>
          <span className="text-micro text-tertiary">
            {q.isFetching ? <Spinner className="h-3 w-3" /> : formatCount(sessions.length)}
          </span>
        </div>
      </div>

      <div className={cn("flex-1 overflow-y-auto", collapsed && "mt-12")}>
        {(hidden ? report : q).isError ? (
          <button className="p-3 text-small text-danger" onClick={() => (hidden ? report : q).refetch()}>加载失败，重试</button>
        ) : (hidden ? report : q).isLoading ? (
          <div className="flex h-24 items-center justify-center">
            <Spinner />
          </div>
        ) : sessions.length === 0 ? (
          collapsed ? null : hidden && !keyword.trim() ? <EmptyState title="没有已隐藏群" desc="本范围内没有被隐藏的群聊。" /> : keyword.trim() || kind !== "all" ? (
            <EmptyState title="没有匹配的会话" desc="换个关键词，或切回「全部」看看。" />
          ) : (
            <EmptyState
              title="没有会话"
              desc="先用 chat-analyze export 导出聊天记录，或点右上角重新扫描。"
            />
          )
        ) : (
          <ul>
            {sessions.map((s) => (
              <SessionItem
                key={`${s.source}:${s.account}:${s.id}`}
                collapsed={collapsed}
                session={s}
                active={current?.id === s.id && current?.source === s.source && current?.account === s.account}
                onClick={() => {
                  setCurrent(s);
                  navigate("chat");
                }}
              />
            ))}
          </ul>
        )}
      </div>
      {manage && <GroupManager report={report} close={() => setManage(false)} />}
    </aside>
  );
}

function SessionItem({
  session,
  collapsed,
  active,
  onClick,
}: {
  session: Session;
  collapsed: boolean;
  active: boolean;
  onClick: () => void;
}) {
  const title = session.remark || session.name || session.id;
  const summary = session.lastText || (session.lastKind ? `[${session.lastKind}]` : "暂无消息");
  // 融合会话用 sources 标明来源；单来源会话也能明确显示「微信 / 钉钉」。
  const srcs = session.sources?.length
    ? session.sources
    : session.source && session.source !== "mix"
      ? [session.source]
      : [];

  return (
    <li>
      <button
        type="button"
        onClick={onClick}
        title={collapsed ? title : undefined}
        aria-label={collapsed ? title : undefined}
        aria-current={active || undefined}
        className={cn(
          "relative flex h-14 w-full items-center gap-3 text-left transition-colors duration-150 ease-calm",
          collapsed ? "justify-center" : "px-4",
          active ? "bg-accent/10" : "hover:bg-elevated",
        )}
      >
        {active ? <span className="absolute inset-y-0 left-0 w-0.5 bg-accent" /> : null}

        <span
          className={cn(
            "h-9 w-9 shrink-0 items-center justify-center rounded-full text-small font-medium",
            collapsed ? "flex" : "hidden md:flex",
            session.type === "group"
              ? "bg-info/15 text-info"
              : "bg-elevated text-secondary",
          )}
        >
          {(title[0] ?? "?").toUpperCase()}
        </span>

        <span hidden={collapsed} className="min-w-0 flex-1">
          <span className="flex items-baseline gap-2">
            <span className="truncate text-body font-medium text-primary">{title}</span>
            <span className="ml-auto shrink-0 text-micro text-tertiary tnum">
              {formatTime(session.lastAt)}
            </span>
          </span>
          <span className="flex items-center gap-1.5">
            {srcs.map((s) => (
              <span
                key={s}
                className={cn(
                  "shrink-0 rounded-sm px-1 text-[10px] leading-4",
                  s === "dingtalk"
                    ? "bg-info/12 text-info"
                    : s === "wechat"
                      ? "bg-success/12 text-success"
                      : "bg-elevated text-tertiary",
                )}
              >
                {sourceLabel(s)}
              </span>
            ))}
            <span className="truncate text-small text-secondary">{summary}</span>
          </span>
        </span>
      </button>
    </li>
  );
}
