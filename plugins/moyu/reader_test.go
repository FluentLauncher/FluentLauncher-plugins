package main

import (
	"archive/zip"
	"encoding/binary"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"testing"
	"unicode/utf16"
	"unicode/utf8"
)

func TestBuiltinBookAndImmutability(t *testing.T) {
	dir := t.TempDir()
	eng := NewReaderEngine(dir)

	books := eng.Books()
	if len(books) != 1 {
		t.Fatalf("expected 1 builtin book, got %d", len(books))
	}
	if books[0].ID != builtinBookID {
		t.Fatalf("expected builtin ID %q, got %q", builtinBookID, books[0].ID)
	}
	if eng.ActiveBookID() != builtinBookID {
		t.Fatalf("expected active book %q, got %q", builtinBookID, eng.ActiveBookID())
	}

	chapters := eng.Chapters()
	if len(chapters) != 5 {
		t.Fatalf("expected 5 builtin chapters, got %d: %+v", len(chapters), chapters)
	}
	if !strings.Contains(chapters[0].Title, "第一章") || !strings.Contains(chapters[4].Title, "第五章") {
		t.Fatalf("unexpected chapter titles: %+v", chapters)
	}

	if err := eng.RemoveBook(builtinBookID); err == nil {
		t.Fatalf("expected error removing built-in book")
	}
	if err := eng.SelectBook("non-existent"); err == nil {
		t.Fatalf("expected error selecting unknown book")
	}
}

func TestImportUTF8AndBOMAndUTF16(t *testing.T) {
	dir := t.TempDir()
	srcDir := t.TempDir()
	eng := NewReaderEngine(dir)

	// 1. Plain UTF-8 TXT
	utf8Path := filepath.Join(srcDir, "utf8_sample.txt")
	utf8Content := "第一章 开始\r\n\r\n\r\n这是第一段内容。\r\n\r\n第二章 继续\r\n这里是第二段内容。"
	if err := os.WriteFile(utf8Path, []byte(utf8Content), 0o644); err != nil {
		t.Fatal(err)
	}
	meta, err := eng.ImportFile(utf8Path)
	if err != nil {
		t.Fatalf("import utf8 failed: %v", err)
	}
	if meta.Format != "txt" || meta.Title != "utf8_sample" || meta.ChapterCount != 2 {
		t.Fatalf("unexpected utf8 meta: %+v", meta)
	}
	page := eng.CurrentPage(36, 1, floatStyleTransparent, langZhHans)
	if !strings.Contains(page.DetailText, "这是第一段内容") || strings.Contains(page.DetailText, "\r") {
		t.Fatalf("unexpected detail text: %q", page.DetailText)
	}

	// 2. UTF-8 with BOM
	bomPath := filepath.Join(srcDir, "utf8_bom.txt")
	bomBytes := append([]byte{0xEF, 0xBB, 0xBF}, []byte("# 第一节\n带 BOM 的 UTF-8 内容。")...)
	if err := os.WriteFile(bomPath, bomBytes, 0o644); err != nil {
		t.Fatal(err)
	}
	meta, err = eng.ImportFile(bomPath)
	if err != nil {
		t.Fatalf("import utf8-bom failed: %v", err)
	}
	page = eng.CurrentPage(40, 1, floatStyleTransparent, langZhHans)
	if strings.HasPrefix(page.BarPlain, "\uFEFF") || !strings.Contains(page.DetailText, "带 BOM 的 UTF-8") {
		t.Fatalf("BOM was not stripped properly: %q", page.DetailText)
	}
	if meta.ChapterCount != 1 || eng.Chapters()[0].Title != "第一节" {
		t.Fatalf("expected markdown heading stripped cleanly, got %+v", eng.Chapters())
	}

	// 3. UTF-16 LE BOM
	u16lePath := filepath.Join(srcDir, "utf16le.txt")
	if err := os.WriteFile(u16lePath, encodeUTF16WithBOM("Chapter 1: Wake\n摸鱼快乐 UTF-16 LE！", binary.LittleEndian), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := eng.ImportFile(u16lePath); err != nil {
		t.Fatalf("import utf16-le failed: %v", err)
	}
	if p := eng.CurrentPage(40, 1, floatStyleTransparent, langZhHans); !strings.Contains(p.DetailText, "摸鱼快乐 UTF-16 LE！") {
		t.Fatalf("utf16-le decode mismatch: %q", p.DetailText)
	}

	// 4. UTF-16 BE BOM
	u16bePath := filepath.Join(srcDir, "utf16be.txt")
	if err := os.WriteFile(u16bePath, encodeUTF16WithBOM("Chapter 2: Rest\n摸鱼快乐 UTF-16 BE！", binary.BigEndian), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := eng.ImportFile(u16bePath); err != nil {
		t.Fatalf("import utf16-be failed: %v", err)
	}
	if p := eng.CurrentPage(40, 1, floatStyleTransparent, langZhHans); !strings.Contains(p.DetailText, "摸鱼快乐 UTF-16 BE！") {
		t.Fatalf("utf16-be decode mismatch: %q", p.DetailText)
	}
}

func TestImportGBKWindows(t *testing.T) {
	if runtime.GOOS != "windows" {
		t.Skip("GBK MultiByteToWideChar decoding is Windows-only")
	}
	dir := t.TempDir()
	srcDir := t.TempDir()
	eng := NewReaderEngine(dir)

	// Exact GBK bytes for: "第一章 你好\n你好世界GBK中文"
	gbkBytes := []byte{
		0xB5, 0xDA, // 第
		0xD2, 0xBB, // 一
		0xD5, 0xC2, // 章
		0x20,
		0xC4, 0xE3, // 你
		0xBA, 0xC3, // 好
		'\n',
		0xC4, 0xE3, // 你
		0xBA, 0xC3, // 好
		0xCA, 0xC0, // 世
		0xBD, 0xE7, // 界
		'G', 'B', 'K',
		0xD6, 0xD0, // 中
		0xCE, 0xC4, // 文
	}
	gbkPath := filepath.Join(srcDir, "gbk_novel.txt")
	if err := os.WriteFile(gbkPath, gbkBytes, 0o644); err != nil {
		t.Fatal(err)
	}

	meta, err := eng.ImportFile(gbkPath)
	if err != nil {
		t.Fatalf("import gbk failed: %v", err)
	}
	if meta.ChapterCount != 1 {
		t.Fatalf("expected 1 chapter, got %d (%+v)", meta.ChapterCount, eng.Chapters())
	}
	page := eng.CurrentPage(40, 2, floatStyleTransparent, langZhHans)
	want := "第一章 你好\n你好世界GBK中文"
	if page.DetailText != want {
		t.Fatalf("GBK decode mismatch:\n got: %q\nwant: %q", page.DetailText, want)
	}
}

func TestImportMarkdownAndEPUBAndLimits(t *testing.T) {
	dir := t.TempDir()
	srcDir := t.TempDir()
	eng := NewReaderEngine(dir)

	// Markdown
	mdPath := filepath.Join(srcDir, "notes.markdown")
	mdText := "# Overview\nFirst paragraph.\n\n## Details\nSecond paragraph.\n\n### Wrap\nDone."
	if err := os.WriteFile(mdPath, []byte(mdText), 0o644); err != nil {
		t.Fatal(err)
	}
	meta, err := eng.ImportFile(mdPath)
	if err != nil {
		t.Fatalf("import markdown failed: %v", err)
	}
	if meta.Format != "md" || meta.ChapterCount != 3 {
		t.Fatalf("unexpected md meta: %+v", meta)
	}

	// EPUB built with archive/zip
	epubPath := filepath.Join(srcDir, "sample.epub")
	writeTestEPUB(t, epubPath)
	epubMeta, err := eng.ImportFile(epubPath)
	if err != nil {
		t.Fatalf("import epub failed: %v", err)
	}
	if epubMeta.Format != "epub" {
		t.Fatalf("expected epub format, got %q", epubMeta.Format)
	}
	if epubMeta.Title != "星际摸鱼手册" {
		t.Fatalf("expected OPF dc:title, got %q", epubMeta.Title)
	}
	chapters := eng.Chapters()
	if len(chapters) != 2 {
		t.Fatalf("expected 2 chapters in epub, got %d: %+v", len(chapters), chapters)
	}
	page := eng.CurrentPage(60, 2, floatStyleTransparent, langZhHans)
	if strings.Contains(page.DetailText, "<p>") || strings.Contains(page.DetailText, "console.log") || strings.Contains(page.DetailText, ".css") {
		t.Fatalf("html tags/scripts/styles leaked into epub text: %q", page.DetailText)
	}
	if !strings.Contains(page.DetailText, "A & B < C") {
		t.Fatalf("html entities not decoded in epub text: %q", page.DetailText)
	}

	// Spine order check: Chapter 1 offset < Chapter 2 offset
	if chapters[0].Offset >= chapters[1].Offset {
		t.Fatalf("spine order wrong: %+v", chapters)
	}

	// Unsupported format
	badPath := filepath.Join(srcDir, "doc.pdf")
	if err := os.WriteFile(badPath, []byte("%PDF-1.4"), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := eng.ImportFile(badPath); err == nil {
		t.Fatalf("expected error for unsupported format")
	}

	// Oversized file (> 32 MiB)
	bigPath := filepath.Join(srcDir, "huge.txt")
	f, err := os.Create(bigPath)
	if err != nil {
		t.Fatal(err)
	}
	if err := f.Truncate(maxImportFileBytes + 1); err != nil {
		_ = f.Close()
		t.Fatal(err)
	}
	_ = f.Close()
	if _, err := eng.ImportFile(bigPath); err == nil {
		t.Fatalf("expected error for oversized file > 32 MiB")
	}
}

func TestChapterDetectionRegex(t *testing.T) {
	text := strings.Join([]string{
		"这里有一段很长很长的前言介绍内容，用来测试第一章之前的文本是否会被保留在前言入口里，确保用户可以直接跳转回开头。",
		"第一章 初出茅庐",
		"第一章里面说了很多事情，但是它不是标题。",
		"正文内容。",
		"第12回：风起云涌",
		"正文。",
		"Chapter 3: The Calm",
		"English body.",
		"# Markdown 章节",
		"End.",
	}, "\n")
	chs := detectChapters([]rune(text), "测试书")
	if len(chs) != 5 {
		t.Fatalf("expected 5 entries (intro + 4 headings), got %d: %+v", len(chs), chs)
	}
	wantTitles := []string{"前言 / 开头", "第一章 初出茅庐", "第12回：风起云涌", "Chapter 3: The Calm", "Markdown 章节"}
	for i, want := range wantTitles {
		if chs[i].Title != want {
			t.Fatalf("chapter %d mismatch: got %q, want %q", i, chs[i].Title, want)
		}
	}

	// Compact / prefixed / bracketed CN chapter styles
	compactText := strings.Join([]string{
		"第一章初入江湖",
		"正文内容。",
		"第2章、暗潮涌动",
		"正文。",
		"【第三章】破局",
		"正文。",
		"第一卷 第四章 归途",
		"正文。",
	}, "\n")
	compactChs := detectChapters([]rune(compactText), "网文测试")
	if len(compactChs) != 4 {
		t.Fatalf("expected 4 compact/prefixed chapters, got %d: %+v", len(compactChs), compactChs)
	}

	// Numeric-only chapter fallback when no standard headings exist
	numText := strings.Join([]string{
		"001 启程",
		"正文第一段。",
		"002 相遇",
		"正文第二段。",
		"003 决战",
		"正文第三段。",
	}, "\n")
	numChs := detectChapters([]rune(numText), "数字章测试")
	if len(numChs) != 3 || numChs[0].Title != "001 启程" || numChs[2].Title != "003 决战" {
		t.Fatalf("unexpected numeric fallback chapters: %+v", numChs)
	}
}

func TestPagingBoundariesAndRuneSafety(t *testing.T) {
	eng := NewReaderEngine(t.TempDir())

	// Start boundary: PrevPage at offset 0 stays at 0.
	p0 := eng.CurrentPage(24, 2, floatStyleCodeLog, langZhHans)
	if p0.Offset != 0 {
		t.Fatalf("expected start offset 0, got %d", p0.Offset)
	}
	if len(p0.Lines) == 0 || len(p0.Lines) > 2 {
		t.Fatalf("expected 1..2 lines, got %d: %+v", len(p0.Lines), p0.Lines)
	}
	for _, line := range p0.Lines {
		if !utf8.ValidString(line) {
			t.Fatalf("invalid utf8 line: %q", line)
		}
		if utf8.RuneCountInString(line) > 24 {
			t.Fatalf("line exceeds charsPerPage 24: %d (%q)", utf8.RuneCountInString(line), line)
		}
	}
	prev := eng.PrevPage(24, 2)
	if prev.Offset != 0 {
		t.Fatalf("PrevPage at 0 should remain 0, got %d", prev.Offset)
	}

	// NextPage advances forward.
	p1 := eng.NextPage(24, 2)
	if p1.Offset <= p0.Offset {
		t.Fatalf("NextPage did not advance: p0=%d p1=%d", p0.Offset, p1.Offset)
	}
	if p1.ProgressPct <= 0 {
		t.Fatalf("expected positive progress pct, got %v", p1.ProgressPct)
	}

	// PrevPage moves back to start.
	pBack := eng.PrevPage(24, 2)
	if pBack.Offset >= p1.Offset {
		t.Fatalf("PrevPage did not move back: p1=%d pBack=%d", p1.Offset, pBack.Offset)
	}

	// JumpChapter works and clamps out-of-range indices.
	eng.JumpChapter(2)
	pCh := eng.CurrentPage(30, 1, floatStyleTransparent, langZhHans)
	if pCh.ChapterIndex != 2 || !strings.Contains(pCh.ChapterTitle, "第三章") {
		t.Fatalf("expected chapter 2 (第三章), got idx=%d title=%q", pCh.ChapterIndex, pCh.ChapterTitle)
	}
	eng.JumpChapter(999)
	if eng.CurrentPage(30, 1, floatStyleTransparent, langZhHans).ChapterIndex != 4 {
		t.Fatalf("JumpChapter high clamp failed")
	}

	// End boundary: NextPage near end keeps valid non-empty page.
	total := pCh.TotalRunes
	eng.JumpOffset(total - 5)
	pEnd := eng.NextPage(36, 1)
	if pEnd.Offset >= total || strings.TrimSpace(pEnd.BarPlain) == "" {
		t.Fatalf("end-of-book page invalid: %+v", pEnd)
	}
	if utf8.RuneCountInString(pEnd.DetailText) < 50 {
		t.Fatalf("expected DetailText to include surrounding context, got %d runes", utf8.RuneCountInString(pEnd.DetailText))
	}

	// Large line counts (driven by taller floatHeight) are supported beyond 4 lines and safely bounded.
	eng.JumpOffset(0)
	pTall := eng.CurrentPage(20, 12, floatStyleTransparent, langZhHans)
	if len(pTall.Lines) <= 4 {
		t.Fatalf("expected >4 lines for tall float, got %d", len(pTall.Lines))
	}
	pClamped := eng.CurrentPage(1, 999, floatStyleTransparent, langZhHans)
	if len(pClamped.Lines) > 64 {
		t.Fatalf("lines should be clamped to safety max 64, got %d", len(pClamped.Lines))
	}
}

func TestSearchAndDisguiseFormatting(t *testing.T) {
	eng := NewReaderEngine(t.TempDir())

	// Case-insensitive ASCII search in built-in guide
	hits := eng.Search("vs code", 5)
	if len(hits) == 0 {
		t.Fatalf("expected hits for case-insensitive 'vs code'")
	}
	if !strings.Contains(strings.ToLower(hits[0].Snippet), "vs code") {
		t.Fatalf("snippet missing keyword: %q", hits[0].Snippet)
	}

	// Chinese search with limit
	cnHits := eng.Search("老板键", 2)
	if len(cnHits) == 0 || len(cnHits) > 2 {
		t.Fatalf("unexpected Chinese search hit count: %d", len(cnHits))
	}
	if eng.Search("   ", 10) != nil {
		t.Fatalf("empty keyword should return nil")
	}

	// Disguise formatting
	page := eng.CurrentPage(30, 2, floatStyleCodeLog, langZhHans)
	if !strings.HasPrefix(page.BarDisguised, "[INFO] ") {
		t.Fatalf("expected code_log prefix in BarDisguised, got %q", page.BarDisguised)
	}

	codeLines, codeTaskbar := eng.FormatForBar(page, floatStyleCodeLog)
	if len(codeLines) != len(page.Lines) {
		t.Fatalf("expected %d code_log lines, got %d", len(page.Lines), len(codeLines))
	}
	if !strings.HasPrefix(codeLines[0], "[INFO] ") || !strings.Contains(codeLines[0], "sync.worker:") {
		t.Fatalf("unexpected code_log line 0: %q", codeLines[0])
	}
	if len(codeLines) > 1 && !strings.HasPrefix(codeLines[1], "// [") {
		t.Fatalf("unexpected code_log line 1: %q", codeLines[1])
	}
	if !strings.HasPrefix(codeTaskbar, "// [") {
		t.Fatalf("unexpected code_log taskbar text: %q", codeTaskbar)
	}

	transLines, transTaskbar := eng.FormatForBar(page, floatStyleTransparent)
	if len(transLines) != len(page.Lines) || transTaskbar != page.BarPlain {
		t.Fatalf("unexpected transparent formatting: lines=%+v taskbar=%q", transLines, transTaskbar)
	}

	cardLines, cardTaskbar := eng.FormatForBar(page, floatStyleCard)
	if len(cardLines) != len(page.Lines) || !strings.Contains(cardTaskbar, "%]") {
		t.Fatalf("unexpected card formatting: lines=%+v taskbar=%q", cardLines, cardTaskbar)
	}
}

func TestPersistenceAndRemoveBook(t *testing.T) {
	dataDir := t.TempDir()
	srcDir := t.TempDir()

	novelPath := filepath.Join(srcDir, "persist.txt")
	content := "第一章 启程\n" + strings.Repeat("这是用于持久化进度验证的正文句子。", 30)
	if err := os.WriteFile(novelPath, []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}

	eng1 := NewReaderEngine(dataDir)
	meta, err := eng1.ImportFile(novelPath)
	if err != nil {
		t.Fatal(err)
	}
	eng1.JumpOffset(120)
	eng1.NextPage(24, 1)
	savedOff := eng1.CurrentPage(24, 1, floatStyleTransparent, langZhHans).Offset
	if savedOff <= 120 {
		t.Fatalf("expected offset > 120, got %d", savedOff)
	}

	// Re-open engine from same dataDir
	eng2 := NewReaderEngine(dataDir)
	if eng2.ActiveBookID() != meta.ID {
		t.Fatalf("expected active book %q after reload, got %q", meta.ID, eng2.ActiveBookID())
	}
	reloadedOff := eng2.CurrentPage(24, 1, floatStyleTransparent, langZhHans).Offset
	if reloadedOff != savedOff {
		t.Fatalf("expected persisted offset %d, got %d", savedOff, reloadedOff)
	}

	// Delete cache file and verify fallback re-read from original Path still works.
	_ = os.Remove(filepath.Join(dataDir, booksCacheDirName, meta.ID+".txt"))
	eng3 := NewReaderEngine(dataDir)
	if eng3.CurrentPage(24, 1, floatStyleTransparent, langZhHans).Offset != savedOff {
		t.Fatalf("fallback reload from original path failed")
	}

	// Removing active imported book switches back to builtin-guide.
	if err := eng3.RemoveBook(meta.ID); err != nil {
		t.Fatalf("RemoveBook failed: %v", err)
	}
	if eng3.ActiveBookID() != builtinBookID {
		t.Fatalf("expected fallback to builtin-guide after removing active book, got %q", eng3.ActiveBookID())
	}
	if len(eng3.Books()) != 1 {
		t.Fatalf("expected 1 book remaining, got %d", len(eng3.Books()))
	}
}

func TestConcurrentAccess(t *testing.T) {
	eng := NewReaderEngine(t.TempDir())
	var wg sync.WaitGroup
	for i := 0; i < 8; i++ {
		wg.Add(1)
		go func(id int) {
			defer wg.Done()
			for j := 0; j < 20; j++ {
				if (id+j)%2 == 0 {
					eng.NextPage(30, 1)
				} else {
					eng.PrevPage(30, 1)
				}
				_ = eng.CurrentPage(30, 2, floatStyleCodeLog, langZhHans)
				_ = eng.Books()
				_ = eng.Chapters()
				_ = eng.Search("摸鱼", 3)
			}
		}(i)
	}
	wg.Wait()
}

func encodeUTF16WithBOM(s string, order binary.ByteOrder) []byte {
	u16 := utf16.Encode([]rune(s))
	out := make([]byte, 2+len(u16)*2)
	if order == binary.LittleEndian {
		out[0], out[1] = 0xFF, 0xFE
	} else {
		out[0], out[1] = 0xFE, 0xFF
	}
	for i, v := range u16 {
		order.PutUint16(out[2+i*2:], v)
	}
	return out
}

func writeTestEPUB(t *testing.T, dst string) {
	t.Helper()
	f, err := os.Create(dst)
	if err != nil {
		t.Fatal(err)
	}
	zw := zip.NewWriter(f)

	add := func(name, content string) {
		w, err := zw.Create(name)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := w.Write([]byte(content)); err != nil {
			t.Fatal(err)
		}
	}

	add("META-INF/container.xml", `<?xml version="1.0" encoding="UTF-8"?>
<container version="1.0" xmlns="urn:oasis:names:tc:opendocument:xmlns:container">
  <rootfiles>
    <rootfile full-path="OEBPS/content.opf" media-type="application/oebps-package+xml"/>
  </rootfiles>
</container>`)

	add("OEBPS/content.opf", `<?xml version="1.0" encoding="UTF-8"?>
<package xmlns="http://www.idpf.org/2007/opf" version="3.0">
  <metadata xmlns:dc="http://purl.org/dc/elements/1.1/">
    <dc:title>星际摸鱼手册</dc:title>
  </metadata>
  <manifest>
    <item id="ch2" href="chapter%202.xhtml" media-type="application/xhtml+xml"/>
    <item id="ch1" href="chapter1.xhtml" media-type="application/xhtml+xml"/>
    <item id="css" href="style.css" media-type="text/css"/>
  </manifest>
  <spine>
    <itemref idref="ch1"/>
    <itemref idref="ch2"/>
  </spine>
</package>`)

	add("OEBPS/style.css", `body { color: #333; }`)

	add("OEBPS/chapter1.xhtml", `<?xml version="1.0" encoding="UTF-8"?>
<html>
  <head><title>Ignored Title</title><style>.x { color: red; }</style></head>
  <body>
    <h1>第一章 银河系漫游</h1>
    <script>console.log("should be stripped")</script>
    <p>欢迎阅读，表达式 A &amp; B &lt; C&#160;已解码。</p>
  </body>
</html>`)

	add("OEBPS/chapter 2.xhtml", `<?xml version="1.0" encoding="UTF-8"?>
<html>
  <body>
    <h2>第二章 曲速喝水</h2>
    <p>这里是第二个 spine 章节。</p>
  </body>
</html>`)

	if err := zw.Close(); err != nil {
		t.Fatal(err)
	}
	if err := f.Close(); err != nil {
		t.Fatal(err)
	}
}
