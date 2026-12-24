package main

import (
	"math"
	"strings"
	"testing"
	"time"
)

func TestDashboardPhasesAndEarnings(t *testing.T) {
	dir := t.TempDir()
	eng := NewDashboardEngine(dir)
	cfg := DefaultConfig()
	cfg.WorkStart = "09:00"
	cfg.WorkEnd = "18:00"
	cfg.LunchStart = "12:00"
	cfg.LunchEnd = "13:30"
	cfg.MonthlySalary = 15000
	cfg.WorkDaysPerMonth = 20
	cfg.ShowSalary = true
	cfg.PayDay = 15

	loc := time.Local

	// Regular workday Wednesday 2026-03-11
	before := time.Date(2026, 3, 11, 8, 30, 0, 0, loc)
	sBefore := eng.Snapshot(before, cfg, langZhHans)
	if !sBefore.IsWorkday || sBefore.Phase != "before_work" || sBefore.WorkProgress != 0 {
		t.Fatalf("unexpected before_work snapshot: %+v", sBefore)
	}
	if sBefore.DaysToPayday != 4 {
		t.Fatalf("expected 4 days to payday, got %d", sBefore.DaysToPayday)
	}
	if sBefore.DaysToWeekend != 3 {
		t.Fatalf("expected 3 days to weekend (Wed->Sat), got %d", sBefore.DaysToWeekend)
	}

	// Morning working 10:30 (1.5h / 7.5h = 0.2)
	morning := time.Date(2026, 3, 11, 10, 30, 0, 0, loc)
	sMorning := eng.Snapshot(morning, cfg, langZhHans)
	if sMorning.Phase != "working" {
		t.Fatalf("expected working, got %s", sMorning.Phase)
	}
	if math.Abs(sMorning.WorkProgress-0.2) > 0.001 {
		t.Fatalf("expected progress 0.2, got %f", sMorning.WorkProgress)
	}
	daily := 15000.0 / 20.0
	if math.Abs(sMorning.TodayEarned-daily*0.2) > 0.05 {
		t.Fatalf("expected today earned ~%.2f, got %.2f", daily*0.2, sMorning.TodayEarned)
	}
	if !strings.Contains(sMorning.CompactBarText, "距下班") || !strings.Contains(sMorning.CompactBarText, "¥") {
		t.Fatalf("unexpected compact bar text: %s", sMorning.CompactBarText)
	}

	// Hide salary mode
	cfgNoSal := cfg
	cfgNoSal.ShowSalary = false
	sHidden := eng.Snapshot(morning, cfgNoSal, langZhHans)
	if strings.Contains(sHidden.CompactBarText, "¥") {
		t.Fatalf("expected salary hidden in compact bar, got %s", sHidden.CompactBarText)
	}

	// Lunch 12:30 (3h / 7.5h = 0.4)
	lunch := time.Date(2026, 3, 11, 12, 30, 0, 0, loc)
	sLunch := eng.Snapshot(lunch, cfg, langZhHans)
	if sLunch.Phase != "lunch" {
		t.Fatalf("expected lunch, got %s", sLunch.Phase)
	}
	if math.Abs(sLunch.WorkProgress-0.4) > 0.001 {
		t.Fatalf("expected lunch progress 0.4, got %f", sLunch.WorkProgress)
	}

	// Afternoon 15:45 (3h + 2.25h = 5.25h / 7.5h = 0.7)
	afternoon := time.Date(2026, 3, 11, 15, 45, 0, 0, loc)
	sAfter := eng.Snapshot(afternoon, cfg, langZhHans)
	if sAfter.Phase != "working" || math.Abs(sAfter.WorkProgress-0.7) > 0.001 {
		t.Fatalf("expected working 0.7, got phase=%s progress=%f", sAfter.Phase, sAfter.WorkProgress)
	}

	// Off work 18:30
	off := time.Date(2026, 3, 11, 18, 30, 0, 0, loc)
	sOff := eng.Snapshot(off, cfg, langZhHans)
	if sOff.Phase != "after_work" || sOff.WorkProgress != 1 || sOff.OffWorkRemaining != 0 {
		t.Fatalf("unexpected after_work snapshot: %+v", sOff)
	}
}

func TestDashboardHolidaysAndSchedules(t *testing.T) {
	eng := NewDashboardEngine("")
	cfg := DefaultConfig()
	loc := time.Local

	// 2026-02-17 Spring Festival
	cny := time.Date(2026, 2, 17, 10, 0, 0, 0, loc)
	sCNY := eng.Snapshot(cny, cfg, langZhHans)
	if sCNY.Phase != "holiday" || sCNY.IsWorkday || sCNY.DaysToHoliday != 0 {
		t.Fatalf("expected Spring Festival holiday, got %+v", sCNY)
	}
	if !strings.Contains(sCNY.NextHolidayName, "春节") {
		t.Fatalf("expected 春节, got %s", sCNY.NextHolidayName)
	}

	// 2026-02-14 Saturday makeup workday
	makeup := time.Date(2026, 2, 14, 10, 0, 0, 0, loc)
	sMakeup := eng.Snapshot(makeup, cfg, langZhHans)
	if !sMakeup.IsWorkday || sMakeup.Phase != "working" {
		t.Fatalf("expected makeup workday, got %+v", sMakeup)
	}

	// Saturday schedules (2026-03-07 is ISO week 10 = even/big week, 2026-03-14 is week 11 = odd/small week)
	satEven := time.Date(2026, 3, 7, 10, 0, 0, 0, loc)
	satOdd := time.Date(2026, 3, 14, 10, 0, 0, 0, loc)

	cfgDouble := cfg
	cfgDouble.WorkSchedule = scheduleDouble
	if eng.Snapshot(satEven, cfgDouble, langZhHans).Phase != "weekend" {
		t.Fatalf("double schedule should rest on satEven")
	}

	cfgSingle := cfg
	cfgSingle.WorkSchedule = scheduleSingle
	if !eng.Snapshot(satEven, cfgSingle, langZhHans).IsWorkday {
		t.Fatalf("single schedule should work on Saturday")
	}

	cfgBS := cfg
	cfgBS.WorkSchedule = scheduleBigSmall
	if eng.Snapshot(satEven, cfgBS, langZhHans).IsWorkday {
		t.Fatalf("big_small schedule should rest on even ISO week Saturday")
	}
	if !eng.Snapshot(satOdd, cfgBS, langZhHans).IsWorkday {
		t.Fatalf("big_small schedule should work on odd ISO week Saturday")
	}
}

func TestDashboardSlackingTimerPersistence(t *testing.T) {
	dir := t.TempDir()
	eng := NewDashboardEngine(dir)
	cfg := DefaultConfig()

	t0 := time.Date(2026, 3, 11, 10, 0, 0, 0, time.Local)
	if !eng.ToggleSlacking(t0) {
		t.Fatalf("expected timer to become active")
	}
	t1 := t0.Add(90 * time.Second)
	snap := eng.Snapshot(t1, cfg, langZhHans)
	if !snap.SlackingActive || snap.TotalSlackingToday != 90*time.Second {
		t.Fatalf("expected 90s active slacking, got active=%v total=%v", snap.SlackingActive, snap.TotalSlackingToday)
	}
	eng.PauseSlacking(t1)

	// Reload in a fresh engine instance using today's date behavior
	todayNow := time.Now()
	eng2 := NewDashboardEngine(dir)
	if !eng2.ToggleSlacking(todayNow) {
		t.Fatalf("expected toggle on")
	}
	eng2.PauseSlacking(todayNow.Add(45 * time.Second))

	eng3 := NewDashboardEngine(dir)
	snap3 := eng3.Snapshot(todayNow.Add(50*time.Second), cfg, langZhHans)
	if snap3.SlackingActive {
		t.Fatalf("expected reloaded engine to start paused")
	}
	if snap3.TotalSlackingToday != 45*time.Second {
		t.Fatalf("expected 45s persisted, got %v", snap3.TotalSlackingToday)
	}

	eng3.ResetSlacking(todayNow)
	snap4 := eng3.Snapshot(todayNow, cfg, langZhHans)
	if snap4.TotalSlackingToday != 0 {
		t.Fatalf("expected 0 after reset, got %v", snap4.TotalSlackingToday)
	}
}

func TestDashboardCopyableCalendarAndReminders(t *testing.T) {
	eng := NewDashboardEngine("")
	cfg := DefaultConfig()
	cfg.WaterReminderMin = 30
	cfg.StandReminderMin = 60
	cfg.OffWorkAlertMin = 10

	now := time.Date(2026, 3, 11, 10, 0, 0, 0, time.Local)
	snap := eng.Snapshot(now, cfg, langEn)
	cal := eng.FormatCopyableCalendar(snap, cfg, langEn)
	if !strings.Contains(cal, "Daily Desk Calendar") || !strings.Contains(cal, snap.DailyQuote) {
		t.Fatalf("unexpected english calendar:\n%s", cal)
	}

	// First call initializes baseline silently.
	if _, _, _, ok := eng.CheckReminders(now, cfg, langZhHans); ok {
		t.Fatalf("expected first CheckReminders call to initialize baseline without firing")
	}
	// +31 min fires water reminder.
	id, _, _, ok := eng.CheckReminders(now.Add(31*time.Minute), cfg, langZhHans)
	if !ok || id != "moyu-water" {
		t.Fatalf("expected moyu-water, got ok=%v id=%s", ok, id)
	}
	// +5 min later nothing fires.
	if _, _, _, ok := eng.CheckReminders(now.Add(36*time.Minute), cfg, langZhHans); ok {
		t.Fatalf("expected no reminder after 5m")
	}

	// Off-work reminder fires once per day.
	nearOff := time.Date(2026, 3, 11, 17, 52, 0, 0, time.Local)
	id, _, _, ok = eng.CheckReminders(nearOff, cfg, langZhHans)
	if !ok || id != "moyu-offwork" {
		t.Fatalf("expected moyu-offwork, got ok=%v id=%s", ok, id)
	}
	if id2, _, _, ok2 := eng.CheckReminders(nearOff.Add(2*time.Minute), cfg, langZhHans); ok2 && id2 == "moyu-offwork" {
		t.Fatalf("expected off-work reminder not to repeat on the same day")
	}
}

func TestDashboardPaydayDecRolloverAndFebClamp(t *testing.T) {
	loc := time.Local
	// Dec 20 with payday 15 -> Jan 15 (26 days)
	d := calcDaysToPayday(time.Date(2026, 12, 20, 0, 0, 0, 0, loc), 15)
	if d != 26 {
		t.Fatalf("expected 26 days from Dec 20 to Jan 15, got %d", d)
	}
	// Feb 20 2026 with payday 31 -> clamped to Feb 28 (8 days)
	dFeb := calcDaysToPayday(time.Date(2026, 2, 20, 0, 0, 0, 0, loc), 31)
	if dFeb != 8 {
		t.Fatalf("expected 8 days from Feb 20 to Feb 28, got %d", dFeb)
	}
}
