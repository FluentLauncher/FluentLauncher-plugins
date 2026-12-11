//go:build windows

package main

import (
	"unsafe"

	"golang.org/x/sys/windows"
)

var (
	psapiMod = windows.NewLazySystemDLL("psapi.dll")

	procGlobalMemoryStatusEx = kernel32Mod.NewProc("GlobalMemoryStatusEx")
	procGetPerformanceInfo   = psapiMod.NewProc("GetPerformanceInfo")
)

type memoryStatusEx struct {
	Length               uint32
	MemoryLoad           uint32
	TotalPhys            uint64
	AvailPhys            uint64
	TotalPageFile        uint64
	AvailPageFile        uint64
	TotalVirtual         uint64
	AvailVirtual         uint64
	AvailExtendedVirtual uint64
}

type performanceInformation struct {
	CB                uint32
	CommitTotal       uintptr
	CommitLimit       uintptr
	CommitPeak        uintptr
	PhysicalTotal     uintptr
	PhysicalAvailable uintptr
	SystemCache       uintptr
	KernelTotal       uintptr
	KernelPaged       uintptr
	KernelNonpaged    uintptr
	PageSize          uintptr
	HandleCount       uint32
	ProcessCount      uint32
	ThreadCount       uint32
}

func sampleMemory() (MemMetrics, uint32, uint32) {
	var mem MemMetrics
	var ms memoryStatusEx
	ms.Length = uint32(unsafe.Sizeof(ms))
	if r0, _, _ := procGlobalMemoryStatusEx.Call(uintptr(unsafe.Pointer(&ms))); r0 != 0 {
		mem.TotalBytes = ms.TotalPhys
		mem.AvailBytes = ms.AvailPhys
		if ms.TotalPhys >= ms.AvailPhys {
			mem.UsedBytes = ms.TotalPhys - ms.AvailPhys
		}
		if ms.TotalPhys > 0 {
			mem.UsagePercent = clampFloat(float64(mem.UsedBytes)*100.0/float64(ms.TotalPhys), 0, 100)
		} else {
			mem.UsagePercent = float64(ms.MemoryLoad)
		}
	}

	var pi performanceInformation
	pi.CB = uint32(unsafe.Sizeof(pi))
	var procCount, threadCount uint32
	if r0, _, _ := procGetPerformanceInfo.Call(uintptr(unsafe.Pointer(&pi)), uintptr(pi.CB)); r0 != 0 {
		pageSize := uint64(pi.PageSize)
		mem.CommitUsed = uint64(pi.CommitTotal) * pageSize
		mem.CommitLimit = uint64(pi.CommitLimit) * pageSize
		procCount = pi.ProcessCount
		threadCount = pi.ThreadCount
	}
	return mem, procCount, threadCount
}
