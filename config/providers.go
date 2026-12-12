package config

// 服务商和模型：类型、校验、key 的写法、设置文件的 JSON 形状，以及旧格式的迁移。
//
//	Provider / Model     ← pi models.json 里 providers.<id> 和 models[] 的子集（name、api、baseUrl、apiKey；
//	                       id、name、reasoning、input、contextWindow、maxTokens）
//	resolveKey           ← pi 解析 apiKey 的规则：字面值、"$NAME" / "${NAME}" 读环境变量、"$$" / "$!" 转义。
//	                       pi 还支持 "!命令"（用命令的输出当 key），goPi 不支持，见 resolveKey 的注释
//	Providers 的 JSON    ← pi 的 providers 是以服务商 ID 为键的对象；goPi 按文件里的顺序读写，
//	                       设置页面上的顺序就是用户添加的顺序
//	parseFile / migrate  ← goPi 自己的：把旧版本的单模型设置转换成一个服务商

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

// pi 的默认值（models-configuration.md：contextWindow 128000，maxTokens 16384）。
const (
	DefaultContextWindow = 128000
	DefaultMaxTokens     = 16384
)

// Model 是服务商下面的一个模型。ContextWindow / MaxTokens 为 0 时用默认值。
type Model struct {
	ID            string `json:"id"`
	Name          string `json:"name,omitempty"`
	Reasoning     bool   `json:"reasoning,omitempty"` // 是否接受思考参数（pi 的 Model.reasoning，默认 false）
	ContextWindow int    `json:"contextWindow,omitempty"`
	MaxTokens     int    `json:"maxTokens,omitempty"`
	// Input 是模型接受的输入（pi 的 input："text"、"image"），不写时和 pi 一样是 ["text"]：
	// 不能看图的模型收到图片会报错，所以要用户明确打开。
	Input []string `json:"input,omitempty"`
}

// InputTypes 返回模型接受的输入类型，没写时是 ["text"]（pi 的默认值）。
func (m Model) InputTypes() []string {
	if len(m.Input) == 0 {
		return []string{"text"}
	}
	return m.Input
}

// Window 返回上下文窗口（决定什么时候自动压缩）。
func (m Model) Window() int {
	if m.ContextWindow > 0 {
		return m.ContextWindow
	}
	return DefaultContextWindow
}

// OutputLimit 返回每次回复的最大输出 token 数。
func (m Model) OutputLimit() int {
	if m.MaxTokens > 0 {
		return m.MaxTokens
	}
	return DefaultMaxTokens
}

// Provider 是一个模型服务商：一个接口地址、一种线上协议、一个 key，下面挂若干模型。
type Provider struct {
	ID      string  `json:"-"` // 设置文件里是 providers 对象的键
	Name    string  `json:"name,omitempty"`
	API     string  `json:"api"`              // anthropic-messages 或 openai-responses
	BaseURL string  `json:"baseUrl"`          // 例如 https://api.deepseek.com/anthropic（Messages）或 https://api.deepseek.com（Responses）
	APIKey  string  `json:"apiKey,omitempty"` // 字面值，或者 "$环境变量名"
	Models  []Model `json:"models"`
}

// DisplayName 返回显示用的名字（没填名字时用 ID）。
func (p Provider) DisplayName() string {
	if p.Name != "" {
		return p.Name
	}
	return p.ID
}

// Model 按 ID 找模型。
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

// Providers 是有顺序的服务商列表。JSON 里是以 ID 为键的对象（pi 的格式），读写都保持文件里的顺序。
type Providers []Provider

// Get 按 ID 找服务商。
func (ps Providers) Get(id string) (Provider, bool) {
	for _, p := range ps {
		if p.ID == id {
			return p, true
		}
	}
	return Provider{}, false
}

// MarshalJSON 按切片的顺序写出对象（map 的键在 Go 里没有顺序，所以不能先转成 map）。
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

// UnmarshalJSON 用 json.Decoder 逐个读键值对，保留文件里的顺序。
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
	if _, err := dec.Token(); err != nil { // 结尾的 }
		return err
	}
	*ps = out
	return nil
}

// legacy 是 2026-11-14 之前的单模型设置文件（一个模型、一个接口地址、一个 key）。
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

// parseFile 读设置文件。旧格式（没有 providers，但有 model / baseUrl / apiKey 等字段）转换成一个服务商；
// 文件本身不在这里改写，下次保存时才写成新格式。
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
		key = "$ANTHROPIC_API_KEY" // 旧版本没写 key 时用的就是这个环境变量
	}
	model := old.Model
	if model == "" {
		model = envOr("GOPI_MODEL", "claude-opus-5-5")
	}
	// 旧版本没写窗口时按 200000 算（那时的默认值）。迁移时写成明确的数字，压缩时机才和迁移前一样；
	// 新建的模型不写窗口时用 pi 的默认值 DefaultContextWindow。
	window := old.ContextWindow
	if window == 0 {
		window = 200000
	}
	id := idFromURL(base)
	return Settings{
		DefaultProvider: id, DefaultModel: model, DefaultThinkingLevel: old.ThinkingLevel,
		Providers: Providers{{
			ID: id, Name: nameFor(id), API: api, BaseURL: base, APIKey: key,
			// 旧版本没写 reasoning 时按支持处理。
			Models: []Model{{ID: model, Reasoning: old.Reasoning == nil || *old.Reasoning, ContextWindow: window, MaxTokens: old.MaxTokens}},
		}},
	}
}

var envKeyPattern = regexp.MustCompile(`^\$(\{([A-Za-z_][A-Za-z0-9_]*)\}|([A-Za-z_][A-Za-z0-9_]*))$`)

// resolveKey 把设置里写的 key 变成真正的 key（pi 的规则）：
//
//	"$NAME" 或 "${NAME}"  读环境变量 NAME（用的时候才读，所以改了环境变量重启 gopi 就生效）
//	"$$…"、"$!…"          转义：去掉开头的 $，剩下的照原样（key 本身以 $ 或 ! 开头时用）
//	"!命令"               pi 会执行这条命令、用它的输出当 key；goPi 不支持（设置文件能被网页改写，
//	                       而网页只隔着一个本地 token，不想让它变成执行任意命令的入口）
//	其他                  字面值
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

// envName 返回 "$NAME" / "${NAME}" 里的变量名；不是这种写法时返回空。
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

// idFromURL 从接口地址猜一个服务商 ID：https://api.deepseek.com/anthropic → deepseek，
// https://api.anthropic.com → anthropic，本机地址 → local。迁移旧设置、用环境变量组成第一个服务商时用。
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

// nameFor 给常见的服务商 ID 一个好看的名字，其余的就用 ID。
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
