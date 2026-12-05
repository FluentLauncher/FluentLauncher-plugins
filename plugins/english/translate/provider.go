package translate

import (
	"context"
	"errors"
	"fmt"
	"strings"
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

// AutoTranslator tries primary (Edge/Bing free) first and falls back to secondary (Google gtx) on failure.
type AutoTranslator struct {
	Primary  Translator
	Fallback Translator
}

func (a *AutoTranslator) Name() string { return "auto" }

func (a *AutoTranslator) Translate(ctx context.Context, req Request) (*RichEntry, error) {
	var primaryErr error
	if a.Primary != nil {
		entry, err := a.Primary.Translate(ctx, req)
		if err == nil && entry != nil && strings.TrimSpace(entry.Translation) != "" {
			return entry, nil
		}
		primaryErr = err
		if ctx.Err() != nil {
			return nil, ctx.Err()
		}
	}
	if a.Fallback != nil {
		entry, err := a.Fallback.Translate(ctx, req)
		if err == nil && entry != nil && strings.TrimSpace(entry.Translation) != "" {
			return entry, nil
		}
		if primaryErr != nil {
			return nil, fmt.Errorf("默认翻译失败 (主服务: %v; 回退服务: %w)", primaryErr, err)
		}
		return nil, err
	}
	if primaryErr != nil {
		return nil, primaryErr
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
