package main

// 从设置创建模型和 provider，以及"每个会话用自己选的模型、每次运行前重新读取设置"的包装。
//
// pi 里对应的是 AgentSession 的 setModel / setThinkingLevel（agent-session.ts）：换模型改的是这个会话的
// agent 状态，下一次请求就用新模型，并且记进会话文件；options.persist 为 true 时再存成新会话的默认值。
// goPi 的设置（服务商、key、模型参数）是全局的，可以在设置页面里随时改，所以 settingsRunner 只记住
// "这个会话选了哪个服务商的哪个模型"，每次运行开始时再去设置里查出完整的模型和 key。

import (
	"context"
	"errors"
	"fmt"
	"os"
	"strings"
	"sync"

	"gopi/ai"
	"gopi/ai/providers/anthropic"
	"gopi/ai/providers/openai"
	"gopi/coding"
	"gopi/config"
	"gopi/protocol"
	"gopi/server"
	"gopi/session"
)

// modelFor 把查好的模型变成 ai.Model。
//
// Provider 字段是服务商 ID（和 pi 一样）。ai.TransformMessages 靠 Provider + API + ID 判断历史里的思考块
// 是不是"同一个模型"产生的：换了模型或服务商以后，旧模型带签名的思考块不会再发给新模型（签名对不上会 400）。
// 会话文件里的 model_change 记的也是它，恢复会话时按它找回这个会话用的模型。
func modelFor(r config.Resolved) ai.Model {
	return ai.Model{
		ID:            r.Model.ID,
		API:           r.API,
		Provider:      r.ProviderID,
		BaseURL:       r.BaseURL,
		Reasoning:     r.Model.Reasoning,
		MaxTokens:     r.Model.OutputLimit(),
		ContextWindow: r.Model.Window(),
		Input:         r.Model.InputTypes(),
	}
}

// modelLabel 是界面上显示的模型名："DeepSeek · deepseek-flash"。
func modelLabel(r config.Resolved) string {
	name := r.Model.Name
	if name == "" {
		name = r.Model.ID
	}
	return r.ProviderName + " · " + name
}

// requestKey 是 context 里存 API key 的键。settingsRunner 在每次运行开始时取一次 key 放进 ctx，
// 这次运行的所有请求（包括压缩摘要）都用同一个 key，运行中途改设置不会让前后请求用上不同的 key。
type requestKey struct{}

// settingsProvider 按模型的 API 字段选协议，凭证来自 settingsRunner 为这一轮取得的快照。
// showRaw 为 true 时，把实际发出的请求体打印到 stderr（-raw）。
//
// ai.ProviderFunc 让一个普通函数满足 ai.Provider 接口（和 http.HandlerFunc 是同一个技巧）。
func settingsProvider(showRaw bool) ai.Provider {
	return ai.ProviderFunc(func(ctx context.Context, m ai.Model, conv ai.Context, opts ai.StreamOptions) *ai.EventStream {
		key, _ := ctx.Value(requestKey{}).(string)
		registry := ai.Registry{
			ai.APIAnthropicMessages: &anthropic.Client{APIKey: key},
			ai.APIOpenAIResponses:   &openai.Client{APIKey: key},
		}
		if showRaw {
			prev := opts.OnRequest
			url := strings.TrimRight(m.BaseURL, "/") + "/v1/messages"
			if m.API == ai.APIOpenAIResponses {
				url = openai.Endpoint(m.BaseURL)
			}
			opts.OnRequest = func(body []byte) {
				fmt.Fprintf(os.Stderr, "→ POST %s\n%s\n\n", url, body)
				if prev != nil {
					prev(body)
				}
			}
		}
		return registry.Stream(ctx, m, conv, opts)
	})
}

// noKeyError 是选中的服务商没有 key 时 Run 返回的错误；server 把它放进 agent_settled 的 errorMessage，界面上显示"没能开始"。
func noKeyError(r config.Resolved) error {
	return fmt.Errorf("服务商 %s 还没有 API key：点左下角的「设置」填写", r.ProviderName)
}

// settingsRunner 包住一个 AgentSession，记住这个会话选的模型（choice）。每次 Run 之前按 choice 从设置里查出
// 模型和 key 交给 agent（AgentSession 接着会把变化记进会话文件）。choice 指的模型被删掉时用默认模型。
// server 保证同一个会话一次只跑一个 Run（正在运行时 prompt 返回 409），所以这里改 agent 的状态不会和运行中的循环冲突。
type settingsRunner struct {
	sess       *coding.AgentSession
	store      *config.Store
	loadPrompt func(presetID string) (preamble, custom, appendText string)

	mu     sync.Mutex
	choice config.Choice
}

func newSettingsRunner(sess *coding.AgentSession, store *config.Store, choice config.Choice) *settingsRunner {
	if !store.Exists(choice) {
		def := store.Default()
		choice.Provider, choice.Model = def.Provider, def.Model
		if choice.ThinkingLevel == "" {
			choice.ThinkingLevel = def.ThinkingLevel
		}
	}
	return &settingsRunner{sess: sess, store: store, choice: choice}
}

// resolve 查出这次运行要用的模型、思考强度和 key，并交给 agent。
func (r *settingsRunner) resolve() (config.Resolved, error) {
	r.mu.Lock()
	c := r.choice
	r.mu.Unlock()
	res, level, err := r.store.Resolve(c)
	if err != nil {
		return res, err
	}
	if res.Key == "" {
		return res, noKeyError(res)
	}
	r.sess.Agent().SetModel(modelFor(res))
	r.sess.Agent().SetThinkingLevel(level)
	// 自动压缩和自动重试的开关也在每次运行前从设置里读（pi 的 settingsManager.getCompactionEnabled / getRetryEnabled）。
	r.sess.SetAutoCompactionEnabled(r.store.AutoCompaction())
	r.sess.SetAutoRetryEnabled(r.store.AutoRetry())
	if r.loadPrompt != nil {
		pre, custom, app := r.loadPrompt(r.store.SystemPrompt())
		r.sess.ApplySystemPrompt(pre, custom, app)
	}
	return res, nil
}

func (r *settingsRunner) Run(ctx context.Context, req protocol.RunRequest, io protocol.RunIO) error {
	res, err := r.resolve()
	if err != nil {
		return err
	}
	return r.sess.Run(context.WithValue(ctx, requestKey{}, res.Key), req, io)
}

// Compact 实现 protocol.Compactor：用这个会话的模型生成摘要。
func (r *settingsRunner) Compact(ctx context.Context, instructions string, io protocol.RunIO) error {
	res, err := r.resolve()
	if err != nil {
		return err
	}
	return r.sess.Compact(context.WithValue(ctx, requestKey{}, res.Key), instructions, io)
}

// CurrentModel 实现 protocol.ModelSelector：这个会话下一次运行会用的模型（选的模型被删了时是默认模型）。
func (r *settingsRunner) CurrentModel() protocol.ModelChoice {
	r.mu.Lock()
	c := r.choice
	r.mu.Unlock()
	res, level, err := r.store.Resolve(c)
	if err != nil {
		return protocol.ModelChoice{}
	}
	return protocol.ModelChoice{Provider: res.ProviderID, Model: res.Model.ID, ThinkingLevel: string(level), Label: modelLabel(res)}
}

// SelectModel 实现 protocol.ModelSelector。persist 时也存成新会话的默认值；命令行临时组成的服务商不能存。
func (r *settingsRunner) SelectModel(c protocol.ModelChoice, persist bool) error {
	r.mu.Lock()
	next := r.choice
	r.mu.Unlock()
	if c.Provider != "" || c.Model != "" {
		next.Provider, next.Model = c.Provider, c.Model
		if !r.store.Exists(next) {
			return fmt.Errorf("设置里没有模型 %s/%s", c.Provider, c.Model)
		}
	}
	if c.ThinkingLevel != "" {
		level := ai.ThinkingLevel(c.ThinkingLevel)
		if !validThinking(level) {
			return fmt.Errorf("不认识的思考强度 %q", c.ThinkingLevel)
		}
		next.ThinkingLevel = level
	}
	r.mu.Lock()
	r.choice = next
	r.mu.Unlock()
	if !persist || next.Provider == "cli" {
		return nil
	}
	u := config.DefaultsUpdate{DefaultThinkingLevel: &next.ThinkingLevel}
	if c.Provider != "" {
		u.DefaultProvider, u.DefaultModel = &next.Provider, &next.Model
	}
	return r.store.SetDefaults(u)
}

func validThinking(l ai.ThinkingLevel) bool {
	for _, v := range config.ThinkingLevels {
		if v == l {
			return true
		}
	}
	return false
}

// Branch 实现 protocol.Brancher（不需要模型）。
func (r *settingsRunner) Branch(ts int64) (protocol.BranchResult, error) { return r.sess.Branch(ts) }

func (r *settingsRunner) SessionUsage() (ai.Usage, []ai.Usage) { return r.sess.SessionUsage() }

func (r *settingsRunner) Transcript() []ai.Message { return r.sess.Transcript() }

func (r *settingsRunner) HistoryEntries() []session.HistoryEntry { return r.sess.HistoryEntries() }

func (r *settingsRunner) HistoryImage(id string, part int) (ai.ImageContent, bool) {
	return r.sess.HistoryImage(id, part)
}

func (r *settingsRunner) TaskDurations() map[int64]int64 { return r.sess.TaskDurations() }

func (r *settingsRunner) ReloadContextFiles() ([]string, error) { return r.sess.ReloadContextFiles() }

// Steer、FollowUp 实现 protocol.Queuer：只在运行中有效，用的是这次运行已经设好的模型。
func (r *settingsRunner) Steer(text string, images []ai.ImageContent) error {
	return r.sess.Steer(text, images)
}
func (r *settingsRunner) FollowUp(text string, images []ai.ImageContent) error {
	return r.sess.FollowUp(text, images)
}

// 下面这些不需要模型，直接交给 AgentSession。
func (r *settingsRunner) ClearQueue() (steering, followUp []string) { return r.sess.ClearQueue() }
func (r *settingsRunner) AbortRetry() bool                          { return r.sess.AbortRetry() }
func (r *settingsRunner) SessionName() string                       { return r.sess.SessionName() }
func (r *settingsRunner) SetSessionName(name string) error          { return r.sess.SetSessionName(name) }
func (r *settingsRunner) Archived() bool                            { return r.sess.Archived() }
func (r *settingsRunner) SetArchived(archived bool) error           { return r.sess.SetArchived(archived) }
func (r *settingsRunner) Commands() []protocol.Command              { return r.sess.Commands() }

// SessionStats 实现 protocol.StatsReporter。开关显示设置里的值（下一次运行时生效的那个）。
func (r *settingsRunner) SessionStats() protocol.SessionStats {
	st := r.sess.SessionStats()
	st.AutoCompaction, st.AutoRetry = r.store.AutoCompaction(), r.store.AutoRetry()
	if res, _, err := r.store.Resolve(r.choiceNow()); err == nil {
		st.ContextWindow = res.Model.Window()
	}
	return st
}

func (r *settingsRunner) choiceNow() config.Choice {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.choice
}

// Fork 实现 protocol.Forker：新会话同样包一层 settingsRunner，从这个会话现在选的模型开始。
func (r *settingsRunner) Fork(ts int64, clone bool) (protocol.ForkResult, error) {
	res, err := r.sess.Fork(ts, clone)
	if err != nil {
		return res, err
	}
	next := newSettingsRunner(res.Runner.(*coding.AgentSession), r.store, r.choiceNow())
	next.loadPrompt = r.loadPrompt
	res.Runner = next
	return res, nil
}

// discoverModels 实现设置页面的"从接口获取模型列表"：按协议调 GET /v1/models（Anthropic）或 GET /models（OpenAI）。
// 表单里没填新 key 时，用这个服务商已经保存的 key。
func discoverModels(store *config.Store) func(context.Context, server.DiscoverRequest) ([]config.Model, error) {
	return func(ctx context.Context, req server.DiscoverRequest) ([]config.Model, error) {
		key := strings.TrimSpace(req.APIKey)
		if key == "" && req.ProviderID != "" {
			var err error
			if key, err = store.ProviderKey(req.ProviderID); err != nil {
				return nil, err
			}
		}
		if key == "" {
			return nil, errors.New("先填写 API key")
		}
		var infos []ai.ModelInfo
		var err error
		switch req.API {
		case ai.APIAnthropicMessages:
			infos, err = anthropic.ListModels(ctx, req.BaseURL, key)
		case ai.APIOpenAIResponses:
			infos, err = openai.ListModels(ctx, req.BaseURL, key)
		default:
			return nil, fmt.Errorf("不认识的接口协议 %q", req.API)
		}
		if err != nil {
			return nil, err
		}
		out := make([]config.Model, 0, len(infos))
		for _, in := range infos {
			out = append(out, config.Model{ID: in.ID, Name: in.Name, ContextWindow: in.ContextWindow, MaxTokens: in.MaxTokens, Input: in.Input})
		}
		return out, nil
	}
}
