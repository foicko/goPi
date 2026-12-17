package ai

import (
	"encoding/json"
	"strings"
)

func ParseToolArguments(raw string) (json.RawMessage, string) {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" {
		return json.RawMessage("{}"), ""
	}
	if !json.Valid([]byte(trimmed)) {
		return json.RawMessage("{}"), "invalid JSON in tool arguments\n\nReceived arguments:\n" + raw
	}
	if trimmed[0] != '{' {
		return json.RawMessage("{}"), "tool arguments must be a JSON object\n\nReceived arguments:\n" + raw
	}
	return json.RawMessage(trimmed), ""
}
