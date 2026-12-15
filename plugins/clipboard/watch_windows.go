//go:build windows

package main

import (
	"runtime"
	"sync"
	"syscall"
	"time"
	"unsafe"

	"golang.org/x/sys/windows"
)

const (
	cfUnicodeText      = 13
	wmClipboardUpdate  = 0x031D
	wmDestroy          = 0x0002
	hwndMessage        = ^uintptr(2) // (HWND)-3
	maxClipboardBytes  = 2 << 20     // Cap single clipboard text read at 2 MiB to prevent OOM/stalls.
)

var (
	user32   = windows.NewLazySystemDLL("user32.dll")
	kernel32 = windows.NewLazySystemDLL("kernel32.dll")

	procGetClipboardSequenceNumber   = user32.NewProc("GetClipboardSequenceNumber")
	procIsClipboardFormatAvailable   = user32.NewProc("IsClipboardFormatAvailable")
	procRegisterClipboardFormatW     = user32.NewProc("RegisterClipboardFormatW")
	procAddClipboardFormatListener   = user32.NewProc("AddClipboardFormatListener")
	procRemoveClipboardFormatListner = user32.NewProc("RemoveClipboardFormatListener")
	procRegisterClassExW             = user32.NewProc("RegisterClassExW")
	procCreateWindowExW              = user32.NewProc("CreateWindowExW")
	procDefWindowProcW               = user32.NewProc("DefWindowProcW")
	procGetMessageW                  = user32.NewProc("GetMessageW")
	procDispatchMessageW             = user32.NewProc("DispatchMessageW")
	procPostQuitMessage              = user32.NewProc("PostQuitMessage")
	procOpenClipboard                = user32.NewProc("OpenClipboard")
	procCloseClipboard               = user32.NewProc("CloseClipboard")
	procGetClipboardData             = user32.NewProc("GetClipboardData")
	procGetModuleHandleW             = kernel32.NewProc("GetModuleHandleW")
	procGlobalLock                   = kernel32.NewProc("GlobalLock")
	procGlobalUnlock                 = kernel32.NewProc("GlobalUnlock")
	procGlobalSize                   = kernel32.NewProc("GlobalSize")
	procGetCurrentProcess            = kernel32.NewProc("GetCurrentProcess")
	procReadProcessMemory            = kernel32.NewProc("ReadProcessMemory")
)

type clipWndClassExW struct {
	Size       uint32
	Style      uint32
	WndProc    uintptr
	ClsExtra   int32
	WndExtra   int32
	Instance   uintptr
	Icon       uintptr
	Cursor     uintptr
	Background uintptr
	MenuName   *uint16
	ClassName  *uint16
	IconSm     uintptr
}

type clipMsg struct {
	Hwnd    uintptr
	Message uint32
	WParam  uintptr
	LParam  uintptr
	Time    uint32
	Pt      struct{ X, Y int32 }
}

var (
	watchMu       sync.Mutex
	watchPush     func(string)
	watchLast     uint32
	privacyOnce   sync.Once
	fmtExcludeMon uintptr
	fmtCanHistory uintptr
)

func initPrivacyFormats() {
	privacyOnce.Do(func() {
		if p, err := windows.UTF16PtrFromString("ExcludeClipboardContentFromMonitorProcessing"); err == nil {
			fmtExcludeMon = sysN(procRegisterClipboardFormatW, uintptr(unsafe.Pointer(p)))
		}
		if p, err := windows.UTF16PtrFromString("CanIncludeInClipboardHistory"); err == nil {
			fmtCanHistory = sysN(procRegisterClipboardFormatW, uintptr(unsafe.Pointer(p)))
		}
	})
}

// isPrivateClipboardContent honors Windows clipboard privacy formats set by
// password managers and sensitive applications. Caller must hold OpenClipboard.
func isPrivateClipboardContent() bool {
	initPrivacyFormats()
	if fmtExcludeMon != 0 && sysN(procIsClipboardFormatAvailable, fmtExcludeMon) != 0 {
		return true
	}
	if fmtCanHistory != 0 && sysN(procIsClipboardFormatAvailable, fmtCanHistory) != 0 {
		handle := sysN(procGetClipboardData, fmtCanHistory)
		if handle != 0 {
			locked := sysN(procGlobalLock, handle)
			if locked != 0 {
				defer sysN(procGlobalUnlock, handle)
				if sysN(procGlobalSize, handle) >= 4 {
					var val uint32
					var read uintptr
					ok := sysN(procReadProcessMemory, sysN(procGetCurrentProcess), locked,
						uintptr(unsafe.Pointer(&val)), 4, uintptr(unsafe.Pointer(&read)))
					if ok != 0 && read == 4 && val == 0 {
						return true
					}
				}
			}
		}
	}
	return false
}

var clipWndProcCB = syscall.NewCallback(func(hwnd uintptr, msg uint32, wparam, lparam uintptr) uintptr {
	switch msg {
	case wmClipboardUpdate:
		seq := uint32(sysN(procGetClipboardSequenceNumber))
		watchMu.Lock()
		changed := seq != watchLast
		if changed {
			watchLast = seq
		}
		push := watchPush
		watchMu.Unlock()
		if changed && push != nil {
			if text := readClipboardText(); text != "" {
				push(text)
			}
		}
		return 0
	case wmDestroy:
		sysN(procPostQuitMessage, 0)
		return 0
	}
	return sysN(procDefWindowProcW, hwnd, uintptr(msg), wparam, lparam)
})

// sysN calls a procedure and keeps its first result; the error return is
// ignored on purpose — every call site treats 0 as failure.
func sysN(proc *windows.LazyProc, args ...uintptr) uintptr {
	if proc.Find() != nil {
		return 0
	}
	r, _, _ := syscall.SyscallN(proc.Addr(), args...)
	return r
}

// StartWatch listens for Windows clipboard update notifications via a zero-polling
// HWND_MESSAGE window (AddClipboardFormatListener), falling back to 400ms polling
// only if message-window registration is unavailable.
func StartWatch(push func(string)) {
	go func() {
		// Seed with current clipboard text once if present.
		initialSeq := uint32(sysN(procGetClipboardSequenceNumber))
		watchMu.Lock()
		watchPush = push
		watchLast = initialSeq
		watchMu.Unlock()
		if text := readClipboardText(); text != "" {
			push(text)
		}

		if runEventWatch() {
			return
		}
		// Fallback polling loop when AddClipboardFormatListener fails.
		last := initialSeq
		for {
			time.Sleep(400 * time.Millisecond)
			seq := uint32(sysN(procGetClipboardSequenceNumber))
			if seq == last {
				continue
			}
			last = seq
			if text := readClipboardText(); text != "" {
				push(text)
			}
		}
	}()
}

func runEventWatch() bool {
	if procAddClipboardFormatListener.Find() != nil {
		return false
	}
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()

	hInst := sysN(procGetModuleHandleW, 0)
	cls, err := windows.UTF16PtrFromString("FLClipboardWatchWnd")
	if err != nil {
		return false
	}
	wc := clipWndClassExW{
		Size:      uint32(unsafe.Sizeof(clipWndClassExW{})),
		WndProc:   clipWndProcCB,
		Instance:  hInst,
		ClassName: cls,
	}
	sysN(procRegisterClassExW, uintptr(unsafe.Pointer(&wc)))
	hwnd := sysN(procCreateWindowExW, 0, uintptr(unsafe.Pointer(cls)), 0, 0, 0, 0, 0, 0, hwndMessage, 0, hInst, 0)
	if hwnd == 0 {
		return false
	}
	if sysN(procAddClipboardFormatListener, hwnd) == 0 {
		return false
	}
	defer sysN(procRemoveClipboardFormatListner, hwnd)

	var msg clipMsg
	for {
		r := int32(sysN(procGetMessageW, uintptr(unsafe.Pointer(&msg)), 0, 0, 0))
		if r <= 0 {
			break
		}
		sysN(procDispatchMessageW, uintptr(unsafe.Pointer(&msg)))
	}
	return true
}

// readClipboardText returns the clipboard's Unicode text, or "" when the
// clipboard holds something else or any step of the dance fails. The locked
// block is copied out with ReadProcessMemory instead of converting its
// address to a Go pointer, which vet refuses to bless.
func readClipboardText() string {
	// Skip OpenClipboard contention when clipboard holds images/files instead of text.
	if sysN(procIsClipboardFormatAvailable, cfUnicodeText) == 0 {
		return ""
	}
	opened := false
	for range 5 {
		if sysN(procOpenClipboard, 0) != 0 {
			opened = true
			break
		}
		time.Sleep(15 * time.Millisecond)
	}
	if !opened {
		return ""
	}
	defer sysN(procCloseClipboard)
	if isPrivateClipboardContent() {
		return ""
	}
	handle := sysN(procGetClipboardData, cfUnicodeText)
	if handle == 0 {
		return ""
	}
	locked := sysN(procGlobalLock, handle)
	if locked == 0 {
		return ""
	}
	defer sysN(procGlobalUnlock, handle)
	size := sysN(procGlobalSize, handle)
	if size < 2 {
		return ""
	}
	if size > maxClipboardBytes {
		size = maxClipboardBytes &^ 1
	}
	buf := make([]uint16, size/2)
	var read uintptr
	ok := sysN(procReadProcessMemory, sysN(procGetCurrentProcess), locked,
		uintptr(unsafe.Pointer(&buf[0])), size, uintptr(unsafe.Pointer(&read)))
	if ok == 0 || read < 2 {
		return ""
	}
	return windows.UTF16ToString(buf[:read/2])
}
