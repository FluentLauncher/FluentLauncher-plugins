package main

import (
	"context"
	"encoding/json"
	"testing"

	"github.com/FluentLauncher/FluentLauncher-plugins/plugins/english/translate"
	"github.com/FluentLauncher/FluentLauncher-plugins/sdk"
)

type settingsMockHost struct {
	locale   string
	dataDir  string
	saved    map[string]any
	secrets  map[string]string
	opened   []string
	services map[string]bool
}

func (m *settingsMockHost) Configuration() pluginsdk.HostConfiguration {
	return pluginsdk.HostConfiguration{
		Locale:  m.locale,
		DataDir: m.dataDir,
	}
}

func (m *settingsMockHost) Supports(service string, _ int) bool {
	if m.services == nil {
		return service == "settings.get" || service == "settings.set" || service == "view.open" || service == "view.update"
	}
	return m.services[service]
}

func (m *settingsMockHost) Call(_ context.Context, service string, params any, _ any) error {
	var payload map[string]any
	if pm, ok := params.(map[string]any); ok {
		payload = pm
	} else if params != nil {
		if raw, err := json.Marshal(params); err == nil {
			_ = json.Unmarshal(raw, &payload)
		}
	}
	if service == "settings.set" && payload != nil {
		if m.saved == nil {
			m.saved = map[string]any{}
		}
		if k, ok := payload["key"].(string); ok && k != "" {
			m.saved[k] = payload["value"]
		}
		if vals, ok := payload["values"].(map[string]any); ok {
			for k, v := range vals {
				m.saved[k] = v
			}
		}
	}
	if service == "secrets.set" && payload != nil {
		if m.secrets == nil {
			m.secrets = map[string]string{}
		}
		if k, ok := payload["key"].(string); ok && k != "" {
			if v, ok := payload["value"].(string); ok {
				m.secrets[k] = v
			}
		}
	}
	if service == "view.open" && payload != nil {
		if id, ok := payload["viewId"].(string); ok {
			m.opened = append(m.opened, id)
		}
	}
	return nil
}

func collectControlIDs(blocks []pluginsdk.ViewBlock) map[string]*pluginsdk.ViewControl {
	out := map[string]*pluginsdk.ViewControl{}
	var walk func(items []pluginsdk.ViewBlock)
	walk = func(items []pluginsdk.ViewBlock) {
		for _, blk := range items {
			switch blk.Kind {
			case pluginsdk.BlockGrid, pluginsdk.BlockCollapsible:
				walk(blk.Children)
			case pluginsdk.BlockControl:
				if blk.Control != nil {
					out[blk.Control.ID] = blk.Control
				}
			}
		}
	}
	walk(blocks)
	return out
}

func hasButtonID(blocks []pluginsdk.ViewBlock, id string) bool {
	for _, blk := range blocks {
		if blk.Kind == pluginsdk.BlockButtons {
			for _, b := range blk.Buttons {
				if b.ID == id {
					return true
				}
			}
		}
	}
	return false
}

func TestEnglishSettingsViewTabsConditionalFieldsAndI18n(t *testing.T) {
	ctx := context.Background()
	p := newEnglishPlugin()
	host := &settingsMockHost{locale: "en-US", dataDir: t.TempDir()}
	p.SetHost(host)

	vm, err := p.OpenView(ctx, pluginsdk.ViewOpenRequest{SessionID: "s-1", ViewID: viewIDSettings})
	if err != nil {
		t.Fatalf("OpenView settings failed: %v", err)
	}
	if vm.ViewID != viewIDSettings || vm.Title != "English Dictionary Settings" {
		t.Fatalf("unexpected view header: %+v", vm)
	}
	if len(vm.Tabs) != 4 || vm.ActiveTab != stabGeneral {
		t.Fatalf("expected 4 tabs with general active, got tabs=%d active=%q", len(vm.Tabs), vm.ActiveTab)
	}
	ctrls := collectControlIDs(vm.Blocks)
	if ctrls["enableFreeDict"] == nil || ctrls["dailyReviewLimit"] == nil {
		t.Fatalf("missing general controls: %+v", ctrls)
	}

	// Switch to Translate tab: default auto hides credential fields.
	res, err := p.HandleViewEvent(ctx, pluginsdk.ViewEvent{SessionID: "s-1", ViewID: viewIDSettings, Type: pluginsdk.ViewEventTab, TargetID: stabTranslate})
	if err != nil || res.View == nil {
		t.Fatalf("switch to translate tab failed: %v", err)
	}
	ctrls = collectControlIDs(res.View.Blocks)
	if ctrls["translateProvider"] == nil {
		t.Fatal("expected translateProvider control")
	}
	if ctrls["apiKeyId"] != nil || ctrls["apiKeySecret"] != nil || ctrls["azureRegion"] != nil {
		t.Fatalf("expected credentials hidden in auto mode, got %+v", ctrls)
	}

	// Change translateProvider -> baidu shows AppID + Secret and persists via settings.set.
	res, err = p.HandleViewEvent(ctx, pluginsdk.ViewEvent{SessionID: "s-1", ViewID: viewIDSettings, Type: pluginsdk.ViewEventChange, TargetID: "translateProvider", Value: "baidu"})
	if err != nil || res.View == nil {
		t.Fatalf("change translateProvider failed: %v", err)
	}
	ctrls = collectControlIDs(res.View.Blocks)
	if ctrls["apiKeyId"] == nil || ctrls["apiKeySecret"] == nil || ctrls["azureRegion"] != nil {
		t.Fatalf("unexpected baidu fields: %+v", ctrls)
	}
	if host.saved["translateProvider"] != "baidu" {
		t.Fatalf("expected persisted translateProvider=baidu, got %v", host.saved["translateProvider"])
	}

	// Change translateProvider -> azure shows Secret + Region and hides apiKeyId.
	res, err = p.HandleViewEvent(ctx, pluginsdk.ViewEvent{SessionID: "s-1", ViewID: viewIDSettings, Type: pluginsdk.ViewEventChange, TargetID: "translateProvider", Value: "azure"})
	if err != nil || res.View == nil {
		t.Fatalf("change translateProvider to azure failed: %v", err)
	}
	ctrls = collectControlIDs(res.View.Blocks)
	if ctrls["apiKeyId"] != nil || ctrls["apiKeySecret"] == nil || ctrls["azureRegion"] == nil {
		t.Fatalf("unexpected azure fields: %+v", ctrls)
	}

	// Change translateProvider -> ai_llm shows goto_ai action when AI is unconfigured.
	res, err = p.HandleViewEvent(ctx, pluginsdk.ViewEvent{SessionID: "s-1", ViewID: viewIDSettings, Type: pluginsdk.ViewEventChange, TargetID: "translateProvider", Value: "ai_llm"})
	if err != nil || res.View == nil {
		t.Fatalf("change translateProvider to ai_llm failed: %v", err)
	}
	if !hasButtonID(res.View.Blocks, "goto_ai") {
		t.Fatal("expected goto_ai button when AI model is not configured")
	}

	// Click goto_ai jumps to AI tab.
	res, err = p.HandleViewEvent(ctx, pluginsdk.ViewEvent{SessionID: "s-1", ViewID: viewIDSettings, Type: pluginsdk.ViewEventAction, TargetID: "goto_ai"})
	if err != nil || res.View == nil || res.View.ActiveTab != stabAI {
		t.Fatalf("expected jump to ai tab, got %+v err=%v", res.View, err)
	}
	ctrls = collectControlIDs(res.View.Blocks)
	if ctrls["aiBaseURL"] == nil || ctrls["aiBaseURL"].Span != 2 {
		t.Fatalf("expected full-width aiBaseURL control, got %+v", ctrls["aiBaseURL"])
	}

	// Switch to TTS tab and verify openai_compat conditional fields + speed slider.
	res, err = p.HandleViewEvent(ctx, pluginsdk.ViewEvent{SessionID: "s-1", ViewID: viewIDSettings, Type: pluginsdk.ViewEventTab, TargetID: stabTTS})
	if err != nil || res.View == nil {
		t.Fatalf("switch to tts tab failed: %v", err)
	}
	if ctrls := collectControlIDs(res.View.Blocks); ctrls["ttsBaseURL"] != nil {
		t.Fatal("expected ttsBaseURL hidden in auto mode")
	}
	res, err = p.HandleViewEvent(ctx, pluginsdk.ViewEvent{SessionID: "s-1", ViewID: viewIDSettings, Type: pluginsdk.ViewEventChange, TargetID: "ttsProvider", Value: "openai_compat"})
	if err != nil || res.View == nil {
		t.Fatalf("change ttsProvider failed: %v", err)
	}
	ctrls = collectControlIDs(res.View.Blocks)
	if ctrls["ttsBaseURL"] == nil || ctrls["ttsApiKey"] == nil || ctrls["ttsModel"] == nil || ctrls["ttsVoice"] == nil {
		t.Fatalf("expected openai_compat fields, got %+v", ctrls)
	}
	res, err = p.HandleViewEvent(ctx, pluginsdk.ViewEvent{SessionID: "s-1", ViewID: viewIDSettings, Type: pluginsdk.ViewEventChange, TargetID: "ttsSpeed", Value: "1.25"})
	if err != nil || res.View == nil {
		t.Fatalf("change ttsSpeed failed: %v", err)
	}
	if got := p.currentConfig(ctx).TTSSpeed; got != 1.25 {
		t.Fatalf("expected ttsSpeed=1.25, got %v", got)
	}

	// Reset defaults restores all fields.
	res, err = p.HandleViewEvent(ctx, pluginsdk.ViewEvent{SessionID: "s-1", ViewID: viewIDSettings, Type: pluginsdk.ViewEventAction, TargetID: "reset_all"})
	if err != nil || res.View == nil {
		t.Fatalf("reset_all failed: %v", err)
	}
	cfg := p.currentConfig(ctx)
	if cfg.TranslateProvider != "auto" || cfg.TTSProvider != "auto" || cfg.TTSSpeed != 1.0 {
		t.Fatalf("expected defaults restored, got %+v", cfg)
	}

	// Verify zh-Hant locale rendering.
	host.locale = "zh-TW"
	vmHant, err := p.OpenView(ctx, pluginsdk.ViewOpenRequest{SessionID: "s-2", ViewID: viewIDSettings})
	if err != nil || vmHant.Title != "英語查詞與生詞本設定" {
		t.Fatalf("expected zh-Hant title, got %+v err=%v", vmHant, err)
	}

	// Verify CloseView cleans up sessions without breaking workspace views.
	if err := p.CloseView(ctx, pluginsdk.ViewCloseRequest{SessionID: "s-1"}); err != nil {
		t.Fatalf("CloseView failed: %v", err)
	}
	if p.findSettingsSession("s-1") != nil {
		t.Fatal("expected settings session s-1 removed after CloseView")
	}
}

type fakeSettingsTranslator struct{}

func (fakeSettingsTranslator) Name() string { return "fake" }
func (fakeSettingsTranslator) Translate(_ context.Context, _ translate.Request) (*translate.RichEntry, error) {
	return &translate.RichEntry{Translation: "你好，世界！"}, nil
}

func TestEnglishSettingsViewTestTranslateAction(t *testing.T) {
	ctx := context.Background()
	p := newEnglishPlugin()
	p.translatorFactory = func(_ Config) (translate.Translator, error) {
		return fakeSettingsTranslator{}, nil
	}
	host := &settingsMockHost{locale: "zh-CN", dataDir: t.TempDir()}
	p.SetHost(host)

	_, err := p.OpenView(ctx, pluginsdk.ViewOpenRequest{SessionID: "s-tr", ViewID: viewIDSettings, Params: map[string]string{"tab": stabTranslate}})
	if err != nil {
		t.Fatalf("OpenView failed: %v", err)
	}
	res, err := p.HandleViewEvent(ctx, pluginsdk.ViewEvent{SessionID: "s-tr", ViewID: viewIDSettings, Type: pluginsdk.ViewEventAction, TargetID: "test_translate"})
	if err != nil || res.View == nil {
		t.Fatalf("test_translate failed: %v", err)
	}
	_ = p.CloseView(ctx, pluginsdk.ViewCloseRequest{SessionID: "s-tr"})
}

func TestEnglishSettingsViewBailianTTSPresetsSecretsAndScreenSelection(t *testing.T) {
	ctx := context.Background()
	p := newEnglishPlugin()
	host := &settingsMockHost{
		locale:  "zh-CN",
		dataDir: t.TempDir(),
		services: map[string]bool{
			"settings.get": true,
			"settings.set": true,
			"secrets.get":  true,
			"secrets.set":  true,
			"view.open":    true,
			"view.update":  true,
		},
	}
	p.SetHost(host)

	// Open General tab and verify screen selection toggles.
	vm, err := p.OpenView(ctx, pluginsdk.ViewOpenRequest{SessionID: "s-new", ViewID: viewIDSettings})
	if err != nil {
		t.Fatalf("OpenView: %v", err)
	}
	ctrls := collectControlIDs(vm.Blocks)
	if ctrls["enableScreenSelection"] == nil || ctrls["selectionAutoPopup"] == nil {
		t.Fatalf("expected screen selection controls on general tab, got %+v", ctrls)
	}
	res, err := p.HandleViewEvent(ctx, pluginsdk.ViewEvent{
		SessionID: "s-new", ViewID: viewIDSettings, Type: pluginsdk.ViewEventChange,
		TargetID: "selectionAutoPopup", Value: "true",
	})
	if err != nil || res.View == nil {
		t.Fatalf("toggle selectionAutoPopup: %v", err)
	}
	if !p.currentConfig(ctx).SelectionAutoPopup {
		t.Fatal("expected SelectionAutoPopup=true")
	}

	// Switch to TTS tab and apply Bailian (DashScope) one-click preset.
	res, err = p.HandleViewEvent(ctx, pluginsdk.ViewEvent{
		SessionID: "s-new", ViewID: viewIDSettings, Type: pluginsdk.ViewEventTab, TargetID: stabTTS,
	})
	if err != nil || res.View == nil {
		t.Fatalf("switch to tts tab: %v", err)
	}
	res, err = p.HandleViewEvent(ctx, pluginsdk.ViewEvent{
		SessionID: "s-new", ViewID: viewIDSettings, Type: pluginsdk.ViewEventAction, TargetID: "tts_preset_dashscope",
	})
	if err != nil || res.View == nil {
		t.Fatalf("apply tts_preset_dashscope: %v", err)
	}
	cfg := p.currentConfig(ctx)
	if cfg.TTSProvider != "dashscope" || cfg.TTSModel != "qwen3-tts-flash" || cfg.TTSVoice != "Cherry" {
		t.Fatalf("unexpected dashscope preset config: %+v", cfg)
	}
	ctrls = collectControlIDs(res.View.Blocks)
	if ctrls["ttsApiKey"] == nil || ctrls["ttsApiKey"].Kind != pluginsdk.ControlSecret {
		t.Fatalf("expected ControlSecret for ttsApiKey, got %+v", ctrls["ttsApiKey"])
	}

	// Saving API key stores it in DPAPI secrets.set and clears plaintext settings.set.
	_, err = p.HandleViewEvent(ctx, pluginsdk.ViewEvent{
		SessionID: "s-new", ViewID: viewIDSettings, Type: pluginsdk.ViewEventChange,
		TargetID: "ttsApiKey", Value: "sk-bailian-test-key",
	})
	if err != nil {
		t.Fatalf("change ttsApiKey: %v", err)
	}
	if host.secrets["ttsApiKey"] != "sk-bailian-test-key" {
		t.Fatalf("expected secret persisted in secrets.set, got %+v", host.secrets)
	}
	if host.saved["ttsApiKey"] != "" {
		t.Fatalf("expected plaintext ttsApiKey cleared in settings.set, got %v", host.saved["ttsApiKey"])
	}

	// Switch to ElevenLabs and MiniMax to verify conditional fields.
	for _, provider := range []string{"elevenlabs", "minimax"} {
		res, err = p.HandleViewEvent(ctx, pluginsdk.ViewEvent{
			SessionID: "s-new", ViewID: viewIDSettings, Type: pluginsdk.ViewEventChange,
			TargetID: "ttsProvider", Value: provider,
		})
		if err != nil || res.View == nil {
			t.Fatalf("switch ttsProvider to %s: %v", provider, err)
		}
		ctrls = collectControlIDs(res.View.Blocks)
		if ctrls["ttsApiKey"] == nil || ctrls["ttsVoice"] == nil {
			t.Fatalf("missing required controls for %s: %+v", provider, ctrls)
		}
	}

	// Verify LocaleChanged updates settings view language immediately.
	if err := p.LocaleChanged(ctx, "en-US"); err != nil {
		t.Fatalf("LocaleChanged: %v", err)
	}
	vmEn, err := p.OpenView(ctx, pluginsdk.ViewOpenRequest{SessionID: "s-new", ViewID: viewIDSettings})
	if err != nil || vmEn.Title != "English Dictionary Settings" {
		t.Fatalf("expected English title after LocaleChanged, got %q err=%v", vmEn.Title, err)
	}
	_ = p.CloseView(ctx, pluginsdk.ViewCloseRequest{SessionID: "s-new"})
}
