/**
 * 【学习导读】packages/coding-agent/src/modes/rpc/jsonl.ts —— JSONL 分帧 → goPi（会话文件、调试日志）
 *
 * JSONL = 每行一个 JSON。看似简单，但有一个坑：只能按 \n 切分。
 * Node 的 readline 还会按 U+2028 / U+2029 切分，而这两个字符在 JSON 字符串里是合法的，会把一条记录切坏。
 * Go 里 bufio.Scanner 默认只按 \n 切，没有这个问题；但默认单行上限 64KB，要用 scanner.Buffer 调大，
 * 否则一条很长的消息（比如大段工具输出）会导致 "token too long" 错误。
 *
 * goPi 的 Web 层用 SSE 而不是 stdin/stdout 的 JSONL，但会话文件（06-session）仍然是 JSONL。
 *
 * 带【注】的中文注释是 goPi 加的学习注释，其余英文注释是 pi 原文。
 */
import type { Readable } from "node:stream";
import { StringDecoder } from "node:string_decoder";

/**
 * Serialize a single strict JSONL record.
 *
 * Framing is LF-only. Payload strings may contain other Unicode separators such as
 * U+2028 and U+2029. Clients must split records on `\n` only.
 */
export function serializeJsonLine(value: unknown): string {
	return `${JSON.stringify(value)}\n`;
}

/**
 * Attach an LF-only JSONL reader to a stream.
 *
 * This intentionally does not use Node readline. Readline splits on additional
 * Unicode separators that are valid inside JSON strings and therefore does not
 * implement strict JSONL framing.
 */
// 【注】按 \n 切行，兼容 \r\n（去掉行尾的 \r）。StringDecoder 保证多字节字符跨块时不被切坏。
export function attachJsonlLineReader(stream: Readable, onLine: (line: string) => void): () => void {
	const decoder = new StringDecoder("utf8");
	let buffer = "";

	const emitLine = (line: string) => {
		onLine(line.endsWith("\r") ? line.slice(0, -1) : line);
	};

	const onData = (chunk: string | Buffer) => {
		buffer += typeof chunk === "string" ? chunk : decoder.write(chunk);

		while (true) {
			const newlineIndex = buffer.indexOf("\n");
			if (newlineIndex === -1) {
				return;
			}

			emitLine(buffer.slice(0, newlineIndex));
			buffer = buffer.slice(newlineIndex + 1);
		}
	};

	const onEnd = () => {
		buffer += decoder.end();
		if (buffer.length > 0) {
			emitLine(buffer);
			buffer = "";
		}
	};

	stream.on("data", onData);
	stream.on("end", onEnd);

	return () => {
		stream.off("data", onData);
		stream.off("end", onEnd);
	};
}
