package translate

import (
	"strings"
	"unicode"
)

const (
	LangAuto   = "auto"
	LangSmart  = "smart"
	LangZhHans = "zh-Hans"
	LangZhHant = "zh-Hant"
	LangEn     = "en"
	LangJa     = "ja"
	LangKo     = "ko"
	LangFr     = "fr"
	LangDe     = "de"
	LangEs     = "es"
	LangRu     = "ru"
)

// LanguageOption pairs a canonical language code with its UI display label.
type LanguageOption struct {
	Code  string
	Label string
}

// SourceLanguageOptions lists selectable source languages in the translate view.
var SourceLanguageOptions = []LanguageOption{
	{Code: LangAuto, Label: "自动检测"},
	{Code: LangZhHans, Label: "简体中文"},
	{Code: LangZhHant, Label: "繁体中文"},
	{Code: LangEn, Label: "English"},
	{Code: LangJa, Label: "日本語"},
	{Code: LangKo, Label: "한국어"},
	{Code: LangFr, Label: "Français"},
	{Code: LangDe, Label: "Deutsch"},
	{Code: LangEs, Label: "Español"},
	{Code: LangRu, Label: "Русский"},
}

// TargetLanguageOptions lists selectable target languages in the translate view.
var TargetLanguageOptions = []LanguageOption{
	{Code: LangSmart, Label: "智能中英"},
	{Code: LangZhHans, Label: "简体中文"},
	{Code: LangZhHant, Label: "繁体中文"},
	{Code: LangEn, Label: "English"},
	{Code: LangJa, Label: "日本語"},
	{Code: LangKo, Label: "한국어"},
	{Code: LangFr, Label: "Français"},
	{Code: LangDe, Label: "Deutsch"},
	{Code: LangEs, Label: "Español"},
	{Code: LangRu, Label: "Русский"},
}

// SourceLabels returns the display labels for source language dropdowns.
func SourceLabels() []string {
	out := make([]string, len(SourceLanguageOptions))
	for i, opt := range SourceLanguageOptions {
		out[i] = opt.Label
	}
	return out
}

// TargetLabels returns the display labels for target language dropdowns.
func TargetLabels() []string {
	out := make([]string, len(TargetLanguageOptions))
	for i, opt := range TargetLanguageOptions {
		out[i] = opt.Label
	}
	return out
}

// LangLabel maps a canonical or provider language code to a human-readable label.
func LangLabel(code string) string {
	norm := NormalizeLangCode(code)
	for _, opt := range SourceLanguageOptions {
		if opt.Code == norm {
			return opt.Label
		}
	}
	for _, opt := range TargetLanguageOptions {
		if opt.Code == norm {
			return opt.Label
		}
	}
	if strings.TrimSpace(code) == "" {
		return "自动检测"
	}
	return code
}

// LangCodeFromLabel resolves a UI dropdown label back to its canonical language code.
func LangCodeFromLabel(label string, isTarget bool) string {
	trimmed := strings.TrimSpace(label)
	list := SourceLanguageOptions
	if isTarget {
		list = TargetLanguageOptions
	}
	for _, opt := range list {
		if opt.Label == trimmed || strings.EqualFold(opt.Code, trimmed) {
			return opt.Code
		}
	}
	if isTarget {
		return LangSmart
	}
	return LangAuto
}

// NormalizeLangCode canonicalizes common provider/user language codes and aliases.
func NormalizeLangCode(code string) string {
	switch strings.ToLower(strings.TrimSpace(code)) {
	case "", "auto", "auto-detect":
		return LangAuto
	case "smart":
		return LangSmart
	case "zh", "zh-cn", "zh-hans", "zh-chs", "cn", "chs":
		return LangZhHans
	case "zh-tw", "zh-hk", "zh-hant", "zh-cht", "cht", "tw":
		return LangZhHant
	case "en", "en-us", "en-gb", "eng":
		return LangEn
	case "ja", "jp", "jap", "jpn":
		return LangJa
	case "ko", "kr", "kor":
		return LangKo
	case "fr", "fra", "fre":
		return LangFr
	case "de", "deu", "ger":
		return LangDe
	case "es", "spa":
		return LangEs
	case "ru", "rus":
		return LangRu
	default:
		return strings.TrimSpace(code)
	}
}

// ParseQueryTarget parses optional target language prefixes such as ">ja 明天见",
// "->en 你好", or "to:ko 谢谢". If no valid prefix is present, targetCode is "".
func ParseQueryTarget(raw string) (targetCode, text string) {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" {
		return "", ""
	}
	first, rest, hasRest := strings.Cut(trimmed, " ")
	if !hasRest {
		return "", trimmed
	}
	var token string
	switch {
	case strings.HasPrefix(first, "->"):
		token = first[2:]
	case strings.HasPrefix(first, ">"):
		token = first[1:]
	case strings.HasPrefix(strings.ToLower(first), "to:"):
		token = first[3:]
	default:
		return "", trimmed
	}
	norm := NormalizeLangCode(token)
	switch norm {
	case LangZhHans, LangZhHant, LangEn, LangJa, LangKo, LangFr, LangDe, LangEs, LangRu:
		return norm, strings.TrimSpace(rest)
	default:
		return "", trimmed
	}
}

// ResolveLangPair computes the concrete (from, to) pair from user source/target choices and text.
func ResolveLangPair(text, sourceCode, targetCode string) (from, to string) {
	src := NormalizeLangCode(sourceCode)
	dst := NormalizeLangCode(targetCode)
	if src == "" {
		src = LangAuto
	}
	if dst == "" || dst == LangAuto {
		dst = LangSmart
	}

	if dst == LangSmart {
		switch src {
		case LangZhHans, LangZhHant:
			return src, LangEn
		case LangAuto:
			return DetectDirection(text)
		default:
			return src, LangZhHans
		}
	}

	// Explicit target language selected.
	return src, dst
}

// ContainsJapaneseKana reports whether s contains Hiragana or Katakana characters.
func ContainsJapaneseKana(s string) bool {
	for _, r := range s {
		if unicode.Is(unicode.Hiragana, r) || unicode.Is(unicode.Katakana, r) {
			return true
		}
	}
	return false
}

// ContainsHangul reports whether s contains Korean Hangul characters.
func ContainsHangul(s string) bool {
	for _, r := range s {
		if unicode.Is(unicode.Hangul, r) {
			return true
		}
	}
	return false
}

// GuessTextLanguage infers a canonical TTS/display language code from text script.
func GuessTextLanguage(text string) string {
	switch {
	case ContainsJapaneseKana(text):
		return LangJa
	case ContainsHangul(text):
		return LangKo
	case ContainsChinese(text):
		return LangZhHans
	default:
		for _, r := range text {
			if unicode.Is(unicode.Cyrillic, r) {
				return LangRu
			}
		}
		return LangEn
	}
}
