//go:build windows

package main

var procGetUserDefaultUILanguage = kernel32Mod.NewProc("GetUserDefaultUILanguage")

func defaultSystemLang() langCode {
	if procGetUserDefaultUILanguage.Find() != nil {
		return langEn
	}
	r0, _, _ := procGetUserDefaultUILanguage.Call()
	langID := uint16(r0)
	primary := langID & 0x03FF
	if primary == 0x04 { // LANG_CHINESE
		switch langID {
		case 0x0404, 0x0C04, 0x1404: // zh-TW, zh-HK, zh-MO
			return langZhHant
		default:
			return langZhHans
		}
	}
	return langEn
}
