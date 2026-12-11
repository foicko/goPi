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
	"os"
	"path/filepath"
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

func TestSessionHistoryInstructionsSurviveCustomPrompt(t *testing.T) {
	s := newTestSession(t, faux.New(), nil, ai.RetryPolicy{})
	s.ApplySystemPrompt("", "Custom preset.", "")
	got := s.Agent().State().SystemPrompt
	if !strings.HasPrefix(got, "Custom preset.") ||
		!strings.Contains(got, "<session_history>\n"+sessionMessageLookupInstructions+"\n</session_history>") {
		t.Fatalf("custom prompt lost the history lookup instructions: %s", got)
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

// 说明文件：全局的在前，然后从根往下，离工作目录越近越靠后；每个目录只取第一个找到的文件名。
func TestLoadProjectContextFiles(t *testing.T) {
	root := t.TempDir()
	agentDir := filepath.Join(root, "agent")
	proj := filepath.Join(root, "repo", "pkg")
	os.MkdirAll(agentDir, 0o755)
	os.MkdirAll(proj, 0o755)
	os.WriteFile(filepath.Join(agentDir, "AGENTS.md"), []byte("global"), 0o644)
	os.WriteFile(filepath.Join(root, "repo", "CLAUDE.md"), append([]byte{0xEF, 0xBB, 0xBF}, "repo"...), 0o644)
	os.WriteFile(filepath.Join(proj, "AGENTS.md"), []byte("pkg"), 0o644)
	os.WriteFile(filepath.Join(proj, "AGENTS.override.md"), []byte("override"), 0o644)

	files := LoadProjectContextFiles(proj, agentDir)
	var got []string
	for _, f := range files {
		// 临时目录的上级目录（例如用户主目录）里也可能有 AGENTS.md，只看这个测试自己建的。
		if strings.HasPrefix(f.Path, root) {
			got = append(got, f.Content)
		}
	}
	if strings.Join(got, ",") != "global,repo,override" {
		t.Fatalf("context files = %v", got)
	}
}
