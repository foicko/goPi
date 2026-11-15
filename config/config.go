// Package config 保存 goPi 的用户设置：模型、接口地址、API key、思考强度、最大输出。
//
// 对应 pi 的 ~/.pi/agent/ 下的 settings.json 和 auth.json（pi 把 key 单独放在 auth.json 里）。
// goPi 只有一个文件：<用户配置目录>/gopi/settings.json（Windows 上是 %AppData%\gopi\settings.json），
// 在仓库之外，所以 key 不会被提交。
//
// 设置从三个地方来，后面的覆盖前面的：
//
//  1. 默认值和环境变量（ANTHROPIC_API_KEY、ANTHROPIC_BASE_URL、GOPI_MODEL）；
//  2. 设置文件（Web 的设置页面保存到这里）；
//  3. 启动时在命令行上明确写出的参数（-model、-base-url……）。
//
// Store 在内存里保存当前设置，可以在运行中修改（设置页面），每次运行 agent 之前读一次，
// 所以改完对所有会话的下一条消息生效。
package config

import (
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"sync"

	"gopi/ai"
)

// Settings 是全部设置。JSON 字段名就是设置文件里的字段名；文件里没写的字段（零值）用下层的值。
type Settings struct {
	Model         string           `json:"model,omitempty"`
	API           string           `json:"api,omitempty"`     // 线上协议：anthropic-messages 或 openai-responses
	BaseURL       string           `json:"baseUrl,omitempty"` // 例如 https://api.deepseek.com/anthropic（Messages）或 https://api.deepseek.com（Responses）
	APIKey        string           `json:"apiKey,omitempty"`
	Reasoning     *bool            `json:"reasoning,omitempty"`
	ThinkingLevel ai.ThinkingLevel `json:"thinkingLevel,omitempty"`
	MaxTokens     int              `json:"maxTokens,omitempty"`
	// ContextWindow 是模型的上下文窗口（token 数），决定什么时候自动压缩。goPi 没有模型目录，由用户填写。
	ContextWindow int `json:"contextWindow,omitempty"`
}

// ThinkingLevels 是可选的思考强度。
var ThinkingLevels = []ai.ThinkingLevel{ai.ThinkingOff, ai.ThinkingLow, ai.ThinkingMedium, ai.ThinkingHigh, ai.ThinkingXHigh}

// Validate 检查设置是否可用，错误信息直接显示给用户。
func (s Settings) Validate() error {
	if strings.TrimSpace(s.Model) == "" {
		return errors.New("模型 ID 不能为空")
	}
	if s.API != ai.APIAnthropicMessages && s.API != ai.APIOpenAIResponses {
		return fmt.Errorf("不认识的接口协议 %q（只支持 %s 和 %s）", s.API, ai.APIAnthropicMessages, ai.APIOpenAIResponses)
	}
	u, err := url.Parse(s.BaseURL)
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Hostname() == "" ||
		u.User != nil || u.ForceQuery || u.RawQuery != "" || u.Fragment != "" {
		return errors.New("接口地址需要有效的 HTTP 或 HTTPS 主机与路径")
	}
	known := false
	for _, l := range ThinkingLevels {
		known = known || l == s.ThinkingLevel
	}
	if !known {
		return fmt.Errorf("不认识的思考强度 %q", s.ThinkingLevel)
	}
	if s.MaxTokens < 256 || s.MaxTokens > 1_000_000 {
		return errors.New("最大输出 token 数要在 256 到 1000000 之间")
	}
	if s.ContextWindow < 4096 || s.ContextWindow > 100_000_000 {
		return errors.New("上下文窗口要在 4096 到 100000000 之间")
	}
	if s.MaxTokens >= s.ContextWindow {
		return errors.New("最大输出 token 数要小于上下文窗口")
	}
	return nil
}

// Public 是给浏览器看的设置：不含 key 本身，只告诉它有没有 key、key 的首尾几位（方便确认是哪一个）。
// key 一旦交给浏览器，页面上的任何脚本都能读到，所以永远不回传。
type Public struct {
	Overrides     []string         `json:"overrides,omitempty"`
	Model         string           `json:"model"`
	API           string           `json:"api"`
	BaseURL       string           `json:"baseUrl"`
	ThinkingLevel ai.ThinkingLevel `json:"thinkingLevel"`
	Reasoning     bool             `json:"reasoning"`
	MaxTokens     int              `json:"maxTokens"`
	ContextWindow int              `json:"contextWindow"`
	HasAPIKey     bool             `json:"hasApiKey"`
	APIKeyHint    string           `json:"apiKeyHint,omitempty"`
	// APIKeySource 说明 key 从哪里来："file"（设置文件）、"env"（环境变量）或 ""（没有）。
	APIKeySource string `json:"apiKeySource,omitempty"`
	// Path 是设置文件的位置。
	Path string `json:"path"`
}

// Update 是设置页面提交的修改。指针字段为 nil 表示不改；APIKey 为空字符串表示不改，ClearAPIKey 才是删除。
type Update struct {
	Model         *string           `json:"model"`
	API           *string           `json:"api"`
	BaseURL       *string           `json:"baseUrl"`
	APIKey        *string           `json:"apiKey"`
	ClearAPIKey   bool              `json:"clearApiKey"`
	ThinkingLevel *ai.ThinkingLevel `json:"thinkingLevel"`
	Reasoning     *bool             `json:"reasoning"`
	MaxTokens     *int              `json:"maxTokens"`
	ContextWindow *int              `json:"contextWindow"`
}

// Store 是内存里的当前设置，加上它对应的文件。可以在多个 goroutine 里使用。
type Store struct {
	path      string
	overrides []string

	mu        sync.Mutex
	current   Settings
	keySource string
	saved     Settings // 设置文件里已有的字段（保存时只写用户在设置页面里改过的值）
}

// DefaultPath 返回设置文件的默认位置：<用户配置目录>/gopi/settings.json。
func DefaultPath() (string, error) {
	dir, err := os.UserConfigDir()
	if err != nil {
		return "", err
	}
	return filepath.Join(dir, "gopi", "settings.json"), nil
}

// Defaults 返回只看默认值和环境变量时的设置。
func Defaults() Settings {
	return Settings{
		Model:         envOr("GOPI_MODEL", "claude-opus-5-5"),
		API:           ai.APIAnthropicMessages,
		BaseURL:       envOr("ANTHROPIC_BASE_URL", "https://api.anthropic.com"),
		APIKey:        os.Getenv("ANTHROPIC_API_KEY"),
		ThinkingLevel: ai.ThinkingLow,
		MaxTokens:     16384,
		ContextWindow: 200000, // Claude 模型的窗口；DeepSeek 等更大的要在设置页面里改
	}
}

// Load 读取设置：默认值和环境变量 ← 设置文件 ← overrides（命令行上明确给出的参数，零值字段不覆盖）。
// 设置文件不存在不算错误。
func Load(path string, overrides Settings) (*Store, error) {
	s := &Store{path: path, current: Defaults()}
	if s.current.APIKey != "" {
		s.keySource = "env"
	}
	for _, field := range []struct {
		flag string
		set  bool
	}{
		{"-model", overrides.Model != ""}, {"-api", overrides.API != ""},
		{"-base-url", overrides.BaseURL != ""}, {"-effort", overrides.ThinkingLevel != ""},
		{"-max-tokens", overrides.MaxTokens != 0},
	} {
		if field.set {
			s.overrides = append(s.overrides, field.flag)
		}
	}

	data, err := os.ReadFile(path)
	switch {
	case errors.Is(err, fs.ErrNotExist):
	case err != nil:
		return nil, err
	default:
		if err := json.Unmarshal(data, &s.saved); err != nil {
			return nil, fmt.Errorf("设置文件 %s 格式不对：%w", path, err)
		}
		overlay(&s.current, s.saved)
		if s.saved.APIKey != "" {
			s.keySource = "file"
		}
	}

	overlay(&s.current, overrides)
	if overrides.APIKey != "" {
		s.keySource = "flag"
	}
	return s, nil
}

// SupportsReasoning 报告模型是否接受思考参数（pi 的 Model.reasoning，pi 从模型目录读，goPi 由用户在设置里勾选）。
// 没写过这个字段的旧设置文件按支持处理，和以前写死 Reasoning: true 的行为一样。
func (s Settings) SupportsReasoning() bool { return s.Reasoning == nil || *s.Reasoning }

// overlay 把 src 里非零值的字段覆盖到 dst 上。
func overlay(dst *Settings, src Settings) {
	if src.Model != "" {
		dst.Model = src.Model
	}
	if src.API != "" {
		dst.API = src.API
	}
	if src.BaseURL != "" {
		dst.BaseURL = src.BaseURL
	}
	if src.APIKey != "" {
		dst.APIKey = src.APIKey
	}
	if src.ThinkingLevel != "" {
		dst.ThinkingLevel = src.ThinkingLevel
	}
	if src.Reasoning != nil {
		dst.Reasoning = src.Reasoning
	}
	if src.MaxTokens != 0 {
		dst.MaxTokens = src.MaxTokens
	}
	if src.ContextWindow != 0 {
		dst.ContextWindow = src.ContextWindow
	}
}

// Get 返回当前设置（值拷贝）。
func (s *Store) Get() Settings {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.current
}

// Public 返回给浏览器看的设置。
func (s *Store) Public() Public {
	s.mu.Lock()
	defer s.mu.Unlock()
	c := s.current
	return Public{
		Overrides: s.overrides,
		Model:     c.Model, API: c.API, BaseURL: c.BaseURL, ThinkingLevel: c.ThinkingLevel, MaxTokens: c.MaxTokens, ContextWindow: c.ContextWindow,
		Reasoning: c.SupportsReasoning(),
		HasAPIKey: c.APIKey != "", APIKeyHint: keyHint(c.APIKey), APIKeySource: s.keySource, Path: s.path,
	}
}

// CheckWritable 检查 Web 设置所在目录能否创建用于替换的临时文件。
func (s *Store) CheckWritable() error {
	dir := filepath.Dir(s.path)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return err
	}
	f, err := os.CreateTemp(dir, ".gopi-settings-*")
	if err != nil {
		return err
	}
	return errors.Join(f.Close(), os.Remove(f.Name()))
}

// Apply 校验并应用一次修改，写回设置文件。校验失败时什么都不改。
func (s *Store) Apply(u Update) error {
	s.mu.Lock()
	defer s.mu.Unlock()

	next, saved := s.current, s.saved
	if u.Model != nil {
		next.Model = strings.TrimSpace(*u.Model)
		saved.Model = next.Model
	}
	if u.API != nil {
		next.API = strings.TrimSpace(*u.API)
		saved.API = next.API
	}
	if u.BaseURL != nil {
		next.BaseURL = strings.TrimRight(strings.TrimSpace(*u.BaseURL), "/")
		saved.BaseURL = next.BaseURL
	}
	if u.ThinkingLevel != nil {
		next.ThinkingLevel = *u.ThinkingLevel
		saved.ThinkingLevel = next.ThinkingLevel
	}
	if u.Reasoning != nil {
		reasoning := *u.Reasoning
		next.Reasoning, saved.Reasoning = &reasoning, &reasoning
	}
	if u.MaxTokens != nil {
		next.MaxTokens = *u.MaxTokens
		saved.MaxTokens = next.MaxTokens
	}
	if u.ContextWindow != nil {
		next.ContextWindow = *u.ContextWindow
		saved.ContextWindow = next.ContextWindow
	}
	keySource := s.keySource
	if u.ClearAPIKey {
		saved.APIKey = ""
		next.APIKey = os.Getenv("ANTHROPIC_API_KEY") // 删掉文件里的 key 后，退回环境变量（如果有）
		keySource = ""
		if next.APIKey != "" {
			keySource = "env"
		}
	} else if u.APIKey != nil && strings.TrimSpace(*u.APIKey) != "" {
		next.APIKey = strings.TrimSpace(*u.APIKey)
		saved.APIKey = next.APIKey
		keySource = "file"
	}
	if err := next.Validate(); err != nil {
		return err
	}
	if err := writeFile(s.path, saved); err != nil {
		return fmt.Errorf("保存设置文件失败：%w", err)
	}
	s.current, s.saved, s.keySource = next, saved, keySource
	return nil
}

// writeFile 先写临时文件再改名：写到一半断电或出错，也不会留下半个设置文件。
// 权限 0600：只有自己能读（Windows 上不起作用，文件在用户自己的 AppData 里）。
func writeFile(path string, v Settings) error {
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return err
	}
	data, err := json.MarshalIndent(v, "", "  ")
	if err != nil {
		return err
	}
	tmp := path + ".tmp"
	if err := os.WriteFile(tmp, append(data, '\n'), 0o600); err != nil {
		return err
	}
	return os.Rename(tmp, path)
}

// keyHint 返回 key 的前 3 位和后 4 位，例如 "sk-…b679"；太短的 key 只显示 "…"。
func keyHint(key string) string {
	if key == "" {
		return ""
	}
	if len(key) < 12 {
		return "…"
	}
	return key[:3] + "…" + key[len(key)-4:]
}

func envOr(key, def string) string {
	if v := os.Getenv(key); v != "" {
		return v
	}
	return def
}
