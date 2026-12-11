//go:build windows

package main

import (
	"runtime"
	"time"
	"unsafe"

	"golang.org/x/sys/windows"
)

var (
	ntdll       = windows.NewLazySystemDLL("ntdll.dll")
	powrprof    = windows.NewLazySystemDLL("powrprof.dll")
	kernel32Mod = windows.NewLazySystemDLL("kernel32.dll")

	procNtQuerySystemInformation = ntdll.NewProc("NtQuerySystemInformation")
	procCallNtPowerInformation   = powrprof.NewProc("CallNtPowerInformation")
	procGetTickCount64           = kernel32Mod.NewProc("GetTickCount64")
)

const (
	systemProcessorPerformanceInformation = 8
	powerInformationProcessor             = 11
)

type sysProcPerfInfo struct {
	IdleTime       int64
	KernelTime     int64
	UserTime       int64
	DpcTime        int64
	InterruptTime  int64
	InterruptCount uint32
	_              uint32
}

type procPowerInfo struct {
	Number           uint32
	MaxMhz           uint32
	CurrentMhz       uint32
	MhzLimit         uint32
	MaxIdleState     uint32
	CurrentIdleState uint32
}

type cpuCollector struct {
	prev []sysProcPerfInfo
}

func (c *cpuCollector) sample() CPUMetrics {
	n := runtime.NumCPU()
	if n <= 0 {
		n = 1
	}
	metrics := CPUMetrics{LogicalCores: n}

	buf := make([]sysProcPerfInfo, n)
	var retLen uint32
	r0, _, _ := procNtQuerySystemInformation.Call(
		uintptr(systemProcessorPerformanceInformation),
		uintptr(unsafe.Pointer(&buf[0])),
		uintptr(len(buf))*unsafe.Sizeof(buf[0]),
		uintptr(unsafe.Pointer(&retLen)),
	)
	if r0 == 0 && retLen >= uint32(unsafe.Sizeof(buf[0])) {
		count := int(retLen / uint32(unsafe.Sizeof(buf[0])))
		if count > len(buf) {
			count = len(buf)
		}
		cur := buf[:count]
		if len(c.prev) == count {
			var totalBusy, totalTime int64
			cores := make([]float64, count)
			for i := range count {
				dIdle := cur[i].IdleTime - c.prev[i].IdleTime
				dKernel := cur[i].KernelTime - c.prev[i].KernelTime
				dUser := cur[i].UserTime - c.prev[i].UserTime
				total := dKernel + dUser
				busy := (dKernel - dIdle) + dUser
				if total > 0 && busy >= 0 {
					pct := float64(busy) * 100.0 / float64(total)
					cores[i] = clampFloat(pct, 0, 100)
					totalBusy += busy
					totalTime += total
				}
			}
			if totalTime > 0 {
				metrics.UsagePercent = clampFloat(float64(totalBusy)*100.0/float64(totalTime), 0, 100)
			}
			metrics.CoreUsages = cores
		}
		c.prev = append(c.prev[:0], cur...)
	}

	// Read current/max processor frequency (MHz).
	powerBuf := make([]procPowerInfo, n)
	status, _, _ := procCallNtPowerInformation.Call(
		uintptr(powerInformationProcessor),
		0, 0,
		uintptr(unsafe.Pointer(&powerBuf[0])),
		uintptr(len(powerBuf))*unsafe.Sizeof(powerBuf[0]),
	)
	if status == 0 {
		var sumCur, maxMhz uint64
		var valid uint64
		for _, p := range powerBuf {
			if p.CurrentMhz > 0 {
				sumCur += uint64(p.CurrentMhz)
				valid++
			}
			if uint64(p.MaxMhz) > maxMhz {
				maxMhz = uint64(p.MaxMhz)
			}
		}
		if valid > 0 {
			metrics.CurrentMHz = uint32(sumCur / valid)
		}
		metrics.MaxMHz = uint32(maxMhz)
	}
	return metrics
}

func systemUptime() time.Duration {
	r0, _, _ := procGetTickCount64.Call()
	return time.Duration(r0) * time.Millisecond
}
