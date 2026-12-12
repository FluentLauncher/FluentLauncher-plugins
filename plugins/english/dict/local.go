package dict

import (
	"bytes"
	"compress/gzip"
	"context"
	_ "embed"
	"fmt"
	"io"
	"os"
	"sort"
	"strings"
	"sync"
)

//go:embed data/ecdict_compact.tsv.gz
var embeddedDictGZ []byte

// POSDefinition represents meanings grouped by part of speech.
type POSDefinition struct {
	POS      string   `json:"pos"`
	Meanings []string `json:"meanings"`
}

// WordEntry is a single entry in the compact local dictionary.
type WordEntry struct {
	Word        string   `json:"word"`
	Lower       string   `json:"-"`
	Phonetic    string   `json:"phonetic,omitempty"`
	Translation string   `json:"translation"`
	POS         string   `json:"pos,omitempty"`
	Tags        []string `json:"tags,omitempty"`
	Exchange    string   `json:"exchange,omitempty"`
}

// LocalDict holds the in-memory sorted dictionary and lemma index.
type LocalDict struct {
	ready    chan struct{}
	loadOnce sync.Once

	mu       sync.RWMutex
	entries  []WordEntry
	index    map[string]int
	lemmaMap map[string]string
	loadErr  error
}

// NewLocalDict creates a LocalDict and starts loading the embedded compact dictionary asynchronously.
func NewLocalDict() *LocalDict {
	d := &LocalDict{
		ready: make(chan struct{}),
	}
	d.startAsync(func() (io.ReadCloser, error) {
		return io.NopCloser(bytes.NewReader(embeddedDictGZ)), nil
	})
	return d
}

// NewLocalDictFromReader builds a LocalDict synchronously from a gzip-compressed or plain TSV reader.
func NewLocalDictFromReader(r io.Reader, gzipped bool) (*LocalDict, error) {
	d := &LocalDict{
		ready: make(chan struct{}),
	}
	var err error
	if gzipped {
		gz, gerr := gzip.NewReader(r)
		if gerr != nil {
			return nil, gerr
		}
		defer gz.Close()
		err = d.loadTSV(gz)
	} else {
		err = d.loadTSV(r)
	}
	d.loadErr = err
	close(d.ready)
	if err != nil {
		return nil, err
	}
	return d, nil
}

// NewLocalDictFromFile loads a gzipped TSV dictionary from disk (or falls back to embedded if empty).
func NewLocalDictFromFile(path string) *LocalDict {
	if path == "" {
		return NewLocalDict()
	}
	d := &LocalDict{
		ready: make(chan struct{}),
	}
	d.startAsync(func() (io.ReadCloser, error) {
		f, err := os.Open(path)
		if err != nil {
			return io.NopCloser(bytes.NewReader(embeddedDictGZ)), nil
		}
		return f, nil
	})
	return d
}

func (d *LocalDict) startAsync(open func() (io.ReadCloser, error)) {
	d.loadOnce.Do(func() {
		go func() {
			defer close(d.ready)
			rc, err := open()
			if err != nil {
				d.mu.Lock()
				d.loadErr = err
				d.mu.Unlock()
				return
			}
			defer rc.Close()

			gz, err := gzip.NewReader(rc)
			if err != nil {
				d.mu.Lock()
				d.loadErr = err
				d.mu.Unlock()
				return
			}
			defer gz.Close()

			if err := d.loadTSV(gz); err != nil {
				d.mu.Lock()
				d.loadErr = err
				d.mu.Unlock()
			}
		}()
	})
}

// Wait blocks until the dictionary finishes loading or ctx is canceled.
func (d *LocalDict) Wait(ctx context.Context) error {
	select {
	case <-d.ready:
		d.mu.RLock()
		err := d.loadErr
		d.mu.RUnlock()
		return err
	case <-ctx.Done():
		return ctx.Err()
	}
}

// Count returns the number of loaded dictionary entries.
func (d *LocalDict) Count() int {
	d.mu.RLock()
	defer d.mu.RUnlock()
	return len(d.entries)
}

func lowerASCIIFast(s string) string {
	for i := 0; i < len(s); i++ {
		c := s[i]
		if c >= 'A' && c <= 'Z' || c >= 0x80 {
			return strings.ToLower(s)
		}
	}
	return s
}

func (d *LocalDict) loadTSV(r io.Reader) error {
	raw, err := io.ReadAll(r)
	if err != nil {
		return err
	}
	// Share one contiguous string backing buffer across all parsed fields to avoid
	// hundreds of thousands of per-line string and slice allocations on cold start.
	content := string(raw)

	entries := make([]WordEntry, 0, 72000)
	// Reuse a flat backing slice for tags to avoid per-entry []string heap headers.
	tagPool := make([]string, 0, 32000)

	for len(content) > 0 {
		var line string
		if nl := strings.IndexByte(content, '\n'); nl >= 0 {
			line = content[:nl]
			content = content[nl+1:]
		} else {
			line = content
			content = ""
		}
		if len(line) > 0 && line[len(line)-1] == '\r' {
			line = line[:len(line)-1]
		}
		if line == "" {
			continue
		}

		// Column 0: word
		t1 := strings.IndexByte(line, '\t')
		if t1 <= 0 {
			continue
		}
		word := line[:t1]
		rest := line[t1+1:]

		// Column 1: phonetic
		t2 := strings.IndexByte(rest, '\t')
		if t2 < 0 {
			continue
		}
		phonetic := rest[:t2]
		rest = rest[t2+1:]

		// Column 2: translation
		var trans, pos, tagRaw, exchange string
		if t3 := strings.IndexByte(rest, '\t'); t3 < 0 {
			trans = rest
			rest = ""
		} else {
			trans = rest[:t3]
			rest = rest[t3+1:]
			// Column 3: pos
			if t4 := strings.IndexByte(rest, '\t'); t4 < 0 {
				pos = rest
				rest = ""
			} else {
				pos = rest[:t4]
				rest = rest[t4+1:]
				// Column 4: tags
				if t5 := strings.IndexByte(rest, '\t'); t5 < 0 {
					tagRaw = rest
					rest = ""
				} else {
					tagRaw = rest[:t5]
					rest = rest[t5+1:]
					// Column 5: exchange
					if t6 := strings.IndexByte(rest, '\t'); t6 < 0 {
						exchange = rest
					} else {
						exchange = rest[:t6]
					}
				}
			}
		}

		if strings.IndexByte(trans, '\\') >= 0 {
			trans = strings.ReplaceAll(trans, `\n`, "\n")
		}
		var tags []string
		if tagRaw != "" {
			startPool := len(tagPool)
			s := tagRaw
			for len(s) > 0 {
				for len(s) > 0 && s[0] == ' ' {
					s = s[1:]
				}
				if len(s) == 0 {
					break
				}
				sp := strings.IndexByte(s, ' ')
				if sp < 0 {
					tagPool = append(tagPool, s)
					break
				}
				tagPool = append(tagPool, s[:sp])
				s = s[sp+1:]
			}
			if len(tagPool) > startPool {
				tags = tagPool[startPool:len(tagPool):len(tagPool)]
			}
		}
		entries = append(entries, WordEntry{
			Word:        word,
			Lower:       lowerASCIIFast(word),
			Phonetic:    phonetic,
			Translation: trans,
			POS:         pos,
			Tags:        tags,
			Exchange:    exchange,
		})
	}

	// Ensure sorted by Lower for binary-search prefix queries.
	if !sort.SliceIsSorted(entries, func(i, j int) bool { return entries[i].Lower < entries[j].Lower }) {
		sort.Slice(entries, func(i, j int) bool { return entries[i].Lower < entries[j].Lower })
	}

	index := make(map[string]int, len(entries))
	lemmaMap := make(map[string]string, len(entries))
	for i := range entries {
		index[entries[i].Lower] = i
	}
	for i := range entries {
		ex := entries[i].Exchange
		if ex == "" {
			continue
		}
		selfLower := entries[i].Lower
		for len(ex) > 0 {
			var pair string
			if slash := strings.IndexByte(ex, '/'); slash >= 0 {
				pair = ex[:slash]
				ex = ex[slash+1:]
			} else {
				pair = ex
				ex = ""
			}
			colon := strings.IndexByte(pair, ':')
			if colon != 1 || colon+1 >= len(pair) {
				continue
			}
			k := pair[0]
			vLower := lowerASCIIFast(strings.TrimSpace(pair[2:]))
			if vLower == "" || vLower == selfLower {
				continue
			}
			switch k {
			case '0':
				if _, exists := index[vLower]; exists {
					lemmaMap[selfLower] = vLower
				}
			case 'p', 'd', 'i', '3', 's', 'r', 't':
				if _, exists := lemmaMap[vLower]; !exists {
					lemmaMap[vLower] = selfLower
				}
			}
		}
	}

	d.mu.Lock()
	d.entries = entries
	d.index = index
	d.lemmaMap = lemmaMap
	d.mu.Unlock()
	return nil
}

// LookupResult holds exact match and/or lemmatized match.
type LookupResult struct {
	Exact     *WordEntry
	Lemma     *WordEntry
	LemmaNote string
}

// Lookup searches for an exact word and resolves basic lemmatization if needed.
func (d *LocalDict) Lookup(word string) LookupResult {
	d.mu.RLock()
	defer d.mu.RUnlock()

	key := strings.ToLower(strings.TrimSpace(word))
	if key == "" {
		return LookupResult{}
	}

	var res LookupResult
	if idx, ok := d.index[key]; ok {
		e := d.entries[idx]
		res.Exact = &e
		if lemmaKey, ok := d.lemmaMap[key]; ok && lemmaKey != key {
			if lIdx, ok := d.index[lemmaKey]; ok {
				le := d.entries[lIdx]
				res.Lemma = &le
				res.LemmaNote = fmt.Sprintf("原形: %s", le.Word)
			}
		}
		return res
	}

	// Try exchange-derived lemma map first.
	if lemmaKey, ok := d.lemmaMap[key]; ok {
		if lIdx, ok := d.index[lemmaKey]; ok {
			le := d.entries[lIdx]
			res.Lemma = &le
			res.LemmaNote = fmt.Sprintf("词形还原: %s → %s", key, le.Word)
			return res
		}
	}

	// Fallback to suffix-stripping morphological rules.
	for _, cand := range ruleLemmaCandidates(key) {
		if lIdx, ok := d.index[cand]; ok {
			le := d.entries[lIdx]
			res.Lemma = &le
			res.LemmaNote = fmt.Sprintf("词形还原: %s → %s", key, le.Word)
			return res
		}
	}
	return res
}

// PrefixSearch returns up to limit words starting with prefix (excluding exact match if excludeExact is true).
func (d *LocalDict) PrefixSearch(prefix string, limit int, excludeExact bool) []WordEntry {
	d.mu.RLock()
	defer d.mu.RUnlock()

	p := strings.ToLower(strings.TrimSpace(prefix))
	if p == "" || limit <= 0 || len(d.entries) == 0 {
		return nil
	}

	start := sort.Search(len(d.entries), func(i int) bool {
		return d.entries[i].Lower >= p
	})

	// Scan a bounded window of prefix matches and rank exam/short words first.
	const maxScan = 250
	candidates := make([]WordEntry, 0, 32)
	for i := start; i < len(d.entries) && len(candidates) < maxScan; i++ {
		if !strings.HasPrefix(d.entries[i].Lower, p) {
			break
		}
		if excludeExact && d.entries[i].Lower == p {
			continue
		}
		candidates = append(candidates, d.entries[i])
	}
	if len(candidates) == 0 {
		return nil
	}

	sort.SliceStable(candidates, func(i, j int) bool {
		si := prefixRank(candidates[i])
		sj := prefixRank(candidates[j])
		if si != sj {
			return si > sj
		}
		if len(candidates[i].Lower) != len(candidates[j].Lower) {
			return len(candidates[i].Lower) < len(candidates[j].Lower)
		}
		return candidates[i].Lower < candidates[j].Lower
	})

	if len(candidates) > limit {
		candidates = candidates[:limit]
	}
	return candidates
}

func prefixRank(e WordEntry) int {
	score := 0
	if len(e.Tags) > 0 {
		score += 100
		for _, t := range e.Tags {
			switch t {
			case "CET4", "GK", "ZK":
				score += 30
			case "CET6", "IELTS", "TOEFL", "KY":
				score += 20
			default:
				score += 10
			}
		}
	}
	if e.Phonetic != "" {
		score += 5
	}
	return score
}

func ruleLemmaCandidates(w string) []string {
	if len(w) < 3 {
		return nil
	}
	var out []string
	add := func(s string) {
		if len(s) >= 2 && s != w {
			out = append(out, s)
		}
	}

	// Plurals / 3rd-person singular.
	if strings.HasSuffix(w, "ies") && len(w) > 4 {
		add(w[:len(w)-3] + "y")
	}
	if strings.HasSuffix(w, "ves") && len(w) > 4 {
		add(w[:len(w)-3] + "f")
		add(w[:len(w)-3] + "fe")
	}
	if strings.HasSuffix(w, "es") && len(w) > 3 {
		add(w[:len(w)-2])
		add(w[:len(w)-1])
	}
	if strings.HasSuffix(w, "s") && !strings.HasSuffix(w, "ss") {
		add(w[:len(w)-1])
	}

	// Past tense / past participle.
	if strings.HasSuffix(w, "ied") && len(w) > 4 {
		add(w[:len(w)-3] + "y")
	}
	if strings.HasSuffix(w, "ed") && len(w) > 3 {
		stem := w[:len(w)-2]
		add(stem)
		add(stem + "e")
		if len(stem) >= 2 && stem[len(stem)-1] == stem[len(stem)-2] {
			add(stem[:len(stem)-1])
		}
	}

	// Present participle / gerund.
	if strings.HasSuffix(w, "ing") && len(w) > 4 {
		stem := w[:len(w)-3]
		add(stem)
		add(stem + "e")
		if len(stem) >= 2 && stem[len(stem)-1] == stem[len(stem)-2] {
			add(stem[:len(stem)-1])
		}
		if strings.HasSuffix(stem, "y") {
			add(stem[:len(stem)-1] + "ie")
		}
	}

	// Comparatives & superlatives.
	if strings.HasSuffix(w, "ier") && len(w) > 4 {
		add(w[:len(w)-3] + "y")
	}
	if strings.HasSuffix(w, "iest") && len(w) > 5 {
		add(w[:len(w)-4] + "y")
	}
	if strings.HasSuffix(w, "er") && len(w) > 3 {
		stem := w[:len(w)-2]
		add(stem)
		add(stem + "e")
		if len(stem) >= 2 && stem[len(stem)-1] == stem[len(stem)-2] {
			add(stem[:len(stem)-1])
		}
	}
	if strings.HasSuffix(w, "est") && len(w) > 4 {
		stem := w[:len(w)-3]
		add(stem)
		add(stem + "e")
		if len(stem) >= 2 && stem[len(stem)-1] == stem[len(stem)-2] {
			add(stem[:len(stem)-1])
		}
	}

	return out
}

// ParseDefinitions parses ECDICT multi-line Chinese translations into POS-grouped definitions.
func ParseDefinitions(translation string) []POSDefinition {
	if strings.TrimSpace(translation) == "" {
		return nil
	}
	lines := strings.Split(translation, "\n")
	var defs []POSDefinition
	posIndex := make(map[string]int)

	for _, raw := range lines {
		line := strings.TrimSpace(raw)
		if line == "" {
			continue
		}
		pos, body := splitPOSPrefix(line)
		if idx, ok := posIndex[pos]; ok {
			defs[idx].Meanings = append(defs[idx].Meanings, body)
		} else {
			posIndex[pos] = len(defs)
			defs = append(defs, POSDefinition{
				POS:      pos,
				Meanings: []string{body},
			})
		}
	}
	return defs
}

func splitPOSPrefix(line string) (string, string) {
	prefixes := []string{
		"n.", "v.", "vt.", "vi.", "adj.", "adv.", "a.", "ad.",
		"prep.", "conj.", "pron.", "int.", "interj.", "art.", "num.", "aux.", "abbr.", "pl.",
		"[网络]", "[计]", "[医]", "[法]", "[经]",
	}
	for _, p := range prefixes {
		if strings.HasPrefix(line, p) {
			rest := strings.TrimSpace(line[len(p):])
			if rest != "" {
				return p, rest
			}
		}
	}
	return "", line
}

// CompactSummary produces a single-line concise summary for search result subtitles.
func CompactSummary(translation string, maxRunes int) string {
	lines := strings.Split(translation, "\n")
	parts := make([]string, 0, len(lines))
	for _, line := range lines {
		line = strings.TrimSpace(line)
		if line == "" || strings.HasPrefix(line, "[网络]") {
			continue
		}
		parts = append(parts, line)
	}
	if len(parts) == 0 {
		parts = append(parts, strings.TrimSpace(strings.ReplaceAll(translation, "\n", "；")))
	}
	joined := strings.Join(parts, "；")
	runes := []rune(joined)
	if maxRunes > 0 && len(runes) > maxRunes {
		return string(runes[:maxRunes-1]) + "…"
	}
	return joined
}

// FormatExchange renders ECDICT's compact exchange string into readable Chinese labels.
func FormatExchange(exchange string) string {
	if strings.TrimSpace(exchange) == "" {
		return ""
	}
	labels := map[string]string{
		"p": "过去式",
		"d": "过去分词",
		"i": "现在分词",
		"3": "第三人称单数",
		"s": "复数",
		"r": "比较级",
		"t": "最高级",
		"0": "原形",
	}
	order := []string{"0", "3", "p", "d", "i", "s", "r", "t"}
	values := make(map[string]string)
	for _, pair := range strings.Split(exchange, "/") {
		k, v, ok := strings.Cut(pair, ":")
		if !ok || strings.TrimSpace(v) == "" {
			continue
		}
		if _, known := labels[k]; known {
			values[k] = strings.TrimSpace(v)
		}
	}
	var out []string
	for _, k := range order {
		if v, ok := values[k]; ok {
			out = append(out, labels[k]+" "+v)
		}
	}
	return strings.Join(out, " · ")
}

// ExtractKeyWords scans an English passage offline using the compact dictionary
// and returns up to limit high-value exam words (IELTS/TOEFL/GRE/CET6/KY),
// lemmatized and deduplicated in reading order.
func (d *LocalDict) ExtractKeyWords(text string, limit int) []WordEntry {
	if limit <= 0 || strings.TrimSpace(text) == "" {
		return nil
	}
	d.mu.RLock()
	ready := len(d.entries) > 0
	d.mu.RUnlock()
	if !ready {
		return nil
	}

	tokens := splitEnglishTokens(text)
	seen := make(map[string]bool)
	type scored struct {
		entry WordEntry
		score int
		order int
	}
	var found []scored

	for idx, tok := range tokens {
		if len(tok) < 4 {
			continue
		}
		res := d.Lookup(tok)
		e := res.Lemma
		if e == nil {
			e = res.Exact
		}
		if e == nil || seen[e.Lower] {
			continue
		}
		score := examWordScore(e.Tags)
		if score <= 0 {
			continue
		}
		seen[e.Lower] = true
		found = append(found, scored{entry: *e, score: score, order: idx})
	}

	if len(found) == 0 {
		return nil
	}
	sort.SliceStable(found, func(i, j int) bool {
		if found[i].score != found[j].score {
			return found[i].score > found[j].score
		}
		return found[i].order < found[j].order
	})
	if len(found) > limit {
		found = found[:limit]
	}
	// Restore reading order among the selected top keywords.
	sort.Slice(found, func(i, j int) bool { return found[i].order < found[j].order })

	out := make([]WordEntry, len(found))
	for i, s := range found {
		out[i] = s.entry
	}
	return out
}

func splitEnglishTokens(s string) []string {
	var tokens []string
	start := -1
	for i := 0; i <= len(s); i++ {
		var isLetter bool
		if i < len(s) {
			c := s[i]
			isLetter = (c >= 'a' && c <= 'z') || (c >= 'A' && c <= 'Z')
		}
		if isLetter {
			if start < 0 {
				start = i
			}
		} else if start >= 0 {
			tokens = append(tokens, strings.ToLower(s[start:i]))
			start = -1
		}
	}
	return tokens
}

func examWordScore(tags []string) int {
	if len(tags) == 0 {
		return 0
	}
	hasBasic := false
	score := 0
	for _, t := range tags {
		switch t {
		case "ZK":
			hasBasic = true
		case "GK":
			score += 1
		case "CET4":
			score += 3
		case "CET6":
			score += 12
		case "KY":
			score += 14
		case "IELTS":
			score += 18
		case "TOEFL":
			score += 18
		case "GRE":
			score += 22
		}
	}
	// Skip very elementary middle-school words unless they also appear in advanced exams.
	if hasBasic && score < 18 {
		return 0
	}
	if score < 12 {
		return 0
	}
	return score
}

