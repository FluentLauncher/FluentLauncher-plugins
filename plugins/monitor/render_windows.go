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

func loadColor(pct, warnThreshold, alertThreshold float64, t pluginsdk.Theme, base uint32) uint32 {
	if pct >= alertThreshold {
		return t.Danger
	}
	warnAt := warnThreshold
	if warnAt <= 0 || warnAt >= alertThreshold {
		warnAt = min(alertThreshold*0.75, 65.0)
	}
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

func batteryStatusLabel(p PowerMetrics, str uiStrings) string {
	switch {
	case p.Charging:
		return fmt.Sprintf("%d%% · %s", p.Percent, str.Charging)
	case p.ACOnline && p.Percent >= 99:
		return fmt.Sprintf("%d%% · %s", p.Percent, str.Full)
	case p.ACOnline:
		return fmt.Sprintf("%d%% · %s", p.Percent, str.ACOnline)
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

func measureFloatSize(cfg Config, snap Snapshot, scale float64, str uiStrings) floatSize {
	eff := scale * clampFloat(cfg.FloatFontScale, 0.8, 1.4)
	switch cfg.FloatStyle {
	case StyleCompact:
		parts := compactSegments(cfg, snap, defaultPluginTheme(), str)
		totalChars := 0
		for _, p := range parts {
			totalChars += len([]rune(p.label)) + len([]rune(p.value)) + 2
		}
		if totalChars < 12 {
			totalChars = 12
		}
		w := dip(max(180, totalChars*8+len(parts)*12+16), eff)
		h := dip(34, eff)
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
		return floatSize{w: dip(248, eff), h: dip(hDip, eff)}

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
		return floatSize{w: dip(232, eff), h: dip(hDip, eff)}
	}
}

type compactSeg struct {
	label string
	value string
	color uint32
}

func compactSegments(cfg Config, snap Snapshot, t pluginsdk.Theme, str uiStrings) []compactSeg {
	var out []compactSeg
	downCol := resolveColor(cfg.ColorNetDown, colorNetDown)
	upCol := resolveColor(cfg.ColorNetUp, colorNetUp)
	if cfg.ShowCPU {
		val := fmt.Sprintf("%.0f%%", snap.CPU.UsagePercent)
		if cfg.ShowTemp && snap.Temp.HasCPUTemp {
			val += fmt.Sprintf(" %.0f°", snap.Temp.CPUTempC)
		}
		out = append(out, compactSeg{label: "CPU", value: val, color: loadColor(snap.CPU.UsagePercent, cfg.WarnThreshold, cfg.CPUAlertThreshold, t, resolveColor(cfg.ColorCPU, t.Text))})
	}
	if cfg.ShowMem {
		out = append(out, compactSeg{label: "MEM", value: fmt.Sprintf("%.0f%%", snap.Mem.UsagePercent), color: loadColor(snap.Mem.UsagePercent, cfg.WarnThreshold, cfg.MemAlertThreshold, t, resolveColor(cfg.ColorMem, t.Text))})
	}
	if cfg.ShowGPU && snap.GPU.Available {
		val := fmt.Sprintf("%.0f%%", snap.GPU.Primary.UsagePercent)
		if cfg.ShowTemp && snap.GPU.Primary.HasTemp {
			val += fmt.Sprintf(" %.0f°", snap.GPU.Primary.TempC)
		}
		out = append(out, compactSeg{label: "GPU", value: val, color: loadColor(snap.GPU.Primary.UsagePercent, cfg.WarnThreshold, cfg.CPUAlertThreshold, t, resolveColor(cfg.ColorGPU, t.Text))})
	}
	if cfg.ShowNet {
		out = append(out, compactSeg{label: "↓", value: FormatRateCompact(snap.Net.DownBps, cfg.NetUnit), color: downCol})
		out = append(out, compactSeg{label: "↑", value: FormatRateCompact(snap.Net.UpBps, cfg.NetUnit), color: upCol})
	}
	if cfg.ShowDisk {
		out = append(out, compactSeg{label: "IO", value: FormatRateCompact(snap.Disk.ReadBps+snap.Disk.WriteBps, NetUnitAuto)})
	}
	if cfg.ShowBattery && snap.Power.HasBattery {
		prefix := str.Battery
		if snap.Power.Charging {
			prefix = "⚡"
		}
		out = append(out, compactSeg{label: prefix, value: fmt.Sprintf("%d%%", snap.Power.Percent), color: batteryColor(snap.Power.Percent, t)})
	}
	if len(out) == 0 {
		out = append(out, compactSeg{label: "CPU", value: fmt.Sprintf("%.0f%%", snap.CPU.UsagePercent)})
	}
	return out
}

func renderFloatSurface(surf *layeredSurface, cfg Config, t pluginsdk.Theme, material string, snap Snapshot, cpuHist, gpuHist, netHist []float64, scale float64, str uiStrings) {
	if surf == nil {
		return
	}
	eff := scale * clampFloat(cfg.FloatFontScale, 0.8, 1.4)
	cv := surf.canvas()
	cv.clear()

	radius := float64(dip(int(max(6, t.Radius)), scale))
	if cfg.FloatStyle == StyleCompact {
		radius = float64(surf.h) * 0.45
	}
	fillAlpha := uint8(clampFloat(effectiveOpacity(t, cfg)*255.0, 28, 255))
	if material == "acrylic" {
		// Match Windows 11 native DWMWCP_ROUND (8 DIP) so border aligns seamlessly with hardware-rounded Acrylic.
		radius = float64(dip(8, scale))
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
			segs := compactSegments(cfg, snap, t, str)
			pad := float32(dip(10, eff))
			usableW := float32(surf.w) - pad*2
			slotW := usableW / float32(max(1, len(segs)))
			fontSize := dip(12, eff)
			for i, seg := range segs {
				x := pad + float32(i)*slotW
				text := seg.label + " " + seg.value
				if seg.label == "↓" || seg.label == "↑" || seg.label == "⚡" {
					text = seg.label + seg.value
				}
				col := t.Text
				if seg.color != 0 {
					col = seg.color
				}
				tp.draw(text, x, 0, slotW, float32(surf.h), fontSize, true, col, 255, stringAlignCenter)
			}
		}

	case StyleGraph:
		renderGraphBody(cv, surf, cfg, t, trackRGB, trackAlpha, snap, cpuHist, gpuHist, netHist, eff, str)

	default:
		renderCardBody(cv, surf, cfg, t, trackRGB, trackAlpha, snap, eff, str)
	}
}

func renderCardBody(cv *bgraCanvas, surf *layeredSurface, cfg Config, t pluginsdk.Theme, trackRGB uint32, trackAlpha uint8, snap Snapshot, scale float64, str uiStrings) {
	padX := dip(12, scale)
	innerW := surf.w - padX*2
	barH := max(4, dip(5, scale))

	cpuBase := resolveColor(cfg.ColorCPU, t.Accent)
	memBase := resolveColor(cfg.ColorMem, colorGoodGreen)
	gpuBase := resolveColor(cfg.ColorGPU, colorGPUTeal)
	downCol := resolveColor(cfg.ColorNetDown, colorNetDown)
	upCol := resolveColor(cfg.ColorNetUp, colorNetUp)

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
			label: str.CPU,
			right: right,
			pct:   snap.CPU.UsagePercent,
			color: loadColor(snap.CPU.UsagePercent, cfg.WarnThreshold, cfg.CPUAlertThreshold, t, cpuBase),
		})
	}
	if cfg.ShowMem {
		right := fmt.Sprintf("%.0f%% · %s/%s", snap.Mem.UsagePercent, FormatBytes(snap.Mem.UsedBytes), FormatBytes(snap.Mem.TotalBytes))
		rows = append(rows, barRow{
			label: str.Mem,
			right: right,
			pct:   snap.Mem.UsagePercent,
			color: loadColor(snap.Mem.UsagePercent, cfg.WarnThreshold, cfg.MemAlertThreshold, t, memBase),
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
			label: str.GPU,
			right: right,
			pct:   g.UsagePercent,
			color: loadColor(g.UsagePercent, cfg.WarnThreshold, cfg.CPUAlertThreshold, t, gpuBase),
		})
	}
	if cfg.ShowDisk {
		right := fmt.Sprintf("%s %s  %s %s", str.ReadShort, FormatRateCompact(snap.Disk.ReadBps, NetUnitAuto), str.WriteShort, FormatRateCompact(snap.Disk.WriteBps, NetUnitAuto))
		rows = append(rows, barRow{
			label: str.Disk,
			right: right,
			pct:   snap.Disk.ActivePct,
			color: loadColor(snap.Disk.ActivePct, cfg.WarnThreshold, 85, t, colorDiskPurple),
		})
	}
	if cfg.ShowBattery && snap.Power.HasBattery {
		rows = append(rows, barRow{
			label: str.Battery,
			right: batteryStatusLabel(snap.Power, str),
			pct:   float64(snap.Power.Percent),
			color: batteryColor(snap.Power.Percent, t),
		})
	}

	y := dip(30, scale)
	rowStep := dip(30, scale)
	for _, r := range rows {
		cv.drawProgressBar(padX, y+dip(18, scale), innerW, barH, r.pct, trackRGB, trackAlpha, r.color)
		y += rowStep
	}

	if cfg.ShowNet && len(rows) > 0 {
		cv.fillRoundedRect(padX, y+dip(2, scale), innerW, max(1, dip(1, scale)), 0, t.Border, 90)
	}

	tp := surf.beginText()
	if tp == nil {
		return
	}
	defer tp.end()

	titleFont := dip(11, scale)
	tp.draw(str.AppTitle, float32(padX), float32(dip(7, scale)), float32(innerW/2+dip(20, scale)), float32(dip(18, scale)), titleFont, true, t.TextMuted, 235, stringAlignNear)
	badge := ""
	if cfg.ClickThrough {
		badge = str.ClickThroughBadge
	} else if cfg.LockPosition {
		badge = str.LockedBadge
	} else if snap.GPU.Available && snap.GPU.Primary.HasPower && snap.GPU.Primary.PowerW >= 1 {
		badge = fmt.Sprintf("%.0fW", snap.GPU.Primary.PowerW)
	}
	if badge != "" {
		tp.draw(badge, float32(padX+innerW/2), float32(dip(7, scale)), float32(innerW/2), float32(dip(18, scale)), dip(10, scale), false, t.TextMuted, 210, stringAlignFar)
	}

	y = dip(30, scale)
	labelFont := dip(11, scale)
	valFont := dip(11, scale)
	for _, r := range rows {
		tp.draw(r.label, float32(padX), float32(y), float32(dip(50, scale)), float32(dip(16, scale)), labelFont, true, t.Text, 245, stringAlignNear)
		tp.draw(r.right, float32(padX+dip(46, scale)), float32(y), float32(innerW-dip(46, scale)), float32(dip(16, scale)), valFont, false, t.Text, 235, stringAlignFar)
		y += rowStep
	}

	if cfg.ShowNet {
		netY := y + dip(6, scale)
		halfW := float32(innerW) / 2
		tp.draw("↓ "+FormatRate(snap.Net.DownBps, cfg.NetUnit), float32(padX), float32(netY), halfW, float32(dip(16, scale)), dip(11, scale), true, downCol, 255, stringAlignNear)
		tp.draw("↑ "+FormatRate(snap.Net.UpBps, cfg.NetUnit), float32(padX)+halfW, float32(netY), halfW, float32(dip(16, scale)), dip(11, scale), true, upCol, 255, stringAlignFar)
		todayLine := fmt.Sprintf("%s ↓%s  ↑%s", str.Today, FormatBytes(snap.Net.TodayDownBytes), FormatBytes(snap.Net.TodayUpBytes))
		tp.draw(todayLine, float32(padX), float32(netY+dip(15, scale)), float32(innerW), float32(dip(14, scale)), dip(10, scale), false, t.TextMuted, 210, stringAlignNear)
		y += dip(36, scale)
	}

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
			extras = append(extras, fmt.Sprintf("%s %.0f", str.Fan, snap.Temp.CPUFanRPM))
		}
		tp.draw(strings.Join(extras, " · "), float32(padX), float32(y+dip(3, scale)), float32(innerW), float32(dip(16, scale)), dip(10, scale), false, tempColor(snap.Temp.CPUTempC, cfg.TempAlertThreshold, t), 220, stringAlignNear)
	}
}

func renderGraphBody(cv *bgraCanvas, surf *layeredSurface, cfg Config, t pluginsdk.Theme, trackRGB uint32, trackAlpha uint8, snap Snapshot, cpuHist, gpuHist, netHist []float64, scale float64, str uiStrings) {
	padX := dip(12, scale)
	innerW := surf.w - padX*2
	chartH := dip(26, scale)
	y := dip(30, scale)

	cpuBase := resolveColor(cfg.ColorCPU, t.Accent)
	memBase := resolveColor(cfg.ColorMem, colorGoodGreen)
	gpuBase := resolveColor(cfg.ColorGPU, colorGPUTeal)
	downCol := resolveColor(cfg.ColorNetDown, colorNetDown)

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
			label:  str.CPU,
			value:  val,
			series: cpuHist,
			maxVal: 100,
			color:  loadColor(snap.CPU.UsagePercent, cfg.WarnThreshold, cfg.CPUAlertThreshold, t, cpuBase),
		})
	}
	if cfg.ShowGPU && snap.GPU.Available {
		val := fmt.Sprintf("%.0f%%", snap.GPU.Primary.UsagePercent)
		if cfg.ShowTemp && snap.GPU.Primary.HasTemp {
			val += fmt.Sprintf(" · %.0f°C", snap.GPU.Primary.TempC)
		}
		charts = append(charts, chartRow{
			label:  str.GPU,
			value:  val,
			series: gpuHist,
			maxVal: 100,
			color:  loadColor(snap.GPU.Primary.UsagePercent, cfg.WarnThreshold, cfg.CPUAlertThreshold, t, gpuBase),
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
			label:  str.Net,
			value:  fmt.Sprintf("↓%s ↑%s", FormatRateCompact(snap.Net.DownBps, cfg.NetUnit), FormatRateCompact(snap.Net.UpBps, cfg.NetUnit)),
			series: netHist,
			maxVal: maxNet * 1.15,
			color:  downCol,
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
		cv.drawProgressBar(padX, y+dip(16, scale), innerW, barH, snap.Mem.UsagePercent, trackRGB, trackAlpha, loadColor(snap.Mem.UsagePercent, cfg.WarnThreshold, cfg.MemAlertThreshold, t, memBase))
		y += dip(26, scale)
	}
	if cfg.ShowDisk {
		cv.drawProgressBar(padX, y+dip(16, scale), innerW, barH, snap.Disk.ActivePct, trackRGB, trackAlpha, loadColor(snap.Disk.ActivePct, cfg.WarnThreshold, 85, t, colorDiskPurple))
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

	tp.draw(str.LiveGraphTitle, float32(padX), float32(dip(7, scale)), float32(innerW), float32(dip(18, scale)), dip(11, scale), true, t.TextMuted, 235, stringAlignNear)

	y = dip(30, scale)
	for _, ch := range charts {
		tp.draw(ch.label, float32(padX), float32(y), float32(dip(46, scale)), float32(dip(15, scale)), dip(11, scale), true, ch.color, 255, stringAlignNear)
		tp.draw(ch.value, float32(padX+dip(46, scale)), float32(y), float32(innerW-dip(46, scale)), float32(dip(15, scale)), dip(11, scale), false, t.Text, 240, stringAlignFar)
		y += dip(48, scale)
	}

	y = extraStartY
	if cfg.ShowMem {
		tp.draw(str.Mem, float32(padX), float32(y), float32(dip(48, scale)), float32(dip(15, scale)), dip(11, scale), true, t.Text, 245, stringAlignNear)
		tp.draw(fmt.Sprintf("%.0f%% · %s/%s", snap.Mem.UsagePercent, FormatBytes(snap.Mem.UsedBytes), FormatBytes(snap.Mem.TotalBytes)), float32(padX+dip(48, scale)), float32(y), float32(innerW-dip(48, scale)), float32(dip(15, scale)), dip(10, scale), false, t.TextMuted, 235, stringAlignFar)
		y += dip(26, scale)
	}
	if cfg.ShowDisk {
		tp.draw(str.Disk, float32(padX), float32(y), float32(dip(48, scale)), float32(dip(15, scale)), dip(11, scale), true, t.Text, 245, stringAlignNear)
		tp.draw(fmt.Sprintf("%s %s  %s %s", str.ReadShort, FormatRateCompact(snap.Disk.ReadBps, NetUnitAuto), str.WriteShort, FormatRateCompact(snap.Disk.WriteBps, NetUnitAuto)), float32(padX+dip(48, scale)), float32(y), float32(innerW-dip(48, scale)), float32(dip(15, scale)), dip(10, scale), false, t.TextMuted, 235, stringAlignFar)
		y += dip(26, scale)
	}
	if cfg.ShowBattery && snap.Power.HasBattery {
		tp.draw(str.Battery, float32(padX), float32(y), float32(dip(48, scale)), float32(dip(15, scale)), dip(11, scale), true, t.Text, 245, stringAlignNear)
		tp.draw(batteryStatusLabel(snap.Power, str), float32(padX+dip(48, scale)), float32(y), float32(innerW-dip(48, scale)), float32(dip(15, scale)), dip(10, scale), false, t.TextMuted, 235, stringAlignFar)
	}
}

// --- Dynamic Customizable Taskbar Layout ---

type taskbarColumn struct {
	topText   string
	botText   string
	topColor  uint32
	botColor  uint32
	widthDip  int
	singleRow bool
	align     int
}

func buildTaskbarColumns(cfg Config, tb taskbarLayout, snap Snapshot) []taskbarColumn {
	textMain := uint32(0xF5F5F5)
	textMuted := uint32(0xC8C8C8)
	downCol := colorNetDown
	upCol := colorNetUp
	dangerCol := uint32(0xFF6B6B)
	warnCol := colorWarnAmber
	if !tb.dark {
		textMain = 0x181818
		textMuted = 0x555555
		downCol = 0x0067C0
		upCol = 0xC05600
		dangerCol = 0xD13438
		warnCol = 0xB86E00
	}
	textMain = resolveColor(cfg.ColorTaskbarText, textMain)
	downCol = resolveColor(cfg.ColorNetDown, downCol)
	upCol = resolveColor(cfg.ColorNetUp, upCol)

	cpuCol := resolveColor(cfg.ColorCPU, textMain)
	if snap.CPU.UsagePercent >= cfg.CPUAlertThreshold {
		cpuCol = dangerCol
	} else if snap.CPU.UsagePercent >= cfg.WarnThreshold {
		cpuCol = warnCol
	}
	memCol := resolveColor(cfg.ColorMem, textMain)
	if snap.Mem.UsagePercent >= cfg.MemAlertThreshold {
		memCol = dangerCol
	} else if snap.Mem.UsagePercent >= cfg.WarnThreshold {
		memCol = warnCol
	}
	gpuCol := resolveColor(cfg.ColorGPU, textMain)
	if snap.GPU.Available {
		if snap.GPU.Primary.UsagePercent >= cfg.CPUAlertThreshold {
			gpuCol = dangerCol
		} else if snap.GPU.Primary.UsagePercent >= cfg.WarnThreshold {
			gpuCol = warnCol
		}
	}

	fontRatio := float64(clampFloat(float64(cfg.TaskbarFontSize), 9, 16)) / 11.0
	scaledW := func(base int) int { return int(math.Round(float64(base) * fontRatio)) }

	var cols []taskbarColumn

	// 1. CPU & Memory column
	if cfg.TaskbarShowCPU || cfg.TaskbarShowMem {
		cpuText := fmt.Sprintf("CPU %2.0f%%", snap.CPU.UsagePercent)
		memText := fmt.Sprintf("MEM %2.0f%%", snap.Mem.UsagePercent)
		if cfg.TaskbarShowCPU && cfg.TaskbarShowMem {
			cols = append(cols, taskbarColumn{
				topText: cpuText, botText: memText,
				topColor: cpuCol, botColor: memCol,
				widthDip: scaledW(60), align: stringAlignNear,
			})
		} else if cfg.TaskbarShowCPU {
			cols = append(cols, taskbarColumn{
				topText: cpuText, topColor: cpuCol,
				widthDip: scaledW(60), singleRow: true, align: stringAlignNear,
			})
		} else {
			cols = append(cols, taskbarColumn{
				topText: memText, topColor: memCol,
				widthDip: scaledW(60), singleRow: true, align: stringAlignNear,
			})
		}
	}

	// 2. GPU column (independent from temperature toggle)
	if cfg.TaskbarShowGPU {
		gpuText := "GPU --"
		if snap.GPU.Available {
			gpuText = fmt.Sprintf("GPU %2.0f%%", snap.GPU.Primary.UsagePercent)
		}
		if snap.GPU.Available && snap.GPU.Primary.VRAMTotal > 0 {
			cols = append(cols, taskbarColumn{
				topText: gpuText, botText: FormatBytes(snap.GPU.Primary.VRAMUsed),
				topColor: gpuCol, botColor: textMuted,
				widthDip: scaledW(62), align: stringAlignNear,
			})
		} else {
			cols = append(cols, taskbarColumn{
				topText: gpuText, topColor: gpuCol,
				widthDip: scaledW(62), singleRow: true, align: stringAlignNear,
			})
		}
	}

	// 3. Temperature column (independent from GPU toggle; always shows both CPU & GPU temps when available)
	if cfg.TaskbarShowTemp {
		tbTempCol := func(tempC float64) uint32 {
			if tempC >= cfg.TempAlertThreshold {
				return dangerCol
			}
			if tempC >= cfg.TempAlertThreshold-10 {
				return warnCol
			}
			return textMain
		}
		switch {
		case snap.Temp.HasCPUTemp && snap.Temp.HasGPUTemp:
			cols = append(cols, taskbarColumn{
				topText:  fmt.Sprintf("C %.0f°C", snap.Temp.CPUTempC),
				botText:  fmt.Sprintf("G %.0f°C", snap.Temp.GPUTempC),
				topColor: tbTempCol(snap.Temp.CPUTempC),
				botColor: tbTempCol(snap.Temp.GPUTempC),
				widthDip: scaledW(50), align: stringAlignNear,
			})
		case snap.Temp.HasCPUTemp:
			cols = append(cols, taskbarColumn{
				topText:   fmt.Sprintf("C %.0f°C", snap.Temp.CPUTempC),
				topColor:  tbTempCol(snap.Temp.CPUTempC),
				widthDip:  scaledW(50),
				singleRow: true,
				align:     stringAlignNear,
			})
		case snap.Temp.HasGPUTemp:
			cols = append(cols, taskbarColumn{
				topText:   fmt.Sprintf("G %.0f°C", snap.Temp.GPUTempC),
				topColor:  tbTempCol(snap.Temp.GPUTempC),
				widthDip:  scaledW(50),
				singleRow: true,
				align:     stringAlignNear,
			})
		default:
			cols = append(cols, taskbarColumn{
				topText:   "--°C",
				topColor:  textMuted,
				widthDip:  scaledW(42),
				singleRow: true,
				align:     stringAlignNear,
			})
		}
	}

	// 3. Network speed column (tightly fitted, customizable up/down order & colors!)
	if cfg.TaskbarShowNet {
		upText := "↑ " + FormatRate(snap.Net.UpBps, cfg.NetUnit)
		downText := "↓ " + FormatRate(snap.Net.DownBps, cfg.NetUnit)
		topT, botT := upText, downText
		topC, botC := upCol, downCol
		if cfg.TaskbarNetOrder == NetOrderDownTop {
			topT, botT = downText, upText
			topC, botC = downCol, upCol
		}
		cols = append(cols, taskbarColumn{
			topText: topT, botText: botT,
			topColor: topC, botColor: botC,
			widthDip: scaledW(70), align: stringAlignNear,
		})
	}

	// Fallback: never render an empty invisible strip if user toggled everything off.
	if len(cols) == 0 {
		cols = append(cols, taskbarColumn{
			topText: "↑ " + FormatRate(snap.Net.UpBps, cfg.NetUnit),
			botText: "↓ " + FormatRate(snap.Net.DownBps, cfg.NetUnit),
			topColor: upCol, botColor: downCol,
			widthDip: scaledW(70), align: stringAlignNear,
		})
	}
	return cols
}

func measureTaskbarSize(cfg Config, tb taskbarLayout, snap Snapshot) (w, h int) {
	scale := max(1.0, tb.scale)
	h = max(dip(34, scale), tb.barRect.Dy()-dip(4, scale))
	if h > tb.barRect.Dy() {
		h = tb.barRect.Dy()
	}
	cols := buildTaskbarColumns(cfg, tb, snap)
	padX := dip(6, scale)
	gap := dip(cfg.TaskbarItemGap, scale)
	totalW := padX * 2
	for i, c := range cols {
		totalW += dip(c.widthDip, scale)
		if i > 0 {
			totalW += gap
		}
	}
	return totalW, h
}

func renderTaskbarSurface(surf *layeredSurface, cfg Config, tb taskbarLayout, snap Snapshot) {
	if surf == nil {
		return
	}
	cv := surf.canvas()
	cv.clear()

	scale := max(1.0, tb.scale)
	// Alpha=1 hit-test backdrop keeps hover & right-click reliable across the entire taskbar strip while looking 100% transparent.
	bgRGB := uint32(0x1E1E1E)
	if !tb.dark {
		bgRGB = 0xF5F5F5
	}
	cv.fillRoundedRect(0, 0, surf.w, surf.h, float64(dip(6, scale)), bgRGB, 1)

	tp := surf.beginText()
	if tp == nil {
		return
	}
	defer tp.end()

	cols := buildTaskbarColumns(cfg, tb, snap)
	fontSize := dip(cfg.TaskbarFontSize, scale)
	rowH := float32(surf.h) / 2.0
	x := float32(dip(6, scale))
	gap := float32(dip(cfg.TaskbarItemGap, scale))

	for i, col := range cols {
		if i > 0 {
			x += gap
		}
		cw := float32(dip(col.widthDip, scale))
		if col.singleRow {
			tp.draw(col.topText, x, 0, cw, float32(surf.h), fontSize, true, col.topColor, 255, col.align)
		} else {
			tp.draw(col.topText, x, float32(dip(1, scale)), cw, rowH-float32(dip(1, scale)), fontSize, true, col.topColor, 255, col.align)
			tp.draw(col.botText, x, rowH-float32(dip(1, scale)), cw, rowH-float32(dip(1, scale)), fontSize, true, col.botColor, 255, col.align)
		}
		x += cw
	}
}

// --- TrafficMonitor-Style Taskbar Hover Detailed Flyout ---

type flyoutLayout struct {
	barCount  int
	showNet   bool
	showInfo  bool
	showProcs bool
	procLines int
	infoParts []string

	div1Dip  int // < 0 means hidden
	netDip   int
	infoDip  int
	div2Dip  int // < 0 means hidden
	procDip  int
	totalDip int
}

func computeFlyoutLayout(cfg Config, snap Snapshot, str uiStrings) flyoutLayout {
	var ly flyoutLayout
	ly.div1Dip = -1
	ly.div2Dip = -1

	if cfg.FlyoutShowCPU {
		ly.barCount++
	}
	if cfg.FlyoutShowMem {
		ly.barCount++
	}
	if cfg.FlyoutShowGPU && snap.GPU.Available {
		ly.barCount++
	}
	if cfg.FlyoutShowDisk {
		ly.barCount++
	}
	if cfg.FlyoutShowBattery && snap.Power.HasBattery {
		ly.barCount++
	}

	ly.showNet = cfg.FlyoutShowNet
	if cfg.FlyoutShowTemp {
		if cfg.FlyoutShowGPU && snap.GPU.Available && snap.GPU.Primary.Name != "" {
			ly.infoParts = append(ly.infoParts, snap.GPU.Primary.Name)
		}
		if snap.Temp.HasNVMeTemp {
			ly.infoParts = append(ly.infoParts, fmt.Sprintf("SSD %.0f°C", snap.Temp.NVMeTempC))
		}
		if snap.Temp.HasCPUFan {
			ly.infoParts = append(ly.infoParts, fmt.Sprintf("%s %.0f", str.Fan, snap.Temp.CPUFanRPM))
		}
		ly.showInfo = len(ly.infoParts) > 0
	}
	ly.showProcs = cfg.FlyoutShowProcs
	if ly.showProcs {
		ly.procLines = min(3, len(snap.TopCPU))
		if ly.procLines < 1 {
			ly.procLines = 1
		}
	}

	y := 30 // Header
	y += ly.barCount * 30

	hasMiddle := ly.showNet || ly.showInfo
	if ly.barCount > 0 && hasMiddle {
		ly.div1Dip = y + 2
		y += 6
	}
	if ly.showNet {
		ly.netDip = y
		y += 36
	}
	if ly.showInfo {
		ly.infoDip = y
		y += 20
	}
	if ly.showProcs {
		if ly.barCount > 0 || hasMiddle {
			ly.div2Dip = y + 2
			y += 8
		}
		ly.procDip = y
		y += 17 + ly.procLines*16
	}

	ly.totalDip = y + 10
	return ly
}

func measureFlyoutSize(cfg Config, snap Snapshot, scale float64, str uiStrings) floatSize {
	ly := computeFlyoutLayout(cfg, snap, str)
	return floatSize{w: dip(274, scale), h: dip(ly.totalDip, scale)}
}

func renderFlyoutSurface(surf *layeredSurface, cfg Config, t pluginsdk.Theme, material string, snap Snapshot, scale float64, str uiStrings) {
	if surf == nil {
		return
	}
	cv := surf.canvas()
	cv.clear()

	radius := float64(dip(int(max(8, t.Radius)), scale))
	fillAlpha := uint8(clampFloat(effectiveOpacity(t, cfg)*255.0, 195, 245))
	if material == "acrylic" {
		// Match Windows 11 native DWMWCP_ROUND (8 DIP) so border aligns seamlessly with hardware-rounded Acrylic.
		radius = float64(dip(8, scale))
		fillAlpha = 36
	}
	borderAlpha := uint8(150)
	if !t.Dark {
		borderAlpha = 180
	}
	var gradEnd *uint32
	if cfg.FollowHostTheme && t.GradientEnd != nil && material != "acrylic" {
		gradEnd = t.GradientEnd
	}
	cv.fillRoundedPlate(0, 0, surf.w, surf.h, radius, t.Background, gradEnd, fillAlpha, t.Border, borderAlpha)

	padX := dip(13, scale)
	innerW := surf.w - padX*2
	barH := max(4, dip(5, scale))
	trackAlpha := uint8(55)
	if !t.Dark {
		trackAlpha = 40
	}

	cpuBase := resolveColor(cfg.ColorCPU, t.Accent)
	memBase := resolveColor(cfg.ColorMem, colorGoodGreen)
	gpuBase := resolveColor(cfg.ColorGPU, colorGPUTeal)
	downCol := resolveColor(cfg.ColorNetDown, colorNetDown)
	upCol := resolveColor(cfg.ColorNetUp, colorNetUp)

	type row struct {
		label string
		right string
		pct   float64
		color uint32
	}
	var rows []row
	if cfg.FlyoutShowCPU {
		cpuR := fmt.Sprintf("%.0f%%", snap.CPU.UsagePercent)
		if snap.CPU.CurrentMHz > 0 {
			cpuR += " · " + FormatGHz(snap.CPU.CurrentMHz)
		}
		if cfg.FlyoutShowTemp {
			if snap.Temp.HasCPUTemp {
				cpuR += fmt.Sprintf(" · %.0f°C", snap.Temp.CPUTempC)
			}
			if snap.Temp.HasCPUPower && snap.Temp.CPUPowerW >= 1 {
				cpuR += fmt.Sprintf(" · %.0fW", snap.Temp.CPUPowerW)
			}
		}
		rows = append(rows, row{str.CPU, cpuR, snap.CPU.UsagePercent, loadColor(snap.CPU.UsagePercent, cfg.WarnThreshold, cfg.CPUAlertThreshold, t, cpuBase)})
	}

	if cfg.FlyoutShowMem {
		memR := fmt.Sprintf("%.0f%% · %s / %s", snap.Mem.UsagePercent, FormatBytes(snap.Mem.UsedBytes), FormatBytes(snap.Mem.TotalBytes))
		rows = append(rows, row{str.Mem, memR, snap.Mem.UsagePercent, loadColor(snap.Mem.UsagePercent, cfg.WarnThreshold, cfg.MemAlertThreshold, t, memBase)})
	}

	if cfg.FlyoutShowGPU && snap.GPU.Available {
		g := snap.GPU.Primary
		gpuR := fmt.Sprintf("%.0f%%", g.UsagePercent)
		if g.VRAMTotal > 0 {
			gpuR += fmt.Sprintf(" · %s/%s", FormatBytes(g.VRAMUsed), FormatBytes(g.VRAMTotal))
		}
		if cfg.FlyoutShowTemp {
			if g.HasTemp {
				gpuR += fmt.Sprintf(" · %.0f°C", g.TempC)
			}
			if g.HasPower && g.PowerW >= 1 {
				gpuR += fmt.Sprintf(" · %.0fW", g.PowerW)
			}
		}
		rows = append(rows, row{str.GPU, gpuR, g.UsagePercent, loadColor(g.UsagePercent, cfg.WarnThreshold, cfg.CPUAlertThreshold, t, gpuBase)})
	}

	if cfg.FlyoutShowDisk {
		diskR := fmt.Sprintf("%s %s  %s %s", str.ReadShort, FormatRateCompact(snap.Disk.ReadBps, NetUnitAuto), str.WriteShort, FormatRateCompact(snap.Disk.WriteBps, NetUnitAuto))
		if len(snap.Disk.Drives) > 0 {
			d0 := snap.Disk.Drives[0]
			diskR += fmt.Sprintf(" · %s %s %s", d0.Letter, str.DiskFreeLabel, FormatBytes(d0.FreeBytes))
		}
		rows = append(rows, row{str.Disk, diskR, snap.Disk.ActivePct, loadColor(snap.Disk.ActivePct, cfg.WarnThreshold, 85, t, colorDiskPurple)})
	}

	if cfg.FlyoutShowBattery && snap.Power.HasBattery {
		rows = append(rows, row{str.Battery, batteryStatusLabel(snap.Power, str), float64(snap.Power.Percent), batteryColor(snap.Power.Percent, t)})
	}

	ly := computeFlyoutLayout(cfg, snap, str)

	y := dip(30, scale)
	rowStep := dip(30, scale)
	for _, r := range rows {
		cv.drawProgressBar(padX, y+dip(18, scale), innerW, barH, r.pct, t.Border, trackAlpha, r.color)
		y += rowStep
	}

	if ly.div1Dip >= 0 {
		cv.fillRoundedRect(padX, dip(ly.div1Dip, scale), innerW, max(1, dip(1, scale)), 0, t.Border, 90)
	}
	if ly.div2Dip >= 0 {
		cv.fillRoundedRect(padX, dip(ly.div2Dip, scale), innerW, max(1, dip(1, scale)), 0, t.Border, 90)
	}

	tp := surf.beginText()
	if tp == nil {
		return
	}
	defer tp.end()

	// Header
	tp.draw(str.DetailFlyoutTitle, float32(padX), float32(dip(7, scale)), float32(innerW/2), float32(dip(18, scale)), dip(11, scale), true, t.Text, 245, stringAlignNear)
	tp.draw(FormatUptime(snap.Uptime), float32(padX+innerW/2), float32(dip(7, scale)), float32(innerW/2), float32(dip(18, scale)), dip(10, scale), false, t.TextMuted, 220, stringAlignFar)

	// Metric rows
	y = dip(30, scale)
	for _, r := range rows {
		tp.draw(r.label, float32(padX), float32(y), float32(dip(48, scale)), float32(dip(16, scale)), dip(11, scale), true, t.Text, 245, stringAlignNear)
		tp.draw(r.right, float32(padX+dip(44, scale)), float32(y), float32(innerW-dip(44, scale)), float32(dip(16, scale)), dip(10, scale), false, t.Text, 235, stringAlignFar)
		y += rowStep
	}

	// Network summary
	if ly.showNet {
		netY := dip(ly.netDip, scale)
		halfW := float32(innerW) / 2
		tp.draw("↓ "+FormatRate(snap.Net.DownBps, cfg.NetUnit), float32(padX), float32(netY), halfW, float32(dip(16, scale)), dip(11, scale), true, downCol, 255, stringAlignNear)
		tp.draw("↑ "+FormatRate(snap.Net.UpBps, cfg.NetUnit), float32(padX)+halfW, float32(netY), halfW, float32(dip(16, scale)), dip(11, scale), true, upCol, 255, stringAlignFar)
		todayLine := fmt.Sprintf("%s ↓%s  ↑%s", str.Today, FormatBytes(snap.Net.TodayDownBytes), FormatBytes(snap.Net.TodayUpBytes))
		if snap.Net.ActiveAdapter != "" {
			todayLine += " · " + snap.Net.ActiveAdapter
		}
		tp.draw(todayLine, float32(padX), float32(netY+dip(16, scale)), float32(innerW), float32(dip(15, scale)), dip(10, scale), false, t.TextMuted, 215, stringAlignNear)
	}

	// Extra hardware info line
	if ly.showInfo {
		tp.draw(strings.Join(ly.infoParts, " · "), float32(padX), float32(dip(ly.infoDip, scale)), float32(innerW), float32(dip(16, scale)), dip(10, scale), false, t.TextMuted, 210, stringAlignNear)
	}

	// Top 3 processes
	if ly.showProcs {
		procY := dip(ly.procDip, scale)
		tp.draw(str.TopProcsTitle, float32(padX), float32(procY), float32(innerW), float32(dip(15, scale)), dip(10, scale), true, t.TextMuted, 230, stringAlignNear)
		procY += dip(17, scale)
		maxProcs := min(3, len(snap.TopCPU))
		if maxProcs == 0 {
			tp.draw("...", float32(padX), float32(procY), float32(innerW), float32(dip(15, scale)), dip(10, scale), false, t.TextMuted, 200, stringAlignNear)
		} else {
			for i := range maxProcs {
				p := snap.TopCPU[i]
				tp.draw(p.Name, float32(padX), float32(procY), float32(innerW-dip(106, scale)), float32(dip(15, scale)), dip(10, scale), false, t.Text, 235, stringAlignNear)
				stat := fmt.Sprintf("%4.1f%%  %s", p.CPUPercent, FormatBytes(p.MemBytes))
				tp.draw(stat, float32(padX+innerW-dip(106, scale)), float32(procY), float32(dip(106, scale)), float32(dip(15, scale)), dip(10, scale), false, t.TextMuted, 230, stringAlignFar)
				procY += dip(16, scale)
			}
		}
	}
}

func clampToWorkArea(pos image.Point, w, h int, work image.Rectangle) image.Point {
	x, y := pos.X, pos.Y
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
