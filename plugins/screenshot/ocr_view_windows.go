//go:build windows

package main

import (
	"context"
	"fmt"
	"strings"
	"time"
	"unicode"

	"github.com/FluentLauncher/FluentLauncher-plugins/sdk"
)

const viewIDOCR = "ocr-result"

type ocrViewSession struct {
	text   string
	status string
}

func (d *desktop) openOCRResultView(text string) {
	host := d.currentHost()
	if host == nil || !host.Supports("view.open", 1) {
		return
	}
	d.settings.mu.Lock()
	d.settings.lastOCRText = text
	d.settings.mu.Unlock()
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
		defer cancel()
		_ = pluginsdk.OpenHostView(ctx, host, viewIDOCR, map[string]string{"text": text}, true)
	}()
}

func (d *desktop) openOCRSession(req pluginsdk.ViewOpenRequest) pluginsdk.ViewModel {
	text := req.Params["text"]
	d.settings.mu.Lock()
	if text == "" {
		text = d.settings.lastOCRText
	}
	if d.settings.ocrSessions == nil {
		d.settings.ocrSessions = map[string]*ocrViewSession{}
	}
	cp := getShotUICopy(d.currentSettingsLangLocked())
	sess := &ocrViewSession{
		text:   text,
		status: cp.OCRStatusCopied,
	}
	d.settings.ocrSessions[req.SessionID] = sess
	snap := *sess
	d.settings.mu.Unlock()
	return d.buildOCRViewModel(snap)
}

func (d *desktop) handleOCRViewEvent(ctx context.Context, ev pluginsdk.ViewEvent) (pluginsdk.ViewEventResult, error) {
	d.settings.mu.Lock()
	sess := d.settings.ocrSessions[ev.SessionID]
	if sess == nil {
		d.settings.mu.Unlock()
		return pluginsdk.ViewEventResult{Close: true}, nil
	}
	lang := d.currentSettingsLangLocked()
	cp := getShotUICopy(lang)
	switch ev.Type {
	case pluginsdk.ViewEventInput:
		sess.text = ev.Value
		sess.status = cp.OCRStatusEdited
	case pluginsdk.ViewEventAction:
		text := strings.TrimSpace(sess.text)
		switch ev.TargetID {
		case "ocr_copy":
			d.settings.mu.Unlock()
			_ = d.copyOCRText(ctx, sess.text)
			d.settings.mu.Lock()
			if s := d.settings.ocrSessions[ev.SessionID]; s != nil {
				s.status = cp.OCRCopiedNotice
				snap := *s
				d.settings.mu.Unlock()
				vm := d.buildOCRViewModel(snap)
				return pluginsdk.ViewEventResult{View: &vm}, nil
			}
			d.settings.mu.Unlock()
			return pluginsdk.ViewEventResult{}, nil
		case "ocr_translate":
			d.settings.mu.Unlock()
			if text != "" {
				d.sendToLauncherQuery(ctx, "fy "+compactOneLine(text))
			}
			return pluginsdk.ViewEventResult{Close: true}, nil
		case "ocr_lookup":
			d.settings.mu.Unlock()
			if text != "" {
				d.sendToLauncherQuery(ctx, "en "+compactOneLine(text))
			}
			return pluginsdk.ViewEventResult{Close: true}, nil
		case "ocr_close":
			delete(d.settings.ocrSessions, ev.SessionID)
			d.settings.mu.Unlock()
			return pluginsdk.ViewEventResult{Close: true}, nil
		}
	}
	snap := *sess
	d.settings.mu.Unlock()
	vm := d.buildOCRViewModel(snap)
	return pluginsdk.ViewEventResult{View: &vm}, nil
}

func (d *desktop) copyOCRText(ctx context.Context, text string) error {
	if host := d.currentHost(); host != nil && host.Supports("clipboard.writeText", 1) {
		if err := pluginsdk.WriteClipboardText(ctx, host, text); err == nil {
			return nil
		}
	}
	return d.writeText(text)
}

func (d *desktop) sendToLauncherQuery(ctx context.Context, query string) {
	host := d.currentHost()
	if host == nil || !host.Supports("launcher.show", 1) {
		return
	}
	_ = pluginsdk.ShowQuery(ctx, host, query)
}

func (d *desktop) buildOCRViewModel(sess ocrViewSession) pluginsdk.ViewModel {
	cp := getShotUICopy(d.currentSettingsLang())
	trimmed := strings.TrimSpace(sess.text)
	charCount := len([]rune(trimmed))
	lineCount := 0
	if trimmed != "" {
		lineCount = strings.Count(trimmed, "\n") + 1
	}

	buttons := []pluginsdk.ViewButton{
		{ID: "ocr_copy", Title: cp.OCRBtnCopy, Icon: pluginsdk.IconCopy, Tone: "primary", Disabled: trimmed == ""},
		{ID: "ocr_translate", Title: cp.OCRBtnTranslate, Icon: pluginsdk.IconBook, Tone: "subtle", Disabled: trimmed == ""},
	}
	if looksLikeSingleEnglishWord(trimmed) {
		buttons = append(buttons, pluginsdk.ViewButton{
			ID:       "ocr_lookup",
			Title:    cp.OCRBtnLookupWord,
			Icon:     pluginsdk.IconBook,
			Tone:     "subtle",
			Disabled: trimmed == "",
		})
	}

	return pluginsdk.ViewModel{
		ViewID:           viewIDOCR,
		Title:            cp.OCRTitle,
		Subtitle:         cp.OCRSubtitle,
		Layout:           pluginsdk.ViewLayoutSplitIO,
		Detachable:       true,
		StatusText:       sess.status,
		InputLabel:       cp.OCRInputLabel,
		InputPlaceholder: cp.OCRInputHint,
		InputValue:       sess.text,
		Blocks: []pluginsdk.ViewBlock{
			{
				Kind:   pluginsdk.BlockBadges,
				Badges: []string{fmt.Sprintf(cp.OCRCharCountFmt, charCount, lineCount)},
			},
			{
				Kind:    pluginsdk.BlockButtons,
				Buttons: buttons,
			},
			{
				Kind: pluginsdk.BlockCallout,
				Tone: "info",
				Text: cp.OCRNoEnglishHint,
			},
		},
		FooterActions: []pluginsdk.ViewButton{
			{ID: "ocr_close", Title: cp.OCRBtnClose, Tone: "subtle"},
		},
	}
}

func compactOneLine(s string) string {
	fields := strings.Fields(s)
	return strings.Join(fields, " ")
}

func looksLikeSingleEnglishWord(s string) bool {
	if s == "" || len(s) > 48 || strings.ContainsAny(s, " \t\r\n") {
		return false
	}
	letters := 0
	for _, r := range s {
		if unicode.IsLetter(r) && r <= unicode.MaxASCII {
			letters++
		} else if r != '-' && r != '\'' {
			return false
		}
	}
	return letters > 0
}
