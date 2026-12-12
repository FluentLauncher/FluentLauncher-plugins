package main

import (
	"bytes"
	"context"
	"encoding/binary"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/FluentLauncher/FluentLauncher-plugins/plugins/english/audio"
	"github.com/FluentLauncher/FluentLauncher-plugins/plugins/english/dict"
	"github.com/FluentLauncher/FluentLauncher-plugins/plugins/english/translate"
	"github.com/FluentLauncher/FluentLauncher-plugins/plugins/english/vocab"
	"github.com/FluentLauncher/FluentLauncher-plugins/sdk"
)

type fakeHost struct {
	mu            sync.Mutex
	cfg           pluginsdk.HostConfiguration
	settings      map[string]any
	clipboardText string
	notices       []pluginsdk.Notice
	shownQueries  []string
	saveDialogOut string
	revealed      []string
}

func newFakeHost(t *testing.T) *fakeHost {
	t.Helper()
	base := t.TempDir()
	return &fakeHost{
		cfg: pluginsdk.HostConfiguration{
			APIVersion:  1,
			HostVersion: "1.0.0",
			Locale:      "zh-Hans",
			DataDir:     filepath.Join(base, "data"),
			CacheDir:    filepath.Join(base, "cache"),
			Services: []pluginsdk.HostService{
				{Name: "ui.notify", Version: 1},
				{Name: "settings.get", Version: 1},
				{Name: "settings.set", Version: 1},
				{Name: "clipboard.readText", Version: 1},
				{Name: "clipboard.writeText", Version: 1},
				{Name: "launcher.show", Version: 1},
				{Name: "dialogs.save", Version: 1},
				{Name: "shell.reveal", Version: 1},
			},
		},
		settings: map[string]any{
			"translateProvider": "auto",
			"enableFreeDict":    true,
			"dailyReviewLimit":  15,
		},
	}
}

func (f *fakeHost) Supports(service string, version int) bool {
	for _, s := range f.cfg.Services {
		if s.Name == service && s.Version >= version {
			return true
		}
	}
	return false
}

func (f *fakeHost) Configuration() pluginsdk.HostConfiguration { return f.cfg }

func (f *fakeHost) Call(_ context.Context, method string, params any, result any) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	switch method {
	case "settings.get":
		raw, _ := json.Marshal(map[string]any{"values": f.settings})
		return json.Unmarshal(raw, result)
	case "ui.notify":
		raw, _ := json.Marshal(params)
		var n pluginsdk.Notice
		_ = json.Unmarshal(raw, &n)
		f.notices = append(f.notices, n)
		return nil
	case "clipboard.readText":
		raw, _ := json.Marshal(map[string]string{"text": f.clipboardText})
		return json.Unmarshal(raw, result)
	case "launcher.show":
		raw, _ := json.Marshal(params)
		var p struct {
			Query string `json:"query"`
		}
		_ = json.Unmarshal(raw, &p)
		f.shownQueries = append(f.shownQueries, p.Query)
		return nil
	case "dialogs.save":
		if f.saveDialogOut == "" {
			raw, _ := json.Marshal(map[string]any{"cancelled": true})
			return json.Unmarshal(raw, result)
		}
		raw, _ := json.Marshal(map[string]any{"path": f.saveDialogOut, "cancelled": false})
		return json.Unmarshal(raw, result)
	case "shell.reveal":
		raw, _ := json.Marshal(params)
		var p struct {
			Target string `json:"target"`
		}
		_ = json.Unmarshal(raw, &p)
		f.revealed = append(f.revealed, p.Target)
		return nil
	default:
		return errors.New("unsupported method: " + method)
	}
}

type mockTranslator struct {
	calls atomic.Int32
	fn    func(ctx context.Context, req translate.Request) (*translate.RichEntry, error)
}

func (m *mockTranslator) Name() string { return "mock" }
func (m *mockTranslator) Translate(ctx context.Context, req translate.Request) (*translate.RichEntry, error) {
	m.calls.Add(1)
	return m.fn(ctx, req)
}

func newTestPlugin(t *testing.T) (*englishPlugin, *fakeHost) {
	t.Helper()
	tsv := strings.Join([]string{
		"implement\tˈɪmplɪmənt\tvt. 实施，执行\\nn. 工具\t\tCET4 CET6 IELTS\tp:implemented/d:implemented/i:implementing/3:implements",
		"implementation\tˌɪmplɪmenˈteɪʃn\tn. 实施；履行\t\tCET6 IELTS\ts:implementations",
		"imply\tɪmˈplaɪ\tvt. 暗示；意味\t\tCET4 IELTS\tp:implied/d:implied/i:implying/3:implies",
	}, "\n")
	ld, err := dict.NewLocalDictFromReader(strings.NewReader(tsv), false)
	if err != nil {
		t.Fatalf("load test dict: %v", err)
	}

	fh := newFakeHost(t)
	fixedNow := func() time.Time { return time.Date(2026, 12, 5, 10, 0, 0, 0, time.UTC) }
	st := vocab.NewStore(fh.cfg.DataDir)
	st.SetClock(fixedNow)
	p := &englishPlugin{
		cfg:       defaultConfig(),
		debounce:  15 * time.Millisecond,
		nowFn:     fixedNow,
		localDict: ld,
		freeDict:  dict.NewFreeDictClient(),
		edgeTr:    translate.NewEdgeTranslator(),
		googleTr:  translate.NewGoogleTranslator(),
		cache:     translate.NewCache(fh.cfg.CacheDir),
		store:     st,
		state:     newUserStateStore(fh.cfg.DataDir),
		player:    audio.NewPlayer(fh.cfg.CacheDir),
		metaMap:   make(map[string]cachedResultMeta),
	}
	p.SetHost(fh)
	t.Cleanup(p.Close)
	return p, fh
}

func TestNilHostDegradation(t *testing.T) {
	tsv := "apple\tˈæpl\tn. 苹果\t\tZK CET4\ts:apples\n"
	ld, _ := dict.NewLocalDictFromReader(strings.NewReader(tsv), false)
	dir := t.TempDir()

	p := &englishPlugin{
		cfg:       defaultConfig(),
		dataDir:   dir,
		cacheDir:  filepath.Join(dir, "cache"),
		debounce:  5 * time.Millisecond,
		nowFn:     time.Now,
		localDict: ld,
		cache:     translate.NewCache(filepath.Join(dir, "cache")),
		store:     vocab.NewStore(dir),
		metaMap:   make(map[string]cachedResultMeta),
	}

	results, err := p.Query(context.Background(), pluginsdk.Query{Keyword: "en", Text: "apple"})
	if err != nil || len(results) != 1 || !strings.Contains(results[0].Title, "apple") {
		t.Fatalf("nil-host word query failed: results=%+v err=%v", results, err)
	}
	if err := p.Execute(context.Background(), pluginsdk.ExecuteRequest{ResultID: results[0].ID, ActionID: "vocab:save"}); err != nil {
		t.Fatalf("nil-host vocab save failed: %v", err)
	}
	reviewResults, err := p.Query(context.Background(), pluginsdk.Query{Keyword: "en", Text: ""})
	if err != nil || len(reviewResults) != 2 {
		t.Fatalf("nil-host review query expected summary + 1 item, got %d (err=%v)", len(reviewResults), err)
	}
}

func TestWordLookupSaveReviewAndExportFlow(t *testing.T) {
	p, fh := newTestPlugin(t)
	fh.clipboardText = "We will implement the new plugin protocol today."

	// 1. Lookup inflected form -> lemmatizes to implement + prefix matches.
	results, err := p.Query(context.Background(), pluginsdk.Query{Keyword: "en", Text: "implemented"})
	if err != nil || len(results) == 0 {
		t.Fatalf("Query failed: results=%+v err=%v", results, err)
	}
	if results[0].ID != "word:implement" || !strings.Contains(results[0].Subtitle, "词形还原") {
		t.Fatalf("expected lemmatized 'implement', got %+v", results[0])
	}

	// 2. Save to vocab; should automatically attach clipboard context sentence.
	if err := p.Execute(context.Background(), pluginsdk.ExecuteRequest{
		ResultID: "word:implement",
		ActionID: "vocab:save",
	}); err != nil {
		t.Fatalf("vocab:save failed: %v", err)
	}
	saved, ok := p.store.Get("implement")
	if !ok {
		t.Fatal("expected 'implement' in vocab store")
	}
	if saved.ContextSentence != fh.clipboardText {
		t.Fatalf("expected clipboard context captured, got %q", saved.ContextSentence)
	}

	// 3. Review queue via `en r`.
	revResults, err := p.Query(context.Background(), pluginsdk.Query{Keyword: "en", Text: "r"})
	if err != nil || len(revResults) != 2 {
		t.Fatalf("expected summary + 1 due item, got %d (err=%v)", len(revResults), err)
	}
	if !strings.Contains(revResults[0].Title, "今日待复习：1") {
		t.Fatalf("unexpected review summary title: %q", revResults[0].Title)
	}
	if strings.Contains(revResults[1].Title, "实施") {
		t.Fatalf("review title should not spoil Chinese meaning: %q", revResults[1].Title)
	}

	// 4. Mark as Good (SM-2 grade 4).
	if err := p.Execute(context.Background(), pluginsdk.ExecuteRequest{
		ResultID: revResults[1].ID,
		ActionID: "review:good",
	}); err != nil {
		t.Fatalf("review:good failed: %v", err)
	}
	_, due := p.store.Stats(p.now())
	if due != 0 {
		t.Fatalf("expected 0 due after review:good, got %d", due)
	}

	// 5. Export Anki TSV via dialogs.save.
	outTSV := filepath.Join(t.TempDir(), "anki.tsv")
	fh.saveDialogOut = outTSV
	if err := p.Execute(context.Background(), pluginsdk.ExecuteRequest{
		ResultID: "review:summary",
		ActionID: "export:anki",
	}); err != nil {
		t.Fatalf("export:anki failed: %v", err)
	}
	raw, err := os.ReadFile(outTSV)
	if err != nil || !strings.Contains(string(raw), "implement") {
		t.Fatalf("expected exported Anki TSV containing 'implement', err=%v content=%q", err, string(raw))
	}
}

func TestTranslateRoutingDebounceCancelCacheAndMissingKey(t *testing.T) {
	p, fh := newTestPlugin(t)
	p.debounce = 80 * time.Millisecond

	mock := &mockTranslator{
		fn: func(_ context.Context, req translate.Request) (*translate.RichEntry, error) {
			return &translate.RichEntry{
				Query:       req.Text,
				IsSentence:  true,
				Translation: "我们明天将实现这个新功能。",
				Source:      "Bing 免费翻译",
			}, nil
		},
	}
	p.translatorFactory = func(cfg Config) (translate.Translator, error) {
		if cfg.TranslateProvider == "baidu" && cfg.APIKeyID == "" {
			return nil, &translate.MissingCredentialsError{Provider: "百度翻译", Hint: "请填写 AppID"}
		}
		return mock, nil
	}

	// 1. Context cancellation during debounce must abort without calling translator.
	ctx, cancel := context.WithCancel(context.Background())
	go func() {
		time.Sleep(20 * time.Millisecond)
		cancel()
	}()
	if _, err := p.Query(ctx, pluginsdk.Query{Keyword: "fy", Text: "We will implement this tomorrow."}); !errors.Is(err, context.Canceled) {
		t.Fatalf("expected context.Canceled during debounce, got %v", err)
	}
	if mock.calls.Load() != 0 {
		t.Fatalf("translator should not be called when canceled during debounce, got %d", mock.calls.Load())
	}

	// 2. Sentence via `en <with space>` routes to translation and caches result.
	p.debounce = 5 * time.Millisecond
	res1, err := p.Query(context.Background(), pluginsdk.Query{Keyword: "en", Text: "We will implement this tomorrow."})
	if err != nil || len(res1) != 1 || !strings.Contains(res1[0].Title, "我们明天将实现这个新功能") {
		t.Fatalf("unexpected translate result: %+v err=%v", res1, err)
	}
	if mock.calls.Load() != 1 {
		t.Fatalf("expected 1 online translate call, got %d", mock.calls.Load())
	}

	// 3. Same query via `fy` hits cache with 0 additional translator calls.
	res2, err := p.Query(context.Background(), pluginsdk.Query{Keyword: "fy", Text: "We will implement this tomorrow."})
	if err != nil || len(res2) != 1 || !strings.Contains(res2[0].Subtitle, "缓存") {
		t.Fatalf("expected cached translation result, got %+v err=%v", res2, err)
	}
	if mock.calls.Load() != 1 {
		t.Fatalf("expected cache hit with no extra API call, got %d calls", mock.calls.Load())
	}

	// 4. Switching settings to baidu without key returns friendly guidance instead of error.
	fh.mu.Lock()
	fh.settings["translateProvider"] = "baidu"
	fh.mu.Unlock()
	if err := p.SettingsChanged(context.Background()); err != nil {
		t.Fatalf("SettingsChanged: %v", err)
	}
	res3, err := p.Query(context.Background(), pluginsdk.Query{Keyword: "fy", Text: "Another sentence"})
	if err != nil || len(res3) != 1 || res3[0].ID != "trans:missing-key" {
		t.Fatalf("expected friendly missing-key result, got %+v err=%v", res3, err)
	}
}

func TestLookupClipboardCommandAndFreeDictEnrich(t *testing.T) {
	p, fh := newTestPlugin(t)

	// Clipboard single word -> ShowQuery("en implement").
	fh.clipboardText = "  implement \r\n"
	if err := p.ExecuteCommand(context.Background(), pluginsdk.ExecuteCommandRequest{CommandID: "lookup-clipboard"}); err != nil {
		t.Fatalf("lookup-clipboard word failed: %v", err)
	}
	// Clipboard sentence -> ShowQuery("fy Hello world").
	fh.clipboardText = "Hello\n   world"
	if err := p.ExecuteCommand(context.Background(), pluginsdk.ExecuteCommandRequest{CommandID: "lookup-clipboard"}); err != nil {
		t.Fatalf("lookup-clipboard sentence failed: %v", err)
	}
	if len(fh.shownQueries) != 2 || fh.shownQueries[0] != "en implement" || fh.shownQueries[1] != "fy Hello world" {
		t.Fatalf("unexpected shown queries: %+v", fh.shownQueries)
	}

	// Mock Free Dictionary API and run detail:enrich.
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte(`[{"word":"implement","phonetics":[{"text":"/ˈɪmpləmənt/","audio":"https://example.com/implement-us.mp3"}],"meanings":[{"partOfSpeech":"verb","definitions":[{"definition":"Put a plan into effect.","example":"They will implement the plan next week."}]}]}]`))
	}))
	defer srv.Close()
	p.freeDict = &dict.FreeDictClient{BaseURL: srv.URL, Client: srv.Client()}

	if err := p.Execute(context.Background(), pluginsdk.ExecuteRequest{
		ResultID: "word:implement",
		ActionID: "detail:enrich",
	}); err != nil {
		t.Fatalf("detail:enrich failed: %v", err)
	}

	// Subsequent word lookup should include cached English definition & example in PreviewText.
	res, err := p.Query(context.Background(), pluginsdk.Query{Keyword: "en", Text: "implement"})
	if err != nil || len(res) == 0 {
		t.Fatalf("word query after enrich failed: %v", err)
	}
	if !strings.Contains(res[0].PreviewText, "Put a plan into effect.") || !strings.Contains(res[0].PreviewText, "They will implement the plan next week.") {
		t.Fatalf("expected enriched preview text, got:\n%s", res[0].PreviewText)
	}
}

func TestServeIOProtocolHandshakeAndQuery(t *testing.T) {
	p, _ := newTestPlugin(t)

	inR, inW := io.Pipe()
	outR, outW := io.Pipe()
	done := make(chan error, 1)
	go func() {
		done <- pluginsdk.ServeIO(pluginID, p, inR, outW)
	}()

	writeFrame := func(payload string) {
		t.Helper()
		var hdr [4]byte
		binary.BigEndian.PutUint32(hdr[:], uint32(len(payload)))
		if _, err := inW.Write(hdr[:]); err != nil {
			t.Fatalf("write header: %v", err)
		}
		if _, err := inW.Write([]byte(payload)); err != nil {
			t.Fatalf("write body: %v", err)
		}
	}
	readFrame := func() map[string]any {
		t.Helper()
		var hdr [4]byte
		if _, err := io.ReadFull(outR, hdr[:]); err != nil {
			t.Fatalf("read header: %v", err)
		}
		buf := make([]byte, binary.BigEndian.Uint32(hdr[:]))
		if _, err := io.ReadFull(outR, buf); err != nil {
			t.Fatalf("read body: %v", err)
		}
		var msg map[string]any
		if err := json.Unmarshal(buf, &msg); err != nil {
			t.Fatalf("unmarshal frame: %v", err)
		}
		return msg
	}

	// 1. initialize
	writeFrame(`{"jsonrpc":"2.0","id":1,"method":"initialize"}`)
	initResp := readFrame()
	resBytes, _ := json.Marshal(initResp["result"])
	var initResult pluginsdk.InitializeResult
	if err := json.Unmarshal(resBytes, &initResult); err != nil {
		t.Fatalf("decode initialize result: %v", err)
	}
	if initResult.PluginID != pluginID || initResult.ProtocolVersion != pluginsdk.ProtocolVersion {
		t.Fatalf("unexpected initialize result: %+v", initResult)
	}
	for _, capName := range []string{"executeCommand", "hostServices.v1", "settings"} {
		if !slices.Contains(initResult.Capabilities, capName) {
			t.Fatalf("missing capability %q in %+v", capName, initResult.Capabilities)
		}
	}

	// 2. ping
	writeFrame(`{"jsonrpc":"2.0","id":2,"method":"ping"}`)
	pingResp := readFrame()
	if pingResp["result"] != "pong" {
		t.Fatalf("unexpected ping response: %+v", pingResp)
	}

	// 3. query
	writeFrame(`{"jsonrpc":"2.0","id":3,"method":"query","params":{"keyword":"en","text":"implement","maxResults":10,"queryVersion":1}}`)
	queryResp := readFrame()
	qBytes, _ := json.Marshal(queryResp["result"])
	if !bytes.Contains(qBytes, []byte("word:implement")) {
		t.Fatalf("expected word:implement in RPC query response, got %s", string(qBytes))
	}

	_ = inW.Close()
	if err := <-done; err != nil {
		t.Fatalf("ServeIO exited with error: %v", err)
	}
}

