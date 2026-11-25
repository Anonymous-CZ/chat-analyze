import { createContext, useContext, useEffect, useMemo, useState, type ReactNode } from "react";

// 主题三态：跟随系统 / 浅色 / 深色。
// 选择写进 localStorage，首屏由 index.html 的内联脚本先落一次，避免刷新时闪白。

export type ThemePref = "system" | "light" | "dark";

const STORAGE_KEY = "ca.theme";

interface ThemeState {
  pref: ThemePref;
  /** 当前实际生效的主题（把 system 解析后的结果） */
  resolved: "light" | "dark";
  setPref: (p: ThemePref) => void;
  cycle: () => void;
}

const Ctx = createContext<ThemeState | null>(null);

function systemTheme(): "light" | "dark" {
  return window.matchMedia("(prefers-color-scheme: light)").matches ? "light" : "dark";
}

function apply(pref: ThemePref): "light" | "dark" {
  const resolved = pref === "system" ? systemTheme() : pref;
  document.documentElement.dataset.theme = resolved;
  document.documentElement.style.colorScheme = resolved;
  return resolved;
}

function readPref(): ThemePref {
  const raw = localStorage.getItem(STORAGE_KEY);
  if (raw === "light" || raw === "dark" || raw === "system") return raw;
  return "system";
}

export function ThemeProvider({ children }: { children: ReactNode }) {
  const [pref, setPrefState] = useState<ThemePref>(() => readPref());
  const [resolved, setResolved] = useState<"light" | "dark">(() => apply(readPref()));

  useEffect(() => {
    setResolved(apply(pref));
    localStorage.setItem(STORAGE_KEY, pref);
  }, [pref]);

  // 跟随系统时，系统切换到深浅色要实时生效。
  useEffect(() => {
    if (pref !== "system") return;
    const mq = window.matchMedia("(prefers-color-scheme: light)");
    const onChange = () => setResolved(apply("system"));
    mq.addEventListener("change", onChange);
    return () => mq.removeEventListener("change", onChange);
  }, [pref]);

  const value = useMemo<ThemeState>(
    () => ({
      pref,
      resolved,
      setPref: setPrefState,
      cycle: () =>
        setPrefState((p) => (p === "system" ? "light" : p === "light" ? "dark" : "system")),
    }),
    [pref, resolved],
  );

  return <Ctx.Provider value={value}>{children}</Ctx.Provider>;
}

export function useTheme(): ThemeState {
  const ctx = useContext(Ctx);
  if (!ctx) throw new Error("useTheme 必须在 ThemeProvider 内使用");
  return ctx;
}
