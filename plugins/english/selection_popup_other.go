//go:build !windows

package main

import (
	"github.com/FluentLauncher/FluentLauncher-plugins/sdk"
)

type screenSelectionController struct{}

type selectionLookupResult struct {
	Original    string
	Phonetic    string
	Translation string
	Source      string
	Lang        string
	Saved       bool
	Error       string
}

type selectionCallbacks struct {
	onLookup   func(text string, update func(selectionLookupResult))
	onSpeak    func(text, lang string)
	onCopy     func(text string)
	onSave     func(res selectionLookupResult) bool
	onOpenFull func(text string)
}

func newScreenSelectionController(cb selectionCallbacks) *screenSelectionController {
	return &screenSelectionController{}
}

func (c *screenSelectionController) SetConfig(enabled, autoPopup bool) {}
func (c *screenSelectionController) SetTheme(theme pluginsdk.Theme)    {}
func (c *screenSelectionController) SetLang(lang langCode)             {}
func (c *screenSelectionController) HasActiveWindow() bool             { return false }
func (c *screenSelectionController) ShowForText(text string, x, y int, hasPos bool) {
}
func (c *screenSelectionController) Close() {}
