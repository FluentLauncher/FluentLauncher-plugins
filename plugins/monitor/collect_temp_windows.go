//go:build windows

package main

import (
	"encoding/binary"
	"fmt"
	"math"
	"strings"
	"time"
	"unsafe"

	"golang.org/x/sys/windows"
)

var (
	procOpenFileMappingW = kernel32Mod.NewProc("OpenFileMappingW")
	procMapViewOfFile    = kernel32Mod.NewProc("MapViewOfFile")
	procUnmapViewOfFile  = kernel32Mod.NewProc("UnmapViewOfFile")
)

const (
	fileMapRead                     = 0x0004
	ioctlStorageQueryProperty       = 0x002D1400
	storageDeviceTemperatureProp    = 50
	propertyStandardQuery           = 0
	hwinfoSignature                 = 0x53695748 // "HWiS"
	hwinfoReadingTemp               = 1
	hwinfoReadingFan                = 3
	hwinfoReadingPower              = 5
)

type storagePropertyQuery struct {
	PropertyID uint32
	QueryType  uint32
	Additional [4]byte
}

type storageTemperatureInfo struct {
	Index              uint16
	Temperature        int16
	OverThreshold      int16
	UnderThreshold     int16
	OverThresholdChg   byte
	UnderThresholdChg  byte
	EventGenerated     byte
	Reserved0          byte
	Reserved1          uint32
}

type storageTemperatureDataDesc struct {
	Version               uint32
	Size                  uint32
	CriticalTemperature   int16
	WarningTemperature    int16
	InfoCount             uint16
	Reserved0             [2]byte
	Reserved1             [2]uint32
	TemperatureInfo       [4]storageTemperatureInfo
}

type tempCollector struct {
	lastNVMeCheck    time.Time
	nvmeTempC        float64
	hasNVMeTemp      bool
	nvmeName         string
	lastPawnCheck    time.Time
	pawnIODetected   bool
	directPawn       *pawnIOReader
	directPawnTried  bool
}

func (t *tempCollector) close() {
	if t != nil && t.directPawn != nil {
		t.directPawn.close()
		t.directPawn = nil
	}
}

func (t *tempCollector) resetPawnIO() {
	if t == nil {
		return
	}
	if t.directPawn != nil {
		t.directPawn.close()
		t.directPawn = nil
	}
	t.directPawnTried = false
	t.lastPawnCheck = time.Time{}
}

func (t *tempCollector) sample(now time.Time, gpu GPUMetrics, pdhData pdhSample) TempMetrics {
	var out TempMetrics

	// 1. GPU Temperature (from NVML / vendor collector).
	if gpu.Available && gpu.Primary.HasTemp {
		out.GPUTempC = gpu.Primary.TempC
		out.HasGPUTemp = true
		out.GPUTempSource = gpu.Primary.Vendor
	}

	// 2. NVMe / SSD Temperature (native Windows IOCTL, cached 5s).
	if t.lastNVMeCheck.IsZero() || now.Sub(t.lastNVMeCheck) >= 5*time.Second {
		t.lastNVMeCheck = now
		t.nvmeTempC, t.nvmeName, t.hasNVMeTemp = readNVMeTemperature()
	}
	if t.hasNVMeTemp {
		out.NVMeTempC = t.nvmeTempC
		out.HasNVMeTemp = true
		out.NVMeName = t.nvmeName
	}

	// 3. PawnIO Local Sensor Service shared memory (works without admin once installed).
	if shm := readPawnIOSharedMemory(now); shm.Fresh {
		out.PawnIODetected = true
		out.PawnIOActive = true
		if shm.HasTemp {
			out.CPUTempC = shm.CPUTempC
			out.HasCPUTemp = true
			out.CPUTempSource = "PawnIO"
		}
		if shm.HasPower {
			out.CPUPowerW = shm.CPUPowerW
			out.HasCPUPower = true
		}
	} else {
		// Re-check PawnIO installation status periodically (every 5s) so UI updates right after install.
		if t.lastPawnCheck.IsZero() || now.Sub(t.lastPawnCheck) >= 5*time.Second {
			t.lastPawnCheck = now
			t.pawnIODetected = isPawnIOInstalled()
		}
		out.PawnIODetected = t.pawnIODetected

		// Direct PawnIO fallback if monitor.exe itself is running elevated.
		if t.pawnIODetected {
			if t.directPawn == nil && !t.directPawnTried {
				t.directPawnTried = true
				if r, err := newPawnIOReader(); err == nil {
					t.directPawn = r
				}
			}
			if t.directPawn != nil {
				tempC, hasTemp, powerW, hasPower := t.directPawn.sample(now)
				if hasTemp || hasPower {
					out.PawnIOActive = true
				}
				if hasTemp {
					out.CPUTempC = tempC
					out.HasCPUTemp = true
					out.CPUTempSource = "PawnIO"
				}
				if hasPower {
					out.CPUPowerW = powerW
					out.HasCPUPower = true
				}
			}
		}
	}

	// 4. HWiNFO64 Shared Memory bridge (if user runs HWiNFO64 with Shared Memory enabled).
	if hw := readHWiNFOSharedMemory(); hw.active {
		out.HWiNFOActive = true
		if !out.HasCPUTemp && hw.hasCPUTemp {
			out.CPUTempC = hw.cpuTempC
			out.HasCPUTemp = true
			out.CPUTempSource = "HWiNFO64"
		}
		if hw.hasCPUFan {
			out.CPUFanRPM = hw.cpuFanRPM
			out.HasCPUFan = true
		}
		if !out.HasCPUPower && hw.hasCPUPower {
			out.CPUPowerW = hw.cpuPowerW
			out.HasCPUPower = true
		}
		if !out.HasGPUTemp && hw.hasGPUTemp {
			out.GPUTempC = hw.gpuTempC
			out.HasGPUTemp = true
			out.GPUTempSource = "HWiNFO64"
		}
	}

	// 5. Windows ACPI Thermal Zone fallback for CPU/board temp.
	if !out.HasCPUTemp && pdhData.hasACPITemp {
		out.CPUTempC = pdhData.acpiTempC
		out.HasCPUTemp = true
		out.CPUTempSource = "ACPI"
	}

	return out
}

func readNVMeTemperature() (float64, string, bool) {
	for drive := range 4 {
		path := fmt.Sprintf(`\\.\PhysicalDrive%d`, drive)
		p, err := windows.UTF16PtrFromString(path)
		if err != nil {
			continue
		}
		h, err := windows.CreateFile(p, 0, windows.FILE_SHARE_READ|windows.FILE_SHARE_WRITE, nil, windows.OPEN_EXISTING, 0, 0)
		if err != nil || h == windows.InvalidHandle {
			continue
		}
		query := storagePropertyQuery{
			PropertyID: storageDeviceTemperatureProp,
			QueryType:  propertyStandardQuery,
		}
		var desc storageTemperatureDataDesc
		var returned uint32
		err = windows.DeviceIoControl(
			h,
			ioctlStorageQueryProperty,
			(*byte)(unsafe.Pointer(&query)),
			uint32(unsafe.Sizeof(query)),
			(*byte)(unsafe.Pointer(&desc)),
			uint32(unsafe.Sizeof(desc)),
			&returned,
			nil,
		)
		_ = windows.CloseHandle(h)
		if err == nil && desc.InfoCount > 0 {
			temp := float64(desc.TemperatureInfo[0].Temperature)
			if temp > 5 && temp < 115 {
				return temp, fmt.Sprintf("Disk %d", drive), true
			}
		}
	}
	return 0, "", false
}

type hwinfoResult struct {
	active      bool
	cpuTempC    float64
	hasCPUTemp  bool
	gpuTempC    float64
	hasGPUTemp  bool
	cpuFanRPM   float64
	hasCPUFan   bool
	cpuPowerW   float64
	hasCPUPower bool
}

func readHWiNFOSharedMemory() hwinfoResult {
	var res hwinfoResult
	namePtr, err := windows.UTF16PtrFromString(`Global\HWiNFO_SENS_SM2`)
	if err != nil {
		return res
	}
	hMap, _, _ := procOpenFileMappingW.Call(fileMapRead, 0, uintptr(unsafe.Pointer(namePtr)))
	if hMap == 0 {
		return res
	}
	defer windows.CloseHandle(windows.Handle(hMap))

	// Map header first (44 bytes).
	hdrPtr, _, _ := procMapViewOfFile.Call(hMap, fileMapRead, 0, 0, 44)
	if hdrPtr == 0 {
		return res
	}
	hdrBytes := unsafe.Slice((*byte)(unsafe.Add(nil, hdrPtr)), 44)
	sig := binary.LittleEndian.Uint32(hdrBytes[0:4])
	readingOffset := binary.LittleEndian.Uint32(hdrBytes[32:36])
	readingSize := binary.LittleEndian.Uint32(hdrBytes[36:40])
	readingCount := binary.LittleEndian.Uint32(hdrBytes[40:44])
	_, _, _ = procUnmapViewOfFile.Call(hdrPtr)

	if sig != hwinfoSignature || readingSize < 300 || readingCount == 0 || readingCount > 4096 {
		return res
	}
	totalBytes := uint64(readingOffset) + uint64(readingSize)*uint64(readingCount)
	if totalBytes > 16<<20 {
		return res
	}
	viewPtr, _, _ := procMapViewOfFile.Call(hMap, fileMapRead, 0, 0, uintptr(totalBytes))
	if viewPtr == 0 {
		return res
	}
	defer procUnmapViewOfFile.Call(viewPtr)

	res.active = true
	data := unsafe.Slice((*byte)(unsafe.Add(nil, viewPtr)), int(totalBytes))
	for i := range int(readingCount) {
		base := int(readingOffset) + i*int(readingSize)
		if base+292 > len(data) {
			break
		}
		kind := binary.LittleEndian.Uint32(data[base : base+4])
		labelOrig := strings.ToLower(cString(data[base+12 : base+140]))
		labelUser := strings.ToLower(cString(data[base+140 : base+268]))
		val := math.Float64frombits(binary.LittleEndian.Uint64(data[base+284 : base+292]))
		if math.IsNaN(val) || math.IsInf(val, 0) {
			continue
		}
		label := labelOrig
		if label == "" {
			label = labelUser
		}
		switch kind {
		case hwinfoReadingTemp:
			if val <= 5 || val >= 130 {
				continue
			}
			if !res.hasCPUTemp && (strings.Contains(label, "cpu package") || strings.Contains(label, "cpu (tctl/tdie)") || strings.Contains(label, "core temperatures") || strings.Contains(label, "cpu die")) {
				res.cpuTempC = val
				res.hasCPUTemp = true
			} else if !res.hasGPUTemp && (strings.Contains(label, "gpu temperature") || strings.Contains(label, "gpu thermal")) {
				res.gpuTempC = val
				res.hasGPUTemp = true
			}
		case hwinfoReadingFan:
			if !res.hasCPUFan && val > 0 && val < 20000 && strings.Contains(label, "cpu") {
				res.cpuFanRPM = val
				res.hasCPUFan = true
			}
		case hwinfoReadingPower:
			if !res.hasCPUPower && val > 0 && val < 1000 && (strings.Contains(label, "cpu package power") || strings.Contains(label, "cpu ppt")) {
				res.cpuPowerW = val
				res.hasCPUPower = true
			}
		}
	}
	return res
}

func detectPawnIODriver() bool {
	p, err := windows.UTF16PtrFromString(`\\.\PawnIO`)
	if err != nil {
		return false
	}
	h, err := windows.CreateFile(p, 0, windows.FILE_SHARE_READ|windows.FILE_SHARE_WRITE, nil, windows.OPEN_EXISTING, 0, 0)
	if err == nil && h != windows.InvalidHandle {
		_ = windows.CloseHandle(h)
		return true
	}
	// ERROR_ACCESS_DENIED also proves the device object exists.
	return err == windows.ERROR_ACCESS_DENIED
}
