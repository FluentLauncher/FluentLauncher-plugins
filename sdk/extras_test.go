package pluginsdk

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"testing"

	"github.com/FluentLauncher/FluentLauncher-plugins/sdk/internal/rpc"
)

type panicAndLocaleHandler struct {
	locale string
}

func (p *panicAndLocaleHandler) Query(_ context.Context, q Query) ([]Result, error) {
	if q.Text == "panic" {
		panic("boom")
	}
	return []Result{{ID: "1", Title: p.locale + ":" + q.Text}}, nil
}

func (*panicAndLocaleHandler) Execute(context.Context, ExecuteRequest) error { return nil }

func (p *panicAndLocaleHandler) LocaleChanged(_ context.Context, locale string) error {
	p.locale = locale
	return nil
}

func TestLocaleHandlerAndPanicRecovery(t *testing.T) {
	hostToPluginR, hostToPluginW := io.Pipe()
	pluginToHostR, pluginToHostW := io.Pipe()

	h := &panicAndLocaleHandler{locale: "en"}
	done := make(chan error, 1)
	go func() {
		done <- ServeIO("vendor.test", h, hostToPluginR, pluginToHostW)
	}()

	hostPeer := rpc.New(pluginToHostR, hostToPluginW, "h:", nil)
	defer func() {
		hostToPluginW.Close()
		hostPeer.Close(io.EOF)
		<-done
	}()

	raw, err := hostPeer.Call(context.Background(), "initialize", nil, 0)
	if err != nil {
		t.Fatalf("initialize: %v", err)
	}
	var initRes InitializeResult
	if err := json.Unmarshal(raw, &initRes); err != nil {
		t.Fatal(err)
	}
	hasLocale := false
	for _, cap := range initRes.Capabilities {
		if cap == "locale" {
			hasLocale = true
		}
	}
	if !hasLocale {
		t.Fatalf("expected 'locale' capability, got %v", initRes.Capabilities)
	}

	if _, err := hostPeer.Call(context.Background(), "localeChanged", map[string]string{"locale": "zh-Hans"}, 0); err != nil {
		t.Fatalf("localeChanged: %v", err)
	}

	// Trigger a panic inside Query: process must stay alive and return RPC error.
	if _, err := hostPeer.Call(context.Background(), "query", Query{Text: "panic"}, 0); err == nil {
		t.Fatal("expected RPC error from panicking Query")
	}

	// Subsequent normal query must still work with updated locale.
	raw, err = hostPeer.Call(context.Background(), "query", Query{Text: "ok"}, 0)
	if err != nil {
		t.Fatalf("query after panic failed: %v", err)
	}
	var qr QueryResult
	if err := json.Unmarshal(raw, &qr); err != nil {
		t.Fatal(err)
	}
	if len(qr.Results) != 1 || qr.Results[0].Title != "zh-Hans:ok" {
		t.Fatalf("unexpected query result after panic/locale: %+v", qr.Results)
	}
}

type stubHost struct {
	calls []string
	reply map[string]any
}

func (s *stubHost) Supports(string, int) bool          { return true }
func (s *stubHost) Configuration() HostConfiguration   { return HostConfiguration{Locale: "en"} }
func (s *stubHost) Call(_ context.Context, method string, params any, result any) error {
	s.calls = append(s.calls, method)
	if v, ok := s.reply[method]; ok && result != nil {
		b, _ := json.Marshal(v)
		return json.Unmarshal(b, result)
	}
	return nil
}

func TestTypedHostAndViewHelpers(t *testing.T) {
	host := &stubHost{
		reply: map[string]any{
			"settings.get": map[string]any{"values": map[string]any{"k": "v"}},
			"secrets.get":  map[string]any{"value": "topsecret", "found": true},
			"dialogs.open": map[string]any{"paths": []string{`C:\demo.txt`}},
			"dialogs.save": map[string]any{"path": `C:\out.json`},
			"context.get":  HostConfiguration{Locale: "zh-Hans", DataDir: `C:\data`},
		},
	}
	ctx := context.Background()
	if vals, err := GetSettings(ctx, host); err != nil || string(vals["k"]) != `"v"` {
		t.Fatalf("GetSettings: %v %v", vals, err)
	}
	if err := SetSetting(ctx, host, "k", "v2", true); err != nil {
		t.Fatal(err)
	}
	if err := SetSettings(ctx, host, map[string]any{"a": 1, "b": true}, true); err != nil {
		t.Fatal(err)
	}
	if sec, ok, err := GetSecret(ctx, host, "token"); err != nil || !ok || sec != "topsecret" {
		t.Fatalf("GetSecret: %q %v %v", sec, ok, err)
	}
	if err := SetSecret(ctx, host, "token", "new"); err != nil {
		t.Fatal(err)
	}
	if err := DeleteSecret(ctx, host, "token"); err != nil {
		t.Fatal(err)
	}
	if paths, err := OpenFileDialog(ctx, host, OpenDialogOptions{Title: "Open"}); err != nil || len(paths) != 1 {
		t.Fatalf("OpenFileDialog: %v %v", paths, err)
	}
	if path, err := SaveFileDialog(ctx, host, SaveDialogOptions{Title: "Save"}); err != nil || path != `C:\out.json` {
		t.Fatalf("SaveFileDialog: %q %v", path, err)
	}
	if err := OpenShell(ctx, host, "https://example.com"); err != nil {
		t.Fatal(err)
	}
	if err := RevealInExplorer(ctx, host, `C:\demo.txt`); err != nil {
		t.Fatal(err)
	}
	if err := HideLauncher(ctx, host); err != nil {
		t.Fatal(err)
	}
	if cfg, err := GetHostContext(ctx, host); err != nil || cfg.Locale != "zh-Hans" {
		t.Fatalf("GetHostContext: %+v %v", cfg, err)
	}

	act := NewOpenViewAction("open", "Open", "settings", map[string]string{"tab": "main"}, true)
	if act.Kind != KindOpenView || !bytes.Contains([]byte(act.Value), []byte(`"viewId":"settings"`)) {
		t.Fatalf("unexpected openView action: %+v", act)
	}
	blk := SecretControl("api", "API Key", "", "", "sk-...")
	if blk.Kind != BlockControl || blk.Control == nil || blk.Control.Kind != ControlSecret {
		t.Fatalf("unexpected SecretControl: %+v", blk)
	}
}
