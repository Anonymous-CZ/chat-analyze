import { defineConfig } from "vite";
import react from "@vitejs/plugin-react";

// 开发时把 API 与媒体请求代理到本地 Go 服务（默认 127.0.0.1:8099），
// 避免前端另做跨域处理。
export default defineConfig({
  plugins: [react()],
  server: {
    host: "0.0.0.0",
    port: 5173,
    allowedHosts: true,
    proxy: {
      "/api": { target: "http://127.0.0.1:8099", changeOrigin: true },
      "/media": { target: "http://127.0.0.1:8099", changeOrigin: true },
    },
  },
  build: {
    // 产物写进 web/dist，由 build.ps1 复制到 internal/server/webdist。
    // 不直接输出到 embed 目录：那样 go build 会依赖「先构建前端」，
    // 新 clone 的仓库将无法直接编译。
    outDir: "dist",
    emptyOutDir: true,
    sourcemap: false,
    // 图表依赖单独缓存，避免每次更新会话界面都重新打包整个图表库。
    rollupOptions: {
      output: {
        manualChunks(id) {
          if (id.includes("commonjsHelpers") || /\/node_modules\/(react|react-dom|scheduler)\//.test(id))
            return "react";
          if (/\/node_modules\/(echarts|zrender)\//.test(id)) return "charts";
        },
      },
    },
    chunkSizeWarningLimit: 900,
  },
});
