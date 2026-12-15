//go:build windows

package main

type shotUICopy struct {
	Entries       map[string][2]string // id -> [title, subtitle]
	Tools         map[string]string    // tool id -> localized label
	CanvasHint    string
	SnapHintFmt   string
	Processing    string
	HintAdjust    string
	HintEyedrop   string
	HintSelected  string
	HintColorPick string
	HintScreenEye string
	HintStrokeFmt string

	PinMenuImageOps   string
	PinMenuCopy       string
	PinMenuSaveAs     string
	PinMenuOpenFile   string
	PinMenuTopmost    string
	PinMenuTaskbar    string
	PinMenuShadow     string
	PinMenuLock       string
	PinMenuReset      string
	PinMenuOpacity    string
	PinMenuSize       string
	PinMenuOrigSize   string
	PinMenuOrigPos    string
	PinMenuRotate     string
	PinMenuRotCW      string
	PinMenuRotCCW     string
	PinMenuRot180     string
	PinMenuMirror     string
	PinMenuMirrorH    string
	PinMenuMirrorV    string
	PinMenuHelp       string
	PinMenuHide       string
	PinMenuClose      string
	PinHelpGotIt      string
	PinHelpLines      []string

	SetMenuIncludePins string
	SetMenuShadow      string
	SetMenuCursor      string
	SetMenuCountdown   string
	SetMenuSnapWin     string
	SetMenuSnapElem    string

	OCRTitle          string
	OCRSubtitle       string
	OCRInputLabel     string
	OCRInputHint      string
	OCRStatusCopied   string
	OCRStatusEdited   string
	OCRBtnCopy        string
	OCRBtnTranslate   string
	OCRBtnLookupWord  string
	OCRBtnClose       string
	OCRCopiedNotice   string
	OCRCharCountFmt   string
	OCRNoEnglishHint  string
}

func getShotUICopy(lang langCode) shotUICopy {
	switch lang {
	case langEn:
		return shotUICopy{
			Entries: map[string][2]string{
				"region":        {"Region Screenshot", "Drag to select · Enter copy / Ctrl+S save / P pin / Esc cancel"},
				"region-pin":    {"Region Screenshot & Pin", "Pin in place on confirm · Drop shadow · Arrow keys to nudge"},
				"delay-3":       {"Delayed Screenshot (3s)", "Freeze after 3s countdown for menus & tooltips · Run again to cancel"},
				"delay-5":       {"Delayed Screenshot (5s)", "Freeze after 5s countdown for menus & tooltips · Run again to cancel"},
				"ocr":           {"Region OCR (Text Recognition)", "Recognize text locally via Windows OCR · Copy, edit or translate"},
				"pin-clipboard": {"Pin Clipboard Image", "Display clipboard image as a floating pin on current monitor"},
				"screen":        {"Current Monitor Screenshot", "Copy the monitor under cursor (respects pin inclusion setting)"},
				"all":           {"All Monitors Screenshot", "Copy the entire virtual desktop"},
				"quick-save":    {"Quick Save All Monitors", "Save full desktop screenshot directly to your screenshots folder"},
				"folder":        {"Open Screenshots Folder", "Open the configured screenshot save folder"},
				"record":        {"Region Screen Recording", "Record live region as MP4 (with audio) or animated GIF"},
				"record-screen": {"Current Monitor Recording", "Record the monitor under cursor · Toolbar stays hidden"},
				"record-stop":   {"Stop Recording", "Save active recording, or cancel before start"},
				"record-folder": {"Open Recordings Folder", "Open the configured recording save folder"},
				"show":          {"Show All Pins", "Restore previously hidden pinned images"},
				"hide":          {"Hide All Pins", "Hide pins while keeping them in memory"},
				"close":         {"Close All Pins", "Close and release all pinned images"},
				"settings":      {"Screenshot & Pin Settings", "Save path, format, OCR, recording, snap & default annotation style"},
			},
			Tools: map[string]string{
				"rect":        "Rectangle",
				"ellipse":     "Ellipse",
				"line":        "Line",
				"arrow":       "Arrow",
				"pen":         "Pen",
				"highlighter": "Highlighter",
				"mosaic":      "Mosaic",
				"blur":        "Gaussian Blur",
				"text":        "Text",
				"undo":        "Undo",
				"redo":        "Redo",
				"scroll":      "Scroll Capture",
				"record":      "Record",
				"ocr":         "OCR Text",
				"pin":         "Pin In Place",
				"save":        "Save",
				"close":       "Cancel",
				"check":       "Done",
			},
			CanvasHint:    "Drag to select area, drag edges to resize · Esc / Right-click to cancel",
			SnapHintFmt:   "%d × %d · Click to select, scroll to switch level, or drag · Esc / Right-click to cancel",
			Processing:    "Processing image…",
			HintAdjust:    "Click mark to edit · Shift to snap",
			HintEyedrop:   "Click to pick color · Esc to exit",
			HintSelected:  "Drag to adjust · Del to delete",
			HintColorPick: "Custom Color · Picker / Hex",
			HintScreenEye: "Screen Eyedropper",
			HintStrokeFmt: "Stroke %d px · [ / ] to adjust",

			PinMenuImageOps:   "Image Actions",
			PinMenuCopy:       "Copy Image",
			PinMenuSaveAs:     "Save As…",
			PinMenuOpenFile:   "Open as File",
			PinMenuTopmost:    "Always on Top",
			PinMenuTaskbar:    "Show in Taskbar",
			PinMenuShadow:     "Show Shadow",
			PinMenuLock:       "Lock Position",
			PinMenuReset:      "Reset",
			PinMenuOpacity:    "Opacity",
			PinMenuSize:       "Scale",
			PinMenuOrigSize:   "Original Size",
			PinMenuOrigPos:    "Original Position",
			PinMenuRotate:     "Rotate",
			PinMenuRotCW:      "Rotate 90° CW",
			PinMenuRotCCW:     "Rotate 90° CCW",
			PinMenuRot180:     "Rotate 180°",
			PinMenuMirror:     "Flip",
			PinMenuMirrorH:    "Flip Horizontal",
			PinMenuMirrorV:    "Flip Vertical",
			PinMenuHelp:       "Shortcuts & Tips",
			PinMenuHide:       "Hide This Pin",
			PinMenuClose:      "Close",
			PinHelpGotIt:      "Got it",
			PinHelpLines: []string{
				"Arrow keys: move by 1 px",
				"Shift + Arrow keys: move by 10 px",
				"Drag to move, scroll wheel to zoom",
				"Ctrl + Drag: drag out image file",
				"Ctrl+C copy, Ctrl+S save as",
				"Esc closes this pin",
			},

			SetMenuIncludePins: "Include Existing Pins in Capture",
			SetMenuShadow:      "Drop Shadow on New Pins",
			SetMenuCursor:      "Include Cursor in Recording",
			SetMenuCountdown:   "3-Second Recording Countdown",
			SetMenuSnapWin:     "Snap Selection to Windows",
			SetMenuSnapElem:    "Snap to UI Elements",

			OCRTitle:         "OCR Recognition Result",
			OCRSubtitle:      "Recognized locally via Windows OCR",
			OCRInputLabel:    "Recognized Text (Editable)",
			OCRInputHint:     "Edit or refine the recognized text here…",
			OCRStatusCopied:  "Copied to clipboard · Edit below, copy again, or translate",
			OCRStatusEdited:  "Edited · Click Copy or Translate below",
			OCRBtnCopy:       "Copy Text",
			OCRBtnTranslate:  "Translate",
			OCRBtnLookupWord: "Look Up Word",
			OCRBtnClose:      "Close",
			OCRCopiedNotice:  "Copied text to clipboard",
			OCRCharCountFmt:  "%d characters · %d lines",
			OCRNoEnglishHint: "Send text to FluentLauncher search bar (fy …) for instant translation.",
		}
	case langZhHant:
		return shotUICopy{
			Entries: map[string][2]string{
				"region":        {"區域截圖", "拖選並調整 · Enter 複製 / Ctrl+S 儲存 / P 貼圖 / Esc 取消"},
				"region-pin":    {"區域截圖並原地貼圖", "確認後原位覆蓋 · 預設陰影 · 點擊後方向鍵微調"},
				"delay-3":       {"延時 3 秒截圖", "倒數結束後凍結畫面再拖選 · 適合擷取右鍵選單與提示"},
				"delay-5":       {"延時 5 秒截圖", "倒數結束後凍結畫面再拖選 · 適合擷取右鍵選單與提示"},
				"ocr":           {"區域文字辨識", "本機 Windows OCR 離線辨識 · 支援複製、編輯與一鍵翻譯"},
				"pin-clipboard": {"貼出剪貼簿圖片", "將剪貼簿圖片作為貼圖顯示於游標所在螢幕中央"},
				"screen":        {"目前螢幕截圖", "複製游標所在螢幕的畫面，預設包含已有貼圖"},
				"all":           {"所有螢幕截圖", "複製整個虛擬桌面，預設包含已有貼圖"},
				"quick-save":    {"所有螢幕截圖並快速儲存", "直接儲存至已設定的截圖儲存目錄"},
				"folder":        {"開啟截圖儲存目錄", "開啟已設定的截圖儲存資料夾"},
				"record":        {"區域錄製", "拖選後錄製即時畫面 · MP4 可含聲音，或 GIF 動圖"},
				"record-screen": {"目前螢幕錄製", "錄製游標所在螢幕 · 工具列不會出現在畫面中"},
				"record-stop":   {"停止錄製", "儲存正在進行的錄製；尚未開始時取消"},
				"record-folder": {"開啟錄製儲存目錄", "開啟已設定的錄影儲存資料夾"},
				"show":          {"顯示全部貼圖", "恢復先前隱藏的貼圖視窗"},
				"hide":          {"隱藏全部貼圖", "僅隱藏，圖片保留於記憶體"},
				"close":         {"關閉全部貼圖", "釋放全部貼圖，不保留歷史"},
				"settings":      {"截圖與貼圖設定", "儲存目錄、格式、OCR、貼圖陰影、錄影與標註預設"},
			},
			Tools: map[string]string{
				"rect":        "矩形",
				"ellipse":     "橢圓",
				"line":        "直線",
				"arrow":       "箭頭",
				"pen":         "畫筆",
				"highlighter": "螢光筆",
				"mosaic":      "馬賽克",
				"blur":        "高斯模糊",
				"text":        "文字",
				"undo":        "復原",
				"redo":        "重做",
				"scroll":      "捲動截圖",
				"record":      "錄製",
				"ocr":         "辨識文字",
				"pin":         "原地貼圖",
				"save":        "儲存",
				"close":       "取消",
				"check":       "完成",
			},
			CanvasHint:    "拖選截圖區域，拖動邊緣調整大小 · Esc / 右鍵取消",
			SnapHintFmt:   "%d × %d · 單擊選中，滾輪切換範圍，拖動自選區域 · Esc / 右鍵取消",
			Processing:    "正在處理圖片…",
			HintAdjust:    "點標註調整 · Shift 對齊",
			HintEyedrop:   "單擊取色 · Esc 退出",
			HintSelected:  "拖動調整 · Del 刪除",
			HintColorPick: "自訂顏色 · 取色盤 / Hex",
			HintScreenEye: "螢幕吸管取色",
			HintStrokeFmt: "粗細 %d px · [ / ] 微調",

			PinMenuImageOps:   "圖片操作",
			PinMenuCopy:       "複製圖片",
			PinMenuSaveAs:     "另存新檔…",
			PinMenuOpenFile:   "作為檔案開啟",
			PinMenuTopmost:    "置頂",
			PinMenuTaskbar:    "在工作列顯示",
			PinMenuShadow:     "顯示陰影",
			PinMenuLock:       "鎖定位置",
			PinMenuReset:      "重設",
			PinMenuOpacity:    "不透明度",
			PinMenuSize:       "大小",
			PinMenuOrigSize:   "恢復原始大小",
			PinMenuOrigPos:    "回到原始位置",
			PinMenuRotate:     "旋轉",
			PinMenuRotCW:      "順時針 90°",
			PinMenuRotCCW:     "逆時針 90°",
			PinMenuRot180:     "旋轉 180°",
			PinMenuMirror:     "鏡像",
			PinMenuMirrorH:    "水平鏡像",
			PinMenuMirrorV:    "垂直鏡像",
			PinMenuHelp:       "操作提示",
			PinMenuHide:       "隱藏目前貼圖",
			PinMenuClose:      "關閉",
			PinHelpGotIt:      "知道了",
			PinHelpLines: []string{
				"方向鍵：移動 1 像素",
				"Shift＋方向鍵：移動 10 像素",
				"拖動移動，滾輪縮放",
				"Ctrl 拖動：拖出圖片檔案",
				"Ctrl+C 複製，Ctrl+S 另存新檔",
				"Esc 關閉目前貼圖",
			},

			SetMenuIncludePins: "再次截圖時包含貼圖",
			SetMenuShadow:      "新貼圖顯示陰影",
			SetMenuCursor:      "錄製時包含滑鼠指標",
			SetMenuCountdown:   "錄製前倒數 3 秒",
			SetMenuSnapWin:     "截圖時自動吸附視窗",
			SetMenuSnapElem:    "吸附到視窗內的介面元素",

			OCRTitle:         "文字辨識結果",
			OCRSubtitle:      "由 Windows 本機 OCR 離線辨識",
			OCRInputLabel:    "辨識文字（可直接編輯）",
			OCRInputHint:     "可在此修改或選取辨識結果…",
			OCRStatusCopied:  "已自動複製到剪貼簿 · 可編輯後重新複製或一鍵翻譯",
			OCRStatusEdited:  "已編輯 · 點擊下方按鈕複製或翻譯",
			OCRBtnCopy:       "複製文字",
			OCRBtnTranslate:  "一鍵翻譯",
			OCRBtnLookupWord: "查詢單詞",
			OCRBtnClose:      "關閉",
			OCRCopiedNotice:  "已將文字複製到剪貼簿",
			OCRCharCountFmt:  "%d 字元 · %d 行",
			OCRNoEnglishHint: "點擊「一鍵翻譯」會將文字帶入啟動器呼叫英語插件進行翻譯。",
		}
	default:
		return shotUICopy{
			Entries: map[string][2]string{
				"region":        {"区域截图", "拖选并调整 · Enter 复制 / Ctrl+S 保存 / P 贴图 / Esc 取消"},
				"region-pin":    {"区域截图并原地贴图", "确认后原位覆盖 · 默认阴影 · 点击后方向键微调"},
				"delay-3":       {"延时 3 秒截图", "倒计时结束后冻结画面再拖选 · 用来截右键菜单、悬停提示 · 再次执行或点击倒计时取消"},
				"delay-5":       {"延时 5 秒截图", "倒计时结束后冻结画面再拖选 · 用来截右键菜单、悬停提示 · 再次执行或点击倒计时取消"},
				"ocr":           {"区域文字识别", "拖选后 Enter 识别文字 · 使用 Windows 自带 OCR 离线识别，支持编辑复制与一键翻译"},
				"pin-clipboard": {"贴出剪贴板图片", "把剪贴板里的图片作为贴图显示在鼠标所在的显示器中央"},
				"screen":        {"当前显示器截图", "复制鼠标所在显示器的画面，默认包含已有贴图"},
				"all":           {"所有显示器截图", "复制整个虚拟桌面，默认包含已有贴图"},
				"quick-save":    {"所有显示器截图并快速保存", "直接保存到已配置的截图保存目录"},
				"folder":        {"打开截图保存目录", "打开已配置的截图保存目录"},
				"record":        {"区域录制", "拖选后录制实时画面 · MP4 可带声音，或 GIF · 保存到已配置的录制目录"},
				"record-screen": {"当前显示器录制", "录制鼠标所在显示器 · 工具栏不会出现在画面中"},
				"record-stop":   {"停止录制", "保存正在进行的录制；尚未开始时取消"},
				"record-folder": {"打开录制保存目录", "打开已配置的录制保存目录"},
				"show":          {"显示全部贴图", "恢复之前隐藏的图片"},
				"hide":          {"隐藏全部贴图", "仅隐藏，图片继续保留在内存"},
				"close":         {"关闭全部贴图", "释放所有贴图，不保留历史"},
				"settings":      {"截图与贴图设置", "保存路径、格式、OCR、贴图阴影、窗口吸附、录屏参数与标注默认样式；配置自动保存"},
			},
			Tools: map[string]string{
				"rect":        "矩形",
				"ellipse":     "椭圆",
				"line":        "直线",
				"arrow":       "箭头",
				"pen":         "画笔",
				"highlighter": "荧光笔",
				"mosaic":      "马赛克",
				"blur":        "高斯模糊",
				"text":        "文字",
				"undo":        "撤销",
				"redo":        "重做",
				"scroll":      "滚动截图",
				"record":      "录制",
				"ocr":         "识别文字",
				"pin":         "原地贴图",
				"save":        "保存",
				"close":       "取消",
				"check":       "完成",
			},
			CanvasHint:    "拖选截图区域，拖动边缘调整大小 · Esc / 右键取消",
			SnapHintFmt:   "%d × %d · 单击选中，滚轮切换范围，拖动自选区域 · Esc / 右键取消",
			Processing:    "正在处理图片…",
			HintAdjust:    "点标注调整 · Shift 对齐",
			HintEyedrop:   "单击取色 · Esc 退出",
			HintSelected:  "拖动调整 · Del 删除",
			HintColorPick: "自定义颜色 · 取色板 / Hex",
			HintScreenEye: "屏幕吸管取色",
			HintStrokeFmt: "粗细 %d px · [ / ] 微调",

			PinMenuImageOps:   "图片操作",
			PinMenuCopy:       "复制图片",
			PinMenuSaveAs:     "另存为…",
			PinMenuOpenFile:   "作为文件打开",
			PinMenuTopmost:    "置顶",
			PinMenuTaskbar:    "在任务栏显示",
			PinMenuShadow:     "显示阴影",
			PinMenuLock:       "锁定位置",
			PinMenuReset:      "重置",
			PinMenuOpacity:    "不透明度",
			PinMenuSize:       "大小",
			PinMenuOrigSize:   "恢复原始大小",
			PinMenuOrigPos:    "回到原始位置",
			PinMenuRotate:     "旋转",
			PinMenuRotCW:      "顺时针 90°",
			PinMenuRotCCW:     "逆时针 90°",
			PinMenuRot180:     "旋转 180°",
			PinMenuMirror:     "镜像",
			PinMenuMirrorH:    "水平镜像",
			PinMenuMirrorV:    "垂直镜像",
			PinMenuHelp:       "操作提示",
			PinMenuHide:       "隐藏当前贴图",
			PinMenuClose:      "关闭",
			PinHelpGotIt:      "知道了",
			PinHelpLines: []string{
				"方向键：移动 1 像素",
				"Shift＋方向键：移动 10 像素",
				"拖动移动，滚轮缩放",
				"Ctrl 拖动：拖出图片文件",
				"Ctrl+C 复制，Ctrl+S 另存为",
				"Esc 关闭当前贴图",
			},

			SetMenuIncludePins: "再次截图时包含贴图",
			SetMenuShadow:      "新贴图显示阴影",
			SetMenuCursor:      "录制时包含鼠标指针",
			SetMenuCountdown:   "录制前倒计时 3 秒",
			SetMenuSnapWin:     "截图时自动吸附窗口",
			SetMenuSnapElem:    "吸附到窗口内的界面元素",

			OCRTitle:         "文字识别结果",
			OCRSubtitle:      "由 Windows 本机 OCR 离线识别",
			OCRInputLabel:    "识别文本（可直接编辑）",
			OCRInputHint:     "可在此修改、删减识别文本…",
			OCRStatusCopied:  "已自动复制到剪贴板 · 可编辑后重新复制或一键翻译",
			OCRStatusEdited:  "已修改 · 点击下方按钮复制或翻译",
			OCRBtnCopy:       "复制文字",
			OCRBtnTranslate:  "一键翻译",
			OCRBtnLookupWord: "查询单词",
			OCRBtnClose:      "关闭",
			OCRCopiedNotice:  "已将文字复制到剪贴板",
			OCRCharCountFmt:  "%d 字符 · %d 行",
			OCRNoEnglishHint: "点击「一键翻译」会将文本带入启动器并调用英语插件进行翻译。",
		}
	}
}
