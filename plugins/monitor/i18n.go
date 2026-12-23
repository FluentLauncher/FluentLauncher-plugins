package main

import (
	"strings"
)

type langCode int

const (
	langZhHans langCode = iota
	langZhHant
	langEn
)

func parseLocale(locale string) langCode {
	l := strings.ToLower(strings.TrimSpace(locale))
	if l == "" {
		return defaultSystemLang()
	}
	switch {
	case strings.HasPrefix(l, "zh-hant"), strings.HasPrefix(l, "zh-tw"), strings.HasPrefix(l, "zh-hk"), strings.HasPrefix(l, "zh-mo"):
		return langZhHant
	case strings.HasPrefix(l, "zh"):
		return langZhHans
	default:
		return langEn
	}
}

type uiStrings struct {
	AppTitle            string
	LiveGraphTitle      string
	DetailFlyoutTitle   string
	CPU                 string
	Mem                 string
	GPU                 string
	Net                 string
	Disk                string
	Battery             string
	Fan                 string
	Today               string
	ReadShort           string
	WriteShort          string
	Charging            string
	Full                string
	ACOnline            string
	LockedBadge         string
	ClickThroughBadge   string
	TopProcsTitle       string
	DiskFreeLabel       string

	// Context menu
	MenuDashboard       string
	MenuSettings        string
	MenuTaskMgr         string
	MenuViewFailed      string
	MenuStyleCard       string
	MenuStyleCompact    string
	MenuStyleGraph      string
	MenuShowFloat       string
	MenuShowTaskbar     string
	MenuTaskbarHover    string
	MenuLockPos         string
	MenuClickThrough    string
	MenuHideFullscreen  string
	MenuHideAll         string

	// Styles
	StyleCardLabel      string
	StyleCompactLabel   string
	StyleGraphLabel     string

	// Driver notifications (localized, never hardcoded Chinese)
	DriverAutoTitle     string
	DriverAutoMsg       string
	DriverBusyTitle     string
	DriverCancelTitle   string
	DriverFailTitle     string
	DriverReadyTitle    string
	DriverReadyMsg      string
	DriverUninstallDone string
	DriverUninstallFail string
	DriverCancelUninst  string

	// Toggle notices
	ClickThroughOn      string
	ClickThroughOff     string
	StyleSwitched       string
	CopiedSummary       string

	// Dashboard & Search
	DashTitle           string
	TabOverview         string
	TabProcesses        string
	TabNetwork          string
	TabSensors          string
	BtnShowFloat        string
	BtnHideFloat        string
	BtnShowTaskbar      string
	BtnHideTaskbar      string
	BtnCycleStyle       string
	BtnCopySummary      string
	BtnTaskMgr          string
	BtnResMon           string
	BtnRefresh          string
	BtnSortCPU          string
	BtnSortMem          string
	BtnInstallDriver    string
	BtnStartService     string
	BtnReinstallDriver  string
	BtnUninstallDriver  string
	SearchOverviewTitle string
	SearchTaskbarSub    string
	SearchProcsTitle    string
	SearchOpenDash      string
	SearchOpenProcs     string
	SearchOpenTaskMgr   string
	SearchCycleStyle    string
	SearchClickThrough  string
	SearchCopySummary   string
}

func getStrings(lang langCode) uiStrings {
	switch lang {
	case langEn:
		return uiStrings{
			AppTitle:            "System Monitor",
			LiveGraphTitle:      "Monitor · 60s",
			DetailFlyoutTitle:   "System Details",
			CPU:                 "CPU",
			Mem:                 "RAM",
			GPU:                 "GPU",
			Net:                 "Net",
			Disk:                "Disk",
			Battery:             "Battery",
			Fan:                 "Fan",
			Today:               "Today",
			ReadShort:           "R",
			WriteShort:          "W",
			Charging:            "Charging",
			Full:                "Full",
			ACOnline:            "AC",
			LockedBadge:         "Locked",
			ClickThroughBadge:   "Pass-thru",
			TopProcsTitle:       "Top Processes",
			DiskFreeLabel:       "Free",

			MenuDashboard:       "Open Monitor Dashboard",
			MenuSettings:        "Monitor Settings…",
			MenuTaskMgr:         "Open Task Manager",
			MenuViewFailed:      "Could not open the monitor view. Try again or update FluentLauncher.",
			MenuStyleCard:       "Style: Modern Card",
			MenuStyleCompact:    "Style: Compact Pill",
			MenuStyleGraph:      "Style: Sparkline Graph",
			MenuShowFloat:       "Show Floating Widget",
			MenuShowTaskbar:     "Embed in Taskbar",
			MenuTaskbarHover:    "Taskbar Hover Detail Popup",
			MenuLockPos:         "Lock Floating Position",
			MenuClickThrough:    "Click-Through Mode",
			MenuHideFullscreen:  "Auto-Hide in Fullscreen",
			MenuHideAll:         "Hide All Widgets",

			StyleCardLabel:      "Modern Card",
			StyleCompactLabel:   "Compact Pill",
			StyleGraphLabel:     "Sparkline Graph",

			DriverAutoTitle:     "Enabling CPU temperature sensor",
			DriverAutoMsg:       "Please confirm the Windows UAC prompt to install the signed PawnIO driver (one-time setup).",
			DriverBusyTitle:     "CPU sensor driver setup is already in progress",
			DriverCancelTitle:   "CPU temperature driver setup cancelled",
			DriverFailTitle:     "CPU temperature driver setup failed",
			DriverReadyTitle:    "CPU temperature driver ready",
			DriverReadyMsg:      "Local read-only sensor service started; future boots require no UAC.",
			DriverUninstallDone: "CPU temperature driver and sensor service uninstalled",
			DriverUninstallFail: "Failed to uninstall CPU temperature driver",
			DriverCancelUninst:  "Driver uninstallation cancelled",

			ClickThroughOn:      "Click-through enabled (toggle via shortcut or taskbar menu)",
			ClickThroughOff:     "Click-through disabled",
			StyleSwitched:       "Floating style: ",
			CopiedSummary:       "System summary copied",

			DashTitle:           "System Monitor Dashboard",
			TabOverview:         "Overview",
			TabProcesses:        "Processes",
			TabNetwork:          "Network & Disk",
			TabSensors:          "Sensors",
			BtnShowFloat:        "Show Float",
			BtnHideFloat:        "Hide Float",
			BtnShowTaskbar:      "Show Taskbar",
			BtnHideTaskbar:      "Hide Taskbar",
			BtnCycleStyle:       "Switch Style",
			BtnCopySummary:      "Copy Summary",
			BtnTaskMgr:          "Task Manager",
			BtnResMon:           "Resource Monitor",
			BtnRefresh:          "Refresh",
			BtnSortCPU:          "Sort by CPU",
			BtnSortMem:          "Sort by RAM",
			BtnInstallDriver:    "Install CPU Temp Driver (PawnIO)",
			BtnStartService:     "Start CPU Sensor Service",
			BtnReinstallDriver:  "Reinstall / Repair Driver",
			BtnUninstallDriver:  "Uninstall Driver & Service",
			SearchOverviewTitle: "System Monitor Live Overview",
			SearchTaskbarSub:    "Compact embedded monitor in the Windows 11 taskbar",
			SearchProcsTitle:    "Top Resource-Using Processes",
			SearchOpenDash:      "Open Monitor Dashboard",
			SearchOpenProcs:     "Open Process Ranking",
			SearchOpenTaskMgr:   "Open Task Manager",
			SearchCycleStyle:    "Cycle Floating Style (Card / Pill / Graph)",
			SearchClickThrough:  "Toggle Click-Through",
			SearchCopySummary:   "Copy Summary",
		}

	case langZhHant:
		return uiStrings{
			AppTitle:            "系統監控",
			LiveGraphTitle:      "即時監控 · 60s",
			DetailFlyoutTitle:   "系統詳細狀態",
			CPU:                 "CPU",
			Mem:                 "記憶體",
			GPU:                 "GPU",
			Net:                 "網路",
			Disk:                "磁碟",
			Battery:             "電池",
			Fan:                 "風扇",
			Today:               "今日",
			ReadShort:           "讀",
			WriteShort:          "寫",
			Charging:            "充電中",
			Full:                "已充滿",
			ACOnline:            "已接通",
			LockedBadge:         "已鎖定",
			ClickThroughBadge:   "穿透",
			TopProcsTitle:       "高佔用處理程序",
			DiskFreeLabel:       "剩餘",

			MenuDashboard:       "開啟系統監控面板",
			MenuSettings:        "監控設定…",
			MenuTaskMgr:         "開啟工作管理員",
			MenuViewFailed:      "無法開啟監控視窗，請重試或更新 FluentLauncher。",
			MenuStyleCard:       "風格：現代卡片",
			MenuStyleCompact:    "風格：極簡膠囊",
			MenuStyleGraph:      "風格：折線儀表",
			MenuShowFloat:       "顯示桌面懸浮窗",
			MenuShowTaskbar:     "內嵌到工作列",
			MenuTaskbarHover:    "工作列懸停詳細浮窗",
			MenuLockPos:         "鎖定懸浮窗位置",
			MenuClickThrough:    "懸浮窗滑鼠穿透",
			MenuHideFullscreen:  "全螢幕自動隱藏",
			MenuHideAll:         "隱藏全部監控",

			StyleCardLabel:      "現代卡片",
			StyleCompactLabel:   "極簡膠囊",
			StyleGraphLabel:     "折線儀表",

			DriverAutoTitle:     "正在啟用 CPU 溫度驅動",
			DriverAutoMsg:       "請在系統 UAC 視窗點擊確認以靜默安裝官方簽名 PawnIO 驅動（僅需一次）。",
			DriverBusyTitle:     "正在執行 CPU 溫度驅動操作，請稍候",
			DriverCancelTitle:   "已取消安裝 CPU 溫度驅動",
			DriverFailTitle:     "安裝 CPU 溫度驅動失敗",
			DriverReadyTitle:    "CPU 溫度驅動已就緒",
			DriverReadyMsg:      "已啟動本機唯讀採集服務，後續開機免 UAC 自動生效",
			DriverUninstallDone: "已卸載 CPU 溫度驅動與採集服務",
			DriverUninstallFail: "卸載 CPU 溫度驅動失敗",
			DriverCancelUninst:  "已取消卸載 CPU 溫度驅動",

			ClickThroughOn:      "已開啟懸浮窗滑鼠穿透（可由快捷鍵或工作列右鍵恢復）",
			ClickThroughOff:     "已關閉懸浮窗滑鼠穿透",
			StyleSwitched:       "懸浮窗已切換為：",
			CopiedSummary:       "已複製系統監控摘要",

			DashTitle:           "系統監控儀表板",
			TabOverview:         "概覽",
			TabProcesses:        "處理程序排行",
			TabNetwork:          "網路與磁碟",
			TabSensors:          "硬體與感測器",
			BtnShowFloat:        "顯示懸浮窗",
			BtnHideFloat:        "隱藏懸浮窗",
			BtnShowTaskbar:      "開啟工作列",
			BtnHideTaskbar:      "關閉工作列",
			BtnCycleStyle:       "切換風格",
			BtnCopySummary:      "複製摘要",
			BtnTaskMgr:          "工作管理員",
			BtnResMon:           "資源監視器",
			BtnRefresh:          "立即重新整理",
			BtnSortCPU:          "依 CPU 排序",
			BtnSortMem:          "依記憶體排序",
			BtnInstallDriver:    "安裝 CPU 溫度驅動 (PawnIO)",
			BtnStartService:     "啟動 CPU 採集服務",
			BtnReinstallDriver:  "重新安裝 / 修復驅動",
			BtnUninstallDriver:  "卸載驅動與服務",
			SearchOverviewTitle: "系統監控即時概覽",
			SearchTaskbarSub:    "在 Windows 11 工作列顯示緊湊雙行監控",
			SearchProcsTitle:    "檢視高佔用處理程序排行",
			SearchOpenDash:      "開啟詳細監控面板",
			SearchOpenProcs:     "開啟處理程序排行面板",
			SearchOpenTaskMgr:   "開啟 Windows 工作管理員",
			SearchCycleStyle:    "切換風格（卡片 / 膠囊 / 折線）",
			SearchClickThrough:  "切換滑鼠穿透",
			SearchCopySummary:   "複製監控摘要",
		}

	default: // langZhHans
		return uiStrings{
			AppTitle:            "系统监控",
			LiveGraphTitle:      "实时监控 · 60s",
			DetailFlyoutTitle:   "系统详细状态",
			CPU:                 "CPU",
			Mem:                 "内存",
			GPU:                 "GPU",
			Net:                 "网络",
			Disk:                "磁盘",
			Battery:             "电池",
			Fan:                 "风扇",
			Today:               "今日",
			ReadShort:           "读",
			WriteShort:          "写",
			Charging:            "充电中",
			Full:                "已充满",
			ACOnline:            "已接通",
			LockedBadge:         "已锁定",
			ClickThroughBadge:   "穿透",
			TopProcsTitle:       "高占用进程",
			DiskFreeLabel:       "剩余",

			MenuDashboard:       "打开系统监控面板",
			MenuSettings:        "监控设置…",
			MenuTaskMgr:         "打开任务管理器",
			MenuViewFailed:      "无法打开监控窗口，请重试或更新 FluentLauncher。",
			MenuStyleCard:       "风格：现代卡片",
			MenuStyleCompact:    "风格：极简胶囊",
			MenuStyleGraph:      "风格：折线仪表",
			MenuShowFloat:       "显示桌面悬浮窗",
			MenuShowTaskbar:     "内嵌到任务栏",
			MenuTaskbarHover:    "任务栏悬停详细浮窗",
			MenuLockPos:         "锁定悬浮窗位置",
			MenuClickThrough:    "悬浮窗鼠标穿透",
			MenuHideFullscreen:  "全屏应用时自动隐藏",
			MenuHideAll:         "隐藏全部监控",

			StyleCardLabel:      "现代卡片",
			StyleCompactLabel:   "极简胶囊",
			StyleGraphLabel:     "折线仪表",

			DriverAutoTitle:     "正在启用 CPU 温度驱动",
			DriverAutoMsg:       "请在系统 UAC 弹窗点击确认以静默安装官方签名 PawnIO 驱动（仅需一次）。",
			DriverBusyTitle:     "正在执行 CPU 温度驱动操作，请稍候",
			DriverCancelTitle:   "已取消安装 CPU 温度驱动",
			DriverFailTitle:     "安装 CPU 温度驱动失败",
			DriverReadyTitle:    "CPU 温度驱动已就绪",
			DriverReadyMsg:      "已注册本地只读采集服务，后续开机免 UAC 自动生效",
			DriverUninstallDone: "已卸载 CPU 温度驱动与采集服务",
			DriverUninstallFail: "卸载 CPU 温度驱动失败",
			DriverCancelUninst:  "已取消卸载 CPU 温度驱动",

			ClickThroughOn:      "已开启悬浮窗鼠标穿透（再次按快捷键或右键任务栏恢复）",
			ClickThroughOff:     "已关闭悬浮窗鼠标穿透",
			StyleSwitched:       "悬浮窗已切换为：",
			CopiedSummary:       "已复制系统监控摘要",

			DashTitle:           "系统监控仪表盘",
			TabOverview:         "概览",
			TabProcesses:        "进程排行",
			TabNetwork:          "网络与磁盘",
			TabSensors:          "硬件与传感器",
			BtnShowFloat:        "显示悬浮窗",
			BtnHideFloat:        "隐藏悬浮窗",
			BtnShowTaskbar:      "开启任务栏",
			BtnHideTaskbar:      "关闭任务栏",
			BtnCycleStyle:       "切换风格",
			BtnCopySummary:      "复制摘要",
			BtnTaskMgr:          "任务管理器",
			BtnResMon:           "资源监视器",
			BtnRefresh:          "立即刷新",
			BtnSortCPU:          "按 CPU 排序",
			BtnSortMem:          "按内存排序",
			BtnInstallDriver:    "安装 CPU 温度驱动 (PawnIO)",
			BtnStartService:     "启动 CPU 采集服务",
			BtnReinstallDriver:  "重新安装 / 修复驱动",
			BtnUninstallDriver:  "卸载驱动与服务",
			SearchOverviewTitle: "系统监控实时概览",
			SearchTaskbarSub:    "在 Windows 11 任务栏显示紧凑双行监控",
			SearchProcsTitle:    "查看高占用进程排行",
			SearchOpenDash:      "打开详细监控面板",
			SearchOpenProcs:     "打开进程排行面板",
			SearchOpenTaskMgr:   "打开 Windows 任务管理器",
			SearchCycleStyle:    "切换风格（卡片 / 胶囊 / 折线）",
			SearchClickThrough:  "切换鼠标穿透",
			SearchCopySummary:   "复制监控摘要",
		}
	}
}
