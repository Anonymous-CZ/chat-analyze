import { resumable } from "./lib/export-task";
import { useExportTask } from "./lib/use-export-task";
import { useQuery } from "@tanstack/react-query";
import { useEffect } from "react";
import { SearchPalette } from "./components/search-palette";
import { Shell } from "./components/shell";
import { api } from "./lib/api";
import { useApp } from "./lib/state";
import { ChatRoute } from "./routes/chat";
import { ExportRoute } from "./routes/export";
import { FootprintRoute } from "./routes/footprint";
import { PersonasRoute } from "./routes/personas";
import { OverviewRoute } from "./routes/overview";
import { SettingsRoute } from "./routes/settings";
import { StickersRoute } from "./routes/stickers";

// App 只负责路由分发；全局状态在 AppProvider 里，浮层挂在外壳之上。
export function App() {
  const { route, navigate } = useApp();

  const task = useExportTask(route.name === "export");

  // 首次打开且没有任何归档时，直接把用户带到导出向导：
  // 空概览页对一个刚开始用的人没有任何价值。只自动跳一次，避免每次刷新都弹走。
  const env = useQuery({ queryKey: ["export-env"], queryFn: api.exportEnv, staleTime: 5_000 });
  useEffect(() => {
    if (!env.data) return;
    if (env.data.archives > 0) return;
    if (sessionStorage.getItem("ca.exportGuide") === "1") return;
    sessionStorage.setItem("ca.exportGuide", "1");
    navigate("export");
  }, [env.data, navigate]);

  return (
    <Shell exportStatus={task.data?.snapshot.running ? "导出中" : resumable(task.data?.snapshot) ? "待继续" : ""}>
      {route.name === "overview" ? <OverviewRoute /> : null}
      {route.name === "chat" ? <ChatRoute /> : null}
      {route.name === "footprint" ? <FootprintRoute /> : null}
      {route.name === "personas" ? <PersonasRoute /> : null}
      {route.name === "stickers" ? <StickersRoute /> : null}
      {route.name === "settings" ? <SettingsRoute /> : null}
      {route.name === "export" ? <ExportRoute task={task} /> : null}

      <SearchPalette />
    </Shell>
  );
}
