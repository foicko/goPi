package session

import (
	"bufio"
	"bytes"
	"encoding/json"
	"io"

	"gopi/ai"
)

const (
	archiveThreshold    = 32 << 10
	estimatedImageChars = 4800
)

// readLine reads up to and including the next '\n' (or EOF) without allocating
// a new slice per line. The returned slice aliases either the reader's buffer
// or buf and is valid only until the next call to readLine.
func readLine(r *bufio.Reader, buf []byte) (line []byte, nextBuf []byte, err error) {
	frag, err := r.ReadSlice('\n')
	if err != bufio.ErrBufferFull {
		return frag, buf, err
	}
	buf = append(buf[:0], frag...)
	for err == bufio.ErrBufferFull {
		frag, err = r.ReadSlice('\n')
		buf = append(buf, frag...)
	}
	return buf, buf, err
}

// decodePagedToolResult extracts metadata and estimated content size from a
// large toolResult JSONL entry without unmarshaling its content or details
// payloads. If the line is not a well-formed toolResult message entry, it
// returns ok=false so the caller falls back to full json.Unmarshal.
func decodePagedToolResult(line []byte) (Entry, int, bool) {
	i := skipWS(line, 0)
	if i >= len(line) || line[i] != '{' {
		return Entry{}, 0, false
	}
	i = skipWS(line, i+1)

	var (
		e          Entry
		hasType    bool
		hasID      bool
		hasMessage bool
		toolResult *ai.ToolResultMessage
		estChars   int
	)

	for i < len(line) && line[i] != '}' {
		keyStart := i
		keyEnd, ok := scanJSONString(line, i)
		if !ok {
			return Entry{}, 0, false
		}
		key := line[keyStart+1 : keyEnd-1]
		i = skipWS(line, keyEnd)
		if i >= len(line) || line[i] != ':' {
			return Entry{}, 0, false
		}
		i = skipWS(line, i+1)

		switch string(key) {
		case "type":
			valEnd, ok := scanJSONString(line, i)
			if !ok {
				return Entry{}, 0, false
			}
			if string(line[i+1:valEnd-1]) != TypeMessage {
				return Entry{}, 0, false
			}
			e.Type = TypeMessage
			hasType = true
			i = valEnd
		case "id":
			valEnd, ok := scanJSONString(line, i)
			if !ok {
				return Entry{}, 0, false
			}
			if !unmarshalString(line[i:valEnd], &e.ID) {
				return Entry{}, 0, false
			}
			hasID = true
			i = valEnd
		case "parentId":
			if bytes.HasPrefix(line[i:], []byte("null")) {
				i += 4
			} else {
				valEnd, ok := scanJSONString(line, i)
				if !ok || !unmarshalString(line[i:valEnd], &e.ParentID) {
					return Entry{}, 0, false
				}
				i = valEnd
			}
		case "timestamp":
			valEnd, ok := scanJSONString(line, i)
			if !ok || !unmarshalString(line[i:valEnd], &e.Timestamp) {
				return Entry{}, 0, false
			}
			i = valEnd
		case "message":
			msg, chars, valEnd, ok := decodeToolResultStub(line, i)
			if !ok {
				return Entry{}, 0, false
			}
			toolResult = msg
			estChars = chars
			hasMessage = true
			i = valEnd
		default:
			valEnd, ok := skipJSONValue(line, i)
			if !ok {
				return Entry{}, 0, false
			}
			i = valEnd
		}

		i = skipWS(line, i)
		if i < len(line) && line[i] == ',' {
			i = skipWS(line, i+1)
			if i >= len(line) || line[i] == '}' {
				return Entry{}, 0, false
			}
			continue
		}
		break
	}
	if i >= len(line) || line[i] != '}' {
		return Entry{}, 0, false
	}
	if skipWS(line, i+1) != len(line) {
		return Entry{}, 0, false
	}
	if !hasType || !hasID || !hasMessage || e.ID == "" {
		return Entry{}, 0, false
	}
	e.Message = toolResult
	return e, estChars, true
}

func decodeToolResultStub(b []byte, i int) (*ai.ToolResultMessage, int, int, bool) {
	if i >= len(b) || b[i] != '{' {
		return nil, 0, 0, false
	}
	i = skipWS(b, i+1)

	var (
		msg      ai.ToolResultMessage
		hasRole  bool
		estChars int
	)

	for i < len(b) && b[i] != '}' {
		keyStart := i
		keyEnd, ok := scanJSONString(b, i)
		if !ok {
			return nil, 0, 0, false
		}
		key := b[keyStart+1 : keyEnd-1]
		i = skipWS(b, keyEnd)
		if i >= len(b) || b[i] != ':' {
			return nil, 0, 0, false
		}
		i = skipWS(b, i+1)

		switch string(key) {
		case "role":
			valEnd, ok := scanJSONString(b, i)
			if !ok || string(b[i+1:valEnd-1]) != ai.RoleToolResult {
				return nil, 0, 0, false
			}
			hasRole = true
			i = valEnd
		case "toolCallId":
			valEnd, ok := scanJSONString(b, i)
			if !ok || !unmarshalString(b[i:valEnd], &msg.ToolCallID) {
				return nil, 0, 0, false
			}
			i = valEnd
		case "toolName":
			valEnd, ok := scanJSONString(b, i)
			if !ok || !unmarshalString(b[i:valEnd], &msg.ToolName) {
				return nil, 0, 0, false
			}
			i = valEnd
		case "isError":
			switch {
			case bytes.HasPrefix(b[i:], []byte("true")):
				msg.IsError = true
				i += 4
			case bytes.HasPrefix(b[i:], []byte("false")):
				msg.IsError = false
				i += 5
			default:
				return nil, 0, 0, false
			}
		case "timestamp":
			valEnd, ok := scanJSONNumber(b, i)
			if !ok || json.Unmarshal(b[i:valEnd], &msg.Timestamp) != nil {
				return nil, 0, 0, false
			}
			i = valEnd
		case "content":
			chars, valEnd, ok := scanToolResultContentChars(b, i)
			if !ok {
				return nil, 0, 0, false
			}
			estChars = chars
			i = valEnd
		default:
			valEnd, ok := skipJSONValue(b, i)
			if !ok {
				return nil, 0, 0, false
			}
			i = valEnd
		}

		i = skipWS(b, i)
		if i < len(b) && b[i] == ',' {
			i = skipWS(b, i+1)
			if i >= len(b) || b[i] == '}' {
				return nil, 0, 0, false
			}
			continue
		}
		break
	}
	if i >= len(b) || b[i] != '}' || !hasRole {
		return nil, 0, 0, false
	}
	return &msg, estChars, i + 1, true
}

func scanToolResultContentChars(b []byte, i int) (int, int, bool) {
	if bytes.HasPrefix(b[i:], []byte("null")) {
		return 0, i + 4, true
	}
	if i >= len(b) || b[i] != '[' {
		return 0, 0, false
	}
	i = skipWS(b, i+1)
	chars := 0
	for i < len(b) && b[i] != ']' {
		if b[i] != '{' {
			return 0, 0, false
		}
		i = skipWS(b, i+1)
		var (
			blockType string
			textLen   int
		)
		for i < len(b) && b[i] != '}' {
			keyStart := i
			keyEnd, ok := scanJSONString(b, i)
			if !ok {
				return 0, 0, false
			}
			key := b[keyStart+1 : keyEnd-1]
			i = skipWS(b, keyEnd)
			if i >= len(b) || b[i] != ':' {
				return 0, 0, false
			}
			i = skipWS(b, i+1)
			switch string(key) {
			case "type":
				valEnd, ok := scanJSONString(b, i)
				if !ok {
					return 0, 0, false
				}
				blockType = string(b[i+1 : valEnd-1])
				i = valEnd
			case "text":
				valEnd, ok := scanJSONString(b, i)
				if !ok {
					return 0, 0, false
				}
				textLen = valEnd - i - 2
				i = valEnd
			default:
				valEnd, ok := skipJSONValue(b, i)
				if !ok {
					return 0, 0, false
				}
				i = valEnd
			}
			i = skipWS(b, i)
			if i < len(b) && b[i] == ',' {
				i = skipWS(b, i+1)
				if i >= len(b) || b[i] == '}' {
					return 0, 0, false
				}
				continue
			}
			break
		}
		if i >= len(b) || b[i] != '}' {
			return 0, 0, false
		}
		i++
		switch blockType {
		case "text":
			chars += textLen
		case "image":
			chars += estimatedImageChars
		default:
			return 0, 0, false
		}
		i = skipWS(b, i)
		if i < len(b) && b[i] == ',' {
			i = skipWS(b, i+1)
			if i >= len(b) || b[i] == ']' {
				return 0, 0, false
			}
			continue
		}
		break
	}
	if i >= len(b) || b[i] != ']' {
		return 0, 0, false
	}
	return chars, i + 1, true
}

func unmarshalString(raw []byte, dst *string) bool {
	// Fast path: ASCII/UTF-8 string with no backslash escapes.
	inner := raw[1 : len(raw)-1]
	if bytes.IndexByte(inner, '\\') < 0 {
		*dst = string(inner)
		return true
	}
	return json.Unmarshal(raw, dst) == nil
}

func skipWS(b []byte, i int) int {
	for i < len(b) {
		switch b[i] {
		case ' ', '\t', '\r', '\n':
			i++
		default:
			return i
		}
	}
	return i
}

// scanJSONString returns the index immediately after the closing quote of a
// JSON string starting at b[i] == '"'. It uses bytes.IndexByte so multi-MB
// base64 strings skip at SIMD speed.
func scanJSONString(b []byte, i int) (int, bool) {
	if i >= len(b) || b[i] != '"' {
		return 0, false
	}
	i++
	for i < len(b) {
		j := bytes.IndexByte(b[i:], '"')
		if j < 0 {
			return 0, false
		}
		end := i + j
		bs := 0
		for k := end - 1; k >= i && b[k] == '\\'; k-- {
			bs++
		}
		if bs&1 == 0 {
			return end + 1, true
		}
		i = end + 1
	}
	return 0, false
}

func scanJSONNumber(b []byte, i int) (int, bool) {
	start := i
	if i < len(b) && b[i] == '-' {
		i++
	}
	if i >= len(b) || b[i] < '0' || b[i] > '9' {
		return 0, false
	}
	for i < len(b) && b[i] >= '0' && b[i] <= '9' {
		i++
	}
	if i < len(b) && b[i] == '.' {
		i++
		if i >= len(b) || b[i] < '0' || b[i] > '9' {
			return 0, false
		}
		for i < len(b) && b[i] >= '0' && b[i] <= '9' {
			i++
		}
	}
	if i < len(b) && (b[i] == 'e' || b[i] == 'E') {
		i++
		if i < len(b) && (b[i] == '+' || b[i] == '-') {
			i++
		}
		if i >= len(b) || b[i] < '0' || b[i] > '9' {
			return 0, false
		}
		for i < len(b) && b[i] >= '0' && b[i] <= '9' {
			i++
		}
	}
	return i, i > start
}

func skipJSONValue(b []byte, i int) (int, bool) {
	i = skipWS(b, i)
	if i >= len(b) {
		return 0, false
	}
	switch b[i] {
	case '"':
		return scanJSONString(b, i)
	case '{', '[':
		var stack [32]byte
		s := stack[:0]
		if b[i] == '{' {
			s = append(s, '}')
		} else {
			s = append(s, ']')
		}
		i++
		for i < len(b) && len(s) > 0 {
			switch b[i] {
			case '"':
				next, ok := scanJSONString(b, i)
				if !ok {
					return 0, false
				}
				i = next
			case '{':
				s = append(s, '}')
				i++
			case '[':
				s = append(s, ']')
				i++
			case '}', ']':
				if s[len(s)-1] != b[i] {
					return 0, false
				}
				s = s[:len(s)-1]
				i++
			default:
				i++
			}
		}
		return i, len(s) == 0
	case 't':
		if bytes.HasPrefix(b[i:], []byte("true")) {
			return i + 4, true
		}
		return 0, false
	case 'f':
		if bytes.HasPrefix(b[i:], []byte("false")) {
			return i + 5, true
		}
		return 0, false
	case 'n':
		if bytes.HasPrefix(b[i:], []byte("null")) {
			return i + 4, true
		}
		return 0, false
	default:
		return scanJSONNumber(b, i)
	}
}

// isEOF reports whether readLine finished with EOF and no remaining bytes.
func isEOF(data []byte, err error) bool {
	return err == io.EOF && len(data) == 0
}
