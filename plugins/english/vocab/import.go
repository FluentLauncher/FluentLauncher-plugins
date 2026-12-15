package vocab

import (
	"bufio"
	"encoding/csv"
	"errors"
	"io"
	"os"
	"path/filepath"
	"strings"
)

// EnrichFunc optionally looks up a word in the local dictionary to fill in
// missing phonetic/definition/tags when importing plain word lists.
type EnrichFunc func(word string) (phonetic, translation, fullDef string, tags []string)

// ImportFile reads a CSV or plain-text word list and merges items into store.
// Returns (addedCount, updatedCount, error).
func ImportFile(store *Store, path string, enrich EnrichFunc) (int, int, error) {
	if store == nil {
		return 0, 0, errors.New("vocab store is nil")
	}
	f, err := os.Open(path)
	if err != nil {
		return 0, 0, err
	}
	defer f.Close()
	ext := strings.ToLower(filepath.Ext(path))
	items, err := ParseImport(f, ext == ".csv", enrich)
	if err != nil {
		return 0, 0, err
	}
	added, updated := 0, 0
	for _, it := range items {
		_, isNew, err := store.Save(it)
		if err != nil {
			continue
		}
		if isNew {
			added++
		} else {
			updated++
		}
	}
	return added, updated, nil
}

// ParseImport parses either CSV (compatible with ExportCSV or simple word,translation,tags,note)
// or line-delimited plain text word lists.
func ParseImport(r io.Reader, isCSV bool, enrich EnrichFunc) ([]Item, error) {
	if isCSV {
		return parseCSVImport(r, enrich)
	}
	return parseTextImport(r, enrich)
}

func parseCSVImport(r io.Reader, enrich EnrichFunc) ([]Item, error) {
	cr := csv.NewReader(r)
	cr.FieldsPerRecord = -1
	rows, err := cr.ReadAll()
	if err != nil {
		return nil, err
	}
	if len(rows) == 0 {
		return nil, nil
	}
	// Detect header row to support both ExportCSV (11 cols) and simple CSV (word,translation,tags,note).
	colWord, colPhonetic, colTags, colTrans, colFull, colCtx, colNote := 0, -1, -1, 1, -1, -1, -1
	startRow := 0
	first := rows[0]
	if len(first) > 0 {
		h0 := strings.ToLower(strings.TrimPrefix(strings.TrimSpace(first[0]), "\ufeff"))
		if h0 == "word" || h0 == "单词" || h0 == "词条" {
			startRow = 1
			colTrans = -1
			for i, col := range first {
				switch strings.ToLower(strings.TrimPrefix(strings.TrimSpace(col), "\ufeff")) {
				case "word", "单词", "词条":
					colWord = i
				case "phonetic", "音标":
					colPhonetic = i
				case "tags", "tag", "标签":
					colTags = i
				case "translation", "meaning", "释义", "翻译":
					colTrans = i
				case "fulldefinition", "definition", "详细释义":
					colFull = i
				case "context", "sentence", "例句":
					colCtx = i
				case "note", "笔记":
					colNote = i
				}
			}
		} else if len(first) >= 4 {
			colTags = 2
			colNote = 3
		}
	}

	field := func(row []string, idx int) string {
		if idx < 0 || idx >= len(row) {
			return ""
		}
		return strings.TrimSpace(row[idx])
	}

	var items []Item
	for _, row := range rows[startRow:] {
		word := field(row, colWord)
		if word == "" {
			continue
		}
		it := Item{
			Word:            word,
			Phonetic:        field(row, colPhonetic),
			Translation:     field(row, colTrans),
			FullDefinition:  field(row, colFull),
			ContextSentence: field(row, colCtx),
			Note:            field(row, colNote),
		}
		if rawTags := field(row, colTags); rawTags != "" {
			for _, t := range strings.FieldsFunc(rawTags, func(r rune) bool { return r == ' ' || r == ',' || r == ';' }) {
				if t = strings.TrimSpace(t); t != "" {
					it.Tags = append(it.Tags, t)
				}
			}
		}
		applyEnrich(&it, enrich)
		items = append(items, it)
	}
	return items, nil
}

func parseTextImport(r io.Reader, enrich EnrichFunc) ([]Item, error) {
	scanner := bufio.NewScanner(r)
	var items []Item
	for scanner.Scan() {
		line := strings.TrimSpace(strings.TrimPrefix(scanner.Text(), "\ufeff"))
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		word, trans, _ := strings.Cut(line, "\t")
		word = strings.TrimSpace(word)
		if word == "" {
			continue
		}
		it := Item{Word: word, Translation: strings.TrimSpace(trans)}
		applyEnrich(&it, enrich)
		items = append(items, it)
	}
	return items, scanner.Err()
}

func applyEnrich(it *Item, enrich EnrichFunc) {
	if enrich == nil {
		return
	}
	ph, tr, full, tags := enrich(it.Word)
	if it.Phonetic == "" {
		it.Phonetic = ph
	}
	if it.Translation == "" {
		it.Translation = tr
	}
	if it.FullDefinition == "" {
		it.FullDefinition = full
	}
	if len(it.Tags) == 0 && len(tags) > 0 {
		it.Tags = tags
	}
}
