package images

import (
	"bytes"
	"encoding/json"
	"strings"
	"testing"

	"gopi/ai"
)

func TestLimit(t *testing.T) {
	image := ai.ImageContent{MimeType: "image/png", Data: strings.Repeat("A", 2<<20)}
	user := &ai.UserMessage{Content: []ai.Content{ai.TextContent{Text: "keep this text"}, image}}
	tool := &ai.ToolResultMessage{ToolCallID: "t1", ToolName: "read", Content: []ai.Content{image}}

	messages := []ai.Message{user, tool}
	for range 23 {
		messages = append(messages, &ai.UserMessage{Content: []ai.Content{image}})
	}
	projected := Limit(messages)
	retained := 0
	for _, message := range projected {
		for _, part := range contentBlocks(message) {
			if _, ok := part.(ai.ImageContent); ok {
				retained++
			}
		}
	}
	if retained != 7 || projected[len(projected)-1] != messages[len(messages)-1] ||
		user.Content[0] != (ai.TextContent{Text: "keep this text"}) || user.Content[1] != image || tool.Content[0] != image {
		t.Fatalf("retained %d images or mutated original history", retained)
	}
	if _, ok := projected[1].(*ai.ToolResultMessage).Content[0].(ai.TextContent); !ok {
		t.Fatal("omitted tool image was not replaced with text")
	}

	// Both totals exceed 16 MiB by less than one removal batch.
	prefix := messages[:9]
	withAnother := append(append([]ai.Message(nil), prefix...), &ai.UserMessage{Content: []ai.Content{
		ai.ImageContent{MimeType: "image/png", Data: strings.Repeat("B", 1<<20)},
	}})
	a, err := json.Marshal(Limit(prefix))
	if err != nil {
		t.Fatal(err)
	}
	b, err := json.Marshal(Limit(withAnother))
	if err != nil || !bytes.HasPrefix(b, a[:len(a)-1]) {
		t.Fatal("adding an image within the same batch changed the prefix")
	}
}
