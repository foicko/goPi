import react from '@vitejs/plugin-react'
import tailwindcss from '@tailwindcss/vite'
import { defineConfig } from 'vite'

// 原型连真实的 goPi 后端（和 web/ 的开发模式一样）：/api 代理到 Go 服务。
// 后端默认是 8790（不和平时用的 8787 抢端口），启动方式（launch 配置 gopi-web-hub）：
//   go run ./cmd/gopi -web -demo -addr 127.0.0.1:8790 -dev-origin http://127.0.0.1:5174
// 不带 -dev-origin，Origin 检查会拒绝代理过来的请求。GOPI_URL 可以改后端地址。
//
// 数据层（api.ts、state/reducer.ts、state/events.ts）直接复用 web/src 里的文件，
// 所以要允许 Vite 读上一级目录（server.fs.allow）。
const target = process.env.GOPI_URL ?? 'http://127.0.0.1:8790'

export default defineConfig({
  plugins: [react(), tailwindcss()],
  server: {
    host: '127.0.0.1',
    port: 5174,
    strictPort: true,
    fs: { allow: ['..'] },
    proxy: {
      '/api': { target, changeOrigin: true },
    },
  },
})
