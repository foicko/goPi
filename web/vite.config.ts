import { defineConfig } from "vitest/config";
import react from "@vitejs/plugin-react";

// 开发时：浏览器打开 Vite（http://localhost:5173），/api 代理到 Go 服务。
// Go 服务要用 -dev-origin http://localhost:5173 启动，否则 Origin 检查会拒绝代理过来的请求。
// changeOrigin 把 Host 改成目标地址，这样 Go 服务的 Host 检查（防 DNS rebinding）也能通过。
export default defineConfig({
  plugins: [react()],
  server: {
    port: 5173,
    strictPort: true,
    proxy: {
      "/api": { target: "http://127.0.0.1:8787", changeOrigin: true },
    },
  },
  build: {
    outDir: "dist",
    emptyOutDir: true,
  },
  test: {
    environment: "node",
  },
});
