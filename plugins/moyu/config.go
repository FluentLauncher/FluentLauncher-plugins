package main

import (
	"encoding/json"
	"math"
	"strconv"
	"strings"
)

const (
	scheduleDouble   = "double"
	scheduleBigSmall = "big_small"
	scheduleSingle   = "single"

	floatModeReader    = "reader"
	floatModeCountdown = "countdown"
	floatModeFeed      = "feed"

	floatStyleTransparent = "transparent"
	floatStyleCodeLog     = "code_log"
	floatStyleCard        = "card"
)

type Config struct {
	WorkStart        string  `json:"workStart"`
	WorkEnd          string  `json:"workEnd"`
	LunchStart       string  `json:"lunchStart"`
	LunchEnd         string  `json:"lunchEnd"`
	WorkSchedule     string  `json:"workSchedule"`
	PayDay           int     `json:"payDay"`
	MonthlySalary    float64 `json:"monthlySalary"`
	WorkDaysPerMonth float64 `json:"workDaysPerMonth"`
	ShowSalary       bool    `json:"showSalary"`

	ShowFloat            bool    `json:"showFloat"`
	ShowTaskbar          bool    `json:"showTaskbar"`
	FloatMode            string  `json:"floatMode"`
	FloatStyle           string  `json:"floatStyle"`
	FloatWidth           int     `json:"floatWidth"`
	FloatLines           int     `json:"floatLines"`
	FloatFontSize        int     `json:"floatFontSize"`
	Opacity              float64 `json:"opacity"`
	FadeOnLeave          bool    `json:"fadeOnLeave"`
	IdleOpacity          float64 `json:"idleOpacity"`
	ExcludeFromCapture   bool    `json:"excludeFromCapture"`
	AutoHideMeeting      bool    `json:"autoHideMeeting"`
	BossRestoreHub       bool    `json:"bossRestoreHub"`
	LockPosition         bool    `json:"lockPosition"`
	ClickThrough         bool    `json:"clickThrough"`
	EnableSearchResults  bool    `json:"enableSearchResults"`
	CompactSearchResults bool    `json:"compactSearchResults"`

	TaskbarWidth    int `json:"taskbarWidth"`
	TaskbarFontSize int `json:"taskbarFontSize"`
	TaskbarOffsetX  int `json:"taskbarOffsetX"`

	ReaderCharsPerPage  int    `json:"readerCharsPerPage"`
	ReaderAutoScrollSec int    `json:"readerAutoScrollSec"`
	ReaderTextColor     string `json:"readerTextColor"`
	EnableNetworkFeeds  bool   `json:"enableNetworkFeeds"`
	CustomRssURLs       string `json:"customRssUrls"`

	WaterReminderMin int `json:"waterReminderMin"`
	StandReminderMin int `json:"standReminderMin"`
	OffWorkAlertMin  int `json:"offWorkAlertMin"`
}

func DefaultConfig() Config {
	return Config{
		WorkStart:        "09:00",
		WorkEnd:          "18:00",
		LunchStart:       "12:00",
		LunchEnd:         "13:30",
		WorkSchedule:     scheduleDouble,
		PayDay:           15,
		MonthlySalary:    15000,
		WorkDaysPerMonth: 21.75,
		ShowSalary:       true,

		ShowFloat:            false,
		ShowTaskbar:          false,
		FloatMode:            floatModeReader,
		FloatStyle:           floatStyleCodeLog,
		FloatWidth:           480,
		FloatLines:           1,
		FloatFontSize:        13,
		Opacity:              0.82,
		FadeOnLeave:          true,
		IdleOpacity:          0.22,
		ExcludeFromCapture:   true,
		AutoHideMeeting:      true,
		BossRestoreHub:       true,
		LockPosition:         false,
		ClickThrough:         false,
		EnableSearchResults:  true,
		CompactSearchResults: true,

		TaskbarWidth:    240,
		TaskbarFontSize: 11,
		TaskbarOffsetX:  0,

		ReaderCharsPerPage:  36,
		ReaderAutoScrollSec: 0,
		ReaderTextColor:     "",
		EnableNetworkFeeds:  true,
		CustomRssURLs:       "",

		WaterReminderMin: 60,
		StandReminderMin: 0,
		OffWorkAlertMin:  10,
	}
}

func ParseConfig(raw map[string]json.RawMessage) Config {
	cfg := DefaultConfig()
	if len(raw) == 0 {
		return cfg
	}
	readStr := func(key string, dst *string) {
		v, ok := raw[key]
		if !ok {
			return
		}
		var s string
		if json.Unmarshal(v, &s) == nil {
			*dst = strings.TrimSpace(s)
		}
	}
	readBool := func(key string, dst *bool) {
		v, ok := raw[key]
		if !ok {
			return
		}
		var b bool
		if json.Unmarshal(v, &b) == nil {
			*dst = b
		}
	}
	readFloat := func(key string, dst *float64) {
		v, ok := raw[key]
		if !ok {
			return
		}
		var f float64
		if json.Unmarshal(v, &f) == nil && !math.IsNaN(f) && !math.IsInf(f, 0) {
			*dst = f
			return
		}
		var s string
		if json.Unmarshal(v, &s) == nil {
			if parsed, err := strconv.ParseFloat(strings.TrimSpace(s), 64); err == nil && !math.IsNaN(parsed) && !math.IsInf(parsed, 0) {
				*dst = parsed
			}
		}
	}
	readInt := func(key string, dst *int) {
		var f float64
		prev := float64(*dst)
		f = prev
		readFloat(key, &f)
		*dst = int(math.Round(f))
	}

	readStr("workStart", &cfg.WorkStart)
	readStr("workEnd", &cfg.WorkEnd)
	readStr("lunchStart", &cfg.LunchStart)
	readStr("lunchEnd", &cfg.LunchEnd)
	readStr("workSchedule", &cfg.WorkSchedule)
	readInt("payDay", &cfg.PayDay)
	readFloat("monthlySalary", &cfg.MonthlySalary)
	readFloat("workDaysPerMonth", &cfg.WorkDaysPerMonth)
	readBool("showSalary", &cfg.ShowSalary)

	readBool("showFloat", &cfg.ShowFloat)
	readBool("showTaskbar", &cfg.ShowTaskbar)
	readStr("floatMode", &cfg.FloatMode)
	readStr("floatStyle", &cfg.FloatStyle)
	readInt("floatWidth", &cfg.FloatWidth)
	readInt("floatLines", &cfg.FloatLines)
	readInt("floatFontSize", &cfg.FloatFontSize)
	readFloat("opacity", &cfg.Opacity)
	readBool("fadeOnLeave", &cfg.FadeOnLeave)
	readFloat("idleOpacity", &cfg.IdleOpacity)
	readBool("excludeFromCapture", &cfg.ExcludeFromCapture)
	readBool("autoHideMeeting", &cfg.AutoHideMeeting)
	readBool("bossRestoreHub", &cfg.BossRestoreHub)
	readBool("lockPosition", &cfg.LockPosition)
	readBool("clickThrough", &cfg.ClickThrough)
	readBool("enableSearchResults", &cfg.EnableSearchResults)
	readBool("compactSearchResults", &cfg.CompactSearchResults)

	readInt("taskbarWidth", &cfg.TaskbarWidth)
	readInt("taskbarFontSize", &cfg.TaskbarFontSize)
	readInt("taskbarOffsetX", &cfg.TaskbarOffsetX)

	readInt("readerCharsPerPage", &cfg.ReaderCharsPerPage)
	readInt("readerAutoScrollSec", &cfg.ReaderAutoScrollSec)
	readStr("readerTextColor", &cfg.ReaderTextColor)
	readBool("enableNetworkFeeds", &cfg.EnableNetworkFeeds)
	readStr("customRssUrls", &cfg.CustomRssURLs)

	readInt("waterReminderMin", &cfg.WaterReminderMin)
	readInt("standReminderMin", &cfg.StandReminderMin)
	readInt("offWorkAlertMin", &cfg.OffWorkAlertMin)

	return cfg.Normalize()
}

func (c Config) Normalize() Config {
	def := DefaultConfig()
	if !isValidHHMM(c.WorkStart) {
		c.WorkStart = def.WorkStart
	}
	if !isValidHHMM(c.WorkEnd) {
		c.WorkEnd = def.WorkEnd
	}
	if !isValidHHMM(c.LunchStart) {
		c.LunchStart = def.LunchStart
	}
	if !isValidHHMM(c.LunchEnd) {
		c.LunchEnd = def.LunchEnd
	}
	switch c.WorkSchedule {
	case scheduleDouble, scheduleBigSmall, scheduleSingle:
	default:
		c.WorkSchedule = def.WorkSchedule
	}
	c.PayDay = clampInt(c.PayDay, 1, 31)
	c.MonthlySalary = clampFloat(c.MonthlySalary, 0, 1000000)
	c.WorkDaysPerMonth = clampFloat(c.WorkDaysPerMonth, 10, 31)

	switch c.FloatMode {
	case floatModeReader, floatModeCountdown, floatModeFeed:
	default:
		c.FloatMode = def.FloatMode
	}
	switch c.FloatStyle {
	case floatStyleTransparent, floatStyleCodeLog, floatStyleCard:
	default:
		c.FloatStyle = def.FloatStyle
	}
	c.FloatWidth = clampInt(c.FloatWidth, 260, 960)
	c.FloatLines = clampInt(c.FloatLines, 1, 4)
	c.FloatFontSize = clampInt(c.FloatFontSize, 10, 22)
	c.Opacity = clampFloat(c.Opacity, 0.15, 1.0)
	c.IdleOpacity = clampFloat(c.IdleOpacity, 0.0, 0.6)

	c.TaskbarWidth = clampInt(c.TaskbarWidth, 140, 480)
	c.TaskbarFontSize = clampInt(c.TaskbarFontSize, 9, 16)
	c.TaskbarOffsetX = clampInt(c.TaskbarOffsetX, -800, 800)

	c.ReaderCharsPerPage = clampInt(c.ReaderCharsPerPage, 16, 120)
	c.ReaderAutoScrollSec = clampInt(c.ReaderAutoScrollSec, 0, 120)
	c.ReaderTextColor = normalizeHexColor(c.ReaderTextColor)

	c.WaterReminderMin = clampInt(c.WaterReminderMin, 0, 240)
	c.StandReminderMin = clampInt(c.StandReminderMin, 0, 240)
	c.OffWorkAlertMin = clampInt(c.OffWorkAlertMin, 0, 60)
	return c
}

func (c Config) ToSettingsMap() map[string]any {
	return map[string]any{
		"workStart":            c.WorkStart,
		"workEnd":              c.WorkEnd,
		"lunchStart":           c.LunchStart,
		"lunchEnd":             c.LunchEnd,
		"workSchedule":         c.WorkSchedule,
		"payDay":               c.PayDay,
		"monthlySalary":        c.MonthlySalary,
		"workDaysPerMonth":     c.WorkDaysPerMonth,
		"showSalary":           c.ShowSalary,
		"showFloat":            c.ShowFloat,
		"showTaskbar":          c.ShowTaskbar,
		"floatMode":            c.FloatMode,
		"floatStyle":           c.FloatStyle,
		"floatWidth":           c.FloatWidth,
		"floatLines":           c.FloatLines,
		"floatFontSize":        c.FloatFontSize,
		"opacity":              c.Opacity,
		"fadeOnLeave":          c.FadeOnLeave,
		"idleOpacity":          c.IdleOpacity,
		"excludeFromCapture":   c.ExcludeFromCapture,
		"autoHideMeeting":      c.AutoHideMeeting,
		"bossRestoreHub":       c.BossRestoreHub,
		"lockPosition":         c.LockPosition,
		"clickThrough":         c.ClickThrough,
		"enableSearchResults":  c.EnableSearchResults,
		"compactSearchResults": c.CompactSearchResults,
		"taskbarWidth":         c.TaskbarWidth,
		"taskbarFontSize":      c.TaskbarFontSize,
		"taskbarOffsetX":       c.TaskbarOffsetX,
		"readerCharsPerPage":   c.ReaderCharsPerPage,
		"readerAutoScrollSec":  c.ReaderAutoScrollSec,
		"readerTextColor":      c.ReaderTextColor,
		"enableNetworkFeeds":   c.EnableNetworkFeeds,
		"customRssUrls":        c.CustomRssURLs,
		"waterReminderMin":     c.WaterReminderMin,
		"standReminderMin":     c.StandReminderMin,
		"offWorkAlertMin":      c.OffWorkAlertMin,
	}
}

func isValidHHMM(s string) bool {
	parts := strings.Split(strings.TrimSpace(s), ":")
	if len(parts) != 2 {
		return false
	}
	h, err1 := strconv.Atoi(parts[0])
	m, err2 := strconv.Atoi(parts[1])
	return err1 == nil && err2 == nil && h >= 0 && h <= 23 && m >= 0 && m <= 59
}

func parseHHMMMinutes(s string, fallback int) int {
	parts := strings.Split(strings.TrimSpace(s), ":")
	if len(parts) != 2 {
		return fallback
	}
	h, err1 := strconv.Atoi(parts[0])
	m, err2 := strconv.Atoi(parts[1])
	if err1 != nil || err2 != nil || h < 0 || h > 23 || m < 0 || m > 59 {
		return fallback
	}
	return h*60 + m
}

func normalizeHexColor(s string) string {
	s = strings.TrimSpace(s)
	if s == "" {
		return ""
	}
	if !strings.HasPrefix(s, "#") {
		s = "#" + s
	}
	if len(s) != 7 {
		return ""
	}
	if _, err := strconv.ParseUint(s[1:], 16, 32); err != nil {
		return ""
	}
	return strings.ToUpper(s)
}

func parseHexRGB(s string) (uint32, bool) {
	n := normalizeHexColor(s)
	if n == "" {
		return 0, false
	}
	v, err := strconv.ParseUint(n[1:], 16, 32)
	if err != nil {
		return 0, false
	}
	return uint32(v), true
}

func clampInt(v, lo, hi int) int {
	if v < lo {
		return lo
	}
	if v > hi {
		return hi
	}
	return v
}

func clampFloat(v, lo, hi float64) float64 {
	if v < lo {
		return lo
	}
	if v > hi {
		return hi
	}
	return v
}

func cycleFloatStyle(cur string) string {
	switch cur {
	case floatStyleTransparent:
		return floatStyleCodeLog
	case floatStyleCodeLog:
		return floatStyleCard
	default:
		return floatStyleTransparent
	}
}

func cycleFloatMode(cur string) string {
	switch cur {
	case floatModeReader:
		return floatModeCountdown
	case floatModeCountdown:
		return floatModeFeed
	default:
		return floatModeReader
	}
}
