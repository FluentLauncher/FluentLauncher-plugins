package translate

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/cookiejar"
	"net/url"
	"regexp"
	"strings"
	"sync"
	"time"
)

const (
	defaultBingHosts       = "https://cn.bing.com,https://www.bing.com"
	defaultEdgeAuthURL     = "https://edge.microsoft.com/translate/auth"
	defaultEdgeTranslateEP = "https://api-edge.cognitive.microsofttranslator.com/translate"
	edgeBrowserUA          = "Mozilla/5.0 (Windows NT 10.0; Win64; x64) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/131.0.0.0 Safari/537.36 Edg/131.0.0.0"
)

var (
	reBingIG    = regexp.MustCompile(`IG:"([^"]+)"`)
	reBingIID   = regexp.MustCompile(`data-iid="([^"]+)"`)
	reBingAbuse = regexp.MustCompile(`params_AbusePreventionHelper\s*=\s*\[(\d+),"([^"]+)"`)
)

type bingSession struct {
	host      string
	ig        string
	iid       string
	key       string
	token     string
	fetchedAt time.Time
	seq       int
}

type edgeJWT struct {
	token     string
	fetchedAt time.Time
}

// EdgeTranslator calls keyless Microsoft Bing/Edge translation endpoints (China-accessible)
// with short-lived session/JWT caching.
type EdgeTranslator struct {
	// BingHosts overrides the Bing base URLs tried in order (defaults to cn.bing.com then www.bing.com).
	BingHosts []string
	// EdgeAuthURL and EdgeTranslateURL allow fallback/testing of the Edge JWT endpoint.
	EdgeAuthURL      string
	EdgeTranslateURL string
	Client           *http.Client

	mu      sync.Mutex
	bing    *bingSession
	jwt     *edgeJWT
	jarInit sync.Once
	jar     http.CookieJar
}

// NewEdgeTranslator constructs an EdgeTranslator with cookie jar and timeouts.
func NewEdgeTranslator() *EdgeTranslator {
	jar, _ := cookiejar.New(nil)
	return &EdgeTranslator{
		BingHosts:        strings.Split(defaultBingHosts, ","),
		EdgeAuthURL:      defaultEdgeAuthURL,
		EdgeTranslateURL: defaultEdgeTranslateEP,
		Client: &http.Client{
			Timeout: 10 * time.Second,
			Jar:     jar,
		},
		jar: jar,
	}
}

func (e *EdgeTranslator) Name() string { return "edge_free" }

// Warmup pre-fetches a Bing translator session in the background so the first
// sentence translation does not pay the HTML handshake latency.
func (e *EdgeTranslator) Warmup(ctx context.Context) {
	if len(e.BingHosts) == 0 {
		return
	}
	_, _ = e.getBingSession(ctx, false)
}

func (e *EdgeTranslator) httpClient() *http.Client {
	if e.Client != nil {
		if e.Client.Jar == nil {
			e.jarInit.Do(func() {
				e.jar, _ = cookiejar.New(nil)
			})
			c := *e.Client
			c.Jar = e.jar
			return &c
		}
		return e.Client
	}
	e.jarInit.Do(func() {
		e.jar, _ = cookiejar.New(nil)
	})
	return &http.Client{Timeout: 10 * time.Second, Jar: e.jar}
}

// Translate translates text using Bing free web endpoint first, falling back to Edge JWT endpoint.
func (e *EdgeTranslator) Translate(ctx context.Context, req Request) (*RichEntry, error) {
	text := strings.TrimSpace(req.Text)
	if text == "" {
		return nil, errors.New("待翻译文本不能为空")
	}

	from, to := req.From, req.To
	if from == "" || to == "" {
		from, to = DetectDirection(text)
	}

	var bingErr error
	if len(e.BingHosts) > 0 {
		entry, err := e.translateViaBing(ctx, text, from, to)
		if err == nil {
			return entry, nil
		}
		bingErr = err
		if ctx.Err() != nil {
			return nil, ctx.Err()
		}
	}

	if e.EdgeAuthURL != "" && e.EdgeTranslateURL != "" {
		entry, err := e.translateViaEdgeJWT(ctx, text, from, to)
		if err == nil {
			return entry, nil
		}
		if bingErr != nil {
			return nil, fmt.Errorf("Edge/Bing 免费翻译失败 (Bing: %v; Edge: %w)", bingErr, err)
		}
		return nil, err
	}
	return nil, bingErr
}

func (e *EdgeTranslator) translateViaBing(ctx context.Context, text, from, to string) (*RichEntry, error) {
	sess, err := e.getBingSession(ctx, false)
	if err != nil {
		return nil, err
	}
	entry, err := e.doBingTranslate(ctx, sess, text, from, to)
	if err == nil {
		return entry, nil
	}
	if ctx.Err() != nil {
		return nil, ctx.Err()
	}
	// Retry once with refreshed session in case token expired.
	sess, rerr := e.getBingSession(ctx, true)
	if rerr != nil {
		return nil, err
	}
	return e.doBingTranslate(ctx, sess, text, from, to)
}

func (e *EdgeTranslator) getBingSession(ctx context.Context, force bool) (*bingSession, error) {
	e.mu.Lock()
	if !force && e.bing != nil && time.Since(e.bing.fetchedAt) < 8*time.Minute {
		e.bing.seq++
		cp := *e.bing
		e.mu.Unlock()
		return &cp, nil
	}
	e.mu.Unlock()

	var lastErr error
	for _, host := range e.BingHosts {
		host = strings.TrimRight(strings.TrimSpace(host), "/")
		if host == "" {
			continue
		}
		sess, err := e.fetchBingSession(ctx, host)
		if err == nil {
			e.mu.Lock()
			e.bing = sess
			cp := *sess
			e.mu.Unlock()
			return &cp, nil
		}
		lastErr = err
		if ctx.Err() != nil {
			return nil, ctx.Err()
		}
	}
	if lastErr == nil {
		lastErr = errors.New("未配置 Bing 翻译主机")
	}
	return nil, lastErr
}

func (e *EdgeTranslator) fetchBingSession(ctx context.Context, host string) (*bingSession, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, host+"/translator", nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("User-Agent", edgeBrowserUA)
	req.Header.Set("Accept-Language", "zh-CN,zh;q=0.9,en;q=0.8")

	resp, err := e.httpClient().Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("获取 Bing 翻译会话失败 (HTTP %d)", resp.StatusCode)
	}
	body, err := io.ReadAll(io.LimitReader(resp.Body, 2<<20))
	if err != nil {
		return nil, err
	}
	html := string(body)

	igMatch := reBingIG.FindStringSubmatch(html)
	abuseMatch := reBingAbuse.FindStringSubmatch(html)
	if len(igMatch) < 2 || len(abuseMatch) < 3 {
		return nil, errors.New("未能从 Bing 页面提取翻译令牌")
	}
	iid := "translator.5023"
	if iidMatch := reBingIID.FindStringSubmatch(html); len(iidMatch) >= 2 {
		iid = iidMatch[1]
	}

	return &bingSession{
		host:      host,
		ig:        igMatch[1],
		iid:       iid,
		key:       abuseMatch[1],
		token:     abuseMatch[2],
		fetchedAt: time.Now(),
		seq:       1,
	}, nil
}

func (e *EdgeTranslator) doBingTranslate(ctx context.Context, sess *bingSession, text, from, to string) (*RichEntry, error) {
	form := url.Values{}
	form.Set("fromLang", bingLangCode(from, true))
	form.Set("to", bingLangCode(to, false))
	form.Set("text", text)
	form.Set("token", sess.token)
	form.Set("key", sess.key)
	form.Set("tryFetchingGenderDebiasedTranslations", "true")

	endpoint := fmt.Sprintf("%s/ttranslatev3?isVertical=1&IG=%s&IID=%s.%d",
		sess.host, url.QueryEscape(sess.ig), url.QueryEscape(sess.iid), sess.seq)
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, endpoint, strings.NewReader(form.Encode()))
	if err != nil {
		return nil, err
	}
	req.Header.Set("User-Agent", edgeBrowserUA)
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	req.Header.Set("Referer", sess.host+"/translator")
	req.Header.Set("Origin", sess.host)

	resp, err := e.httpClient().Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()

	body, err := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	if err != nil {
		return nil, err
	}
	if resp.StatusCode != http.StatusOK || len(bytes.TrimSpace(body)) == 0 {
		return nil, fmt.Errorf("Bing 翻译接口返回异常 (HTTP %d)", resp.StatusCode)
	}

	return ParseMicrosoftTranslateJSON(text, body, "Bing 免费翻译")
}

func (e *EdgeTranslator) translateViaEdgeJWT(ctx context.Context, text, from, to string) (*RichEntry, error) {
	token, err := e.getEdgeJWT(ctx, false)
	if err != nil {
		return nil, err
	}
	entry, status, err := e.doEdgeJWTTranslate(ctx, token, text, from, to)
	if err == nil {
		return entry, nil
	}
	if (status == http.StatusUnauthorized || status == http.StatusForbidden) && ctx.Err() == nil {
		token, rerr := e.getEdgeJWT(ctx, true)
		if rerr == nil {
			entry, _, err = e.doEdgeJWTTranslate(ctx, token, text, from, to)
			return entry, err
		}
	}
	return nil, err
}

func (e *EdgeTranslator) getEdgeJWT(ctx context.Context, force bool) (string, error) {
	e.mu.Lock()
	if !force && e.jwt != nil && time.Since(e.jwt.fetchedAt) < 8*time.Minute {
		tok := e.jwt.token
		e.mu.Unlock()
		return tok, nil
	}
	e.mu.Unlock()

	req, err := http.NewRequestWithContext(ctx, http.MethodGet, e.EdgeAuthURL, nil)
	if err != nil {
		return "", err
	}
	req.Header.Set("User-Agent", edgeBrowserUA)

	resp, err := e.httpClient().Do(req)
	if err != nil {
		return "", err
	}
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusOK {
		return "", fmt.Errorf("获取 Edge Token 失败 (HTTP %d)", resp.StatusCode)
	}
	body, err := io.ReadAll(io.LimitReader(resp.Body, 32*1024))
	if err != nil {
		return "", err
	}
	tok := strings.TrimSpace(string(body))
	if tok == "" {
		return "", errors.New("Edge Token 为空")
	}

	e.mu.Lock()
	e.jwt = &edgeJWT{token: tok, fetchedAt: time.Now()}
	e.mu.Unlock()
	return tok, nil
}

func (e *EdgeTranslator) doEdgeJWTTranslate(ctx context.Context, token, text, from, to string) (*RichEntry, int, error) {
	q := url.Values{}
	q.Set("api-version", "3.0")
	q.Set("to", bingLangCode(to, false))
	if from != "" && from != "auto" {
		q.Set("from", bingLangCode(from, false))
	}
	endpoint := e.EdgeTranslateURL + "?" + q.Encode()
	payload, _ := json.Marshal([]map[string]string{{"Text": text}})

	req, err := http.NewRequestWithContext(ctx, http.MethodPost, endpoint, bytes.NewReader(payload))
	if err != nil {
		return nil, 0, err
	}
	req.Header.Set("Authorization", "Bearer "+token)
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("User-Agent", edgeBrowserUA)

	resp, err := e.httpClient().Do(req)
	if err != nil {
		return nil, 0, err
	}
	defer resp.Body.Close()

	body, err := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	if err != nil {
		return nil, resp.StatusCode, err
	}
	if resp.StatusCode != http.StatusOK {
		return nil, resp.StatusCode, fmt.Errorf("Edge 翻译失败 (HTTP %d)", resp.StatusCode)
	}
	entry, err := ParseMicrosoftTranslateJSON(text, body, "Edge 免费翻译")
	return entry, resp.StatusCode, err
}

// ParseMicrosoftTranslateJSON parses the shared Microsoft Translator v3 / Bing ttranslatev3 JSON array.
func ParseMicrosoftTranslateJSON(query string, body []byte, source string) (*RichEntry, error) {
	var payload []struct {
		DetectedLanguage *struct {
			Language string `json:"language"`
		} `json:"detectedLanguage"`
		Translations []struct {
			Text string `json:"text"`
			To   string `json:"to"`
		} `json:"translations"`
	}
	if err := json.Unmarshal(body, &payload); err != nil {
		return nil, fmt.Errorf("解析微软翻译响应失败: %w", err)
	}
	if len(payload) == 0 || len(payload[0].Translations) == 0 {
		return nil, errors.New("微软翻译返回空结果")
	}
	translated := strings.TrimSpace(payload[0].Translations[0].Text)
	if translated == "" {
		return nil, errors.New("微软翻译返回空译文")
	}
	detected := ""
	if payload[0].DetectedLanguage != nil {
		detected = NormalizeLangCode(payload[0].DetectedLanguage.Language)
	}
	return &RichEntry{
		Query:        query,
		IsSentence:   !IsSingleWord(query),
		DetectedLang: detected,
		TargetLang:   NormalizeLangCode(payload[0].Translations[0].To),
		Translation:  translated,
		Source:       source,
	}, nil
}

func bingLangCode(lang string, allowAutoDetect bool) string {
	switch NormalizeLangCode(lang) {
	case LangZhHans:
		return "zh-Hans"
	case LangZhHant:
		return "zh-Hant"
	case LangEn:
		return "en"
	case LangJa:
		return "ja"
	case LangKo:
		return "ko"
	case LangFr:
		return "fr"
	case LangDe:
		return "de"
	case LangEs:
		return "es"
	case LangRu:
		return "ru"
	default:
		if allowAutoDetect {
			return "auto-detect"
		}
		return "zh-Hans"
	}
}
