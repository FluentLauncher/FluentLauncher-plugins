//go:build windows

package main

import (
	"context"
	"encoding/json"
	"fmt"
	"slices"
	"strconv"
	"strings"

	"github.com/FluentLauncher/FluentLauncher-plugins/sdk"
)

const (
	viewIDSettings   = "settings"
	stabFloat        = "float"
	stabTaskbar      = "taskbar"
	stabColorsAlerts = "colors"
	stabHardware     = "hardware"
)

var defaultColorSwatches = []string{
	"#4CC2FF",
	"#3BD671",
	"#FFB020",
	"#2DD4BF",
	"#A78BFA",
	"#FF6B6B",
	"#F5F5F5",
	"#181818",
}

type settingsCopy struct {
	Title             string
	TabFloat          string
	TabTaskbar        string
	TabColors         string
	TabHardware       string
	StatusLive        string
	ResetColors       string
	ResetAll          string

	ShowFloat         string
	ShowFloatDesc     string
	FloatStyle        string
	RefreshMs         string
	FloatMetrics      string
	FloatMetricsDesc  string
	FontScale         string
	FollowTheme       string
	FollowThemeDesc   string
	Opacity           string
	LockPos           string
	ClickThrough      string
	HideFullscreen    string

	ShowTaskbar       string
	ShowTaskbarDesc   string
	TaskbarItems      string
	TaskbarItemsDesc  string
	TaskbarHover      string
	TaskbarHoverDesc  string
	FlyoutGroup       string
	FlyoutItems       string
	FlyoutItemsDesc   string
	FlyoutTempLabel   string
	FlyoutProcsLabel  string
	TaskbarGap        string
	TaskbarFont       string
	TaskbarOrder      string
	OrderUpTop        string
	OrderDownTop      string
	TaskbarOffset     string
	TaskbarOffsetDesc string

	ColorsGroup       string
	ColorNetDown      string
	ColorNetUp        string
	ColorCPU          string
	ColorMem          string
	ColorGPU          string
	ColorTBText       string
	ColorPlaceholder  string
	ThresholdsGroup   string
	WarnThreshold     string
	WarnThresholdDesc string
	AlertEnabled      string
	AlertDetails      string
	CPUAlert          string
	MemAlert          string
	TempAlert         string

	NetGroup          string
	NetAdapter        string
	NetAdapterAuto    string
	NetUnit           string
	UnitAuto          string
	DriverGroup       string
}

func getSettingsCopy(lang langCode) settingsCopy {
	switch lang {
	case langEn:
		return settingsCopy{
			Title:             "Monitor Settings",
			TabFloat:          "Floating",
			TabTaskbar:        "Taskbar",
			TabColors:         "Colors & Alerts",
			TabHardware:       "Network & Sensors",
			StatusLive:        "Changes apply immediately",
			ResetColors:       "Reset Colors",
			ResetAll:          "Reset All Defaults",

			ShowFloat:         "Show Floating Widget",
			ShowFloatDesc:     "Translucent overlay synced with launcher material",
			FloatStyle:        "Widget Style",
			RefreshMs:         "Refresh Interval",
			FloatMetrics:      "Visible Metrics",
			FloatMetricsDesc:  "Click chips to toggle items on the floating widget",
			FontScale:         "Widget Scale",
			FollowTheme:       "Follow Launcher Theme & Material",
			FollowThemeDesc:   "Sync Acrylic blur, gradient, and opacity from host",
			Opacity:           "Custom Background Opacity",
			LockPos:           "Lock Position",
			ClickThrough:      "Click-Through Mode",
			HideFullscreen:    "Auto-Hide in Fullscreen",

			ShowTaskbar:       "Embed in Windows 11 Taskbar",
			ShowTaskbarDesc:   "Native child window anchored in the taskbar without flicker",
			TaskbarItems:      "Taskbar Items",
			TaskbarItemsDesc:  "Uncheck CPU & RAM to keep a minimal net-speed-only bar",
			TaskbarHover:      "Hover Detail Popup",
			TaskbarHoverDesc:  "Show detailed hardware flyout on taskbar hover; turn off to disable",
			FlyoutGroup:       "Hover Detail Flyout",
			FlyoutItems:       "Flyout Visible Items",
			FlyoutItemsDesc:   "Click chips to choose which sections appear in the hover popup",
			FlyoutTempLabel:   "Temp & Info",
			FlyoutProcsLabel:  "Top Processes",
			TaskbarGap:        "Column Gap",
			TaskbarFont:       "Taskbar Font Size",
			TaskbarOrder:      "Net Speed Row Order",
			OrderUpTop:        "Upload on Top",
			OrderDownTop:      "Download on Top",
			TaskbarOffset:     "Horizontal Offset",
			TaskbarOffsetDesc: "Fine-tune horizontal placement (negative = left, positive = right)",

			ColorsGroup:       "Custom Hex Colors (leave blank for auto/theme)",
			ColorNetDown:      "Download Speed",
			ColorNetUp:        "Upload Speed",
			ColorCPU:          "CPU Accent",
			ColorMem:          "RAM Accent",
			ColorGPU:          "GPU Accent",
			ColorTBText:       "Taskbar Text",
			ColorPlaceholder:  "Auto",
			ThresholdsGroup:   "Traffic-Light Thresholds & Alerts",
			WarnThreshold:     "Yellow Warning Threshold",
			WarnThresholdDesc: "Bars turn amber above this percentage",
			AlertEnabled:      "High-Load Notifications",
			AlertDetails:      "Red / Alert Thresholds",
			CPUAlert:          "CPU Red / Alert",
			MemAlert:          "RAM Red / Alert",
			TempAlert:         "Temperature Alert",

			NetGroup:          "Network Adapter & Units",
			NetAdapter:        "Network Adapter",
			NetAdapterAuto:    "Auto (All Active Physical NICs)",
			NetUnit:           "Speed Unit",
			UnitAuto:          "Auto (B/KB/MB/s)",
			DriverGroup:       "CPU Temperature Driver (PawnIO)",
		}

	case langZhHant:
		return settingsCopy{
			Title:             "桌面監控設定",
			TabFloat:          "懸浮窗",
			TabTaskbar:        "工作列",
			TabColors:         "配色與告警",
			TabHardware:       "網路與感測器",
			StatusLive:        "所有修改即時生效",
			ResetColors:       "恢復預設配色",
			ResetAll:          "恢復全部預設",

			ShowFloat:         "顯示桌面懸浮窗",
			ShowFloatDesc:     "跟隨啟動器材質與透明度的懸浮小窗",
			FloatStyle:        "顯示風格",
			RefreshMs:         "重新整理間隔",
			FloatMetrics:      "顯示指標",
			FloatMetricsDesc:  "點擊標籤快速開關懸浮窗顯示的項目",
			FontScale:         "整體縮放比例",
			FollowTheme:       "材質跟隨啟動器主題",
			FollowThemeDesc:   "同步亞克力模糊、漸層與透明度",
			Opacity:           "獨立背景不透明度",
			LockPos:           "鎖定懸浮窗位置",
			ClickThrough:      "滑鼠穿透模式",
			HideFullscreen:    "全螢幕自動隱藏",

			ShowTaskbar:       "內嵌到 Win11 工作列",
			ShowTaskbarDesc:   "原生工作列子視窗嵌入，不隨視窗切換閃爍",
			TaskbarItems:      "工作列顯示項目",
			TaskbarItemsDesc:  "取消 CPU 與記憶體即可變為「僅顯示網速」極簡模式",
			TaskbarHover:      "懸停彈出詳細浮窗",
			TaskbarHoverDesc:  "滑鼠移到工作列監控時展開硬體詳情，關閉後不再彈出",
			FlyoutGroup:       "工作列懸停詳細浮窗",
			FlyoutItems:       "浮窗顯示項目",
			FlyoutItemsDesc:   "點擊標籤獨立開關懸停浮窗中的各項內容（如電池、磁碟、處理程序）",
			FlyoutTempLabel:   "溫度與硬體資訊",
			FlyoutProcsLabel:  "高佔用處理程序",
			TaskbarGap:        "列間距",
			TaskbarFont:       "工作列字號",
			TaskbarOrder:      "網速上下行順序",
			OrderUpTop:        "上傳在上",
			OrderDownTop:      "下載在上",
			TaskbarOffset:     "水平偏移微調",
			TaskbarOffsetDesc: "負值向左、正值向右，拖動即可即時觀察位置",

			ColorsGroup:       "自訂配色（點選色塊或輸入 #RRGGBB，留空自動適配）",
			ColorNetDown:      "下載網速",
			ColorNetUp:        "上傳網速",
			ColorCPU:          "CPU 常規色",
			ColorMem:          "記憶體常規色",
			ColorGPU:          "GPU 常規色",
			ColorTBText:       "工作列文字",
			ColorPlaceholder:  "自動",
			ThresholdsGroup:   "三色閾值與高負載通知",
			WarnThreshold:     "進度條變黃預警閾值",
			WarnThresholdDesc: "超過此百分比進度條轉為黃色",
			AlertEnabled:      "開啟高負載系統通知",
			AlertDetails:      "變紅與通知閾值",
			CPUAlert:          "CPU 變紅/告警",
			MemAlert:          "記憶體變紅/告警",
			TempAlert:         "溫度告警",

			NetGroup:          "網路介面卡與單位",
			NetAdapter:        "監聽網卡",
			NetAdapterAuto:    "自動（合計所有實體活躍網卡）",
			NetUnit:           "網速單位",
			UnitAuto:          "自動（B/KB/MB/s）",
			DriverGroup:       "CPU 溫度驅動（PawnIO）",
		}

	default: // langZhHans
		return settingsCopy{
			Title:             "桌面监控设置",
			TabFloat:          "悬浮窗",
			TabTaskbar:        "任务栏",
			TabColors:         "配色与告警",
			TabHardware:       "网络与传感器",
			StatusLive:        "所有修改实时生效",
			ResetColors:       "恢复默认配色",
			ResetAll:          "恢复全部默认",

			ShowFloat:         "显示桌面悬浮窗",
			ShowFloatDesc:     "跟随启动器亚克力/渐变材质的透明悬浮小窗",
			FloatStyle:        "显示风格",
			RefreshMs:         "刷新间隔",
			FloatMetrics:      "显示指标",
			FloatMetricsDesc:  "点击标签一键开关悬浮窗展示的硬件项",
			FontScale:         "整体缩放比例",
			FollowTheme:       "材质跟随启动器主题",
			FollowThemeDesc:   "同步启动器的亚克力模糊、渐变与透明度",
			Opacity:           "独立背景不透明度",
			LockPos:           "锁定悬浮窗位置",
			ClickThrough:      "鼠标穿透模式",
			HideFullscreen:    "全屏应用时自动隐藏",

			ShowTaskbar:       "内嵌到 Win11 任务栏",
			ShowTaskbarDesc:   "原生任务栏子窗嵌入，窗口切换与状态刷新零闪烁",
			TaskbarItems:      "任务栏显示项",
			TaskbarItemsDesc:  "取消勾选 CPU 与内存即可实现「仅显示网速」极简条",
			TaskbarHover:      "悬停弹出详细硬件浮窗",
			TaskbarHoverDesc:  "鼠标移至任务栏监控上时自动展开详情，关闭后不再弹出",
			FlyoutGroup:       "任务栏悬停详细浮窗",
			FlyoutItems:       "浮窗显示项",
			FlyoutItemsDesc:   "点击标签独立开关浮窗中的各项内容（如电池、磁盘、高占用进程）",
			FlyoutTempLabel:   "温度与硬件信息",
			FlyoutProcsLabel:  "高占用进程",
			TaskbarGap:        "列间距",
			TaskbarFont:       "任务栏字号",
			TaskbarOrder:      "网速上下行顺序",
			OrderUpTop:        "上传在上",
			OrderDownTop:      "下载在上",
			TaskbarOffset:     "水平偏移微调",
			TaskbarOffsetDesc: "负值向左、正值向右，拖动滑块任务栏实时移动",

			ColorsGroup:       "自定义配色（点选色块或输入 #RRGGBB，留空自动适配浅/深色）",
			ColorNetDown:      "下载网速",
			ColorNetUp:        "上传网速",
			ColorCPU:          "CPU 常规色",
			ColorMem:          "内存常规色",
			ColorGPU:          "GPU 常规色",
			ColorTBText:       "任务栏文字",
			ColorPlaceholder:  "自动",
			ThresholdsGroup:   "三色阈值与系统通知",
			WarnThreshold:     "进度条变黄预警阈值",
			WarnThresholdDesc: "CPU / 内存 / GPU 超过该比例时进度条变为黄色",
			AlertEnabled:      "开启高负载系统通知",
			AlertDetails:      "变红与告警阈值",
			CPUAlert:          "CPU 变红/告警",
			MemAlert:          "内存变红/告警",
			TempAlert:         "温度告警",

			NetGroup:          "网卡与单位",
			NetAdapter:        "监听网卡",
			NetAdapterAuto:    "自动（合计所有活跃物理网卡）",
			NetUnit:           "网速单位",
			UnitAuto:          "自动（B/KB/MB/s）",
			DriverGroup:       "CPU 温度驱动（PawnIO）",
		}
	}
}

func (v *viewManager) buildSettingsModel(sess *viewSession, cfg Config, snap Snapshot) pluginsdk.ViewModel {
	lang := v.handler.getLang()
	str := getStrings(lang)
	sc := getSettingsCopy(lang)

	tab := sess.activeTab
	if tab != stabFloat && tab != stabTaskbar && tab != stabColorsAlerts && tab != stabHardware {
		tab = stabFloat
	}

	vm := pluginsdk.ViewModel{
		ViewID:     viewIDSettings,
		Title:      sc.Title,
		Layout:     pluginsdk.ViewLayoutCard,
		Detachable: true,
		StatusText: sc.StatusLive,
		Tabs: []pluginsdk.ViewTab{
			{ID: stabFloat, Title: sc.TabFloat},
			{ID: stabTaskbar, Title: sc.TabTaskbar},
			{ID: stabColorsAlerts, Title: sc.TabColors},
			{ID: stabHardware, Title: sc.TabHardware},
		},
		ActiveTab: tab,
		FooterActions: []pluginsdk.ViewButton{
			{ID: "reset-all", Title: sc.ResetAll, Tone: "subtle"},
		},
	}

	switch tab {
	case stabTaskbar:
		vm.Blocks = buildSettingsTaskbarBlocks(cfg, sc, str)
	case stabColorsAlerts:
		vm.Blocks = buildSettingsColorBlocks(cfg, sc)
	case stabHardware:
		vm.Blocks = buildSettingsHardwareBlocks(cfg, snap, sc, str)
	default:
		vm.Blocks = buildSettingsFloatBlocks(cfg, sc, str, lang)
	}
	return vm
}

func buildSettingsFloatBlocks(cfg Config, sc settingsCopy, str uiStrings, lang langCode) []pluginsdk.ViewBlock {
	top := pluginsdk.ViewBlock{
		Kind: pluginsdk.BlockControl,
		Control: &pluginsdk.ViewControl{
			ID: "showFloat", Kind: pluginsdk.ControlSwitch,
			Title: sc.ShowFloat, Description: sc.ShowFloatDesc,
			BoolValue: cfg.ShowFloat,
		},
	}
	if !cfg.ShowFloat {
		return []pluginsdk.ViewBlock{top}
	}

	var selectedMetrics []string
	if cfg.ShowCPU {
		selectedMetrics = append(selectedMetrics, "cpu")
	}
	if cfg.ShowMem {
		selectedMetrics = append(selectedMetrics, "mem")
	}
	if cfg.ShowGPU {
		selectedMetrics = append(selectedMetrics, "gpu")
	}
	if cfg.ShowNet {
		selectedMetrics = append(selectedMetrics, "net")
	}
	if cfg.ShowDisk {
		selectedMetrics = append(selectedMetrics, "disk")
	}
	if cfg.ShowTemp {
		selectedMetrics = append(selectedMetrics, "temp")
	}
	if cfg.ShowBattery {
		selectedMetrics = append(selectedMetrics, "battery")
	}

	gridItems := []pluginsdk.ViewBlock{
		{
			Kind: pluginsdk.BlockControl,
			Control: &pluginsdk.ViewControl{
				ID: "floatStyle", Kind: pluginsdk.ControlSelect,
				Title: sc.FloatStyle, TextValue: cfg.FloatStyle,
				Options: []pluginsdk.ViewControlOption{
					{Value: StyleCard, Label: StyleLabelLang(StyleCard, lang)},
					{Value: StyleCompact, Label: StyleLabelLang(StyleCompact, lang)},
					{Value: StyleGraph, Label: StyleLabelLang(StyleGraph, lang)},
				},
			},
		},
		{
			Kind: pluginsdk.BlockControl,
			Control: &pluginsdk.ViewControl{
				ID: "refreshMs", Kind: pluginsdk.ControlSelect,
				Title: sc.RefreshMs, TextValue: strconv.Itoa(cfg.RefreshMs),
				Options: []pluginsdk.ViewControlOption{
					{Value: "500", Label: "500 ms"},
					{Value: "1000", Label: "1000 ms"},
					{Value: "2000", Label: "2000 ms"},
				},
			},
		},
		{
			Kind: pluginsdk.BlockControl,
			Control: &pluginsdk.ViewControl{
				ID: "floatMetrics", Kind: pluginsdk.ControlChips,
				Title: sc.FloatMetrics, Description: sc.FloatMetricsDesc,
				Span: 2, Selected: selectedMetrics,
				Options: []pluginsdk.ViewControlOption{
					{Value: "cpu", Label: str.CPU},
					{Value: "mem", Label: str.Mem},
					{Value: "gpu", Label: str.GPU},
					{Value: "net", Label: str.Net},
					{Value: "disk", Label: str.Disk},
					{Value: "temp", Label: "°C"},
					{Value: "battery", Label: str.Battery},
				},
			},
		},
		{
			Kind: pluginsdk.BlockControl,
			Control: &pluginsdk.ViewControl{
				ID: "floatFontScale", Kind: pluginsdk.ControlSlider,
				Title: sc.FontScale, NumberValue: cfg.FloatFontScale,
				Min: pluginsdk.Float64(0.8), Max: pluginsdk.Float64(1.4), Step: pluginsdk.Float64(0.05), Unit: "×",
			},
		},
		{
			Kind: pluginsdk.BlockControl,
			Control: &pluginsdk.ViewControl{
				ID: "followHostTheme", Kind: pluginsdk.ControlSwitch,
				Title: sc.FollowTheme, Description: sc.FollowThemeDesc,
				BoolValue: cfg.FollowHostTheme,
			},
		},
	}

	if !cfg.FollowHostTheme {
		gridItems = append(gridItems, pluginsdk.ViewBlock{
			Kind: pluginsdk.BlockControl,
			Control: &pluginsdk.ViewControl{
				ID: "opacity", Kind: pluginsdk.ControlSlider,
				Title: sc.Opacity, Span: 2, NumberValue: cfg.Opacity,
				Min: pluginsdk.Float64(0.15), Max: pluginsdk.Float64(1.0), Step: pluginsdk.Float64(0.05),
			},
		})
	}

	gridItems = append(gridItems,
		pluginsdk.ViewBlock{
			Kind: pluginsdk.BlockControl,
			Control: &pluginsdk.ViewControl{
				ID: "lockPosition", Kind: pluginsdk.ControlSwitch,
				Title: sc.LockPos, BoolValue: cfg.LockPosition,
			},
		},
		pluginsdk.ViewBlock{
			Kind: pluginsdk.BlockControl,
			Control: &pluginsdk.ViewControl{
				ID: "clickThrough", Kind: pluginsdk.ControlSwitch,
				Title: sc.ClickThrough, BoolValue: cfg.ClickThrough,
			},
		},
		pluginsdk.ViewBlock{
			Kind: pluginsdk.BlockControl,
			Control: &pluginsdk.ViewControl{
				ID: "hideOnFullscreen", Kind: pluginsdk.ControlSwitch,
				Title: sc.HideFullscreen, Span: 2, BoolValue: cfg.HideOnFullscreen,
			},
		},
	)

	return []pluginsdk.ViewBlock{
		top,
		{Kind: pluginsdk.BlockGrid, ID: "float-grid", Columns: 2, Children: gridItems},
	}
}

func buildSettingsTaskbarBlocks(cfg Config, sc settingsCopy, str uiStrings) []pluginsdk.ViewBlock {
	top := pluginsdk.ViewBlock{
		Kind: pluginsdk.BlockControl,
		Control: &pluginsdk.ViewControl{
			ID: "showTaskbar", Kind: pluginsdk.ControlSwitch,
			Title: sc.ShowTaskbar, Description: sc.ShowTaskbarDesc,
			BoolValue: cfg.ShowTaskbar,
		},
	}
	if !cfg.ShowTaskbar {
		return []pluginsdk.ViewBlock{top}
	}

	var tbSelected []string
	if cfg.TaskbarShowCPU {
		tbSelected = append(tbSelected, "cpu")
	}
	if cfg.TaskbarShowMem {
		tbSelected = append(tbSelected, "mem")
	}
	if cfg.TaskbarShowGPU {
		tbSelected = append(tbSelected, "gpu")
	}
	if cfg.TaskbarShowNet {
		tbSelected = append(tbSelected, "net")
	}
	if cfg.TaskbarShowTemp {
		tbSelected = append(tbSelected, "temp")
	}

	gridItems := []pluginsdk.ViewBlock{
		{
			Kind: pluginsdk.BlockControl,
			Control: &pluginsdk.ViewControl{
				ID: "taskbarItems", Kind: pluginsdk.ControlChips,
				Title: sc.TaskbarItems, Description: sc.TaskbarItemsDesc,
				Span: 2, Selected: tbSelected,
				Options: []pluginsdk.ViewControlOption{
					{Value: "cpu", Label: str.CPU},
					{Value: "mem", Label: str.Mem},
					{Value: "gpu", Label: str.GPU},
					{Value: "net", Label: str.Net},
					{Value: "temp", Label: "°C"},
				},
			},
		},
		{
			Kind: pluginsdk.BlockControl,
			Control: &pluginsdk.ViewControl{
				ID: "taskbarNetOrder", Kind: pluginsdk.ControlSelect,
				Title: sc.TaskbarOrder, TextValue: cfg.TaskbarNetOrder,
				Options: []pluginsdk.ViewControlOption{
					{Value: NetOrderUpTop, Label: sc.OrderUpTop},
					{Value: NetOrderDownTop, Label: sc.OrderDownTop},
				},
			},
		},
		{
			Kind: pluginsdk.BlockControl,
			Control: &pluginsdk.ViewControl{
				ID: "taskbarItemGap", Kind: pluginsdk.ControlSlider,
				Title: sc.TaskbarGap, NumberValue: float64(cfg.TaskbarItemGap),
				Min: pluginsdk.Float64(2), Max: pluginsdk.Float64(40), Step: pluginsdk.Float64(1), Unit: "px",
			},
		},
		{
			Kind: pluginsdk.BlockControl,
			Control: &pluginsdk.ViewControl{
				ID: "taskbarFontSize", Kind: pluginsdk.ControlSlider,
				Title: sc.TaskbarFont, NumberValue: float64(cfg.TaskbarFontSize),
				Min: pluginsdk.Float64(9), Max: pluginsdk.Float64(16), Step: pluginsdk.Float64(1), Unit: "px",
			},
		},
		{
			Kind: pluginsdk.BlockControl,
			Control: &pluginsdk.ViewControl{
				ID: "taskbarOffsetX", Kind: pluginsdk.ControlSlider,
				Title: sc.TaskbarOffset, Description: sc.TaskbarOffsetDesc,
				Span: 2, NumberValue: float64(cfg.TaskbarOffsetX),
				Min: pluginsdk.Float64(-800), Max: pluginsdk.Float64(800), Step: pluginsdk.Float64(4), Unit: "px",
			},
		},
	}

	flyoutItems := []pluginsdk.ViewBlock{
		{
			Kind: pluginsdk.BlockControl,
			Control: &pluginsdk.ViewControl{
				ID: "taskbarHoverFlyout", Kind: pluginsdk.ControlSwitch,
				Title: sc.TaskbarHover, Description: sc.TaskbarHoverDesc,
				Span: 2, BoolValue: cfg.TaskbarHoverFlyout,
			},
		},
	}
	if cfg.TaskbarHoverFlyout {
		var flySelected []string
		if cfg.FlyoutShowCPU {
			flySelected = append(flySelected, "cpu")
		}
		if cfg.FlyoutShowMem {
			flySelected = append(flySelected, "mem")
		}
		if cfg.FlyoutShowGPU {
			flySelected = append(flySelected, "gpu")
		}
		if cfg.FlyoutShowDisk {
			flySelected = append(flySelected, "disk")
		}
		if cfg.FlyoutShowBattery {
			flySelected = append(flySelected, "battery")
		}
		if cfg.FlyoutShowNet {
			flySelected = append(flySelected, "net")
		}
		if cfg.FlyoutShowTemp {
			flySelected = append(flySelected, "temp")
		}
		if cfg.FlyoutShowProcs {
			flySelected = append(flySelected, "procs")
		}
		flyoutItems = append(flyoutItems, pluginsdk.ViewBlock{
			Kind: pluginsdk.BlockControl,
			Control: &pluginsdk.ViewControl{
				ID: "flyoutItems", Kind: pluginsdk.ControlChips,
				Title: sc.FlyoutItems, Description: sc.FlyoutItemsDesc,
				Span: 2, Selected: flySelected,
				Options: []pluginsdk.ViewControlOption{
					{Value: "cpu", Label: str.CPU},
					{Value: "mem", Label: str.Mem},
					{Value: "gpu", Label: str.GPU},
					{Value: "disk", Label: str.Disk},
					{Value: "battery", Label: str.Battery},
					{Value: "net", Label: str.Net},
					{Value: "temp", Label: sc.FlyoutTempLabel},
					{Value: "procs", Label: sc.FlyoutProcsLabel},
				},
			},
		})
	}

	return []pluginsdk.ViewBlock{
		top,
		{Kind: pluginsdk.BlockGrid, ID: "taskbar-grid", Columns: 2, Children: gridItems},
		{Kind: pluginsdk.BlockGrid, ID: "flyout-grid", Title: sc.FlyoutGroup, Columns: 2, Children: flyoutItems},
	}
}

func buildSettingsColorBlocks(cfg Config, sc settingsCopy) []pluginsdk.ViewBlock {
	colorCtrl := func(id, title, val string) pluginsdk.ViewBlock {
		return pluginsdk.ViewBlock{
			Kind: pluginsdk.BlockControl,
			Control: &pluginsdk.ViewControl{
				ID: id, Kind: pluginsdk.ControlColor,
				Title: title, TextValue: val,
				Placeholder: sc.ColorPlaceholder,
				Swatches:    defaultColorSwatches,
			},
		}
	}

	return []pluginsdk.ViewBlock{
		{
			Kind:    pluginsdk.BlockGrid,
			ID:      "color-grid",
			Title:   sc.ColorsGroup,
			Columns: 3,
			Children: []pluginsdk.ViewBlock{
				colorCtrl("colorNetDown", sc.ColorNetDown, cfg.ColorNetDown),
				colorCtrl("colorNetUp", sc.ColorNetUp, cfg.ColorNetUp),
				colorCtrl("colorCPU", sc.ColorCPU, cfg.ColorCPU),
				colorCtrl("colorMem", sc.ColorMem, cfg.ColorMem),
				colorCtrl("colorGPU", sc.ColorGPU, cfg.ColorGPU),
				colorCtrl("colorTaskbarText", sc.ColorTBText, cfg.ColorTaskbarText),
			},
		},
		{
			Kind: pluginsdk.BlockButtons,
			Buttons: []pluginsdk.ViewButton{
				{ID: "reset-colors", Title: sc.ResetColors},
			},
		},
		{
			Kind:    pluginsdk.BlockGrid,
			ID:      "thresh-grid",
			Title:   sc.ThresholdsGroup,
			Columns: 2,
			Children: []pluginsdk.ViewBlock{
				{
					Kind: pluginsdk.BlockControl,
					Control: &pluginsdk.ViewControl{
						ID: "warnThreshold", Kind: pluginsdk.ControlSlider,
						Title: sc.WarnThreshold, Description: sc.WarnThresholdDesc,
						NumberValue: cfg.WarnThreshold,
						Min: pluginsdk.Float64(40), Max: pluginsdk.Float64(95), Step: pluginsdk.Float64(5), Unit: "%",
					},
				},
				{
					Kind: pluginsdk.BlockControl,
					Control: &pluginsdk.ViewControl{
						ID: "alertEnabled", Kind: pluginsdk.ControlSwitch,
						Title: sc.AlertEnabled, BoolValue: cfg.AlertEnabled,
					},
				},
			},
		},
		{
			Kind:      pluginsdk.BlockCollapsible,
			ID:        "alert-thresholds",
			Title:     sc.AlertDetails,
			Collapsed: !cfg.AlertEnabled,
			Children: []pluginsdk.ViewBlock{
				{
					Kind:    pluginsdk.BlockGrid,
					ID:      "alert-grid",
					Columns: 3,
					Children: []pluginsdk.ViewBlock{
						{
							Kind: pluginsdk.BlockControl,
							Control: &pluginsdk.ViewControl{
								ID: "cpuAlertThreshold", Kind: pluginsdk.ControlSlider,
								Title: sc.CPUAlert, NumberValue: cfg.CPUAlertThreshold,
								Min: pluginsdk.Float64(50), Max: pluginsdk.Float64(100), Step: pluginsdk.Float64(5), Unit: "%",
							},
						},
						{
							Kind: pluginsdk.BlockControl,
							Control: &pluginsdk.ViewControl{
								ID: "memAlertThreshold", Kind: pluginsdk.ControlSlider,
								Title: sc.MemAlert, NumberValue: cfg.MemAlertThreshold,
								Min: pluginsdk.Float64(50), Max: pluginsdk.Float64(100), Step: pluginsdk.Float64(5), Unit: "%",
							},
						},
						{
							Kind: pluginsdk.BlockControl,
							Control: &pluginsdk.ViewControl{
								ID: "tempAlertThreshold", Kind: pluginsdk.ControlSlider,
								Title: sc.TempAlert, NumberValue: cfg.TempAlertThreshold,
								Min: pluginsdk.Float64(50), Max: pluginsdk.Float64(105), Step: pluginsdk.Float64(5), Unit: "°C",
							},
						},
					},
				},
			},
		},
	}
}

func buildSettingsHardwareBlocks(cfg Config, snap Snapshot, sc settingsCopy, str uiStrings) []pluginsdk.ViewBlock {
	nicOpts := []pluginsdk.ViewControlOption{{Value: "", Label: sc.NetAdapterAuto}}
	seen := map[string]bool{"": true}
	for _, a := range snap.Net.Adapters {
		if a.Name != "" && !seen[a.Name] {
			seen[a.Name] = true
			lbl := a.Name
			if a.Description != "" && a.Description != a.Name {
				lbl = fmt.Sprintf("%s (%s)", a.Name, a.Description)
			}
			nicOpts = append(nicOpts, pluginsdk.ViewControlOption{Value: a.Name, Label: lbl})
		}
	}
	if cfg.NetAdapter != "" && !seen[cfg.NetAdapter] {
		nicOpts = append(nicOpts, pluginsdk.ViewControlOption{Value: cfg.NetAdapter, Label: cfg.NetAdapter})
	}

	blocks := []pluginsdk.ViewBlock{
		{
			Kind:    pluginsdk.BlockGrid,
			ID:      "net-grid",
			Title:   sc.NetGroup,
			Columns: 2,
			Children: []pluginsdk.ViewBlock{
				{
					Kind: pluginsdk.BlockControl,
					Control: &pluginsdk.ViewControl{
						ID: "netAdapter", Kind: pluginsdk.ControlSelect,
						Title: sc.NetAdapter, TextValue: cfg.NetAdapter,
						Options: nicOpts,
					},
				},
				{
					Kind: pluginsdk.BlockControl,
					Control: &pluginsdk.ViewControl{
						ID: "netUnit", Kind: pluginsdk.ControlSelect,
						Title: sc.NetUnit, TextValue: cfg.NetUnit,
						Options: []pluginsdk.ViewControlOption{
							{Value: NetUnitAuto, Label: sc.UnitAuto},
							{Value: NetUnitKBps, Label: "KB/s"},
							{Value: NetUnitMbps, Label: "Mbps"},
						},
					},
				},
			},
		},
	}

	blocks = append(blocks, buildSensorBlocks(snap, str)...)
	return blocks
}

func (v *viewManager) handleSettingsChange(ctx context.Context, targetID, value string) {
	cfg := v.handler.getConfig()
	updates := map[string]any{}

	parseBool := func() (bool, bool) {
		b, err := strconv.ParseBool(strings.TrimSpace(value))
		return b, err == nil
	}
	parseFloat := func(minV, maxV float64) (float64, bool) {
		f, err := strconv.ParseFloat(strings.TrimSpace(value), 64)
		if err != nil {
			return 0, false
		}
		return clampFloat(f, minV, maxV), true
	}

	switch targetID {
	case "showFloat":
		if b, ok := parseBool(); ok {
			cfg.ShowFloat = b
			updates["showFloat"] = b
		}
	case "showTaskbar":
		if b, ok := parseBool(); ok {
			cfg.ShowTaskbar = b
			updates["showTaskbar"] = b
		}
	case "floatStyle":
		if value == StyleCard || value == StyleCompact || value == StyleGraph {
			cfg.FloatStyle = value
			updates["floatStyle"] = value
		}
	case "refreshMs":
		if n, err := strconv.Atoi(value); err == nil && (n == 500 || n == 1000 || n == 2000) {
			cfg.RefreshMs = n
			updates["refreshMs"] = value
		}
	case "floatMetrics":
		var sel []string
		if json.Unmarshal([]byte(value), &sel) == nil {
			cfg.ShowCPU = slices.Contains(sel, "cpu")
			cfg.ShowMem = slices.Contains(sel, "mem")
			cfg.ShowGPU = slices.Contains(sel, "gpu")
			cfg.ShowNet = slices.Contains(sel, "net")
			cfg.ShowDisk = slices.Contains(sel, "disk")
			cfg.ShowTemp = slices.Contains(sel, "temp")
			cfg.ShowBattery = slices.Contains(sel, "battery")
			updates["showCPU"] = cfg.ShowCPU
			updates["showMem"] = cfg.ShowMem
			updates["showGPU"] = cfg.ShowGPU
			updates["showNet"] = cfg.ShowNet
			updates["showDisk"] = cfg.ShowDisk
			updates["showTemp"] = cfg.ShowTemp
			updates["showBattery"] = cfg.ShowBattery
		}
	case "taskbarItems":
		var sel []string
		if json.Unmarshal([]byte(value), &sel) == nil {
			cfg.TaskbarShowCPU = slices.Contains(sel, "cpu")
			cfg.TaskbarShowMem = slices.Contains(sel, "mem")
			cfg.TaskbarShowGPU = slices.Contains(sel, "gpu")
			cfg.TaskbarShowNet = slices.Contains(sel, "net")
			cfg.TaskbarShowTemp = slices.Contains(sel, "temp")
			updates["taskbarShowCPU"] = cfg.TaskbarShowCPU
			updates["taskbarShowMem"] = cfg.TaskbarShowMem
			updates["taskbarShowGPU"] = cfg.TaskbarShowGPU
			updates["taskbarShowNet"] = cfg.TaskbarShowNet
			updates["taskbarShowTemp"] = cfg.TaskbarShowTemp
		}
	case "flyoutItems":
		var sel []string
		if json.Unmarshal([]byte(value), &sel) == nil {
			cfg.FlyoutShowCPU = slices.Contains(sel, "cpu")
			cfg.FlyoutShowMem = slices.Contains(sel, "mem")
			cfg.FlyoutShowGPU = slices.Contains(sel, "gpu")
			cfg.FlyoutShowDisk = slices.Contains(sel, "disk")
			cfg.FlyoutShowBattery = slices.Contains(sel, "battery")
			cfg.FlyoutShowNet = slices.Contains(sel, "net")
			cfg.FlyoutShowTemp = slices.Contains(sel, "temp")
			cfg.FlyoutShowProcs = slices.Contains(sel, "procs")
			updates["flyoutShowCPU"] = cfg.FlyoutShowCPU
			updates["flyoutShowMem"] = cfg.FlyoutShowMem
			updates["flyoutShowGPU"] = cfg.FlyoutShowGPU
			updates["flyoutShowDisk"] = cfg.FlyoutShowDisk
			updates["flyoutShowBattery"] = cfg.FlyoutShowBattery
			updates["flyoutShowNet"] = cfg.FlyoutShowNet
			updates["flyoutShowTemp"] = cfg.FlyoutShowTemp
			updates["flyoutShowProcs"] = cfg.FlyoutShowProcs
		}
	case "floatFontScale":
		if f, ok := parseFloat(0.8, 1.4); ok {
			cfg.FloatFontScale = f
			updates["floatFontScale"] = f
		}
	case "followHostTheme":
		if b, ok := parseBool(); ok {
			cfg.FollowHostTheme = b
			updates["followHostTheme"] = b
		}
	case "opacity":
		if f, ok := parseFloat(0.15, 1.0); ok {
			cfg.Opacity = f
			updates["opacity"] = f
		}
	case "lockPosition":
		if b, ok := parseBool(); ok {
			cfg.LockPosition = b
			updates["lockPosition"] = b
		}
	case "clickThrough":
		if b, ok := parseBool(); ok {
			cfg.ClickThrough = b
			updates["clickThrough"] = b
		}
	case "hideOnFullscreen":
		if b, ok := parseBool(); ok {
			cfg.HideOnFullscreen = b
			updates["hideOnFullscreen"] = b
		}
	case "taskbarHoverFlyout":
		if b, ok := parseBool(); ok {
			cfg.TaskbarHoverFlyout = b
			updates["taskbarHoverFlyout"] = b
		}
	case "taskbarNetOrder":
		if value == NetOrderUpTop || value == NetOrderDownTop {
			cfg.TaskbarNetOrder = value
			updates["taskbarNetOrder"] = value
		}
	case "taskbarItemGap":
		if f, ok := parseFloat(2, 40); ok {
			cfg.TaskbarItemGap = int(f + 0.5)
			updates["taskbarItemGap"] = cfg.TaskbarItemGap
		}
	case "taskbarFontSize":
		if f, ok := parseFloat(9, 16); ok {
			cfg.TaskbarFontSize = int(f + 0.5)
			updates["taskbarFontSize"] = cfg.TaskbarFontSize
		}
	case "taskbarOffsetX":
		if f, ok := parseFloat(-800, 800); ok {
			cfg.TaskbarOffsetX = int(f)
			updates["taskbarOffsetX"] = cfg.TaskbarOffsetX
		}
	case "colorNetDown", "colorNetUp", "colorCPU", "colorMem", "colorGPU", "colorTaskbarText":
		clean := strings.TrimSpace(value)
		if clean != "" {
			if _, ok := ParseHexColor(clean); !ok {
				return
			}
		}
		switch targetID {
		case "colorNetDown":
			cfg.ColorNetDown = clean
		case "colorNetUp":
			cfg.ColorNetUp = clean
		case "colorCPU":
			cfg.ColorCPU = clean
		case "colorMem":
			cfg.ColorMem = clean
		case "colorGPU":
			cfg.ColorGPU = clean
		case "colorTaskbarText":
			cfg.ColorTaskbarText = clean
		}
		updates[targetID] = clean
	case "warnThreshold":
		if f, ok := parseFloat(40, 95); ok {
			cfg.WarnThreshold = f
			updates["warnThreshold"] = f
		}
	case "alertEnabled":
		if b, ok := parseBool(); ok {
			cfg.AlertEnabled = b
			updates["alertEnabled"] = b
		}
	case "cpuAlertThreshold":
		if f, ok := parseFloat(50, 100); ok {
			cfg.CPUAlertThreshold = f
			updates["cpuAlertThreshold"] = f
		}
	case "memAlertThreshold":
		if f, ok := parseFloat(50, 100); ok {
			cfg.MemAlertThreshold = f
			updates["memAlertThreshold"] = f
		}
	case "tempAlertThreshold":
		if f, ok := parseFloat(50, 105); ok {
			cfg.TempAlertThreshold = f
			updates["tempAlertThreshold"] = f
		}
	case "netAdapter":
		cfg.NetAdapter = strings.TrimSpace(value)
		updates["netAdapter"] = cfg.NetAdapter
	case "netUnit":
		if value == NetUnitAuto || value == NetUnitKBps || value == NetUnitMbps {
			cfg.NetUnit = value
			updates["netUnit"] = value
		}
	}

	if len(updates) == 0 {
		return
	}
	v.handler.applyConfigUpdates(cfg, updates)
}

func (v *viewManager) resetColors() {
	cfg := v.handler.getConfig()
	cfg.ColorNetDown = ""
	cfg.ColorNetUp = ""
	cfg.ColorCPU = ""
	cfg.ColorMem = ""
	cfg.ColorGPU = ""
	cfg.ColorTaskbarText = ""
	v.handler.applyConfigUpdates(cfg, map[string]any{
		"colorNetDown":     "",
		"colorNetUp":       "",
		"colorCPU":         "",
		"colorMem":         "",
		"colorGPU":         "",
		"colorTaskbarText": "",
	})
}

func (v *viewManager) resetAllDefaults() {
	def := DefaultConfig()
	v.handler.applyConfigUpdates(def, map[string]any{
		"showFloat":          def.ShowFloat,
		"showTaskbar":        def.ShowTaskbar,
		"floatStyle":         def.FloatStyle,
		"refreshMs":          strconv.Itoa(def.RefreshMs),
		"followHostTheme":    def.FollowHostTheme,
		"opacity":            def.Opacity,
		"floatFontScale":     def.FloatFontScale,
		"lockPosition":       def.LockPosition,
		"clickThrough":       def.ClickThrough,
		"hideOnFullscreen":   def.HideOnFullscreen,
		"showCPU":            def.ShowCPU,
		"showMem":            def.ShowMem,
		"showGPU":            def.ShowGPU,
		"showNet":            def.ShowNet,
		"showDisk":           def.ShowDisk,
		"showTemp":           def.ShowTemp,
		"showBattery":        def.ShowBattery,
		"netUnit":            def.NetUnit,
		"netAdapter":         def.NetAdapter,
		"taskbarShowCPU":     def.TaskbarShowCPU,
		"taskbarShowMem":     def.TaskbarShowMem,
		"taskbarShowGPU":     def.TaskbarShowGPU,
		"taskbarShowNet":     def.TaskbarShowNet,
		"taskbarShowTemp":    def.TaskbarShowTemp,
		"taskbarHoverFlyout": def.TaskbarHoverFlyout,
		"taskbarItemGap":     def.TaskbarItemGap,
		"taskbarFontSize":    def.TaskbarFontSize,
		"taskbarNetOrder":    def.TaskbarNetOrder,
		"taskbarOffsetX":     def.TaskbarOffsetX,
		"flyoutShowCPU":      def.FlyoutShowCPU,
		"flyoutShowMem":      def.FlyoutShowMem,
		"flyoutShowGPU":      def.FlyoutShowGPU,
		"flyoutShowDisk":     def.FlyoutShowDisk,
		"flyoutShowBattery":  def.FlyoutShowBattery,
		"flyoutShowNet":      def.FlyoutShowNet,
		"flyoutShowTemp":     def.FlyoutShowTemp,
		"flyoutShowProcs":    def.FlyoutShowProcs,
		"colorNetDown":       def.ColorNetDown,
		"colorNetUp":         def.ColorNetUp,
		"colorCPU":           def.ColorCPU,
		"colorMem":           def.ColorMem,
		"colorGPU":           def.ColorGPU,
		"colorTaskbarText":   def.ColorTaskbarText,
		"warnThreshold":      def.WarnThreshold,
		"alertEnabled":       def.AlertEnabled,
		"cpuAlertThreshold":  def.CPUAlertThreshold,
		"memAlertThreshold":  def.MemAlertThreshold,
		"tempAlertThreshold": def.TempAlertThreshold,
	})
}
