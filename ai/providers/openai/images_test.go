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
	for i := 0; i < 24; i++ {
		messages = append(messages, &ai.UserMessage{Content: []ai.Content{image}})
	}
	projected := limitRequestImages(messages)
	retained := 0
	for _, message := range projected {
		for _, part := range imageBlocks(message) {
			if _, ok := part.(ai.ImageContent); ok {
				retained++
			}
		}
	}
	if retained != 7 || projected[len(projected)-1] != messages[len(messages)-1] ||
		user.Content[0] != (ai.TextContent{Text: "keep this text"}) || user.Content[1] != image {
		t.Fatalf("retained %d images or mutated original history", retained)
	}

	// Both totals exceed 16 MiB by less than one removal batch.
	prefix := messages[:9]
	withAnother := append(append([]ai.Message(nil), prefix...), &ai.UserMessage{Content: []ai.Content{
		ai.ImageContent{MimeType: "image/png", Data: strings.Repeat("B", 1<<20)},
	}})
	a, err := json.Marshal(limitRequestImages(prefix))
	if err != nil {
		t.Fatal(err)
	}
	b, err := json.Marshal(limitRequestImages(withAnother))
	if err != nil || !bytes.HasPrefix(b, a[:len(a)-1]) {
		t.Fatal("adding an image within the same batch changed the prefix")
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
