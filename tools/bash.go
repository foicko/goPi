package tools

// 对应 pi 的 packages/coding-agent/src/core/tools/bash.ts（和 powershell.ts、output-accumulator.ts 里工具层的部分）：
//
//	NewShellTool         ← createShellToolDefinition（bash 和 powershell 共用，按 shell 的种类选配置）
//	BashPrompt           ← bashToolSystemPromptContribution
//	PowerShellPrompt     ← powershellToolSystemPromptContribution
//	BashDetails          ← BashToolDetails
//	resolveTimeout       ← resolveTimeoutMs
//	bashUpdateThrottle   ← BASH_UPDATE_THROTTLE_MS
//
// 进程层（找 shell、启动、超时、杀整棵进程树、解码 GBK）在 tools/shell，这里只做工具层：
//
//   - 边跑边把输出交给界面（onUpdate），但最多每 100ms 一次：命令每秒可能输出上千行，每行一个事件会把界面和事件日志淹没；
//   - 输出从尾部截断（TruncateTail）：命令的错误和最终结果通常在最后；
//   - 截断了就把完整输出存进临时文件，并把路径告诉模型，它需要时可以自己用 read 去看；
//   - 退出码非 0 是一个"失败但有输出"的结果（IsError），中断和超时则是 error（带上到那时为止的输出）。
//
// pi 还会把会话信息放进 PI_* 环境变量并在 prompt 里提一句；goPi 没有这些变量，所以也没有那条准则。

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"time"

	"gopi/agent"
	"gopi/ai"
	"gopi/tools/env"
	"gopi/tools/shell"
)

const (
	bashUpdateThrottle = 100 * time.Millisecond
	maxTimeoutMs       = 2_147_483_647 // pi 的上限：setTimeout 能接受的最大毫秒数
)

// BashPrompt / PowerShellPrompt 是 shell 工具在 system prompt 里的说明。
var (
	BashPrompt       = PromptContribution{Snippet: "Execute bash commands (ls, grep, find, etc.)"}
	PowerShellPrompt = PromptContribution{Snippet: "Execute PowerShell commands"}
)

// BashDetails 是 shell 工具结果的 details：只在截断时有内容。
type BashDetails struct {
	Truncation     *Truncation `json:"truncation,omitempty"`
	FullOutputPath string      `json:"fullOutputPath,omitempty"`
}

var bashSchema = json.RawMessage(`{
  "type": "object",
  "properties": {
    "command": {"type": "string", "description": "Shell command to execute"},
    "timeout": {"type": "number", "description": "Timeout in seconds (optional, no default timeout)"}
  },
  "required": ["command"]
}`)

// shellToolConfig 是 bash 和 powershell 两个工具不同的地方（pi 的 ShellToolConfig）。
type shellToolConfig struct {
	name, shellName, tempFilePrefix string
}

// ShellToolName 返回给定 shell 对应的工具名："bash" 或 "powershell"。
func ShellToolName(sh shell.Shell) string {
	return configFor(sh).name
}

func configFor(sh shell.Shell) shellToolConfig {
	if sh.Kind == shell.PowerShell {
		return shellToolConfig{name: "powershell", shellName: "PowerShell", tempFilePrefix: "gopi-powershell"}
	}
	return shellToolConfig{name: "bash", shellName: "bash", tempFilePrefix: "gopi-bash"}
}

// NewShellTool 创建执行命令的工具。sh 是要用的 shell：Git Bash / sh 时工具叫 bash，PowerShell 时叫 powershell。
func NewShellTool(e env.Env, sh shell.Shell) *agent.Tool {
	cfg := configFor(sh)
	return &agent.Tool{
		Tool: ai.Tool{
			Name: cfg.name,
			Description: fmt.Sprintf("Execute a %s command in the current working directory. Returns stdout and stderr. "+
				"Output is truncated to last %d lines or %dKB (whichever is hit first). If truncated, full output is saved to a temp file. "+
				"Optionally provide a timeout in seconds.", cfg.shellName, DefaultMaxLines, DefaultMaxBytes/1024),
			Parameters: bashSchema,
		},
		Label: cfg.name,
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

// resolveTimeout 校验 timeout 参数（秒），返回 time.Duration；没给时返回 0（不限时，和 pi 一样）。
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
	up.reset() // pi 一开始先发一个空的进度，让界面立刻显示"正在运行"

	req := shell.Request{
		Command: command, Timeout: d, Shell: &sh, OnOutput: up.append,
		MaxOutputBytes: 2 * DefaultMaxBytes, SpillPrefix: cfg.tempFilePrefix,
	}
	res, err := e.Exec(ctx, req)
	if err != nil {
		return agent.ToolResult{}, err // 根本没能启动（找不到 shell 之类）
	}
	up.flush()

	// 中断和超时：到那时为止的输出 + 一行状态。作为 error 返回，结果是 isError。
	// 没有输出时不写 "(no output)"，只留状态行。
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

// formatShellOutput 截断输出并加上说明；截断时把完整输出写进临时文件。emptyText 是没有输出时显示的文字。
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

	fullPath := saveFullOutput(ctx, e, cfg, output)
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

// saveFullOutput 把完整输出写进系统临时目录下的一个新文件，返回它的路径；写失败时返回 "(unavailable)"。
func saveFullOutput(ctx context.Context, e env.Env, cfg shellToolConfig, output string) string {
	p := filepath.Join(os.TempDir(), fmt.Sprintf("%s-%d.log", cfg.tempFilePrefix, time.Now().UnixNano()))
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

// throttledUpdater 累积命令输出，最多每 bashUpdateThrottle 调用一次 onUpdate（pi 的 scheduleOutputUpdate）。
//
// 输出回调在 shell 包的读取 goroutine 里调用，定时器在另一个 goroutine 里触发，所以用锁保护。
// 每次更新发的是"到目前为止"的完整结果（截断后的尾部），不是增量：界面直接替换显示即可。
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

// flush 在命令结束后把还没发出的输出发出去。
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
