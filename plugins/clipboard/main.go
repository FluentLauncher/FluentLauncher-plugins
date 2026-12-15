package main

import (
	"context"
	"fmt"
	"log"
	"strconv"
	"strings"
	"sync"

	"github.com/FluentLauncher/FluentLauncher-plugins/sdk"
)

const maxInlineCopyBytes = 12000

// history is the process-wide clipboard ring; the watcher fills it, queries
// read it. It lives only in memory and dies with the process.
var history = newStore()

type handler struct {
	mu   sync.Mutex
	host pluginsdk.Host
}

func (h *handler) SetHost(host pluginsdk.Host) {
	h.mu.Lock()
	h.host = host
	h.mu.Unlock()
}

// HasActivity keeps the clipboard watcher alive so the in-memory ring is not
// dropped by idle process recycling.
func (*handler) HasActivity() bool { return true }

func (h *handler) Query(ctx context.Context, query pluginsdk.Query) ([]pluginsdk.Result, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	items := history.Snapshot(query.Text)
	limit := query.MaxResults
	if limit <= 0 {
		limit = 10
	}
	if len(items) > limit {
		items = items[:limit]
	}
	results := make([]pluginsdk.Result, 0, len(items))
	for _, it := range items {
		title := it.title
		if title == "" {
			title = clipTitle(it.Text)
		}
		preview := it.preview
		if preview == "" {
			preview = clipPreview(it.Text)
		}
		action := pluginsdk.Action{ID: "copy", Title: "复制文本", Kind: pluginsdk.KindCopyText, Value: it.Text}
		if len(it.Text) > maxInlineCopyBytes {
			action = pluginsdk.Action{ID: "copy", Title: "复制文本", Kind: pluginsdk.KindInvoke}
		}
		results = append(results, pluginsdk.Result{
			ID:          strconv.FormatUint(it.ID, 10),
			Title:       title,
			Subtitle:    fmt.Sprintf("%d 字符 · %s", it.runeCount, it.At.Format("15:04")),
			Actions:     []pluginsdk.Action{action},
			PreviewText: preview,
		})
	}
	if len(results) == 0 && query.Text == "" {
		results = []pluginsdk.Result{{
			ID:       "empty",
			Title:    "还没有剪贴板历史",
			Subtitle: "复制过的文本会自动出现在这里（仅内存、最多 50 条）",
		}}
	}
	return results, nil
}

func (h *handler) Execute(ctx context.Context, req pluginsdk.ExecuteRequest) error {
	if req.ActionID != "copy" {
		return nil
	}
	id, err := strconv.ParseUint(req.ResultID, 10, 64)
	if err != nil {
		return nil
	}
	text, ok := history.ByID(id)
	if !ok {
		return nil
	}
	h.mu.Lock()
	host := h.host
	h.mu.Unlock()
	if host == nil || !host.Supports("clipboard.writeText", 1) {
		return fmt.Errorf("clipboard.writeText host service unavailable")
	}
	return pluginsdk.WriteClipboardText(ctx, host, text)
}

// clipTitle is the text's first line, trimmed and cut to 80 runes.
func clipTitle(text string) string {
	if i := strings.IndexByte(text, '\n'); i >= 0 {
		text = text[:i]
	}
	text = strings.TrimSpace(text)
	if len(text) <= 80 {
		return text
	}
	n := 0
	for i := range text {
		if n == 80 {
			return text[:i] + "…"
		}
		n++
	}
	return text
}

func main() {
	StartWatch(history.Add)
	if err := pluginsdk.ServeFromManifest(&handler{}); err != nil {
		log.Fatal(err)
	}
}
