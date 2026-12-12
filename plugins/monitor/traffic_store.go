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
			go writeTrafficFile(dir, rec)
		}
	}
	return t.record.DownBytes, t.record.UpBytes, t.sessionDown, t.sessionUp
}

func writeTrafficFile(dir string, rec trafficRecord) {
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
	t.mu.Lock()
	defer t.mu.Unlock()
	if t.dirty {
		t.saveLocked(time.Now())
	}
}

func (t *TrafficStore) SetDir(dir string, now time.Time) {
	t.mu.Lock()
	defer t.mu.Unlock()
	if dir == "" || dir == t.dir {
		return
	}
	t.dir = dir
	prevDown, prevUp := t.record.DownBytes, t.record.UpBytes
	t.load(now)
	t.record.DownBytes += prevDown
	t.record.UpBytes += prevUp
	t.dirty = true
	t.saveLocked(now)
}

func (t *TrafficStore) saveLocked(now time.Time) {
	if t.dir == "" {
		return
	}
	_ = os.MkdirAll(t.dir, 0755)
	data, err := json.MarshalIndent(t.record, "", "  ")
	if err != nil {
		return
	}
	tmp := filepath.Join(t.dir, "traffic.json.tmp")
	dst := filepath.Join(t.dir, "traffic.json")
	if err := os.WriteFile(tmp, data, 0600); err == nil {
		_ = os.Rename(tmp, dst)
		t.lastSave = now
		t.dirty = false
	}
}
