package main

import (
	"context"
	"math"
	"strconv"
	"strings"
	"time"

	"github.com/FluentLauncher/FluentLauncher-plugins/sdk"
)

const (
	stabWork   = "work"
	stabFloat  = "float"
	stabReader = "reader"
	stabHealth = "health"
)

var moyuColorSwatches = []string{
	"#8A9BA8",
	"#9AA5B1",
	"#6B7280",
	"#4CC2FF",
	"#3BD671",
	"#FFB020",
	"#F5F5F5",
	"#1E1E1E",
}

func normalizeSettingsTab(tab string) string {
	switch tab {
	case stabWork, stabFloat, stabReader, stabHealth:
		return tab
	default:
		return stabWork
	}
}

func formatNumericText(v float64) string {
	if math.Abs(v-math.Round(v)) < 1e-6 {
		return strconv.FormatInt(int64(math.Round(v)), 10)
	}
	return strconv.FormatFloat(v, 'f', -1, 64)
}

func (v *viewManager) buildSettingsModel(sess *viewSession, cfg Config) pluginsdk.ViewModel {
	lang := v.handler.getLang()
	tab := normalizeSettingsTab(sess.activeTab)

	vm := pluginsdk.ViewModel{
		ViewID:     viewIDSettings,
		Title:      tr(lang, "设置", "設定", "Settings"),
		Layout:     pluginsdk.ViewLayoutCard,
		Detachable: true,
		StatusText: tr(lang, "所有修改实时生效", "所有修改即時生效", "Changes apply immediately"),
		Tabs: []pluginsdk.ViewTab{
			{ID: stabWork, Title: tr(lang, "工作与薪资", "工作與薪資", "Work & Salary")},
			{ID: stabFloat, Title: tr(lang, "浮窗与隐蔽", "浮窗與隱蔽", "Overlay & Stealth")},
			{ID: stabReader, Title: tr(lang, "阅读与热榜", "閱讀與熱榜", "Reader & Feeds")},
			{ID: stabHealth, Title: tr(lang, "健康与提醒", "健康與提醒", "Health & Alerts")},
		},
		ActiveTab: tab,
		FooterActions: []pluginsdk.ViewButton{
			{ID: "reset-all", Title: tr(lang, "恢复默认设置", "恢復預設設定", "Reset Defaults"), Tone: "subtle"},
		},
	}

	switch tab {
	case stabFloat:
		vm.Blocks = buildMoyuSettingsFloatBlocks(cfg, lang)
	case stabReader:
		vm.Blocks = buildMoyuSettingsReaderBlocks(cfg, len(v.handler.reader.Books()), lang)
	case stabHealth:
		vm.Blocks = buildMoyuSettingsHealthBlocks(cfg, lang)
	default:
		vm.Blocks = buildMoyuSettingsWorkBlocks(cfg, lang)
	}
	return vm
}

func buildMoyuSettingsWorkBlocks(cfg Config, lang langCode) []pluginsdk.ViewBlock {
	return []pluginsdk.ViewBlock{
		{
			Kind:    pluginsdk.BlockGrid,
			ID:      "work-time-grid",
			Title:   tr(lang, "作息时间（24 小时制 HH:MM）", "作息時間（24 小時制 HH:MM）", "Work Hours (24h HH:MM)"),
			Columns: 1,
			Children: []pluginsdk.ViewBlock{
				pluginsdk.TextControl("workStart",
					tr(lang, "上班时间", "上班時間", "Work Start"),
					tr(lang, "默认 09:00", "預設 09:00", "Default 09:00"),
					cfg.WorkStart, "09:00"),
				pluginsdk.TextControl("workEnd",
					tr(lang, "下班时间", "下班時間", "Work End"),
					tr(lang, "默认 18:00", "預設 18:00", "Default 18:00"),
					cfg.WorkEnd, "18:00"),
				pluginsdk.TextControl("lunchStart",
					tr(lang, "午休开始时间", "午休開始時間", "Lunch Start"),
					tr(lang, "默认 12:00", "預設 12:00", "Default 12:00"),
					cfg.LunchStart, "12:00"),
				pluginsdk.TextControl("lunchEnd",
					tr(lang, "午休结束时间", "午休結束時間", "Lunch End"),
					tr(lang, "默认 13:30", "預設 13:30", "Default 13:30"),
					cfg.LunchEnd, "13:30"),
			},
		},
		{
			Kind:    pluginsdk.BlockGrid,
			ID:      "work-salary-grid",
			Title:   tr(lang, "休假与薪资估算（仅本地计算）", "休假與薪資估算（僅本機計算）", "Schedule & Salary (Local Only)"),
			Columns: 1,
			Children: []pluginsdk.ViewBlock{
				pluginsdk.SelectControl("workSchedule",
					tr(lang, "休假制度", "休假制度", "Weekend Schedule"),
					"", cfg.WorkSchedule,
					[]pluginsdk.ViewControlOption{
						{Value: scheduleDouble, Label: tr(lang, "双休", "雙休", "Double Weekend")},
						{Value: scheduleBigSmall, Label: tr(lang, "大小周", "大小週", "Alternating Week")},
						{Value: scheduleSingle, Label: tr(lang, "单休", "單休", "Single Rest Day")},
					}),
				pluginsdk.SliderControl("payDay",
					tr(lang, "每月发薪日", "每月發薪日", "Monthly Payday"),
					tr(lang, "1 ~ 31 日，超出月末自动按月末算", "1 ~ 31 日，超出月末自動按月末算", "Day 1–31 (clamped to month end)"),
					float64(cfg.PayDay), 1, 31, 1, tr(lang, " 日", " 日", "")),
				pluginsdk.TextControl("monthlySalary",
					tr(lang, "月薪参考（元）", "月薪參考（元）", "Monthly Salary"),
					tr(lang, "直接输入数字，设为 0 隐藏具体金额", "直接輸入數字，設為 0 隱藏具體金額", "Enter amount directly; 0 hides salary"),
					formatNumericText(cfg.MonthlySalary), "15000"),
				pluginsdk.TextControl("workDaysPerMonth",
					tr(lang, "月计薪天数", "月計薪天數", "Work Days / Month"),
					tr(lang, "10 ~ 31 天，默认 21.75", "10 ~ 31 天，預設 21.75", "10–31 days, default 21.75"),
					formatNumericText(cfg.WorkDaysPerMonth), "21.75"),
				pluginsdk.SwitchControl("showSalary",
					tr(lang, "显示实时薪资统计", "顯示即時薪資統計", "Show Live Earnings"),
					tr(lang, "关闭后看板和搜索结果仅展示倒计时与进度", "關閉後看板和搜尋結果僅展示倒數與進度", "When off, only countdowns and progress are shown"),
					cfg.ShowSalary),
			},
		},
	}
}

func buildMoyuSettingsFloatBlocks(cfg Config, lang langCode) []pluginsdk.ViewBlock {
	return []pluginsdk.ViewBlock{
		{
			Kind:    pluginsdk.BlockGrid,
			ID:      "float-switches",
			Title:   tr(lang, "显示入口与模式", "顯示入口與模式", "Overlays & Mode"),
			Columns: 1,
			Children: []pluginsdk.ViewBlock{
				pluginsdk.SwitchControl("showFloat",
					tr(lang, "显示桌面隐蔽浮窗", "顯示桌面隱蔽浮窗", "Show Floating Bar"),
					tr(lang, "不抢焦点、不上任务栏的轻量透明摸鱼条", "不搶焦點、不上工作列的輕量透明摸魚條", "Focusless translucent desktop overlay"),
					cfg.ShowFloat),
				pluginsdk.SwitchControl("showTaskbar",
					tr(lang, "内嵌到 Win11 任务栏", "內嵌到 Win11 工作列", "Embed in Win11 Taskbar"),
					tr(lang, "在任务栏空白区稳定嵌入单行摸鱼条", "在工作列空白區穩定嵌入單行摸魚條", "Single-line strip inside Windows 11 taskbar"),
					cfg.ShowTaskbar),
				pluginsdk.SelectControl("floatMode",
					tr(lang, "浮窗展示内容", "浮窗展示內容", "Bar Content Mode"),
					"", cfg.FloatMode,
					[]pluginsdk.ViewControlOption{
						{Value: floatModeReader, Label: floatModeLabel(floatModeReader, lang)},
						{Value: floatModeCountdown, Label: floatModeLabel(floatModeCountdown, lang)},
						{Value: floatModeFeed, Label: floatModeLabel(floatModeFeed, lang)},
					}),
				pluginsdk.SelectControl("floatStyle",
					tr(lang, "浮窗伪装皮肤", "浮窗偽裝皮膚", "Disguise Style"),
					"", cfg.FloatStyle,
					[]pluginsdk.ViewControlOption{
						{Value: floatStyleTransparent, Label: floatStyleLabel(floatStyleTransparent, lang)},
						{Value: floatStyleCodeLog, Label: floatStyleLabel(floatStyleCodeLog, lang)},
						{Value: floatStyleCard, Label: floatStyleLabel(floatStyleCard, lang)},
					}),
			},
		},
		{
			Kind:    pluginsdk.BlockGrid,
			ID:      "float-layout-grid",
			Title:   tr(lang, "尺寸与透明度", "尺寸與透明度", "Size & Opacity"),
			Columns: 1,
			Children: []pluginsdk.ViewBlock{
				pluginsdk.SliderControl("floatWidth",
					tr(lang, "浮窗宽度", "浮窗寬度", "Bar Width"),
					"", float64(cfg.FloatWidth), 260, 960, 10, " px"),
				pluginsdk.SliderControl("floatLines",
					tr(lang, "浮窗显示行数", "浮窗顯示行數", "Visible Lines"),
					tr(lang, "单行最隐蔽", "單行最隱蔽", "1 line is most discreet"),
					float64(cfg.FloatLines), 1, 4, 1, tr(lang, " 行", " 行", "")),
				pluginsdk.SliderControl("floatFontSize",
					tr(lang, "浮窗字号", "浮窗字號", "Bar Font Size"),
					"", float64(cfg.FloatFontSize), 10, 22, 1, " px"),
				pluginsdk.SliderControl("opacity",
					tr(lang, "浮窗不透明度", "浮窗不透明度", "Active Opacity"),
					tr(lang, "鼠标悬停时保持清晰", "滑鼠懸停時保持清晰", "Used while hovering"),
					cfg.Opacity, 0.15, 1.0, 0.05, ""),
				pluginsdk.SwitchControl("fadeOnLeave",
					tr(lang, "鼠标移出自动变淡", "滑鼠移出自動變淡", "Fade on Pointer Leave"),
					tr(lang, "移开后降至下方待机透明度", "移開後降至下方待機透明度", "Dim when pointer leaves the bar"),
					cfg.FadeOnLeave),
				pluginsdk.ControlBlock(pluginsdk.ViewControl{
					ID:          "idleOpacity",
					Kind:        pluginsdk.ControlSlider,
					Title:       tr(lang, "移出后待机透明度", "移出後待機透明度", "Idle Opacity"),
					Description: tr(lang, "设为 0 移开完全隐身", "設為 0 移開完全隱身", "0 hides completely on idle"),
					Disabled:    !cfg.FadeOnLeave,
					NumberValue: cfg.IdleOpacity,
					Min:         pluginsdk.Float64(0.0),
					Max:         pluginsdk.Float64(0.6),
					Step:        pluginsdk.Float64(0.02),
				}),
			},
		},
		{
			Kind:    pluginsdk.BlockGrid,
			ID:      "float-stealth-grid",
			Title:   tr(lang, "隐蔽与安全策略", "隱蔽與安全策略", "Stealth & Safety"),
			Columns: 1,
			Children: []pluginsdk.ViewBlock{
				pluginsdk.SwitchControl("excludeFromCapture",
					tr(lang, "防共享屏幕与截屏捕获", "防共享螢幕與截圖捕獲", "Exclude from Screen Capture"),
					tr(lang, "启用 WDA_EXCLUDEFROMCAPTURE", "啟用 WDA_EXCLUDEFROMCAPTURE", "Uses WDA_EXCLUDEFROMCAPTURE"),
					cfg.ExcludeFromCapture),
				pluginsdk.SwitchControl("autoHideMeeting",
					tr(lang, "会议/全屏演示自动隐身", "會議/全螢幕簡報自動隱身", "Auto-Hide in Meetings & Fullscreen"),
					tr(lang, "检测到全屏或会议/录屏软件前台时自动隐身", "偵測到全螢幕或會議/錄影軟體前景時自動隱身", "Hide during meetings, screen-share, or fullscreen"),
					cfg.AutoHideMeeting),
				pluginsdk.SwitchControl("bossRestoreHub",
					tr(lang, "老板键恢复时重开独立面板", "老闆鍵恢復時重開獨立面板", "Reopen Hub on Boss-Key Restore"),
					tr(lang, "隐藏前若面板已开，恢复时同步重开", "隱藏前若面板已開，恢復時同步重開", "Reopen previously active hub tab"),
					cfg.BossRestoreHub),
				pluginsdk.SwitchControl("lockPosition",
					tr(lang, "锁定浮窗位置", "鎖定浮窗位置", "Lock Bar Position"),
					"", cfg.LockPosition),
				pluginsdk.SwitchControl("clickThrough",
					tr(lang, "浮窗鼠标穿透", "浮窗滑鼠穿透", "Click-Through Mode"),
					"", cfg.ClickThrough),
				pluginsdk.SwitchControl("enableSearchResults",
					tr(lang, "在搜索框显示摸鱼结果", "在搜尋框顯示摸魚結果", "Show Results in Search Bar"),
					tr(lang, "关闭后搜索框完全隐藏摸鱼条目，仅用快捷键与独立窗口", "關閉後搜尋框完全隱藏摸魚條目，僅用快速鍵與獨立視窗", "Hide all Moyu items from launcher search; use hotkeys & hub only"),
					cfg.EnableSearchResults),
				pluginsdk.ControlBlock(pluginsdk.ViewControl{
					ID:          "compactSearchResults",
					Kind:        pluginsdk.ControlSwitch,
					Title:       tr(lang, "精简搜索框摸鱼结果", "精簡搜尋框摸魚結果", "Compact Search Results"),
					Description: tr(lang, "默认仅显示 2 条核心入口，关闭后展开全部 6 条快捷项", "預設僅顯示 2 條核心入口，關閉後展開全部 6 條快捷項", "Show only 2 core entries by default; turn off to list all 6"),
					Disabled:    !cfg.EnableSearchResults,
					BoolValue:   cfg.CompactSearchResults,
				}),
			},
		},
		{
			Kind:      pluginsdk.BlockCollapsible,
			ID:        "taskbar-settings-group",
			Title:     tr(lang, "任务栏设置", "工作列設定", "Taskbar Settings"),
			Collapsed: false,
			Children: []pluginsdk.ViewBlock{
				{
					Kind:    pluginsdk.BlockGrid,
					ID:      "taskbar-grid",
					Columns: 1,
					Children: []pluginsdk.ViewBlock{
						pluginsdk.SliderControl("taskbarWidth",
							tr(lang, "任务栏条宽度", "工作列條寬度", "Strip Width"),
							"", float64(cfg.TaskbarWidth), 140, 480, 10, " px"),
						pluginsdk.SliderControl("taskbarFontSize",
							tr(lang, "任务栏字号", "工作列字號", "Font Size"),
							"", float64(cfg.TaskbarFontSize), 9, 16, 1, " px"),
						pluginsdk.SliderControl("taskbarOffsetX",
							tr(lang, "水平偏移", "水平偏移", "Horizontal Offset"),
							tr(lang, "负左正右", "負左正右", "Negative left, positive right"),
							float64(cfg.TaskbarOffsetX), -800, 800, 4, " px"),
					},
				},
			},
		},
	}
}

func buildMoyuSettingsReaderBlocks(cfg Config, bookCount int, lang langCode) []pluginsdk.ViewBlock {
	return []pluginsdk.ViewBlock{
		{
			Kind: pluginsdk.BlockButtons,
			Buttons: []pluginsdk.ViewButton{
				{
					ID:    "reader-import",
					Title: tr(lang, "导入本地书籍（TXT / MD / EPUB）", "匯入本機書籍（TXT / MD / EPUB）", "Import Local Book (TXT / MD / EPUB)"),
					Icon:  pluginsdk.IconBook,
				},
			},
		},
		{
			Kind:  pluginsdk.BlockCallout,
			Tone:  "info",
			Title: tr(lang, "当前书架", "目前書架", "Bookshelf"),
			Text: tr(lang,
				"已收录 "+strconv.Itoa(bookCount)+" 本书籍；也可在「主面板 → 隐蔽阅读」顶部随时导入、切换章节与搜索。",
				"已收錄 "+strconv.Itoa(bookCount)+" 本書籍；也可在「主面板 → 隱蔽閱讀」頂部隨時匯入、切換章節與搜尋。",
				strconv.Itoa(bookCount)+" book(s) in bookshelf. You can also import, switch chapters, and search in Hub → Reader."),
		},
		{
			Kind:    pluginsdk.BlockGrid,
			ID:      "reader-settings-grid",
			Title:   tr(lang, "隐蔽阅读", "隱蔽閱讀", "Stealth Reader"),
			Columns: 1,
			Children: []pluginsdk.ViewBlock{
				pluginsdk.SliderControl("readerCharsPerPage",
					tr(lang, "单行/单页字符数", "單行/單頁字元數", "Chars per Page"),
					"", float64(cfg.ReaderCharsPerPage), 16, 120, 2, ""),
				pluginsdk.SliderControl("readerAutoScrollSec",
					tr(lang, "自动翻页间隔", "自動翻頁間隔", "Auto-Scroll Interval"),
					tr(lang, "0 关闭自动翻页；推荐 5 ~ 15 秒", "0 關閉自動翻頁；推薦 5 ~ 15 秒", "0 disables auto-scroll"),
					float64(cfg.ReaderAutoScrollSec), 0, 120, 1, tr(lang, " 秒", " 秒", " s")),
				pluginsdk.ControlBlock(pluginsdk.ViewControl{
					ID:          "readerTextColor",
					Kind:        pluginsdk.ControlColor,
					Title:       tr(lang, "自定义浮窗文字颜色", "自訂浮窗文字顏色", "Custom Bar Text Color"),
					Description: tr(lang, "留空自动跟随主题", "留空自動跟隨主題", "Leave blank to follow theme"),
					TextValue:   cfg.ReaderTextColor,
					Placeholder: tr(lang, "自动", "自動", "Auto"),
					Swatches:    moyuColorSwatches,
				}),
			},
		},
		{
			Kind:    pluginsdk.BlockGrid,
			ID:      "feeds-settings-grid",
			Title:   tr(lang, "轻热榜与 RSS", "輕熱榜與 RSS", "Light Feeds & RSS"),
			Columns: 1,
			Children: []pluginsdk.ViewBlock{
				pluginsdk.SwitchControl("enableNetworkFeeds",
					tr(lang, "启用在线轻热榜与 RSS", "啟用線上輕熱榜與 RSS", "Enable Online Feeds & RSS"),
					tr(lang, "关闭后保持 100% 离线", "關閉後保持 100% 離線", "Turn off for 100% offline usage"),
					cfg.EnableNetworkFeeds),
				pluginsdk.ControlBlock(pluginsdk.ViewControl{
					ID:          "customRssUrls",
					Kind:        pluginsdk.ControlText,
					Title:       tr(lang, "自定义 RSS / Atom 订阅地址", "自訂 RSS / Atom 訂閱位址", "Custom RSS / Atom URLs"),
					Description: tr(lang, "多个地址用逗号或换行分隔", "多個位址用逗號或換行分隔", "Separate multiple URLs with commas or newlines"),
					Span:        2,
					TextValue:   cfg.CustomRssURLs,
					Placeholder: "https://example.com/feed.xml",
				}),
			},
		},
	}
}

func buildMoyuSettingsHealthBlocks(cfg Config, lang langCode) []pluginsdk.ViewBlock {
	minUnit := tr(lang, " 分", " 分", " min")
	return []pluginsdk.ViewBlock{
		{
			Kind:    pluginsdk.BlockGrid,
			ID:      "health-grid",
			Title:   tr(lang, "健康与下班提醒（0 表示关闭）", "健康與下班提醒（0 表示關閉）", "Reminders (0 to disable)"),
			Columns: 1,
			Children: []pluginsdk.ViewBlock{
				pluginsdk.SliderControl("waterReminderMin",
					tr(lang, "喝水提醒间隔", "喝水提醒間隔", "Water Reminder"),
					tr(lang, "推荐 45 或 60 分钟，0 表示关闭", "推薦 45 或 60 分鐘，0 表示關閉", "Recommended: 45 or 60 min"),
					float64(cfg.WaterReminderMin), 0, 240, 5, minUnit),
				pluginsdk.SliderControl("standReminderMin",
					tr(lang, "护眼/站立提醒间隔", "護眼/站立提醒間隔", "Eye / Stand Break"),
					tr(lang, "推荐 60 或 90 分钟，0 表示关闭", "推薦 60 或 90 分鐘，0 表示關閉", "Recommended: 60 or 90 min"),
					float64(cfg.StandReminderMin), 0, 240, 5, minUnit),
				pluginsdk.SliderControl("offWorkAlertMin",
					tr(lang, "下班前提醒", "下班前提醒", "Off-Work Alert"),
					tr(lang, "距离下班前几分钟通知，0 表示关闭", "距離下班前幾分鐘通知，0 表示關閉", "Minutes before quitting time"),
					float64(cfg.OffWorkAlertMin), 0, 60, 1, minUnit),
			},
		},
		{
			Kind:  pluginsdk.BlockCallout,
			Tone:  "info",
			Title: tr(lang, "老板键静音保护", "老闆鍵靜音保護", "Boss-Key Quiet Mode"),
			Text:  tr(lang, "老板键隐身期间会自动抑制所有喝水/护眼/下班通知，避免暴露。", "老闆鍵隱身期間會自動抑制所有喝水/護眼/下班通知，避免暴露。", "All reminders are suppressed while hidden by the boss key."),
		},
	}
}

func (v *viewManager) handleSettingsEvent(ctx context.Context, event pluginsdk.ViewEvent) (pluginsdk.ViewEventResult, error) {
	v.mu.Lock()
	sess, ok := v.sessions[event.SessionID]
	if !ok {
		v.mu.Unlock()
		return pluginsdk.ViewEventResult{Close: true}, nil
	}

	switch event.Type {
	case pluginsdk.ViewEventTab:
		sess.activeTab = normalizeSettingsTab(event.TargetID)
		v.mu.Unlock()
		return v.renderSession(event.SessionID), nil

	case pluginsdk.ViewEventChange:
		v.mu.Unlock()
		v.handleSettingsChange(event.TargetID, event.Value)
		return v.renderSession(event.SessionID), nil

	case pluginsdk.ViewEventAction:
		v.mu.Unlock()
		switch event.TargetID {
		case "reset-all":
			def := DefaultConfig()
			v.handler.applyConfigUpdates(def, def.ToSettingsMap(), 0)
			v.handler.views.pushAll()
			return v.renderSession(event.SessionID), nil
		case "reader-import":
			v.importBookSync(ctx)
			v.pushReaderIfOpen()
			return v.renderSession(event.SessionID), nil
		}
		return v.renderSession(event.SessionID), nil
	}

	v.mu.Unlock()
	_ = ctx
	return v.renderSession(event.SessionID), nil
}

func (v *viewManager) handleSettingsChange(targetID, value string) {
	cfg := v.handler.getConfig()
	updates := map[string]any{}
	trimmed := strings.TrimSpace(value)

	parseBool := func() (bool, bool) {
		b, err := strconv.ParseBool(trimmed)
		return b, err == nil
	}
	parseFloat := func(minV, maxV float64) (float64, bool) {
		f, err := strconv.ParseFloat(trimmed, 64)
		if err != nil || math.IsNaN(f) || math.IsInf(f, 0) {
			return 0, false
		}
		return clampFloat(f, minV, maxV), true
	}
	parseInt := func(minV, maxV int) (int, bool) {
		f, ok := parseFloat(float64(minV), float64(maxV))
		if !ok {
			return 0, false
		}
		return clampInt(int(math.Round(f)), minV, maxV), true
	}

	switch targetID {
	// Work & Salary
	case "workStart":
		if isValidHHMM(trimmed) {
			cfg.WorkStart = trimmed
			updates[targetID] = trimmed
		}
	case "workEnd":
		if isValidHHMM(trimmed) {
			cfg.WorkEnd = trimmed
			updates[targetID] = trimmed
		}
	case "lunchStart":
		if isValidHHMM(trimmed) {
			cfg.LunchStart = trimmed
			updates[targetID] = trimmed
		}
	case "lunchEnd":
		if isValidHHMM(trimmed) {
			cfg.LunchEnd = trimmed
			updates[targetID] = trimmed
		}
	case "workSchedule":
		if trimmed == scheduleDouble || trimmed == scheduleBigSmall || trimmed == scheduleSingle {
			cfg.WorkSchedule = trimmed
			updates[targetID] = trimmed
		}
	case "payDay":
		if n, ok := parseInt(1, 31); ok {
			cfg.PayDay = n
			updates[targetID] = n
		}
	case "monthlySalary":
		if f, ok := parseFloat(0, 1000000); ok {
			cfg.MonthlySalary = f
			updates[targetID] = f
		}
	case "workDaysPerMonth":
		if f, ok := parseFloat(10, 31); ok {
			cfg.WorkDaysPerMonth = f
			updates[targetID] = f
		}
	case "showSalary":
		if b, ok := parseBool(); ok {
			cfg.ShowSalary = b
			updates[targetID] = b
		}

	// Overlay & Stealth
	case "showFloat":
		if b, ok := parseBool(); ok {
			cfg.ShowFloat = b
			updates[targetID] = b
		}
	case "showTaskbar":
		if b, ok := parseBool(); ok {
			cfg.ShowTaskbar = b
			updates[targetID] = b
		}
	case "floatMode":
		if trimmed == floatModeReader || trimmed == floatModeCountdown || trimmed == floatModeFeed {
			cfg.FloatMode = trimmed
			updates[targetID] = trimmed
		}
	case "floatStyle":
		if trimmed == floatStyleTransparent || trimmed == floatStyleCodeLog || trimmed == floatStyleCard {
			cfg.FloatStyle = trimmed
			updates[targetID] = trimmed
		}
	case "floatWidth":
		if n, ok := parseInt(260, 960); ok {
			cfg.FloatWidth = n
			updates[targetID] = n
		}
	case "floatLines":
		if n, ok := parseInt(1, 4); ok {
			cfg.FloatLines = n
			updates[targetID] = n
		}
	case "floatFontSize":
		if n, ok := parseInt(10, 22); ok {
			cfg.FloatFontSize = n
			updates[targetID] = n
		}
	case "opacity":
		if f, ok := parseFloat(0.15, 1.0); ok {
			cfg.Opacity = f
			updates[targetID] = f
		}
	case "fadeOnLeave":
		if b, ok := parseBool(); ok {
			cfg.FadeOnLeave = b
			updates[targetID] = b
		}
	case "idleOpacity":
		if f, ok := parseFloat(0.0, 0.6); ok {
			cfg.IdleOpacity = f
			updates[targetID] = f
		}
	case "excludeFromCapture":
		if b, ok := parseBool(); ok {
			cfg.ExcludeFromCapture = b
			updates[targetID] = b
		}
	case "autoHideMeeting":
		if b, ok := parseBool(); ok {
			cfg.AutoHideMeeting = b
			updates[targetID] = b
		}
	case "bossRestoreHub":
		if b, ok := parseBool(); ok {
			cfg.BossRestoreHub = b
			updates[targetID] = b
		}
	case "lockPosition":
		if b, ok := parseBool(); ok {
			cfg.LockPosition = b
			updates[targetID] = b
		}
	case "clickThrough":
		if b, ok := parseBool(); ok {
			cfg.ClickThrough = b
			updates[targetID] = b
		}
	case "enableSearchResults":
		if b, ok := parseBool(); ok {
			cfg.EnableSearchResults = b
			updates[targetID] = b
		}
	case "compactSearchResults":
		if b, ok := parseBool(); ok {
			cfg.CompactSearchResults = b
			updates[targetID] = b
		}

	// Taskbar
	case "taskbarWidth":
		if n, ok := parseInt(140, 480); ok {
			cfg.TaskbarWidth = n
			updates[targetID] = n
		}
	case "taskbarFontSize":
		if n, ok := parseInt(9, 16); ok {
			cfg.TaskbarFontSize = n
			updates[targetID] = n
		}
	case "taskbarOffsetX":
		if n, ok := parseInt(-800, 800); ok {
			cfg.TaskbarOffsetX = n
			updates[targetID] = n
		}

	// Reader & Feeds
	case "readerCharsPerPage":
		if n, ok := parseInt(16, 120); ok {
			cfg.ReaderCharsPerPage = n
			updates[targetID] = n
		}
	case "readerAutoScrollSec":
		if n, ok := parseInt(0, 120); ok {
			cfg.ReaderAutoScrollSec = n
			updates[targetID] = n
		}
	case "readerTextColor":
		if trimmed == "" {
			cfg.ReaderTextColor = ""
			updates[targetID] = ""
		} else if norm := normalizeHexColor(trimmed); norm != "" {
			cfg.ReaderTextColor = norm
			updates[targetID] = norm
		}
	case "enableNetworkFeeds":
		if b, ok := parseBool(); ok {
			cfg.EnableNetworkFeeds = b
			updates[targetID] = b
		}
	case "customRssUrls":
		cfg.CustomRssURLs = trimmed
		updates[targetID] = trimmed

	// Health & Alerts
	case "waterReminderMin":
		if n, ok := parseInt(0, 240); ok {
			cfg.WaterReminderMin = n
			updates[targetID] = n
		}
	case "standReminderMin":
		if n, ok := parseInt(0, 240); ok {
			cfg.StandReminderMin = n
			updates[targetID] = n
		}
	case "offWorkAlertMin":
		if n, ok := parseInt(0, 60); ok {
			cfg.OffWorkAlertMin = n
			updates[targetID] = n
		}
	}

	if len(updates) == 0 {
		return
	}
	v.handler.applyConfigUpdates(cfg, updates, 120*time.Millisecond)
}
