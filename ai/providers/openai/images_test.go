package openai

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"gopi/ai"
)

func TestRequestImageBudget(t *testing.T) {
	model := ai.Model{ID: "m"}
	image := ai.ImageContent{MimeType: "image/png", Data: strings.Repeat("A", 2<<20)}
	user := &ai.UserMessage{Content: []ai.Content{ai.TextContent{Text: "keep this text"}, image}}
	small := ai.Context{Messages: []ai.Message{user}}
	actual, err := json.Marshal(buildRequest(model, small, ai.StreamOptions{}))
	if err != nil {
		t.Fatal(err)
	}
	// Exactly the same wire format as without an image budget.
	legacy := &request{Model: model.ID, Stream: true, Input: []any{
		roleMessage{Role: ai.RoleUser, Content: convertUserContent(user.Content)},
	}}
	want, err := json.Marshal(legacy)
	if err != nil || !bytes.Equal(want, actual) {
		t.Fatal("the small request changed on the wire")
	}

	messages := []ai.Message{user}
	for i := 0; i < 10; i++ {
		messages = append(messages, &ai.UserMessage{Content: []ai.Content{image}})
	}
	req := buildRequest(model, ai.Context{Messages: messages}, ai.StreamOptions{})
	if len(req.Input) != len(messages) {
		t.Fatalf("got %d input messages, want %d", len(req.Input), len(messages))
	}
	first := req.Input[0].(roleMessage).Content.([]inputPart)
	if first[0].Type != "input_text" || first[1].Type != "input_text" || !strings.Contains(first[1].Text, "image budget") {
		t.Fatalf("oldest image was not replaced on the wire: %+v", first)
	}
	last := req.Input[len(req.Input)-1].(roleMessage).Content.([]inputPart)
	if last[0].Type != "input_image" {
		t.Fatalf("newest image was dropped: %+v", last)
	}
}

func TestRequestHTTP413ReportsWireSize(t *testing.T) {
	sizes := make(chan int, 1)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		sizes <- len(body)
		w.WriteHeader(http.StatusRequestEntityTooLarge)
	}))
	defer srv.Close()
	body := ai.Context{Messages: []ai.Message{&ai.UserMessage{Content: []ai.Content{ai.TextContent{Text: "hello"}}}}}
	message, _ := stream(t, srv, body, ai.StreamOptions{})
	if !strings.Contains(message.ErrorMessage, fmt.Sprintf("(%d bytes)", <-sizes)) ||
		ai.IsRetryableAssistantError(message) || ai.IsContextOverflow(message, 0) {
		t.Fatalf("unexpected HTTP 413 result: %s", message.ErrorMessage)
	}
}
