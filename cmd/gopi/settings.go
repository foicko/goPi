package main

// 从设置创建模型和 provider，以及 Web 模式下"每次运行前重新读取设置"的包装。
//
// pi 里对应的是 AgentSession 的 setModel / setThinkingLevel（agent-session.ts）：交互界面里换模型，
// 改的是 agent 的状态，下一次请求就用新模型。goPi 的设置是全局的（所有会话共用一份），
// 所以不在改设置时去改每个 agent，而是让每个 agent 在每次运行开始时自己读一次当前设置。

import (
	"context"
	"errors"
	"fmt"
	"net/url"
	"os"
	"strings"

	"gopi/ai"
	"gopi/ai/providers/anthropic"
	"gopi/ai/providers/openai"
	"gopi/coding"
	"gopi/config"
	"gopi/protocol"
)

// modelFor 把设置变成 ai.Model。
//
// Provider 字段用完整端点，ai.TransformMessages 靠 Provider + API + ID 判断历史里的思考块
// 是不是"同一个模型"产生的：换了模型以后，旧模型的思考块不会再发给新模型（签名对不上会 400）。
func modelFor(s config.Settings) ai.Model {
	return ai.Model{
		ID:            s.Model,
		API:           s.API,
		Provider:      providerName(s.BaseURL),
		BaseURL:       s.BaseURL,
		Reasoning:     s.SupportsReasoning(),
		MaxTokens:     s.MaxTokens,
		ContextWindow: s.ContextWindow,
	}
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

// errNoAPIKey 是没有 key 时 Run 返回的错误；server 把它放进 agent_settled 的 errorMessage，界面上显示"没能开始"。
var errNoAPIKey = errors.New("还没有 API key：点左下角的「设置」填写，或者启动前设置环境变量 ANTHROPIC_API_KEY")

// settingsRunner 包住一个 AgentSession：每次 Run 之前，把当前设置里的模型和思考强度交给 agent
// （AgentSession 接着会把变化记进会话文件）。
// server 保证同一个会话一次只跑一个 Run（正在运行时 prompt 返回 409），所以这里改 agent 的状态不会和运行中的循环冲突。
type settingsRunner struct {
	sess  *coding.AgentSession
	store *config.Store
}

func (r settingsRunner) Run(ctx context.Context, req protocol.RunRequest, io protocol.RunIO) error {
	s := r.store.Get()
	if s.APIKey == "" {
		return errNoAPIKey
	}
	r.apply(s)
	return r.sess.Run(context.WithValue(ctx, requestKey{}, s.APIKey), req, io)
}

// apply 把设置里的模型和思考强度交给 agent。
func (r settingsRunner) apply(s config.Settings) {
	r.sess.Agent().SetModel(modelFor(s))
	if !s.SupportsReasoning() {
		s.ThinkingLevel = ai.ThinkingOff
	}
	r.sess.Agent().SetThinkingLevel(s.ThinkingLevel)
}

// Compact 实现 protocol.Compactor：用当前设置里的模型生成摘要。
func (r settingsRunner) Compact(ctx context.Context, instructions string, io protocol.RunIO) error {
	s := r.store.Get()
	if s.APIKey == "" {
		return errNoAPIKey
	}
	r.apply(s)
	return r.sess.Compact(context.WithValue(ctx, requestKey{}, s.APIKey), instructions, io)
}

// Branch 实现 protocol.Brancher（不需要模型）。
func (r settingsRunner) Branch(ts int64) (protocol.BranchResult, error) { return r.sess.Branch(ts) }

func (r settingsRunner) SessionUsage() (ai.Usage, []ai.Usage) { return r.sess.SessionUsage() }

func (r settingsRunner) Transcript() []ai.Message { return r.sess.Transcript() }

func (r settingsRunner) ReloadContextFiles() ([]string, error) { return r.sess.ReloadContextFiles() }

// Steer、FollowUp 实现 protocol.Queuer：只在运行中有效，用的是这次运行已经设好的模型。
func (r settingsRunner) Steer(text string) error    { return r.sess.Steer(text) }
func (r settingsRunner) FollowUp(text string) error { return r.sess.FollowUp(text) }

// providerName 用完整端点标识一次接入，避免向另一套服务回放旧签名。
func providerName(baseURL string) string {
	u, err := url.Parse(baseURL)
	if err != nil || u.Hostname() == "" {
		return "anthropic"
	}
	return strings.TrimRight(u.String(), "/")
}
