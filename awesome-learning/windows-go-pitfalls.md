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

## testdata 要逐字节保留：在 `.gitattributes` 里标成 `-text`

> 2026-11-13 · 来源：T0.4 录制 SSE 测试数据时

`core.autocrlf=true` 会在检出时把 testdata 里 `.sse` 的换行改成 CRLF，测试数据就和服务端实际发的不一样了（SSE 的换行是协议的一部分）。仓库根目录的 `.gitattributes` 加了 `**/testdata/** -text`，这些文件按字节原样存取。SSE 解析器仍然要能处理 `\r\n`，用手工构造的用例覆盖。

## Git Bash 里 curl -d 带中文会被转成本地代码页

> 2026-11-13 · 来源：T0.4 录制 SSE 测试数据时

在 Git Bash 里执行 `curl -d '{"content":"用一句话介绍 Go 语言"}'`，参数里的中文传给 curl.exe 时变成了本地代码页，服务端报 `invalid unicode code point`。办法：把请求体写成 UTF-8 文件，用 `curl --data-binary @body.json` 发送（`-d @file` 会去掉换行，`--data-binary` 原样发送）。Go 程序自己发 HTTP 没有这个问题，因为 Go 的字符串始终是 UTF-8。

相关：`ai/providers/*/testdata/*.request.json`
