import { AiDrawer } from "./components/ai-drawer";
import { SearchPalette } from "./components/search-palette";
import { Shell } from "./components/shell";
import { useApp } from "./lib/state";
import { ChatRoute } from "./routes/chat";
import { OverviewRoute } from "./routes/overview";
import { SettingsRoute } from "./routes/settings";

// App 只负责路由分发；全局状态在 AppProvider 里，浮层挂在外壳之上。
export function App() {
  const { route } = useApp();

  return (
    <Shell>
      {route.name === "overview" ? <OverviewRoute /> : null}
      {route.name === "chat" ? <ChatRoute /> : null}
      {route.name === "settings" ? <SettingsRoute /> : null}

      <SearchPalette />
      <AiDrawer />
    </Shell>
  );
}
