package main

import (
	"image"
	"math"
	"os"
	"testing"
	"time"
	"unsafe"
)

// Exercise real HWNDs and physical hook coordinates without sending input to
// another application or replacing the user's clipboard.
func TestNativeSelectionPopup(t *testing.T) {
	if os.Getenv("FL_ENGLISH_NATIVE_TEST") != "1" {
		t.Skip("opt-in native UI check")
	}
	actions := make(chan string, 8)
	c := newScreenSelectionController(selectionCallbacks{
		onLookup: func(s string, update func(selectionLookupResult)) {
			update(selectionLookupResult{Original: s, Translation: "list", Lang: "zh-Hans"})
		},
		onSpeak:    func(s, lang string) { actions <- "speak:" + s },
		onCopy:     func(s string) { actions <- "copy:" + s },
		onSave:     func(r selectionLookupResult) bool { actions <- "save:" + r.Original; return true },
		onOpenFull: func(s string) { actions <- "detail:" + s },
	})
	defer c.Close()
	run := func(fn func()) {
		t.Helper()
		done := make(chan struct{})
		c.post(func() { defer close(done); fn() })
		select {
		case <-done:
		case <-time.After(2 * time.Second):
			t.Fatal("popup thread stalled")
		}
	}
	bounds := func(hwnd uintptr) selRect {
		var rc selRect
		procSelGetWindowRect.Call(hwnd, uintptr(unsafe.Pointer(&rc)))
		return rc
	}
	click := func(hwnd uintptr, pt image.Point) {
		rc := bounds(hwnd)
		screen := selPoint{rc.Left + int32(pt.X), rc.Top + int32(pt.Y)}
		if !c.isOwnPoint(screen) {
			t.Errorf("popup missed at physical point %v in %v", screen, rc)
			return
		}
		c.onMouseHook(selWmLButtonDown, &selMSLLHook{Pt: screen})
		c.drainTasks()
		if c.downActive {
			t.Error("popup click started a new selection")
			return
		}
		if result, _, _ := procSelSendMessageW.Call(hwnd, selWmMouseActivate, 0, 0); result != selMaNoActivate {
			t.Errorf("WM_MOUSEACTIVATE returned %d", result)
		}
		procSelSendMessageW.Call(hwnd, selWmLButtonDown, 1, uintptr(pt.X)|uintptr(pt.Y)<<16)
	}
	run(func() {
		c.enabled.Store(true)
		c.captureText = func() string { return "名单" }
		work, scale := monitorWorkAndScale(selPoint{})
		pt := selPoint{work.Left + (work.Right-work.Left)/3, work.Top + (work.Bottom-work.Top)/3}
		c.onSelectionGesture(pt)
		rc := bounds(c.badgeHwnd)
		dpi, _, _ := selUser32.NewProc("GetDpiForWindow").Call(c.badgeHwnd)
		t.Logf("DPI=%d scale=%v selection=%v badge=%v", dpi, scale, pt, rc)
		gap := int32(math.Round(6 * scale))
		if scale != float64(dpi)/96 || rc.Left-pt.X != gap || rc.Top-pt.Y != gap {
			t.Error("wrong selection offset or scale")
		}
		click(c.badgeHwnd, image.Pt(int(rc.Right-rc.Left)/2, int(rc.Bottom-rc.Top)/2))
	})
	var buttons map[string]image.Point
	for deadline := time.Now().Add(2 * time.Second); time.Now().Before(deadline); {
		run(func() {
			if c.result.Translation == "list" && len(c.buttons) == 6 && c.cardVisible.Load() {
				buttons = make(map[string]image.Point)
				for _, b := range c.buttons {
					buttons[b.id] = b.rect.Min.Add(b.rect.Max).Div(2)
				}
			}
		})
		if buttons != nil {
			break
		}
		time.Sleep(10 * time.Millisecond)
	}
	if buttons == nil {
		t.Fatal("badge did not open a translated card")
	}
	run(func() {
		click(c.cardHwnd, buttons["pin"])
		if !c.cardPinned {
			t.Error("pin failed")
		}
		click(c.cardHwnd, buttons["pin"])
		if c.cardPinned {
			t.Error("unpin failed")
		}
	})
	for _, action := range []string{"speak", "copy", "save", "detail"} {
		run(func() { click(c.cardHwnd, buttons[action]) })
		want := action + ":名单"
		if action == "copy" {
			want = "copy:list"
		}
		select {
		case got := <-actions:
			if got != want {
				t.Fatalf("got %q, want %q", got, want)
			}
		case <-time.After(time.Second):
			t.Fatalf("%s did not run", action)
		}
	}
	run(func() {
		if c.cardVisible.Load() {
			t.Error("details left the card visible")
		}
		c.openCardForText("名单", c.badgePt)
		click(c.cardHwnd, buttons["close"])
		if c.cardVisible.Load() {
			t.Error("close failed")
		}
	})
}
