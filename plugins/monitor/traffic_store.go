package main

import (
	"encoding/json"
	"os"
	"path/filepath"
	"sync"
	"time"
)

type trafficRecord struct {
	Date      string `json:"date"`
	DownBytes uint64 `json:"downBytes"`
	UpBytes   uint64 `json:"upBytes"`
}

// TrafficStore tracks cumulative daily and session network traffic.
type TrafficStore struct {
	mu          sync.Mutex
	writeMu     sync.Mutex
	wg          sync.WaitGroup
	dir         string
	record      trafficRecord
	sessionDown uint64
	sessionUp   uint64
	lastSave    time.Time
	dirty       bool
}

func NewTrafficStore(dir string, now time.Time) *TrafficStore {
	ts := &TrafficStore{
		dir: dir,
		record: trafficRecord{
			Date: now.Format("2006-01-02"),
		},
		lastSave: now,
	}
	ts.load(now)
	return ts
}

func (t *TrafficStore) load(now time.Time) {
	if t.dir == "" {
		return
	}
	data, err := os.ReadFile(filepath.Join(t.dir, "traffic.json"))
	if err != nil {
		return
	}
	var rec trafficRecord
	if err := json.Unmarshal(data, &rec); err != nil {
		return
	}
	today := now.Format("2006-01-02")
	if rec.Date == today {
		t.record = rec
	} else {
		t.record = trafficRecord{Date: today}
	}
}

func (t *TrafficStore) Add(downDelta, upDelta uint64, now time.Time) (todayDown, todayUp, sessDown, sessUp uint64) {
	t.mu.Lock()
	defer t.mu.Unlock()
	today := now.Format("2006-01-02")
	if t.record.Date != today {
		t.record = trafficRecord{Date: today}
		t.dirty = true
	}
	if downDelta > 0 || upDelta > 0 {
		t.record.DownBytes += downDelta
		t.record.UpBytes += upDelta
		t.sessionDown += downDelta
		t.sessionUp += upDelta
		t.dirty = true
	}
	if t.dirty && now.Sub(t.lastSave) >= 60*time.Second {
		rec := t.record
		dir := t.dir
		t.lastSave = now
		t.dirty = false
		if dir != "" {
			t.wg.Add(1)
			go func() {
				defer t.wg.Done()
				t.writeFile(dir, rec)
			}()
		}
	}
	return t.record.DownBytes, t.record.UpBytes, t.sessionDown, t.sessionUp
}

func (t *TrafficStore) writeFile(dir string, rec trafficRecord) {
	t.writeMu.Lock()
	defer t.writeMu.Unlock()
	_ = os.MkdirAll(dir, 0755)
	data, err := json.MarshalIndent(rec, "", "  ")
	if err != nil {
		return
	}
	tmp := filepath.Join(dir, "traffic.json.tmp")
	dst := filepath.Join(dir, "traffic.json")
	if err := os.WriteFile(tmp, data, 0600); err == nil {
		_ = os.Rename(tmp, dst)
	}
}

func (t *TrafficStore) Flush() {
	// Wait for any in-flight background writes so callers/tests can safely inspect or clean up dir.
	t.wg.Wait()
	t.mu.Lock()
	dirty := t.dirty
	dir := t.dir
	rec := t.record
	if dirty {
		t.lastSave = time.Now()
		t.dirty = false
	}
	t.mu.Unlock()
	if dirty && dir != "" {
		t.writeFile(dir, rec)
	}
}

func (t *TrafficStore) SetDir(dir string, now time.Time) {
	t.wg.Wait()
	t.mu.Lock()
	if dir == "" || dir == t.dir {
		t.mu.Unlock()
		return
	}
	t.dir = dir
	prevDown, prevUp := t.record.DownBytes, t.record.UpBytes
	t.load(now)
	t.record.DownBytes += prevDown
	t.record.UpBytes += prevUp
	rec := t.record
	t.lastSave = now
	t.dirty = false
	t.mu.Unlock()
	t.writeFile(dir, rec)
}
