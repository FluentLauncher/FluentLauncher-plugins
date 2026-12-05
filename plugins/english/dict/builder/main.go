// Compact ECDICT CSV builder.
//
// Reads a full ECDICT CSV (word,phonetic,definition,translation,pos,collins,oxford,tag,bnc,frq,exchange,detail,audio),
// keeps high-frequency and exam words (zk, gk, cet4, cet6, ky, toefl, ielts, gre, oxford, collins, BNC/FRQ),
// and writes a gzip-compressed TSV sorted by lowercase word for fast binary-search prefix completion.
//
// TSV columns (6 columns, tab-separated, literal "\n" inside translation):
//   word \t phonetic \t translation \t pos \t tag \t exchange
package main

import (
	"bufio"
	"compress/gzip"
	"encoding/csv"
	"flag"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
)

type entry struct {
	word        string
	phonetic    string
	translation string
	pos         string
	tag         string
	exchange    string
	rank        int
}

func main() {
	input := flag.String("input", "", "path to full ECDICT ecdict.csv")
	output := flag.String("output", filepath.Join("plugins", "english", "dict", "data", "ecdict_compact.tsv.gz"), "output gzip TSV path")
	maxWords := flag.Int("max-words", 68000, "maximum number of words to retain")
	flag.Parse()

	if *input == "" {
		fmt.Fprintln(os.Stderr, "error: -input ecdict.csv path is required")
		os.Exit(1)
	}

	if err := build(*input, *output, *maxWords); err != nil {
		fmt.Fprintln(os.Stderr, "error:", err)
		os.Exit(1)
	}
}

func build(inputPath, outputPath string, maxWords int) error {
	f, err := os.Open(inputPath)
	if err != nil {
		return err
	}
	defer f.Close()

	r := csv.NewReader(bufio.NewReaderSize(f, 1<<20))
	r.FieldsPerRecord = -1
	r.LazyQuotes = true

	header, err := r.Read()
	if err != nil {
		return fmt.Errorf("read header: %w", err)
	}
	col := make(map[string]int, len(header))
	for i, h := range header {
		col[strings.ToLower(strings.TrimPrefix(strings.TrimSpace(h), "\ufeff"))] = i
	}
	required := []string{"word", "phonetic", "translation", "pos", "collins", "oxford", "tag", "bnc", "frq", "exchange"}
	for _, k := range required {
		if _, ok := col[k]; !ok {
			return fmt.Errorf("missing column %q in CSV header", k)
		}
	}

	get := func(rec []string, name string) string {
		idx := col[name]
		if idx < 0 || idx >= len(rec) {
			return ""
		}
		return strings.TrimSpace(rec[idx])
	}

	seen := make(map[string]entry, maxWords+10000)
	for {
		rec, err := r.Read()
		if err == io.EOF {
			break
		}
		if err != nil {
			continue
		}
		word := get(rec, "word")
		if !isValidWord(word) {
			continue
		}
		translation := cleanField(get(rec, "translation"))
		if translation == "" {
			continue
		}
		tag := normalizeTags(get(rec, "tag"))
		collins := parseInt(get(rec, "collins"))
		oxford := parseInt(get(rec, "oxford"))
		bnc := parseInt(get(rec, "bnc"))
		frq := parseInt(get(rec, "frq"))

		rank := scoreWord(word, tag, get(rec, "phonetic"), get(rec, "exchange"), collins, oxford, bnc, frq)
		if rank < 0 {
			continue
		}

		key := strings.ToLower(word)
		cand := entry{
			word:        word,
			phonetic:    cleanField(get(rec, "phonetic")),
			translation: translation,
			pos:         cleanField(get(rec, "pos")),
			tag:         tag,
			exchange:    cleanField(get(rec, "exchange")),
			rank:        rank,
		}
		if prev, ok := seen[key]; ok {
			// Prefer lowercase canonical entry or higher priority score.
			if cand.rank > prev.rank || (cand.rank == prev.rank && word == key && prev.word != key) {
				seen[key] = cand
			}
		} else {
			seen[key] = cand
		}
	}

	list := make([]entry, 0, len(seen))
	for _, e := range seen {
		list = append(list, e)
	}
	// Sort by priority descending to select the top maxWords entries.
	sort.Slice(list, func(i, j int) bool {
		if list[i].rank != list[j].rank {
			return list[i].rank > list[j].rank
		}
		return strings.ToLower(list[i].word) < strings.ToLower(list[j].word)
	})
	if maxWords > 0 && len(list) > maxWords {
		list = list[:maxWords]
	}

	// Sort alphabetically by lowercase word for binary-search prefix completion.
	sort.Slice(list, func(i, j int) bool {
		return strings.ToLower(list[i].word) < strings.ToLower(list[j].word)
	})

	if err := os.MkdirAll(filepath.Dir(outputPath), 0755); err != nil {
		return err
	}
	out, err := os.Create(outputPath)
	if err != nil {
		return err
	}
	defer out.Close()

	gz, err := gzip.NewWriterLevel(out, gzip.BestCompression)
	if err != nil {
		return err
	}
	bw := bufio.NewWriterSize(gz, 256*1024)
	for _, e := range list {
		fmt.Fprintf(bw, "%s\t%s\t%s\t%s\t%s\t%s\n",
			e.word, e.phonetic, e.translation, e.pos, e.tag, e.exchange)
	}
	if err := bw.Flush(); err != nil {
		return err
	}
	if err := gz.Close(); err != nil {
		return err
	}
	if err := out.Close(); err != nil {
		return err
	}
	info, err := os.Stat(outputPath)
	if err != nil {
		return err
	}
	fmt.Printf("Built %s: %d words, %.2f MB\n", outputPath, len(list), float64(info.Size())/(1024*1024))
	return nil
}

func isValidWord(w string) bool {
	if len(w) == 0 || len(w) > 36 {
		return false
	}
	// Skip phrases with spaces and weird punctuation; keep standard words, hyphenated words, apostrophes.
	hasLetter := false
	for i := 0; i < len(w); i++ {
		c := w[i]
		if (c >= 'a' && c <= 'z') || (c >= 'A' && c <= 'Z') {
			hasLetter = true
			continue
		}
		if (c == '-' || c == '\'') && i > 0 && i < len(w)-1 {
			continue
		}
		return false
	}
	return hasLetter
}

func cleanField(s string) string {
	s = strings.ReplaceAll(s, "\t", " ")
	s = strings.ReplaceAll(s, "\r\n", `\n`)
	s = strings.ReplaceAll(s, "\n", `\n`)
	s = strings.ReplaceAll(s, "\r", "")
	return strings.TrimSpace(s)
}

func normalizeTags(raw string) string {
	if raw == "" {
		return ""
	}
	parts := strings.Fields(raw)
	order := map[string]string{
		"zk":    "ZK",
		"gk":    "GK",
		"cet4":  "CET4",
		"cet6":  "CET6",
		"ky":    "KY",
		"ielts": "IELTS",
		"toefl": "TOEFL",
		"gre":   "GRE",
	}
	var out []string
	seen := make(map[string]bool)
	for _, p := range parts {
		if label, ok := order[strings.ToLower(p)]; ok && !seen[label] {
			seen[label] = true
			out = append(out, label)
		}
	}
	return strings.Join(out, " ")
}

func parseInt(s string) int {
	n, _ := strconv.Atoi(s)
	return n
}

func scoreWord(word, tag, phonetic, exchange string, collins, oxford, bnc, frq int) int {
	score := 0
	if tag != "" {
		score += 100000
		if strings.Contains(tag, "CET4") {
			score += 5000
		}
		if strings.Contains(tag, "CET6") {
			score += 4000
		}
		if strings.Contains(tag, "IELTS") || strings.Contains(tag, "TOEFL") {
			score += 3000
		}
	}
	if oxford > 0 {
		score += 80000
	}
	if collins > 0 {
		score += 50000 + collins*2000
	}
	if frq > 0 && frq <= 80000 {
		score += 45000 - frq/2
	}
	if bnc > 0 && bnc <= 80000 {
		score += 40000 - bnc/2
	}
	if score == 0 {
		if phonetic != "" && exchange != "" {
			score = 500
		} else if phonetic != "" {
			score = 200
		} else {
			return -1
		}
	}
	if word == strings.ToLower(word) {
		score += 100
	}
	return score
}
