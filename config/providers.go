package config

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"net/url"
	"os"
	"regexp"
	"strings"

	"gopi/ai"
)

const (
	DefaultContextWindow = 128000
	DefaultMaxTokens     = 16384
)

type Model struct {
	ID            string   `json:"id"`
	Name          string   `json:"name,omitempty"`
	Reasoning     bool     `json:"reasoning,omitempty"`
	ContextWindow int      `json:"contextWindow,omitempty"`
	MaxTokens     int      `json:"maxTokens,omitempty"`
	Input         []string `json:"input,omitempty"`
}

func (m Model) InputTypes() []string {
	if len(m.Input) == 0 {
		return []string{"text", "image"}
	}
	return m.Input
}

func (m Model) Window() int {
	if m.ContextWindow > 0 {
		return m.ContextWindow
	}
	return DefaultContextWindow
}

func (m Model) OutputLimit() int {
	if m.MaxTokens > 0 {
		return m.MaxTokens
	}
	return DefaultMaxTokens
}

type Provider struct {
	ID      string  `json:"-"`
	Name    string  `json:"name,omitempty"`
	API     string  `json:"api"`
	BaseURL string  `json:"baseUrl"`
	APIKey  string  `json:"apiKey,omitempty"`
	Models  []Model `json:"models"`
}

func (p Provider) DisplayName() string {
	if p.Name != "" {
		return p.Name
	}
	return p.ID
}

func (p Provider) Model(id string) (Model, bool) {
	for _, m := range p.Models {
		if m.ID == id {
			return m, true
		}
	}
	return Model{}, false
}

var providerIDPattern = regexp.MustCompile(`^[a-z0-9][a-z0-9._-]{0,39}$`)

func (p Provider) validate() error {
	if !providerIDPattern.MatchString(p.ID) {
		return fmt.Errorf("服务商 ID %q 只能用小写字母、数字和 . _ -，以字母或数字开头，最长 40 个字符", p.ID)
	}
	name := p.DisplayName()
	if p.API != ai.APIAnthropicMessages && p.API != ai.APIOpenAIResponses {
		return fmt.Errorf("服务商 %s：不认识的接口协议 %q（只支持 %s 和 %s）", name, p.API, ai.APIAnthropicMessages, ai.APIOpenAIResponses)
	}
	u, err := url.Parse(p.BaseURL)
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Hostname() == "" ||
		u.User != nil || u.ForceQuery || u.RawQuery != "" || u.Fragment != "" {
		return fmt.Errorf("服务商 %s：接口地址需要有效的 HTTP 或 HTTPS 主机与路径", name)
	}
	if strings.HasPrefix(p.APIKey, "!") {
		return fmt.Errorf("服务商 %s：goPi 不支持用 \"!命令\" 取 key（pi 支持），请直接填 key 或写成 $环境变量名", name)
	}
	seen := map[string]bool{}
	for _, m := range p.Models {
		if m.ID == "" {
			return fmt.Errorf("服务商 %s：模型 ID 不能为空", name)
		}
		if seen[m.ID] {
			return fmt.Errorf("服务商 %s：模型 %s 重复了", name, m.ID)
		}
		seen[m.ID] = true
		if m.ContextWindow != 0 && (m.ContextWindow < 4096 || m.ContextWindow > 100_000_000) {
			return fmt.Errorf("模型 %s：上下文窗口要在 4096 到 100000000 之间", m.ID)
		}
		if m.MaxTokens != 0 && (m.MaxTokens < 256 || m.MaxTokens > 1_000_000) {
			return fmt.Errorf("模型 %s：最大输出 token 数要在 256 到 1000000 之间", m.ID)
		}
		for _, in := range m.Input {
			if in != "text" && in != "image" {
				return fmt.Errorf("模型 %s：输入类型只能是 text 或 image，不认识 %q", m.ID, in)
			}
		}
		if m.OutputLimit() >= m.Window() {
			return fmt.Errorf("模型 %s：最大输出 token 数要小于上下文窗口", m.ID)
		}
	}
	return nil
}

type Providers []Provider

func (ps Providers) Get(id string) (Provider, bool) {
	for _, p := range ps {
		if p.ID == id {
			return p, true
		}
	}
	return Provider{}, false
}

func (ps Providers) MarshalJSON() ([]byte, error) {
	var b bytes.Buffer
	b.WriteByte('{')
	for i, p := range ps {
		if i > 0 {
			b.WriteByte(',')
		}
		k, err := json.Marshal(p.ID)
		if err != nil {
			return nil, err
		}
		v, err := json.Marshal(p)
		if err != nil {
			return nil, err
		}
		b.Write(k)
		b.WriteByte(':')
		b.Write(v)
	}
	b.WriteByte('}')
	return b.Bytes(), nil
}

func (ps *Providers) UnmarshalJSON(data []byte) error {
	dec := json.NewDecoder(bytes.NewReader(data))
	tok, err := dec.Token()
	if err != nil {
		return err
	}
	if d, ok := tok.(json.Delim); !ok || d != '{' {
		return errors.New("providers 应该是一个对象，键是服务商 ID")
	}
	out := Providers{}
	for dec.More() {
		tok, err := dec.Token()
		if err != nil {
			return err
		}
		id, _ := tok.(string)
		var p Provider
		if err := dec.Decode(&p); err != nil {
			return fmt.Errorf("服务商 %q：%w", id, err)
		}
		p.ID = id
		out = append(out, p)
	}
	if _, err := dec.Token(); err != nil {
		return err
	}
	*ps = out
	return nil
}

type legacy struct {
	Model         string           `json:"model"`
	API           string           `json:"api"`
	BaseURL       string           `json:"baseUrl"`
	APIKey        string           `json:"apiKey"`
	Reasoning     *bool            `json:"reasoning"`
	ThinkingLevel ai.ThinkingLevel `json:"thinkingLevel"`
	MaxTokens     int              `json:"maxTokens"`
	ContextWindow int              `json:"contextWindow"`
}

func parseFile(data []byte) (Settings, error) {
	var st Settings
	if err := json.Unmarshal(data, &st); err != nil {
		return Settings{}, err
	}
	if len(st.Providers) > 0 {
		return st, nil
	}
	var old legacy
	if err := json.Unmarshal(data, &old); err != nil {
		return Settings{}, err
	}
	if old.Model == "" && old.API == "" && old.BaseURL == "" && old.APIKey == "" {
		return st, nil
	}
	return migrate(old), nil
}

func migrate(old legacy) Settings {
	api := old.API
	if api == "" {
		api = ai.APIAnthropicMessages
	}
	base := strings.TrimRight(old.BaseURL, "/")
	if base == "" {
		base = defaultBaseURL(api)
	}
	key := old.APIKey
	if key == "" {
		key = "$ANTHROPIC_API_KEY"
	}
	model := old.Model
	if model == "" {
		model = envOr("GOPI_MODEL", "claude-opus-5-5")
	}
	window := old.ContextWindow
	if window == 0 {
		window = 200000
	}
	id := idFromURL(base)
	return Settings{
		DefaultProvider: id, DefaultModel: model, DefaultThinkingLevel: old.ThinkingLevel,
		Providers: Providers{{
			ID: id, Name: nameFor(id), API: api, BaseURL: base, APIKey: key,
			Models: []Model{{ID: model, Reasoning: old.Reasoning == nil || *old.Reasoning, ContextWindow: window, MaxTokens: old.MaxTokens}},
		}},
	}
}

var envKeyPattern = regexp.MustCompile(`^\$(\{([A-Za-z_][A-Za-z0-9_]*)\}|([A-Za-z_][A-Za-z0-9_]*))$`)

func resolveKey(raw string) (string, error) {
	switch {
	case raw == "":
		return "", nil
	case strings.HasPrefix(raw, "$$"), strings.HasPrefix(raw, "$!"):
		return raw[1:], nil
	case strings.HasPrefix(raw, "!"):
		return "", errors.New(`不支持 "!命令" 形式的 key`)
	}
	if name := envName(raw); name != "" {
		return os.Getenv(name), nil
	}
	return raw, nil
}

func envName(raw string) string {
	m := envKeyPattern.FindStringSubmatch(raw)
	if m == nil {
		return ""
	}
	if m[2] != "" {
		return m[2]
	}
	return m[3]
}

func idFromURL(base string) string {
	u, err := url.Parse(base)
	if err != nil || u.Hostname() == "" {
		return "custom"
	}
	host := strings.ToLower(u.Hostname())
	if host == "localhost" || strings.Count(host, ".") == 3 && strings.Trim(host, "0123456789.") == "" {
		return "local"
	}
	labels := strings.Split(host, ".")
	for len(labels) > 2 && (labels[0] == "api" || labels[0] == "www") {
		labels = labels[1:]
	}
	id := strings.Map(func(r rune) rune {
		if r >= 'a' && r <= 'z' || r >= '0' && r <= '9' || r == '-' {
			return r
		}
		return -1
	}, labels[0])
	if id == "" {
		return "custom"
	}
	return id
}

func nameFor(id string) string {
	switch id {
	case "anthropic":
		return "Anthropic"
	case "deepseek":
		return "DeepSeek"
	case "openai":
		return "OpenAI"
	case "local":
		return "本机"
	}
	return id
}

func (p Provider) checkEndpoint(target Provider) error {
	if p.APIKey != "" && (p.API != target.API || strings.TrimRight(p.BaseURL, "/") != strings.TrimRight(target.BaseURL, "/")) {
		return errors.New("接口地址或协议已更改，请重新填写 API key")
	}
	return nil
}

func (p Provider) checkOrigin(target Provider) error {
	if p.APIKey == "" {
		return nil
	}
	old, err := url.Parse(p.BaseURL)
	if err != nil {
		return err
	}
	next, err := url.Parse(target.BaseURL)
	if err != nil {
		return err
	}
	if old.Scheme != next.Scheme || !strings.EqualFold(old.Host, next.Host) {
		return errors.New("接口主机已更改，请重新填写 API key")
	}
	return nil
}
