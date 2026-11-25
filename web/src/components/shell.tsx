import { useQuery } from "@tanstack/react-query";
import {
  LayoutDashboard,
  MessageSquare,
  Search,
  Settings,
  Sparkles,
  Upload,
} from "lucide-react";
import type { ReactNode } from "react";
import { api } from "../lib/api";
import { useApp } from "../lib/state";
import { cn } from "../lib/utils";
import { Badge, Button } from "./ui";

// TopBar 是固定顶栏：48px，包含来源切换、账号选择、检索与设置入口。
export function TopBar() {
  const { route, navigate, source, setSource, account, setAccount, setSearchOpen, setAiOpen } =
    useApp();

  const meta = useQuery({ queryKey: ["meta"], queryFn: api.meta, staleTime: Infinity });
  const accounts = useQuery({ queryKey: ["accounts"], queryFn: api.accounts });

  const sources = meta.data?.sources ?? [];
  const accountList = accounts.data?.accounts ?? [];

  return (
    <header className="fixed inset-x-0 top-0 z-30 flex h-topbar items-center gap-4 border-b border-line bg-panel/95 px-4 backdrop-blur">
      <button
        type="button"
        onClick={() => navigate("overview")}
        className="flex items-center gap-2 rounded-md px-1 py-1 text-subhead font-semibold text-primary transition-colors hover:text-accent-hover"
      >
        <span className="flex h-6 w-6 items-center justify-center rounded-sm bg-accent text-micro font-bold text-inverse">
          ca
        </span>
        chat-analyze
      </button>

      <nav className="flex items-center gap-1" aria-label="视图切换">
        <Segment active={source === ""} onClick={() => setSource("")} label="融合" />
        {sources.map((s) => (
          <Segment
            key={s.id}
            active={source === s.id}
            onClick={() => setSource(s.id)}
            label={s.displayName}
          />
        ))}
      </nav>

      <select
        value={account}
        onChange={(e) => setAccount(e.target.value)}
        aria-label="选择账号"
        className="h-7 max-w-[220px] cursor-pointer rounded-md border border-line-strong bg-inset px-2 text-small text-secondary transition-colors hover:text-primary focus:border-accent focus:outline-none"
      >
        <option value="">全部账号</option>
        {accountList
          .filter((a) => !source || a.source === source)
          .map((a) => (
            <option key={`${a.source}:${a.account}`} value={a.account}>
              {a.source === "wechat" ? "微信" : a.source === "dingtalk" ? "钉钉" : a.source} ·{" "}
              {a.account}（{a.sessions}）
            </option>
          ))}
      </select>

      <div className="ml-auto flex items-center gap-2">
        {meta.data?.info.ffmpegOk === false ? (
          <Badge tone="warning">ffmpeg 未就绪</Badge>
        ) : null}

        <button
          type="button"
          onClick={() => setSearchOpen(true)}
          className="group flex h-7 items-center gap-2 rounded-md border border-line-strong bg-inset px-2.5 text-small text-tertiary transition-colors hover:border-accent/60 hover:text-secondary"
        >
          <Search className="h-3.5 w-3.5" />
          <span>检索聊天记录</span>
          <kbd className="rounded-sm bg-elevated px-1 text-micro text-tertiary">⌘K</kbd>
        </button>

        <Button variant="secondary" size="sm" onClick={() => navigate("export")} title="导出聊天记录">
          <Upload className="h-3.5 w-3.5" />
          导出数据
        </Button>

        <Button variant="ghost" size="sm" onClick={() => setAiOpen(true)} title="AI 分析">
          <Sparkles className="h-3.5 w-3.5" />
          AI 分析
        </Button>

        <div className="flex items-center gap-1 rounded-md border border-line bg-elevated p-0.5">
          <IconTab
            active={route.name === "overview"}
            onClick={() => navigate("overview")}
            label="概览"
          >
            <LayoutDashboard className="h-3.5 w-3.5" />
          </IconTab>
          <IconTab active={route.name === "chat"} onClick={() => navigate("chat")} label="会话">
            <MessageSquare className="h-3.5 w-3.5" />
          </IconTab>
          <IconTab
            active={route.name === "export"}
            onClick={() => navigate("export")}
            label="导出"
          >
            <Upload className="h-3.5 w-3.5" />
          </IconTab>
          <IconTab
            active={route.name === "settings"}
            onClick={() => navigate("settings")}
            label="设置"
          >
            <Settings className="h-3.5 w-3.5" />
          </IconTab>
        </div>
      </div>
    </header>
  );
}

function Segment({
  active,
  onClick,
  label,
}: {
  active: boolean;
  onClick: () => void;
  label: string;
}) {
  return (
    <button
      type="button"
      onClick={onClick}
      className={cn(
        "h-7 rounded-md px-2.5 text-small transition-colors duration-150 ease-calm",
        active
          ? "bg-accent/12 text-accent-hover"
          : "text-secondary hover:bg-elevated hover:text-primary",
      )}
    >
      {label}
    </button>
  );
}

function IconTab({
  active,
  onClick,
  label,
  children,
}: {
  active: boolean;
  onClick: () => void;
  label: string;
  children: ReactNode;
}) {
  return (
    <button
      type="button"
      onClick={onClick}
      title={label}
      aria-label={label}
      aria-current={active ? "page" : undefined}
      className={cn(
        "flex h-6 w-7 items-center justify-center rounded-sm transition-colors duration-150 ease-calm",
        active ? "bg-accent/15 text-accent-hover" : "text-tertiary hover:text-primary",
      )}
    >
      {children}
    </button>
  );
}

// Shell 提供固定顶栏 + 主内容区，主区预留 pt-topbar 避免被遮挡。
export function Shell({ children }: { children: ReactNode }) {
  return (
    <div className="min-h-full bg-base">
      <TopBar />
      <main className="pt-topbar">{children}</main>
    </div>
  );
}
