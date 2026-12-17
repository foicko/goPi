package rpc

import (
	"context"
	"errors"

	"gopi/config"
)

type SettingsHost interface {
	Settings() config.Public
	SetDefaults(u config.DefaultsUpdate) error
	PutProvider(id string, u config.ProviderUpdate) error
	DeleteProvider(id string) error
	DiscoverModels(ctx context.Context, req DiscoverRequest) ([]config.Model, error)
	SystemPrompts() any
}

type DiscoverRequest struct {
	ProviderID string `json:"providerId"`
	API        string `json:"api"`
	BaseURL    string `json:"baseUrl"`
	APIKey     string `json:"apiKey"`
}

var errNoSettings = errors.New("settings are not available in this host")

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
		if m.discovery == nil {
			m.discovery, m.stopDiscovery = context.WithCancel(ctx)
		}
		ctx := m.discovery
		req := DiscoverRequest{ProviderID: cmd.ProviderID, API: cmd.API, BaseURL: cmd.BaseURL, APIKey: cmd.APIKey}
		m.later(func() Response {
			models, err := h.DiscoverModels(ctx, req)
			if err != nil {
				return fail(id, t, err)
			}
			return success(id, t, map[string]any{"models": nonNil(models)})
		})
		return Response{}, false
	case "list_system_prompts":
		return success(id, t, h.SystemPrompts()), true
	}
	return Response{}, false
}
