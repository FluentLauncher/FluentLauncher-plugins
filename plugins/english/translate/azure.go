package translate

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
	"time"
)

const defaultAzureBaseURL = "https://api.cognitive.microsofttranslator.com"

// AzureTranslator calls Microsoft Azure Translator v3.0 (/translate, /dictionary/lookup, /dictionary/examples).
type AzureTranslator struct {
	SubscriptionKey string
	Region          string
	BaseURL         string
	Client          *http.Client
}

// NewAzureTranslator constructs an AzureTranslator with subscription key and optional region.
func NewAzureTranslator(key, region string) *AzureTranslator {
	return &AzureTranslator{
		SubscriptionKey: strings.TrimSpace(key),
		Region:          strings.TrimSpace(region),
		BaseURL:         defaultAzureBaseURL,
		Client:          SharedHTTPClient(10 * time.Second),
	}
}

func (a *AzureTranslator) Name() string { return "azure" }

func (a *AzureTranslator) baseURL() string {
	if strings.TrimSpace(a.BaseURL) != "" {
		return strings.TrimRight(strings.TrimSpace(a.BaseURL), "/")
	}
	return defaultAzureBaseURL
}

func (a *AzureTranslator) client() *http.Client {
	if a.Client != nil {
		return a.Client
	}
	return SharedHTTPClient(10 * time.Second)
}

func (a *AzureTranslator) setHeaders(req *http.Request) {
	req.Header.Set("Ocp-Apim-Subscription-Key", a.SubscriptionKey)
	if a.Region != "" {
		req.Header.Set("Ocp-Apim-Subscription-Region", a.Region)
	}
	req.Header.Set("Content-Type", "application/json; charset=UTF-8")
}

// Translate calls /translate and, for single English words, can also be enriched via LookupDictionary.
func (a *AzureTranslator) Translate(ctx context.Context, req Request) (*RichEntry, error) {
	text := strings.TrimSpace(req.Text)
	if text == "" {
		return nil, errors.New("待翻译文本不能为空")
	}
	if a.SubscriptionKey == "" {
		return nil, &MissingCredentialsError{
			Provider: "Azure Translator",
			Hint:     "请在插件设置中填写 Subscription Key",
		}
	}

	from, to := req.From, req.To
	if from == "" || to == "" {
		from, to = DetectDirection(text)
	}

	q := url.Values{}
	q.Set("api-version", "3.0")
	q.Set("to", bingLangCode(to, false))
	if from != "" && from != "auto" {
		q.Set("from", bingLangCode(from, false))
	}
	payload, _ := json.Marshal([]map[string]string{{"Text": text}})
	httpReq, err := http.NewRequestWithContext(ctx, http.MethodPost, a.baseURL()+"/translate?"+q.Encode(), bytes.NewReader(payload))
	if err != nil {
		return nil, err
	}
	a.setHeaders(httpReq)

	resp, err := a.client().Do(httpReq)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()

	body, err := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	if err != nil {
		return nil, err
	}
	if resp.StatusCode != http.StatusOK {
		return nil, parseAzureError(resp.StatusCode, body)
	}
	entry, err := ParseMicrosoftTranslateJSON(text, body, "Azure Translator")
	if err != nil {
		return nil, err
	}

	// For single English words or short Chinese lookup terms, opportunistically enrich with bilingual dictionary
	// when the caller has enough remaining deadline budget (skipping tight inline query budgets).
	canEnrich := true
	if deadline, ok := ctx.Deadline(); ok && time.Until(deadline) < 1200*time.Millisecond {
		canEnrich = false
	}
	if canEnrich {
		enrichCtx, enrichCancel := context.WithTimeout(ctx, 3*time.Second)
		defer enrichCancel()
		if IsSingleWord(text) && (from == LangEn || from == LangAuto) && NormalizeLangCode(to) == LangZhHans {
			if defs, examples, derr := a.LookupDictionaryPair(enrichCtx, text, LangEn, LangZhHans); derr == nil {
				if len(defs) > 0 {
					entry.Definitions = defs
				}
				if len(examples) > 0 {
					entry.Examples = examples
				}
			}
		} else if ContainsChinese(text) && len([]rune(text)) <= 8 && NormalizeLangCode(to) == LangEn {
			if defs, examples, derr := a.LookupDictionaryPair(enrichCtx, text, LangZhHans, LangEn); derr == nil {
				if len(defs) > 0 {
					entry.Definitions = defs
				}
				if len(examples) > 0 {
					entry.Examples = examples
				}
			}
		}
	}
	return entry, nil
}

// LookupDictionary calls Azure /dictionary/lookup and /dictionary/examples for en -> zh-Hans.
func (a *AzureTranslator) LookupDictionary(ctx context.Context, word string) ([]POSDefinition, []ExampleSentence, error) {
	return a.LookupDictionaryPair(ctx, word, LangEn, LangZhHans)
}

// LookupDictionaryPair calls Azure /dictionary/lookup and /dictionary/examples for a specific language pair.
func (a *AzureTranslator) LookupDictionaryPair(ctx context.Context, word, from, to string) ([]POSDefinition, []ExampleSentence, error) {
	w := strings.TrimSpace(word)
	if w == "" || a.SubscriptionKey == "" {
		return nil, nil, errors.New("Azure 词典查询参数不完整")
	}
	qFrom := bingLangCode(from, false)
	qTo := bingLangCode(to, false)

	lookupBody, err := a.postJSON(ctx, fmt.Sprintf("/dictionary/lookup?api-version=3.0&from=%s&to=%s", qFrom, qTo), []map[string]string{{"Text": w}})
	if err != nil {
		return nil, nil, err
	}
	defs, topTargets, err := ParseAzureDictionaryLookupJSON(lookupBody)
	if err != nil {
		return nil, nil, err
	}

	var examples []ExampleSentence
	if len(topTargets) > 0 {
		exReq := make([]map[string]string, 0, len(topTargets))
		for _, target := range topTargets {
			exReq = append(exReq, map[string]string{"Text": w, "Translation": target})
		}
		if exBody, eerr := a.postJSON(ctx, fmt.Sprintf("/dictionary/examples?api-version=3.0&from=%s&to=%s", qFrom, qTo), exReq); eerr == nil {
			if parsed, perr := ParseAzureDictionaryExamplesJSON(exBody); perr == nil {
				examples = parsed
			}
		}
	}
	return defs, examples, nil
}

func (a *AzureTranslator) postJSON(ctx context.Context, pathAndQuery string, bodyObj any) ([]byte, error) {
	payload, err := json.Marshal(bodyObj)
	if err != nil {
		return nil, err
	}
	httpReq, err := http.NewRequestWithContext(ctx, http.MethodPost, a.baseURL()+pathAndQuery, bytes.NewReader(payload))
	if err != nil {
		return nil, err
	}
	a.setHeaders(httpReq)

	resp, err := a.client().Do(httpReq)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()

	body, err := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	if err != nil {
		return nil, err
	}
	if resp.StatusCode != http.StatusOK {
		return nil, parseAzureError(resp.StatusCode, body)
	}
	return body, nil
}

// ParseAzureDictionaryLookupJSON parses /dictionary/lookup responses into POS-grouped definitions
// and returns up to 2 top target translations for /dictionary/examples.
func ParseAzureDictionaryLookupJSON(body []byte) ([]POSDefinition, []string, error) {
	var raw []struct {
		Translations []struct {
			DisplayTarget string  `json:"displayTarget"`
			PosTag        string  `json:"posTag"`
			Confidence    float64 `json:"confidence"`
		} `json:"translations"`
	}
	if err := json.Unmarshal(body, &raw); err != nil {
		return nil, nil, fmt.Errorf("解析 Azure 词典响应失败: %w", err)
	}
	if len(raw) == 0 {
		return nil, nil, nil
	}

	posIdx := make(map[string]int)
	var defs []POSDefinition
	var topTargets []string
	seenTarget := make(map[string]bool)

	for _, tr := range raw[0].Translations {
		target := strings.TrimSpace(tr.DisplayTarget)
		if target == "" {
			continue
		}
		pos := mapAzurePOS(tr.PosTag)
		if idx, ok := posIdx[pos]; ok {
			if len(defs[idx].Meanings) < 5 {
				defs[idx].Meanings = append(defs[idx].Meanings, target)
			}
		} else {
			posIdx[pos] = len(defs)
			defs = append(defs, POSDefinition{POS: pos, Meanings: []string{target}})
		}
		if !seenTarget[target] && len(topTargets) < 2 {
			seenTarget[target] = true
			topTargets = append(topTargets, target)
		}
	}
	return defs, topTargets, nil
}

// ParseAzureDictionaryExamplesJSON parses /dictionary/examples responses into bilingual ExampleSentences.
func ParseAzureDictionaryExamplesJSON(body []byte) ([]ExampleSentence, error) {
	var raw []struct {
		Examples []struct {
			SourcePrefix string `json:"sourcePrefix"`
			SourceTerm   string `json:"sourceTerm"`
			SourceSuffix string `json:"sourceSuffix"`
			TargetPrefix string `json:"targetPrefix"`
			TargetTerm   string `json:"targetTerm"`
			TargetSuffix string `json:"targetSuffix"`
		} `json:"examples"`
	}
	if err := json.Unmarshal(body, &raw); err != nil {
		return nil, fmt.Errorf("解析 Azure 双语例句失败: %w", err)
	}

	seen := make(map[string]bool)
	var out []ExampleSentence
	for _, group := range raw {
		for _, ex := range group.Examples {
			en := strings.TrimSpace(ex.SourcePrefix + ex.SourceTerm + ex.SourceSuffix)
			zh := strings.TrimSpace(ex.TargetPrefix + ex.TargetTerm + ex.TargetSuffix)
			if en == "" || seen[en] {
				continue
			}
			seen[en] = true
			out = append(out, ExampleSentence{EN: en, ZH: zh})
			if len(out) >= 4 {
				return out, nil
			}
		}
	}
	return out, nil
}

func mapAzurePOS(tag string) string {
	switch strings.ToUpper(strings.TrimSpace(tag)) {
	case "NOUN":
		return "n."
	case "VERB":
		return "v."
	case "ADJ":
		return "adj."
	case "ADV":
		return "adv."
	case "PREP":
		return "prep."
	case "CONJ":
		return "conj."
	case "PRON":
		return "pron."
	case "DET":
		return "det."
	case "MODAL":
		return "aux."
	default:
		return strings.ToLower(strings.TrimSpace(tag))
	}
}

func parseAzureError(status int, body []byte) error {
	var errResp struct {
		Error struct {
			Code    int    `json:"code"`
			Message string `json:"message"`
		} `json:"error"`
	}
	if json.Unmarshal(body, &errResp) == nil && errResp.Error.Message != "" {
		return fmt.Errorf("Azure Translator 错误 (%d): %s", errResp.Error.Code, errResp.Error.Message)
	}
	return fmt.Errorf("Azure Translator 请求失败 (HTTP %d)", status)
}
