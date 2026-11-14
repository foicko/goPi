package coding

import (
	"context"
	"strings"
	"testing"

	"gopi/ai"
	"gopi/ai/providers/faux"
	"gopi/protocol"
	"gopi/tools/env"
	"gopi/tools/shell"
)

func TestBuildSystemPrompt(t *testing.T) {
	got := BuildSystemPrompt(SystemPromptOptions{
		SelectedTools:  []string{"read", "bash", "edit", "write"},
		ToolSnippets:   map[string]string{"read": "Read file contents", "bash": "Execute bash commands (ls, grep, find, etc.)", "edit": "Edit", "write": "Write"},
		ToolGuidelines: map[string][]string{"read": {"Use read to examine files instead of cat or sed."}, "write": {"Use read to examine files instead of cat or sed."}},
		Cwd:            `C:\work\proj`,
	})
	want := `You are a coding assistant running inside goPi, a coding agent harness. Help users inspect files, run commands, and modify code.

<tools>
- read: Read file contents
- bash: Execute bash commands (ls, grep, find, etc.)
- edit: Edit
- write: Write

Additional tools may be available.
</tools>

<rules>
- Use bash for file operations like ls, rg, find
- Use read to examine files instead of cat or sed.
- Be concise in your responses
- Show file paths clearly when working with files
</rules>

<cwd>
C:/work/proj
</cwd>`
	if got != want {
		t.Errorf("system prompt:\n%s\n\nwant:\n%s", got, want)
	}
}

func TestPowerShellRule(t *testing.T) {
	got := buildRules([]string{"read", "powershell"}, nil, nil)
	if !strings.HasPrefix(got, "- Use PowerShell for file operations") {
		t.Errorf("rules = %q", got)
	}
}

func TestNewWiresToolsAndPrompt(t *testing.T) {
	p := faux.New(
		faux.Reply(faux.Message(faux.ToolCall("write", map[string]any{"path": "hi.txt", "content": "hello"}))),
		faux.Reply(faux.Message(faux.Text("done"))),
	)
	e := env.NewMemory("/proj", nil)
	sh := shell.Shell{Kind: shell.Bash, Path: "bash"}
	a, err := New(Options{Model: ai.Model{ID: "m", API: faux.API}, Provider: p, Env: e, Shell: &sh})
	if err != nil {
		t.Fatal(err)
	}
	var rec protocol.Recorder
	err = a.Run(context.Background(), protocol.RunRequest{Prompt: &ai.UserMessage{Content: []ai.Content{ai.TextContent{Text: "write hi.txt"}}}}, protocol.RunIO{Emit: rec.Emit})
	if err != nil {
		t.Fatal(err)
	}
	if err := protocol.Check(rec.Events()); err != nil {
		t.Fatal(err)
	}
	if c, ok := e.File("hi.txt"); !ok || c != "hello" {
		t.Errorf("file = %q %v", c, ok)
	}
	first := p.Calls()[0]
	if !strings.Contains(first.SystemPrompt, "- write: Create or overwrite files") || !strings.Contains(first.SystemPrompt, "<cwd>\n/proj\n</cwd>") {
		t.Errorf("system prompt = %s", first.SystemPrompt)
	}
	var names []string
	for _, tool := range first.Tools {
		names = append(names, tool.Name)
	}
	if strings.Join(names, ",") != "read,bash,edit,write" {
		t.Errorf("tools = %v", names)
	}
}
