//go:build windows

package main

import (
	"runtime"
	"sort"
	"time"
	"unsafe"

	"golang.org/x/sys/windows"
)

var procGetProcessMemoryInfo = psapiMod.NewProc("GetProcessMemoryInfo")

type processMemoryCounters struct {
	CB                         uint32
	PageFaultCount             uint32
	PeakWorkingSetSize         uintptr
	WorkingSetSize             uintptr
	QuotaPeakPagedPoolUsage    uintptr
	QuotaPagedPoolUsage        uintptr
	QuotaPeakNonPagedPoolUsage uintptr
	QuotaNonPagedPoolUsage     uintptr
	PagefileUsage              uintptr
	PeakPagefileUsage          uintptr
}

type procTimeSample struct {
	cpuTicks int64
	at       time.Time
}

type processCollector struct {
	prev map[uint32]procTimeSample
}

func newProcessCollector() *processCollector {
	return &processCollector{prev: make(map[uint32]procTimeSample)}
}

// sampleTop returns the top N processes by CPU and by working-set memory.
// Designed to be called only while the detail dashboard is open.
func (p *processCollector) sampleTop(now time.Time, limit int) (topCPU, topMem []ProcessEntry) {
	if limit <= 0 {
		limit = 8
	}
	snap, err := windows.CreateToolhelp32Snapshot(windows.TH32CS_SNAPPROCESS, 0)
	if err != nil {
		return nil, nil
	}
	defer windows.CloseHandle(snap)

	var entry windows.ProcessEntry32
	entry.Size = uint32(unsafe.Sizeof(entry))
	if err := windows.Process32First(snap, &entry); err != nil {
		return nil, nil
	}

	numCPU := float64(max(1, runtime.NumCPU()))
	nextPrev := make(map[uint32]procTimeSample, 128)
	entries := make([]ProcessEntry, 0, 128)

	for {
		pid := entry.ProcessID
		if pid > 4 { // skip System Idle (0) and System (4)
			name := windows.UTF16ToString(entry.ExeFile[:])
			if h, err := windows.OpenProcess(windows.PROCESS_QUERY_LIMITED_INFORMATION, false, pid); err == nil {
				var memBytes uint64
				var pmc processMemoryCounters
				pmc.CB = uint32(unsafe.Sizeof(pmc))
				if r0, _, _ := procGetProcessMemoryInfo.Call(uintptr(h), uintptr(unsafe.Pointer(&pmc)), uintptr(pmc.CB)); r0 != 0 {
					memBytes = uint64(pmc.WorkingSetSize)
				}
				var cpuPct float64
				var creation, exit, kernel, user windows.Filetime
				if err := windows.GetProcessTimes(h, &creation, &exit, &kernel, &user); err == nil {
					ticks := filetimeToInt64(kernel) + filetimeToInt64(user)
					nextPrev[pid] = procTimeSample{cpuTicks: ticks, at: now}
					if prev, ok := p.prev[pid]; ok {
						dt := now.Sub(prev.at).Seconds()
						if dt > 0.1 && dt < 30 && ticks >= prev.cpuTicks {
							// 1 tick = 100 nanoseconds = 1e-7 seconds.
							cpuSec := float64(ticks-prev.cpuTicks) * 1e-7
							cpuPct = clampFloat((cpuSec/dt/numCPU)*100.0, 0, 100)
						}
					}
				}
				_ = windows.CloseHandle(h)
				entries = append(entries, ProcessEntry{
					PID:        pid,
					Name:       name,
					CPUPercent: cpuPct,
					MemBytes:   memBytes,
				})
			}
		}
		if err := windows.Process32Next(snap, &entry); err != nil {
			break
		}
	}
	p.prev = nextPrev

	cpuList := append([]ProcessEntry(nil), entries...)
	sort.Slice(cpuList, func(i, j int) bool {
		if cpuList[i].CPUPercent != cpuList[j].CPUPercent {
			return cpuList[i].CPUPercent > cpuList[j].CPUPercent
		}
		return cpuList[i].MemBytes > cpuList[j].MemBytes
	})
	if len(cpuList) > limit {
		cpuList = cpuList[:limit]
	}

	memList := append([]ProcessEntry(nil), entries...)
	sort.Slice(memList, func(i, j int) bool {
		return memList[i].MemBytes > memList[j].MemBytes
	})
	if len(memList) > limit {
		memList = memList[:limit]
	}
	return cpuList, memList
}

func filetimeToInt64(ft windows.Filetime) int64 {
	return int64(uint64(ft.HighDateTime)<<32 | uint64(ft.LowDateTime))
}
