package main

import (
	"archive/zip"
	"bytes"
	"crypto/sha256"
	"encoding/binary"
	"encoding/hex"
	"encoding/json"
	"encoding/xml"
	"errors"
	"fmt"
	"html"
	"io"
	"net/url"
	"os"
	"path"
	"path/filepath"
	"regexp"
	"runtime"
	"sort"
	"strings"
	"sync"
	"time"
	"unicode"
	"unicode/utf16"
	"unicode/utf8"
)

const (
	builtinBookID        = "builtin-guide"
	builtinBookTitle     = "摸鱼隐蔽阅读指南（内置示例）"
	maxImportFileBytes   = 32 * 1024 * 1024 // 32 MiB
	maxEPUBExpandedBytes = 64 * 1024 * 1024 // 64 MiB zip-bomb guard
	booksFileName        = "books.json"
	booksCacheDirName    = "books_cache"
)

var (
	errBuiltinImmutable = errors.New("built-in book cannot be removed")
	errBookNotFound     = errors.New("book not found")
	errFileTooLarge     = errors.New("file exceeds 32 MiB limit")
	errUnsupportedFmt   = errors.New("unsupported book format (only .txt, .md, .markdown, .epub)")

	reChapterCN        = regexp.MustCompile(`^(?:(?:正文|第[零一二三四五六七八九十百千万两〇0-9]+[卷集部篇]|卷[零一二三四五六七八九十百千万两〇0-9]+)[ \t　:：·\-—]+)?第[零一二三四五六七八九十百千万两〇0-9]+[章节回卷集部篇](?:[ \t　:：·、,，.\-—]+.{0,44})?$`)
	reChapterCNBracket = regexp.MustCompile(`^[【\[（(]第[零一二三四五六七八九十百千万两〇0-9]+[章节回卷集部篇][】\]）)](?:[ \t　:：·、,，.\-—]*.{0,44})?$`)
	reChapterCNCompact = regexp.MustCompile(`^第[零一二三四五六七八九十百千万两〇0-9]+[章节回卷集部篇][^ \t　:：·、,，.\-—]{1,24}$`)
	reChapterExtra     = regexp.MustCompile(`^(?:序章|楔子|引子|尾声|后记|番外)(?:[ \t　:：·、,，.\-—]+.{0,44})?$`)
	reChapterEN        = regexp.MustCompile(`(?i)^Chapter[ \t]+[0-9IVXLCDM]+(?:[ \t:：·.\-–—]+.{0,44})?$`)
	reChapterMD        = regexp.MustCompile(`^#{1,3}[ \t]+(.+)$`)
	reChapterNum       = regexp.MustCompile(`^[0-9]{1,4}[ \t　、.．:：\-—]+[^ \t　0-9].{0,32}$`)
)

type readerStore struct {
	ActiveBookID string     `json:"activeBookId"`
	Books        []BookMeta `json:"books"`
}

// ReaderEngine manages the local bookshelf, text decoding, EPUB extraction,
// chapter detection, paging, search, and stealth formatting.
type ReaderEngine struct {
	mu             sync.Mutex
	dataDir        string
	books          []BookMeta
	activeBookID   string
	activeRunes    []rune
	activeChapters []ChapterInfo
}

// NewReaderEngine creates a ReaderEngine backed by dataDir (or in-memory if empty).
func NewReaderEngine(dataDir string) *ReaderEngine {
	r := &ReaderEngine{}
	r.SetDataDir(dataDir)
	return r
}

// SetDataDir switches storage directory, loads books.json, and ensures the built-in book is available.
func (r *ReaderEngine) SetDataDir(dir string) {
	r.mu.Lock()
	defer r.mu.Unlock()

	r.dataDir = strings.TrimSpace(dir)
	r.books = nil
	r.activeBookID = ""
	r.activeRunes = nil
	r.activeChapters = nil

	if r.dataDir != "" {
		r.loadStoreLocked()
	}
	r.ensureBuiltinLocked()

	if r.findBookIndexLocked(r.activeBookID) < 0 {
		r.activeBookID = builtinBookID
	}
	if err := r.loadActiveBookLocked(); err != nil {
		// Fall back safely to the built-in book if a previously active file vanished.
		r.activeBookID = builtinBookID
		_ = r.loadActiveBookLocked()
	}
}

// Books returns a copy of all books on the bookshelf.
func (r *ReaderEngine) Books() []BookMeta {
	r.mu.Lock()
	defer r.mu.Unlock()

	out := make([]BookMeta, len(r.books))
	copy(out, r.books)
	return out
}

// ActiveBookID returns the currently selected book ID.
func (r *ReaderEngine) ActiveBookID() string {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.activeBookID
}

// SelectBook switches the active book and loads its text and chapter index.
func (r *ReaderEngine) SelectBook(id string) error {
	r.mu.Lock()
	defer r.mu.Unlock()

	idx := r.findBookIndexLocked(id)
	if idx < 0 {
		return errBookNotFound
	}
	prevID := r.activeBookID
	prevRunes := r.activeRunes
	prevChapters := r.activeChapters

	r.activeBookID = id
	if err := r.loadActiveBookLocked(); err != nil {
		r.activeBookID = prevID
		r.activeRunes = prevRunes
		r.activeChapters = prevChapters
		return err
	}
	r.saveStoreLocked()
	return nil
}

// ImportFile imports a local .txt / .md / .markdown / .epub file (max 32 MiB),
// normalizes its UTF-8 text, caches it, detects chapters, and selects it.
func (r *ReaderEngine) ImportFile(filePath string) (BookMeta, error) {
	cleaned := strings.TrimSpace(filePath)
	if cleaned == "" {
		return BookMeta{}, errors.New("empty file path")
	}
	absPath, err := filepath.Abs(cleaned)
	if err != nil {
		absPath = filepath.Clean(cleaned)
	}
	ext := strings.ToLower(filepath.Ext(absPath))
	var format string
	switch ext {
	case ".txt":
		format = "txt"
	case ".md", ".markdown":
		format = "md"
	case ".epub":
		format = "epub"
	default:
		return BookMeta{}, fmt.Errorf("%w: %s", errUnsupportedFmt, ext)
	}

	info, err := os.Stat(absPath)
	if err != nil {
		return BookMeta{}, err
	}
	if info.IsDir() {
		return BookMeta{}, errors.New("path is a directory")
	}
	if info.Size() > maxImportFileBytes {
		return BookMeta{}, errFileTooLarge
	}

	raw, err := readFileLimited(absPath, maxImportFileBytes)
	if err != nil {
		return BookMeta{}, err
	}

	baseTitle := strings.TrimSuffix(filepath.Base(absPath), filepath.Ext(absPath))
	if strings.TrimSpace(baseTitle) == "" {
		baseTitle = filepath.Base(absPath)
	}

	var title, text string
	if format == "epub" {
		epubTitle, extracted, err := extractEPUB(raw)
		if err != nil {
			return BookMeta{}, err
		}
		if strings.TrimSpace(epubTitle) != "" {
			title = strings.TrimSpace(epubTitle)
		} else {
			title = baseTitle
		}
		text = normalizeText(extracted)
	} else {
		decoded, err := decodeTextBytes(raw)
		if err != nil {
			return BookMeta{}, err
		}
		title = baseTitle
		text = normalizeText(decoded)
	}

	if text == "" {
		return BookMeta{}, errors.New("file contains no readable text")
	}

	runes := []rune(text)
	chapters := detectChapters(runes, title)
	now := time.Now()

	r.mu.Lock()
	defer r.mu.Unlock()

	existingIdx := r.findBookByPathLocked(absPath)
	var meta BookMeta
	if existingIdx >= 0 {
		meta = r.books[existingIdx]
		meta.Title = title
		meta.Path = absPath
		meta.Format = format
		meta.TotalChars = len(runes)
		meta.ChapterCount = len(chapters)
		meta.CurrentOffset = clampInt(meta.CurrentOffset, 0, max(0, len(runes)-1))
		meta.CurrentChapter = findChapterForOffset(chapters, meta.CurrentOffset)
		meta.UpdatedAt = now
		r.books[existingIdx] = meta
	} else {
		id := r.makeBookIDLocked(absPath)
		meta = BookMeta{
			ID:             id,
			Title:          title,
			Path:           absPath,
			Format:         format,
			TotalChars:     len(runes),
			CurrentOffset:  0,
			ChapterCount:   len(chapters),
			CurrentChapter: 0,
			UpdatedAt:      now,
		}
		r.books = append(r.books, meta)
	}

	if r.dataDir != "" {
		if err := r.writeBookCacheLocked(meta.ID, text); err != nil {
			return BookMeta{}, err
		}
	}

	r.activeBookID = meta.ID
	r.activeRunes = runes
	r.activeChapters = chapters
	r.saveStoreLocked()
	return meta, nil
}

// RemoveBook removes an imported book from the bookshelf and deletes its cached text.
// The built-in example book cannot be removed.
func (r *ReaderEngine) RemoveBook(id string) error {
	r.mu.Lock()
	defer r.mu.Unlock()

	if id == builtinBookID {
		return errBuiltinImmutable
	}
	idx := r.findBookIndexLocked(id)
	if idx < 0 {
		return errBookNotFound
	}
	r.books = append(r.books[:idx], r.books[idx+1:]...)

	if r.dataDir != "" {
		_ = os.Remove(r.bookCachePathLocked(id))
	}
	if r.activeBookID == id {
		r.activeBookID = builtinBookID
		_ = r.loadActiveBookLocked()
	}
	r.saveStoreLocked()
	return nil
}

// Chapters returns a copy of the detected chapter list for the active book.
func (r *ReaderEngine) Chapters() []ChapterInfo {
	r.mu.Lock()
	defer r.mu.Unlock()

	out := make([]ChapterInfo, len(r.activeChapters))
	copy(out, r.activeChapters)
	return out
}

// JumpChapter moves the active book reading offset to the given chapter index.
func (r *ReaderEngine) JumpChapter(chapterIdx int) {
	r.mu.Lock()
	defer r.mu.Unlock()

	if len(r.activeChapters) == 0 {
		return
	}
	chapterIdx = clampInt(chapterIdx, 0, len(r.activeChapters)-1)
	ch := r.activeChapters[chapterIdx]
	r.setOffsetLocked(ch.Offset)
}

// JumpOffset moves the active book reading offset to the given rune index.
func (r *ReaderEngine) JumpOffset(offset int) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.setOffsetLocked(offset)
}

// JumpPercent moves the active book reading offset to the given percentage (0..100).
func (r *ReaderEngine) JumpPercent(pct float64) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if len(r.activeRunes) == 0 {
		return
	}
	pct = clampFloat(pct, 0, 100)
	target := int(float64(len(r.activeRunes)-1) * pct / 100.0)
	r.setOffsetLocked(target)
}

// StepChapter moves relative to the current chapter (-1 for previous, +1 for next).
func (r *ReaderEngine) StepChapter(delta int) (ChapterInfo, bool) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if len(r.activeChapters) == 0 {
		return ChapterInfo{}, false
	}
	idx := r.findBookIndexLocked(r.activeBookID)
	cur := 0
	if idx >= 0 {
		cur = r.books[idx].CurrentChapter
	}
	next := clampInt(cur+delta, 0, len(r.activeChapters)-1)
	if next == cur && delta != 0 {
		return r.activeChapters[cur], false
	}
	ch := r.activeChapters[next]
	r.setOffsetLocked(ch.Offset)
	return ch, true
}

// NextPage advances the active book by one page and returns the new ReaderPage.
func (r *ReaderEngine) NextPage(charsPerPage, lines int) ReaderPage {
	r.mu.Lock()
	defer r.mu.Unlock()

	charsPerPage = clampInt(charsPerPage, 16, 120)
	lines = clampInt(lines, 1, 64)

	idx := r.findBookIndexLocked(r.activeBookID)
	if idx >= 0 && len(r.activeRunes) > 0 {
		_, nextOff := slicePageLines(r.activeRunes, r.books[idx].CurrentOffset, charsPerPage, lines)
		if nextOff > r.books[idx].CurrentOffset && nextOff < len(r.activeRunes) {
			r.setOffsetLocked(nextOff)
		}
	}
	return r.buildPageLocked(charsPerPage, lines, floatStyleCodeLog, langZhHans)
}

// PrevPage moves the active book back by one page and returns the new ReaderPage.
func (r *ReaderEngine) PrevPage(charsPerPage, lines int) ReaderPage {
	r.mu.Lock()
	defer r.mu.Unlock()

	charsPerPage = clampInt(charsPerPage, 16, 120)
	lines = clampInt(lines, 1, 64)

	idx := r.findBookIndexLocked(r.activeBookID)
	if idx >= 0 && len(r.activeRunes) > 0 && r.books[idx].CurrentOffset > 0 {
		prevOff := stepBackOffset(r.activeRunes, r.books[idx].CurrentOffset, charsPerPage*lines)
		r.setOffsetLocked(prevOff)
	}
	return r.buildPageLocked(charsPerPage, lines, floatStyleCodeLog, langZhHans)
}

// CurrentPage builds a ReaderPage snapshot at the current reading offset.
func (r *ReaderEngine) CurrentPage(charsPerPage, lines int, style string, lang langCode) ReaderPage {
	r.mu.Lock()
	defer r.mu.Unlock()

	charsPerPage = clampInt(charsPerPage, 16, 120)
	lines = clampInt(lines, 1, 64)
	return r.buildPageLocked(charsPerPage, lines, style, lang)
}

// Search performs a case-insensitive substring search in the active book.
func (r *ReaderEngine) Search(keyword string, limit int) []SearchHit {
	r.mu.Lock()
	defer r.mu.Unlock()

	kw := strings.TrimSpace(keyword)
	if kw == "" || len(r.activeRunes) == 0 {
		return nil
	}
	if limit <= 0 {
		limit = 20
	}
	kwRunes := toLowerRunes([]rune(kw))
	if len(kwRunes) == 0 || len(kwRunes) > len(r.activeRunes) {
		return nil
	}

	hay := toLowerRunes(r.activeRunes)
	var hits []SearchHit
	limitMatch := len(hay) - len(kwRunes)
	for i := 0; i <= limitMatch; i++ {
		if hay[i] != kwRunes[0] {
			continue
		}
		matched := true
		for j := 1; j < len(kwRunes); j++ {
			if hay[i+j] != kwRunes[j] {
				matched = false
				break
			}
		}
		if matched {
			hits = append(hits, SearchHit{
				Offset:  i,
				Snippet: buildSnippet(r.activeRunes, i, len(kwRunes)),
			})
			if len(hits) >= limit {
				break
			}
			i += len(kwRunes) - 1
		}
	}
	return hits
}

// FormatForBar formats a ReaderPage into multi-line floating bar text and single-line taskbar text.
func (r *ReaderEngine) FormatForBar(page ReaderPage, style string) (lines []string, taskbar string) {
	plain := strings.TrimSpace(page.BarPlain)
	srcLines := make([]string, 0, len(page.Lines))
	for _, l := range page.Lines {
		t := strings.TrimSpace(l)
		if t != "" {
			srcLines = append(srcLines, t)
		}
	}
	if len(srcLines) == 0 && plain != "" {
		srcLines = []string{plain}
	}
	if plain == "" && len(srcLines) > 0 {
		plain = strings.Join(srcLines, " ")
	}
	pct := clampInt(int(page.ProgressPct+0.5), 0, 100)
	ts := time.Now().Format("15:04:05")

	switch style {
	case floatStyleCodeLog:
		if len(srcLines) == 0 {
			return []string{fmt.Sprintf("[INFO] %s sync.worker: idle", ts)}, fmt.Sprintf("// [%03d%%] idle", pct)
		}
		lines = make([]string, len(srcLines))
		for i, l := range srcLines {
			if i == 0 {
				lines[i] = fmt.Sprintf("[INFO] %s sync.worker: %s", ts, l)
			} else {
				lines[i] = fmt.Sprintf("// [%03d%%] %s", pct, l)
			}
		}
		taskbar = fmt.Sprintf("// [%03d%%] %s", pct, plain)
		return lines, taskbar
	case floatStyleCard:
		lines = srcLines
		if plain == "" {
			taskbar = fmt.Sprintf("[%03d%%]", pct)
		} else {
			taskbar = fmt.Sprintf("%s  [%d%%]", plain, pct)
		}
		return lines, taskbar
	default: // floatStyleTransparent
		return srcLines, plain
	}
}

func (r *ReaderEngine) buildPageLocked(charsPerPage, lines int, style string, lang langCode) ReaderPage {
	idx := r.findBookIndexLocked(r.activeBookID)
	if idx < 0 {
		return ReaderPage{}
	}
	book := r.books[idx]
	total := len(r.activeRunes)
	offset := clampInt(book.CurrentOffset, 0, max(0, total-1))
	if total == 0 {
		offset = 0
	}

	pageLines, _ := slicePageLines(r.activeRunes, offset, charsPerPage, lines)
	barPlain := strings.TrimSpace(strings.Join(pageLines, " "))
	detail := buildDetailText(r.activeRunes, offset)

	chIdx := findChapterForOffset(r.activeChapters, offset)
	chTitle := book.Title
	if chIdx >= 0 && chIdx < len(r.activeChapters) {
		chTitle = r.activeChapters[chIdx].Title
	}

	var pct float64
	if total > 0 {
		pct = float64(offset) / float64(total) * 100
		if pct > 100 {
			pct = 100
		}
	}

	p := ReaderPage{
		BookID:       book.ID,
		BookTitle:    book.Title,
		ChapterTitle: chTitle,
		ChapterIndex: chIdx,
		ChapterCount: len(r.activeChapters),
		Offset:       offset,
		TotalRunes:   total,
		ProgressPct:  pct,
		Lines:        pageLines,
		DetailText:   detail,
		BarPlain:     barPlain,
	}
	if barPlain == "" {
		emptyHint := tr(lang, "暂无内容", "暫無內容", "No content")
		p.BarPlain = emptyHint
		p.Lines = []string{emptyHint}
	}
	p.BarDisguised = formatDisguisedLine(p.BarPlain, style, pct)
	return p
}

func formatDisguisedLine(plain, style string, progressPct float64) string {
	pct := clampInt(int(progressPct+0.5), 0, 100)
	switch style {
	case floatStyleCodeLog:
		return fmt.Sprintf("[INFO] %s sync.worker: %s", time.Now().Format("15:04:05"), plain)
	case floatStyleCard:
		return fmt.Sprintf("[%03d%%] %s", pct, plain)
	default:
		return plain
	}
}

func (r *ReaderEngine) setOffsetLocked(offset int) {
	idx := r.findBookIndexLocked(r.activeBookID)
	if idx < 0 {
		return
	}
	maxOff := 0
	if len(r.activeRunes) > 0 {
		maxOff = len(r.activeRunes) - 1
	}
	clamped := clampInt(offset, 0, maxOff)
	if r.books[idx].CurrentOffset == clamped {
		return
	}
	r.books[idx].CurrentOffset = clamped
	r.books[idx].CurrentChapter = findChapterForOffset(r.activeChapters, clamped)
	r.books[idx].UpdatedAt = time.Now()
	r.saveStoreLocked()
}

func (r *ReaderEngine) ensureBuiltinLocked() {
	builtinRunes := []rune(builtinGuideText())
	builtinChapters := detectChapters(builtinRunes, builtinBookTitle)

	idx := r.findBookIndexLocked(builtinBookID)
	if idx >= 0 {
		r.books[idx].Title = builtinBookTitle
		r.books[idx].Format = "builtin"
		r.books[idx].Path = ""
		r.books[idx].TotalChars = len(builtinRunes)
		r.books[idx].ChapterCount = len(builtinChapters)
		r.books[idx].CurrentOffset = clampInt(r.books[idx].CurrentOffset, 0, max(0, len(builtinRunes)-1))
		r.books[idx].CurrentChapter = findChapterForOffset(builtinChapters, r.books[idx].CurrentOffset)
		return
	}
	meta := BookMeta{
		ID:             builtinBookID,
		Title:          builtinBookTitle,
		Format:         "builtin",
		TotalChars:     len(builtinRunes),
		CurrentOffset:  0,
		ChapterCount:   len(builtinChapters),
		CurrentChapter: 0,
		UpdatedAt:      time.Now(),
	}
	r.books = append([]BookMeta{meta}, r.books...)
}

func (r *ReaderEngine) loadActiveBookLocked() error {
	idx := r.findBookIndexLocked(r.activeBookID)
	if idx < 0 {
		return errBookNotFound
	}
	meta := r.books[idx]
	var text string
	if meta.ID == builtinBookID {
		text = normalizeText(builtinGuideText())
	} else {
		var err error
		text, err = r.readBookTextLocked(meta)
		if err != nil {
			return err
		}
	}
	runes := []rune(text)
	chapters := detectChapters(runes, meta.Title)

	meta.TotalChars = len(runes)
	meta.ChapterCount = len(chapters)
	meta.CurrentOffset = clampInt(meta.CurrentOffset, 0, max(0, len(runes)-1))
	meta.CurrentChapter = findChapterForOffset(chapters, meta.CurrentOffset)
	r.books[idx] = meta
	r.activeRunes = runes
	r.activeChapters = chapters
	return nil
}

func (r *ReaderEngine) readBookTextLocked(meta BookMeta) (string, error) {
	if r.dataDir != "" {
		cachePath := r.bookCachePathLocked(meta.ID)
		if data, err := os.ReadFile(cachePath); err == nil {
			return normalizeText(string(data)), nil
		}
	}
	if meta.Path == "" {
		return "", errors.New("book source file unavailable")
	}
	raw, err := readFileLimited(meta.Path, maxImportFileBytes)
	if err != nil {
		return "", err
	}
	var text string
	if meta.Format == "epub" {
		_, extracted, err := extractEPUB(raw)
		if err != nil {
			return "", err
		}
		text = normalizeText(extracted)
	} else {
		decoded, err := decodeTextBytes(raw)
		if err != nil {
			return "", err
		}
		text = normalizeText(decoded)
	}
	if r.dataDir != "" {
		_ = r.writeBookCacheLocked(meta.ID, text)
	}
	return text, nil
}

func (r *ReaderEngine) loadStoreLocked() {
	if r.dataDir == "" {
		return
	}
	data, err := os.ReadFile(filepath.Join(r.dataDir, booksFileName))
	if err != nil {
		return
	}
	var store readerStore
	if err := json.Unmarshal(data, &store); err != nil {
		return
	}
	r.activeBookID = store.ActiveBookID
	r.books = store.Books
}

func (r *ReaderEngine) saveStoreLocked() {
	if r.dataDir == "" {
		return
	}
	if err := os.MkdirAll(r.dataDir, 0o755); err != nil {
		return
	}
	store := readerStore{
		ActiveBookID: r.activeBookID,
		Books:        r.books,
	}
	data, err := json.MarshalIndent(store, "", "  ")
	if err != nil {
		return
	}
	_ = writeFileAtomic(filepath.Join(r.dataDir, booksFileName), data)
}

func (r *ReaderEngine) bookCachePathLocked(id string) string {
	return filepath.Join(r.dataDir, booksCacheDirName, id+".txt")
}

func (r *ReaderEngine) writeBookCacheLocked(id, text string) error {
	dir := filepath.Join(r.dataDir, booksCacheDirName)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return err
	}
	return writeFileAtomic(filepath.Join(dir, id+".txt"), []byte(text))
}

func (r *ReaderEngine) findBookIndexLocked(id string) int {
	for i := range r.books {
		if r.books[i].ID == id {
			return i
		}
	}
	return -1
}

func (r *ReaderEngine) findBookByPathLocked(absPath string) int {
	target := filepath.Clean(absPath)
	for i := range r.books {
		if r.books[i].Path == "" {
			continue
		}
		cur := filepath.Clean(r.books[i].Path)
		if runtime.GOOS == "windows" {
			if strings.EqualFold(cur, target) {
				return i
			}
		} else if cur == target {
			return i
		}
	}
	return -1
}

func (r *ReaderEngine) makeBookIDLocked(absPath string) string {
	norm := filepath.Clean(absPath)
	if runtime.GOOS == "windows" {
		norm = strings.ToLower(norm)
	}
	sum := sha256.Sum256([]byte(norm))
	base := "book-" + hex.EncodeToString(sum[:6])
	id := base
	for n := 1; r.findBookIndexLocked(id) >= 0; n++ {
		id = fmt.Sprintf("%s-%d", base, n)
	}
	return id
}

func writeFileAtomic(dst string, data []byte) error {
	dir := filepath.Dir(dst)
	tmp, err := os.CreateTemp(dir, ".moyu-*.tmp")
	if err != nil {
		return err
	}
	tmpName := tmp.Name()
	if _, err := tmp.Write(data); err != nil {
		_ = tmp.Close()
		_ = os.Remove(tmpName)
		return err
	}
	if err := tmp.Close(); err != nil {
		_ = os.Remove(tmpName)
		return err
	}
	if err := os.Rename(tmpName, dst); err != nil {
		_ = os.Remove(tmpName)
		return err
	}
	return nil
}

func readFileLimited(p string, maxBytes int64) ([]byte, error) {
	f, err := os.Open(p)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	data, err := io.ReadAll(io.LimitReader(f, maxBytes+1))
	if err != nil {
		return nil, err
	}
	if int64(len(data)) > maxBytes {
		return nil, errFileTooLarge
	}
	return data, nil
}

func decodeTextBytes(raw []byte) (string, error) {
	if len(raw) == 0 {
		return "", nil
	}
	// UTF-8 BOM
	if len(raw) >= 3 && raw[0] == 0xEF && raw[1] == 0xBB && raw[2] == 0xBF {
		body := raw[3:]
		if utf8.Valid(body) {
			return string(body), nil
		}
		return decodeLegacyChinese(body)
	}
	// UTF-16 LE BOM
	if len(raw) >= 2 && raw[0] == 0xFF && raw[1] == 0xFE {
		return decodeUTF16(raw[2:], binary.LittleEndian), nil
	}
	// UTF-16 BE BOM
	if len(raw) >= 2 && raw[0] == 0xFE && raw[1] == 0xFF {
		return decodeUTF16(raw[2:], binary.BigEndian), nil
	}
	if utf8.Valid(raw) {
		return string(raw), nil
	}
	return decodeLegacyChinese(raw)
}

func decodeUTF16(raw []byte, order binary.ByteOrder) string {
	n := len(raw) / 2
	if n == 0 {
		return ""
	}
	u16 := make([]uint16, n)
	for i := 0; i < n; i++ {
		u16[i] = order.Uint16(raw[i*2:])
	}
	return string(utf16.Decode(u16))
}

func normalizeText(s string) string {
	if s == "" {
		return ""
	}
	s = strings.ReplaceAll(s, "\x00", "")
	s = strings.ReplaceAll(s, "\r\n", "\n")
	s = strings.ReplaceAll(s, "\r", "\n")
	rawLines := strings.Split(s, "\n")

	out := make([]string, 0, len(rawLines))
	blankRun := 0
	for _, line := range rawLines {
		trimmed := strings.TrimRight(line, " \t\f\v")
		if strings.TrimSpace(trimmed) == "" {
			if len(out) == 0 {
				continue
			}
			blankRun++
			if blankRun == 1 {
				out = append(out, "")
			}
			continue
		}
		blankRun = 0
		out = append(out, trimmed)
	}
	for len(out) > 0 && out[len(out)-1] == "" {
		out = out[:len(out)-1]
	}
	return strings.Join(out, "\n")
}

func detectChapters(runes []rune, bookTitle string) []ChapterInfo {
	var chapters []ChapterInfo
	var numFallback []ChapterInfo
	n := len(runes)
	lineStart := 0
	for i := 0; i <= n; i++ {
		if i < n && runes[i] != '\n' {
			continue
		}
		rawLine := string(runes[lineStart:i])
		if title, ok := matchChapterHeading(rawLine); ok {
			chapters = append(chapters, ChapterInfo{
				Index:  len(chapters),
				Title:  title,
				Offset: lineStart,
			})
		} else if title, ok := matchNumericChapterHeading(rawLine); ok {
			numFallback = append(numFallback, ChapterInfo{
				Index:  len(numFallback),
				Title:  title,
				Offset: lineStart,
			})
		}
		lineStart = i + 1
	}

	if len(chapters) == 0 && len(numFallback) >= 2 {
		chapters = numFallback
	}

	if len(chapters) == 0 {
		fallback := strings.TrimSpace(bookTitle)
		if fallback == "" {
			fallback = "正文"
		}
		return []ChapterInfo{{
			Index:  0,
			Title:  fallback,
			Offset: 0,
		}}
	}

	// If significant text precedes the first heading, expose offset 0 as an initial entry.
	if chapters[0].Offset > 30 {
		hasContent := false
		for i := 0; i < chapters[0].Offset && i < n; i++ {
			if !unicode.IsSpace(runes[i]) {
				hasContent = true
				break
			}
		}
		if hasContent {
			shifted := make([]ChapterInfo, 0, len(chapters)+1)
			shifted = append(shifted, ChapterInfo{Index: 0, Title: "前言 / 开头", Offset: 0})
			for _, ch := range chapters {
				ch.Index = len(shifted)
				shifted = append(shifted, ch)
			}
			chapters = shifted
		}
	}
	return chapters
}

func matchChapterHeading(line string) (string, bool) {
	trimmed := strings.TrimSpace(line)
	if trimmed == "" {
		return "", false
	}
	runeCount := utf8.RuneCountInString(trimmed)
	if runeCount > 64 {
		return "", false
	}
	if m := reChapterMD.FindStringSubmatch(trimmed); len(m) == 2 {
		t := strings.TrimSpace(m[1])
		if t != "" {
			return t, true
		}
	}
	// Reject prose sentences containing Chinese full-stop.
	if strings.ContainsRune(trimmed, '。') {
		return "", false
	}
	if reChapterCN.MatchString(trimmed) || reChapterCNBracket.MatchString(trimmed) || reChapterExtra.MatchString(trimmed) || reChapterEN.MatchString(trimmed) {
		return trimmed, true
	}
	if runeCount <= 30 && !strings.ContainsAny(trimmed, "，。！？；“”\"!?;") && reChapterCNCompact.MatchString(trimmed) {
		return trimmed, true
	}
	return "", false
}

func matchNumericChapterHeading(line string) (string, bool) {
	trimmed := strings.TrimSpace(line)
	if trimmed == "" {
		return "", false
	}
	runeCount := utf8.RuneCountInString(trimmed)
	if runeCount > 40 {
		return "", false
	}
	if strings.ContainsAny(trimmed, "。！？；“”\"!?;") {
		return "", false
	}
	if reChapterNum.MatchString(trimmed) {
		return trimmed, true
	}
	return "", false
}

func findChapterForOffset(chapters []ChapterInfo, offset int) int {
	if len(chapters) == 0 {
		return 0
	}
	idx := sort.Search(len(chapters), func(i int) bool {
		return chapters[i].Offset > offset
	}) - 1
	if idx < 0 {
		return 0
	}
	return idx
}

func isReaderSpace(r rune) bool {
	return unicode.IsSpace(r) || r == '\u3000'
}

// slicePageLines extracts up to maxLines lines (each <= charsPerPage runes) starting at offset,
// collapsing excessive whitespace so every stealth bar line stays crisp and compact.
// It returns the formatted lines and the next rune offset in runes.
func slicePageLines(runes []rune, offset, charsPerPage, maxLines int) ([]string, int) {
	n := len(runes)
	if n == 0 || charsPerPage <= 0 || maxLines <= 0 {
		return nil, 0
	}
	i := clampInt(offset, 0, n-1)
	for i < n && isReaderSpace(runes[i]) {
		i++
	}
	if i >= n {
		return nil, n
	}

	lines := make([]string, 0, maxLines)
	var cur []rune
	pendingSpace := false
	lineStart := true

	flushLine := func() {
		if len(cur) > 0 {
			lines = append(lines, strings.TrimSpace(string(cur)))
			cur = cur[:0]
		}
		pendingSpace = false
		lineStart = true
	}

	for i < n && len(lines) < maxLines {
		ch := runes[i]
		if isReaderSpace(ch) {
			hasNewline := false
			for i < n && isReaderSpace(runes[i]) {
				if runes[i] == '\n' {
					hasNewline = true
				}
				i++
			}
			if lineStart {
				continue
			}
			// On multi-line bars, honor paragraph breaks once a line is reasonably filled.
			if maxLines > 1 && hasNewline && len(cur) >= charsPerPage/2 {
				flushLine()
				continue
			}
			pendingSpace = true
			continue
		}

		if pendingSpace && len(cur) > 0 {
			if len(cur)+1 >= charsPerPage {
				flushLine()
				if len(lines) >= maxLines {
					break
				}
			} else {
				cur = append(cur, ' ')
			}
			pendingSpace = false
		}

		cur = append(cur, ch)
		lineStart = false
		i++

		if len(cur) >= charsPerPage {
			flushLine()
		}
	}

	if len(cur) > 0 && len(lines) < maxLines {
		flushLine()
	}

	for i < n && isReaderSpace(runes[i]) {
		i++
	}
	return lines, i
}

// stepBackOffset walks backwards from offset by approximately targetRunes normalized display runes.
func stepBackOffset(runes []rune, offset, targetRunes int) int {
	if offset <= 0 || len(runes) == 0 || targetRunes <= 0 {
		return 0
	}
	i := clampInt(offset, 0, len(runes))
	for i > 0 && isReaderSpace(runes[i-1]) {
		i--
	}
	counted := 0
	inSpace := false
	for i > 0 && counted < targetRunes {
		i--
		if isReaderSpace(runes[i]) {
			if !inSpace {
				counted++
				inSpace = true
			}
		} else {
			counted++
			inSpace = false
		}
	}
	for i < offset && isReaderSpace(runes[i]) {
		i++
	}
	if i < 0 {
		return 0
	}
	return i
}

func buildDetailText(runes []rune, offset int) string {
	n := len(runes)
	if n == 0 {
		return ""
	}
	offset = clampInt(offset, 0, n-1)
	const beforeBudget = 120
	const afterBudget = 680
	const minContextRunes = 320

	start := offset - beforeBudget
	if start < 0 {
		start = 0
	}
	end := offset + afterBudget
	if end > n {
		end = n
		// Keep a generous reading excerpt when approaching the end of a book.
		if end-start < minContextRunes {
			start = max(0, end-minContextRunes)
		}
	} else {
		// Prefer ending cleanly at a newline or sentence punctuation nearby.
		limit := min(n, end+60)
		for k := end; k < limit; k++ {
			if runes[k] == '\n' || runes[k] == '。' || runes[k] == '!' || runes[k] == '！' || runes[k] == '?' || runes[k] == '？' {
				end = k + 1
				break
			}
		}
	}
	if start > 0 {
		// Prefer starting cleanly on a paragraph break if it preserves enough context.
		for k := start; k < offset; k++ {
			if runes[k] == '\n' {
				if end-(k+1) >= minContextRunes || n < minContextRunes {
					start = k + 1
				}
				break
			}
		}
	}
	return strings.TrimSpace(string(runes[start:end]))
}

func buildSnippet(runes []rune, matchOff, matchLen int) string {
	const before = 16
	const after = 28
	start := max(0, matchOff-before)
	end := min(len(runes), matchOff+matchLen+after)

	var b strings.Builder
	if start > 0 {
		b.WriteRune('…')
	}
	prevSpace := false
	for i := start; i < end; i++ {
		if isReaderSpace(runes[i]) {
			if !prevSpace && b.Len() > 0 {
				b.WriteRune(' ')
				prevSpace = true
			}
			continue
		}
		b.WriteRune(runes[i])
		prevSpace = false
	}
	if end < len(runes) {
		b.WriteRune('…')
	}
	return strings.TrimSpace(b.String())
}

func toLowerRunes(in []rune) []rune {
	out := make([]rune, len(in))
	for i, r := range in {
		out[i] = unicode.ToLower(r)
	}
	return out
}

// --- Pure stdlib EPUB extractor ---

func extractEPUB(raw []byte) (string, string, error) {
	zr, err := zip.NewReader(bytes.NewReader(raw), int64(len(raw)))
	if err != nil {
		return "", "", fmt.Errorf("invalid epub zip: %w", err)
	}
	entries := make(map[string]*zip.File, len(zr.File))
	entriesLower := make(map[string]*zip.File, len(zr.File))
	for _, f := range zr.File {
		key := normalizeZipPath(f.Name)
		entries[key] = f
		entriesLower[strings.ToLower(key)] = f
	}
	lookup := func(p string) *zip.File {
		k := normalizeZipPath(p)
		if f, ok := entries[k]; ok {
			return f
		}
		return entriesLower[strings.ToLower(k)]
	}

	var totalRead int64
	readEntry := func(f *zip.File) ([]byte, error) {
		remaining := maxEPUBExpandedBytes - totalRead
		if remaining <= 0 {
			return nil, errors.New("epub expanded content exceeds safety limit")
		}
		rc, err := f.Open()
		if err != nil {
			return nil, err
		}
		defer rc.Close()
		data, err := io.ReadAll(io.LimitReader(rc, remaining+1))
		if err != nil {
			return nil, err
		}
		if int64(len(data)) > remaining {
			return nil, errors.New("epub expanded content exceeds safety limit")
		}
		totalRead += int64(len(data))
		return data, nil
	}

	containerFile := lookup("META-INF/container.xml")
	if containerFile == nil {
		return "", "", errors.New("epub missing META-INF/container.xml")
	}
	containerData, err := readEntry(containerFile)
	if err != nil {
		return "", "", err
	}
	opfPath := parseEPUBContainer(containerData)
	if opfPath == "" {
		return "", "", errors.New("epub container.xml missing rootfile")
	}
	opfFile := lookup(opfPath)
	if opfFile == nil {
		return "", "", fmt.Errorf("epub missing OPF package: %s", opfPath)
	}
	opfData, err := readEntry(opfFile)
	if err != nil {
		return "", "", err
	}

	title, hrefs := parseEPUBOPF(opfData, opfPath)
	if len(hrefs) == 0 {
		return title, "", errors.New("epub spine has no readable chapters")
	}

	var sections []string
	for _, href := range hrefs {
		f := lookup(href)
		if f == nil {
			continue
		}
		data, err := readEntry(f)
		if err != nil {
			return title, "", err
		}
		decoded, err := decodeTextBytes(data)
		if err != nil {
			decoded = string(data)
		}
		plain := htmlToText(decoded)
		plain = normalizeText(plain)
		if plain != "" {
			sections = append(sections, plain)
		}
	}
	if len(sections) == 0 {
		return title, "", errors.New("epub contains no extractable text")
	}
	return title, strings.Join(sections, "\n\n"), nil
}

func normalizeZipPath(p string) string {
	p = strings.ReplaceAll(p, "\\", "/")
	p = strings.TrimPrefix(p, "/")
	cleaned := path.Clean(p)
	return strings.TrimPrefix(cleaned, "/")
}

func parseEPUBContainer(data []byte) string {
	dec := xml.NewDecoder(bytes.NewReader(data))
	for {
		tok, err := dec.Token()
		if err != nil {
			break
		}
		se, ok := tok.(xml.StartElement)
		if !ok || !strings.EqualFold(se.Name.Local, "rootfile") {
			continue
		}
		for _, attr := range se.Attr {
			if strings.EqualFold(attr.Name.Local, "full-path") && strings.TrimSpace(attr.Value) != "" {
				return normalizeZipPath(attr.Value)
			}
		}
	}
	return ""
}

type epubManifestItem struct {
	href      string
	mediaType string
}

func parseEPUBOPF(data []byte, opfPath string) (title string, spineHrefs []string) {
	dec := xml.NewDecoder(bytes.NewReader(data))
	manifest := make(map[string]epubManifestItem)
	var idrefs []string

	opfDir := path.Dir(normalizeZipPath(opfPath))
	if opfDir == "." {
		opfDir = ""
	}
	inTitle := false
	var titleBuf strings.Builder

	for {
		tok, err := dec.Token()
		if err != nil {
			break
		}
		switch t := tok.(type) {
		case xml.StartElement:
			local := strings.ToLower(t.Name.Local)
			switch local {
			case "title":
				if title == "" {
					inTitle = true
					titleBuf.Reset()
				}
			case "item":
				var id, href, mt string
				for _, attr := range t.Attr {
					switch strings.ToLower(attr.Name.Local) {
					case "id":
						id = strings.TrimSpace(attr.Value)
					case "href":
						href = strings.TrimSpace(attr.Value)
					case "media-type":
						mt = strings.ToLower(strings.TrimSpace(attr.Value))
					}
				}
				if id != "" && href != "" {
					manifest[id] = epubManifestItem{href: href, mediaType: mt}
				}
			case "itemref":
				for _, attr := range t.Attr {
					if strings.ToLower(attr.Name.Local) == "idref" {
						ref := strings.TrimSpace(attr.Value)
						if ref != "" {
							idrefs = append(idrefs, ref)
						}
					}
				}
			}
		case xml.CharData:
			if inTitle {
				titleBuf.Write(t)
			}
		case xml.EndElement:
			if inTitle && strings.ToLower(t.Name.Local) == "title" {
				inTitle = false
				if title == "" {
					title = strings.TrimSpace(titleBuf.String())
				}
			}
		}
	}

	for _, ref := range idrefs {
		item, ok := manifest[ref]
		if !ok {
			continue
		}
		href := item.href
		if fragIdx := strings.IndexByte(href, '#'); fragIdx >= 0 {
			href = href[:fragIdx]
		}
		if unesc, err := url.PathUnescape(href); err == nil {
			href = unesc
		}
		if !isHTMLMediaItem(item.mediaType, href) {
			continue
		}
		resolved := href
		if opfDir != "" {
			resolved = path.Join(opfDir, href)
		}
		spineHrefs = append(spineHrefs, normalizeZipPath(resolved))
	}
	return title, spineHrefs
}

func isHTMLMediaItem(mediaType, href string) bool {
	if mediaType == "application/xhtml+xml" || mediaType == "text/html" {
		return true
	}
	ext := strings.ToLower(path.Ext(href))
	return ext == ".xhtml" || ext == ".html" || ext == ".htm"
}

// htmlToText converts XHTML/HTML markup to readable plain text with decoded entities.
func htmlToText(src string) string {
	var b strings.Builder
	b.Grow(len(src) / 2)

	i := 0
	n := len(src)
	skipTag := ""

	for i < n {
		ch := src[i]
		if ch != '<' {
			if skipTag == "" {
				b.WriteByte(ch)
			}
			i++
			continue
		}
		// HTML comment <!-- ... -->
		if strings.HasPrefix(src[i:], "<!--") {
			if end := strings.Index(src[i+4:], "-->"); end >= 0 {
				i = i + 4 + end + 3
				continue
			}
			break
		}
		end := strings.IndexByte(src[i+1:], '>')
		if end < 0 {
			if skipTag == "" {
				b.WriteString(src[i:])
			}
			break
		}
		tagContent := strings.TrimSpace(src[i+1 : i+1+end])
		i = i + 1 + end + 1

		if tagContent == "" || strings.HasPrefix(tagContent, "?") || strings.HasPrefix(tagContent, "!") {
			continue
		}
		closing := strings.HasPrefix(tagContent, "/")
		if closing {
			tagContent = strings.TrimSpace(tagContent[1:])
		}
		nameEnd := strings.IndexAny(tagContent, " \t\r\n/")
		tagName := tagContent
		if nameEnd >= 0 {
			tagName = tagContent[:nameEnd]
		}
		tagName = strings.ToLower(tagName)

		if skipTag != "" {
			if closing && tagName == skipTag {
				skipTag = ""
			}
			continue
		}
		if !closing && (tagName == "head" || tagName == "script" || tagName == "style" || tagName == "title") {
			if !strings.HasSuffix(tagContent, "/") {
				skipTag = tagName
			}
			continue
		}
		if isBlockTag(tagName) {
			b.WriteByte('\n')
		}
	}

	decoded := html.UnescapeString(b.String())
	decoded = strings.ReplaceAll(decoded, "\u00a0", " ")
	decoded = strings.ReplaceAll(decoded, "\r\n", "\n")
	decoded = strings.ReplaceAll(decoded, "\r", "\n")

	lines := strings.Split(decoded, "\n")
	cleaned := make([]string, 0, len(lines))
	for _, line := range lines {
		line = collapseInlineSpaces(line)
		if line != "" {
			cleaned = append(cleaned, line)
		} else if len(cleaned) > 0 && cleaned[len(cleaned)-1] != "" {
			cleaned = append(cleaned, "")
		}
	}
	return strings.Join(cleaned, "\n")
}

func isBlockTag(name string) bool {
	switch name {
	case "p", "div", "br", "hr", "li", "ul", "ol", "tr", "td", "th",
		"h1", "h2", "h3", "h4", "h5", "h6",
		"blockquote", "pre", "section", "article", "header", "footer", "aside", "nav":
		return true
	default:
		return false
	}
}

func collapseInlineSpaces(s string) string {
	var b strings.Builder
	b.Grow(len(s))
	inSpace := false
	for _, r := range s {
		if r == ' ' || r == '\t' || r == '\f' || r == '\v' {
			if !inSpace && b.Len() > 0 {
				b.WriteRune(' ')
				inSpace = true
			}
			continue
		}
		b.WriteRune(r)
		inSpace = false
	}
	return strings.TrimSpace(b.String())
}

// --- Built-in sample guide book ---

func builtinGuideText() string {
	return `第一章 摸鱼的哲学与第一性原理

在现代写字楼的玻璃幕墙后面，每天都上演着一场安静的算力博弈。我们坐在人体工学椅上，面前是两块高亮度的显示器，手指在机械键盘上发出清脆的噼啪声——外人看来，这分明是一场紧张激烈的架构评审或生产环境排障。但真正的职场修行者心里清楚：专注力不是一根拉满就不许松开的橡皮筋，而是一首张弛有度的节拍器。

所谓摸鱼，从来不是摆烂，而是在高效交付本职工作之后，为大脑留出一点自由呼吸的缓冲带。就像操作系统需要空闲循环来散热，程序员需要五分钟发呆来躲过那个死胡同里的空指针，文字工作者也需要三百字无关 KPI 的闲书，才能让下午的文案不那么像标准模板。

你现在看到的这本小册子，就是 official.moyu 为你准备的内置示例书。无需四处寻找 TXT 文件，也不必把手机悄悄藏在键盘后面，只需在桌面角落打开一条只有一行高的隐蔽阅读条，就能像浏览构建日志一样，安静、优雅、毫不违和地翻阅文字。

记住摸鱼的第一性原理：最好的休息，是在保持从容的同时，让别人也觉得你在井井有条地掌控全局。

第二章 浮窗隐蔽与代码日志伪装术

隐蔽阅读条共有三种皮肤：极简透明（transparent）、代码日志（code_log）和主题卡片（card）。如果你正坐在开放式办公区，推荐首选代码日志风格。它会自动把每一行正文包装成类似下面这样的输出：

[INFO] 14:22:08 sync.worker: 真正的隐身从来不是躲在黑暗里，而是自然融入背景噪声。

在余光一扫之下，它和 VS Code 底部终端里滚动的同步日志几乎毫无二致；仔细阅读时，正文却清晰、连贯、毫无遮挡。如果开启了「防截屏/防共享屏幕」选项，哪怕临时要投屏演示代码，系统也会自动把浮窗和任务栏阅读条从捕获画面中抹去，让你告别社死现场。

另一个进阶技巧是「鼠标移出自动变淡」。平时光标在别处敲代码时，浮窗可以降到 20% 甚至更低的透明度，几乎像显示器边缘的一缕反光；只有当你的鼠标轻轻滑过，或者想用滚轮翻下一页时，它才悄悄浮现出来。顺带一提，浮窗支持鼠标穿透模式：开启后所有点击都会直接穿透到下层的 IDE 或浏览器里，写代码与看故事两不误。

第三章 老板键与黄金零点五秒

每一套成熟的摸鱼装备，都离不开一枚反应迅速的老板键。当你察觉身后传来熟悉的脚步声、皮鞋声，或者微信群突然弹出一句「在吗，来一下会议室」，请在零点五秒内按下全局老板键快捷键。

按下的那一瞬间，系统会同时完成三件大事：第一，立刻隐藏桌面隐蔽浮窗和任务栏单行阅读条；第二，自动关闭当前打开的独立摸鱼面板，同时默默记住你刚才停留在哪个标签页；第三，暂停带薪摸鱼计时器，并在隐身期间静默抑制所有喝水、护眼与下班提醒弹窗，绝不留下一丁点露馅的蛛丝马迹。

等风波过去、空气重新恢复平静，只需再按一次老板键，世界就会原样回来。只要你在设置里保持「恢复时重开面板」开启，阅读条、任务栏和刚刚看到的那一页书都会无缝归位，仿佛什么都未曾发生过。当然，如果你的日程里正好有全屏会议或正在使用 Teams、Zoom、腾讯会议、飞书、OBS，自动隐身功能甚至会比你的反应更快一步。

第四章 导入本地书库与章节跃迁

看完这本入门指南后，真正的星辰大海在本地书库里。在独立面板的「隐蔽阅读」标签页点击「导入文件」，即可添加你珍藏的 TXT、Markdown 或 EPUB 电子书。插件会自动识别文件编码——无论是现代的 UTF-8、Windows 记事本常见的 UTF-16，还是陪伴一代网文老书虫长大的 GBK 与 GB18030，都能精准解码，告别满屏火星文乱码。

对于 EPUB 电子书，引擎会使用纯标准库直接解析容器清单与章节目录，清洗多余的 HTML 标签并规范化段落换行，然后按阅读进度缓存到插件自己的本地数据目录中，不会污染你的原始文件，也不会触碰启动器宿主的数据。

遇到几十万字甚至上百万字的长篇巨著时，别忘了善用两个功能：一是顶部下拉框的「章节跳转」，只要正文中包含标准的「第 X 章」「Chapter X」或 Markdown 标题，引擎都会自动建立目录索引；二是左侧的「全文检索」，输入一个角色名或地名，几毫秒内就能列出命中偏移和上下文片段，一键飞回名场面。

第五章 带薪喝水、护眼与体面下班

最后要聊的，是摸鱼界最常被忽略却最重要的一课：照顾好自己。长期盯着屏幕看文档和代码，肩颈和眼睛都会悄悄记账。所以在插件设置里，不妨顺手打开喝水提醒和护眼站立提醒——每隔一小时喝一口温水，顺便抬头看看窗外五米外的绿植，这既是最正当的摸鱼理由，也是回报率最高的健康投资。

当下午六点前的倒计时终于归零，任务栏那行小小的提示跳出「可以下班啦」，请安心合上笔记本，关闭浮窗，把今天攒下的好心情装进背包。至于没看完的那半章小说？别急，阅读引擎已经把你的书签精确保存到了下一个字符。

明天早上九点，泡好一杯咖啡，按下滚轮，咱们继续下一行。`
}
