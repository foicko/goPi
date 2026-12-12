package coding

import (
	"context"
	"path/filepath"
	"strings"
	"testing"

	"gopi/ai"
	"gopi/ai/providers/faux"
	"gopi/protocol"
	"gopi/session"
)

func TestResolvePromptInput(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "p.md")
	writeFile(t, path, string(utf8BOM)+"from file")
	if got, _ := ResolvePromptInput(path); got != "from file" {
		t.Fatalf("file input = %q", got)
	}
	if got, _ := ResolvePromptInput("just text"); got != "just text" {
		t.Fatalf("text input = %q", got)
	}
}

func TestLoadResourcesSystemPrompts(t *testing.T) {
	cwd, global := t.TempDir(), t.TempDir()
	writeFile(t, filepath.Join(global, "SYSTEM.md"), "global system")
	writeFile(t, filepath.Join(global, "APPEND_SYSTEM.md"), "global append")
	r := LoadResources(cwd, global, ResourceOptions{})
	if r.SystemPrompt != "global system" || r.AppendSystemPrompt != "global append" || len(r.SystemPromptFiles) != 2 {
		t.Fatalf("global files: %+v", r)
	}

	writeFile(t, filepath.Join(cwd, ".gopi", "SYSTEM.md"), "project system")
	if r = LoadResources(cwd, global, ResourceOptions{}); r.SystemPrompt != "project system" {
		t.Fatalf("project file should win, got %q", r.SystemPrompt)
	}

	r = LoadResources(cwd, global, ResourceOptions{SystemPrompt: "cli system", AppendSystemPrompt: []string{"one", "two"}})
	if r.SystemPrompt != "cli system" || r.AppendSystemPrompt != "one\n\ntwo" || len(r.SystemPromptFiles) != 0 {
		t.Fatalf("command line: %+v", r)
	}
}

func TestAgentSessionUsesAndReloadsSystemPrompts(t *testing.T) {
	cwd := t.TempDir()
	appendFile := filepath.Join(cwd, ".gopi", "APPEND_SYSTEM.md")
	writeFile(t, appendFile, "Always answer in Chinese.")
	load := func() Resources { return LoadResources(cwd, "", ResourceOptions{}) }

	p := faux.New(faux.Reply(faux.Message(faux.Text("ok"))), faux.Reply(faux.Message(faux.Text("ok"))))
	s := newTestSession(t, p, session.InMemory("/proj"), ai.RetryPolicy{})
	s.loadResources = load
	if _, err := s.ReloadContextFiles(); err != nil {
		t.Fatal(err)
	}
	run := func(text string) string {
		t.Helper()
		req := protocol.RunRequest{Prompt: &ai.UserMessage{Content: []ai.Content{ai.TextContent{Text: text}}}}
		if err := s.Run(context.Background(), req, protocol.RunIO{}); err != nil {
			t.Fatal(err)
		}
		calls := p.Calls()
		return calls[len(calls)-1].SystemPrompt
	}

	sys := run("hi")
	if !strings.Contains(sys, "<addendum>\nAlways answer in Chinese.\n</addendum>") || !strings.Contains(sys, "<tools>") {
		t.Fatalf("append prompt missing:\n%s", sys)
	}

	writeFile(t, filepath.Join(cwd, ".gopi", "SYSTEM.md"), "You are a reviewer.")
	if _, err := s.ReloadContextFiles(); err != nil {
		t.Fatal(err)
	}
	sys = run("again")
	if !strings.HasPrefix(sys, "You are a reviewer.") || strings.Contains(sys, "<tools>") || strings.Contains(sys, "<rules>") || !strings.Contains(sys, "<addendum>") {
		t.Fatalf("custom prompt not applied after reload:\n%s", sys)
	}

	forked, err := s.Fork(0, true)
	if err != nil {
		t.Fatalf("Fork clone: %v", err)
	}
	forkedSys := forked.Runner.(*AgentSession).Agent().State().SystemPrompt
	if !strings.HasPrefix(forkedSys, "You are a reviewer.") || !strings.Contains(forkedSys, "<addendum>\nAlways answer in Chinese.\n</addendum>") {
		t.Fatalf("forked session lost reloaded system prompts:\n%s", forkedSys)
	}
}

func TestSystemPromptPresetsLoadingAndModes(t *testing.T) {
	cwd, global := t.TempDir(), t.TempDir()
	writeFile(t, filepath.Join(global, "system-prompts", "default.md"), "---\nname: Global Default\n---\nGlobal intro")
	writeFile(t, filepath.Join(cwd, "system-prompts", "default.md"), "---\nname: Project Default\ndescription: Project desc\nmode: preamble\n---\nProject intro")
	writeFile(t, filepath.Join(cwd, "system-prompts", "strict.md"), "---\nname: Strict Reviewer\nmode: replace\n---\nOnly review.")
	writeFile(t, filepath.Join(cwd, "system-prompts", "extra.md"), "---\nname: Extra Rules\nmode: append\n---\nAlways use Go 1.27.")

	presets, diags := LoadSystemPromptPresets(cwd, global)
	if len(presets) != 3 {
		t.Fatalf("presets = %d, want 3", len(presets))
	}
	if presets[0].ID != "default" || presets[0].Name != "Project Default" || presets[0].Source != "project" {
		t.Fatalf("default preset should be first and project wins: %+v", presets[0])
	}
	if len(diags) != 1 {
		t.Fatalf("expected 1 collision diagnostic, got %+v", diags)
	}

	r := LoadResources(cwd, global, ResourceOptions{})
	if r.Preamble != "Project intro" || r.SystemPrompt != "" {
		t.Fatalf("default preamble load: %+v", r)
	}
	built := BuildSystemPrompt(SystemPromptOptions{Preamble: r.Preamble, ToolSnippets: map[string]string{"read": "Read"}})
	if !strings.HasPrefix(built, "Project intro") || !strings.Contains(built, "<tools>") || !strings.Contains(built, "<rules>") {
		t.Fatalf("preamble mode should keep tools & rules:\n%s", built)
	}

	r = LoadResources(cwd, global, ResourceOptions{SystemPromptPreset: "strict"})
	if r.SystemPrompt != "Only review." || r.Preamble != "" {
		t.Fatalf("replace preset load: %+v", r)
	}

	r = LoadResources(cwd, global, ResourceOptions{SystemPromptPreset: "extra"})
	if r.AppendSystemPrompt != "Always use Go 1.27." || r.SystemPrompt != "" {
		t.Fatalf("append preset load: %+v", r)
	}
}

func TestPromptRefreshSkipsProjectResources(t *testing.T) {
	cwd, global := t.TempDir(), t.TempDir()
	writeFile(t, filepath.Join(cwd, "AGENTS.md"), "project")
	writeFile(t, filepath.Join(global, "prompts", "example.md"), "hello")
	writeFile(t, filepath.Join(global, "SYSTEM.md"), "updated prompt")
	opts := ResourceOptions{ContextFiles: true}
	full := LoadResources(cwd, global, opts)
	prompt := LoadPromptResources(cwd, global, opts)
	if len(full.ContextFiles) == 0 || len(full.PromptTemplates) == 0 || prompt.SystemPrompt != full.SystemPrompt || prompt.SystemPrompt != "updated prompt" {
		t.Fatal("unexpected full or prompt-only load")
	}
	if len(prompt.ContextFiles)+len(prompt.Skills)+len(prompt.PromptTemplates) != 0 {
		t.Fatal("prompt refresh included unrelated resources")
	}
}
