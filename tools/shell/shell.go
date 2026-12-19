package shell

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"runtime"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	"golang.org/x/text/encoding/simplifiedchinese"

	"gopi/internal/storage"
)

type Kind string

const (
	Bash       Kind = "bash"
	PowerShell Kind = "powershell"
	Sh         Kind = "sh"
)

type Shell struct {
	Kind Kind
	Path string
}

var powerShellArgs = []string{"-NoProfile", "-NonInteractive", "-ExecutionPolicy", "Bypass", "-Command"}

func (s Shell) argv(command string) []string {
	switch s.Kind {
	case PowerShell:
		prefix := "[Console]::OutputEncoding=[System.Text.Encoding]::UTF8; $OutputEncoding=[System.Text.Encoding]::UTF8; "
		return append(append([]string{s.Path}, powerShellArgs...), prefix+command+"\nif (!$?) { if ($LASTEXITCODE) { exit $LASTEXITCODE }; exit 1 }")
	default:
		return []string{s.Path, "-c", command}
	}
}

var (
	defaultOnce  sync.Once
	defaultShell Shell
	defaultErr   error
)

func Default() (Shell, error) {
	defaultOnce.Do(func() {
		switch os.Getenv("GOPI_SHELL") {
		case "powershell":
			defaultShell, defaultErr = DetectPowerShell()
			return
		case "bash":
			defaultShell, defaultErr = DetectBash()
			return
		}
		if s, err := DetectBash(); err == nil {
			if runtime.GOOS != "windows" || canStartShell(s) {
				defaultShell = s
				return
			}
		}
		if runtime.GOOS == "windows" {
			defaultShell, defaultErr = DetectPowerShell()
			if defaultErr != nil {
				defaultErr = errors.New("no shell found: install Git for Windows (https://git-scm.com/download/win) or PowerShell")
			}
			return
		}
		if p, err := exec.LookPath("sh"); err == nil {
			defaultShell = Shell{Kind: Sh, Path: p}
			return
		}
		defaultErr = errors.New("no shell found")
	})
	return defaultShell, defaultErr
}

func commandEnv(base, extra []string) []string {
	env := make([]string, 0, len(base)+len(extra)+2)
	env = append(env, base...)
	env = append(env, extra...)
	if runtime.GOOS == "windows" {
		env = setEnvDefault(env, "PYTHONUTF8", "1")
		env = setEnvDefault(env, "PYTHONIOENCODING", "utf-8")
	}
	return env
}

func setEnvDefault(env []string, key, value string) []string {
	for _, entry := range env {
		if k, _, ok := strings.Cut(entry, "="); ok && strings.EqualFold(k, key) {
			return env
		}
	}
	return append(env, key+"="+value)
}

func canStartShell(sh Shell) bool {
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, sh.Path, "-c", "exit 0")
	setProcAttr(cmd)
	return cmd.Run() == nil
}

func DetectBash() (Shell, error) {
	if runtime.GOOS != "windows" {
		if fileExists("/bin/bash") {
			return Shell{Kind: Bash, Path: "/bin/bash"}, nil
		}
		if p, err := exec.LookPath("bash"); err == nil {
			return Shell{Kind: Bash, Path: p}, nil
		}
		return Shell{}, errors.New("bash not found")
	}

	var candidates []string
	for _, env := range []string{"ProgramFiles", "ProgramFiles(x86)", "ProgramW6432"} {
		if dir := os.Getenv(env); dir != "" {
			candidates = append(candidates, filepath.Join(dir, "Git", "bin", "bash.exe"))
		}
	}
	if dir := os.Getenv("LOCALAPPDATA"); dir != "" {
		candidates = append(candidates, filepath.Join(dir, "Programs", "Git", "bin", "bash.exe"))
	}
	if git, err := exec.LookPath("git"); err == nil {
		root := filepath.Dir(filepath.Dir(git))
		candidates = append(candidates, filepath.Join(root, "bin", "bash.exe"), filepath.Join(filepath.Dir(root), "bin", "bash.exe"))
	}
	for _, c := range candidates {
		if fileExists(c) {
			return Shell{Kind: Bash, Path: c}, nil
		}
	}
	if p, err := exec.LookPath("bash.exe"); err == nil && !isWSLLauncher(p) {
		return Shell{Kind: Bash, Path: p}, nil
	}
	return Shell{}, fmt.Errorf("Git Bash not found (searched %s)", strings.Join(candidates, ", "))
}

func DetectPowerShell() (Shell, error) {
	if p, err := exec.LookPath("pwsh"); err == nil {
		return Shell{Kind: PowerShell, Path: p}, nil
	}
	if dir := os.Getenv("ProgramFiles"); dir != "" {
		if p := filepath.Join(dir, "PowerShell", "7", "pwsh.exe"); fileExists(p) {
			return Shell{Kind: PowerShell, Path: p}, nil
		}
	}
	if p, err := exec.LookPath("powershell"); err == nil {
		return Shell{Kind: PowerShell, Path: p}, nil
	}
	if root := os.Getenv("SystemRoot"); root != "" {
		if p := filepath.Join(root, "System32", "WindowsPowerShell", "v1.0", "powershell.exe"); fileExists(p) {
			return Shell{Kind: PowerShell, Path: p}, nil
		}
	}
	return Shell{}, errors.New("PowerShell not found")
}

func isWSLLauncher(p string) bool {
	lower := strings.ToLower(filepath.Clean(p))
	return strings.HasSuffix(lower, `\system32\bash.exe`) || strings.HasSuffix(lower, `\sysnative\bash.exe`)
}

func fileExists(p string) bool {
	st, err := os.Stat(p)
	return err == nil && !st.IsDir()
}

type Request struct {
	Command string
	Dir     string
	Timeout time.Duration
	Env     []string
	Shell   *Shell

	OnOutput       func(text string)
	MaxOutputBytes int
	SpillPrefix    string
	KeepANSI       bool

	// Yield, when positive, returns a Result with Job set if the command is
	// still running after this long. The command keeps running; cancelling
	// ctx no longer stops it, only Job.Stop or Timeout (counted from start).
	Yield time.Duration
}

type Result struct {
	Output         string
	ExitCode       int
	TimedOut       bool
	Cancelled      bool
	OutputCapped   bool
	FullOutputPath string
	Shell          Shell
	Duration       time.Duration
	Job            *Job
}

const waitDelay = 2 * time.Second

func Run(ctx context.Context, req Request) (Result, error) {
	sh := Shell{}
	if req.Shell != nil {
		sh = *req.Shell
	} else {
		var err error
		if sh, err = Default(); err != nil {
			return Result{}, err
		}
	}
	argv := sh.argv(req.Command)
	cmd := exec.Command(argv[0], argv[1:]...)
	cmd.Dir = req.Dir
	cmd.Env = commandEnv(os.Environ(), req.Env)
	cmd.WaitDelay = waitDelay
	setProcAttr(cmd)

	max := req.MaxOutputBytes
	if max <= 0 {
		max = 64 << 20
	}
	out := &collector{max: max, onLine: req.OnOutput, keepANSI: req.KeepANSI, spillPrefix: req.SpillPrefix}
	cmd.Stdout = out
	cmd.Stderr = out

	if ctx.Err() != nil {
		return Result{Shell: sh, ExitCode: -1, Cancelled: true}, nil
	}

	start := time.Now()
	tree, err := startTree(cmd)
	if err != nil {
		return Result{}, fmt.Errorf("start %s: %w", sh.Path, err)
	}
	done := make(chan error, 1)
	go func() { done <- cmd.Wait() }()
	finish := func(waitErr error, cancelled, timedOut bool) (Result, error) {
		defer tree.close()
		res := Result{Shell: sh, Cancelled: cancelled, TimedOut: timedOut, ExitCode: -1}
		res.Duration = time.Since(start)
		out.flush()
		res.Output = out.text()
		res.OutputCapped = out.capped
		if out.spill != nil {
			if err := out.spill.Close(); err == nil && out.spillErr == nil {
				res.FullOutputPath = out.spill.Name()
			}
		}
		if !timedOut && !cancelled {
			res.ExitCode = cmd.ProcessState.ExitCode()
			var exitErr *exec.ExitError
			if waitErr != nil && !errors.As(waitErr, &exitErr) && !errors.Is(waitErr, exec.ErrWaitDelay) {
				return res, waitErr
			}
		}
		return res, nil
	}

	var deadline, yield <-chan time.Time
	if req.Timeout > 0 {
		t := time.NewTimer(req.Timeout - time.Since(start))
		defer t.Stop()
		deadline = t.C
	}
	if req.Yield > 0 && (req.Timeout <= 0 || req.Yield < req.Timeout) {
		t := time.NewTimer(req.Yield)
		defer t.Stop()
		yield = t.C
	}
	select {
	case err := <-done:
		return finish(err, false, false)
	case <-ctx.Done():
		tree.kill()
		return finish(<-done, true, false)
	case <-deadline:
		tree.kill()
		return finish(<-done, false, true)
	case <-yield:
		select {
		case err := <-done:
			return finish(err, false, false)
		default:
		}
		cancelled := ctx.Err() != nil
		if cancelled || req.Timeout > 0 && time.Since(start) >= req.Timeout {
			tree.kill()
			return finish(<-done, cancelled, !cancelled)
		}
	}

	job := &Job{Command: req.Command, Started: start, out: out, done: make(chan struct{}), stop: make(chan struct{})}
	res := Result{Shell: sh, ExitCode: -1, Duration: time.Since(start), Job: job}
	res.Output, job.read, res.OutputCapped = out.snapshot()
	out.setOnOutput(nil)
	go func() {
		var timeout <-chan time.Time
		if req.Timeout > 0 {
			t := time.NewTimer(req.Timeout - time.Since(start))
			defer t.Stop()
			timeout = t.C
		}
		var r Result
		var err error
		select {
		case waitErr := <-done:
			r, err = finish(waitErr, false, false)
		case <-job.stop:
			tree.kill()
			r, err = finish(<-done, true, false)
		case <-timeout:
			tree.kill()
			r, err = finish(<-done, false, true)
		}
		job.mu.Lock()
		job.res, job.err = r, err
		job.mu.Unlock()
		close(job.done)
	}()
	return res, nil
}

// Job is a command that outlived Request.Yield. It owns its process tree
// until the command exits or Stop is called.
type Job struct {
	Command string
	Started time.Time

	out      *collector
	done     chan struct{}
	stop     chan struct{}
	stopOnce sync.Once

	mu   sync.Mutex
	read int
	res  Result
	err  error
}

func (j *Job) Done() <-chan struct{} { return j.done }

// Result is valid once Done is closed.
func (j *Job) Result() (Result, error) {
	j.mu.Lock()
	defer j.mu.Unlock()
	return j.res, j.err
}

// Stop kills the whole process tree. The job finishes as cancelled.
func (j *Job) Stop() { j.stopOnce.Do(func() { close(j.stop) }) }

// SetOnOutput streams new output lines to fn until replaced; nil stops it.
func (j *Job) SetOnOutput(fn func(string)) { j.out.setOnOutput(fn) }

// Take returns output produced since the previous Take. dropped reports that
// some of it no longer fits in memory (see Result.FullOutputPath once done).
func (j *Job) Take() (text string, dropped bool) {
	j.mu.Lock()
	defer j.mu.Unlock()
	finished := false
	select {
	case <-j.done:
		finished = true
	default:
	}
	text, j.read, dropped = j.out.since(j.read, finished)
	return text, dropped
}

const maxSpillBytes = 64 << 20

type collector struct {
	mu          sync.Mutex
	raw         []byte
	total       int
	max         int
	capped      bool
	pending     []byte
	onLine      func(string)
	spillPrefix string
	spill       *os.File
	spillErr    error
	keepANSI    bool
}

func (c *collector) Write(p []byte) (int, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if !c.capped && len(c.raw)+len(p) > c.max {
		c.capped = true
		if c.spillPrefix != "" && c.total+len(p) <= maxSpillBytes {
			var dir string
			dir, c.spillErr = storage.LogDir()
			if c.spillErr == nil {
				c.spill, c.spillErr = os.CreateTemp(dir, c.spillPrefix+"-*.log")
			}
			if c.spillErr == nil {
				_, c.spillErr = c.spill.Write(c.raw)
			}
		}
	}
	if c.spill != nil && c.total+len(p) > maxSpillBytes {
		c.spill.Close()
		os.Remove(c.spill.Name())
		c.spill = nil
	}
	if c.spill != nil && c.spillErr == nil {
		_, c.spillErr = c.spill.Write(p)
	}
	c.raw = append(c.raw, p...)
	c.total += len(p)
	if len(c.raw) > 2*c.max {
		copy(c.raw, c.raw[len(c.raw)-c.max:])
		c.raw = c.raw[:c.max]
	}
	if c.onLine != nil {
		c.pending = append(c.pending, p...)
		if i := bytes.LastIndexByte(c.pending, '\n'); i >= 0 {
			c.onLine(c.clean(Decode(c.pending[:i+1])))
			c.pending = append(c.pending[:0], c.pending[i+1:]...)
		} else if len(c.pending) > 64<<10 {
			n := completeText(c.pending)
			c.onLine(c.clean(Decode(c.pending[:n])))
			c.pending = append(c.pending[:0], c.pending[n:]...)
		}
	}
	return len(p), nil
}

func (c *collector) setOnOutput(fn func(string)) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.onLine != nil && fn == nil && len(c.pending) > 0 {
		c.onLine(c.clean(Decode(c.pending[:completeText(c.pending)])))
	}
	c.onLine = fn
	c.pending = c.pending[:0]
}

// snapshot returns the retained output and the absolute offset it ends at.
func (c *collector) snapshot() (string, int, bool) {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.decode(max(0, c.total-c.max), false, c.capped)
}

// since decodes the bytes written after the absolute offset off. Unless
// final, an incomplete UTF-8 sequence at the end waits for the next call.
func (c *collector) since(off int, final bool) (text string, next int, dropped bool) {
	c.mu.Lock()
	defer c.mu.Unlock()
	first := c.total - len(c.raw)
	if off < first {
		off, dropped = first, true
	}
	return c.decode(off, final, dropped)
}

func (c *collector) decode(off int, final, dropped bool) (string, int, bool) {
	b := c.raw[off-(c.total-len(c.raw)):]
	if !final {
		b = b[:completeText(b)]
	}
	next := off + len(b)
	if dropped {
		for len(b) > 0 && b[0]&0xc0 == 0x80 {
			b = b[1:]
		}
	}
	return c.clean(Decode(b)), next, dropped
}

func completeText(b []byte) int {
	n := completeUTF8(b)
	if legacyCodepage() != 936 {
		return n
	}
	start := bytes.LastIndexByte(b, '\n') + 1
	if utf8.Valid(b[start:n]) {
		return n
	}
	// The last line is legacy text. A GBK trail byte can also look like a lead.
	for i := start; i < len(b); i++ {
		if b[i] >= 0x81 && b[i] <= 0xfe {
			if i+1 == len(b) {
				return i
			}
			i++
		}
	}
	return len(b)
}

// completeUTF8 is len(b) minus a trailing, possibly incomplete multi-byte sequence.
func completeUTF8(b []byte) int {
	for i := len(b) - 1; i >= 0 && i >= len(b)-3; i-- {
		if b[i]&0xc0 == 0x80 {
			continue
		}
		if b[i] >= 0xc0 && !utf8.FullRune(b[i:]) {
			return i
		}
		break
	}
	return len(b)
}

func (c *collector) flush() {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.onLine != nil && len(c.pending) > 0 {
		c.onLine(c.clean(Decode(c.pending)))
		c.pending = nil
	}
}

func (c *collector) text() string {
	c.mu.Lock()
	defer c.mu.Unlock()
	text, _, _ := c.decode(max(0, c.total-c.max), true, c.capped)
	return text
}

func (c *collector) clean(s string) string {
	if !c.keepANSI {
		s = StripANSI(s)
	}
	return Sanitize(s)
}

var legacyCodepage = systemCodepage

func Decode(b []byte) string {
	if utf8.Valid(b) {
		return string(b)
	}
	var sb strings.Builder
	sb.Grow(len(b))
	for len(b) > 0 {
		line := b
		if i := bytes.IndexByte(b, '\n'); i >= 0 {
			line = b[:i+1]
		}
		b = b[len(line):]
		switch {
		case utf8.Valid(line):
			sb.Write(line)
		case legacyCodepage() == 936:
			if dec, err := simplifiedchinese.GBK.NewDecoder().Bytes(line); err == nil {
				sb.Write(dec)
				continue
			}
			sb.WriteString(strings.ToValidUTF8(string(line), "�"))
		default:
			sb.WriteString(strings.ToValidUTF8(string(line), "�"))
		}
	}
	return sb.String()
}

var ansiRE = regexp.MustCompile(`\x1b\[[0-9;?]*[ -/]*[@-~]|\x1b\][^\x07\x1b]*(\x07|\x1b\\)|\x1b[@-Z\\-_]`)

func StripANSI(s string) string {
	if !strings.Contains(s, "\x1b") {
		return s
	}
	return ansiRE.ReplaceAllString(s, "")
}

func Sanitize(s string) string {
	clean := true
	for _, r := range s {
		if (r < 0x20 && r != '\t' && r != '\n' && r != '\r') || r == 0x7f || (r >= 0xFFF9 && r <= 0xFFFB) {
			clean = false
			break
		}
	}
	if clean {
		return s
	}
	return strings.Map(func(r rune) rune {
		if (r < 0x20 && r != '\t' && r != '\n' && r != '\r') || r == 0x7f || (r >= 0xFFF9 && r <= 0xFFFB) {
			return -1
		}
		return r
	}, s)
}
