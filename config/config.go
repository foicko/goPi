package config

import (
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"sync"
	"time"

	"gopi/ai"
	"gopi/internal/filelock"
	"gopi/internal/storage"
)

type Settings struct {
	DefaultProvider      string           `json:"defaultProvider,omitempty"`
	DefaultModel         string           `json:"defaultModel,omitempty"`
	DefaultThinkingLevel ai.ThinkingLevel `json:"defaultThinkingLevel,omitempty"`
	Providers            Providers        `json:"providers"`
	Compaction           *Toggle          `json:"compaction,omitempty"`
	Retry                *Toggle          `json:"retry,omitempty"`
	SessionTitles        *Toggle          `json:"sessionTitles,omitempty"`
	SystemPrompt         string           `json:"systemPrompt,omitempty"`
	ApprovalMode         string           `json:"approvalMode,omitempty"`
}

const (
	ApprovalModeDefault  = "default"
	ApprovalModeAutoEdit = "auto_edit"
	ApprovalModeTurbo    = "turbo"
)

func normalizeApprovalMode(m string) string {
	switch m = strings.ToLower(strings.TrimSpace(m)); m {
	case ApprovalModeTurbo, ApprovalModeAutoEdit:
		return m
	}
	return ApprovalModeDefault
}

type Toggle struct {
	Enabled *bool `json:"enabled,omitempty"`
}

func (t *Toggle) on() bool { return t == nil || t.Enabled == nil || *t.Enabled }

func (s *Store) AutoCompaction() bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	_ = s.reloadLocked()

	return s.saved.Compaction.on()
}

func (s *Store) AutoRetry() bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	_ = s.reloadLocked()
	return s.saved.Retry.on()
}

// SessionTitles reports whether new sessions get a generated title.
func (s *Store) SessionTitles() bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	_ = s.reloadLocked()
	return s.saved.SessionTitles.on()
}

func (s *Store) SystemPrompt() string {
	s.mu.Lock()
	defer s.mu.Unlock()
	_ = s.reloadLocked()

	return s.saved.SystemPrompt
}

func (s *Store) ApprovalMode() string {
	s.mu.Lock()
	defer s.mu.Unlock()
	if err := s.reloadLocked(); err != nil {
		return ApprovalModeDefault
	}

	return normalizeApprovalMode(s.saved.ApprovalMode)
}

type Choice struct {
	Provider      string
	Model         string
	ThinkingLevel ai.ThinkingLevel
}

// Resolved is a single settings snapshot for a model run. Never send it over RPC.
type Resolved struct {
	AutoCompaction bool
	AutoRetry      bool
	SystemPrompt   string
	ProviderID     string
	ProviderName   string
	API            string
	BaseURL        string
	Key            string
	Model          Model
}

type Overrides struct {
	Model         string
	API           string
	BaseURL       string
	ThinkingLevel ai.ThinkingLevel
	MaxTokens     int
}

const cliProviderID = "cli"

var ThinkingLevels = []ai.ThinkingLevel{ai.ThinkingOff, ai.ThinkingLow, ai.ThinkingMedium, ai.ThinkingHigh, ai.ThinkingXHigh}

func validThinking(l ai.ThinkingLevel) bool { return slices.Contains(ThinkingLevels, l) }

type statCache struct {
	valid    bool
	size     int64
	modTime  time.Time
	loadedAt time.Time
}

type Store struct {
	path      string
	ov        Overrides
	overrides []string

	mu    sync.Mutex
	saved Settings
	cli   *Provider
	cache statCache
}

func DefaultPath() (string, error) {
	dir, err := storage.Root()
	if err != nil {
		return "", err
	}
	return filepath.Join(dir, "settings.json"), nil
}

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

func lockSettings(path string) (*os.File, error) {
	lock, err := os.OpenFile(path+".lock", os.O_CREATE|os.O_RDWR, 0600)
	if err != nil {
		return nil, err
	}
	if err = filelock.Exclusive(lock, true); err != nil {
		lock.Close()
		return nil, err
	}
	return lock, nil
}

// On Windows even a short-lived reader can prevent atomic replacement.
// The writer already holds the same lock across its read-modify-write.
func (s *Store) reloadLocked() error {
	info, statErr := os.Stat(s.path)
	if errors.Is(statErr, fs.ErrNotExist) {
		s.cache = statCache{}
		return s.loadSnapshot(nil, statErr)
	}
	// Skip locking and reparsing when the file's size and mtime match and
	// the previous load happened well after mtime (avoids racy same-tick writes).
	if statErr == nil && s.cache.valid &&
		info.Size() == s.cache.size &&
		info.ModTime().Equal(s.cache.modTime) &&
		s.cache.loadedAt.Sub(info.ModTime()) >= time.Second {
		return nil
	}
	if runtime.GOOS == "windows" {
		lock, err := lockSettings(s.path)
		if err == nil {
			defer lock.Close()
		} else if !errors.Is(err, fs.ErrPermission) {
			return err
		}
	}
	info, _ = os.Stat(s.path)
	data, err := os.ReadFile(s.path)
	if err := s.loadSnapshot(data, err); err != nil {
		s.cache = statCache{}
		return err
	}
	if info != nil {
		s.cache = statCache{valid: true, size: info.Size(), modTime: info.ModTime(), loadedAt: time.Now()}
	} else {
		s.cache = statCache{}
	}
	return nil
}

func (s *Store) loadSnapshot(data []byte, err error) error {
	path := s.path
	next := Store{ov: s.ov}
	switch {
	case errors.Is(err, fs.ErrNotExist):
	case err != nil:
		return err
	default:
		if next.saved, err = parseFile(data); err != nil {
			return fmt.Errorf("设置文件 %s 格式不对：%w", path, err)
		}
	}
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
	if api == ai.APIOpenAIResponses {
		p.APIKey = "$OPENAI_API_KEY"
	}
	model := Model{ID: s.ov.Model, Reasoning: true}
	for _, q := range s.saved.Providers {
		if strings.TrimRight(q.BaseURL, "/") != base {
			continue
		}
		p.APIKey = q.APIKey
		if model.ID == "" && api == ai.APIOpenAIResponses && len(q.Models) > 0 {
			model.ID = q.Models[0].ID
		}
		if m, ok := q.Model(model.ID); ok {
			model = m
		}
		break
	}
	if model.ID == "" {
		if api == ai.APIOpenAIResponses {
			return Provider{}, errors.New("使用 openai-responses 时请用 -model 指定模型")
		}
		model.ID = s.saved.DefaultModel
	}
	if model.ID == "" {
		model.ID = "claude-opus-5-5"
	}
	p.Models = []Model{model}
	return p, p.validate()
}

func envProvider() Provider {
	base := strings.TrimRight(envOr("ANTHROPIC_BASE_URL", "https://api.anthropic.com"), "/")
	id := idFromURL(base)
	return Provider{
		ID: id, Name: nameFor(id), API: ai.APIAnthropicMessages, BaseURL: base, APIKey: "$ANTHROPIC_API_KEY",
		Models: []Model{{ID: envOr("GOPI_MODEL", "claude-opus-5-5"), Reasoning: true, MaxTokens: DefaultMaxTokens}},
	}
}

func defaultBaseURL(api string) string {
	if api == ai.APIOpenAIResponses {
		return strings.TrimRight(envOr("OPENAI_BASE_URL", "https://api.openai.com/v1"), "/")
	}
	return strings.TrimRight(envOr("ANTHROPIC_BASE_URL", "https://api.anthropic.com"), "/")
}

func (s *Store) providersLocked() Providers {
	ps := slices.Clone(s.saved.Providers)
	if s.cli != nil {
		ps = append(ps, *s.cli)
	}
	return ps
}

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

func (s *Store) Default() Choice {
	s.mu.Lock()
	defer s.mu.Unlock()
	_ = s.reloadLocked()

	return s.defaultLocked()
}

func (s *Store) Exists(c Choice) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	_ = s.reloadLocked()

	return s.existsLocked(c)
}

var ErrNoModel = errors.New("还没有配置任何模型：打开「设置」添加一个模型服务商")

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
	return Resolved{
		ProviderID: p.ID, ProviderName: p.DisplayName(), API: p.API, BaseURL: p.BaseURL, Key: key, Model: m,
		AutoCompaction: s.saved.Compaction.on(), AutoRetry: s.saved.Retry.on(), SystemPrompt: s.saved.SystemPrompt,
	}, level, nil
}

func (s *Store) DiscoveryKey(id, api, base, raw string) (string, error) {
	target := Provider{ID: "discovery", API: api, BaseURL: base}
	if err := target.validate(); err != nil {
		return "", err
	}
	if key := strings.TrimSpace(raw); key != "" {
		return resolveKey(key)
	}

	s.mu.Lock()
	defer s.mu.Unlock()
	if err := s.reloadLocked(); err != nil {
		return "", err
	}

	p, ok := s.providersLocked().Get(id)
	if !ok {
		return "", nil
	}
	if err := p.checkEndpoint(target); err != nil {
		return "", err
	}
	return resolveKey(p.APIKey)
}

type Public struct {
	Path                 string           `json:"path"`
	Overrides            []string         `json:"overrides,omitempty"`
	DefaultProvider      string           `json:"defaultProvider"`
	DefaultModel         string           `json:"defaultModel"`
	DefaultThinkingLevel ai.ThinkingLevel `json:"defaultThinkingLevel"`
	Providers            []PublicProvider `json:"providers"`
	AutoCompaction       bool             `json:"autoCompaction"`
	AutoRetry            bool             `json:"autoRetry"`
	SessionTitles        bool             `json:"sessionTitles"`
	SystemPrompt         string           `json:"systemPrompt"`
	ApprovalMode         string           `json:"approvalMode"`
	LoadError            string           `json:"loadError,omitempty"`
}

type PublicProvider struct {
	ID         string  `json:"id"`
	Name       string  `json:"name"`
	API        string  `json:"api"`
	BaseURL    string  `json:"baseUrl"`
	Models     []Model `json:"models"`
	HasAPIKey  bool    `json:"hasApiKey"`
	APIKeyHint string  `json:"apiKeyHint,omitempty"`
	APIKeyEnv  string  `json:"apiKeyEnv,omitempty"`
	KeyError   string  `json:"keyError,omitempty"`
	Transient  bool    `json:"transient,omitempty"`
}

func (s *Store) Public() Public {
	s.mu.Lock()
	defer s.mu.Unlock()
	reloadErr := s.reloadLocked()
	def := s.defaultLocked()
	out := Public{Providers: []PublicProvider{}, Path: s.path, Overrides: s.overrides, DefaultProvider: def.Provider, DefaultModel: def.Model, DefaultThinkingLevel: def.ThinkingLevel,
		AutoCompaction: s.saved.Compaction.on(), AutoRetry: s.saved.Retry.on(), SessionTitles: s.saved.SessionTitles.on(),
		SystemPrompt: s.saved.SystemPrompt, ApprovalMode: normalizeApprovalMode(s.saved.ApprovalMode)}
	if reloadErr != nil {
		out.ApprovalMode = ApprovalModeDefault
		out.LoadError = reloadErr.Error()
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

type DefaultsUpdate struct {
	DefaultProvider      *string           `json:"defaultProvider"`
	DefaultModel         *string           `json:"defaultModel"`
	DefaultThinkingLevel *ai.ThinkingLevel `json:"defaultThinkingLevel"`
	AutoCompaction       *bool             `json:"autoCompaction"`
	AutoRetry            *bool             `json:"autoRetry"`
	SessionTitles        *bool             `json:"sessionTitles"`
	SystemPrompt         *string           `json:"systemPrompt"`
	ApprovalMode         *string           `json:"approvalMode"`
}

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
		if u.SessionTitles != nil {
			next.SessionTitles = &Toggle{Enabled: u.SessionTitles}
		}
		if u.SystemPrompt != nil {
			next.SystemPrompt = strings.TrimSpace(*u.SystemPrompt)
		}
		if u.ApprovalMode != nil {
			m := strings.ToLower(strings.TrimSpace(*u.ApprovalMode))
			switch m {
			case "", ApprovalModeDefault:
				next.ApprovalMode = ApprovalModeDefault
			case ApprovalModeTurbo, ApprovalModeAutoEdit:
				next.ApprovalMode = m
			default:
				return fmt.Errorf("不认识的审批模式 %q（可选 %s、%s 或 %s）", *u.ApprovalMode, ApprovalModeDefault, ApprovalModeAutoEdit, ApprovalModeTurbo)
			}
		}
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

type ProviderUpdate struct {
	Name        string  `json:"name"`
	API         string  `json:"api"`
	BaseURL     string  `json:"baseUrl"`
	APIKey      string  `json:"apiKey"`
	ClearAPIKey bool    `json:"clearApiKey"`
	Models      []Model `json:"models"`
}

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
		if !u.ClearAPIKey {
			p.APIKey = strings.TrimSpace(u.APIKey)
			if i >= 0 && p.APIKey == "" {
				old := next.Providers[i]
				if err := old.checkOrigin(p); err != nil {
					return err
				}
				p.APIKey = old.APIKey
			}
		}
		if i >= 0 {
			next.Providers[i] = p
		} else {
			next.Providers = append(next.Providers, p)
		}
		return nil
	})
}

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

func (s *Store) update(change func(next *Settings) error) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if err := os.MkdirAll(filepath.Dir(s.path), 0700); err != nil {
		return err
	}
	lock, err := lockSettings(s.path)
	if err != nil {
		return err
	}
	defer lock.Close()
	if err := s.loadSnapshot(os.ReadFile(s.path)); err != nil {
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
	if info, err := os.Stat(s.path); err == nil {
		s.cache = statCache{valid: true, size: info.Size(), modTime: info.ModTime(), loadedAt: time.Now()}
	} else {
		s.cache = statCache{}
	}
	if s.cli != nil {
		if p, err := s.cliProvider(); err == nil {
			s.cli = &p
		}
	}
	return nil
}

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
	if err := errors.Join(err, f.Sync(), f.Close()); err != nil {
		return err
	}
	return os.Rename(tmp, path)
}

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
