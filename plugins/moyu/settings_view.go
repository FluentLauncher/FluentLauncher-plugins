package main

import (
	"context"
	"fmt"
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
		vm.Blocks = buildMoyuSettingsFloatBlocks(cfg, v.handler.isFloatStartupHidden(), v.handler.isTaskbarStartupHidden(), lang)
	case stabReader:
		vm.Blocks = buildMoyuSettingsReaderBlocks(cfg, v.handler.reader.Books(), v.handler.reader.ActiveBookID(), lang)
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
			Columns: 2,
			Children: []pluginsdk.ViewBlock{
				pluginsdk.TextControl("workStart",
					tr(lang, "上班时间", "上班時間", "Work Start"),
					"", cfg.WorkStart, "09:00"),
				pluginsdk.TextControl("workEnd",
					tr(lang, "下班时间", "下班時間", "Work End"),
					"", cfg.WorkEnd, "18:00"),
				pluginsdk.TextControl("lunchStart",
					tr(lang, "午休开始", "午休開始", "Lunch Start"),
					"", cfg.LunchStart, "12:00"),
				pluginsdk.TextControl("lunchEnd",
					tr(lang, "午休结束", "午休結束", "Lunch End"),
					"", cfg.LunchEnd, "13:30"),
			},
		},
		{
			Kind:    pluginsdk.BlockGrid,
			ID:      "work-salary-grid",
			Title:   tr(lang, "休假与薪资估算（仅本地计算）", "休假與薪資估算（僅本機計算）", "Schedule & Salary (Local Only)"),
			Columns: 2,
			Children: []pluginsdk.ViewBlock{
				pluginsdk.SelectControl("workSchedule",
					tr(lang, "休假制度", "休假制度", "Schedule"),
					"", cfg.WorkSchedule,
					[]pluginsdk.ViewControlOption{
						{Value: scheduleDouble, Label: tr(lang, "双休", "雙休", "Double")},
						{Value: scheduleBigSmall, Label: tr(lang, "大小周", "大小週", "Alternating")},
						{Value: scheduleSingle, Label: tr(lang, "单休", "單休", "Single")},
					}),
				pluginsdk.SwitchControl("showSalary",
					tr(lang, "显示实时薪资", "顯示即時薪資", "Show Live Earnings"),
					"", cfg.ShowSalary),
				pluginsdk.TextControl("monthlySalary",
					tr(lang, "月薪参考（元）", "月薪參考（元）", "Monthly Salary"),
					"", formatNumericText(cfg.MonthlySalary), "15000 (0=隐藏)"),
				pluginsdk.TextControl("workDaysPerMonth",
					tr(lang, "月计薪天数", "月計薪天數", "Work Days / Month"),
					"", formatNumericText(cfg.WorkDaysPerMonth), "21.75"),
				pluginsdk.ControlBlock(pluginsdk.ViewControl{
					ID:          "payDay",
					Kind:        pluginsdk.ControlSlider,
					Title:       tr(lang, "每月发薪日", "每月發薪日", "Monthly Payday"),
					Span:        2,
					NumberValue: float64(cfg.PayDay),
					Min:         pluginsdk.Float64(1),
					Max:         pluginsdk.Float64(31),
					Step:        pluginsdk.Float64(1),
					Unit:        tr(lang, " 日", " 日", ""),
				}),
			},
		},
	}
}

func buildMoyuSettingsFloatBlocks(cfg Config, floatStartupHidden, taskbarStartupHidden bool, lang langCode) []pluginsdk.ViewBlock {
	startupHint := tr(lang, "开机自启已暂隐，按快捷键或重切开关恢复", "開機自啟已暫隱，按快捷鍵或重切開關恢復", "Hidden at login startup; toggle or use shortcut to show")
	floatDesc := ""
	if floatStartupHidden {
		floatDesc = startupHint
	}
	taskbarDesc := ""
	if taskbarStartupHidden {
		taskbarDesc = startupHint
	}
	return []pluginsdk.ViewBlock{
		{
			Kind:    pluginsdk.BlockGrid,
			ID:      "float-switches",
			Title:   tr(lang, "显示入口与样式", "顯示入口與樣式", "Overlays & Mode"),
			Columns: 2,
			Children: []pluginsdk.ViewBlock{
				pluginsdk.SwitchControl("showFloat",
					tr(lang, "桌面隐蔽浮窗", "桌面隱蔽浮窗", "Floating Bar"),
					floatDesc, cfg.ShowFloat),
				pluginsdk.SwitchControl("showTaskbar",
					tr(lang, "Win11 任务栏内嵌", "Win11 工作列內嵌", "Taskbar Strip"),
					taskbarDesc, cfg.ShowTaskbar),
				pluginsdk.SelectControl("floatMode",
					tr(lang, "展示内容", "展示內容", "Content Mode"),
					"", cfg.FloatMode,
					[]pluginsdk.ViewControlOption{
						{Value: floatModeReader, Label: floatModeLabel(floatModeReader, lang)},
						{Value: floatModeCountdown, Label: floatModeLabel(floatModeCountdown, lang)},
						{Value: floatModeFeed, Label: floatModeLabel(floatModeFeed, lang)},
					}),
				pluginsdk.SelectControl("floatStyle",
					tr(lang, "伪装皮肤", "偽裝皮膚", "Disguise Style"),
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
			Columns: 2,
			Children: []pluginsdk.ViewBlock{
				pluginsdk.SliderControl("floatWidth",
					tr(lang, "浮窗宽度", "浮窗寬度", "Bar Width"),
					"", float64(cfg.FloatWidth), 260, 960, 10, " px"),
				pluginsdk.SliderControl("floatHeight",
					tr(lang, "浮窗高度", "浮窗高度", "Bar Height"),
					"", float64(cfg.FloatHeight), 28, 600, 4, " px"),
				pluginsdk.SliderControl("floatFontSize",
					tr(lang, "浮窗字号", "浮窗字號", "Font Size"),
					"", float64(cfg.FloatFontSize), 10, 22, 1, " px"),
				pluginsdk.SliderControl("opacity",
					tr(lang, "悬停不透明度", "懸停不透明度", "Active Opacity"),
					"", cfg.Opacity, 0.15, 1.0, 0.05, ""),
				pluginsdk.SwitchControl("fadeOnLeave",
					tr(lang, "移出自动变淡", "移出自動變淡", "Fade on Leave"),
					"", cfg.FadeOnLeave),
				pluginsdk.ControlBlock(pluginsdk.ViewControl{
					ID:          "idleOpacity",
					Kind:        pluginsdk.ControlSlider,
					Title:       tr(lang, "移出待机透明度", "移出待機透明度", "Idle Opacity"),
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
			Columns: 2,
			Children: []pluginsdk.ViewBlock{
				pluginsdk.SwitchControl("excludeFromCapture",
					tr(lang, "防共享屏幕与截屏", "防共享螢幕與截圖", "Exclude from Capture"),
					"", cfg.ExcludeFromCapture),
				pluginsdk.SwitchControl("autoHideMeeting",
					tr(lang, "会议/全屏自动隐身", "會議/全螢幕自動隱身", "Auto-Hide in Meetings"),
					"", cfg.AutoHideMeeting),
				pluginsdk.SwitchControl("bossRestoreHub",
					tr(lang, "老板键恢复面板", "老闆鍵恢復面板", "Reopen Hub on Restore"),
					"", cfg.BossRestoreHub),
				pluginsdk.SwitchControl("lockPosition",
					tr(lang, "锁定浮窗位置", "鎖定浮窗位置", "Lock Bar Position"),
					"", cfg.LockPosition),
				pluginsdk.SwitchControl("clickThrough",
					tr(lang, "浮窗鼠标穿透", "浮窗滑鼠穿透", "Click-Through"),
					"", cfg.ClickThrough),
				pluginsdk.SwitchControl("enableSearchResults",
					tr(lang, "搜索框显示摸鱼", "搜尋框顯示摸魚", "Show in Search Bar"),
					"", cfg.EnableSearchResults),
				pluginsdk.ControlBlock(pluginsdk.ViewControl{
					ID:          "compactSearchResults",
					Kind:        pluginsdk.ControlSwitch,
					Title:       tr(lang, "精简搜索框摸鱼结果", "精簡搜尋框摸魚結果", "Compact Search Results"),
					Description: tr(lang, "仅显示 2 条核心入口，关闭展开全部 6 条", "僅顯示 2 條核心入口，關閉展開全部 6 條", "Show 2 core entries; turn off to list all 6"),
					Span:        2,
					Disabled:    !cfg.EnableSearchResults,
					BoolValue:   cfg.CompactSearchResults,
				}),
			},
		},
		{
			Kind:      pluginsdk.BlockCollapsible,
			ID:        "taskbar-settings-group",
			Title:     tr(lang, "任务栏设置", "工作列設定", "Taskbar Settings"),
			Collapsed: !cfg.ShowTaskbar,
			Children: []pluginsdk.ViewBlock{
				{
					Kind:    pluginsdk.BlockGrid,
					ID:      "taskbar-grid",
					Columns: 2,
					Children: []pluginsdk.ViewBlock{
						pluginsdk.SliderControl("taskbarWidth",
							tr(lang, "任务栏宽度", "工作列寬度", "Strip Width"),
							"", float64(cfg.TaskbarWidth), 140, 480, 10, " px"),
						pluginsdk.SliderControl("taskbarFontSize",
							tr(lang, "任务栏字号", "工作列字號", "Font Size"),
							"", float64(cfg.TaskbarFontSize), 9, 16, 1, " px"),
						pluginsdk.ControlBlock(pluginsdk.ViewControl{
							ID:          "taskbarOffsetX",
							Kind:        pluginsdk.ControlSlider,
							Title:       tr(lang, "水平偏移（负左正右）", "水平偏移（負左正右）", "Horizontal Offset"),
							Span:        2,
							NumberValue: float64(cfg.TaskbarOffsetX),
							Min:         pluginsdk.Float64(-800),
							Max:         pluginsdk.Float64(800),
							Step:        pluginsdk.Float64(4),
							Unit:        " px",
						}),
					},
				},
			},
		},
	}
}

func buildMoyuSettingsReaderBlocks(cfg Config, books []BookMeta, activeBookID string, lang langCode) []pluginsdk.ViewBlock {
	bookOpts := make([]pluginsdk.ViewControlOption, 0, len(books))
	for _, b := range books {
		pct := 0.0
		if b.TotalChars > 0 {
			pct = float64(b.CurrentOffset) / float64(b.TotalChars) * 100
		}
		bookOpts = append(bookOpts, pluginsdk.ViewControlOption{
			Value: b.ID,
			Label: fmt.Sprintf("%s (%.0f%%)", b.Title, pct),
		})
	}

	readerChildren := make([]pluginsdk.ViewBlock, 0, 4)
	if len(bookOpts) > 0 {
		readerChildren = append(readerChildren, pluginsdk.ControlBlock(pluginsdk.ViewControl{
			ID:        "activeBook",
			Kind:      pluginsdk.ControlSelect,
			Title:     tr(lang, "当前阅读书籍", "目前閱讀書籍", "Active Book"),
			Span:      2,
			TextValue: activeBookID,
			Options:   bookOpts,
		}))
	}
	readerChildren = append(readerChildren,
		pluginsdk.SliderControl("readerCharsPerPage",
			tr(lang, "单页字符数", "單頁字元數", "Chars per Page"),
			"", float64(cfg.ReaderCharsPerPage), 16, 120, 2, ""),
		pluginsdk.SliderControl("readerAutoScrollSec",
			tr(lang, "自动翻页（0=关）", "自動翻頁（0=關）", "Auto-Scroll (0=Off)"),
			"", float64(cfg.ReaderAutoScrollSec), 0, 120, 1, tr(lang, " 秒", " 秒", " s")),
		pluginsdk.ControlBlock(pluginsdk.ViewControl{
			ID:          "readerTextColor",
			Kind:        pluginsdk.ControlColor,
			Title:       tr(lang, "自定义浮窗文字颜色（留空跟随主题）", "自訂浮窗文字顏色（留空跟隨主題）", "Custom Bar Text Color"),
			Span:        2,
			TextValue:   cfg.ReaderTextColor,
			Placeholder: tr(lang, "自动", "自動", "Auto"),
			Swatches:    moyuColorSwatches,
		}),
	)

	return []pluginsdk.ViewBlock{
		{
			Kind: pluginsdk.BlockButtons,
			Buttons: []pluginsdk.ViewButton{
				{
					ID:    "reader-import",
					Title: tr(lang, "导入本地书籍（可多选）", "匯入本機書籍（可多選）", "Import Local Books"),
					Icon:  pluginsdk.IconBook,
				},
				{
					ID:    "open-reader",
					Title: tr(lang, "打开主面板 · 隐蔽阅读", "開啟主面板 · 隱蔽閱讀", "Open Hub · Reader"),
					Tone:  "primary",
				},
				{
					ID:    "open-reader-toc",
					Title: tr(lang, "章节目录与跳转", "章節目錄與跳轉", "Chapters & Jump"),
				},
			},
		},
		{
			Kind:    pluginsdk.BlockGrid,
			ID:      "reader-settings-grid",
			Title:   fmt.Sprintf(tr(lang, "书架与隐蔽阅读（已收录 %d 本）", "書架與隱蔽閱讀（已收錄 %d 本）", "Bookshelf & Reader (%d books)"), len(books)),
			Columns: 2,
			Children: readerChildren,
		},
		{
			Kind:    pluginsdk.BlockGrid,
			ID:      "feeds-settings-grid",
			Title:   tr(lang, "轻热榜与 RSS", "輕熱榜與 RSS", "Light Feeds & RSS"),
			Columns: 2,
			Children: []pluginsdk.ViewBlock{
				pluginsdk.ControlBlock(pluginsdk.ViewControl{
					ID:          "enableNetworkFeeds",
					Kind:        pluginsdk.ControlSwitch,
					Title:       tr(lang, "启用在线轻热榜与 RSS", "啟用線上輕熱榜與 RSS", "Enable Online Feeds & RSS"),
					Description: tr(lang, "关闭后保持 100% 离线", "關閉後保持 100% 離線", "Turn off for 100% offline usage"),
					Span:        2,
					BoolValue:   cfg.EnableNetworkFeeds,
				}),
				pluginsdk.ControlBlock(pluginsdk.ViewControl{
					ID:          "customRssUrls",
					Kind:        pluginsdk.ControlText,
					Title:       tr(lang, "自定义 RSS / Atom 地址", "自訂 RSS / Atom 位址", "Custom RSS / Atom URLs"),
					Span:        2,
					TextValue:   cfg.CustomRssURLs,
					Placeholder: tr(lang, "多个地址用逗号或换行分隔", "多個位址用逗號或換行分隔", "Separate URLs with commas or newlines"),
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
			Title:   tr(lang, "健康与下班提醒（0 表示关闭，老板键期间自动静音）", "健康與下班提醒（0 表示關閉，老闆鍵期間自動靜音）", "Reminders (0 to disable; muted during Boss Key)"),
			Columns: 2,
			Children: []pluginsdk.ViewBlock{
				pluginsdk.SliderControl("waterReminderMin",
					tr(lang, "喝水提醒间隔", "喝水提醒間隔", "Water Reminder"),
					"", float64(cfg.WaterReminderMin), 0, 240, 5, minUnit),
				pluginsdk.SliderControl("standReminderMin",
					tr(lang, "护眼/站立提醒", "護眼/站立提醒", "Eye / Stand Break"),
					"", float64(cfg.StandReminderMin), 0, 240, 5, minUnit),
				pluginsdk.ControlBlock(pluginsdk.ViewControl{
					ID:          "offWorkAlertMin",
					Kind:        pluginsdk.ControlSlider,
					Title:       tr(lang, "下班前提醒", "下班前提醒", "Off-Work Alert"),
					Span:        2,
					NumberValue: float64(cfg.OffWorkAlertMin),
					Min:         pluginsdk.Float64(0),
					Max:         pluginsdk.Float64(60),
					Step:        pluginsdk.Float64(1),
					Unit:        minUnit,
				}),
			},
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
		lang := v.handler.getLang()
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
		case "open-reader":
			if host := v.handler.getHost(); host != nil && host.Supports("view.open", 1) {
				if err := pluginsdk.OpenHostView(ctx, host, viewIDHub, map[string]string{"tab": hubTabReader}, true); err != nil {
					v.handler.notifyHost("error", tr(lang, "无法打开阅读器", "無法開啟閱讀器", "Cannot open reader"), err.Error(), "moyu-reader-open")
				}
			}
			return pluginsdk.ViewEventResult{}, nil
		case "open-reader-toc":
			if host := v.handler.getHost(); host != nil && host.Supports("view.open", 1) {
				if err := pluginsdk.OpenHostView(ctx, host, viewIDHub, map[string]string{"tab": hubTabReader, "toc": "1"}, true); err != nil {
					v.handler.notifyHost("error", tr(lang, "无法打开章节目录", "無法開啟章節目錄", "Cannot open chapters"), err.Error(), "moyu-reader-open")
				}
			}
			return pluginsdk.ViewEventResult{}, nil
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

	if targetID == "activeBook" {
		if err := v.handler.reader.SelectBook(trimmed); err == nil {
			now := time.Now()
			v.handler.refreshDesktopContent(now, v.handler.dashboard.Snapshot(now, cfg, v.handler.getLang()))
			v.pushReaderIfOpen()
		}
		return
	}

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
	case "floatHeight":
		if n, ok := parseInt(28, 600); ok {
			cfg.FloatHeight = n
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
