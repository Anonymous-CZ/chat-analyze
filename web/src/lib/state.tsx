import { createContext, useCallback, useContext, useEffect, useMemo, useState, type ReactNode } from "react";
import type { Message, Session } from "./types";

// 路由用 hash，不需要 router 库：

export type RouteName = "overview" | "chat" | "stickers" | "footprint" | "personas" | "settings" | "export";

export interface Route {
  name: RouteName;
}

function parseHash(): Route {
  const h = window.location.hash.replace(/^#\/?/, "");
  if (h.startsWith("settings")) return { name: "settings" };
  if (h.startsWith("chat")) return { name: "chat" };
  if (h.startsWith("stickers")) return { name: "stickers" };
  if (h === "footprint") return { name: "footprint" };
  if (h === "personas") return { name: "personas" };
  if (h.startsWith("export")) return { name: "export" };
  return { name: "overview" };
}

type ChatTab = "messages" | "search" | "insights" | "ai";
type Anchor = Pick<Message, "id" | "source" | "account" | "sessionId"> & { local: boolean; fromDay?: "all" | "session"; fromTopic?: boolean };

interface AppState {
  tab: ChatTab;
  setTab: (tab: ChatTab) => void;
  route: Route;
  navigate: (name: RouteName) => void;

  // source 为空串表示融合视图
  source: string;
  setSource: (s: string) => void;
  account: string;
  setAccount: (a: string) => void;

  current: Session | null;
  setCurrent: (s: Session | null) => void;

  analysis: "all" | null;
  openAnalysis: (scope: "all" | null) => void;
  anchor: Anchor | null;
  setAnchor: (anchor: Anchor | null) => void;
  clearScope: () => void;

  searchOpen: boolean;
  setSearchOpen: (v: boolean) => void;
}

const Ctx = createContext<AppState | null>(null);

export function AppProvider({ children }: { children: ReactNode }) {
  const [route, setRoute] = useState<Route>(() => parseHash());
  const [source, setSource] = useState("");
  const [account, setAccount] = useState("");
  const [current, updateCurrent] = useState<Session | null>(null);
  const [analysis, openAnalysis] = useState<"all" | null>(null);
  const [tab, setTab] = useState<ChatTab>("messages");
  const [anchor, setAnchor] = useState<Anchor | null>(null);
  const setCurrent = useCallback((session: Session | null) => {
    setAnchor(null);
    updateCurrent(session);
  }, []);
  const [searchOpen, setSearchOpen] = useState(false);

  useEffect(() => {
    const onHash = () => {
      const next = parseHash();
      setRoute(next);
      if (next.name !== "chat") {
        openAnalysis(null);
        setSearchOpen(false);
      }
    };
    window.addEventListener("hashchange", onHash);
    return () => window.removeEventListener("hashchange", onHash);
  }, []);

  const navigate = useCallback((name: RouteName) => {
    window.location.hash = `#/${name}`;
    setRoute({ name });
  }, []);

  // 切换来源/账号意味着「当前会话」已经不属于新的筛选范围，
  // 必须立刻清空，否则会话页会继续显示上一个来源的消息。
  const pickSource = useCallback((s: string) => {
    setSource(s);
    setCurrent(null);
    setAccount("");
  }, []);

  const pickAccount = useCallback((a: string) => {
    setAccount(a);
    setCurrent(null);
  }, []);

  const clearScope = useCallback(() => pickSource(""), [pickSource]);
  useEffect(() => {
    if (searchOpen) openAnalysis(null);
  }, [searchOpen]);

  useEffect(() => {
    const onKey = (e: KeyboardEvent) => {
      const meta = e.metaKey || e.ctrlKey;
      if (meta && e.key.toLowerCase() === "k") {
        e.preventDefault();
        navigate("chat");
        setSearchOpen((v) => !v);
        return;
      }
      if (e.key === "Escape") {
        setSearchOpen(false);
      }
    };
    window.addEventListener("keydown", onKey);
    return () => window.removeEventListener("keydown", onKey);
  }, [navigate]);

  const value = useMemo<AppState>(
    () => ({
      route,
      navigate,
      source,
      setSource: pickSource,
      account,
      setAccount: pickAccount,
      current,
      setCurrent,
      analysis,
      openAnalysis,
      tab,
      anchor,
      setTab,
      setAnchor,
      clearScope,
      searchOpen,
      setSearchOpen,
    }),
    [
      route,
      navigate,
      pickSource,
      pickAccount,
      source,
      account,
      current,
      setCurrent,
      analysis,
      tab,
      anchor,
      clearScope,
      searchOpen,
    ],
  );

  return <Ctx.Provider value={value}>{children}</Ctx.Provider>;
}

export function useApp(): AppState {
  const ctx = useContext(Ctx);
  if (!ctx) throw new Error("useApp 必须在 AppProvider 内使用");
  return ctx;
}

// filterParams 把当前来源/账号转成 API 查询参数。
export function filterParams(source: string, account: string) {
  return {
    source: source || undefined,
    account: account || undefined,
  };
}
