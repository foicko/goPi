package compaction

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"reflect"
	"strings"
	"testing"

	"gopi/ai"
	"gopi/ai/providers/anthropic"
	"gopi/ai/providers/openai"
	"gopi/session"
)

func TestCompactionReusesWirePrefix(t *testing.T) {
	for _, api := range []string{ai.APIAnthropicMessages, ai.APIOpenAIResponses} {
		t.Run(api, func(t *testing.T) {
			bodies := make(chan map[string]any, 3)
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				var body map[string]any
				if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
					http.Error(w, err.Error(), http.StatusBadRequest)
					return
				}
				bodies <- body
				w.Header().Set("Content-Type", "text/event-stream")
				writeSummaryResponse(w, api)
			}))
			defer srv.Close()

			model := ai.Model{Provider: "test", ID: "m", API: api, BaseURL: srv.URL, Reasoning: true}
			opts := ai.StreamOptions{Reasoning: ai.ThinkingMedium, MaxTokens: 500}
			originalTool := ai.ToolCall{ID: "call_read", Name: "read", Arguments: json.RawMessage(`{"path":"report.txt"}`)}
			prefix := []ai.Message{
				session.CompactionSummaryMessage("previous checkpoint", 1),
				user("historical user request"),
				&ai.AssistantMessage{Provider: model.Provider, Model: model.ID, API: api, StopReason: ai.StopReasonToolUse,
					Content: []ai.Content{originalTool}},
				&ai.ToolResultMessage{ToolCallID: originalTool.ID, ToolName: originalTool.Name,
					Content: []ai.Content{ai.TextContent{Text: "original tool output"}}},
			}
			conv := ai.Context{
				SystemPrompt: "original project instructions",
				Tools:        []ai.Tool{{Name: "read"}, {Name: "edit"}},
				Messages:     append(append([]ai.Message(nil), prefix...), user("keep this newest request verbatim")),
			}
			var provider ai.Provider = &openai.Client{APIKey: "test"}
			messageField := "input"
			if api == ai.APIAnthropicMessages {
				provider, messageField = &anthropic.Client{APIKey: "test"}, "messages"
			}
			ctx := context.Background()
			if m := provider.Stream(ctx, model, conv, opts).Result(); m.StopReason != ai.StopReasonStop {
				t.Fatalf("ordinary request: %s", m.ErrorMessage)
			}
			ordinary := <-bodies
			s := Summarizer{
				Model: model, Provider: provider, ThinkingLevel: opts.Reasoning,
				LastRequest: SnapshotRequest(model, conv, opts),
			}
			prep := &Preparation{
				FirstKeptEntryID: "kept", prefix: prefix, PreviousSummary: "previous checkpoint",
				MessagesToSummarize: prefix[1:2], TurnPrefixMessages: prefix[2:], IsSplitTurn: true, FileOps: NewFileOps(),
				sources: summarySources{byMessage: map[ai.Message]string{prefix[1]: "user-source", prefix[3]: "result-source"}},
			}
			result, err := s.Compact(ctx, prep, "keep the report filename")
			if err != nil || result.Summary != "checkpoint" || result.Usage.CacheRead != 1_024 {
				t.Fatalf("summary = %+v, %v", result, err)
			}
			summary := <-bodies
			for key, value := range ordinary {
				if key != messageField && !reflect.DeepEqual(value, summary[key]) {
					t.Errorf("wire setting %s changed: %v → %v", key, value, summary[key])
				}
			}
			oldMessages, newMessages := ordinary[messageField].([]any), summary[messageField].([]any)
			if len(oldMessages) != len(newMessages) || !reflect.DeepEqual(oldMessages[:len(oldMessages)-1], newMessages[:len(newMessages)-1]) {
				t.Fatalf("wire prefix changed: historical tool calls and results must remain paired\nold: %v\nnew: %v", oldMessages, newMessages)
			}
			tail, _ := json.Marshal(newMessages[len(newMessages)-1])
			if !strings.Contains(string(tail), "keep the report filename") || !strings.Contains(string(tail), "Return only the summary") {
				t.Fatalf("missing appended summary instruction: %s", tail)
			}
			if !strings.Contains(string(tail), "user-source user") || !strings.Contains(string(tail), "result-source toolResult") {
				t.Fatalf("missing source mapping: %s", tail)
			}
			if len(bodies) != 0 {
				t.Fatal("split checkpoint should use one auxiliary request")
			}
		})
	}
}

func TestCompactionPrefixRequiresSameRouteAndTextHistory(t *testing.T) {
	m := ai.Model{Provider: "test", ID: "m", API: ai.APIOpenAIResponses, BaseURL: "https://example.com"}
	prefix := []ai.Message{user("old text")}
	prep := &Preparation{prefix: prefix}
	conv := ai.Context{Messages: prefix}
	s := Summarizer{Model: m, LastRequest: SnapshotRequest(m, conv, ai.StreamOptions{})}
	if _, _, ok := s.prefixRequest(prep, ""); !ok {
		t.Fatal("same text prefix rejected")
	}
	for _, name := range []string{"restored", "route changed", "prefix changed", "image in request"} {
		t.Run(name, func(t *testing.T) {
			s, prep := s, *prep
			switch name {
			case "restored":
				s.LastRequest = nil
			case "route changed":
				s.Model.BaseURL = "https://example.org"
			case "prefix changed":
				prep.prefix = []ai.Message{user("another branch")}
			case "image in request":
				withImage := ai.Context{Messages: []ai.Message{prefix[0], &ai.UserMessage{
					Content: []ai.Content{ai.ImageContent{MimeType: "image/png", Data: "AAAA"}},
				}}}
				s.LastRequest = SnapshotRequest(m, withImage, ai.StreamOptions{})
			}
			if _, _, ok := s.prefixRequest(&prep, ""); ok {
				t.Fatal("ineligible request reused the prefix")
			}
		})
	}
}

func writeSummaryResponse(w http.ResponseWriter, api string) {
	var events []string
	if api == ai.APIAnthropicMessages {
		events = []string{
			`{"type":"message_start","message":{"id":"r1","usage":{"input_tokens":20,"cache_read_input_tokens":1024}}}`,
			`{"type":"content_block_start","index":0,"content_block":{"type":"text","text":"checkpoint"}}`,
			`{"type":"content_block_stop","index":0}`,
			`{"type":"message_delta","delta":{"stop_reason":"end_turn"},"usage":{"output_tokens":5}}`,
			`{"type":"message_stop"}`,
		}
	} else {
		events = []string{
			`{"type":"response.created","response":{"id":"r1"}}`,
			`{"type":"response.output_item.added","output_index":0,"item":{"type":"message","id":"msg_1","content":[]}}`,
			`{"type":"response.output_text.delta","output_index":0,"delta":"checkpoint"}`,
			`{"type":"response.output_item.done","output_index":0,"item":{"type":"message","id":"msg_1","content":[{"type":"output_text","text":"checkpoint"}]}}`,
			`{"type":"response.completed","response":{"id":"r1","status":"completed","usage":{"input_tokens":1044,"input_tokens_details":{"cached_tokens":1024},"output_tokens":5,"total_tokens":1049}}}`,
		}
	}
	for _, event := range events {
		var name struct{ Type string }
		_ = json.Unmarshal([]byte(event), &name)
		fmt.Fprintf(w, "event: %s\ndata: %s\n\n", name.Type, event)
	}
}
