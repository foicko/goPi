// Package tools 实现编码工具：read、write、edit、bash（Windows 上没有 Git Bash 时是 powershell），以及输出截断。
// 对应 pi 的 packages/coding-agent/src/core/tools（study/04-tools）。
//
// 文件和 pi 的对应：
//
//	truncate.go        ← truncate.ts            TruncateHead / TruncateTail / FormatSize
//	path.go            ← path-utils.ts          路径规范化、读文件时的变体查找
//	mutation_queue.go  ← file-mutation-queue.ts 同一文件的修改排队
//	read.go            ← read.ts
//	write.go           ← write.ts
//	edit.go            ← edit.ts                参数兼容、读写流程
//	edit_diff.go       ← edit-diff.ts           精确 / 宽松匹配、多处替换、保留 CRLF 和 BOM、diff
//	bash.go            ← bash.ts、powershell.ts  节流的进度、尾部截断、完整输出存临时文件
//	tools.go           ← index.ts               CodingTools
//
// 工具只通过 tools/env 的 Env 接口访问文件系统和 shell，测试跑在 env.NewMemory 上。
// 下层的子包：env（执行环境接口 + 本地 / 内存实现）、shell（找 shell、超时、杀进程树、GBK 解码）、diff（edit 的 diff）。
package tools
