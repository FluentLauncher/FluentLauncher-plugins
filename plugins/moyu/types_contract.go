package main

import (
	"context"
	"time"

	"github.com/FluentLauncher/FluentLauncher-plugins/sdk"
)

// Shared view IDs and hub tab IDs across handler, views, settings_view, and desktop UI.
const (
	viewIDHub       = "moyu-hub"
	viewIDReader    = "moyu-reader"
	viewIDReaderTOC = "moyu-reader-toc"
	viewIDSettings  = "settings"

	hubTabDashboard = "dashboard"
	hubTabReader    = "reader"
	hubTabFeeds     = "feeds"
	hubTabGames     = "games"
)

// DashboardSnapshot represents the computed work/salary/holiday snapshot at a point in time.
type DashboardSnapshot struct {
	Now                time.Time
	IsWorkday          bool
	Phase              string // "before_work", "working", "lunch", "after_work", "weekend", "holiday"
	PhaseLabel         string
	OffWorkRemaining   time.Duration
	LunchRemaining     time.Duration
	WorkProgress       float64 // 0..1
	TodayEarned        float64
	MonthEarned        float64
	SalaryPerSecond    float64
	DaysToWeekend      int
	DaysToPayday       int
	NextHolidayName    string
	DaysToHoliday      int
	CalendarDateLine   string
	DailyQuote         string
	SlackingActive     bool
	SlackingElapsed    time.Duration
	SlackingEarned     float64
	TotalSlackingToday time.Duration
	TotalSlackingEarn  float64
	CompactBarText     string
}

// BookMeta describes one imported or built-in book in the reader bookshelf.
type BookMeta struct {
	ID             string    `json:"id"`
	Title          string    `json:"title"`
	Path           string    `json:"path,omitempty"`
	Format         string    `json:"format"` // "builtin", "txt", "md", "epub"
	TotalChars     int       `json:"totalChars"`
	CurrentOffset  int       `json:"currentOffset"`
	ChapterCount   int       `json:"chapterCount"`
	CurrentChapter int       `json:"currentChapter"`
	UpdatedAt      time.Time `json:"updatedAt"`
}

// ChapterInfo describes one detected chapter heading in a book.
type ChapterInfo struct {
	Index  int    `json:"index"`
	Title  string `json:"title"`
	Offset int    `json:"offset"` // rune offset
}

// ReaderPage is the rendered current slice of a book for both hub view and stealth floating bar.
type ReaderPage struct {
	BookID       string
	BookTitle    string
	ChapterTitle string
	ChapterIndex int
	ChapterCount int
	Offset       int
	TotalRunes   int
	ProgressPct  float64
	Lines        []string // lines sized for floating bar / quick display
	DetailText   string   // richer excerpt for the hub reader view
	BarPlain     string   // single-line plain text
	BarDisguised string   // formatted according to floatStyle ("transparent", "code_log", "card")
}

// SearchHit represents one full-text search match inside the active book.
type SearchHit struct {
	Offset  int
	Snippet string
}

// FeedSourceID identifies a built-in or custom light news feed.
const (
	feedSourceHN     = "hn"
	feedSourceV2EX   = "v2ex"
	feedSourceCustom = "custom"
)

// FeedItem represents one text-first news or RSS entry.
type FeedItem struct {
	ID          string
	Source      string
	Title       string
	Summary     string
	URL         string
	Meta        string
	PublishedAt time.Time
}

// DesktopContent carries the latest text rendered by the native floating bar and taskbar bar.
type DesktopContent struct {
	Lines       []string // 1..4 lines for floating bar
	TaskbarText string   // concise single-line text for taskbar strip
	Subtitle    string   // optional small progress/status tag
	Mode        string   // reader / countdown / feed
	Disguised   bool
}

// DesktopCallbacks bridges native Win32 floating/taskbar bar interactions back to the plugin handler.
type DesktopCallbacks struct {
	OnNextPage       func()
	OnPrevPage       func()
	OnNextChapter    func()
	OnPrevChapter    func()
	OnBossKey        func()
	OnCycleStyle     func()
	OnCycleMode      func()
	OnToggleSetting  func(key string, value any)
	OnOpenView       func(hwnd uintptr, viewID string)
	OnOpenReaderTOC  func(hwnd uintptr)
	OnAutoHideChange func(hidden bool, reason string)
}

// DesktopController is implemented by desktop_windows.go on Windows and stubbed in desktop_other.go.
type DesktopController interface {
	ApplyConfig(cfg Config)
	SetTheme(theme pluginsdk.Theme)
	SetLang(lang langCode)
	SetDataDir(dir string)
	SetContent(content DesktopContent)
	SetBossHidden(hidden bool)
	SetHasViews(v bool)
	HasActivity() bool
	IsBossHidden() bool
	IsAutoHidden() bool
	Close()
}

// Module contracts so parallel workers share exact constructor & method signatures:
//
//  1. dashboard.go (worker-core):
//     type DashboardEngine struct { ... }
//     func NewDashboardEngine(dataDir string) *DashboardEngine
//     func (e *DashboardEngine) SetDataDir(dir string)
//     func (e *DashboardEngine) Snapshot(now time.Time, cfg Config, lang langCode) DashboardSnapshot
//     func (e *DashboardEngine) ToggleSlacking(now time.Time) bool
//     func (e *DashboardEngine) PauseSlacking(now time.Time)
//     func (e *DashboardEngine) ResetSlacking(now time.Time)
//     func (e *DashboardEngine) FormatCopyableCalendar(snap DashboardSnapshot, cfg Config, lang langCode) string
//     func (e *DashboardEngine) CheckReminders(now time.Time, cfg Config, lang langCode) (replaceID, title, message string, ok bool)
//
//  2. feeds.go (worker-core):
//     type FeedManager struct { ... }
//     func NewFeedManager() *FeedManager
//     func (m *FeedManager) Fetch(ctx context.Context, source string, cfg Config, force bool) ([]FeedItem, error)
//     func (m *FeedManager) Cached(source string) ([]FeedItem, time.Time)
//     func (m *FeedManager) CurrentTicker(source string, step int) string
//
//  3. games.go (worker-core):
//     const (GameID2048 = "2048"; GameIDXiuxian = "xiuxian"; GameIDWordle = "wordle")
//     type GameManager struct { ... }
//     func NewGameManager(dataDir string) *GameManager
//     func (m *GameManager) SetDataDir(dir string)
//     func (m *GameManager) ActiveGame() string
//     func (m *GameManager) SelectGame(id string)
//     func (m *GameManager) Move2048(dir string) string // "up","down","left","right","undo","reset"
//     func (m *GameManager) Render2048(lang langCode) (board string, status string, score int, best int)
//     func (m *GameManager) XiuxianAction(action string, slackingSec int) string // "meditate","breakthrough","explore","reset"
//     func (m *GameManager) RenderXiuxian(lang langCode) (summary string, logText string, realm string, qi int, nextQi int)
//     func (m *GameManager) GuessWordle(word string) string
//     func (m *GameManager) ResetWordle()
//     func (m *GameManager) RenderWordle(lang langCode) (board string, status string, attempts int, maxAttempts int, done bool)
//
//  4. reader.go (worker-reader):
//     type ReaderEngine struct { ... }
//     func NewReaderEngine(dataDir string) *ReaderEngine
//     func (r *ReaderEngine) SetDataDir(dir string)
//     func (r *ReaderEngine) Books() []BookMeta
//     func (r *ReaderEngine) ActiveBookID() string
//     func (r *ReaderEngine) SelectBook(id string) error
//     func (r *ReaderEngine) ImportFile(path string) (BookMeta, error)
//     func (r *ReaderEngine) RemoveBook(id string) error
//     func (r *ReaderEngine) Chapters() []ChapterInfo
//     func (r *ReaderEngine) JumpChapter(chapterIdx int)
//     func (r *ReaderEngine) JumpOffset(offset int)
//     func (r *ReaderEngine) NextPage(charsPerPage, lines int) ReaderPage
//     func (r *ReaderEngine) PrevPage(charsPerPage, lines int) ReaderPage
//     func (r *ReaderEngine) CurrentPage(charsPerPage, lines int, style string, lang langCode) ReaderPage
//     func (r *ReaderEngine) Search(keyword string, limit int) []SearchHit
//     func (r *ReaderEngine) FormatForBar(page ReaderPage, style string) (lines []string, taskbar string)
//
//  5. desktop_windows.go / desktop_other.go (worker-desktop):
//     func newDesktopController(cb DesktopCallbacks) DesktopController
//     func defaultPluginTheme() pluginsdk.Theme
var _ = context.Background
