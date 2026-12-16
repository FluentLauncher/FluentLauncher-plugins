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
	defaultBingHosts         = "https://cn.bing.com,https://www.bing.com"
	defaultEdgeAuthURL       = "https://edge.microsoft.com/translate/auth"
	defaultEdgeTranslateEP   = "https://api-edge.cognitive.microsofttranslator.com/translate"
	edgeBrowserUA            = "Mozilla/5.0 (Windows NT 10.0; Win64; x64) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/131.0.0.0 Safari/537.36 Edg/131.0.0.0"
	endpointFailThreshold    = 2
	endpointCooldownDuration = 3 * time.Minute
)

var (
	reBingIG    = regexp.MustCompile(`IG:"([^"]+)"`)
	reBingIID   = regexp.MustCompile(`data-iid="([^"]+)"`)
	reBingAbuse = regexp.MustCompile(`params_AbusePreventionHelper\s*=\s*\[(\d+),"([^"]+)"`)
)

type bingSession struct {
	host      string
	referer   string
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

type bingSessionFlight struct {
	done chan struct{}
	sess *bingSession
	err  error
}

type edgeJWTFlight struct {
	done  chan struct{}
	token string
	err   error
}

// EdgeTranslator calls keyless Microsoft Bing/Edge translation endpoints (China-accessible)
// with short-lived session/JWT caching, singleflight handshakes, and endpoint cooldowns.
type EdgeTranslator struct {
	// BingHosts overrides the Bing base URLs tried in order (defaults to cn.bing.com then www.bing.com).
	BingHosts []string
	// EdgeAuthURL and EdgeTranslateURL allow fallback/testing of the Edge JWT endpoint.
	EdgeAuthURL      string
	EdgeTranslateURL string
	Client           *http.Client

	mu                sync.Mutex
	bing              *bingSession
	jwt               *edgeJWT
	bingFlight        *bingSessionFlight
	jwtFlight         *edgeJWTFlight
	hostCooldown      map[string]time.Time
	bingFails         int
	bingCooldownUntil time.Time
	jwtFails          int
	jwtCooldownUntil  time.Time
	jarInit           sync.Once
	jar               http.CookieJar
}

// NewEdgeTranslator constructs an EdgeTranslator with cookie jar, pooled transport, and timeouts.
func NewEdgeTranslator() *EdgeTranslator {
	jar, _ := cookiejar.New(nil)
	return &EdgeTranslator{
		BingHosts:        strings.Split(defaultBingHosts, ","),
		EdgeAuthURL:      defaultEdgeAuthURL,
		EdgeTranslateURL: defaultEdgeTranslateEP,
		Client: &http.Client{
			Timeout:   10 * time.Second,
			Transport: SharedTransport(),
			Jar:       jar,
		},
		hostCooldown: make(map[string]time.Time),
		jar:          jar,
	}
}

func (e *EdgeTranslator) Name() string { return "edge_free" }

// InCooldown reports whether all configured Bing/Edge endpoints are currently in failure cooldown.
func (e *EdgeTranslator) InCooldown() bool {
	now := time.Now()
	e.mu.Lock()
	defer e.mu.Unlock()
	hasBing := len(e.BingHosts) > 0
	hasJWT := e.EdgeAuthURL != "" && e.EdgeTranslateURL != ""
	if !hasBing && !hasJWT {
		return true
	}
	bingCool := !hasBing || now.Before(e.bingCooldownUntil)
	jwtCool := !hasJWT || now.Before(e.jwtCooldownUntil)
	return bingCool && jwtCool
}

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
	return &http.Client{Timeout: 10 * time.Second, Transport: SharedTransport(), Jar: e.jar}
}

// Translate translates text using Bing free web endpoint first, falling back to Edge JWT endpoint.
// Endpoints in failure cooldown are deprioritized to avoid repeated timeout penalties.
func (e *EdgeTranslator) Translate(ctx context.Context, req Request) (*RichEntry, error) {
	text := strings.TrimSpace(req.Text)
	if text == "" {
		return nil, errors.New("待翻译文本不能为空")
	}

	from, to := req.From, req.To
	if from == "" || to == "" {
		from, to = DetectDirection(text)
	}

	hasBing := len(e.BingHosts) > 0
	hasJWT := e.EdgeAuthURL != "" && e.EdgeTranslateURL != ""

	now := time.Now()
	e.mu.Lock()
	bingCooling := hasBing && now.Before(e.bingCooldownUntil)
	jwtCooling := hasJWT && now.Before(e.jwtCooldownUntil)
	e.mu.Unlock()

	tryBing := func() (*RichEntry, error) {
		entry, err := e.translateViaBing(ctx, text, from, to)
		if err == nil {
			e.recordBingSuccess()
			return entry, nil
		}
		if ctx.Err() == nil {
			e.recordBingFailure()
		}
		return nil, err
	}
	tryJWT := func() (*RichEntry, error) {
		entry, err := e.translateViaEdgeJWT(ctx, text, from, to)
		if err == nil {
			e.recordJWTSuccess()
			return entry, nil
		}
		if ctx.Err() == nil {
			e.recordJWTFailure()
		}
		return nil, err
	}

	// If Bing is cooling down but Edge JWT is healthy, try Edge JWT first.
	if bingCooling && hasJWT && !jwtCooling {
		entry, jwtErr := tryJWT()
		if jwtErr == nil {
			return entry, nil
		}
		if ctx.Err() != nil {
			return nil, ctx.Err()
		}
		if hasBing {
			if entry, bingErr := tryBing(); bingErr == nil {
				return entry, nil
			} else {
				return nil, fmt.Errorf("Edge/Bing 免费翻译失败 (Edge: %v; Bing: %w)", jwtErr, bingErr)
			}
		}
		return nil, jwtErr
	}

	var bingErr error
	if hasBing {
		entry, err := tryBing()
		if err == nil {
			return entry, nil
		}
		bingErr = err
		if ctx.Err() != nil {
			return nil, ctx.Err()
		}
	}

	if hasJWT {
		entry, err := tryJWT()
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

func (e *EdgeTranslator) recordBingSuccess() {
	e.mu.Lock()
	e.bingFails = 0
	e.bingCooldownUntil = time.Time{}
	e.mu.Unlock()
}

func (e *EdgeTranslator) recordBingFailure() {
	e.mu.Lock()
	e.bingFails++
	if e.bingFails >= endpointFailThreshold {
		e.bingCooldownUntil = time.Now().Add(endpointCooldownDuration)
	}
	e.mu.Unlock()
}

func (e *EdgeTranslator) recordJWTSuccess() {
	e.mu.Lock()
	e.jwtFails = 0
	e.jwtCooldownUntil = time.Time{}
	e.mu.Unlock()
}

func (e *EdgeTranslator) recordJWTFailure() {
	e.mu.Lock()
	e.jwtFails++
	if e.jwtFails >= endpointFailThreshold {
		e.jwtCooldownUntil = time.Now().Add(endpointCooldownDuration)
	}
	e.mu.Unlock()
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
	// Only refresh session if it wasn't just fetched moments ago (avoids double HTML scrape on hard failure).
	if time.Since(sess.fetchedAt) < 5*time.Second {
		return nil, err
	}
	sess, rerr := e.getBingSession(ctx, true)
	if rerr != nil {
		return nil, err
	}
	return e.doBingTranslate(ctx, sess, text, from, to)
}

func (e *EdgeTranslator) getBingSession(ctx context.Context, force bool) (*bingSession, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	e.mu.Lock()
	if !force && e.bing != nil && time.Since(e.bing.fetchedAt) < 8*time.Minute {
		e.bing.seq++
		cp := *e.bing
		e.mu.Unlock()
		return &cp, nil
	}
	if !force && e.bingFlight != nil {
		flight := e.bingFlight
		e.mu.Unlock()
		select {
		case <-flight.done:
			if flight.err != nil {
				return nil, flight.err
			}
			e.mu.Lock()
			if e.bing != nil {
				e.bing.seq++
				cp := *e.bing
				e.mu.Unlock()
				return &cp, nil
			}
			e.mu.Unlock()
			cp := *flight.sess
			return &cp, nil
		case <-ctx.Done():
			return nil, ctx.Err()
		}
	}
	flight := &bingSessionFlight{done: make(chan struct{})}
	e.bingFlight = flight
	e.mu.Unlock()

	go func() {
		fetchCtx, cancel := context.WithTimeout(context.Background(), 6*time.Second)
		defer cancel()
		sess, err := e.fetchAnyBingSession(fetchCtx)
		e.mu.Lock()
		if err == nil && sess != nil {
			e.bing = sess
		}
		if e.bingFlight == flight {
			e.bingFlight = nil
		}
		flight.sess = sess
		flight.err = err
		close(flight.done)
		e.mu.Unlock()
	}()

	select {
	case <-flight.done:
		if flight.err != nil {
			return nil, flight.err
		}
		e.mu.Lock()
		if e.bing != nil {
			e.bing.seq++
			cp := *e.bing
			e.mu.Unlock()
			return &cp, nil
		}
		e.mu.Unlock()
		cp := *flight.sess
		return &cp, nil
	case <-ctx.Done():
		return nil, ctx.Err()
	}
}

func (e *EdgeTranslator) fetchAnyBingSession(ctx context.Context) (*bingSession, error) {
	now := time.Now()
	e.mu.Lock()
	var activeHosts, coolingHosts []string
	for _, h := range e.BingHosts {
		h = strings.TrimRight(strings.TrimSpace(h), "/")
		if h == "" {
			continue
		}
		if e.hostCooldown != nil && now.Before(e.hostCooldown[h]) {
			coolingHosts = append(coolingHosts, h)
		} else {
			activeHosts = append(activeHosts, h)
		}
	}
	e.mu.Unlock()

	candidates := activeHosts
	if len(candidates) == 0 {
		candidates = coolingHosts
	}

	var lastErr error
	for _, host := range candidates {
		sess, err := e.fetchBingSession(ctx, host)
		if err == nil {
			e.mu.Lock()
			if e.hostCooldown != nil {
				delete(e.hostCooldown, host)
			}
			e.mu.Unlock()
			return sess, nil
		}
		lastErr = err
		if ctx.Err() == nil {
			e.mu.Lock()
			if e.hostCooldown == nil {
				e.hostCooldown = make(map[string]time.Time)
			}
			e.hostCooldown[host] = time.Now().Add(endpointCooldownDuration)
			e.mu.Unlock()
		} else {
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
	// A regional translator page may redirect to another Bing origin. Posting
	// to the original host would turn the form into a GET on a 301/302.
	page := resp.Request.URL
	if page.Scheme != req.URL.Scheme || !strings.EqualFold(page.Host, req.URL.Host) {
		if page.Scheme != "https" || (page.Host != "www.bing.com" && page.Host != "cn.bing.com") {
			return nil, errors.New("Bing 翻译会话重定向到了未知站点")
		}
		host = page.Scheme + "://" + page.Host
	}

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
		referer:   page.String(),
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
	req.Header.Set("Referer", sess.referer)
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
	if err := ctx.Err(); err != nil {
		return "", err
	}
	e.mu.Lock()
	if !force && e.jwt != nil && time.Since(e.jwt.fetchedAt) < 8*time.Minute {
		tok := e.jwt.token
		e.mu.Unlock()
		return tok, nil
	}
	if !force && e.jwtFlight != nil {
		flight := e.jwtFlight
		e.mu.Unlock()
		select {
		case <-flight.done:
			return flight.token, flight.err
		case <-ctx.Done():
			return "", ctx.Err()
		}
	}
	flight := &edgeJWTFlight{done: make(chan struct{})}
	e.jwtFlight = flight
	e.mu.Unlock()

	go func() {
		fetchCtx, cancel := context.WithTimeout(context.Background(), 6*time.Second)
		defer cancel()
		tok, err := e.fetchEdgeJWT(fetchCtx)
		e.mu.Lock()
		if err == nil && tok != "" {
			e.jwt = &edgeJWT{token: tok, fetchedAt: time.Now()}
		}
		if e.jwtFlight == flight {
			e.jwtFlight = nil
		}
		flight.token = tok
		flight.err = err
		close(flight.done)
		e.mu.Unlock()
	}()

	select {
	case <-flight.done:
		return flight.token, flight.err
	case <-ctx.Done():
		return "", ctx.Err()
	}
}

func (e *EdgeTranslator) fetchEdgeJWT(ctx context.Context) (string, error) {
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
