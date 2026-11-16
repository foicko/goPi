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

## Job Object 的三个细节：先启动再放进 Job、不设 KILL_ON_JOB_CLOSE、正常结束不杀

> 2026-11-13 · 来源：实现 `tools/shell`（批次 1）时

- **先启动再放进 Job**：Go 的 `exec.Cmd` 没有"以挂起状态创建进程"的选项，只能 `Start` 之后 `OpenProcess` + `AssignProcessToJobObject`。中间有极短的窗口，shell 刚启动时还来不及创建子进程，实际影响很小。放不进去时（例如本进程所在的 Job 不允许嵌套）退回只杀 shell 本身。
- **不设 `JOB_OBJECT_LIMIT_KILL_ON_JOB_CLOSE`**：设了的话，关闭 Job 句柄就会杀掉里面所有进程，命令正常结束后用户故意留在后台的进程（`npm run dev &`）也会被杀。pi 也是只在中断和超时时杀进程树（它用 `taskkill /F /T`）。
- **`TerminateJobObject` 能杀掉"脱离"的孙进程**：父进程已经退出，孙进程仍然在 Job 里；`taskkill /T` 靠父子关系遍历，父进程没了就找不到它们。测试 `TestRunTimeoutKillsTree` 用"1.5 秒后写文件的孙进程"验证。
- 另外加了 `CREATE_NEW_PROCESS_GROUP | CREATE_NO_WINDOW`：子进程不和我们共用控制台，用户在终端按 Ctrl+C 不会直接打到子进程上，也不会弹黑窗口。

相关：[tools/shell/proc_windows.go](../tools/shell/proc_windows.go)、[tools/shell/shell_test.go](../tools/shell/shell_test.go)

## 后台进程占着管道，`cmd.Wait` 会一直等：设 `WaitDelay`

> 2026-11-13 · 来源：实现 `tools/shell`（批次 1）时

`exec.Cmd` 用管道收集输出时，`Wait` 要等管道的写端全部关闭。命令 `sleep 100 &` 启动的后台进程继承了 stdout，shell 退出了它还开着，`Wait` 就会一直卡到它结束。Go 1.20 起的 `cmd.WaitDelay`：进程退出（或 ctx 取消）后最多再等这么久，然后强制关闭管道，`Wait` 返回 `exec.ErrWaitDelay`（当作正常结束处理）。goPi 设成 2 秒。

## GBK 要按行判断，不能整段判断

> 2026-11-13 · 来源：实现 `tools/shell` 的 `Decode` 时

同一段输出里经常混着两种编码：git、go 这类程序输出 UTF-8，cmd 内置命令和系统错误信息（"系统找不到指定的文件。"）是 GBK。所以按行处理：这一行是合法 UTF-8 就原样保留，否则在代码页 936 下按 GBK 解码，其他情况把非法字节换成 U+FFFD。合法 UTF-8 被误判成 GBK 的概率很低（GBK 的双字节序列很少恰好也是合法 UTF-8）。

原计划直接调 Windows API（`MultiByteToWideChar`），实际改用 `golang.org/x/text`：它本来就是 JSON Schema 库的间接依赖，而且在 Linux 上也能测。代码页用 `GetACP()` 读，测试里可以替换。

相关：[tools/shell/shell.go](../tools/shell/shell.go) 的 `Decode`

## Go 源代码里不能直接出现 BOM 字符

> 2026-11-14 · 来源：写 edit 工具的 `splitBom` 时编译失败

Go 编译器只允许文件开头有 BOM（U+FEFF），出现在中间会报 `invalid BOM in the middle of the file`。要在字符串里表示它，写成转义：`"\xEF\xBB\xBF"`（UTF-8 字节）或 `"\uFEFF"`。看不见的字符（各种 Unicode 空格、弯引号）也最好写成 `\u` 转义，读代码的人才知道那里有什么（`tools/edit_diff.go` 的 `utf8BOM` 和宽松匹配的几个正则）。

## Windows PowerShell 5.1 的管道会在两个程序之间加上 BOM

> 2026-11-15 · 来源：检查 goPi 还有没有使用问题时，`gopi -json ... | go run ./cmd/eventcheck` 在 PowerShell 里报 `invalid character '﻿' looking for beginning of value`，同一条命令在 Git Bash 里通过

- PowerShell 5.1 不把一个程序的字节原样交给下一个：它先按控制台编码把输出读成字符串，再按 `$OutputEncoding` 重新编码写进下一个程序的 stdin。`$OutputEncoding` 是带 BOM 的 UTF-8 时（用户的 profile 常这样设，好让中文不乱码），下一个程序收到的第一行就多出 `EF BB BF`。gopi 自己的输出没有 BOM（用 bash 的 `od -c` 看过）。
- 读 JSONL 的程序应该容忍开头的 BOM：[cmd/eventcheck/main.go](../cmd/eventcheck/main.go) 的 `skipBOM` 用 `bufio.Reader.Peek(3)` 看一眼，是 BOM 就 `Discard(3)`。只去开头那一个，后面的行不会有。
- 同类问题：PowerShell 5.1 里 `>` 写的文件是 UTF-16LE，`2>&1` 会把 native 程序的 stderr 包成错误记录。要原样传字节，用 Git Bash 或 `cmd /c "a | b"`。
