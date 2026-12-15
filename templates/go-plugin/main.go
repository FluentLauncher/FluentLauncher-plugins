package main

import (
	"context"
	"encoding/json"
	"fmt"
	"log"
	"strings"
	"sync"

	"github.com/FluentLauncher/FluentLauncher-plugins/sdk"
)

type pluginHandler struct {
	mu     sync.Mutex
	host   pluginsdk.Host
	locale string
	prefix string
	notify bool
	apiKey string
	dark   bool
}

func newHandler() *pluginHandler {
	return &pluginHandler{notify: true}
}

func (h *pluginHandler) SetHost(host pluginsdk.Host) {
	if host == nil {
		return
	}
	cfg := host.Configuration()
	h.mu.Lock()
	h.host = host
	h.locale = cfg.Locale
	h.mu.Unlock()
	go h.reloadSettings(context.Background())
}

func (h *pluginHandler) SettingsChanged(ctx context.Context) error {
	h.reloadSettings(ctx)
	return nil
}

func (h *pluginHandler) LocaleChanged(_ context.Context, locale string) error {
	h.mu.Lock()
	h.locale = locale
	h.mu.Unlock()
	return nil
}

func (h *pluginHandler) SetTheme(_ context.Context, theme pluginsdk.Theme) error {
	h.mu.Lock()
	h.dark = theme.Dark
	h.mu.Unlock()
	return nil
}

func (h *pluginHandler) reloadSettings(ctx context.Context) {
	h.mu.Lock()
	host := h.host
	h.mu.Unlock()
	if host == nil {
		return
	}
	if vals, err := pluginsdk.GetSettings(ctx, host); err == nil {
		var prefix string
		notify := true
		if raw, ok := vals["prefix"]; ok {
			_ = json.Unmarshal(raw, &prefix)
		}
		if raw, ok := vals["notify"]; ok {
			_ = json.Unmarshal(raw, &notify)
		}
		h.mu.Lock()
		h.prefix = prefix
		h.notify = notify
		h.mu.Unlock()
	}
	if host.Supports("secrets.get", 1) {
		if val, found, err := pluginsdk.GetSecret(ctx, host, "api_key"); err == nil && found {
			h.mu.Lock()
			h.apiKey = val
			h.mu.Unlock()
		}
	}
}

func (h *pluginHandler) Query(ctx context.Context, q pluginsdk.Query) ([]pluginsdk.Result, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	h.mu.Lock()
	prefix := h.prefix
	h.mu.Unlock()
	text := strings.TrimSpace(q.Text)
	if text == "" {
		text = "Hello FluentLauncher"
	}
	out := prefix + text
	return []pluginsdk.Result{{
		ID:       "echo",
		Title:    out,
		Subtitle: "Press Enter to copy, or Ctrl+K to open the interactive view",
		Actions: []pluginsdk.Action{
			{ID: "copy", Title: "Copy", Kind: pluginsdk.KindCopyText, Value: out},
			pluginsdk.NewOpenViewAction("view", "Open interactive view", "settings", nil, false),
		},
	}}, nil
}

func (h *pluginHandler) Execute(context.Context, pluginsdk.ExecuteRequest) error { return nil }

func (h *pluginHandler) ExecuteCommand(ctx context.Context, req pluginsdk.ExecuteCommandRequest) error {
	switch req.CommandID {
	case "quick-ping":
		h.mu.Lock()
		host, notify := h.host, h.notify
		h.mu.Unlock()
		if notify && host != nil && host.Supports("ui.notify", 1) {
			return pluginsdk.Notify(ctx, host, pluginsdk.Notice{
				Kind:    "info",
				Title:   "Example Plugin",
				Message: "Background command executed successfully.",
			})
		}
		return nil
	default:
		return fmt.Errorf("unknown command: %s", req.CommandID)
	}
}

func (h *pluginHandler) OpenView(_ context.Context, req pluginsdk.ViewOpenRequest) (pluginsdk.ViewModel, error) {
	return h.buildSettingsView(req.ViewID), nil
}

func (h *pluginHandler) HandleViewEvent(ctx context.Context, ev pluginsdk.ViewEvent) (pluginsdk.ViewEventResult, error) {
	h.mu.Lock()
	host := h.host
	h.mu.Unlock()
	if ev.Type == pluginsdk.ViewEventChange {
		switch ev.TargetID {
		case "prefix":
			h.mu.Lock()
			h.prefix = ev.Value
			h.mu.Unlock()
			if host != nil && host.Supports("settings.set", 1) {
				_ = pluginsdk.SetSetting(ctx, host, "prefix", ev.Value, true)
			}
		case "notify":
			enabled := ev.Value == "true"
			h.mu.Lock()
			h.notify = enabled
			h.mu.Unlock()
			if host != nil && host.Supports("settings.set", 1) {
				_ = pluginsdk.SetSetting(ctx, host, "notify", enabled, true)
			}
		case "api_key":
			h.mu.Lock()
			h.apiKey = ev.Value
			h.mu.Unlock()
			if host != nil && host.Supports("secrets.set", 1) {
				_ = pluginsdk.SetSecret(ctx, host, "api_key", ev.Value)
			}
		}
	}
	vm := h.buildSettingsView(ev.ViewID)
	return pluginsdk.ViewEventResult{View: &vm}, nil
}

func (h *pluginHandler) CloseView(context.Context, pluginsdk.ViewCloseRequest) error { return nil }

func (h *pluginHandler) buildSettingsView(viewID string) pluginsdk.ViewModel {
	h.mu.Lock()
	prefix, notify, apiKey := h.prefix, h.notify, h.apiKey
	h.mu.Unlock()
	return pluginsdk.ViewModel{
		ViewID:     viewID,
		Title:      "Example Plugin Settings",
		Layout:     pluginsdk.ViewLayoutCard,
		Detachable: true,
		Blocks: []pluginsdk.ViewBlock{
			{
				Kind:    pluginsdk.BlockGrid,
				Columns: 2,
				Children: []pluginsdk.ViewBlock{
					pluginsdk.TextControl("prefix", "Output prefix", "Prepended to every result", prefix, "e.g. > "),
					pluginsdk.SwitchControl("notify", "Show notifications", "Notify after running commands", notify),
					pluginsdk.SecretControl("api_key", "API Key (DPAPI)", "Encrypted per Windows user via host secrets.set", apiKey, "sk-..."),
				},
			},
		},
	}
}

func main() {
	if err := pluginsdk.ServeFromManifest(newHandler()); err != nil {
		log.Fatal(err)
	}
}
