// Package config 保存 goPi 的用户设置：可以配置多个模型服务商（provider），每个服务商有自己的接口协议、地址、
// API key 和模型列表；另外记住默认用哪个模型、默认的思考强度。
//
// 对应 pi 的两个文件：~/.pi/agent/models.json 里的自定义 provider（baseUrl、api、apiKey、models，
// 见 docs/models-configuration.md）和 settings.json 里的 defaultProvider / defaultModel / defaultThinkingLevel
// （pi 另外把登录得到的 key 放在 auth.json）。goPi 合在一个文件 <用户配置目录>/gopi/settings.json 里
// （Windows 上是 %AppData%\gopi\settings.json），字段名沿用 pi 的；文件在仓库之外，key 不会被提交。
// goPi 没有内置的模型目录，所有服务商都由用户添加，相当于 pi 的 models.json 里的自定义 provider。
//
//	{
//	  "defaultProvider": "deepseek",
//	  "defaultModel": "deepseek-flash",
//	  "defaultThinkingLevel": "medium",
//	  "providers": {
//	    "deepseek": {
//	      "name": "DeepSeek",
//	      "api": "openai-responses",
//	      "baseUrl": "https://api.deepseek.com",
//	      "apiKey": "$DEEPSEEK_API_KEY",
//	      "models": [{ "id": "deepseek-flash", "reasoning": true, "contextWindow": 1000000, "maxTokens": 384000 }]
//	    }
//	  }
//	}
//
// 设置从三个地方来：
//
//  1. 设置文件（桌面端设置页保存到这里）。旧版本的单模型格式（model、baseUrl、apiKey……）读入时转换成一个服务商，
//     下次保存时写成新格式。
//  2. 环境变量：设置文件里还没有服务商时，用 ANTHROPIC_BASE_URL、ANTHROPIC_API_KEY、GOPI_MODEL 组成第一个服务商；
//     key 也可以写成 "$变量名"，用的时候才读环境变量（pi 的写法）。
//  3. 启动时在命令行上写的参数（-model、-api、-base-url、-effort、-max-tokens）：只影响这次启动，不写进文件。
//
// Store 在内存里保存当前设置，可以在运行中修改（设置页面）。每个会话在每次运行开始时按自己选的模型读一次，
// 所以改完对所有会话的下一条消息生效。
package config

import (
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"

	"gopi/ai"
	"gopi/internal/filelock"
)

// Settings 是设置文件的内容（JSON 字段名就是文件里的字段名）。
type Settings struct {
	DefaultProvider      string           `json:"defaultProvider,omitempty"`
	DefaultModel         string           `json:"defaultModel,omitempty"`
	DefaultThinkingLevel ai.ThinkingLevel `json:"defaultThinkingLevel,omitempty"`
	Providers            Providers        `json:"providers"`
	// Compaction / Retry 是 pi settings.json 里同名对象的 enabled 开关（pi 的 RPC 命令 set_auto_compaction /
	// set_auto_retry 改的就是它们）。goPi 只移植开关，阈值和重试次数用 pi 的默认值。不写时都是开启。
	Compaction *Toggle `json:"compaction,omitempty"`
	Retry      *Toggle `json:"retry,omitempty"`
	// SystemPrompt 是设置页面选中的 system-prompts/<id>.md 预设 ID；空表示自动（优先 default.md，否则内置默认）。
	SystemPrompt string `json:"systemPrompt,omitempty"`
	// ApprovalMode 是工具审批模式："default"（白名单外需手动批准）或 "turbo"（全部自动放行，无需审批）。
	ApprovalMode string `json:"approvalMode,omitempty"`
}

const (
	ApprovalModeDefault = "default"
	ApprovalModeTurbo   = "turbo"
)

func normalizeApprovalMode(m string) string {
	if strings.EqualFold(strings.TrimSpace(m), ApprovalModeTurbo) {
		return ApprovalModeTurbo
	}
	return ApprovalModeDefault
}

// Toggle 是 {"enabled": true/false}。Enabled 为 nil 表示没写，按开启处理（pi 的默认值）。
type Toggle struct {
	Enabled *bool `json:"enabled,omitempty"`
}

func (t *Toggle) on() bool { return t == nil || t.Enabled == nil || *t.Enabled }

// AutoCompaction 报告上下文快满时要不要自动压缩（pi 的 getCompactionEnabled）。
func (s *Store) AutoCompaction() bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	_ = s.reloadLocked()

	return s.saved.Compaction.on()
}

// AutoRetry 报告临时性错误要不要自动重试（pi 的 getRetryEnabled）。
func (s *Store) AutoRetry() bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	_ = s.reloadLocked()
	return s.saved.Retry.on()
}

// SystemPrompt 返回设置里选中的系统提示词预设 ID（空表示默认）。
func (s *Store) SystemPrompt() string {
	s.mu.Lock()
	defer s.mu.Unlock()
	_ = s.reloadLocked()

	return s.saved.SystemPrompt
}

// ApprovalMode 返回当前的工具审批模式（"default" 或 "turbo"）。
func (s *Store) ApprovalMode() string {
	s.mu.Lock()
	defer s.mu.Unlock()
	if err := s.reloadLocked(); err != nil {
		return ApprovalModeDefault
	}

	return normalizeApprovalMode(s.saved.ApprovalMode)
}

// Choice 是"用哪个模型、什么思考强度"：设置里的默认值，或者某个会话自己选的。
type Choice struct {
	Provider      string
	Model         string
	ThinkingLevel ai.ThinkingLevel
}

// Resolved 是查好的一个模型：它属于哪个服务商、请求发到哪里、用哪个 key。
type Resolved struct {
	ProviderID   string
	ProviderName string
	API          string
	BaseURL      string
	Key          string // 已经展开 "$变量名" 的 key；没有 key 时为空
	Model        Model
}

// Overrides 是命令行上明确写出的参数（零值表示没写），只影响这次启动。
type Overrides struct {
	Model         string // "模型 ID" 或 "服务商 ID/模型 ID"
	API           string
	BaseURL       string
	ThinkingLevel ai.ThinkingLevel
	MaxTokens     int
}

// cliProviderID 是 -base-url / -api 临时组成的服务商，只在这次启动里存在，不写进文件。
const cliProviderID = "cli"

// ThinkingLevels 是可选的思考强度。
var ThinkingLevels = []ai.ThinkingLevel{ai.ThinkingOff, ai.ThinkingLow, ai.ThinkingMedium, ai.ThinkingHigh, ai.ThinkingXHigh}

func validThinking(l ai.ThinkingLevel) bool { return slices.Contains(ThinkingLevels, l) }

// Store 是内存里的当前设置，加上它对应的文件。可以在多个 goroutine 里使用。
type Store struct {
	path      string
	ov        Overrides
	overrides []string // 这次启动用到的命令行参数（显示在设置页面上）

	mu    sync.Mutex
	saved Settings  // 设置文件的内容（迁移后的新格式）
	cli   *Provider // -base-url / -api 临时组成的服务商
}

// DefaultPath 返回设置文件的默认位置：<用户配置目录>/gopi/settings.json。
func DefaultPath() (string, error) {
	dir, err := os.UserConfigDir()
	if err != nil {
		return "", err
	}
	return filepath.Join(dir, "gopi", "settings.json"), nil
}

// Load 读取设置文件（不存在不算错误），再叠加命令行参数。
func Load(path string, ov Overrides) (*Store, error) {
	s := &Store{path: path, ov: ov}
	for _, f := range []struct {
		flag string
		set  bool
	}{
		{"-model", ov.Model != ""}, {"-api", ov.API != ""}, {"-base-url", ov.BaseURL != ""},
		{"-effort", ov.ThinkingLevel != ""}, {"-max-tokens", ov.MaxTokens != 0},
	} {
		if f.set {
			s.overrides = append(s.overrides, f.flag)
		}
	}

	if err := s.reloadLocked(); err != nil {
		return nil, err
	}
	if ov.ThinkingLevel != "" && !validThinking(ov.ThinkingLevel) {
		return nil, fmt.Errorf("不认识的思考强度 %q", ov.ThinkingLevel)
	}
	if ov.Model != "" && s.cli == nil {
		if _, _, ok := s.findLocked(ov.Model); !ok {
			return nil, fmt.Errorf("-model %s：设置里没有这个模型（可以写成 服务商ID/模型ID，或者同时给 -base-url 临时指定接口）", ov.Model)
		}
	}
	return s, nil
}

// reloadLocked 在同一次读取中重建磁盘设置和命令行覆盖，失败时不发布半份配置。
func (s *Store) reloadLocked() error {
	path := s.path
	next := Store{ov: s.ov}
	data, err := os.ReadFile(path)
	switch {
	case errors.Is(err, fs.ErrNotExist):
	case err != nil:
		return err
	default:
		if next.saved, err = parseFile(data); err != nil {
			return fmt.Errorf("设置文件 %s 格式不对：%w", path, err)
		}
	}
	// 未配置时才引入环境变量。显式空对象表示用户删除了最后一个服务商。
	if next.saved.Providers == nil {
		p := envProvider()
		next.saved.Providers = Providers{p}
		if next.saved.DefaultProvider == "" {
			next.saved.DefaultProvider, next.saved.DefaultModel = p.ID, p.Models[0].ID
		}
	}

	if s.ov.API != "" || s.ov.BaseURL != "" {
		p, err := next.cliProvider()
		if err != nil {
			return err
		}
		next.cli = &p
	}
	s.saved, s.cli = next.saved, next.cli
	return nil
}

// cliProvider 用 -api / -base-url / -model 临时组成一个服务商。key 借用设置里接口地址相同的服务商的，
// 没有的话读环境变量 ANTHROPIC_API_KEY（和以前的单模型设置一样）。
func (s *Store) cliProvider() (Provider, error) {
	api := s.ov.API
	if api == "" {
		api = ai.APIAnthropicMessages
	}
	base := strings.TrimRight(s.ov.BaseURL, "/")
	if base == "" {
		base = defaultBaseURL(api)
	}
	p := Provider{ID: cliProviderID, Name: "命令行参数", API: api, BaseURL: base, APIKey: "$ANTHROPIC_API_KEY"}
	model := Model{ID: s.ov.Model, Reasoning: true}
	for _, q := range s.saved.Providers {
		if strings.TrimRight(q.BaseURL, "/") != base {
			continue
		}
		p.APIKey = q.APIKey
		if m, ok := q.Model(model.ID); ok {
			model = m
		}
		break
	}
	if model.ID == "" {
		model.ID = s.saved.DefaultModel
	}
	if model.ID == "" {
		model.ID = "claude-opus-5-5"
	}
	p.Models = []Model{model}
	return p, p.validate()
}

// envProvider 是设置文件里还没有服务商时的起点：ANTHROPIC_BASE_URL、ANTHROPIC_API_KEY、GOPI_MODEL。
func envProvider() Provider {
	base := strings.TrimRight(envOr("ANTHROPIC_BASE_URL", "https://api.anthropic.com"), "/")
	id := idFromURL(base)
	return Provider{
		ID: id, Name: nameFor(id), API: ai.APIAnthropicMessages, BaseURL: base, APIKey: "$ANTHROPIC_API_KEY",
		// 窗口不写，用 pi 的默认值（以前写死 200000，和设置页面新建模型时的默认值不一致）。
		// 官方的 Anthropic 端点上的 Claude 能看图；兼容端点（例如 DeepSeek）不一定，按 pi 的默认只收文字。
		Models: []Model{{ID: envOr("GOPI_MODEL", "claude-opus-5-5"), Reasoning: true, MaxTokens: DefaultMaxTokens, Input: envInput(id)}},
	}
}

// envInput 是环境变量组成的模型能接受的输入：官方 Anthropic 端点能看图，其余的按 pi 的默认只收文字。
func envInput(id string) []string {
	if id == "anthropic" {
		return []string{"text", "image"}
	}
	return nil
}

func defaultBaseURL(api string) string {
	if api == ai.APIOpenAIResponses {
		return "https://api.openai.com/v1"
	}
	return strings.TrimRight(envOr("ANTHROPIC_BASE_URL", "https://api.anthropic.com"), "/")
}

// providersLocked 是当前可用的全部服务商：文件里的，加上命令行临时组成的。
func (s *Store) providersLocked() Providers {
	ps := slices.Clone(s.saved.Providers)
	if s.cli != nil {
		ps = append(ps, *s.cli)
	}
	return ps
}

// findLocked 按 "服务商ID/模型ID" 或单独的模型 ID 找模型（模型 ID 本身可以带 /，所以先试前一种）。
func (s *Store) findLocked(ref string) (Provider, Model, bool) {
	ps := s.providersLocked()
	if pid, mid, ok := strings.Cut(ref, "/"); ok {
		if p, ok := ps.Get(pid); ok {
			if m, ok := p.Model(mid); ok {
				return p, m, true
			}
		}
	}
	for _, p := range ps {
		if m, ok := p.Model(ref); ok {
			return p, m, true
		}
	}
	return Provider{}, Model{}, false
}

// defaultLocked 返回默认的模型和思考强度。优先级：命令行 > 设置文件 > 第一个有模型的服务商。
func (s *Store) defaultLocked() Choice {
	c := Choice{Provider: s.saved.DefaultProvider, Model: s.saved.DefaultModel, ThinkingLevel: s.saved.DefaultThinkingLevel}
	if s.cli != nil {
		c.Provider, c.Model = cliProviderID, s.cli.Models[0].ID
	} else if s.ov.Model != "" {
		if p, m, ok := s.findLocked(s.ov.Model); ok {
			c.Provider, c.Model = p.ID, m.ID
		}
	}
	if s.ov.ThinkingLevel != "" {
		c.ThinkingLevel = s.ov.ThinkingLevel
	}
	if !validThinking(c.ThinkingLevel) {
		c.ThinkingLevel = ai.ThinkingLow
	}
	if !s.existsLocked(c) {
		c.Provider, c.Model = "", ""
		for _, p := range s.providersLocked() {
			if len(p.Models) > 0 {
				c.Provider, c.Model = p.ID, p.Models[0].ID
				break
			}
		}
	}
	return c
}

func (s *Store) existsLocked(c Choice) bool {
	p, ok := s.providersLocked().Get(c.Provider)
	if !ok {
		return false
	}
	_, ok = p.Model(c.Model)
	return ok
}

// Default 返回默认的模型和思考强度（新会话用它）。
func (s *Store) Default() Choice {
	s.mu.Lock()
	defer s.mu.Unlock()
	_ = s.reloadLocked()

	return s.defaultLocked()
}

// Exists 报告 c 指的模型现在还在不在设置里。
func (s *Store) Exists(c Choice) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	_ = s.reloadLocked()

	return s.existsLocked(c)
}

// ErrNoModel 表示设置里一个模型都没有。
var ErrNoModel = errors.New("还没有配置任何模型：打开「设置」添加一个模型服务商")

// Resolve 查出 c 指的模型；c 的模型不存在（被删了、或者是空的）时用默认模型。
// 返回的思考强度已经按模型能力调整过：不支持思考的模型一律 off（pi 的 clamp）。
func (s *Store) Resolve(c Choice) (Resolved, ai.ThinkingLevel, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if err := s.reloadLocked(); err != nil {
		return Resolved{}, "", err
	}

	def := s.defaultLocked()
	if !s.existsLocked(c) {
		c.Provider, c.Model = def.Provider, def.Model
	}
	if !validThinking(c.ThinkingLevel) {
		c.ThinkingLevel = def.ThinkingLevel
	}
	p, ok := s.providersLocked().Get(c.Provider)
	if !ok {
		return Resolved{}, "", ErrNoModel
	}
	m, _ := p.Model(c.Model)
	if s.ov.MaxTokens > 0 {
		m.MaxTokens = s.ov.MaxTokens
	}
	key, err := resolveKey(p.APIKey)
	if err != nil {
		return Resolved{}, "", fmt.Errorf("服务商 %s 的 API key：%w", p.DisplayName(), err)
	}
	level := c.ThinkingLevel
	if !m.Reasoning {
		level = ai.ThinkingOff
	}
	return Resolved{ProviderID: p.ID, ProviderName: p.DisplayName(), API: p.API, BaseURL: p.BaseURL, Key: key, Model: m}, level, nil
}

// ProviderKey 返回某个服务商展开后的 key（桌面端设置页"从接口获取模型列表"用）。
func (s *Store) ProviderKey(id string) (string, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if err := s.reloadLocked(); err != nil {
		return "", err
	}

	p, ok := s.providersLocked().Get(id)
	if !ok {
		return "", nil
	}
	return resolveKey(p.APIKey)
}

// Public 是给浏览器看的设置：不含 key 本身，只告诉它有没有 key、key 的首尾几位（方便确认是哪一个）、
// key 是不是从环境变量来的。key 一旦交给浏览器，页面上的任何脚本都能读到，所以永远不回传。
type Public struct {
	Path                 string           `json:"path"`
	Overrides            []string         `json:"overrides,omitempty"`
	DefaultProvider      string           `json:"defaultProvider"`
	DefaultModel         string           `json:"defaultModel"`
	DefaultThinkingLevel ai.ThinkingLevel `json:"defaultThinkingLevel"`
	Providers            []PublicProvider `json:"providers"`
	AutoCompaction       bool             `json:"autoCompaction"`
	AutoRetry            bool             `json:"autoRetry"`
	SystemPrompt         string           `json:"systemPrompt"`
	ApprovalMode         string           `json:"approvalMode"`
}

// PublicProvider 是一个服务商给浏览器看的样子。Models 里的上下文窗口和最大输出已经填上默认值。
type PublicProvider struct {
	ID         string  `json:"id"`
	Name       string  `json:"name"`
	API        string  `json:"api"`
	BaseURL    string  `json:"baseUrl"`
	Models     []Model `json:"models"`
	HasAPIKey  bool    `json:"hasApiKey"`
	APIKeyHint string  `json:"apiKeyHint,omitempty"`
	APIKeyEnv  string  `json:"apiKeyEnv,omitempty"` // key 写成 "$变量名" 时的变量名（不是秘密）
	KeyError   string  `json:"keyError,omitempty"`
	Transient  bool    `json:"transient,omitempty"` // 命令行临时组成的，不能在页面上修改
}

// Public 返回给浏览器看的设置。
func (s *Store) Public() Public {
	s.mu.Lock()
	defer s.mu.Unlock()
	reloadErr := s.reloadLocked()
	def := s.defaultLocked()
	out := Public{Path: s.path, Overrides: s.overrides, DefaultProvider: def.Provider, DefaultModel: def.Model, DefaultThinkingLevel: def.ThinkingLevel,
		AutoCompaction: s.saved.Compaction.on(), AutoRetry: s.saved.Retry.on(), SystemPrompt: s.saved.SystemPrompt, ApprovalMode: normalizeApprovalMode(s.saved.ApprovalMode)}
	if reloadErr != nil {
		out.ApprovalMode = ApprovalModeDefault
	}
	for _, p := range s.providersLocked() {
		pp := PublicProvider{ID: p.ID, Name: p.DisplayName(), API: p.API, BaseURL: p.BaseURL, Transient: p.ID == cliProviderID, APIKeyEnv: envName(p.APIKey)}
		for _, m := range p.Models {
			m.ContextWindow, m.MaxTokens, m.Input = m.Window(), m.OutputLimit(), m.InputTypes()
			pp.Models = append(pp.Models, m)
		}
		if pp.Models == nil {
			pp.Models = []Model{}
		}
		key, err := resolveKey(p.APIKey)
		if err != nil {
			pp.KeyError = err.Error()
		}
		pp.HasAPIKey, pp.APIKeyHint = key != "", keyHint(key)
		out.Providers = append(out.Providers, pp)
	}
	return out
}

// CheckWritable 检查 设置文件所在目录能否创建用于替换的临时文件。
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

// DefaultsUpdate 修改默认模型和思考强度；nil 字段不改。
type DefaultsUpdate struct {
	DefaultProvider      *string           `json:"defaultProvider"`
	DefaultModel         *string           `json:"defaultModel"`
	DefaultThinkingLevel *ai.ThinkingLevel `json:"defaultThinkingLevel"`
	AutoCompaction       *bool             `json:"autoCompaction"`
	AutoRetry            *bool             `json:"autoRetry"`
	SystemPrompt         *string           `json:"systemPrompt"`
	ApprovalMode         *string           `json:"approvalMode"`
}

// SetDefaults 改默认模型和思考强度（pi 的 setDefaultModelAndProvider / setDefaultThinkingLevel），
// 以及自动压缩、自动重试的开关（pi 的 setCompactionEnabled / setRetryEnabled）。
func (s *Store) SetDefaults(u DefaultsUpdate) error {
	return s.update(func(next *Settings) error {
		if u.DefaultProvider != nil {
			next.DefaultProvider = *u.DefaultProvider
		}
		if u.DefaultModel != nil {
			next.DefaultModel = *u.DefaultModel
		}
		if u.DefaultThinkingLevel != nil {
			next.DefaultThinkingLevel = *u.DefaultThinkingLevel
		}
		if u.AutoCompaction != nil {
			next.Compaction = &Toggle{Enabled: u.AutoCompaction}
		}
		if u.AutoRetry != nil {
			next.Retry = &Toggle{Enabled: u.AutoRetry}
		}
		if u.SystemPrompt != nil {
			next.SystemPrompt = strings.TrimSpace(*u.SystemPrompt)
		}
		if u.ApprovalMode != nil {
			m := strings.ToLower(strings.TrimSpace(*u.ApprovalMode))
			switch m {
			case "", ApprovalModeDefault:
				next.ApprovalMode = ApprovalModeDefault
			case ApprovalModeTurbo:
				next.ApprovalMode = ApprovalModeTurbo
			default:
				return fmt.Errorf("不认识的审批模式 %q（可选 %s 或 %s）", *u.ApprovalMode, ApprovalModeDefault, ApprovalModeTurbo)
			}
		}
		// 明确指定的默认模型必须存在（update 里的 fixDefaults 只为删除服务商之类的情况兜底，不能把写错的值悄悄换掉）。
		if u.DefaultProvider != nil || u.DefaultModel != nil {
			p, ok := next.Providers.Get(next.DefaultProvider)
			if !ok {
				return fmt.Errorf("没有 ID 为 %q 的服务商", next.DefaultProvider)
			}
			if _, ok := p.Model(next.DefaultModel); !ok {
				return fmt.Errorf("服务商 %s 下面没有模型 %q", p.DisplayName(), next.DefaultModel)
			}
		}
		return nil
	})
}

// ProviderUpdate 是设置页面提交的一个服务商。APIKey 为空表示不改（新建时表示没有 key），ClearAPIKey 才是删除。
type ProviderUpdate struct {
	Name        string  `json:"name"`
	API         string  `json:"api"`
	BaseURL     string  `json:"baseUrl"`
	APIKey      string  `json:"apiKey"`
	ClearAPIKey bool    `json:"clearApiKey"`
	Models      []Model `json:"models"`
}

// PutProvider 新建或整个替换一个服务商（服务商 ID 创建后不能改）。
func (s *Store) PutProvider(id string, u ProviderUpdate) error {
	if id == cliProviderID {
		return errors.New(`"cli" 是命令行参数临时组成的服务商，换一个 ID`)
	}
	return s.update(func(next *Settings) error {
		p := Provider{ID: id, Name: strings.TrimSpace(u.Name), API: strings.TrimSpace(u.API), BaseURL: strings.TrimRight(strings.TrimSpace(u.BaseURL), "/")}
		for _, m := range u.Models {
			m.ID, m.Name = strings.TrimSpace(m.ID), strings.TrimSpace(m.Name)
			p.Models = append(p.Models, m)
		}
		i := slices.IndexFunc(next.Providers, func(q Provider) bool { return q.ID == id })
		if i >= 0 {
			p.APIKey = next.Providers[i].APIKey
		}
		switch {
		case u.ClearAPIKey:
			p.APIKey = ""
		case strings.TrimSpace(u.APIKey) != "":
			p.APIKey = strings.TrimSpace(u.APIKey)
		}
		if i >= 0 {
			next.Providers[i] = p
		} else {
			next.Providers = append(next.Providers, p)
		}
		return nil
	})
}

// DeleteProvider 删除一个服务商。默认模型在它下面时，默认值换成剩下的第一个模型。
func (s *Store) DeleteProvider(id string) error {
	return s.update(func(next *Settings) error {
		i := slices.IndexFunc(next.Providers, func(q Provider) bool { return q.ID == id })
		if i < 0 {
			return fmt.Errorf("没有 ID 为 %q 的服务商", id)
		}
		next.Providers = slices.Delete(next.Providers, i, i+1)
		return nil
	})
}

// update 在 saved 的副本上做修改，校验，写文件，成功后才换上新值：校验或写文件失败时什么都不改。
func (s *Store) update(change func(next *Settings) error) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	// 锁住独立文件，替换 settings.json 时锁仍有效。
	if err := os.MkdirAll(filepath.Dir(s.path), 0700); err != nil {
		return err
	}
	lock, err := os.OpenFile(s.path+".lock", os.O_CREATE|os.O_RDWR, 0600)
	if err != nil {
		return err
	}
	defer lock.Close()
	if err := filelock.Exclusive(lock, true); err != nil {
		return err
	}
	if err := s.reloadLocked(); err != nil {
		return err
	}
	next := s.saved
	next.Providers = slices.Clone(s.saved.Providers)
	if err := change(&next); err != nil {
		return err
	}
	fixDefaults(&next)
	if err := next.Validate(); err != nil {
		return err
	}
	if err := writeFile(s.path, next); err != nil {
		return fmt.Errorf("保存设置文件失败：%w", err)
	}
	s.saved = next
	if s.cli != nil { // 命令行的临时服务商借用的 key 可能变了
		if p, err := s.cliProvider(); err == nil {
			s.cli = &p
		}
	}
	return nil
}

// fixDefaults：默认模型被删掉了（或者从来没设过）时，换成第一个有模型的服务商的第一个模型。
func fixDefaults(st *Settings) {
	if p, ok := st.Providers.Get(st.DefaultProvider); ok {
		if _, ok := p.Model(st.DefaultModel); ok {
			return
		}
	}
	st.DefaultProvider, st.DefaultModel = "", ""
	for _, p := range st.Providers {
		if len(p.Models) > 0 {
			st.DefaultProvider, st.DefaultModel = p.ID, p.Models[0].ID
			return
		}
	}
}

// Validate 检查设置是否可用，错误信息直接显示给用户。
func (st Settings) Validate() error {
	seen := map[string]bool{}
	for _, p := range st.Providers {
		if seen[p.ID] {
			return fmt.Errorf("服务商 ID %q 重复了", p.ID)
		}
		seen[p.ID] = true
		if err := p.validate(); err != nil {
			return err
		}
	}
	if st.DefaultThinkingLevel != "" && !validThinking(st.DefaultThinkingLevel) {
		return fmt.Errorf("不认识的思考强度 %q", st.DefaultThinkingLevel)
	}
	if st.DefaultProvider != "" {
		p, ok := st.Providers.Get(st.DefaultProvider)
		if !ok {
			return fmt.Errorf("默认模型所在的服务商 %q 不存在", st.DefaultProvider)
		}
		if _, ok := p.Model(st.DefaultModel); !ok {
			return fmt.Errorf("服务商 %s 下面没有模型 %q", p.DisplayName(), st.DefaultModel)
		}
	}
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
	f, err := os.CreateTemp(filepath.Dir(path), ".settings-*")
	if err != nil {
		return err
	}
	tmp := f.Name()
	defer os.Remove(tmp)
	_, err = f.Write(append(data, '\n'))
	if err := errors.Join(err, f.Close()); err != nil {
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
