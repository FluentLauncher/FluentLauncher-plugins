package translate

import (
	"context"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

func TestCacheMemoryAndDisk(t *testing.T) {
	dir := t.TempDir()
	c := NewCache(dir)
	orig := RichEntry{
		Query:       "Hello world",
		IsSentence:  true,
		Translation: "你好，世界",
		Source:      "test",
	}
	c.Set("tr", "auto|en|zh|Hello world", orig)

	var got RichEntry
	if !c.Get("tr", "auto|en|zh|Hello world", &got) {
		t.Fatal("expected memory cache hit")
	}
	if got.Translation != orig.Translation {
		t.Fatalf("mismatch: %+v", got)
	}

	// Fresh cache instance reading from disk.
	c2 := NewCache(dir)
	var diskGot RichEntry
	if !c2.Get("tr", "auto|en|zh|Hello world", &diskGot) {
		t.Fatal("expected disk cache hit")
	}
	if diskGot.Translation != orig.Translation {
		t.Fatalf("disk mismatch: %+v", diskGot)
	}
}

func TestEdgeBingFreeAndTokenCaching(t *testing.T) {
	var pageHits atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/translator":
			pageHits.Add(1)
			_, _ = w.Write([]byte(`<script>IG:"TESTIG123",params_AbusePreventionHelper = [1700000000,"tok_abc_123",3600000];</script><div data-iid="translator.5023"></div>`))
		case "/ttranslatev3":
			if err := r.ParseForm(); err != nil {
				http.Error(w, "bad form", http.StatusBadRequest)
				return
			}
			if r.FormValue("token") != "tok_abc_123" || r.FormValue("key") != "1700000000" {
				http.Error(w, "bad token", http.StatusUnauthorized)
				return
			}
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(`[{"translations":[{"text":"你好世界","to":"zh-Hans"}]}]`))
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()

	tr := NewEdgeTranslator()
	tr.BingHosts = []string{srv.URL}
	tr.EdgeAuthURL = ""
	tr.EdgeTranslateURL = ""
	tr.Client = srv.Client()

	entry, err := tr.Translate(context.Background(), Request{Text: "Hello world"})
	if err != nil {
		t.Fatalf("Translate 1 failed: %v", err)
	}
	if entry.Translation != "你好世界" || !entry.IsSentence {
		t.Fatalf("unexpected entry: %+v", entry)
	}

	// Second call should reuse cached Bing token without refetching /translator.
	if _, err := tr.Translate(context.Background(), Request{Text: "Good morning"}); err != nil {
		t.Fatalf("Translate 2 failed: %v", err)
	}
	if hits := pageHits.Load(); hits != 1 {
		t.Fatalf("expected /translator to be fetched once (cached token), got %d", hits)
	}
}

type bingRedirectTransport struct{ t *testing.T }

func (b bingRedirectTransport) RoundTrip(req *http.Request) (*http.Response, error) {
	const page = "https://www.bing.com/translator?mkt=zh-CN"
	res := &http.Response{Request: req, Header: make(http.Header), StatusCode: http.StatusOK, Body: http.NoBody}
	switch {
	case req.URL.String() == "https://cn.bing.com/translator":
		res.StatusCode = http.StatusMovedPermanently
		res.Header.Set("Location", page)
	case req.URL.String() == page:
		res.Body = io.NopCloser(strings.NewReader(`IG:"TESTIG",params_AbusePreventionHelper = [1700000000,"tok",3600000]`))
	case req.URL.Host == "www.bing.com" && req.URL.Path == "/ttranslatev3":
		defer req.Body.Close()
		if req.Method != "POST" || req.Referer() != page || req.Header.Get("Origin") != "https://www.bing.com" || req.FormValue("text") != "名单" {
			b.t.Error("translation form did not follow the final session origin")
		}
		res.Body = io.NopCloser(strings.NewReader(`[{"translations":[{"text":"list","to":"en"}]}]`))
	default:
		return nil, errors.New("unexpected Bing request: " + req.URL.Host + req.URL.Path)
	}
	return res, nil
}

func TestBingPostsToRedirectedSessionOrigin(t *testing.T) {
	tr := NewEdgeTranslator()
	tr.BingHosts = []string{"https://cn.bing.com"}
	tr.EdgeAuthURL = ""
	tr.Client.Transport = bingRedirectTransport{t}
	entry, err := tr.Translate(t.Context(), Request{Text: "名单"})
	if err != nil || entry.Translation != "list" {
		t.Fatalf("Bing result: %+v, %v", entry, err)
	}
}

func TestEdgeJWTFallback(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/auth":
			_, _ = w.Write([]byte("mock-jwt-token"))
		case "/translate":
			if r.Header.Get("Authorization") != "Bearer mock-jwt-token" {
				http.Error(w, "unauthorized", http.StatusUnauthorized)
				return
			}
			_, _ = w.Write([]byte(`[{"translations":[{"text":"欢迎使用","to":"zh-Hans"}]}]`))
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()

	tr := NewEdgeTranslator()
	tr.BingHosts = nil
	tr.EdgeAuthURL = srv.URL + "/auth"
	tr.EdgeTranslateURL = srv.URL + "/translate"
	tr.Client = srv.Client()

	entry, err := tr.Translate(context.Background(), Request{Text: "Welcome"})
	if err != nil {
		t.Fatalf("Edge JWT translate failed: %v", err)
	}
	if entry.Translation != "欢迎使用" {
		t.Fatalf("unexpected translation: %+v", entry)
	}
}

func TestGoogleGTXParse(t *testing.T) {
	sample := `[
	  [["实施新计划","Implement the new plan",null,null,10]],
	  [["verb",["实施","执行","贯彻"]]],
	  "en",null,null,null,0.9,[],[],null,null,null,null,
	  [[["We will <b>implement</b> the plan."]]]
	]`
	entry, err := ParseGoogleGTXJSON("Implement the new plan", []byte(sample))
	if err != nil {
		t.Fatalf("ParseGoogleGTXJSON: %v", err)
	}
	if entry.Translation != "实施新计划" {
		t.Fatalf("unexpected translation: %q", entry.Translation)
	}
	if len(entry.Definitions) != 1 || entry.Definitions[0].POS != "verb" {
		t.Fatalf("unexpected defs: %+v", entry.Definitions)
	}
	if len(entry.Examples) != 1 || entry.Examples[0].EN != "We will implement the plan." {
		t.Fatalf("unexpected examples: %+v", entry.Examples)
	}
}

func TestAutoTranslatorFallback(t *testing.T) {
	failing := &stubTranslator{name: "primary", err: errors.New("network down")}
	backup := &stubTranslator{name: "fallback", entry: &RichEntry{Query: "test", Translation: "测试", Source: "Google"}}

	auto := &AutoTranslator{Primary: failing, Fallback: backup}
	got, err := auto.Translate(context.Background(), Request{Text: "test"})
	if err != nil {
		t.Fatalf("AutoTranslator should fall back cleanly: %v", err)
	}
	if got.Translation != "测试" {
		t.Fatalf("unexpected fallback result: %+v", got)
	}

	// Context cancellation should abort immediately without hitting fallback.
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	autoCanceled := &AutoTranslator{
		Primary:  &stubTranslator{name: "primary", err: context.Canceled},
		Fallback: backup,
	}
	if _, err := autoCanceled.Translate(ctx, Request{Text: "test"}); !errors.Is(err, context.Canceled) {
		t.Fatalf("expected context.Canceled, got %v", err)
	}
}

func TestBaiduSignAndParse(t *testing.T) {
	// Official Baidu doc example: appid=2015063000000001, q=apple, salt=1435660288, secret=12345678
	if sign := BaiduSign("2015063000000001", "apple", "1435660288", "12345678"); sign != "f89f9594663708c1605f3d736d01d2d4" {
		t.Fatalf("unexpected baidu sign: %s", sign)
	}

	body := `{
	  "from": "en",
	  "to": "zh",
	  "trans_result": [
	    {
	      "src": "apple",
	      "dst": "苹果",
	      "dict": "{\"word_result\":{\"simple_means\":{\"symbols\":[{\"ph_en\":\"ˈæpl\",\"ph_am\":\"ˈæpəl\",\"parts\":[{\"part\":\"n.\",\"means\":[\"苹果\",\"苹果树\"]}]}]}}}"
	    }
	  ]
	}`
	entry, err := ParseBaiduJSON("apple", []byte(body))
	if err != nil {
		t.Fatalf("ParseBaiduJSON: %v", err)
	}
	if entry.Translation != "苹果" || entry.PhoneticUS != "ˈæpəl" || len(entry.Definitions) != 1 {
		t.Fatalf("unexpected baidu entry: %+v", entry)
	}

	errBody := `{"error_code":"54001","error_msg":"Invalid Sign"}`
	if _, err := ParseBaiduJSON("apple", []byte(errBody)); err == nil || !strings.Contains(err.Error(), "54001") {
		t.Fatalf("expected error for 54001, got %v", err)
	}
}

func TestTencentTC3SignatureAndParse(t *testing.T) {
	ts := time.Date(2026, 12, 5, 12, 0, 0, 0, time.UTC)
	auth := BuildTC3Authorization("AKIDtest", "SecretTest", tencentHost, tencentService, []byte(`{"SourceText":"hello"}`), ts)
	if !strings.HasPrefix(auth, "TC3-HMAC-SHA256 Credential=AKIDtest/2026-12-05/tmt/tc3_request, SignedHeaders=content-type;host, Signature=") {
		t.Fatalf("unexpected TC3 header: %s", auth)
	}
	// Deterministic check.
	auth2 := BuildTC3Authorization("AKIDtest", "SecretTest", tencentHost, tencentService, []byte(`{"SourceText":"hello"}`), ts)
	if auth != auth2 {
		t.Fatal("TC3 signature should be deterministic")
	}

	okJSON := `{"Response":{"TargetText":"你好世界","Source":"en","Target":"zh","RequestId":"req-1"}}`
	entry, err := ParseTencentJSON("Hello world", []byte(okJSON))
	if err != nil || entry.Translation != "你好世界" {
		t.Fatalf("ParseTencentJSON failed: %+v, err=%v", entry, err)
	}

	errJSON := `{"Response":{"Error":{"Code":"AuthFailure.SignatureFailure","Message":"bad signature"}}}`
	if _, err := ParseTencentJSON("Hello", []byte(errJSON)); err == nil || !strings.Contains(err.Error(), "SignatureFailure") {
		t.Fatalf("expected tencent error, got %v", err)
	}
}

func TestAzureTranslateAndDictionaryParse(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Ocp-Apim-Subscription-Key") != "az-key" || r.Header.Get("Ocp-Apim-Subscription-Region") != "eastasia" {
			http.Error(w, "missing key", http.StatusUnauthorized)
			return
		}
		switch r.URL.Path {
		case "/translate":
			_, _ = w.Write([]byte(`[{"translations":[{"text":"实施","to":"zh-Hans"}]}]`))
		case "/dictionary/lookup":
			_, _ = w.Write([]byte(`[{"translations":[{"displayTarget":"实施","posTag":"VERB","confidence":0.9},{"displayTarget":"工具","posTag":"NOUN","confidence":0.6}]}]`))
		case "/dictionary/examples":
			_, _ = w.Write([]byte(`[{"examples":[{"sourcePrefix":"We will ","sourceTerm":"implement","sourceSuffix":" it.","targetPrefix":"我们将","targetTerm":"实施","targetSuffix":"它。"}]}]`))
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()

	az := NewAzureTranslator("az-key", "eastasia")
	az.BaseURL = srv.URL
	az.Client = srv.Client()

	entry, err := az.Translate(context.Background(), Request{Text: "implement", From: "en", To: "zh"})
	if err != nil {
		t.Fatalf("Azure Translate failed: %v", err)
	}
	if entry.Translation != "实施" {
		t.Fatalf("unexpected translation: %q", entry.Translation)
	}
	if len(entry.Definitions) != 2 {
		t.Fatalf("expected 2 POS definitions from /dictionary/lookup, got %+v", entry.Definitions)
	}
	if len(entry.Examples) != 1 || entry.Examples[0].EN != "We will implement it." || entry.Examples[0].ZH != "我们将实施它。" {
		t.Fatalf("unexpected bilingual examples: %+v", entry.Examples)
	}
}

func TestBuildTranslatorMissingCredentials(t *testing.T) {
	for _, provider := range []string{"baidu", "tencent", "azure"} {
		_, err := BuildTranslator(ProviderConfig{Provider: provider}, nil, nil)
		var miss *MissingCredentialsError
		if !errors.As(err, &miss) {
			t.Fatalf("provider %s: expected MissingCredentialsError, got %v", provider, err)
		}
	}
	if _, err := BuildTranslator(ProviderConfig{Provider: "off"}, nil, nil); !errors.Is(err, ErrDisabled) {
		t.Fatalf("expected ErrDisabled, got %v", err)
	}
}

func TestMultiLanguageRoutingAndCodes(t *testing.T) {
	// Shortcut target syntax
	if dst, txt := ParseQueryTarget(">ja 明天见"); dst != LangJa || txt != "明天见" {
		t.Fatalf("ParseQueryTarget >ja failed: dst=%q txt=%q", dst, txt)
	}
	if dst, txt := ParseQueryTarget("to:ko 谢谢"); dst != LangKo || txt != "谢谢" {
		t.Fatalf("ParseQueryTarget to:ko failed: dst=%q txt=%q", dst, txt)
	}
	if dst, txt := ParseQueryTarget("->en 你好世界"); dst != LangEn || txt != "你好世界" {
		t.Fatalf("ParseQueryTarget ->en failed: dst=%q txt=%q", dst, txt)
	}
	if dst, txt := ParseQueryTarget("normal sentence"); dst != "" || txt != "normal sentence" {
		t.Fatalf("ParseQueryTarget plain failed: dst=%q txt=%q", dst, txt)
	}

	// Smart direction handles Japanese Kana (with Kanji) and Korean Hangul as foreign -> zh-Hans.
	if from, to := ResolveLangPair("日本語を勉強します", LangAuto, LangSmart); from != LangJa || to != LangZhHans {
		t.Fatalf("Japanese smart direction failed: %s -> %s", from, to)
	}
	if from, to := ResolveLangPair("안녕하세요", LangAuto, LangSmart); from != LangKo || to != LangZhHans {
		t.Fatalf("Korean smart direction failed: %s -> %s", from, to)
	}
	if from, to := ResolveLangPair("人工智能", LangAuto, LangSmart); from != LangZhHans || to != LangEn {
		t.Fatalf("Chinese smart direction failed: %s -> %s", from, to)
	}
	// Explicit target overrides smart direction.
	if from, to := ResolveLangPair("明天见", LangAuto, LangJa); from != LangAuto || to != LangJa {
		t.Fatalf("explicit ja target failed: %s -> %s", from, to)
	}

	// Provider code mappings across non-English languages.
	if baiduLangCode(LangJa, false) != "jp" || baiduLangCode(LangKo, false) != "kor" || baiduLangCode(LangFr, false) != "fra" {
		t.Fatal("unexpected baidu multi-lang codes")
	}
	if tencentLangCode(LangZhHant, false) != "zh-TW" || tencentLangCode(LangJa, false) != "ja" {
		t.Fatal("unexpected tencent multi-lang codes")
	}
	if googleLangCode(LangZhHant, false) != "zh-TW" || bingLangCode(LangZhHant, false) != "zh-Hant" {
		t.Fatal("unexpected google/bing traditional chinese codes")
	}
}

type stubTranslator struct {
	name  string
	entry *RichEntry
	err   error
}

func (s *stubTranslator) Name() string { return s.name }
func (s *stubTranslator) Translate(context.Context, Request) (*RichEntry, error) {
	return s.entry, s.err
}

type delayedTranslator struct {
	name  string
	delay time.Duration
	entry *RichEntry
	err   error
}

func (d *delayedTranslator) Name() string { return d.name }
func (d *delayedTranslator) Translate(ctx context.Context, _ Request) (*RichEntry, error) {
	timer := time.NewTimer(d.delay)
	defer timer.Stop()
	select {
	case <-ctx.Done():
		return nil, ctx.Err()
	case <-timer.C:
		return d.entry, d.err
	}
}

func TestEdgeBingSingleflightHandshake(t *testing.T) {
	var pageHits atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/translator":
			pageHits.Add(1)
			time.Sleep(40 * time.Millisecond)
			_, _ = w.Write([]byte(`<script>IG:"TESTIG",params_AbusePreventionHelper = [1700000000,"tok_sf",3600000];</script><div data-iid="translator.5023"></div>`))
		case "/ttranslatev3":
			_, _ = w.Write([]byte(`[{"translations":[{"text":"你好","to":"zh-Hans"}]}]`))
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()

	tr := NewEdgeTranslator()
	tr.BingHosts = []string{srv.URL}
	tr.EdgeAuthURL = ""
	tr.EdgeTranslateURL = ""
	tr.Client = srv.Client()

	var wg sync.WaitGroup
	for range 4 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			if _, err := tr.Translate(context.Background(), Request{Text: "hello"}); err != nil {
				t.Errorf("concurrent Translate failed: %v", err)
			}
		}()
	}
	wg.Wait()
	if hits := pageHits.Load(); hits != 1 {
		t.Fatalf("expected singleflight /translator fetch = 1, got %d", hits)
	}
}

func TestAutoTranslatorHedgedRace(t *testing.T) {
	slowPrimary := &delayedTranslator{
		name:  "slow-primary",
		delay: 400 * time.Millisecond,
		entry: &RichEntry{Query: "hello", Translation: "慢结果", Source: "primary"},
	}
	fastFallback := &delayedTranslator{
		name:  "fast-fallback",
		delay: 15 * time.Millisecond,
		entry: &RichEntry{Query: "hello", Translation: "快结果", Source: "fallback"},
	}

	auto := &AutoTranslator{
		Primary:    slowPrimary,
		Fallback:   fastFallback,
		HedgeDelay: 30 * time.Millisecond,
	}
	start := time.Now()
	got, err := auto.Translate(context.Background(), Request{Text: "hello"})
	if err != nil {
		t.Fatalf("hedged Translate failed: %v", err)
	}
	if got.Translation != "快结果" {
		t.Fatalf("expected fast fallback to win hedge race, got %+v", got)
	}
	if elapsed := time.Since(start); elapsed >= 250*time.Millisecond {
		t.Fatalf("hedged race took too long: %v", elapsed)
	}
}

func TestCacheNegativeAndAsyncWrite(t *testing.T) {
	dir := t.TempDir()
	c := NewCache(dir)
	c.SetAsyncWrite(true)
	defer c.Close()

	var out RichEntry
	if c.Get("tr", "missing-key", &out) {
		t.Fatal("expected miss")
	}
	c.SetNegative("freedict", "notfoundword", time.Minute)
	if !c.IsNegative("freedict", "notfoundword") {
		t.Fatal("expected negative cache hit")
	}

	c.Set("tr", "async-key", RichEntry{Query: "hi", Translation: "嗨"})
	if !c.Get("tr", "async-key", &out) || out.Translation != "嗨" {
		t.Fatalf("expected immediate memory hit, got %+v", out)
	}
	c.Flush()

	c2 := NewCache(dir)
	var diskOut RichEntry
	if !c2.Get("tr", "async-key", &diskOut) || diskOut.Translation != "嗨" {
		t.Fatalf("expected flushed disk hit, got %+v", diskOut)
	}
}
