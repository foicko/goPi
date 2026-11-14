package main

// 终端里的工具审批：protocol.ApprovalGate 决定要不要问，这里只负责"怎么问"。

import (
	"bufio"
	"context"
	"fmt"
	"os"
	"strings"

	"gopi/protocol"
)

// terminalAsk 在终端里问用户：y 允许一次，a 本次运行内总是允许这个工具，其他（包括直接回车）拒绝。
//
// 默认拒绝：审批的意义就是"不确定时不执行"。stdin 读不到东西（被重定向到空文件、管道已关闭）时也是拒绝，
// 并提示用 -yes。这里不用"stdin 是不是终端"来判断，因为 Windows 上的 Git Bash（mintty）给程序的 stdin 是管道。
func terminalAsk(in *bufio.Reader, color bool) func(ctx context.Context, req protocol.ApprovalRequest) (protocol.Decision, error) {
	style := func(code, s string) string {
		if !color {
			return s
		}
		return "\x1b[" + code + "m" + s + "\x1b[0m"
	}
	return func(ctx context.Context, req protocol.ApprovalRequest) (protocol.Decision, error) {
		fmt.Fprintf(os.Stderr, "%s %s %s\n  %s ",
			style("33", "? 允许执行"), req.ToolName, clip(string(req.Args), 500),
			style("2", "[y] 允许一次  [a] 总是允许 "+req.ToolName+"  [n] 拒绝 >"))

		// 读一行放在单独的 goroutine 里，这样等输入时按 Ctrl+C（ctx 被取消）能立刻返回。
		// 那个 goroutine 会一直阻塞在读上，不过进程马上就要退出了，没有关系。
		line := make(chan string, 1)
		go func() {
			s, err := in.ReadString('\n')
			if err != nil && s == "" {
				s = "\x00eof"
			}
			line <- s
		}()

		select {
		case <-ctx.Done():
			fmt.Fprintln(os.Stderr)
			return "", ctx.Err()
		case s := <-line:
			switch strings.ToLower(strings.TrimSpace(s)) {
			case "y", "yes":
				return protocol.DecisionOnce, nil
			case "a", "always":
				return protocol.DecisionAlways, nil
			case "\x00eof":
				fmt.Fprintln(os.Stderr, "\n  读不到输入，按拒绝处理（不想被询问可以加 -yes）")
				return protocol.DecisionDeny, nil
			default:
				return protocol.DecisionDeny, nil
			}
		}
	}
}
