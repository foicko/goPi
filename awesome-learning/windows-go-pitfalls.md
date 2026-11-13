# Windows 上的 Go 坑

## bash 工具：优先用 Git Bash，找不到再退回 PowerShell

> 2026-11-12 · 来源：Go 版 Pi Agent 的总体建议

pi 专门有一个 `powershell.ts` 来处理 Windows 上的 shell 选择，可以参考。

相关：`study/04-tools/bash.ts`、`study/04-tools/powershell.ts`

## 杀进程要杀掉整棵进程树

> 2026-11-12 · 来源：Go 版 Pi Agent 的总体建议

只杀 shell 进程，它启动的子进程会变成孤儿继续运行。
- Windows：用 Job Object（`golang.org/x/sys/windows`），把子进程放进 job，关闭 job 时整棵树一起结束。
- Unix：设置 `Setpgid`，然后对整个进程组发送 kill。

## 中文 Windows 上命令输出可能是 GBK 编码

> 2026-11-12 · 来源：Go 版 Pi Agent 的总体建议

cmd 和部分程序在中文系统上按 CP936（GBK）输出，直接当 UTF-8 读取会出现乱码。办法：用 `golang.org/x/text/encoding/simplifiedchinese` 转码，或者先执行 `chcp 65001`。

## edit 工具要处理 CRLF

> 2026-11-12 · 来源：Go 版 Pi Agent 的总体建议

模型给出的 `oldText` 通常是 LF 换行，文件里却是 CRLF，精确匹配就会失败。做法：先统一换行符再匹配，写回文件时保留原来的换行风格。

相关：`study/04-tools/edit-diff.ts`

## git 提交时的 "LF will be replaced by CRLF" 警告

> 2026-11-13 · 来源：初始提交时

这是全局设置了 `core.autocrlf=true` 的缘故，仓库里存的仍然是 LF，提交本身没问题。如果想让本地文件也保持 LF（gofmt 默认输出 LF），可以加一个 `.gitattributes`：`* text=auto eol=lf`。
