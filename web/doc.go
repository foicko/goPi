// Package web 是前端：React + TypeScript + Vite，源码在 web/src。构建产物 web/dist/ 用 go:embed 打包进二进制；
// 开发时用 Vite 的开发服务器，把 /api 代理到 Go 服务（见 vite.config.ts）。
//
//	npm --prefix web install
//	npm --prefix web run build   # 生成 web/dist，然后 go build 才会把它打包进去
//	npm --prefix web test        # reducer 的测试：回放 protocol/testdata 里的 golden 事件流
//
// 前端只认线上事件（docs/event-contract.md）：界面状态 = 对事件流做 reduce（src/state/reducer.ts）。
package web

import "embed"

// Dist 是前端的构建产物。all: 前缀让以 . 开头的文件也被包含：仓库里只提交了一个 dist/.keep，
// 保证没有构建过前端时 go build 也能通过（这时 server 会提示先构建）。
//
//go:embed all:dist
var Dist embed.FS
