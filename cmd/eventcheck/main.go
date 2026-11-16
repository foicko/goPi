// Command eventcheck 检查一段 Envelope JSONL（`gopi -json` 的输出、SSE 抓下来的内容、golden 文件）
// 是否满足 docs/event-contract.md，用的就是 protocol.CheckStream。
//
//	go run ./cmd/gopi -json -yes -p "..." | go run ./cmd/eventcheck
//	go run ./cmd/eventcheck protocol/testdata/tools.jsonl
package main

import (
	"bufio"
	"bytes"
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
	if err := protocol.CheckStream(skipBOM(in)); err != nil {
		fmt.Fprintf(os.Stderr, "eventcheck: %s: %v\n", name, err)
		os.Exit(1)
	}
	fmt.Fprintf(os.Stderr, "eventcheck: %s: ok\n", name)
}

// skipBOM 去掉输入开头的 UTF-8 BOM（EF BB BF）。goPi 自己的输出没有 BOM，但 Windows PowerShell 5.1
// 在两个程序之间转发管道时会按 $OutputEncoding 重新编码并加上 BOM，第一行就解析失败。
// 这是 goPi 自己加的工具，pi 没有对应文件。
func skipBOM(r io.Reader) io.Reader {
	br := bufio.NewReader(r)
	if head, _ := br.Peek(3); bytes.Equal(head, []byte{0xEF, 0xBB, 0xBF}) {
		br.Discard(3)
	}
	return br
}
