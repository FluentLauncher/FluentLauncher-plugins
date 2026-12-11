//go:build windows

package main

import (
	"fmt"
	"time"
	"unsafe"

	"golang.org/x/sys/windows"
)

var (
	procGetLogicalDrives        = kernel32Mod.NewProc("GetLogicalDrives")
	procGetDriveTypeW           = kernel32Mod.NewProc("GetDriveTypeW")
	procGetDiskFreeSpaceExW     = kernel32Mod.NewProc("GetDiskFreeSpaceExW")
	procGetVolumeInformationW   = kernel32Mod.NewProc("GetVolumeInformationW")
)

const driveFixed = 3

type driveSpaceCache struct {
	drives   []DriveSpace
	lastScan time.Time
}

func (d *driveSpaceCache) sample(now time.Time) []DriveSpace {
	if !d.lastScan.IsZero() && now.Sub(d.lastScan) < 30*time.Second {
		return d.drives
	}
	d.lastScan = now
	mask, _, _ := procGetLogicalDrives.Call()
	var drives []DriveSpace
	for i := range 26 {
		if (mask & (1 << uint(i))) == 0 {
			continue
		}
		root := fmt.Sprintf("%c:\\", 'A'+i)
		rootUTF16, err := windows.UTF16PtrFromString(root)
		if err != nil {
			continue
		}
		dtype, _, _ := procGetDriveTypeW.Call(uintptr(unsafe.Pointer(rootUTF16)))
		if dtype != driveFixed {
			continue
		}
		var freeAvail, totalBytes, totalFree uint64
		r0, _, _ := procGetDiskFreeSpaceExW.Call(
			uintptr(unsafe.Pointer(rootUTF16)),
			uintptr(unsafe.Pointer(&freeAvail)),
			uintptr(unsafe.Pointer(&totalBytes)),
			uintptr(unsafe.Pointer(&totalFree)),
		)
		if r0 == 0 || totalBytes == 0 {
			continue
		}
		var volName [128]uint16
		procGetVolumeInformationW.Call(
			uintptr(unsafe.Pointer(rootUTF16)),
			uintptr(unsafe.Pointer(&volName[0])),
			uintptr(len(volName)),
			0, 0, 0, 0, 0,
		)
		usedPct := clampFloat(float64(totalBytes-totalFree)*100.0/float64(totalBytes), 0, 100)
		drives = append(drives, DriveSpace{
			Letter:    fmt.Sprintf("%c:", 'A'+i),
			Label:     windows.UTF16ToString(volName[:]),
			FreeBytes: totalFree,
			Total:     totalBytes,
			UsedPct:   usedPct,
		})
	}
	d.drives = drives
	return d.drives
}
