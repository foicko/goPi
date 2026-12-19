package tools

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"time"

	"gopi/agent"
	"gopi/ai"
	"gopi/internal/storage"
	"gopi/tools/env"
	"gopi/tools/shell"
)

const (
	bashUpdateThrottle = 100 * time.Millisecond
	maxTimeoutMs       = 2_147_483_647
)

var (
	BashPrompt       = PromptContribution{Snippet: "Execute bash commands (ls, grep, find, etc.)"}
	PowerShellPrompt = PromptContribution{Snippet: "Execute PowerShell commands"}
)

type BashDetails struct {
	Truncation     *Truncation `json:"truncation,omitempty"`
	FullOutputPath string      `json:"fullOutputPath,omitempty"`
	// Background is the process tool id of a command that is still running.
	Background string `json:"background,omitempty"`
}

var bashSchema = json.RawMessage(`{
  "type": "object",
  "properties": {
    "command": {"type": "string", "description": "Shell command to execute"},
    "timeout": {"type": "number", "description": "Timeout in seconds (optional, no default timeout)"}
  },
  "required": ["command"]
}`)

type shellToolConfig struct {
	name, shellName, tempFilePrefix string
}

func ShellToolName(sh shell.Shell) string {
	return configFor(sh).name
}

func configFor(sh shell.Shell) shellToolConfig {
	if sh.Kind == shell.PowerShell {
		return shellToolConfig{name: "powershell", shellName: "PowerShell", tempFilePrefix: "gopi-powershell"}
	}
	return shellToolConfig{name: "bash", shellName: "bash", tempFilePrefix: "gopi-bash"}
}

func NewShellTool(e env.Env, sh shell.Shell) *agent.Tool {
	cfg := configFor(sh)
	return &agent.Tool{
		Tool: ai.Tool{
			Name: cfg.name,
			Description: fmt.Sprintf("Execute a %s command in the current working directory. Returns stdout and stderr. "+
				"Output is truncated to last %d lines or %dKB (whichever is hit first). Truncated output is saved to a temp file up to 64 MiB. "+
				"Optionally provide a timeout in seconds. A command still running after %s continues in the background; use the process tool to wait for it or stop it.", cfg.shellName, DefaultMaxLines, DefaultMaxBytes/1024, ShellYield),
			Parameters: bashSchema,
		},
		ExecutionMode: agent.ToolExecutionSequential,
		Label:         cfg.name,
		Execute: func(ctx context.Context, _ string, args json.RawMessage, onUpdate agent.ToolUpdateFunc) (agent.ToolResult, error) {
			var p struct {
				Command string   `json:"command"`
				Timeout *float64 `json:"timeout"`
			}
			if err := json.Unmarshal(args, &p); err != nil {
				return agent.ToolResult{}, err
			}
			return executeShell(ctx, e, sh, cfg, p.Command, p.Timeout, onUpdate)
		},
	}
}

func resolveTimeout(timeout *float64) (time.Duration, error) {
	if timeout == nil {
		return 0, nil
	}
	t := *timeout
	if math.IsNaN(t) || math.IsInf(t, 0) || t <= 0 {
		return 0, errors.New("Invalid timeout: must be a finite number of seconds")
	}
	if t*1000 > maxTimeoutMs {
		return 0, fmt.Errorf("Invalid timeout: maximum is %v seconds", float64(maxTimeoutMs)/1000)
	}
	return time.Duration(t * float64(time.Second)), nil
}

func executeShell(ctx context.Context, e env.Env, sh shell.Shell, cfg shellToolConfig, command string, timeout *float64, onUpdate agent.ToolUpdateFunc) (agent.ToolResult, error) {
	d, err := resolveTimeout(timeout)
	if err != nil {
		return agent.ToolResult{}, err
	}
	if ctx.Err() != nil {
		return agent.ToolResult{}, errors.New("Command aborted")
	}
	if info, err := e.Stat(ctx, e.Cwd()); err != nil || !info.IsDir() {
		return agent.ToolResult{}, fmt.Errorf("Working directory does not exist: %s\nCannot execute %s commands.", e.Cwd(), cfg.shellName)
	}

	up := newThrottledUpdater(onUpdate)
	defer up.stop()
	up.reset()

	req := shell.Request{
		Command: command, Timeout: d, Shell: &sh, OnOutput: up.append,
		MaxOutputBytes: 2 * DefaultMaxBytes, SpillPrefix: cfg.tempFilePrefix, Yield: ShellYield,
	}
	res, err := e.Exec(ctx, req)
	if err != nil {
		return agent.ToolResult{}, err
	}
	up.flush()

	if res.Job != nil {
		id, err := background.add(res.Job, cfg, e)
		if err != nil {
			return agent.ToolResult{}, err
		}
		text, details := formatShellOutput(ctx, e, cfg, res, "(no output yet)")
		if details == nil {
			details = &BashDetails{}
		}
		details.Background = id
		status := fmt.Sprintf("Still running after %s; continuing in the background as %s. Use the process tool to wait for it (process wait) or stop it (process stop).", res.Duration.Round(time.Second), id)
		return agent.ToolResult{Content: []ai.Content{ai.TextContent{Text: appendStatus(text, status)}}, Details: details}, nil
	}

	switch {
	case res.Cancelled:
		text, _ := formatShellOutput(ctx, e, cfg, res, "")
		return agent.ToolResult{}, errors.New(appendStatus(text, "Command aborted"))
	case res.TimedOut:
		text, _ := formatShellOutput(ctx, e, cfg, res, "")
		return agent.ToolResult{}, errors.New(appendStatus(text, fmt.Sprintf("Command timed out after %s seconds", strconv.FormatFloat(d.Seconds(), 'f', -1, 64))))
	}

	text, details := formatShellOutput(ctx, e, cfg, res, "(no output)")
	r := agent.ToolResult{Content: []ai.Content{ai.TextContent{Text: text}}}
	if details != nil {
		r.Details = details
	}
	if res.ExitCode != 0 {
		r.Content = []ai.Content{ai.TextContent{Text: appendStatus(text, fmt.Sprintf("Command exited with code %d", res.ExitCode))}}
		r.IsError = true
	}
	return r, nil
}

func formatShellOutput(ctx context.Context, e env.Env, cfg shellToolConfig, res shell.Result, emptyText string) (string, *BashDetails) {
	output := res.Output
	tr := TruncateTail(output, TruncationOptions{})
	text := tr.Content
	if text == "" {
		text = emptyText
	}
	if res.OutputCapped {
		tr.Truncated = true
		hint := "Earlier command output was truncated."
		if res.FullOutputPath != "" {
			hint += " Full output: " + res.FullOutputPath
		}
		return appendStatus(text, hint), &BashDetails{Truncation: &tr, FullOutputPath: res.FullOutputPath}
	}
	if !tr.Truncated {
		return text, nil
	}

	fullPath := saveFullOutput(context.WithoutCancel(ctx), e, cfg, output)
	startLine := tr.TotalLines - tr.OutputLines + 1
	endLine := tr.TotalLines
	switch {
	case tr.LastLinePartial:
		lastLine := output
		if i := strings.LastIndexByte(strings.TrimSuffix(output, "\n"), '\n'); i >= 0 {
			lastLine = output[i+1:]
		}
		text += fmt.Sprintf("\n\n[Showing last %s of line %d (line is %s). Full output: %s]",
			FormatSize(tr.OutputBytes), endLine, FormatSize(len(strings.TrimSuffix(lastLine, "\n"))), fullPath)
	case tr.TruncatedBy == TruncatedByLines:
		text += fmt.Sprintf("\n\n[Showing lines %d-%d of %d. Full output: %s]", startLine, endLine, tr.TotalLines, fullPath)
	default:
		text += fmt.Sprintf("\n\n[Showing lines %d-%d of %d (%s limit). Full output: %s]", startLine, endLine, tr.TotalLines, FormatSize(DefaultMaxBytes), fullPath)
	}
	return text, &BashDetails{Truncation: &tr, FullOutputPath: fullPath}
}

func saveFullOutput(ctx context.Context, e env.Env, cfg shellToolConfig, output string) string {
	dir, err := storage.LogDir()
	if err != nil {
		return "(unavailable)"
	}
	p := filepath.Join(dir, fmt.Sprintf("%s-%d.log", cfg.tempFilePrefix, time.Now().UnixNano()))
	if err := e.WriteFile(ctx, p, []byte(output)); err != nil {
		return "(unavailable)"
	}
	return e.Abs(p)
}

func appendStatus(text, status string) string {
	if text == "" {
		return status
	}
	return text + "\n\n" + status
}

type throttledUpdater struct {
	mu       sync.Mutex
	onUpdate agent.ToolUpdateFunc
	output   strings.Builder
	dirty    bool
	last     time.Time
	timer    *time.Timer
	stopped  bool
}

func newThrottledUpdater(onUpdate agent.ToolUpdateFunc) *throttledUpdater {
	return &throttledUpdater{onUpdate: onUpdate}
}

func (u *throttledUpdater) reset() {
	if u.onUpdate != nil {
		u.onUpdate(agent.ToolResult{Content: []ai.Content{}})
	}
}

func (u *throttledUpdater) append(text string) {
	u.mu.Lock()
	defer u.mu.Unlock()
	if u.onUpdate == nil || u.stopped {
		return
	}
	u.output.WriteString(text)
	if u.output.Len() > 4*DefaultMaxBytes {
		tail := truncateStringToBytesFromEnd(u.output.String(), 2*DefaultMaxBytes)
		u.output.Reset()
		u.output.WriteString(tail)
	}
	u.dirty = true
	wait := bashUpdateThrottle - time.Since(u.last)
	if wait <= 0 {
		u.emitLocked()
		return
	}
	if u.timer == nil {
		u.timer = time.AfterFunc(wait, func() {
			u.mu.Lock()
			defer u.mu.Unlock()
			u.timer = nil
			if !u.stopped {
				u.emitLocked()
			}
		})
	}
}

func (u *throttledUpdater) flush() {
	u.mu.Lock()
	defer u.mu.Unlock()
	if u.timer != nil {
		u.timer.Stop()
		u.timer = nil
	}
	if !u.stopped {
		u.emitLocked()
	}
}

func (u *throttledUpdater) stop() {
	u.mu.Lock()
	defer u.mu.Unlock()
	u.stopped = true
	if u.timer != nil {
		u.timer.Stop()
		u.timer = nil
	}
}

func (u *throttledUpdater) emitLocked() {
	if u.onUpdate == nil || !u.dirty {
		return
	}
	u.dirty = false
	u.last = time.Now()
	tr := TruncateTail(u.output.String(), TruncationOptions{})
	partial := agent.ToolResult{Content: []ai.Content{ai.TextContent{Text: tr.Content}}}
	if tr.Truncated {
		partial.Details = BashDetails{Truncation: &tr}
	}
	u.onUpdate(partial)
}
