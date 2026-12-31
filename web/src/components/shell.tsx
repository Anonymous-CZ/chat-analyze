import { useQuery } from "@tanstack/react-query";
import {
  FileInput,
  Footprints,
  History,
  LayoutDashboard,
  MessagesSquare,
  Monitor,
  Moon,
  Search,
  Settings,
  Smile,
  Sparkles,
  Sun,
} from "lucide-react";
import type { ReactNode } from "react";
import { api } from "../lib/api";
import { useApp, type RouteName } from "../lib/state";
import { useTheme, type ThemePref } from "../lib/theme";
import { cn } from "../lib/utils";
import { Button } from "./ui";

const NAV: Array<{ name: RouteName; label: string; icon: ReactNode; title?: string }> = [
  { name: "overview", label: "概览", icon: <LayoutDashboard className="h-3.5 w-3.5" /> },
  { name: "chat", label: "会话", icon: <MessagesSquare className="h-3.5 w-3.5" /> },
  { name: "footprint", label: "足迹", icon: <Footprints className="h-4 w-4" aria-hidden="true" /> },
  { name: "personas", label: "历史的我", icon: <History className="h-4 w-4" aria-hidden="true" /> },
  { name: "stickers", label: "表情", icon: <Smile className="h-3.5 w-3.5" /> },
  {
    name: "export",
    label: "导入聊天分析",
    icon: <FileInput className="h-4 w-4" aria-hidden="true" />,
    title: "将本机聊天记录导入当前归档进行分析，或导出独立快照",
  },
];

export function TopBar({ exportStatus }: { exportStatus?: string } = {}) {
  const { route, navigate } = useApp();
  return (
    <header className="fixed inset-x-0 top-0 z-30 flex h-topbar items-center gap-1 overflow-x-auto border-b border-line bg-panel/95 px-2 sm:gap-4 sm:px-4 backdrop-blur">
      <button
        type="button"
        onClick={() => navigate("overview")}
        aria-label="chat-analyze 概览"
        className="hidden shrink-0 items-center gap-2 rounded-md text-subhead font-semibold text-primary transition-colors hover:text-accent-hover min-[360px]:flex sm:pr-2"
      >
        <span className="flex h-6 w-6 items-center justify-center rounded-sm bg-accent text-micro font-bold text-inverse">
          ca
        </span>
        <span className="hidden lg:inline">chat-analyze</span>
      </button>

      <nav className="flex h-full items-center gap-0.5" aria-label="主导航">
        {NAV.map((item) => (
          <NavTab
            key={item.name}
            active={route.name === item.name}
            onClick={() => navigate(item.name)}
            icon={item.icon}
            label={item.name === "export" && exportStatus ? `导入聊天分析 · ${exportStatus}` : item.label}
            title={item.title}
          />
        ))}
      </nav>

      <div className="ml-auto flex shrink-0 items-center gap-1 sm:gap-2">
        <Button
          type="button"
          variant="secondary"
          size="sm"
          onClick={() => navigate("settings")}
          title="设置"
          aria-label="设置"
          aria-current={route.name === "settings" ? "page" : undefined}
          className="px-1.5 min-[520px]:px-3 aria-[current=page]:border-accent aria-[current=page]:bg-accent/10 aria-[current=page]:text-accent-hover"
        >
          <Settings className="h-3.5 w-3.5" aria-hidden="true" />
          <span className="hidden min-[520px]:inline">设置</span>
        </Button>

        <ThemeButton />
      </div>
    </header>
  );
}

function ScopeBar() {
  const { route, source, setSource, account, setAccount, setSearchOpen, openAnalysis, clearScope } = useApp();

  const meta = useQuery({ queryKey: ["meta"], queryFn: api.meta, staleTime: Infinity });
  const accounts = useQuery({ queryKey: ["accounts"], queryFn: api.accounts });

  const sources = meta.data?.sources ?? [];
  const accountList = accounts.data?.accounts ?? [];

  return (
    <div className="flex shrink-0 flex-wrap items-center gap-x-3 gap-y-2 border-b border-line bg-panel px-4 py-2">
      <div className="flex items-center gap-1" aria-label="数据来源">
        <SourceChip active={source === ""} onClick={() => setSource("")} label="全部" />
        {sources.map((s) => (
          <SourceChip
            key={s.id}
            active={source === s.id}
            onClick={() => setSource(s.id)}
            label={s.displayName}
          />
        ))}
      </div>

      <select
        value={account ? JSON.stringify([source, account]) : ""}
        onChange={(e) => {
          if (!e.target.value) return setAccount("");
          const [platform, id] = JSON.parse(e.target.value);
          setSource(platform);
          setAccount(id);
        }}
        aria-label="选择账号"
        className="h-7 max-w-[180px] cursor-pointer truncate rounded-md border border-line-strong bg-inset px-2 text-small text-secondary transition-colors hover:text-primary focus:border-accent focus:outline-none"
      >
        <option value="">全部账号</option>
        {accountList
          .filter((a) => !source || a.source === source)
          .map((a) => (
            <option key={`${a.source}:${a.account}`} value={JSON.stringify([a.source, a.account])}>
              {a.source === "wechat" ? "微信" : a.source === "dingtalk" ? "钉钉" : a.source} · {a.account}
            </option>
          ))}
      </select>

      {source && (
        <button type="button" className="text-micro text-accent-hover" onClick={clearScope}>
          切回全部
        </button>
      )}
      {route.name === "chat" && (
        <div className="ml-auto flex items-center gap-2">
          <Button variant="secondary" size="sm" onClick={() => setSearchOpen(true)}>
            <Search className="h-3.5 w-3.5" />
            全局检索
            <kbd className="hidden text-micro text-tertiary md:inline">
              {navigator.platform.includes("Mac") ? "⌘K" : "Ctrl K"}
            </kbd>
          </Button>
          <Button variant="primary" size="sm" onClick={() => openAnalysis("all")}>
            <Sparkles className="h-3.5 w-3.5" />
            全局分析
          </Button>
        </div>
      )}
    </div>
  );
}

function NavTab({
  active,
  onClick,
  icon,
  label,
  title,
}: {
  active: boolean;
  onClick: () => void;
  icon: ReactNode;
  label: string;
  title?: string;
}) {
  return (
    <button
      type="button"
      onClick={onClick}
      title={title ?? label}
      aria-current={active ? "page" : undefined}
      className={cn(
        "relative flex h-full shrink-0 flex-col items-center justify-center gap-0.5 whitespace-nowrap px-0.5 text-small transition-colors duration-150 ease-calm focus-visible:-outline-offset-2 min-[360px]:px-1 min-[520px]:flex-row min-[520px]:gap-1.5 sm:px-3",
        active ? "text-primary" : "text-secondary hover:text-primary",
      )}
    >
      {icon}
      {label}
      {active ? <span className="absolute inset-x-2 bottom-0 h-0.5 rounded-t-sm bg-accent" /> : null}
    </button>
  );
}

function SourceChip({ active, onClick, label }: { active: boolean; onClick: () => void; label: string }) {
  return (
    <button
      type="button"
      onClick={onClick}
      className={cn(
        "h-6 rounded-sm px-2 text-micro transition-colors duration-150 ease-calm",
        active ? "bg-accent/15 text-accent-hover" : "text-tertiary hover:bg-elevated hover:text-primary",
      )}
    >
      {label}
    </button>
  );
}

const THEME_ICON: Record<ThemePref, ReactNode> = {
  system: <Monitor className="h-3.5 w-3.5" />,
  light: <Sun className="h-3.5 w-3.5" />,
  dark: <Moon className="h-3.5 w-3.5" />,
};

const THEME_LABEL: Record<ThemePref, string> = {
  system: "跟随系统",
  light: "浅色",
  dark: "深色",
};

function ThemeButton() {
  const { pref, cycle } = useTheme();
  return (
    <button
      type="button"
      onClick={cycle}
      title={`主题：${THEME_LABEL[pref]}（点击切换）`}
      aria-label={`主题：${THEME_LABEL[pref]}`}
      className="flex h-7 w-7 items-center justify-center rounded-md border border-line-strong bg-inset text-secondary transition-colors hover:border-accent/60 hover:text-primary"
    >
      {THEME_ICON[pref]}
    </button>
  );
}

export function Shell({ children, exportStatus }: { children: ReactNode; exportStatus?: string }) {
  const { route } = useApp();
  const scoped = route.name === "chat" || route.name === "overview" || route.name === "footprint";
  return (
    <div className="min-h-full bg-base">
      <TopBar exportStatus={exportStatus} />
      <main className={scoped ? "flex h-dvh flex-col pt-topbar" : "pt-topbar"}>
        {scoped && <ScopeBar />}
        <div className={scoped ? "min-h-0 flex-1 overflow-auto" : undefined}>{children}</div>
      </main>
    </div>
  );
}
