package translate

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"
	"unicode"
)

// RichEntry is the unified representation returned by all dictionary and translation providers.
type RichEntry struct {
	Query        string            `json:"query"`
	IsSentence   bool              `json:"isSentence"`
	DetectedLang string            `json:"detectedLang,omitempty"`
	TargetLang   string            `json:"targetLang,omitempty"`
	PhoneticUK   string            `json:"phoneticUk,omitempty"`
	PhoneticUS   string            `json:"phoneticUs,omitempty"`
	AudioURL     string            `json:"audioUrl,omitempty"`
	Tags         []string          `json:"tags,omitempty"`
	Translation  string            `json:"translation,omitempty"`
	Definitions  []POSDefinition   `json:"definitions,omitempty"`
	Examples     []ExampleSentence `json:"examples,omitempty"`
	Exchange     string            `json:"exchange,omitempty"`
	Source       string            `json:"source"`
}

// POSDefinition groups definitions under a part of speech.
type POSDefinition struct {
	POS      string   `json:"pos"`
	Meanings []string `json:"meanings"`
}

// ExampleSentence represents a monolingual or bilingual example sentence.
type ExampleSentence struct {
	EN string `json:"en"`
	ZH string `json:"zh,omitempty"`
}

// Request specifies a translation or bilingual dictionary lookup request.
type Request struct {
	Text string
	From string // "en", "zh", or "auto"
	To   string // "zh" or "en"
}

// Translator is implemented by each online translation provider.
type Translator interface {
	Name() string
	Translate(ctx context.Context, req Request) (*RichEntry, error)
}

// MissingCredentialsError signals that the selected provider requires API credentials not yet configured.
type MissingCredentialsError struct {
	Provider string
	Hint     string
}

func (e *MissingCredentialsError) Error() string {
	return fmt.Sprintf("翻译服务 %s 尚未配置密钥：%s", e.Provider, e.Hint)
}

// DisabledError signals that online translation is explicitly turned off.
var ErrDisabled = errors.New("线上翻译已在插件设置中关闭")

// DetectDirection chooses translation direction based on the script of text.
// Japanese Kana and Korean Hangul are treated as foreign scripts translated into Chinese.
func DetectDirection(text string) (from, to string) {
	if ContainsJapaneseKana(text) {
		return LangJa, LangZhHans
	}
	if ContainsHangul(text) {
		return LangKo, LangZhHans
	}
	if ContainsChinese(text) {
		return LangZhHans, LangEn
	}
	return LangAuto, LangZhHans
}

// ContainsChinese reports whether s contains at least one CJK Unified Ideograph.
func ContainsChinese(s string) bool {
	for _, r := range s {
		if unicode.Is(unicode.Han, r) {
			return true
		}
	}
	return false
}

// IsSingleWord reports whether text looks like a single English word (no whitespace, mostly ASCII letters).
func IsSingleWord(text string) bool {
	t := strings.TrimSpace(text)
	if t == "" || len(t) > 40 {
		return false
	}
	hasLetter := false
	for i := 0; i < len(t); i++ {
		c := t[i]
		if (c >= 'a' && c <= 'z') || (c >= 'A' && c <= 'Z') {
			hasLetter = true
			continue
		}
		if (c == '-' || c == '\'') && i > 0 && i < len(t)-1 {
			continue
		}
		return false
	}
	return hasLetter
}

const defaultAutoHedgeDelay = 350 * time.Millisecond

type cooldownReporter interface {
	InCooldown() bool
}

// AutoTranslator tries primary (Edge/Bing free) first, hedges with secondary (Google gtx)
// when primary stalls past HedgeDelay or fails, and deprioritizes endpoints in cooldown.
type AutoTranslator struct {
	Primary    Translator
	Fallback   Translator
	HedgeDelay time.Duration
}

func (a *AutoTranslator) Name() string { return "auto" }

func (a *AutoTranslator) Translate(ctx context.Context, req Request) (*RichEntry, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}

	first, second := a.Primary, a.Fallback
	if first == nil && second == nil {
		return nil, errors.New("未配置可用翻译服务")
	}
	if first == nil {
		first, second = second, nil
	} else if second != nil {
		if cr, ok := first.(cooldownReporter); ok && cr.InCooldown() {
			first, second = second, first
		}
	}
	if second == nil {
		entry, err := first.Translate(ctx, req)
		if err == nil && entry != nil && strings.TrimSpace(entry.Translation) != "" {
			return entry, nil
		}
		if err != nil {
			return nil, err
		}
		return nil, errors.New("翻译返回空结果")
	}

	hedge := a.HedgeDelay
	if hedge == 0 {
		hedge = defaultAutoHedgeDelay
	}

	type attempt struct {
		entry *RichEntry
		err   error
	}
	valid := func(r attempt) bool {
		return r.err == nil && r.entry != nil && strings.TrimSpace(r.entry.Translation) != ""
	}

	raceCtx, raceCancel := context.WithCancel(ctx)
	defer raceCancel()

	ch1 := make(chan attempt, 1)
	go func() {
		entry, err := first.Translate(raceCtx, req)
		ch1 <- attempt{entry: entry, err: err}
	}()

	var firstErr error
	var firstDone bool

	if hedge > 0 {
		timer := time.NewTimer(hedge)
		select {
		case r1 := <-ch1:
			timer.Stop()
			if valid(r1) {
				return r1.entry, nil
			}
			firstErr = r1.err
			firstDone = true
			if ctx.Err() != nil {
				return nil, ctx.Err()
			}
		case <-ctx.Done():
			timer.Stop()
			return nil, ctx.Err()
		case <-timer.C:
			// Primary has not finished within hedge delay; launch fallback concurrently.
		}
	} else {
		select {
		case r1 := <-ch1:
			if valid(r1) {
				return r1.entry, nil
			}
			firstErr = r1.err
			firstDone = true
			if ctx.Err() != nil {
				return nil, ctx.Err()
			}
		case <-ctx.Done():
			return nil, ctx.Err()
		}
	}

	ch2 := make(chan attempt, 1)
	go func() {
		entry, err := second.Translate(raceCtx, req)
		ch2 <- attempt{entry: entry, err: err}
	}()

	if firstDone {
		select {
		case r2 := <-ch2:
			if valid(r2) {
				return r2.entry, nil
			}
			if ctx.Err() != nil {
				return nil, ctx.Err()
			}
			if firstErr != nil {
				return nil, fmt.Errorf("默认翻译失败 (主服务: %v; 回退服务: %w)", firstErr, r2.err)
			}
			return nil, r2.err
		case <-ctx.Done():
			return nil, ctx.Err()
		}
	}

	var secondErr error
	var secondDone bool
	for !(firstDone && secondDone) {
		select {
		case r1 := <-ch1:
			ch1 = nil
			firstDone = true
			if valid(r1) {
				raceCancel()
				return r1.entry, nil
			}
			firstErr = r1.err
		case r2 := <-ch2:
			ch2 = nil
			secondDone = true
			if valid(r2) {
				raceCancel()
				return r2.entry, nil
			}
			secondErr = r2.err
		case <-ctx.Done():
			return nil, ctx.Err()
		}
	}
	if ctx.Err() != nil {
		return nil, ctx.Err()
	}
	if firstErr != nil && secondErr != nil {
		return nil, fmt.Errorf("默认翻译失败 (主服务: %v; 回退服务: %w)", firstErr, secondErr)
	}
	if firstErr != nil {
		return nil, firstErr
	}
	if secondErr != nil {
		return nil, secondErr
	}
	return nil, errors.New("未配置可用翻译服务")
}

// ProviderConfig carries runtime provider selection and optional credentials.
type ProviderConfig struct {
	Provider     string
	APIKeyID     string
	APIKeySecret string
	AzureRegion  string
}

// BuildTranslator returns the configured Translator or a MissingCredentialsError / ErrDisabled.
func BuildTranslator(cfg ProviderConfig, edge *EdgeTranslator, google *GoogleTranslator) (Translator, error) {
	if edge == nil {
		edge = NewEdgeTranslator()
	}
	if google == nil {
		google = NewGoogleTranslator()
	}
	switch strings.ToLower(strings.TrimSpace(cfg.Provider)) {
	case "", "auto":
		return &AutoTranslator{Primary: edge, Fallback: google}, nil
	case "edge_free":
		return edge, nil
	case "google_gtx":
		return google, nil
	case "baidu":
		if strings.TrimSpace(cfg.APIKeyID) == "" || strings.TrimSpace(cfg.APIKeySecret) == "" {
			return nil, &MissingCredentialsError{
				Provider: "百度翻译",
				Hint:     "请在「设置 → 插件市场 → 英语查词与生词本」填写 AppID 与密钥，或将线上翻译服务切回 auto 免费模式。",
			}
		}
		return NewBaiduTranslator(cfg.APIKeyID, cfg.APIKeySecret), nil
	case "tencent":
		if strings.TrimSpace(cfg.APIKeyID) == "" || strings.TrimSpace(cfg.APIKeySecret) == "" {
			return nil, &MissingCredentialsError{
				Provider: "腾讯云翻译",
				Hint:     "请在插件设置中填写 SecretId 与 SecretKey，或将线上翻译服务切回 auto 免费模式。",
			}
		}
		return NewTencentTranslator(cfg.APIKeyID, cfg.APIKeySecret), nil
	case "azure":
		if strings.TrimSpace(cfg.APIKeySecret) == "" {
			return nil, &MissingCredentialsError{
				Provider: "Azure Translator",
				Hint:     "请在插件设置中填写 Subscription Key（区域资源同时填写 Azure 区域），或切回 auto 免费模式。",
			}
		}
		return NewAzureTranslator(cfg.APIKeySecret, cfg.AzureRegion), nil
	case "off":
		return nil, ErrDisabled
	default:
		return &AutoTranslator{Primary: edge, Fallback: google}, nil
	}
}
