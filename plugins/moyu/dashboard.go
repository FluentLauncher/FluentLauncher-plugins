package main

import (
	"encoding/json"
	"fmt"
	"math"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"
)

const moyuStatsFileName = "moyu_stats.json"

type slackingStats struct {
	Date           string `json:"date"`
	AccumulatedSec int64  `json:"accumulatedSec"`
}

type localizedText struct {
	zhHans string
	zhHant string
	en     string
}

func (lt localizedText) get(lang langCode) string {
	return tr(lang, lt.zhHans, lt.zhHant, lt.en)
}

type holidayEntry struct {
	start string // "YYYY-MM-DD"
	end   string // "YYYY-MM-DD" inclusive
	name  localizedText
}

// 2026~2027 中国主要法定节假日表（参考国务院历年安排及农历公历换算，2026 下半年与 2027 部分日期为预估区间）。
var chinaHolidays = []holidayEntry{
	// 2026
	{start: "2026-01-01", end: "2026-01-03", name: localizedText{"元旦", "元旦", "New Year's Day"}},
	{start: "2026-02-15", end: "2026-02-23", name: localizedText{"春节", "春節", "Spring Festival"}},
	{start: "2026-04-04", end: "2026-04-06", name: localizedText{"清明节", "清明節", "Qingming Festival"}},
	{start: "2026-05-01", end: "2026-05-05", name: localizedText{"劳动节", "勞動節", "Labor Day"}},
	{start: "2026-06-19", end: "2026-06-21", name: localizedText{"端午节", "端午節", "Dragon Boat Festival"}},
	{start: "2026-09-25", end: "2026-09-27", name: localizedText{"中秋节", "中秋節", "Mid-Autumn Festival"}},
	{start: "2026-10-01", end: "2026-10-07", name: localizedText{"国庆节", "國慶節", "National Day"}},
	// 2027
	{start: "2027-01-01", end: "2027-01-03", name: localizedText{"元旦", "元旦", "New Year's Day"}},
	{start: "2027-02-05", end: "2027-02-11", name: localizedText{"春节", "春節", "Spring Festival"}},
	{start: "2027-04-03", end: "2027-04-05", name: localizedText{"清明节", "清明節", "Qingming Festival"}},
	{start: "2027-05-01", end: "2027-05-05", name: localizedText{"劳动节", "勞動節", "Labor Day"}},
	{start: "2027-06-09", end: "2027-06-11", name: localizedText{"端午节", "端午節", "Dragon Boat Festival"}},
	{start: "2027-09-15", end: "2027-09-17", name: localizedText{"中秋节", "中秋節", "Mid-Autumn Festival"}},
	{start: "2027-10-01", end: "2027-10-07", name: localizedText{"国庆节", "國慶節", "National Day"}},
}

// 调休上班日（常规预估）。
var chinaMakeupWorkdays = map[string]bool{
	// 2026
	"2026-01-04": true,
	"2026-02-14": true,
	"2026-02-28": true,
	"2026-05-09": true,
	"2026-09-20": true,
	"2026-10-10": true,
	// 2027
	"2027-02-14": true,
	"2027-04-25": true,
	"2027-05-08": true,
	"2027-09-26": true,
	"2027-10-09": true,
}

var dailyQuotes = []localizedText{
	{"工作是为了更好的生活，适度发呆也是生产力。", "工作是為了更好的生活，適度發呆也是生產力。", "Work serves life. A brief mental reset counts as productivity."},
	{"老板赚的是剩余价值，我喝的这口温水才是纯粹幸福。", "老闆賺的是剩餘價值，我喝的這口溫水才是純粹幸福。", "The company gets output; I get this warm sip of water."},
	{"把大任务切成小块，然后优雅地先去接杯水。", "把大任務切成小塊，然後優雅地先去接杯水。", "Break big tasks into tiny pieces—starting with a water refill."},
	{"键盘敲得响不代表效率高，呼吸匀称才是长期主义。", "鍵盤敲得響不代表效率高，呼吸勻稱才是長期主義。", "Loud typing isn't throughput. Steady breathing is sustainability."},
	{"今天的 Bug 就留给今天的自己，明天的事明天再愁。", "今天的 Bug 就留給今天的自己，明天的事明天再愁。", "Handle today's bugs today; tomorrow can speak for itself."},
	{"抬头看二十秒窗外，眼睛会感谢你一整天。", "抬頭看二十秒窗外，眼睛會感謝你一整天。", "Look 20 feet away for 20 seconds. Your eyes will thank you."},
	{"工资是按月发的，快乐要按秒自己创造。", "工資是按月發的，快樂要按秒自己創造。", "Salary arrives monthly; joy is compounded second by second."},
	{"代码可以重构，颈椎可不行，记得起身活动一下。", "代碼可以重構，頸椎可不行，記得起身活動一下。", "Code can be refactored. Your neck cannot—stretch a bit."},
	{"午休是一天中最神圣的低功耗待机模式。", "午休是一天中最神聖的低功耗待機模式。", "Lunch break is the sacred low-power standby mode of the day."},
	{"慢一点没关系，只要下班时间准时到来。", "慢一點沒關係，只要下班時間準時到來。", "Going steady is fine—closing time arrives right on schedule."},
	{"别跟需求较劲，它自己明天可能就变了。", "別跟需求較勁，它自己明天可能就變了。", "Don't wrestle the spec too hard; it may evolve tomorrow anyway."},
	{"每一分钟认真发呆，都是对精神内耗的温柔反击。", "每一分鐘認真發呆，都是對精神內耗的溫柔反擊。", "Every calm pause is a gentle rebuttal to burnout."},
	{"喝够八杯水，顺便多走几趟茶水间。", "喝夠八杯水，順便多走幾趟茶水間。", "Stay hydrated—every refill doubles as a mini walk."},
	{"真正的资深工程师，都懂得在编译间隙放空三秒。", "真正的資深工程師，都懂得在編譯間隙放空三秒。", "Senior engineers know how to rest gracefully during builds."},
	{"今天没写完的 TODO，是给明天留下的希望。", "今天沒寫完的 TODO，是給明天留下的希望。", "Unfinished TODOs are just optimism scheduled for tomorrow."},
	{"心态稳住，天塌下来也有值班同学先看告警。", "心態穩住，天塌下來也有值班同學先看告警。", "Keep calm; breathe before chasing the next ping."},
	{"多笑一笑，连日志里的 WARN 都会顺眼不少。", "多笑一笑，連日誌裡的 WARN 都會順眼不少。", "A small smile makes even WARN logs look friendlier."},
	{"摸鱼不是偷懒，而是给大脑做垃圾回收。", "摸魚不是偷懶，而是給大腦做垃圾回收。", "Taking breaks isn't slacking—it's garbage collection for the brain."},
	{"下班的脚步声，是世界上最动听的异步回调。", "下班的腳步聲，是世界上最動聽的異步回調。", "Clock-out time is the sweetest async callback in existence."},
	{"偶尔划水，是为了下次冲刺时更有力气。", "偶爾劃水，是為了下次衝刺時更有力氣。", "Coasting briefly saves energy for the sprint that matters."},
	{"工作群消息已读不急，先深呼吸再组织语言。", "工作群訊息已讀不急，先深呼吸再組織語言。", "Read the chat, breathe once, then reply clearly."},
	{"日历往前翻一页，离周末和发薪日就又近了一步。", "日曆往前翻一頁，離週末和發薪日就又近了一步。", "One more page turned means one day closer to payday."},
	{"把肩膀放下来，下巴别绷着，你已经很努力了。", "把肩膀放下來，下巴別繃著，你已經很努力了。", "Drop your shoulders and unclench your jaw. You're doing fine."},
	{"留白让界面高级，也让你的一天更透气。", "留白讓介面高級，也讓你的一天更透氣。", "Whitespace makes UI elegant and your day breathable."},
}

// DashboardEngine computes work progress, earnings, holiday countdowns, slacking timer, and reminders.
type DashboardEngine struct {
	mu      sync.Mutex
	dataDir string

	stats            slackingStats
	slackingActive   bool
	slackingStart    time.Time
	lastWaterAt      time.Time
	lastStandAt      time.Time
	lastOffWorkDate  string
	remindersStarted bool
}

// NewDashboardEngine creates a dashboard engine and loads persisted today's stats if dataDir is provided.
func NewDashboardEngine(dataDir string) *DashboardEngine {
	e := &DashboardEngine{
		dataDir: strings.TrimSpace(dataDir),
	}
	e.loadLocked(time.Now())
	return e
}

// SetDataDir switches the persistence directory and reloads persisted stats.
func (e *DashboardEngine) SetDataDir(dir string) {
	e.mu.Lock()
	defer e.mu.Unlock()
	dir = strings.TrimSpace(dir)
	if dir == e.dataDir {
		return
	}
	e.dataDir = dir
	e.loadLocked(time.Now())
}

func (e *DashboardEngine) statsPathLocked() string {
	if e.dataDir == "" {
		return ""
	}
	return filepath.Join(e.dataDir, moyuStatsFileName)
}

func (e *DashboardEngine) loadLocked(now time.Time) {
	today := dateKey(now)
	p := e.statsPathLocked()
	if p == "" {
		e.rolloverLocked(now)
		return
	}
	raw, err := os.ReadFile(p)
	if err != nil {
		if e.stats.Date == "" {
			e.stats = slackingStats{Date: today}
		} else {
			e.rolloverLocked(now)
		}
		return
	}
	var loaded slackingStats
	if json.Unmarshal(raw, &loaded) != nil {
		e.stats = slackingStats{Date: today}
		return
	}
	if loaded.Date == today {
		if loaded.AccumulatedSec < 0 {
			loaded.AccumulatedSec = 0
		}
		e.stats = loaded
	} else {
		e.stats = slackingStats{Date: today}
	}
	// Reset active session flag on fresh load so overnight crashes don't inflate today's timer.
	e.slackingActive = false
	e.slackingStart = time.Time{}
}

func (e *DashboardEngine) saveLocked() {
	p := e.statsPathLocked()
	if p == "" {
		return
	}
	if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
		return
	}
	data, err := json.MarshalIndent(e.stats, "", "  ")
	if err != nil {
		return
	}
	tmp := p + ".tmp"
	if err := os.WriteFile(tmp, data, 0o644); err != nil {
		return
	}
	_ = os.Rename(tmp, p)
}

func (e *DashboardEngine) rolloverLocked(now time.Time) {
	today := dateKey(now)
	if e.stats.Date == today {
		return
	}
	e.stats = slackingStats{Date: today}
	if e.slackingActive {
		e.slackingStart = now
	}
}

// ToggleSlacking starts or pauses the paid slacking timer and returns the new active state.
func (e *DashboardEngine) ToggleSlacking(now time.Time) bool {
	e.mu.Lock()
	defer e.mu.Unlock()
	e.rolloverLocked(now)
	if e.slackingActive {
		e.pauseLocked(now)
		return false
	}
	e.slackingActive = true
	e.slackingStart = now
	return true
}

// PauseSlacking stops the active slacking timer and persists accumulated seconds for today.
func (e *DashboardEngine) PauseSlacking(now time.Time) {
	e.mu.Lock()
	defer e.mu.Unlock()
	e.rolloverLocked(now)
	e.pauseLocked(now)
}

func (e *DashboardEngine) pauseLocked(now time.Time) {
	if !e.slackingActive {
		return
	}
	if !e.slackingStart.IsZero() && now.After(e.slackingStart) {
		delta := int64(now.Sub(e.slackingStart).Seconds())
		e.stats.AccumulatedSec += delta
	}
	e.slackingActive = false
	e.slackingStart = time.Time{}
	e.saveLocked()
}

// ResetSlacking clears today's slacking stats and stops any active session.
func (e *DashboardEngine) ResetSlacking(now time.Time) {
	e.mu.Lock()
	defer e.mu.Unlock()
	e.stats = slackingStats{Date: dateKey(now)}
	e.slackingActive = false
	e.slackingStart = time.Time{}
	e.saveLocked()
}

// Snapshot computes a complete work/salary/holiday/slacking snapshot for the given moment and config.
func (e *DashboardEngine) Snapshot(now time.Time, cfg Config, lang langCode) DashboardSnapshot {
	cfg = cfg.Normalize()

	e.mu.Lock()
	e.rolloverLocked(now)
	active := e.slackingActive
	var sessionElapsed time.Duration
	if active && !e.slackingStart.IsZero() && now.After(e.slackingStart) {
		sessionElapsed = now.Sub(e.slackingStart)
	}
	totalSlacking := time.Duration(e.stats.AccumulatedSec)*time.Second + sessionElapsed
	e.mu.Unlock()

	loc := now.Location()
	today := time.Date(now.Year(), now.Month(), now.Day(), 0, 0, 0, 0, loc)

	curHoliday, isHoliday := findHolidayOn(today)
	isWork := isWorkday(today, cfg.WorkSchedule)

	startMin := parseHHMMMinutes(cfg.WorkStart, 9*60)
	endMin := parseHHMMMinutes(cfg.WorkEnd, 18*60)
	if endMin <= startMin {
		startMin, endMin = 9*60, 18*60
	}
	lunchStartMin := parseHHMMMinutes(cfg.LunchStart, 12*60)
	lunchEndMin := parseHHMMMinutes(cfg.LunchEnd, 13*60+30)
	hasLunch := lunchStartMin > startMin && lunchEndMin > lunchStartMin && lunchEndMin < endMin

	workStartAt := today.Add(time.Duration(startMin) * time.Minute)
	workEndAt := today.Add(time.Duration(endMin) * time.Minute)
	lunchStartAt := today.Add(time.Duration(lunchStartMin) * time.Minute)
	lunchEndAt := today.Add(time.Duration(lunchEndMin) * time.Minute)

	totalWorkSec := workEndAt.Sub(workStartAt).Seconds()
	if hasLunch {
		totalWorkSec -= lunchEndAt.Sub(lunchStartAt).Seconds()
	}
	if totalWorkSec <= 0 {
		totalWorkSec = 8 * 3600
	}

	dailySalary := 0.0
	if cfg.WorkDaysPerMonth > 0 {
		dailySalary = cfg.MonthlySalary / cfg.WorkDaysPerMonth
	}
	perSecond := dailySalary / totalWorkSec

	var phase string
	var phaseLabel string
	var offWorkRem time.Duration
	var lunchRem time.Duration
	var elapsedWorkSec float64
	var progress float64

	switch {
	case isHoliday:
		phase = "holiday"
		phaseLabel = fmt.Sprintf(tr(lang, "%s假期", "%s假期", "%s Holiday"), curHoliday.name.get(lang))
	case !isWork:
		phase = "weekend"
		phaseLabel = tr(lang, "周末休息", "週末休息", "Weekend")
	default:
		switch {
		case now.Before(workStartAt):
			phase = "before_work"
			phaseLabel = tr(lang, "待开工", "待開工", "Before Work")
			offWorkRem = workEndAt.Sub(now)
			if hasLunch {
				lunchRem = lunchStartAt.Sub(now)
			}
		case hasLunch && !now.Before(lunchStartAt) && now.Before(lunchEndAt):
			phase = "lunch"
			phaseLabel = tr(lang, "午休中", "午休中", "Lunch Break")
			offWorkRem = workEndAt.Sub(now)
			lunchRem = lunchEndAt.Sub(now)
			elapsedWorkSec = lunchStartAt.Sub(workStartAt).Seconds()
		case !now.Before(workEndAt):
			phase = "after_work"
			phaseLabel = tr(lang, "已下班", "已下班", "Off Work")
			elapsedWorkSec = totalWorkSec
		default:
			phase = "working"
			phaseLabel = tr(lang, "搬砖中", "搬磚中", "Working")
			offWorkRem = workEndAt.Sub(now)
			if hasLunch && now.Before(lunchStartAt) {
				lunchRem = lunchStartAt.Sub(now)
				elapsedWorkSec = now.Sub(workStartAt).Seconds()
			} else if hasLunch {
				elapsedWorkSec = lunchStartAt.Sub(workStartAt).Seconds() + now.Sub(lunchEndAt).Seconds()
			} else {
				elapsedWorkSec = now.Sub(workStartAt).Seconds()
			}
		}
		progress = clampFloat(elapsedWorkSec/totalWorkSec, 0, 1)
	}

	todayEarned := 0.0
	if isWork {
		todayEarned = elapsedWorkSec * perSecond
	}

	pastWorkdays := countPastWorkdaysInMonth(today, cfg.WorkSchedule)
	monthEarned := float64(pastWorkdays)*dailySalary + todayEarned

	daysToWeekend := calcDaysToWeekend(today, cfg.WorkSchedule)
	daysToPayday := calcDaysToPayday(today, cfg.PayDay)
	nextHolidayName, daysToHoliday := calcNextHoliday(today, lang)
	quote := pickDailyQuote(today, lang)

	snap := DashboardSnapshot{
		Now:                now,
		IsWorkday:          isWork,
		Phase:              phase,
		PhaseLabel:         phaseLabel,
		OffWorkRemaining:   offWorkRem,
		LunchRemaining:     lunchRem,
		WorkProgress:       progress,
		TodayEarned:        todayEarned,
		MonthEarned:        monthEarned,
		SalaryPerSecond:    perSecond,
		DaysToWeekend:      daysToWeekend,
		DaysToPayday:       daysToPayday,
		NextHolidayName:    nextHolidayName,
		DaysToHoliday:      daysToHoliday,
		CalendarDateLine:   formatDateLine(now, lang),
		DailyQuote:         quote,
		SlackingActive:     active,
		SlackingElapsed:    sessionElapsed,
		SlackingEarned:     sessionElapsed.Seconds() * perSecond,
		TotalSlackingToday: totalSlacking,
		TotalSlackingEarn:  totalSlacking.Seconds() * perSecond,
	}
	snap.CompactBarText = formatCompactBar(snap, cfg, lang)
	return snap
}

func formatCompactBar(s DashboardSnapshot, cfg Config, lang langCode) string {
	switch s.Phase {
	case "working":
		dur := formatHMS(s.OffWorkRemaining)
		if cfg.ShowSalary {
			return fmt.Sprintf(tr(lang, "距下班 %s · 已赚 ¥%.2f", "距下班 %s · 已賺 ¥%.2f", "Off %s · Earned ¥%.2f"), dur, s.TodayEarned)
		}
		return fmt.Sprintf(tr(lang, "距下班 %s · 进度 %d%%", "距下班 %s · 進度 %d%%", "Off %s · %d%%"), dur, int(math.Round(s.WorkProgress*100)))
	case "lunch":
		dur := formatHMS(s.OffWorkRemaining)
		if cfg.ShowSalary {
			return fmt.Sprintf(tr(lang, "午休中 · 距下班 %s · ¥%.2f", "午休中 · 距下班 %s · ¥%.2f", "Lunch · Off %s · ¥%.2f"), dur, s.TodayEarned)
		}
		return fmt.Sprintf(tr(lang, "午休中 · 距下班 %s", "午休中 · 距下班 %s", "Lunch · Off %s"), dur)
	case "before_work":
		return fmt.Sprintf(tr(lang, "待开工 · 距发薪 %d天", "待開工 · 距發薪 %d天", "Standby · Payday %dd"), s.DaysToPayday)
	case "after_work":
		if cfg.ShowSalary {
			return fmt.Sprintf(tr(lang, "已下班 · 今日 ¥%.2f", "已下班 · 今日 ¥%.2f", "Off work · ¥%.2f today"), s.TodayEarned)
		}
		return tr(lang, "已下班 · 好好休息", "已下班 · 好好休息", "Off work · Rest well")
	case "holiday":
		return fmt.Sprintf(tr(lang, "%s · 享受假期", "%s · 享受假期", "%s · Enjoy"), s.PhaseLabel)
	default:
		return fmt.Sprintf(tr(lang, "周末愉快 · 距发薪 %d天", "週末愉快 · 距發薪 %d天", "Weekend · Payday %dd"), s.DaysToPayday)
	}
}

// FormatCopyableCalendar formats a neat shareable slacking calendar suitable for group chats.
func (e *DashboardEngine) FormatCopyableCalendar(snap DashboardSnapshot, cfg Config, lang langCode) string {
	var b strings.Builder
	b.WriteString(tr(lang, "【摸鱼办 · 每日日历】\n", "【摸魚辦 · 每日日曆】\n", "[Daily Desk Calendar]\n"))
	b.WriteString(snap.CalendarDateLine)
	b.WriteString("\n")
	b.WriteString(fmt.Sprintf(tr(lang, "当前状态：%s\n", "目前狀態：%s\n", "Status: %s\n"), snap.PhaseLabel))

	if snap.IsWorkday {
		if snap.OffWorkRemaining > 0 {
			b.WriteString(fmt.Sprintf(tr(lang, "距下班：%s（进度 %d%%）\n", "距下班：%s（進度 %d%%）\n", "Off work in: %s (%d%%)\n"),
				formatHMS(snap.OffWorkRemaining), int(math.Round(snap.WorkProgress*100))))
		}
		if snap.Phase == "working" && snap.LunchRemaining > 0 {
			b.WriteString(fmt.Sprintf(tr(lang, "距午休：%s\n", "距午休：%s\n", "Lunch in: %s\n"), formatHMS(snap.LunchRemaining)))
		}
		if cfg.ShowSalary {
			b.WriteString(fmt.Sprintf(tr(lang, "今日已赚：¥%.2f · 本月累计：¥%.2f\n", "今日已賺：¥%.2f · 本月累計：¥%.2f\n", "Earned today: ¥%.2f · Month: ¥%.2f\n"),
				snap.TodayEarned, snap.MonthEarned))
		}
	}

	b.WriteString("──────────────────\n")
	b.WriteString(fmt.Sprintf(tr(lang, "距周末：%d 天\n", "距週末：%d 天\n", "Weekend in: %d day(s)\n"), snap.DaysToWeekend))
	b.WriteString(fmt.Sprintf(tr(lang, "距发薪日：%d 天\n", "距發薪日：%d 天\n", "Payday in: %d day(s)\n"), snap.DaysToPayday))
	if snap.NextHolidayName != "" {
		if snap.DaysToHoliday == 0 {
			b.WriteString(fmt.Sprintf(tr(lang, "当前节假日：%s\n", "目前節假日：%s\n", "Holiday: %s (today)\n"), snap.NextHolidayName))
		} else {
			b.WriteString(fmt.Sprintf(tr(lang, "距%s：%d 天\n", "距%s：%d 天\n", "%s in: %d day(s)\n"), snap.NextHolidayName, snap.DaysToHoliday))
		}
	}
	if snap.TotalSlackingToday > 0 {
		if cfg.ShowSalary {
			b.WriteString(fmt.Sprintf(tr(lang, "今日带薪摸鱼：%s（¥%.2f）\n", "今日帶薪摸魚：%s（¥%.2f）\n", "Break time today: %s (¥%.2f)\n"),
				formatHMS(snap.TotalSlackingToday), snap.TotalSlackingEarn))
		} else {
			b.WriteString(fmt.Sprintf(tr(lang, "今日带薪摸鱼：%s\n", "今日帶薪摸魚：%s\n", "Break time today: %s\n"),
				formatHMS(snap.TotalSlackingToday)))
		}
	}
	b.WriteString("──────────────────\n")
	b.WriteString(snap.DailyQuote)
	return b.String()
}

// CheckReminders checks off-work, water, and stand/eye-care reminders and returns at most one notification.
// The off-work reminder fires at most once per calendar day.
func (e *DashboardEngine) CheckReminders(now time.Time, cfg Config, lang langCode) (replaceID, title, message string, ok bool) {
	cfg = cfg.Normalize()

	e.mu.Lock()
	defer e.mu.Unlock()

	if !e.remindersStarted || now.Before(e.lastWaterAt) || now.Before(e.lastStandAt) {
		e.lastWaterAt = now
		e.lastStandAt = now
		e.remindersStarted = true
		return "", "", "", false
	}

	loc := now.Location()
	today := time.Date(now.Year(), now.Month(), now.Day(), 0, 0, 0, 0, loc)
	todayKey := dateKey(now)
	if !isWorkday(today, cfg.WorkSchedule) {
		e.lastWaterAt = now
		e.lastStandAt = now
		return "", "", "", false
	}

	startMin := parseHHMMMinutes(cfg.WorkStart, 9*60)
	endMin := parseHHMMMinutes(cfg.WorkEnd, 18*60)
	if endMin <= startMin {
		startMin, endMin = 9*60, 18*60
	}
	lunchStartMin := parseHHMMMinutes(cfg.LunchStart, 12*60)
	lunchEndMin := parseHHMMMinutes(cfg.LunchEnd, 13*60+30)
	hasLunch := lunchStartMin > startMin && lunchEndMin > lunchStartMin && lunchEndMin < endMin

	workStartAt := today.Add(time.Duration(startMin) * time.Minute)
	workEndAt := today.Add(time.Duration(endMin) * time.Minute)
	lunchStartAt := today.Add(time.Duration(lunchStartMin) * time.Minute)
	lunchEndAt := today.Add(time.Duration(lunchEndMin) * time.Minute)

	// 1. Off-work alert (at most once per day).
	if cfg.OffWorkAlertMin > 0 && e.lastOffWorkDate != todayKey {
		rem := workEndAt.Sub(now)
		if rem > 0 && rem <= time.Duration(cfg.OffWorkAlertMin)*time.Minute {
			e.lastOffWorkDate = todayKey
			mins := int(math.Ceil(rem.Minutes()))
			return "moyu-offwork",
				tr(lang, "快下班啦", "快下班啦", "Almost Off Work"),
				fmt.Sprintf(tr(lang, "距离下班还有约 %d 分钟，记得收尾保存、打卡下班！", "距離下班還有約 %d 分鐘，記得收尾保存、打卡下班！", "About %d min left before clock-out. Wrap up and save your work!"), mins),
				true
		}
	}

	inWorking := !now.Before(workStartAt) && now.Before(workEndAt) &&
		!(hasLunch && !now.Before(lunchStartAt) && now.Before(lunchEndAt))
	if !inWorking {
		e.lastWaterAt = now
		e.lastStandAt = now
		return "", "", "", false
	}

	// 2. Water reminder.
	if cfg.WaterReminderMin > 0 && now.Sub(e.lastWaterAt) >= time.Duration(cfg.WaterReminderMin)*time.Minute {
		e.lastWaterAt = now
		return "moyu-water",
			tr(lang, "喝水小提醒", "喝水小提醒", "Hydration Reminder"),
			fmt.Sprintf(tr(lang, "已经连续专注 %d 分钟了，起身喝口温水润润嗓子吧。", "已經連續專注 %d 分鐘了，起身喝口溫水潤潤嗓子吧。", "You've been focused for %d minutes. Time for a sip of water!"), cfg.WaterReminderMin),
			true
	}

	// 3. Stand / eye-care reminder.
	if cfg.StandReminderMin > 0 && now.Sub(e.lastStandAt) >= time.Duration(cfg.StandReminderMin)*time.Minute {
		e.lastStandAt = now
		return "moyu-stand",
			tr(lang, "护眼站立提醒", "護眼站立提醒", "Stand & Eye Break"),
			fmt.Sprintf(tr(lang, "久坐满 %d 分钟，远眺 20 秒并活动一下肩颈。", "久坐滿 %d 分鐘，遠眺 20 秒並活動一下肩頸。", "You've sat for %d minutes. Look far away for 20s and stretch."), cfg.StandReminderMin),
			true
	}

	return "", "", "", false
}

func dateKey(t time.Time) string {
	return t.Format("2006-01-02")
}

func findHolidayOn(day time.Time) (holidayEntry, bool) {
	k := dateKey(day)
	for _, h := range chinaHolidays {
		if k >= h.start && k <= h.end {
			return h, true
		}
	}
	return holidayEntry{}, false
}

func isWorkday(day time.Time, schedule string) bool {
	if _, ok := findHolidayOn(day); ok {
		return false
	}
	k := dateKey(day)
	if chinaMakeupWorkdays[k] {
		return true
	}
	switch day.Weekday() {
	case time.Sunday:
		return false
	case time.Saturday:
		switch schedule {
		case scheduleSingle:
			return true
		case scheduleBigSmall:
			_, week := day.ISOWeek()
			return week%2 == 1
		default:
			return false
		}
	default:
		return true
	}
}

func countPastWorkdaysInMonth(today time.Time, schedule string) int {
	count := 0
	for d := 1; d < today.Day(); d++ {
		day := time.Date(today.Year(), today.Month(), d, 0, 0, 0, 0, today.Location())
		if isWorkday(day, schedule) {
			count++
		}
	}
	return count
}

func calcDaysToWeekend(today time.Time, schedule string) int {
	if !isWorkday(today, schedule) {
		if _, ok := findHolidayOn(today); !ok {
			return 0
		}
	}
	for i := 1; i <= 14; i++ {
		d := today.AddDate(0, 0, i)
		if !isWorkday(d, schedule) {
			return i
		}
	}
	return 0
}

func daysInMonth(year int, month time.Month) int {
	return time.Date(year, month+1, 0, 0, 0, 0, 0, time.UTC).Day()
}

func calcDaysToPayday(today time.Time, payDay int) int {
	payDay = clampInt(payDay, 1, 31)
	curDay := payDay
	if max := daysInMonth(today.Year(), today.Month()); curDay > max {
		curDay = max
	}
	target := time.Date(today.Year(), today.Month(), curDay, 0, 0, 0, 0, today.Location())
	if target.Equal(today) {
		return 0
	}
	if target.After(today) {
		return int(math.Round(target.Sub(today).Hours() / 24))
	}
	var y int
	var m time.Month
	if today.Month() == time.December {
		y = today.Year() + 1
		m = time.January
	} else {
		y = today.Year()
		m = today.Month() + 1
	}
	nextDay := payDay
	if max := daysInMonth(y, m); nextDay > max {
		nextDay = max
	}
	nextTarget := time.Date(y, m, nextDay, 0, 0, 0, 0, today.Location())
	return int(math.Round(nextTarget.Sub(today).Hours() / 24))
}

func calcNextHoliday(today time.Time, lang langCode) (string, int) {
	if h, ok := findHolidayOn(today); ok {
		return h.name.get(lang), 0
	}
	todayKey := dateKey(today)
	for _, h := range chinaHolidays {
		if h.start > todayKey {
			t, err := time.ParseInLocation("2006-01-02", h.start, today.Location())
			if err != nil {
				continue
			}
			days := int(math.Round(t.Sub(today).Hours() / 24))
			if days < 0 {
				days = 0
			}
			return h.name.get(lang), days
		}
	}
	return "", 0
}

func pickDailyQuote(today time.Time, lang langCode) string {
	idx := (today.Year()*372 + int(today.Month())*31 + today.Day()) % len(dailyQuotes)
	if idx < 0 {
		idx = -idx
	}
	return dailyQuotes[idx].get(lang)
}

func formatDateLine(now time.Time, lang langCode) string {
	if lang == langEn {
		return now.Format("2006-01-02 Mon")
	}
	weekdaysZhHans := [...]string{"周日", "周一", "周二", "周三", "周四", "周五", "周六"}
	weekdaysZhHant := [...]string{"週日", "週一", "週二", "週三", "週四", "週五", "週六"}
	wd := weekdaysZhHans[now.Weekday()]
	if lang == langZhHant {
		wd = weekdaysZhHant[now.Weekday()]
	}
	return fmt.Sprintf("%d年%02d月%02d日 %s", now.Year(), now.Month(), now.Day(), wd)
}

func formatHMS(d time.Duration) string {
	if d < 0 {
		d = 0
	}
	total := int64(d.Seconds())
	h := total / 3600
	m := (total % 3600) / 60
	s := total % 60
	return fmt.Sprintf("%02d:%02d:%02d", h, m, s)
}
