//go:build windows

package main

import (
	"fmt"
	"image"
)

func (p *pinWindow) menuItems() []menuItem {
	cp := getShotUICopy(p.d.currentSettingsLang())
	var opacity, sizes []menuItem
	for _, percent := range []int{100, 90, 75, 50, 25, 10} {
		opacity = append(opacity, menuItem{ID: 100 + percent, Label: fmt.Sprintf("%d%%", percent), Checked: p.state.Opacity == percent})
	}
	for _, percent := range []int{25, 50, 75, 100, 125, 150, 200} {
		sizes = append(sizes, menuItem{ID: 200 + percent, Label: fmt.Sprintf("%d%%", percent), Checked: p.state.Bounds.Dx()*100/p.state.naturalSize().X == percent, Disabled: p.state.Locked})
	}
	return []menuItem{
		{Label: cp.PinMenuImageOps, Icon: "file", Children: []menuItem{{ID: 1, Label: cp.PinMenuCopy, Icon: "copy", Hint: "Ctrl+C"}, {ID: 2, Label: cp.PinMenuSaveAs, Icon: "save", Hint: "Ctrl+S"}, {ID: 12, Label: cp.PinMenuOpenFile, Icon: "file"}}},
		{},
		{ID: 9, Label: cp.PinMenuTopmost, Icon: "pin", Checked: p.state.Topmost},
		{ID: 10, Label: cp.PinMenuTaskbar, Icon: "taskbar", Checked: p.state.Taskbar},
		{ID: 3, Label: cp.PinMenuShadow, Icon: "shadow", Checked: p.state.Shadow},
		{ID: 4, Label: cp.PinMenuLock, Icon: "pin", Checked: p.state.Locked},
		{},
		{ID: 11, Label: cp.PinMenuReset, Icon: "reset"},
		{Label: cp.PinMenuOpacity, Icon: "opacity", Children: opacity},
		{Label: cp.PinMenuSize, Icon: "size", Children: append(sizes, menuItem{}, menuItem{ID: 5, Label: cp.PinMenuOrigSize, Disabled: p.state.Locked}, menuItem{ID: 6, Label: cp.PinMenuOrigPos, Disabled: p.state.Locked})},
		{},
		{Label: cp.PinMenuRotate, Icon: "rotate", Disabled: p.state.Locked, Children: []menuItem{{ID: 31, Label: cp.PinMenuRotCW}, {ID: 32, Label: cp.PinMenuRotCCW}, {ID: 33, Label: cp.PinMenuRot180}}},
		{Label: cp.PinMenuMirror, Icon: "mirror", Disabled: p.state.Locked, Children: []menuItem{{ID: 41, Label: cp.PinMenuMirrorH, Checked: p.state.MirrorX}, {ID: 42, Label: cp.PinMenuMirrorV, Checked: p.state.MirrorY}}},
		{},
		{ID: 1, Label: cp.PinMenuCopy, Icon: "copy", Hint: "Ctrl+C"},
		{ID: 2, Label: cp.PinMenuSaveAs, Icon: "save", Hint: "Ctrl+S"},
		{ID: 12, Label: cp.PinMenuOpenFile, Icon: "file"},
		{},
		{ID: 13, Label: cp.PinMenuHelp, Icon: "info"},
		{ID: 7, Label: cp.PinMenuHide, Icon: "hide"},
		{ID: 8, Label: cp.PinMenuClose, Icon: "close", Hint: "Esc", Danger: true},
	}
}

func (p *pinWindow) transform(update func(*pinState)) {
	if p.busy {
		return
	}
	next := p.state
	update(&next)
	p.busy = true
	p.d.active.Add(1)
	source := p.image
	go func() {
		img := transformed(source, next)
		bmp, err := newBitmap(img)
		postErr := p.d.post(func() {
			defer p.d.active.Add(-1)
			p.busy = false
			if p.d.pins[p.hwnd] != p {
				bmp.close()
				return
			}
			if err != nil {
				p.d.report(p.hwnd, err)
				return
			}
			p.bitmap.close()
			p.bitmap = bmp
			p.rendered = img
			p.state = next
			p.syncWindow()
		})
		if postErr != nil {
			bmp.close()
		}
	}()
}

func posForHelp(p *pinWindow) image.Point { return p.state.Bounds.Min.Add(image.Pt(20, 20)) }
func (p *pinWindow) help(pos image.Point) {
	cp := getShotUICopy(p.d.currentSettingsLang())
	items := make([]menuItem, 0, len(cp.PinHelpLines)+2)
	for _, line := range cp.PinHelpLines {
		items = append(items, menuItem{Label: line, Disabled: true})
	}
	items = append(items, menuItem{}, menuItem{ID: 1, Label: cp.PinHelpGotIt, Icon: "check"})
	p.d.showMenu(p.hwnd, pos, items, func(int) {})
}
