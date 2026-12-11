package rpc

// 【桌面端】设置命令（goPi 增加，pi 的 RPC 没有）：桌面端的设置页通过它们读写 gopi 的 settings.json。
//
// 它们原是 Web 端设置接口的 RPC 版本（Web 端已归档，标签 archive/web-and-tutorials），对应关系：
//
//	get_settings        ← GET    /api/settings                    （config.Store.Public：永远不带 key 本身）
//	set_defaults        ← PUT    /api/settings                    （默认模型、思考强度、自动压缩 / 重试、系统提示词预设、审批模式）
//	put_provider        ← PUT    /api/settings/providers/{pid}
//	delete_provider     ← DELETE /api/settings/providers/{pid}
//	discover_models     ← POST   /api/settings/discover-models    （去服务商接口查模型列表，等网络回来再回复）
//	list_system_prompts ← GET    /api/system-prompts
//
// 这些设置所有工作区共用：桌面端用哪个工作区的 gopi 进程执行都一样。其他进程每次运行前重新读设置
// （cmd/gopi 的 settingsRunner），不用通知它们。
//
// 宿主可以不实现 SettingsHost（测试、以后别的宿主），这时这些命令回 success:false。

import (
	"context"
	"errors"

	"gopi/config"
)

// SettingsHost 是 Host 可选的扩展：读写共用的设置文件。由 cmd/gopi 的 rpcHost 实现（转给 *config.Store）。
type SettingsHost interface {
	Settings() config.Public
	SetDefaults(u config.DefaultsUpdate) error
	PutProvider(id string, u config.ProviderUpdate) error
	DeleteProvider(id string) error
	// DiscoverModels 去服务商的接口查模型列表；APIKey 为空时用 ProviderID 已经保存的 key。
	DiscoverModels(ctx context.Context, req DiscoverRequest) ([]config.Model, error)
	// SystemPrompts 是可选的系统提示词预设（和 Web 的 GET /api/system-prompts 同一个结构，rpc 只负责写出去）。
	SystemPrompts() any
}

// DiscoverRequest 是 discover_models 的参数，字段和 Web 的 server.DiscoverRequest 一样。
type DiscoverRequest struct {
	ProviderID string `json:"providerId"`
	API        string `json:"api"`
	BaseURL    string `json:"baseUrl"`
	APIKey     string `json:"apiKey"`
}

var errNoSettings = errors.New("settings are not available in this host")

// isSettingsCommand 报告 t 是不是这个文件处理的命令。
func isSettingsCommand(t string) bool {
	switch t {
	case "get_settings", "set_defaults", "put_provider", "delete_provider", "discover_models", "list_system_prompts":
		return true
	}
	return false
}

// settings 处理设置命令。除了 discover_models（要等网络，在 goroutine 里回复）都立刻回复。
func (m *mode) settings(ctx context.Context, cmd Command) (Response, bool) {
	id, t := cmd.ID, cmd.Type
	h, ok := m.host.(SettingsHost)
	if !ok {
		return fail(id, t, errNoSettings), true
	}
	switch t {
	case "get_settings":
		return success(id, t, h.Settings()), true
	case "set_defaults":
		if cmd.Defaults == nil {
			return fail(id, t, errors.New("defaults is required")), true
		}
		if err := h.SetDefaults(*cmd.Defaults); err != nil {
			return fail(id, t, err), true
		}
		return success(id, t, h.Settings()), true
	case "put_provider":
		if cmd.ProviderID == "" || cmd.ProviderUpdate == nil {
			return fail(id, t, errors.New("providerId and providerUpdate are required")), true
		}
		if err := h.PutProvider(cmd.ProviderID, *cmd.ProviderUpdate); err != nil {
			return fail(id, t, err), true
		}
		return success(id, t, h.Settings()), true
	case "delete_provider":
		if cmd.ProviderID == "" {
			return fail(id, t, errors.New("providerId is required")), true
		}
		if err := h.DeleteProvider(cmd.ProviderID); err != nil {
			return fail(id, t, err), true
		}
		return success(id, t, h.Settings()), true
	case "discover_models":
		req := DiscoverRequest{ProviderID: cmd.ProviderID, API: cmd.API, BaseURL: cmd.BaseURL, APIKey: cmd.APIKey}
		m.later(func() Response {
			models, err := h.DiscoverModels(ctx, req)
			if err != nil {
				return fail(id, t, err)
			}
			if models == nil {
				models = []config.Model{}
			}
			return success(id, t, map[string]any{"models": models})
		})
		return Response{}, false
	case "list_system_prompts":
		return success(id, t, h.SystemPrompts()), true
	}
	return Response{}, false
}
