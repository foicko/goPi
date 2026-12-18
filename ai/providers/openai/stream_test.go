package openai

import (
	"testing"

	"gopi/ai"
	"gopi/ai/sse"
)

func TestInvalidOutputItem(t *testing.T) {
	tr := newTranslator(&ai.AssistantMessage{}, func(ai.Event) bool { return true })
	for _, kind := range []string{"added", "done"} {
		if err := tr.handle(sse.Event{Data: `{"type":"response.output_item.` + kind + `","item":42}`}); err == nil {
			t.Fatal(kind)
		}
	}
	ev := sse.Event{Data: `{"type":"response.output_item.added","output_index":0,"item":{"type":"message"}}`}
	if err := tr.handle(ev); err != nil {
		t.Fatal(err)
	}
	if err := tr.handle(ev); err == nil {
		t.Fatal("duplicate index")
	}
}
