package main

import "strings"

type langCode string

const (
	langZhHans langCode = "zh-Hans"
	langZhHant langCode = "zh-Hant"
	langEn     langCode = "en"
)

func parseLocale(locale string) langCode {
	l := strings.ToLower(strings.TrimSpace(locale))
	switch {
	case strings.HasPrefix(l, "zh-hant"), strings.HasPrefix(l, "zh-tw"), strings.HasPrefix(l, "zh-hk"), strings.HasPrefix(l, "zh-mo"):
		return langZhHant
	case strings.HasPrefix(l, "en"):
		return langEn
	default:
		return langZhHans
	}
}

func defaultSystemLang() langCode {
	return langZhHans
}

func tr(lang langCode, zhHans, zhHant, en string) string {
	switch lang {
	case langZhHant:
		if zhHant != "" {
			return zhHant
		}
		return zhHans
	case langEn:
		if en != "" {
			return en
		}
		return zhHans
	default:
		return zhHans
	}
}
