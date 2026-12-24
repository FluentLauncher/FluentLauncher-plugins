//go:build windows

package main

import (
	"errors"
	"fmt"
	"unicode/utf16"
	"unsafe"

	"golang.org/x/sys/windows"
)

const (
	cpGBK             uint32 = 936
	cpGB18030         uint32 = 54936
	mbErrInvalidChars uint32 = 0x00000008
)

var (
	kernel32DLL             = windows.NewLazySystemDLL("kernel32.dll")
	procMultiByteToWideChar = kernel32DLL.NewProc("MultiByteToWideChar")
)

func decodeLegacyChinese(raw []byte) (string, error) {
	if len(raw) == 0 {
		return "", nil
	}
	// Strict pass first so GBK and GB18030 sequences decode accurately without replacement chars.
	if s, ok := multiByteToUTF8(raw, cpGBK, mbErrInvalidChars); ok {
		return s, nil
	}
	if s, ok := multiByteToUTF8(raw, cpGB18030, mbErrInvalidChars); ok {
		return s, nil
	}
	// Permissive fallback for files that contain a few stray/corrupted bytes.
	if s, ok := multiByteToUTF8(raw, cpGB18030, 0); ok {
		return s, nil
	}
	if s, ok := multiByteToUTF8(raw, cpGBK, 0); ok {
		return s, nil
	}
	return "", errors.New("failed to decode non-UTF-8 text with GBK/GB18030")
}

func multiByteToUTF8(raw []byte, codePage, flags uint32) (string, bool) {
	if len(raw) == 0 {
		return "", true
	}
	// Guard against overflowing int32 parameter passed to Win32 API.
	if len(raw) > 1<<30 {
		return "", false
	}
	srcPtr := uintptr(unsafe.Pointer(&raw[0]))
	n, _, err := procMultiByteToWideChar.Call(
		uintptr(codePage),
		uintptr(flags),
		srcPtr,
		uintptr(len(raw)),
		0,
		0,
	)
	if n == 0 {
		_ = err
		return "", false
	}
	buf := make([]uint16, int(n))
	written, _, err := procMultiByteToWideChar.Call(
		uintptr(codePage),
		uintptr(flags),
		srcPtr,
		uintptr(len(raw)),
		uintptr(unsafe.Pointer(&buf[0])),
		uintptr(len(buf)),
	)
	if written == 0 {
		_ = fmt.Sprint(err)
		return "", false
	}
	return string(utf16.Decode(buf[:int(written)])), true
}
