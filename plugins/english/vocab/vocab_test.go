package vocab

import (
	"bytes"
	"encoding/csv"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestReviewSM2Progression(t *testing.T) {
	base := time.Date(2026, 12, 1, 9, 0, 0, 0, time.UTC)
	state := NewSM2State(base)
	if !state.IsDue(base) {
		t.Fatal("newly created item should be due immediately")
	}

	// 1st review: Good (4) -> interval 1 day, rep 1.
	state = ReviewSM2(state, GradeGood, base)
	if state.Repetitions != 1 || state.IntervalDays != 1 {
		t.Fatalf("after 1st good: %+v", state)
	}
	if state.IsDue(base.Add(12 * time.Hour)) {
		t.Fatal("should not be due 12h after 1d interval")
	}
	if !state.IsDue(base.Add(24 * time.Hour)) {
		t.Fatal("should be due 24h after 1d interval")
	}

	// 2nd review: Good (4) -> interval 6 days, rep 2.
	t2 := base.Add(24 * time.Hour)
	state = ReviewSM2(state, GradeGood, t2)
	if state.Repetitions != 2 || state.IntervalDays != 6 {
		t.Fatalf("after 2nd good: %+v", state)
	}

	// 3rd review: Good (4) -> interval grows by ease factor (> 6).
	t3 := t2.Add(6 * 24 * time.Hour)
	state = ReviewSM2(state, GradeGood, t3)
	if state.Repetitions != 3 || state.IntervalDays <= 6 {
		t.Fatalf("after 3rd good: %+v", state)
	}

	// 4th review: Hard (3) -> shorter growth than Good and lower ease factor.
	prevEF := state.EaseFactor
	prevInterval := state.IntervalDays
	t4 := t3.Add(time.Duration(prevInterval) * 24 * time.Hour)
	hardState := ReviewSM2(state, GradeHard, t4)
	if hardState.EaseFactor >= prevEF {
		t.Fatalf("expected ease factor to decrease on Hard: prev=%.2f now=%.2f", prevEF, hardState.EaseFactor)
	}
	if hardState.IntervalDays <= prevInterval {
		t.Fatalf("expected interval to advance slightly on Hard: prev=%d now=%d", prevInterval, hardState.IntervalDays)
	}

	// Lapse: Again (1) -> resets repetitions to 0 and interval to 1 day.
	againState := ReviewSM2(hardState, GradeAgain, t4)
	if againState.Repetitions != 0 || againState.IntervalDays != 1 || againState.LapseCount != 1 {
		t.Fatalf("after Again: %+v", againState)
	}

	// Repeated lapses should clamp EaseFactor at MinEaseFactor (1.3).
	for range 10 {
		againState = ReviewSM2(againState, GradeAgain, t4)
	}
	if againState.EaseFactor < MinEaseFactor {
		t.Fatalf("ease factor dropped below min: %.2f", againState.EaseFactor)
	}
}

func TestStoreAtomicPersistenceAndExport(t *testing.T) {
	dir := t.TempDir()
	now := time.Date(2026, 12, 5, 10, 0, 0, 0, time.UTC)

	s := NewStore(dir)
	s.nowFn = func() time.Time { return now }

	item, added, err := s.Save(Item{
		Word:            "implement",
		Phonetic:        "ˈɪmplɪmənt",
		Tags:            []string{"CET4", "IELTS"},
		Translation:     "vt. 实施，执行；n. 工具",
		FullDefinition:  "vt. 实施，执行\nn. 工具",
		ContextSentence: "We will implement the new protocol tomorrow.",
	})
	if err != nil {
		t.Fatalf("Save: %v", err)
	}
	if !added || item.ID != "implement" {
		t.Fatalf("unexpected save result: added=%v item=%+v", added, item)
	}

	// Reload from disk and verify data integrity.
	reloaded := NewStore(dir)
	got, ok := reloaded.Get("implement")
	if !ok {
		t.Fatal("expected item after reload")
	}
	if got.ContextSentence != "We will implement the new protocol tomorrow." {
		t.Fatalf("context mismatch: %q", got.ContextSentence)
	}

	total, due := reloaded.Stats(now)
	if total != 1 || due != 1 {
		t.Fatalf("expected 1 total / 1 due, got %d / %d", total, due)
	}

	// Record review and verify no longer due immediately.
	reloaded.nowFn = func() time.Time { return now }
	reviewed, err := reloaded.RecordReview("implement", GradeGood)
	if err != nil {
		t.Fatalf("RecordReview: %v", err)
	}
	if reviewed.Review.Repetitions != 1 {
		t.Fatalf("expected repetitions=1, got %d", reviewed.Review.Repetitions)
	}
	_, dueAfter := reloaded.Stats(now)
	if dueAfter != 0 {
		t.Fatalf("expected 0 due after review, got %d", dueAfter)
	}

	// Verify CSV export.
	var csvBuf bytes.Buffer
	if err := ExportCSV(&csvBuf, reloaded.All()); err != nil {
		t.Fatalf("ExportCSV: %v", err)
	}
	rows, err := csv.NewReader(&csvBuf).ReadAll()
	if err != nil {
		t.Fatalf("parse exported CSV: %v", err)
	}
	if len(rows) != 2 || rows[1][0] != "implement" || rows[1][2] != "CET4 IELTS" {
		t.Fatalf("unexpected CSV rows: %+v", rows)
	}

	// Verify Anki TSV export.
	var tsvBuf bytes.Buffer
	if err := ExportAnkiTSV(&tsvBuf, reloaded.All()); err != nil {
		t.Fatalf("ExportAnkiTSV: %v", err)
	}
	tsvLine := strings.TrimSpace(tsvBuf.String())
	cols := strings.Split(tsvLine, "\t")
	if len(cols) != 3 {
		t.Fatalf("expected 3 TSV columns, got %d: %q", len(cols), tsvLine)
	}
	if !strings.Contains(cols[0], "implement") || !strings.Contains(cols[1], "<br>") || !strings.Contains(cols[2], "FluentLauncher") {
		t.Fatalf("unexpected Anki TSV columns: %+v", cols)
	}

	// Verify WriteExportFile atomic write.
	exportPath := filepath.Join(dir, "exports", "vocab.csv")
	if err := WriteExportFile(exportPath, "csv", reloaded.All()); err != nil {
		t.Fatalf("WriteExportFile: %v", err)
	}
}

func TestImportCSVAndTextWithEnrichment(t *testing.T) {
	dir := t.TempDir()
	store := NewStore(dir)

	// 1. ExportCSV round-trip + simple CSV with UTF-8 BOM.
	csvPath := filepath.Join(dir, "words.csv")
	csvContent := "\ufeffword,translation,tags,note\nserendipity,意外发现的好事,IELTS GRE,favorite word\nresilient,有韧性的,CET6,\n"
	if err := os.WriteFile(csvPath, []byte(csvContent), 0o600); err != nil {
		t.Fatalf("write csv: %v", err)
	}
	added, updated, err := ImportFile(store, csvPath, nil)
	if err != nil {
		t.Fatalf("ImportFile csv: %v", err)
	}
	if added != 2 || updated != 0 {
		t.Fatalf("expected added=2 updated=0, got added=%d updated=%d", added, updated)
	}
	got, ok := store.Get("serendipity")
	if !ok || got.Translation != "意外发现的好事" || got.Note != "favorite word" || len(got.Tags) != 2 {
		t.Fatalf("unexpected imported csv item: %+v", got)
	}

	// 2. Plain text import with local dictionary enrichment + duplicate update.
	txtPath := filepath.Join(dir, "list.txt")
	txtContent := "# comment line\nserendipity\nephemeral\t短暂的\nubiquitous\n"
	if err := os.WriteFile(txtPath, []byte(txtContent), 0o600); err != nil {
		t.Fatalf("write txt: %v", err)
	}
	enrich := func(word string) (string, string, string, []string) {
		if word == "ubiquitous" {
			return "juːˈbɪkwɪtəs", "adj. 无处不在的", "adj. 无处不在的", []string{"GRE"}
		}
		return "", "", "", nil
	}
	added, updated, err = ImportFile(store, txtPath, enrich)
	if err != nil {
		t.Fatalf("ImportFile txt: %v", err)
	}
	if added != 2 || updated != 1 {
		t.Fatalf("expected added=2 updated=1, got added=%d updated=%d", added, updated)
	}
	ub, ok := store.Get("ubiquitous")
	if !ok || ub.Phonetic != "juːˈbɪkwɪtəs" || ub.Translation != "adj. 无处不在的" {
		t.Fatalf("expected enriched ubiquitous, got %+v", ub)
	}
}
