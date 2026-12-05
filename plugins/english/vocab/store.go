package vocab

import (
	"crypto/sha1"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"time"
)

const storeVersion = 1

// Item represents one saved word or sentence in the user's vocabulary notebook.
type Item struct {
	ID              string    `json:"id"`
	Word            string    `json:"word"`
	IsSentence      bool      `json:"isSentence,omitempty"`
	Phonetic        string    `json:"phonetic,omitempty"`
	Tags            []string  `json:"tags,omitempty"`
	Translation     string    `json:"translation"`
	FullDefinition  string    `json:"fullDefinition,omitempty"`
	ContextSentence string    `json:"contextSentence,omitempty"`
	Note            string    `json:"note,omitempty"`
	Exchange        string    `json:"exchange,omitempty"`
	AudioURL        string    `json:"audioUrl,omitempty"`
	CreatedAt       time.Time `json:"createdAt"`
	UpdatedAt       time.Time `json:"updatedAt"`
	Review          SM2State  `json:"review"`
}

type storeFile struct {
	Version int    `json:"version"`
	Items   []Item `json:"items"`
}

// Store persists vocabulary items atomically to DataDir/vocab.json.
type Store struct {
	mu      sync.RWMutex
	dataDir string
	items   map[string]Item
	nowFn   func() time.Time
}

// NewStore creates a vocabulary store backed by dataDir/vocab.json.
// If dataDir is empty, the store operates in memory without failing.
func NewStore(dataDir string) *Store {
	s := &Store{
		dataDir: strings.TrimSpace(dataDir),
		items:   make(map[string]Item),
		nowFn:   time.Now,
	}
	if s.dataDir != "" {
		_ = s.loadLocked()
	}
	return s
}

// SetDataDir switches the backing directory and reloads persisted data.
func (s *Store) SetDataDir(dataDir string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	trimmed := strings.TrimSpace(dataDir)
	if trimmed == s.dataDir {
		return nil
	}
	s.dataDir = trimmed
	if s.dataDir == "" {
		return nil
	}
	return s.loadLocked()
}

// SetClock overrides the clock used for timestamps and SM-2 scheduling (useful in tests).
func (s *Store) SetClock(fn func() time.Time) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if fn == nil {
		s.nowFn = time.Now
	} else {
		s.nowFn = fn
	}
}

// DataDir returns the currently configured data directory.
func (s *Store) DataDir() string {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return s.dataDir
}

// CanonicalID builds a stable vocabulary item ID for a word or sentence.
func CanonicalID(word string, isSentence bool) string {
	norm := strings.ToLower(strings.TrimSpace(word))
	if !isSentence {
		return norm
	}
	sum := sha1.Sum([]byte(norm))
	return "sent:" + hex.EncodeToString(sum[:8])
}

// Save inserts or updates a vocabulary item and persists atomically.
// Returns the stored item and true if it was newly added.
func (s *Store) Save(item Item) (Item, bool, error) {
	s.mu.Lock()
	defer s.mu.Unlock()

	word := strings.TrimSpace(item.Word)
	if word == "" {
		return Item{}, false, errors.New("词汇不能为空")
	}
	id := item.ID
	if id == "" {
		id = CanonicalID(word, item.IsSentence)
	}
	now := s.nowFn()
	existing, existed := s.items[id]
	if existed {
		item.ID = id
		item.Word = word
		item.CreatedAt = existing.CreatedAt
		item.UpdatedAt = now
		item.Review = existing.Review
		if item.ContextSentence == "" {
			item.ContextSentence = existing.ContextSentence
		}
		if item.Note == "" {
			item.Note = existing.Note
		}
		if item.Phonetic == "" {
			item.Phonetic = existing.Phonetic
		}
		if len(item.Tags) == 0 {
			item.Tags = existing.Tags
		}
		if item.Translation == "" {
			item.Translation = existing.Translation
		}
		if item.FullDefinition == "" {
			item.FullDefinition = existing.FullDefinition
		}
		if item.Exchange == "" {
			item.Exchange = existing.Exchange
		}
		if item.AudioURL == "" {
			item.AudioURL = existing.AudioURL
		}
	} else {
		item.ID = id
		item.Word = word
		item.CreatedAt = now
		item.UpdatedAt = now
		if item.Review.EaseFactor == 0 {
			item.Review = NewSM2State(now)
		}
	}

	s.items[id] = item
	if err := s.saveLocked(); err != nil {
		return item, !existed, err
	}
	return item, !existed, nil
}

// Get retrieves a vocabulary item by ID.
func (s *Store) Get(id string) (Item, bool) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	item, ok := s.items[id]
	return item, ok
}

// Contains reports whether a word/ID exists in the vocabulary store.
func (s *Store) Contains(id string) bool {
	s.mu.RLock()
	defer s.mu.RUnlock()
	_, ok := s.items[id]
	return ok
}

// Delete removes a vocabulary item by ID and persists atomically.
func (s *Store) Delete(id string) (bool, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if _, ok := s.items[id]; !ok {
		return false, nil
	}
	delete(s.items, id)
	return true, s.saveLocked()
}

// UpdateNote sets or replaces the user's personal study note for a vocabulary item.
func (s *Store) UpdateNote(id, note string) (Item, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	item, ok := s.items[id]
	if !ok {
		return Item{}, fmt.Errorf("未找到生词 %q", id)
	}
	item.Note = strings.TrimSpace(note)
	item.UpdatedAt = s.nowFn()
	s.items[id] = item
	return item, s.saveLocked()
}

// MasteredCount returns how many items have reached an interval of at least 21 days.
func (s *Store) MasteredCount() int {
	s.mu.RLock()
	defer s.mu.RUnlock()
	n := 0
	for _, item := range s.items {
		if item.Review.IntervalDays >= 21 {
			n++
		}
	}
	return n
}

// RecordReview updates SM-2 scheduling for the given item ID.
func (s *Store) RecordReview(id string, quality int) (Item, error) {
	s.mu.Lock()
	defer s.mu.Unlock()

	item, ok := s.items[id]
	if !ok {
		return Item{}, fmt.Errorf("未找到生词 %q", id)
	}
	now := s.nowFn()
	item.Review = ReviewSM2(item.Review, quality, now)
	item.UpdatedAt = now
	s.items[id] = item
	if err := s.saveLocked(); err != nil {
		return item, err
	}
	return item, nil
}

// DueItems returns items due for review at time now, ordered oldest-due first.
func (s *Store) DueItems(now time.Time, limit int) []Item {
	s.mu.RLock()
	defer s.mu.RUnlock()

	due := make([]Item, 0, len(s.items))
	for _, item := range s.items {
		if item.Review.IsDue(now) {
			due = append(due, item)
		}
	}
	sort.Slice(due, func(i, j int) bool {
		if !due[i].Review.NextReviewAt.Equal(due[j].Review.NextReviewAt) {
			return due[i].Review.NextReviewAt.Before(due[j].Review.NextReviewAt)
		}
		return due[i].CreatedAt.Before(due[j].CreatedAt)
	})
	if limit > 0 && len(due) > limit {
		due = due[:limit]
	}
	return due
}

// All returns all items ordered by CreatedAt descending.
func (s *Store) All() []Item {
	s.mu.RLock()
	defer s.mu.RUnlock()

	all := make([]Item, 0, len(s.items))
	for _, item := range s.items {
		all = append(all, item)
	}
	sort.Slice(all, func(i, j int) bool {
		if !all[i].CreatedAt.Equal(all[j].CreatedAt) {
			return all[i].CreatedAt.After(all[j].CreatedAt)
		}
		return all[i].ID < all[j].ID
	})
	return all
}

// Stats returns (total, dueCount).
func (s *Store) Stats(now time.Time) (int, int) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	due := 0
	for _, item := range s.items {
		if item.Review.IsDue(now) {
			due++
		}
	}
	return len(s.items), due
}

func (s *Store) filePath() string {
	return filepath.Join(s.dataDir, "vocab.json")
}

func (s *Store) loadLocked() error {
	path := s.filePath()
	raw, err := os.ReadFile(path)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return nil
		}
		return err
	}
	var sf storeFile
	if err := json.Unmarshal(raw, &sf); err != nil {
		return err
	}
	for _, item := range sf.Items {
		if item.ID == "" {
			item.ID = CanonicalID(item.Word, item.IsSentence)
		}
		if item.Review.EaseFactor == 0 {
			item.Review.EaseFactor = DefaultEaseFactor
		}
		s.items[item.ID] = item
	}
	return nil
}

func (s *Store) saveLocked() error {
	if s.dataDir == "" {
		return nil
	}
	if err := os.MkdirAll(s.dataDir, 0755); err != nil {
		return err
	}

	list := make([]Item, 0, len(s.items))
	for _, item := range s.items {
		list = append(list, item)
	}
	sort.Slice(list, func(i, j int) bool {
		return list[i].ID < list[j].ID
	})

	payload, err := json.MarshalIndent(storeFile{
		Version: storeVersion,
		Items:   list,
	}, "", "  ")
	if err != nil {
		return err
	}
	payload = append(payload, '\n')

	target := s.filePath()
	tmp, err := os.CreateTemp(s.dataDir, "vocab-*.tmp")
	if err != nil {
		return err
	}
	tmpPath := tmp.Name()
	if _, err := tmp.Write(payload); err != nil {
		tmp.Close()
		os.Remove(tmpPath)
		return err
	}
	if err := tmp.Sync(); err != nil {
		tmp.Close()
		os.Remove(tmpPath)
		return err
	}
	if err := tmp.Close(); err != nil {
		os.Remove(tmpPath)
		return err
	}
	if err := os.Rename(tmpPath, target); err != nil {
		os.Remove(tmpPath)
		return err
	}
	return nil
}
