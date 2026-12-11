//go:build windows

package main

import (
	"fmt"
	"image"
	"math"
	"strings"

	"github.com/FluentLauncher/FluentLauncher-plugins/sdk"
)

const (
	colorWarnAmber  uint32 = 0xF5A623
	colorGoodGreen  uint32 = 0x3BD671
	colorNetDown    uint32 = 0x4CC2FF
	colorNetUp      uint32 = 0xFFB020
	colorGPUTeal    uint32 = 0x2DD4BF
	colorDiskPurple uint32 = 0xA78BFA
)

func loadColor(pct, threshold float64, t pluginsdk.Theme, base uint32) uint32 {
	if pct >= threshold {
		return t.Danger
	}
	warnAt := min(threshold*0.75, 65.0)
	if pct >= warnAt {
		return colorWarnAmber
	}
	return base
}

// batteryColor uses inverse traffic-light thresholds:
// > 45% green, 21%-45% amber/yellow, <= 20% red.
func batteryColor(pct int, t pluginsdk.Theme) uint32 {
	if pct <= 20 {
		return t.Danger
	}
	if pct <= 45 {
		return colorWarnAmber
	}
	return colorGoodGreen
}

func batteryStatusLabel(p PowerMetrics) string {
	switch {
	case p.Charging:
		return fmt.Sprintf("%d%% · 充电中", p.Percent)
	case p.ACOnline && p.Percent >= 99:
		return fmt.Sprintf("%d%% · 已充满", p.Percent)
	case p.ACOnline:
		return fmt.Sprintf("%d%% · 已接通", p.Percent)
	default:
		return fmt.Sprintf("%d%%", p.Percent)
	}
}

func tempColor(tempC, threshold float64, t pluginsdk.Theme) uint32 {
	if tempC >= threshold {
		return t.Danger
	}
	if tempC >= threshold-10 {
		return colorWarnAmber
	}
	return t.TextMuted
}

type floatSize struct {
	w, h int
}

func measureFloatSize(cfg Config, snap Snapshot, scale float64) floatSize {
	switch cfg.FloatStyle {
	case StyleCompact:
		parts := compactSegments(cfg, snap)
		// Estimate clean width from rune count.
		totalChars := 0
		for _, p := range parts {
			totalChars += len([]rune(p.label)) + len([]rune(p.value)) + 2
		}
		if totalChars < 12 {
			totalChars = 12
		}
		w := dip(max(180, totalChars*8+len(parts)*12+16), scale)
		h := dip(34, scale)
		return floatSize{w: w, h: h}

	case StyleGraph:
		rows := 0
		if cfg.ShowCPU {
			rows++
		}
		if cfg.ShowGPU && snap.GPU.Available {
			rows++
		}
		if cfg.ShowNet {
			rows++
		}
		extra := 0
		if cfg.ShowMem {
			extra++
		}
		if cfg.ShowDisk {
			extra++
		}
		if cfg.ShowBattery && snap.Power.HasBattery {
			extra++
		}
		if rows == 0 && extra == 0 {
			rows = 1
		}
		hDip := 32 + rows*48 + extra*26 + 10
		return floatSize{w: dip(248, scale), h: dip(hDip, scale)}

	default: // StyleCard
		rows := 0
		if cfg.ShowCPU {
			rows++
		}
		if cfg.ShowMem {
			rows++
		}
		if cfg.ShowGPU && snap.GPU.Available {
			rows++
		}
		if cfg.ShowDisk {
			rows++
		}
		if cfg.ShowBattery && snap.Power.HasBattery {
			rows++
		}
		netRows := 0
		if cfg.ShowNet {
			netRows = 1
		}
		tempRow := 0
		if cfg.ShowTemp && (snap.Temp.HasCPUTemp || snap.Temp.HasNVMeTemp || snap.Temp.HasCPUFan || snap.Temp.HasCPUPower) {
			tempRow = 1
		}
		if rows == 0 && netRows == 0 {
			rows = 1
		}
		hDip := 30 + rows*30 + netRows*36 + tempRow*22 + 10
		return floatSize{w: dip(228, scale), h: dip(hDip, scale)}
	}
}

type compactSeg struct {
	label string
	value string
	color uint32
}

func compactSegments(cfg Config, snap Snapshot) []compactSeg {
	var out []compactSeg
	if cfg.ShowCPU {
		val := fmt.Sprintf("%.0f%%", snap.CPU.UsagePercent)
		if cfg.ShowTemp && snap.Temp.HasCPUTemp {
			val += fmt.Sprintf(" %.0f°", snap.Temp.CPUTempC)
		}
		out = append(out, compactSeg{label: "CPU", value: val})
	}
	if cfg.ShowMem {
		out = append(out, compactSeg{label: "MEM", value: fmt.Sprintf("%.0f%%", snap.Mem.UsagePercent)})
	}
	if cfg.ShowGPU && snap.GPU.Available {
		val := fmt.Sprintf("%.0f%%", snap.GPU.Primary.UsagePercent)
		if cfg.ShowTemp && snap.GPU.Primary.HasTemp {
			val += fmt.Sprintf(" %.0f°", snap.GPU.Primary.TempC)
		}
		out = append(out, compactSeg{label: "GPU", value: val})
	}
	if cfg.ShowNet {
		out = append(out, compactSeg{
			label: "↓",
			value: FormatRateCompact(snap.Net.DownBps, cfg.NetUnit),
			color: colorNetDown,
		})
		out = append(out, compactSeg{
			label: "↑",
			value: FormatRateCompact(snap.Net.UpBps, cfg.NetUnit),
			color: colorNetUp,
		})
	}
	if cfg.ShowDisk {
		out = append(out, compactSeg{
			label: "IO",
			value: FormatRateCompact(snap.Disk.ReadBps+snap.Disk.WriteBps, NetUnitAuto),
		})
	}
	if cfg.ShowBattery && snap.Power.HasBattery {
		prefix := "电池"
		if snap.Power.Charging {
			prefix = "⚡"
		}
		out = append(out, compactSeg{label: prefix, value: fmt.Sprintf("%d%%", snap.Power.Percent), color: batteryColor(snap.Power.Percent, defaultPluginTheme())})
	}
	if len(out) == 0 {
		out = append(out, compactSeg{label: "CPU", value: fmt.Sprintf("%.0f%%", snap.CPU.UsagePercent)})
	}
	return out
}

func renderFloatSurface(surf *layeredSurface, cfg Config, t pluginsdk.Theme, material string, snap Snapshot, cpuHist, gpuHist, netHist []float64, scale float64) {
	if surf == nil {
		return
	}
	cv := surf.canvas()
	cv.clear()

	radius := float64(dip(int(max(6, t.Radius)), scale))
	if cfg.FloatStyle == StyleCompact {
		radius = float64(surf.h) * 0.45
	}
	fillAlpha := uint8(clampFloat(effectiveOpacity(t, cfg)*255.0, 28, 255))
	if material == "acrylic" {
		// Acrylic backdrop already supplies blur+tint; keep plate subtle so text & borders stay crisp.
		fillAlpha = 28
	}
	borderAlpha := uint8(135)
	if !t.Dark {
		borderAlpha = 165
	}
	var gradEnd *uint32
	if cfg.FollowHostTheme && t.GradientEnd != nil && material != "acrylic" {
		gradEnd = t.GradientEnd
	}
	cv.fillRoundedPlate(0, 0, surf.w, surf.h, radius, t.Background, gradEnd, fillAlpha, t.Border, borderAlpha)

	trackAlpha := uint8(55)
	if !t.Dark {
		trackAlpha = 40
	}
	trackRGB := t.Border

	switch cfg.FloatStyle {
	case StyleCompact:
		tp := surf.beginText()
		if tp != nil {
			defer tp.end()
			segs := compactSegments(cfg, snap)
			pad := float32(dip(10, scale))
			usableW := float32(surf.w) - pad*2
			slotW := usableW / float32(max(1, len(segs)))
			fontSize := dip(12, scale)
			for i, seg := range segs {
				x := pad + float32(i)*slotW
				text := seg.label + " " + seg.value
				if seg.label == "↓" || seg.label == "↑" || seg.label == "⚡" {
					text = seg.label + seg.value
				}
				col := t.Text
				if seg.color != 0 {
					col = seg.color
				} else if seg.label == "CPU" {
					col = loadColor(snap.CPU.UsagePercent, cfg.CPUAlertThreshold, t, t.Text)
				} else if seg.label == "MEM" {
					col = loadColor(snap.Mem.UsagePercent, cfg.MemAlertThreshold, t, t.Text)
				}
				tp.draw(text, x, 0, slotW, float32(surf.h), fontSize, true, col, 255, stringAlignCenter)
			}
		}

	case StyleGraph:
		renderGraphBody(cv, surf, cfg, t, trackRGB, trackAlpha, snap, cpuHist, gpuHist, netHist, scale)

	default:
		renderCardBody(cv, surf, cfg, t, trackRGB, trackAlpha, snap, scale)
	}
}

func renderCardBody(cv *bgraCanvas, surf *layeredSurface, cfg Config, t pluginsdk.Theme, trackRGB uint32, trackAlpha uint8, snap Snapshot, scale float64) {
	padX := dip(12, scale)
	innerW := surf.w - padX*2
	barH := max(4, dip(5, scale))

	type barRow struct {
		label string
		right string
		pct   float64
		color uint32
	}
	var rows []barRow
	if cfg.ShowCPU {
		right := fmt.Sprintf("%.0f%%", snap.CPU.UsagePercent)
		if snap.CPU.CurrentMHz > 0 {
			right += " · " + FormatGHz(snap.CPU.CurrentMHz)
		}
		if cfg.ShowTemp && snap.Temp.HasCPUTemp {
			right += fmt.Sprintf(" · %.0f°C", snap.Temp.CPUTempC)
		}
		rows = append(rows, barRow{
			label: "CPU",
			right: right,
			pct:   snap.CPU.UsagePercent,
			color: loadColor(snap.CPU.UsagePercent, cfg.CPUAlertThreshold, t, t.Accent),
		})
	}
	if cfg.ShowMem {
		right := fmt.Sprintf("%.0f%% · %s/%s", snap.Mem.UsagePercent, FormatBytes(snap.Mem.UsedBytes), FormatBytes(snap.Mem.TotalBytes))
		rows = append(rows, barRow{
			label: "内存",
			right: right,
			pct:   snap.Mem.UsagePercent,
			color: loadColor(snap.Mem.UsagePercent, cfg.MemAlertThreshold, t, colorGoodGreen),
		})
	}
	if cfg.ShowGPU && snap.GPU.Available {
		g := snap.GPU.Primary
		right := fmt.Sprintf("%.0f%%", g.UsagePercent)
		if g.VRAMTotal > 0 {
			right += fmt.Sprintf(" · %s", FormatBytes(g.VRAMUsed))
		}
		if cfg.ShowTemp && g.HasTemp {
			right += fmt.Sprintf(" · %.0f°C", g.TempC)
		}
		rows = append(rows, barRow{
			label: "GPU",
			right: right,
			pct:   g.UsagePercent,
			color: loadColor(g.UsagePercent, cfg.CPUAlertThreshold, t, colorGPUTeal),
		})
	}
	if cfg.ShowDisk {
		right := fmt.Sprintf("读 %s  写 %s", FormatRateCompact(snap.Disk.ReadBps, NetUnitAuto), FormatRateCompact(snap.Disk.WriteBps, NetUnitAuto))
		rows = append(rows, barRow{
			label: "磁盘",
			right: right,
			pct:   snap.Disk.ActivePct,
			color: loadColor(snap.Disk.ActivePct, 85, t, colorDiskPurple),
		})
	}
	if cfg.ShowBattery && snap.Power.HasBattery {
		rows = append(rows, barRow{
			label: "电池",
			right: batteryStatusLabel(snap.Power),
			pct:   float64(snap.Power.Percent),
			color: batteryColor(snap.Power.Percent, t),
		})
	}

	// Draw progress bars first on BGRA canvas.
	y := dip(30, scale)
	rowStep := dip(30, scale)
	for _, r := range rows {
		cv.drawProgressBar(padX, y+dip(18, scale), innerW, barH, r.pct, trackRGB, trackAlpha, r.color)
		y += rowStep
	}

	// Draw subtle divider before network row if needed.
	if cfg.ShowNet && len(rows) > 0 {
		cv.fillRoundedRect(padX, y+dip(2, scale), innerW, max(1, dip(1, scale)), 0, t.Border, 90)
	}

	tp := surf.beginText()
	if tp == nil {
		return
	}
	defer tp.end()

	// Header strip.
	titleFont := dip(11, scale)
	tp.draw("系统监控", float32(padX), float32(dip(7, scale)), float32(innerW/2), float32(dip(18, scale)), titleFont, true, t.TextMuted, 235, stringAlignNear)
	badge := ""
	if cfg.ClickThrough {
		badge = "穿透"
	} else if cfg.LockPosition {
		badge = "已锁定"
	} else if snap.GPU.Available && snap.GPU.Primary.HasPower && snap.GPU.Primary.PowerW >= 1 {
		badge = fmt.Sprintf("%.0fW", snap.GPU.Primary.PowerW)
	}
	if badge != "" {
		tp.draw(badge, float32(padX+innerW/2), float32(dip(7, scale)), float32(innerW/2), float32(dip(18, scale)), dip(10, scale), false, t.TextMuted, 210, stringAlignFar)
	}

	// Bar row labels & values.
	y = dip(30, scale)
	labelFont := dip(11, scale)
	valFont := dip(11, scale)
	for _, r := range rows {
		tp.draw(r.label, float32(padX), float32(y), float32(dip(42, scale)), float32(dip(16, scale)), labelFont, true, t.Text, 245, stringAlignNear)
		tp.draw(r.right, float32(padX+dip(40, scale)), float32(y), float32(innerW-dip(40, scale)), float32(dip(16, scale)), valFont, false, t.Text, 235, stringAlignFar)
		y += rowStep
	}

	// Network row.
	if cfg.ShowNet {
		netY := y + dip(6, scale)
		halfW := float32(innerW) / 2
		tp.draw("↓ "+FormatRate(snap.Net.DownBps, cfg.NetUnit), float32(padX), float32(netY), halfW, float32(dip(16, scale)), dip(11, scale), true, colorNetDown, 255, stringAlignNear)
		tp.draw("↑ "+FormatRate(snap.Net.UpBps, cfg.NetUnit), float32(padX)+halfW, float32(netY), halfW, float32(dip(16, scale)), dip(11, scale), true, colorNetUp, 255, stringAlignFar)
		todayLine := fmt.Sprintf("今日 ↓%s  ↑%s", FormatBytes(snap.Net.TodayDownBytes), FormatBytes(snap.Net.TodayUpBytes))
		tp.draw(todayLine, float32(padX), float32(netY+dip(15, scale)), float32(innerW), float32(dip(14, scale)), dip(10, scale), false, t.TextMuted, 210, stringAlignNear)
		y += dip(36, scale)
	}

	// Optional compact extra sensor line (CPU / NVMe / Fan / CPU Power).
	if cfg.ShowTemp && (snap.Temp.HasCPUTemp || snap.Temp.HasNVMeTemp || snap.Temp.HasCPUFan || snap.Temp.HasCPUPower) {
		var extras []string
		if snap.Temp.HasCPUTemp {
			extras = append(extras, fmt.Sprintf("CPU %.0f°C", snap.Temp.CPUTempC))
		}
		if snap.Temp.HasCPUPower && snap.Temp.CPUPowerW >= 1 {
			extras = append(extras, fmt.Sprintf("%.0fW", snap.Temp.CPUPowerW))
		}
		if snap.Temp.HasNVMeTemp {
			extras = append(extras, fmt.Sprintf("SSD %.0f°C", snap.Temp.NVMeTempC))
		}
		if snap.Temp.HasCPUFan {
			extras = append(extras, fmt.Sprintf("风扇 %.0f", snap.Temp.CPUFanRPM))
		}
		tp.draw(strings.Join(extras, " · "), float32(padX), float32(y+dip(3, scale)), float32(innerW), float32(dip(16, scale)), dip(10, scale), false, tempColor(snap.Temp.CPUTempC, cfg.TempAlertThreshold, t), 220, stringAlignNear)
	}
}

func renderGraphBody(cv *bgraCanvas, surf *layeredSurface, cfg Config, t pluginsdk.Theme, trackRGB uint32, trackAlpha uint8, snap Snapshot, cpuHist, gpuHist, netHist []float64, scale float64) {
	padX := dip(12, scale)
	innerW := surf.w - padX*2
	chartH := dip(26, scale)
	y := dip(30, scale)

	type chartRow struct {
		label  string
		value  string
		series []float64
		maxVal float64
		color  uint32
	}
	var charts []chartRow
	if cfg.ShowCPU {
		val := fmt.Sprintf("%.0f%%", snap.CPU.UsagePercent)
		if snap.CPU.CurrentMHz > 0 {
			val += " · " + FormatGHz(snap.CPU.CurrentMHz)
		}
		charts = append(charts, chartRow{
			label:  "CPU",
			value:  val,
			series: cpuHist,
			maxVal: 100,
			color:  loadColor(snap.CPU.UsagePercent, cfg.CPUAlertThreshold, t, t.Accent),
		})
	}
	if cfg.ShowGPU && snap.GPU.Available {
		val := fmt.Sprintf("%.0f%%", snap.GPU.Primary.UsagePercent)
		if cfg.ShowTemp && snap.GPU.Primary.HasTemp {
			val += fmt.Sprintf(" · %.0f°C", snap.GPU.Primary.TempC)
		}
		charts = append(charts, chartRow{
			label:  "GPU",
			value:  val,
			series: gpuHist,
			maxVal: 100,
			color:  colorGPUTeal,
		})
	}
	if cfg.ShowNet {
		maxNet := 64 * 1024.0
		for _, v := range netHist {
			if v > maxNet {
				maxNet = v
			}
		}
		charts = append(charts, chartRow{
			label:  "网络",
			value:  fmt.Sprintf("↓%s ↑%s", FormatRateCompact(snap.Net.DownBps, cfg.NetUnit), FormatRateCompact(snap.Net.UpBps, cfg.NetUnit)),
			series: netHist,
			maxVal: maxNet * 1.15,
			color:  colorNetDown,
		})
	}

	for _, ch := range charts {
		boxY := y + dip(16, scale)
		cv.fillRoundedRect(padX, boxY, innerW, chartH, float64(dip(4, scale)), trackRGB, trackAlpha)
		cv.drawSparkline(padX+2, boxY+2, innerW-4, chartH-4, ch.series, ch.maxVal, ch.color, max(1.4, 1.5*scale))
		y += dip(48, scale)
	}

	barH := max(4, dip(5, scale))
	extraStartY := y
	if cfg.ShowMem {
		cv.drawProgressBar(padX, y+dip(16, scale), innerW, barH, snap.Mem.UsagePercent, trackRGB, trackAlpha, loadColor(snap.Mem.UsagePercent, cfg.MemAlertThreshold, t, colorGoodGreen))
		y += dip(26, scale)
	}
	if cfg.ShowDisk {
		cv.drawProgressBar(padX, y+dip(16, scale), innerW, barH, snap.Disk.ActivePct, trackRGB, trackAlpha, loadColor(snap.Disk.ActivePct, 85, t, colorDiskPurple))
		y += dip(26, scale)
	}
	if cfg.ShowBattery && snap.Power.HasBattery {
		cv.drawProgressBar(padX, y+dip(16, scale), innerW, barH, float64(snap.Power.Percent), trackRGB, trackAlpha, batteryColor(snap.Power.Percent, t))
	}

	tp := surf.beginText()
	if tp == nil {
		return
	}
	defer tp.end()

	tp.draw("实时监控 · 60s", float32(padX), float32(dip(7, scale)), float32(innerW), float32(dip(18, scale)), dip(11, scale), true, t.TextMuted, 235, stringAlignNear)

	y = dip(30, scale)
	for _, ch := range charts {
		tp.draw(ch.label, float32(padX), float32(y), float32(dip(44, scale)), float32(dip(15, scale)), dip(11, scale), true, ch.color, 255, stringAlignNear)
		tp.draw(ch.value, float32(padX+dip(44, scale)), float32(y), float32(innerW-dip(44, scale)), float32(dip(15, scale)), dip(11, scale), false, t.Text, 240, stringAlignFar)
		y += dip(48, scale)
	}

	y = extraStartY
	if cfg.ShowMem {
		tp.draw("内存", float32(padX), float32(y), float32(dip(44, scale)), float32(dip(15, scale)), dip(11, scale), true, t.Text, 245, stringAlignNear)
		tp.draw(fmt.Sprintf("%.0f%% · %s/%s", snap.Mem.UsagePercent, FormatBytes(snap.Mem.UsedBytes), FormatBytes(snap.Mem.TotalBytes)), float32(padX+dip(44, scale)), float32(y), float32(innerW-dip(44, scale)), float32(dip(15, scale)), dip(10, scale), false, t.TextMuted, 235, stringAlignFar)
		y += dip(26, scale)
	}
	if cfg.ShowDisk {
		tp.draw("磁盘", float32(padX), float32(y), float32(dip(44, scale)), float32(dip(15, scale)), dip(11, scale), true, t.Text, 245, stringAlignNear)
		tp.draw(fmt.Sprintf("R %s  W %s", FormatRateCompact(snap.Disk.ReadBps, NetUnitAuto), FormatRateCompact(snap.Disk.WriteBps, NetUnitAuto)), float32(padX+dip(44, scale)), float32(y), float32(innerW-dip(44, scale)), float32(dip(15, scale)), dip(10, scale), false, t.TextMuted, 235, stringAlignFar)
		y += dip(26, scale)
	}
	if cfg.ShowBattery && snap.Power.HasBattery {
		tp.draw("电池", float32(padX), float32(y), float32(dip(44, scale)), float32(dip(15, scale)), dip(11, scale), true, t.Text, 245, stringAlignNear)
		tp.draw(batteryStatusLabel(snap.Power), float32(padX+dip(44, scale)), float32(y), float32(innerW-dip(44, scale)), float32(dip(15, scale)), dip(10, scale), false, t.TextMuted, 235, stringAlignFar)
	}
}

// measureTaskbarSize calculates the compact 2-line taskbar strip dimensions.
func measureTaskbarSize(cfg Config, tb taskbarLayout) (w, h int) {
	scale := max(1.0, tb.scale)
	h = max(dip(34, scale), tb.barRect.Dy()-dip(4, scale))
	if h > tb.barRect.Dy() {
		h = tb.barRect.Dy()
	}
	switch cfg.TaskbarMetrics {
	case TaskbarNetOnly:
		w = dip(86, scale)
	case TaskbarCPUMemGPU:
		w = dip(136, scale)
	case TaskbarAll:
		w = dip(216, scale)
	default: // TaskbarNetCPUMem
		w = dip(156, scale)
	}
	return w, h
}

func renderTaskbarSurface(surf *layeredSurface, cfg Config, tb taskbarLayout, snap Snapshot) {
	if surf == nil {
		return
	}
	cv := surf.canvas()
	cv.clear()

	scale := max(1.0, tb.scale)
	// Paint an almost-invisible hit-test backdrop (alpha=1) so right-click & double-click work anywhere on the strip.
	bgRGB := uint32(0x1E1E1E)
	textMain := uint32(0xF5F5F5)
	textMuted := uint32(0xC8C8C8)
	downCol := colorNetDown
	upCol := colorNetUp
	dangerCol := uint32(0xFF6B6B)
	if !tb.dark {
		bgRGB = 0xF5F5F5
		textMain = 0x181818
		textMuted = 0x555555
		downCol = 0x0067C0
		upCol = 0xC05600
		dangerCol = 0xD13438
	}
	cv.fillRoundedRect(0, 0, surf.w, surf.h, float64(dip(6, scale)), bgRGB, 2)

	tp := surf.beginText()
	if tp == nil {
		return
	}
	defer tp.end()

	fontSize := dip(11, scale)
	rowH := float32(surf.h) / 2.0
	pad := float32(dip(4, scale))

	cpuCol := textMain
	if snap.CPU.UsagePercent >= cfg.CPUAlertThreshold {
		cpuCol = dangerCol
	}
	memCol := textMain
	if snap.Mem.UsagePercent >= cfg.MemAlertThreshold {
		memCol = dangerCol
	}

	drawCol := func(x, w float32, topText, botText string, topCol, botCol uint32, align int) {
		tp.draw(topText, x, float32(dip(2, scale)), w, rowH-float32(dip(1, scale)), fontSize, true, topCol, 255, align)
		tp.draw(botText, x, rowH-float32(dip(1, scale)), w, rowH-float32(dip(1, scale)), fontSize, true, botCol, 255, align)
	}

	upText := "↑ " + FormatRate(snap.Net.UpBps, cfg.NetUnit)
	downText := "↓ " + FormatRate(snap.Net.DownBps, cfg.NetUnit)
	cpuText := fmt.Sprintf("CPU %2.0f%%", snap.CPU.UsagePercent)
	memText := fmt.Sprintf("MEM %2.0f%%", snap.Mem.UsagePercent)

	gpuTop := "GPU --"
	gpuBot := "VRAM --"
	if snap.GPU.Available {
		gpuTop = fmt.Sprintf("GPU %2.0f%%", snap.GPU.Primary.UsagePercent)
		if cfg.ShowTemp && snap.GPU.Primary.HasTemp {
			gpuBot = fmt.Sprintf("%.0f°C", snap.GPU.Primary.TempC)
		} else if snap.GPU.Primary.VRAMTotal > 0 {
			gpuBot = FormatBytes(snap.GPU.Primary.VRAMUsed)
		}
	}

	switch cfg.TaskbarMetrics {
	case TaskbarNetOnly:
		drawCol(pad, float32(surf.w)-pad*2, upText, downText, upCol, downCol, stringAlignFar)
	case TaskbarCPUMemGPU:
		colW := (float32(surf.w) - pad*2) / 2
		drawCol(pad, colW, cpuText, memText, cpuCol, memCol, stringAlignNear)
		drawCol(pad+colW, colW, gpuTop, gpuBot, textMain, textMuted, stringAlignNear)
	case TaskbarAll:
		c1 := float32(dip(64, scale))
		c2 := float32(dip(62, scale))
		c3 := float32(surf.w) - pad*2 - c1 - c2
		drawCol(pad, c1, cpuText, memText, cpuCol, memCol, stringAlignNear)
		drawCol(pad+c1, c2, gpuTop, gpuBot, textMain, textMuted, stringAlignNear)
		drawCol(pad+c1+c2, c3, "↑"+FormatRateCompact(snap.Net.UpBps, cfg.NetUnit), "↓"+FormatRateCompact(snap.Net.DownBps, cfg.NetUnit), upCol, downCol, stringAlignFar)
	default: // TaskbarNetCPUMem
		c1 := float32(dip(68, scale))
		c2 := float32(surf.w) - pad*2 - c1
		drawCol(pad, c1, cpuText, memText, cpuCol, memCol, stringAlignNear)
		drawCol(pad+c1, c2, upText, downText, upCol, downCol, stringAlignFar)
	}
}

func clampToWorkArea(pos image.Point, w, h int, work image.Rectangle) image.Point {
	x, y := pos.X, pos.Y
	// Edge snap within 12px.
	const snap = 12
	if math.Abs(float64(x-work.Min.X)) <= snap {
		x = work.Min.X
	} else if math.Abs(float64(x+w-work.Max.X)) <= snap {
		x = work.Max.X - w
	}
	if math.Abs(float64(y-work.Min.Y)) <= snap {
		y = work.Min.Y
	} else if math.Abs(float64(y+h-work.Max.Y)) <= snap {
		y = work.Max.Y - h
	}
	if x < work.Min.X {
		x = work.Min.X
	}
	if y < work.Min.Y {
		y = work.Min.Y
	}
	if x+w > work.Max.X {
		x = work.Max.X - w
	}
	if y+h > work.Max.Y {
		y = work.Max.Y - h
	}
	return image.Pt(x, y)
}
