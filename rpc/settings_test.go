package rpc

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"io"
	"testing"

	"gopi/ai/providers/faux"
	"gopi/config"
)

type fakeSettingsHost struct {
	Host
	pub      config.Public
	puts     map[string]config.ProviderUpdate
	discover func(DiscoverRequest) ([]config.Model, error)
}

func (h *fakeSettingsHost) Settings() config.Public { return h.pub }
func (h *fakeSettingsHost) SetDefaults(u config.DefaultsUpdate) error {
	if u.ApprovalMode != nil {
		h.pub.ApprovalMode = *u.ApprovalMode
	}
	return nil
}
func (h *fakeSettingsHost) PutProvider(id string, u config.ProviderUpdate) error {
	h.puts[id] = u
	h.pub.Providers = append(h.pub.Providers, config.PublicProvider{ID: id, Name: u.Name, HasAPIKey: u.APIKey != ""})
	return nil
}
func (h *fakeSettingsHost) DeleteProvider(id string) error {
	return errors.New("没有 ID 为 \"" + id + "\" 的服务商")
}
func (h *fakeSettingsHost) DiscoverModels(_ context.Context, req DiscoverRequest) ([]config.Model, error) {
	return h.discover(req)
}
func (h *fakeSettingsHost) SystemPrompts() any { return map[string]string{"active": "default"} }

func startRPCWithHost(t *testing.T, host Host) *client {
	t.Helper()
	inR, inW := io.Pipe()
	outR, outW := io.Pipe()
	c := &client{t: t, in: inW, lines: make(chan json.RawMessage, 4096), done: make(chan error, 1)}
	go func() {
		sc := bufio.NewScanner(outR)
		for sc.Scan() {
			c.lines <- append(json.RawMessage(nil), sc.Bytes()...)
		}
		close(c.lines)
	}()
	go func() {
		err := Run(context.Background(), Options{In: inR, Out: outW, Runner: newSession(t, faux.New()), Host: host})
		outW.Close()
		c.done <- err
	}()
	t.Cleanup(func() { inW.Close() })
	return c
}

func TestSettingsCommands(t *testing.T) {
	h := &fakeSettingsHost{puts: map[string]config.ProviderUpdate{}, pub: config.Public{ApprovalMode: "default"}}
	h.discover = func(req DiscoverRequest) ([]config.Model, error) {
		if req.APIKey != "sk-new" || req.ProviderID != "ds" {
			t.Errorf("discover got %+v", req)
		}
		return []config.Model{{ID: "deepseek-flash"}}, nil
	}
	c := startRPCWithHost(t, h)

	c.send(`{"id":"1","type":"get_settings"}`)
	if r := c.until(isResponse("1")); r["success"] != true || r["data"].(map[string]any)["approvalMode"] != "default" {
		t.Fatalf("get_settings = %v", r)
	}
	c.send(`{"id":"2","type":"set_defaults","defaults":{"approvalMode":"turbo"}}`)
	if r := c.until(isResponse("2")); r["data"].(map[string]any)["approvalMode"] != "turbo" {
		t.Fatalf("set_defaults should answer with the new settings: %v", r)
	}
	c.send(`{"id":"3","type":"put_provider","providerId":"ds","providerUpdate":{"name":"DeepSeek","api":"openai-responses","apiKey":"sk-x","models":[{"id":"m"}]}}`)
	if r := c.until(isResponse("3")); r["success"] != true {
		t.Fatalf("put_provider = %v", r)
	}
	if u := h.puts["ds"]; u.Name != "DeepSeek" || len(u.Models) != 1 || u.APIKey != "sk-x" {
		t.Fatalf("provider update = %+v", u)
	}
	c.send(`{"id":"4","type":"put_provider","providerId":"ds"}`)
	if r := c.until(isResponse("4")); r["success"] != false {
		t.Fatalf("put_provider without providerUpdate should fail: %v", r)
	}
	c.send(`{"id":"5","type":"delete_provider","providerId":"nope"}`)
	if r := c.until(isResponse("5")); r["success"] != false {
		t.Fatalf("delete_provider = %v", r)
	}
	c.send(`{"id":"6","type":"discover_models","providerId":"ds","apiKey":"sk-new"}`)
	if r := c.until(isResponse("6")); r["data"].(map[string]any)["models"].([]any)[0].(map[string]any)["id"] != "deepseek-flash" {
		t.Fatalf("discover_models = %v", r)
	}
	c.send(`{"id":"7","type":"list_system_prompts"}`)
	if r := c.until(isResponse("7")); r["data"].(map[string]any)["active"] != "default" {
		t.Fatalf("list_system_prompts = %v", r)
	}
	c.close()
}

func TestSettingsCommandsWithoutSettingsHost(t *testing.T) {
	c := startRPC(t, newSession(t, faux.New()), nil)
	c.send(`{"id":"1","type":"get_settings"}`)
	if r := c.until(isResponse("1")); r["error"] != errNoSettings.Error() {
		t.Fatalf("no settings host = %v", r)
	}
	c.close()
}

type waitingDiscovery struct {
	*fakeSettingsHost
	started chan struct{}
}

func (h *waitingDiscovery) DiscoverModels(ctx context.Context, _ DiscoverRequest) ([]config.Model, error) {
	close(h.started)
	<-ctx.Done()
	return nil, ctx.Err()
}
func TestCloseCancelsDiscovery(t *testing.T) {
	h := &waitingDiscovery{&fakeSettingsHost{}, make(chan struct{})}
	m := mode{host: h, runner: newSession(t, faux.New()), out: &writer{w: io.Discard}}
	m.handle(t.Context(), Command{Type: "discover_models"})
	<-h.started
	if err := m.prepareClose(true); err != nil {
		t.Fatal(err)
	}
}
