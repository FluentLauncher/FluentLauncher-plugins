package translate

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"regexp"
	"strings"
	"time"
)

const defaultGoogleGTXEndpoint = "https://translate.googleapis.com/translate_a/single"

var reHTMLTag = regexp.MustCompile(`<[^>]+>`)

// GoogleTranslator calls the keyless Google Translate gtx endpoint as a fallback or selectable provider.
type GoogleTranslator struct {
	Endpoint string
	Client   *http.Client
}

// NewGoogleTranslator constructs a GoogleTranslator with default endpoint and timeout.
func NewGoogleTranslator() *GoogleTranslator {
	return &GoogleTranslator{
		Endpoint: defaultGoogleGTXEndpoint,
		Client:   &http.Client{Timeout: 8 * time.Second},
	}
}

func (g *GoogleTranslator) Name() string { return "google_gtx" }

func (g *GoogleTranslator) Translate(ctx context.Context, req Request) (*RichEntry, error) {
	text := strings.TrimSpace(req.Text)
	if text == "" {
		return nil, errors.New("待翻译文本不能为空")
	}
	from, to := req.From, req.To
	if from == "" || to == "" {
		from, to = DetectDirection(text)
	}

	endpoint := g.Endpoint
	if endpoint == "" {
		endpoint = defaultGoogleGTXEndpoint
	}
	client := g.Client
	if client == nil {
		client = &http.Client{Timeout: 8 * time.Second}
	}

	params := url.Values{}
	params.Set("client", "gtx")
	params.Set("sl", googleLangCode(from, true))
	params.Set("tl", googleLangCode(to, false))
	params.Add("dt", "t")
	params.Add("dt", "bd")
	params.Add("dt", "ex")
	params.Set("q", text)

	httpReq, err := http.NewRequestWithContext(ctx, http.MethodGet, endpoint+"?"+params.Encode(), nil)
	if err != nil {
		return nil, err
	}
	httpReq.Header.Set("User-Agent", edgeBrowserUA)

	resp, err := client.Do(httpReq)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()

	body, err := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	if err != nil {
		return nil, err
	}
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("Google 翻译请求失败 (HTTP %d)", resp.StatusCode)
	}
	entry, err := ParseGoogleGTXJSON(text, body)
	if err == nil && entry != nil {
		entry.TargetLang = NormalizeLangCode(to)
	}
	return entry, err
}

// ParseGoogleGTXJSON parses the nested JSON array returned by translate_a/single?client=gtx.
func ParseGoogleGTXJSON(query string, body []byte) (*RichEntry, error) {
	var top []any
	if err := json.Unmarshal(body, &top); err != nil {
		return nil, fmt.Errorf("解析 Google 翻译响应失败: %w", err)
	}
	if len(top) == 0 {
		return nil, errors.New("Google 翻译返回空结果")
	}

	var translatedParts []string
	if sentences, ok := top[0].([]any); ok {
		for _, seg := range sentences {
			if pair, ok := seg.([]any); ok && len(pair) > 0 {
				if s, ok := pair[0].(string); ok && s != "" {
					translatedParts = append(translatedParts, s)
				}
			}
		}
	}
	translated := strings.TrimSpace(strings.Join(translatedParts, ""))
	if translated == "" {
		return nil, errors.New("Google 翻译未返回有效译文")
	}

	detected := ""
	if len(top) > 2 {
		if s, ok := top[2].(string); ok {
			detected = NormalizeLangCode(s)
		}
	}

	entry := &RichEntry{
		Query:        query,
		IsSentence:   !IsSingleWord(query),
		DetectedLang: detected,
		Translation:  translated,
		Source:       "Google 翻译 (gtx)",
	}

	// Optional bilingual dictionary meanings at top[1] (dt=bd).
	if len(top) > 1 {
		if bd, ok := top[1].([]any); ok {
			for _, item := range bd {
				arr, ok := item.([]any)
				if !ok || len(arr) < 2 {
					continue
				}
				pos, _ := arr[0].(string)
				termsRaw, ok := arr[1].([]any)
				if !ok {
					continue
				}
				var meanings []string
				for _, t := range termsRaw {
					if s, ok := t.(string); ok && strings.TrimSpace(s) != "" {
						meanings = append(meanings, strings.TrimSpace(s))
						if len(meanings) >= 5 {
							break
						}
					}
				}
				if len(meanings) > 0 {
					entry.Definitions = append(entry.Definitions, POSDefinition{
						POS:      strings.TrimSpace(pos),
						Meanings: meanings,
					})
				}
			}
		}
	}

	// Optional examples at top[13] (dt=ex).
	if len(top) > 13 {
		if exOuter, ok := top[13].([]any); ok && len(exOuter) > 0 {
			if exList, ok := exOuter[0].([]any); ok {
				for _, item := range exList {
					arr, ok := item.([]any)
					if !ok || len(arr) == 0 {
						continue
					}
					if s, ok := arr[0].(string); ok {
						cleaned := strings.TrimSpace(reHTMLTag.ReplaceAllString(s, ""))
						if cleaned != "" {
							entry.Examples = append(entry.Examples, ExampleSentence{EN: cleaned})
							if len(entry.Examples) >= 3 {
								break
							}
						}
					}
				}
			}
		}
	}

	return entry, nil
}

func googleLangCode(lang string, allowAuto bool) string {
	switch NormalizeLangCode(lang) {
	case LangZhHans:
		return "zh-CN"
	case LangZhHant:
		return "zh-TW"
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
		if allowAuto {
			return "auto"
		}
		return "zh-CN"
	}
}
