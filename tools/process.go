package tools

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strings"
	"sync"
	"time"

	"gopi/agent"
	"gopi/ai"
	"gopi/tools/env"
	"gopi/tools/shell"
)

const ProcessToolName = "process"

// ShellYield is how long the shell tool waits before a command continues in
// the background. Tests shorten it.
var ShellYield = 30 * time.Second

const (
	defaultProcessWait = 60 * time.Second
	maxProcessWait     = 10 * time.Minute
	maxBackground      = 8
	maxRetainedJobs    = 32
)

var ProcessPrompt = PromptContribution{
	Snippet: "Wait for, stop or list commands that kept running in the background",
	Guidelines: []string{
		"A shell command still running after 30 seconds continues in the background and returns an id; use process wait to read its new output, and process stop when it is no longer needed. Do not poll with sleep.",
	},
}

var processSchema = json.RawMessage(`{
  "type": "object",
  "properties": {
    "action": {"type": "string", "enum": ["wait", "stop", "list"], "description": "wait: wait until the command finishes or timeout elapses, then return output produced since the last read. stop: kill the command and its child processes. list: show background commands."},
    "id": {"type": "string", "description": "Background command id, e.g. bg1 (required for wait and stop)"},
    "timeout": {"type": "number", "description": "For wait: maximum seconds to wait (default 60, maximum 600)"}
  },
  "required": ["action"]
}`)

// The registry is per process, so one workspace's background commands stay
// visible across its sessions.
var background = &backgroundJobs{jobs: map[string]*bgJob{}}

type backgroundJobs struct {
	mu   sync.Mutex
	next int
	jobs map[string]*bgJob
}

type bgJob struct {
	id     string
	job    *shell.Job
	shell  shellToolConfig
	env    env.Env
	reader sync.Mutex
}

func (b *backgroundJobs) add(job *shell.Job, cfg shellToolConfig, e env.Env) (string, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	running := 0
	var oldest *bgJob
	for _, j := range b.jobs {
		select {
		case <-j.job.Done():
			if oldest == nil || j.job.Started.Before(oldest.job.Started) {
				oldest = j
			}
		default:
			running++
		}
	}
	if running >= maxBackground {
		job.Stop()
		return "", fmt.Errorf("too many background commands (%d); stop one with the process tool first", maxBackground)
	}
	if len(b.jobs) >= maxRetainedJobs && oldest != nil {
		delete(b.jobs, oldest.id)
	}
	b.next++
	id := fmt.Sprintf("bg%d", b.next)
	b.jobs[id] = &bgJob{id: id, job: job, shell: cfg, env: e}
	return id, nil
}

func (b *backgroundJobs) get(id string) (*bgJob, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	j, ok := b.jobs[strings.TrimSpace(id)]
	if !ok {
		return nil, fmt.Errorf("no background command %q; use process list", id)
	}
	return j, nil
}

func (b *backgroundJobs) remove(id string) {
	b.mu.Lock()
	delete(b.jobs, id)
	b.mu.Unlock()
}

func (b *backgroundJobs) list() []*bgJob {
	b.mu.Lock()
	defer b.mu.Unlock()
	out := make([]*bgJob, 0, len(b.jobs))
	for _, j := range b.jobs {
		out = append(out, j)
	}
	slices.SortFunc(out, func(a, b *bgJob) int { return a.job.Started.Compare(b.job.Started) })
	return out
}

func StopBackgroundJobs() {
	jobs := background.list()
	for _, j := range jobs {
		j.job.Stop()
	}
	for _, j := range jobs {
		<-j.job.Done()
		background.remove(j.id)
	}
}

type ProcessDetails struct {
	ID      string `json:"id,omitempty"`
	Command string `json:"command,omitempty"`
	Running bool   `json:"running"`
}

func NewProcessTool() *agent.Tool {
	return &agent.Tool{
		Tool: ai.Tool{
			Name:        ProcessToolName,
			Description: "Manage shell commands that kept running in the background after the shell tool returned. Output is truncated like the shell tool's.",
			Parameters:  processSchema,
		},
		Label: ProcessToolName,
		Execute: func(ctx context.Context, _ string, args json.RawMessage, onUpdate agent.ToolUpdateFunc) (agent.ToolResult, error) {
			var p struct {
				Action  string   `json:"action"`
				ID      string   `json:"id"`
				Timeout *float64 `json:"timeout"`
			}
			if err := json.Unmarshal(args, &p); err != nil {
				return agent.ToolResult{}, err
			}
			switch p.Action {
			case "list":
				return listBackground(), nil
			case "wait", "stop":
			default:
				return agent.ToolResult{}, fmt.Errorf("unknown action %q (wait, stop or list)", p.Action)
			}
			j, err := background.get(p.ID)
			if err != nil {
				return agent.ToolResult{}, err
			}
			if p.Action == "stop" {
				j.job.Stop()
				<-j.job.Done()
				if !j.reader.TryLock() {
					return agent.ToolResult{Content: []ai.Content{ai.TextContent{Text: "Command stopped. The active wait will return its output."}}}, nil
				}
				defer j.reader.Unlock()
				return finishedResult(j), nil
			}
			if !j.reader.TryLock() {
				return agent.ToolResult{}, fmt.Errorf("already waiting for %s", j.id)
			}
			defer j.reader.Unlock()
			wait := defaultProcessWait
			if p.Timeout != nil {
				d, err := resolveTimeout(p.Timeout)
				if err != nil {
					return agent.ToolResult{}, err
				}
				wait = min(d, maxProcessWait)
			}
			return waitBackground(ctx, j, wait, onUpdate)
		},
	}
}

func waitBackground(ctx context.Context, j *bgJob, wait time.Duration, onUpdate agent.ToolUpdateFunc) (agent.ToolResult, error) {
	up := newThrottledUpdater(onUpdate)
	defer up.stop()
	up.reset()
	j.job.SetOnOutput(up.append)
	defer j.job.SetOnOutput(nil)
	t := time.NewTimer(wait)
	defer t.Stop()
	select {
	case <-j.job.Done():
		return finishedResult(j), nil
	case <-t.C:
	case <-ctx.Done():
		// Aborting the run stops what the user sees running.
		j.job.Stop()
		<-j.job.Done()
		r := finishedResult(j)
		return agent.ToolResult{}, errors.New(resultText(r))
	}
	text := j.output("")
	status := fmt.Sprintf("Background command %s is still running (%s). Call process wait again, or process stop to end it.", j.id, elapsed(j.job.Started))
	return agent.ToolResult{
		Content: []ai.Content{ai.TextContent{Text: appendStatus(text, status)}},
		Details: ProcessDetails{ID: j.id, Command: j.job.Command, Running: true},
	}, nil
}

// finishedResult reports a finished job and forgets it.
func finishedResult(j *bgJob) agent.ToolResult {
	background.remove(j.id)
	res, err := j.job.Result()
	text := j.output(res.FullOutputPath)
	r := agent.ToolResult{Details: ProcessDetails{ID: j.id, Command: j.job.Command}}
	took := elapsed(j.job.Started)
	var status string
	switch {
	case err != nil:
		status, r.IsError = fmt.Sprintf("Background command %s failed: %v", j.id, err), true
	case res.Cancelled:
		status, r.IsError = fmt.Sprintf("Background command %s was stopped after %s", j.id, took), true
	case res.TimedOut:
		status, r.IsError = fmt.Sprintf("Background command %s timed out after %s", j.id, took), true
	case res.ExitCode != 0:
		status, r.IsError = fmt.Sprintf("Background command %s exited with code %d after %s", j.id, res.ExitCode, took), true
	default:
		status = fmt.Sprintf("Background command %s finished after %s", j.id, took)
	}
	r.Content = []ai.Content{ai.TextContent{Text: appendStatus(text, status)}}
	return r
}

func listBackground() agent.ToolResult {
	jobs := background.list()
	if len(jobs) == 0 {
		return agent.ToolResult{Content: []ai.Content{ai.TextContent{Text: "No background commands."}}}
	}
	var b strings.Builder
	for _, j := range jobs {
		state := "running"
		select {
		case <-j.job.Done():
			state = "finished (call process wait to read the rest)"
		default:
		}
		fmt.Fprintf(&b, "%s  %s, started %s ago: %s\n", j.id, state, elapsed(j.job.Started), oneLine(j.job.Command, 200))
	}
	return agent.ToolResult{Content: []ai.Content{ai.TextContent{Text: strings.TrimRight(b.String(), "\n")}}}
}

func (j *bgJob) output(path string) string {
	text, dropped := j.job.Take()
	if path == "" && !dropped {
		out, _ := formatShellOutput(context.Background(), j.env, j.shell, shell.Result{Output: text}, "(no new output)")
		return out
	}
	tr := TruncateTail(text, TruncationOptions{})
	out := tr.Content
	if out == "" {
		out = "(no new output)"
	}
	if dropped || tr.Truncated {
		out = "[Earlier output omitted]\n" + out
	}
	if path != "" {
		out = appendStatus(out, "Full output: "+path)
	}
	return out
}

func elapsed(since time.Time) string {
	return time.Since(since).Round(time.Second).String()
}

func oneLine(s string, max int) string {
	s = strings.Join(strings.Fields(s), " ")
	if r := []rune(s); len(r) > max {
		return string(r[:max]) + "…"
	}
	return s
}

func resultText(r agent.ToolResult) string {
	var b strings.Builder
	for _, c := range r.Content {
		if t, ok := c.(ai.TextContent); ok {
			b.WriteString(t.Text)
		}
	}
	return b.String()
}
