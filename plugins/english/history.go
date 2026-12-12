package main

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/FluentLauncher/FluentLauncher-plugins/plugins/english/translate"
)

const maxHistoryRecords = 100

// UserPrefs stores remembered translate UI preferences across restarts.
type UserPrefs struct {
	SourceLang        string `json:"sourceLang,omitempty"`
	TargetLang        string `json:"targetLang,omitempty"`
	TranslateProvider string `json:"translateProvider,omitempty"`
}

// HistoryRecord tracks recent word lookups and translations plus lookup frequency.
type HistoryRecord struct {
	Key     string    `json:"key"`
	Kind    string    `json:"kind"` // "word" or "translate"
	Query   string    `json:"query"`
	Summary string    `json:"summary,omitempty"`
	Count   int       `json:"count"`
	LastAt  time.Time `json:"lastAt"`
}

// StudyStats tracks daily review count and consecutive study streak.
type StudyStats struct {
	ReviewedToday  int    `json:"reviewedToday"`
	LastReviewDate string `json:"lastReviewDate,omitempty"` // YYYY-MM-DD
	StreakDays     int    `json:"streakDays"`
}

type userStateFile struct {
	Version int             `json:"version"`
	Prefs   UserPrefs       `json:"prefs"`
	Study   StudyStats      `json:"study"`
	History []HistoryRecord `json:"history"`
}

type userStateStore struct {
	mu        sync.RWMutex
	dataDir   string
	prefs     UserPrefs
	study     StudyStats
	history   map[string]HistoryRecord
	nowFn     func() time.Time
	saveDelay time.Duration
	saveTimer *time.Timer
	saveDirty bool
	saveMu    sync.Mutex
}

func newUserStateStore(dataDir string) *userStateStore {
	s := &userStateStore{
		dataDir: strings.TrimSpace(dataDir),
		prefs: UserPrefs{
			SourceLang: translate.LangAuto,
			TargetLang: translate.LangSmart,
		},
		history: make(map[string]HistoryRecord),
		nowFn:   time.Now,
	}
	if s.dataDir != "" {
		_ = s.loadLocked()
	}
	return s
}

func (s *userStateStore) SetDataDir(dataDir string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	trimmed := strings.TrimSpace(dataDir)
	if trimmed == s.dataDir {
		return
	}
	s.dataDir = trimmed
	if s.dataDir != "" {
		_ = s.loadLocked()
	}
}

func (s *userStateStore) Prefs() UserPrefs {
	s.mu.RLock()
	defer s.mu.RUnlock()
	p := s.prefs
	if p.SourceLang == "" {
		p.SourceLang = translate.LangAuto
	}
	if p.TargetLang == "" {
		p.TargetLang = translate.LangSmart
	}
	return p
}

// SetAsyncSave configures debounced asynchronous disk persistence for state.json.
// A zero or negative delay writes synchronously on every mutation.
func (s *userStateStore) SetAsyncSave(delay time.Duration) {
	s.mu.Lock()
	s.saveDelay = delay
	s.mu.Unlock()
}

// Flush immediately persists any pending debounced state changes to disk.
func (s *userStateStore) Flush() error {
	s.mu.Lock()
	if s.saveTimer != nil {
		s.saveTimer.Stop()
		s.saveTimer = nil
	}
	if !s.saveDirty {
		s.mu.Unlock()
		return nil
	}
	snap, dir := s.snapshotLocked()
	s.saveDirty = false
	s.mu.Unlock()
	return s.writeSnapshot(dir, snap)
}

func (s *userStateStore) scheduleSaveLocked() error {
	if s.dataDir == "" {
		return nil
	}
	if s.saveDelay <= 0 {
		return s.saveLocked()
	}
	s.saveDirty = true
	if s.saveTimer != nil {
		s.saveTimer.Reset(s.saveDelay)
		return nil
	}
	s.saveTimer = time.AfterFunc(s.saveDelay, func() {
		_ = s.Flush()
	})
	return nil
}

func (s *userStateStore) UpdatePrefs(fn func(*UserPrefs)) {
	s.mu.Lock()
	defer s.mu.Unlock()
	fn(&s.prefs)
	_ = s.scheduleSaveLocked()
}

// RecordStudyReview increments today's review count and maintains the daily streak.
func (s *userStateStore) RecordStudyReview() StudyStats {
	s.mu.Lock()
	defer s.mu.Unlock()

	now := s.nowFn()
	today := now.Format("2006-01-02")
	yesterday := now.AddDate(0, 0, -1).Format("2006-01-02")

	switch s.study.LastReviewDate {
	case today:
		s.study.ReviewedToday++
	case yesterday:
		s.study.ReviewedToday = 1
		s.study.StreakDays++
		s.study.LastReviewDate = today
	default:
		s.study.ReviewedToday = 1
		s.study.StreakDays = 1
		s.study.LastReviewDate = today
	}
	_ = s.scheduleSaveLocked()
	return s.study
}

// Study returns the current day's review stats (resetting ReviewedToday if a new day started).
func (s *userStateStore) Study() StudyStats {
	s.mu.RLock()
	defer s.mu.RUnlock()

	now := s.nowFn()
	today := now.Format("2006-01-02")
	yesterday := now.AddDate(0, 0, -1).Format("2006-01-02")
	st := s.study
	if st.LastReviewDate != today {
		st.ReviewedToday = 0
		if st.LastReviewDate != yesterday {
			st.StreakDays = 0
		}
	}
	return st
}

// RecordLookup increments the lookup count for a word or translation query and returns the new count.
func (s *userStateStore) RecordLookup(kind, query, summary string) int {
	query = strings.TrimSpace(query)
	if query == "" {
		return 0
	}
	key := kind + ":" + strings.ToLower(query)

	s.mu.Lock()
	defer s.mu.Unlock()

	rec, exists := s.history[key]
	if exists {
		rec.Count++
		rec.LastAt = s.nowFn()
		if summary != "" {
			rec.Summary = summary
		}
	} else {
		rec = HistoryRecord{
			Key:     key,
			Kind:    kind,
			Query:   query,
			Summary: summary,
			Count:   1,
			LastAt:  s.nowFn(),
		}
	}
	s.history[key] = rec
	s.pruneLocked()
	_ = s.scheduleSaveLocked()
	return rec.Count
}

func (s *userStateStore) LookupCount(kind, query string) int {
	key := kind + ":" + strings.ToLower(strings.TrimSpace(query))
	s.mu.RLock()
	defer s.mu.RUnlock()
	return s.history[key].Count
}

func (s *userStateStore) Recent(kind string, limit int) []HistoryRecord {
	s.mu.RLock()
	defer s.mu.RUnlock()

	list := make([]HistoryRecord, 0, len(s.history))
	for _, rec := range s.history {
		if kind == "" || rec.Kind == kind {
			list = append(list, rec)
		}
	}
	sort.Slice(list, func(i, j int) bool {
		if !list[i].LastAt.Equal(list[j].LastAt) {
			return list[i].LastAt.After(list[j].LastAt)
		}
		return list[i].Key < list[j].Key
	})
	if limit > 0 && len(list) > limit {
		list = list[:limit]
	}
	return list
}

func (s *userStateStore) pruneLocked() {
	if len(s.history) <= maxHistoryRecords {
		return
	}
	all := make([]HistoryRecord, 0, len(s.history))
	for _, r := range s.history {
		all = append(all, r)
	}
	sort.Slice(all, func(i, j int) bool { return all[i].LastAt.After(all[j].LastAt) })
	for _, old := range all[maxHistoryRecords:] {
		delete(s.history, old.Key)
	}
}

func (s *userStateStore) filePath() string {
	return filepath.Join(s.dataDir, "state.json")
}

func (s *userStateStore) loadLocked() error {
	raw, err := os.ReadFile(s.filePath())
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return nil
		}
		return err
	}
	var sf userStateFile
	if err := json.Unmarshal(raw, &sf); err != nil {
		return err
	}
	if sf.Prefs.SourceLang != "" {
		s.prefs.SourceLang = sf.Prefs.SourceLang
	}
	if sf.Prefs.TargetLang != "" {
		s.prefs.TargetLang = sf.Prefs.TargetLang
	}
	if sf.Prefs.TranslateProvider != "" {
		s.prefs.TranslateProvider = sf.Prefs.TranslateProvider
	}
	s.study = sf.Study
	for _, r := range sf.History {
		if r.Key != "" {
			s.history[r.Key] = r
		}
	}
	return nil
}

func (s *userStateStore) snapshotLocked() (userStateFile, string) {
	all := make([]HistoryRecord, 0, len(s.history))
	for _, r := range s.history {
		all = append(all, r)
	}
	sort.Slice(all, func(i, j int) bool { return all[i].LastAt.After(all[j].LastAt) })
	return userStateFile{
		Version: 1,
		Prefs:   s.prefs,
		Study:   s.study,
		History: all,
	}, s.dataDir
}

func (s *userStateStore) writeSnapshot(dir string, sf userStateFile) error {
	if dir == "" {
		return nil
	}
	s.saveMu.Lock()
	defer s.saveMu.Unlock()
	if err := os.MkdirAll(dir, 0755); err != nil {
		return err
	}
	payload, err := json.MarshalIndent(sf, "", "  ")
	if err != nil {
		return err
	}
	payload = append(payload, '\n')

	tmp, err := os.CreateTemp(dir, "state-*.tmp")
	if err != nil {
		return err
	}
	tmpPath := tmp.Name()
	if _, err := tmp.Write(payload); err != nil {
		tmp.Close()
		_ = os.Remove(tmpPath)
		return err
	}
	if err := tmp.Close(); err != nil {
		_ = os.Remove(tmpPath)
		return err
	}
	if err := os.Rename(tmpPath, filepath.Join(dir, "state.json")); err != nil {
		_ = os.Remove(tmpPath)
		return err
	}
	return nil
}

func (s *userStateStore) saveLocked() error {
	if s.dataDir == "" {
		return nil
	}
	snap, dir := s.snapshotLocked()
	return s.writeSnapshot(dir, snap)
}
