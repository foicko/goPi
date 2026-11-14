// Command eventcheck 检查一段 Envelope JSONL（`gopi -json` 的输出、SSE 抓下来的内容、golden 文件）
// 是否满足 docs/event-contract.md，用的就是 protocol.CheckStream。
//
//	go run ./cmd/gopi -json -yes -p "..." | go run ./cmd/eventcheck
//	go run ./cmd/eventcheck protocol/testdata/tools.jsonl
package main

import (
	"fmt"
	"io"
	"os"

	"gopi/protocol"
)

func main() {
	var in io.Reader = os.Stdin
	name := "stdin"
	if len(os.Args) > 1 {
		f, err := os.Open(os.Args[1])
		if err != nil {
			fmt.Fprintln(os.Stderr, "eventcheck:", err)
			os.Exit(2)
		}
		defer f.Close()
		in, name = f, os.Args[1]
	}
	if err := protocol.CheckStream(in); err != nil {
		fmt.Fprintf(os.Stderr, "eventcheck: %s: %v\n", name, err)
		os.Exit(1)
	}
	fmt.Fprintf(os.Stderr, "eventcheck: %s: ok\n", name)
}
