// 【RPC 模式】本文件属于 2026-12-10 移植的 RPC 模式（分支 rpc-mode，回退点是标签 pre-rpc-mode）。
//
// 对应 pi 的 packages/coding-agent/src/modes/rpc/jsonl.ts：
//
//	serializeJSONLine ← serializeJsonLine
//	readJSONLines     ← attachJsonlLineReader
//
// RPC 的分帧规则（pi 的 docs/rpc.md "分帧"一节）：每条记录是一个完整的 JSON 对象，以 LF（\n）结尾；
// 只在 LF 处切分，去掉行尾可能有的 CR（接受 CRLF 输入）。
package rpc

import (
	"bufio"
	"encoding/json"
	"errors"
	"io"
)

// serializeJSONLine 对应 pi 的 serializeJsonLine：把一个值序列化成一行 JSONL（结尾带 \n）。
//
// encoding/json 默认把字符串里的 U+2028 / U+2029 转义成   /  ，
// 所以输出里不会出现"会被别的读取器当成换行"的字符；客户端仍然应该只按 \n 切分。
func serializeJSONLine(v any) ([]byte, error) {
	data, err := json.Marshal(v)
	if err != nil {
		return nil, err
	}
	return append(data, '\n'), nil
}

// readJSONLines 对应 pi 的 attachJsonlLineReader：从 r 里按 LF 读出一行行记录，交给 onLine，读到 EOF 或出错为止。
//
// 为什么不用 bufio.Scanner：Scanner 默认一行最多 64 KiB，而 prompt 命令可以带 base64 图片，
// 一行几 MB 很正常。bufio.Reader.ReadBytes 没有长度上限。pi 不用 Node 的 readline 是另一个原因
// （readline 还会在 U+2028 / U+2029 处切分），道理相同：分帧必须严格按 \n。
//
// 最后一行没有 \n 时（对方写完最后一条就关了 stdin）也照样交出去，和 pi 的 onEnd 一样。
// 返回 nil 表示正常读到了 EOF。
func readJSONLines(r io.Reader, onLine func(line []byte)) error {
	br := bufio.NewReader(r)
	for {
		line, err := br.ReadBytes('\n')
		if len(line) > 0 {
			line = trimLineEnd(line)
			onLine(line)
		}
		if errors.Is(err, io.EOF) {
			return nil
		}
		if err != nil {
			return err
		}
	}
}

// trimLineEnd 去掉行尾的 \n 和它前面可能有的 \r（pi 的 emitLine）。
func trimLineEnd(line []byte) []byte {
	if n := len(line); n > 0 && line[n-1] == '\n' {
		line = line[:n-1]
	}
	if n := len(line); n > 0 && line[n-1] == '\r' {
		line = line[:n-1]
	}
	return line
}
