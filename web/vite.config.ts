import { fileURLToPath } from "node:url";
import { defineConfig } from "vitest/config";
import react from "@vitejs/plugin-react";
import tailwindcss from "@tailwindcss/vite";

// 开发时：浏览器打开 Vite（http://127.0.0.1:5173），/api 代理到 Go 服务（launch 配置 gopi-web-dev + web-dev）。
// Go 服务要用 -dev-origin http://127.0.0.1:5173 启动，否则 Origin 检查会拒绝代理过来的请求。
// host 写死 127.0.0.1：不写时 Vite 在 Windows 上可能只监听 [::1]，用 127.0.0.1 打开会连不上。
// changeOrigin 把 Host 改成目标地址，这样 Go 服务的 Host 检查（防 DNS rebinding）也能通过。
//
// 样式用 Tailwind 4（UI Hub 的 beui 组件需要它，见 src/index.css）；它只扫 src/index.css 里 @source 列出的文件。
export default defineConfig({
  plugins: [react(), tailwindcss()],
  resolve: {
    // 裸的 "shiki" 换成只带 5 种语言的精简版（见 src/shiki-lite.ts），dist 从 11 MB 降下来。
    alias: [{ find: /^shiki$/, replacement: fileURLToPath(new URL("./src/shiki-lite.ts", import.meta.url)) }],
  },
  server: {
    host: "127.0.0.1",
    port: 5173,
    strictPort: true,
    proxy: {
      // GOPI_URL 换目标（launch 配置 web-dev 指向 gopi-web-dev 的 8792，不和自己平时开的 8787 抢端口）。
      "/api": { target: process.env.GOPI_URL ?? "http://127.0.0.1:8787", changeOrigin: true },
    },
  },
  build: {
    outDir: "dist",
    emptyOutDir: true,
  },
  test: {
    environment: "node",
    // web/prototype-hub 是独立的原型工程（有自己的 node_modules），不跑它的文件。
    exclude: ["**/node_modules/**", "prototype-hub/**", "prototype/**"],
  },
});
