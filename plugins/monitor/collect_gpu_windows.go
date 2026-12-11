//go:build windows

package main

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"unsafe"

	"golang.org/x/sys/windows"
)

var (
	pdhMod  = windows.NewLazySystemDLL("pdh.dll")
	dxgiMod = windows.NewLazySystemDLL("dxgi.dll")

	procPdhOpenQueryW                  = pdhMod.NewProc("PdhOpenQueryW")
	procPdhAddEnglishCounterW          = pdhMod.NewProc("PdhAddEnglishCounterW")
	procPdhCollectQueryData            = pdhMod.NewProc("PdhCollectQueryData")
	procPdhGetFormattedCounterValue    = pdhMod.NewProc("PdhGetFormattedCounterValue")
	procPdhGetFormattedCounterArrayW   = pdhMod.NewProc("PdhGetFormattedCounterArrayW")
	procPdhCloseQuery                  = pdhMod.NewProc("PdhCloseQuery")
	procCreateDXGIFactory1             = dxgiMod.NewProc("CreateDXGIFactory1")
)

const (
	pdhFmtDouble  = 0x00000200
	pdhMoreData   = 0x800007D2
	dxgiFlagSw    = 2
)

type pdhFmtCounterValue struct {
	CStatus     uint32
	_           uint32
	DoubleValue float64
}

type pdhFmtCounterValueItem struct {
	SzName   *uint16
	FmtValue pdhFmtCounterValue
}

type guid struct {
	Data1 uint32
	Data2 uint16
	Data3 uint16
	Data4 [8]byte
}

var (
	iidIDXGIFactory1 = guid{0x770aae78, 0xf26f, 0x4dba, [8]byte{0xa8, 0x29, 0x25, 0x3c, 0x83, 0xd1, 0xb3, 0x87}}
	iidIDXGIAdapter3 = guid{0x645967a4, 0x1392, 0x4310, [8]byte{0xa7, 0x98, 0x80, 0x53, 0xce, 0x3e, 0x93, 0xfd}}
)

type dxgiAdapterDesc1 struct {
	Description           [128]uint16
	VendorId              uint32
	DeviceId              uint32
	SubSysId              uint32
	Revision              uint32
	DedicatedVideoMemory  uintptr
	DedicatedSystemMemory uintptr
	SharedSystemMemory    uintptr
	AdapterLuidLow        uint32
	AdapterLuidHigh       int32
	Flags                 uint32
	_                     uint32
}

type dxgiQueryVideoMemoryInfo struct {
	Budget                  uint64
	CurrentUsage            uint64
	AvailableForReservation uint64
	CurrentReservation      uint64
}

// pdhCollector shares one lightweight PDH query for Disk I/O, universal GPU engine utilization, and ACPI thermal zones.
type pdhCollector struct {
	query         uintptr
	diskRead      uintptr
	diskWrite     uintptr
	diskTime      uintptr
	gpuEngine     uintptr
	thermalZone   uintptr
	hasFirstTick  bool
	gpuBuf        []byte
	thermalBuf    []byte
}

func newPDHCollector() *pdhCollector {
	c := &pdhCollector{}
	var q uintptr
	if r0, _, _ := procPdhOpenQueryW.Call(0, 0, uintptr(unsafe.Pointer(&q))); r0 != 0 || q == 0 {
		return c
	}
	c.query = q
	add := func(path string) uintptr {
		p, err := windows.UTF16PtrFromString(path)
		if err != nil {
			return 0
		}
		var h uintptr
		if r0, _, _ := procPdhAddEnglishCounterW.Call(q, uintptr(unsafe.Pointer(p)), 0, uintptr(unsafe.Pointer(&h))); r0 == 0 {
			return h
		}
		return 0
	}
	c.diskRead = add(`\PhysicalDisk(_Total)\Disk Read Bytes/sec`)
	c.diskWrite = add(`\PhysicalDisk(_Total)\Disk Write Bytes/sec`)
	c.diskTime = add(`\PhysicalDisk(_Total)\% Disk Time`)
	c.gpuEngine = add(`\GPU Engine(*)\Utilization Percentage`)
	c.thermalZone = add(`\Thermal Zone Information(*)\Temperature`)
	_, _, _ = procPdhCollectQueryData.Call(q)
	return c
}

func (c *pdhCollector) close() {
	if c != nil && c.query != 0 {
		_, _, _ = procPdhCloseQuery.Call(c.query)
		c.query = 0
	}
}

type pdhSample struct {
	diskReadBps  float64
	diskWriteBps float64
	diskActive   float64
	gpuByLuid    map[string]float64 // keyed by lowercase "0xhigh_0xlow"
	gpuMaxAny    float64
	acpiTempC    float64
	hasACPITemp  bool
}

func (c *pdhCollector) sample() pdhSample {
	var out pdhSample
	if c == nil || c.query == 0 {
		return out
	}
	if r0, _, _ := procPdhCollectQueryData.Call(c.query); r0 != 0 {
		return out
	}
	if !c.hasFirstTick {
		c.hasFirstTick = true
		return out
	}

	readScalar := func(h uintptr) float64 {
		if h == 0 {
			return 0
		}
		var val pdhFmtCounterValue
		if r0, _, _ := procPdhGetFormattedCounterValue.Call(h, pdhFmtDouble, 0, uintptr(unsafe.Pointer(&val))); r0 == 0 && val.CStatus == 0 {
			return val.DoubleValue
		}
		return 0
	}

	out.diskReadBps = max(0, readScalar(c.diskRead))
	out.diskWriteBps = max(0, readScalar(c.diskWrite))
	out.diskActive = clampFloat(readScalar(c.diskTime), 0, 100)

	// Universal GPU engine utilization per adapter LUID (sum per engine type, take max across engine types).
	if c.gpuEngine != 0 {
		items := c.readArray(c.gpuEngine, &c.gpuBuf)
		if len(items) > 0 {
			// Map: luid -> engineType -> sum
			perAdapterEngine := make(map[string]map[string]float64)
			for _, it := range items {
				if it.FmtValue.CStatus != 0 || it.FmtValue.DoubleValue <= 0 || it.SzName == nil {
					continue
				}
				name := strings.ToLower(windows.UTF16PtrToString(it.SzName))
				luidKey, engType := parseGPUEngineInstance(name)
				if luidKey == "" {
					luidKey = "default"
				}
				if perAdapterEngine[luidKey] == nil {
					perAdapterEngine[luidKey] = make(map[string]float64)
				}
				perAdapterEngine[luidKey][engType] += it.FmtValue.DoubleValue
			}
			out.gpuByLuid = make(map[string]float64, len(perAdapterEngine))
			for luidKey, engines := range perAdapterEngine {
				best := 0.0
				for _, sum := range engines {
					if sum > best {
						best = sum
					}
				}
				best = clampFloat(best, 0, 100)
				out.gpuByLuid[luidKey] = best
				if best > out.gpuMaxAny {
					out.gpuMaxAny = best
				}
			}
		}
	}

	// Windows ACPI thermal zone fallback (Kelvin -> Celsius).
	if c.thermalZone != 0 {
		items := c.readArray(c.thermalZone, &c.thermalBuf)
		best := 0.0
		for _, it := range items {
			if it.FmtValue.CStatus != 0 {
				continue
			}
			cTemp := it.FmtValue.DoubleValue - 273.15
			// Filter bogus/placeholder thermal zones (e.g., 27.85C = 301K static stub or out-of-range).
			if cTemp > 28.5 && cTemp < 115.0 && cTemp > best {
				best = cTemp
			}
		}
		if best > 0 {
			out.acpiTempC = best
			out.hasACPITemp = true
		}
	}

	return out
}

func (c *pdhCollector) readArray(counter uintptr, buf *[]byte) []pdhFmtCounterValueItem {
	var bufSize, itemCount uint32
	r0, _, _ := procPdhGetFormattedCounterArrayW.Call(
		counter, pdhFmtDouble,
		uintptr(unsafe.Pointer(&bufSize)),
		uintptr(unsafe.Pointer(&itemCount)),
		0,
	)
	if uint32(r0) != pdhMoreData || bufSize == 0 {
		return nil
	}
	if cap(*buf) < int(bufSize) {
		*buf = make([]byte, bufSize)
	} else {
		*buf = (*buf)[:bufSize]
	}
	r0, _, _ = procPdhGetFormattedCounterArrayW.Call(
		counter, pdhFmtDouble,
		uintptr(unsafe.Pointer(&bufSize)),
		uintptr(unsafe.Pointer(&itemCount)),
		uintptr(unsafe.Pointer(&(*buf)[0])),
	)
	if r0 != 0 || itemCount == 0 {
		return nil
	}
	return unsafe.Slice((*pdhFmtCounterValueItem)(unsafe.Pointer(&(*buf)[0])), int(itemCount))
}

// parseGPUEngineInstance parses "pid_1234_luid_0x00000000_0x00012345_phys_0_eng_0_engtype_3D"
func parseGPUEngineInstance(name string) (luidKey, engType string) {
	if idx := strings.Index(name, "luid_"); idx >= 0 {
		rest := name[idx+5:]
		parts := strings.Split(rest, "_")
		if len(parts) >= 2 {
			luidKey = parts[0] + "_" + parts[1]
		}
	}
	if idx := strings.Index(name, "engtype_"); idx >= 0 {
		engType = name[idx+8:]
	}
	return luidKey, engType
}

// nvmlCollector dynamically loads NVIDIA NVML if installed with NVIDIA drivers (zero admin required).
type nvmlCollector struct {
	dll              *windows.LazyDLL
	initDone         bool
	procInit         *windows.LazyProc
	procShutdown     *windows.LazyProc
	procGetCount     *windows.LazyProc
	procGetHandle    *windows.LazyProc
	procGetName      *windows.LazyProc
	procGetUtil      *windows.LazyProc
	procGetMem       *windows.LazyProc
	procGetTemp      *windows.LazyProc
	procGetPower     *windows.LazyProc
	procGetFan       *windows.LazyProc
	procGetClock     *windows.LazyProc
}

type nvmlUtilization struct {
	GPU    uint32
	Memory uint32
}

type nvmlMemory struct {
	Total uint64
	Free  uint64
	Used  uint64
}

func newNVMLCollector() *nvmlCollector {
	candidates := []string{"nvml.dll"}
	if pf := os.Getenv("ProgramFiles"); pf != "" {
		candidates = append(candidates, filepath.Join(pf, "NVIDIA Corporation", "NVSMI", "nvml.dll"))
	}
	for _, path := range candidates {
		dll := windows.NewLazyDLL(path)
		if err := dll.Load(); err != nil {
			continue
		}
		c := &nvmlCollector{
			dll:           dll,
			procInit:      dll.NewProc("nvmlInit_v2"),
			procShutdown:  dll.NewProc("nvmlShutdown"),
			procGetCount:  dll.NewProc("nvmlDeviceGetCount_v2"),
			procGetHandle: dll.NewProc("nvmlDeviceGetHandleByIndex_v2"),
			procGetName:   dll.NewProc("nvmlDeviceGetName"),
			procGetUtil:   dll.NewProc("nvmlDeviceGetUtilizationRates"),
			procGetMem:    dll.NewProc("nvmlDeviceGetMemoryInfo"),
			procGetTemp:   dll.NewProc("nvmlDeviceGetTemperature"),
			procGetPower:  dll.NewProc("nvmlDeviceGetPowerUsage"),
			procGetFan:    dll.NewProc("nvmlDeviceGetFanSpeed"),
			procGetClock:  dll.NewProc("nvmlDeviceGetClockInfo"),
		}
		if c.procInit.Find() != nil || c.procGetCount.Find() != nil || c.procGetHandle.Find() != nil {
			continue
		}
		if r0, _, _ := c.procInit.Call(); r0 == 0 {
			c.initDone = true
			return c
		}
	}
	return nil
}

func (c *nvmlCollector) close() {
	if c != nil && c.initDone && c.procShutdown.Find() == nil {
		_, _, _ = c.procShutdown.Call()
		c.initDone = false
	}
}

func (c *nvmlCollector) sample() []GPUAdapter {
	if c == nil || !c.initDone {
		return nil
	}
	var count uint32
	if r0, _, _ := c.procGetCount.Call(uintptr(unsafe.Pointer(&count))); r0 != 0 || count == 0 {
		return nil
	}
	if count > 8 {
		count = 8
	}
	out := make([]GPUAdapter, 0, count)
	for i := range count {
		var handle uintptr
		if r0, _, _ := c.procGetHandle.Call(uintptr(i), uintptr(unsafe.Pointer(&handle))); r0 != 0 || handle == 0 {
			continue
		}
		adapter := GPUAdapter{Name: "NVIDIA GPU", Vendor: "NVIDIA"}
		if c.procGetName.Find() == nil {
			var nameBuf [96]byte
			if r0, _, _ := c.procGetName.Call(handle, uintptr(unsafe.Pointer(&nameBuf[0])), uintptr(len(nameBuf))); r0 == 0 {
				if n := cString(nameBuf[:]); n != "" {
					adapter.Name = n
				}
			}
		}
		if c.procGetUtil.Find() == nil {
			var util nvmlUtilization
			if r0, _, _ := c.procGetUtil.Call(handle, uintptr(unsafe.Pointer(&util))); r0 == 0 {
				adapter.UsagePercent = clampFloat(float64(util.GPU), 0, 100)
				adapter.HasUsage = true
			}
		}
		if c.procGetMem.Find() == nil {
			var mem nvmlMemory
			if r0, _, _ := c.procGetMem.Call(handle, uintptr(unsafe.Pointer(&mem))); r0 == 0 {
				adapter.VRAMTotal = mem.Total
				adapter.VRAMUsed = mem.Used
			}
		}
		if c.procGetTemp.Find() == nil {
			var temp uint32
			if r0, _, _ := c.procGetTemp.Call(handle, 0, uintptr(unsafe.Pointer(&temp))); r0 == 0 && temp > 0 && temp < 130 {
				adapter.TempC = float64(temp)
				adapter.HasTemp = true
			}
		}
		if c.procGetPower.Find() == nil {
			var mw uint32
			if r0, _, _ := c.procGetPower.Call(handle, uintptr(unsafe.Pointer(&mw))); r0 == 0 {
				adapter.PowerW = float64(mw) / 1000.0
				adapter.HasPower = true
			}
		}
		if c.procGetFan.Find() == nil {
			var fan uint32
			if r0, _, _ := c.procGetFan.Call(handle, uintptr(unsafe.Pointer(&fan))); r0 == 0 && fan <= 100 {
				adapter.FanPercent = float64(fan)
				adapter.HasFan = true
			}
		}
		if c.procGetClock.Find() == nil {
			var mhz uint32
			if r0, _, _ := c.procGetClock.Call(handle, 0, uintptr(unsafe.Pointer(&mhz))); r0 == 0 {
				adapter.CoreClockMHz = mhz
			}
			if r0, _, _ := c.procGetClock.Call(handle, 2, uintptr(unsafe.Pointer(&mhz))); r0 == 0 {
				adapter.MemClockMHz = mhz
			}
		}
		out = append(out, adapter)
	}
	return out
}

// gpuCollector merges DXGI (all adapters + VRAM), NVML (NVIDIA temp/power/fan/usage), and PDH (universal utilization).
type gpuCollector struct {
	nvml *nvmlCollector
}

func newGPUCollector() *gpuCollector {
	return &gpuCollector{
		nvml: newNVMLCollector(),
	}
}

func (g *gpuCollector) close() {
	if g != nil && g.nvml != nil {
		g.nvml.close()
	}
}

func (g *gpuCollector) sample(pdhData pdhSample) GPUMetrics {
	dxgiAdapters := sampleDXGIAdapters(pdhData)
	nvmlAdapters := g.nvml.sample()

	var merged []GPUAdapter
	if len(dxgiAdapters) > 0 {
		usedNVML := make([]bool, len(nvmlAdapters))
		for _, d := range dxgiAdapters {
			if d.Vendor == "NVIDIA" {
				for idx, nv := range nvmlAdapters {
					if !usedNVML[idx] && (strings.EqualFold(d.Name, nv.Name) || strings.Contains(strings.ToLower(d.Name), strings.ToLower(nv.Name)) || len(nvmlAdapters) == 1) {
						usedNVML[idx] = true
						if nv.HasUsage {
							d.UsagePercent = nv.UsagePercent
							d.HasUsage = true
						}
						if nv.VRAMTotal > 0 {
							d.VRAMTotal = nv.VRAMTotal
						}
						if nv.VRAMUsed > 0 {
							d.VRAMUsed = nv.VRAMUsed
						}
						d.TempC = nv.TempC
						d.HasTemp = nv.HasTemp
						d.PowerW = nv.PowerW
						d.HasPower = nv.HasPower
						d.FanPercent = nv.FanPercent
						d.HasFan = nv.HasFan
						d.CoreClockMHz = nv.CoreClockMHz
						d.MemClockMHz = nv.MemClockMHz
						break
					}
				}
			}
			merged = append(merged, d)
		}
	} else if len(nvmlAdapters) > 0 {
		merged = nvmlAdapters
	}

	if len(merged) == 0 {
		if pdhData.gpuMaxAny > 0 {
			primary := GPUAdapter{Name: "GPU", Vendor: "Generic", UsagePercent: pdhData.gpuMaxAny, HasUsage: true}
			return GPUMetrics{Available: true, Primary: primary, Adapters: []GPUAdapter{primary}}
		}
		return GPUMetrics{}
	}

	// Pick the best primary adapter: prefer discrete GPU (largest dedicated VRAM / NVIDIA / AMD), or highest active usage.
	bestIdx := 0
	for i := 1; i < len(merged); i++ {
		if gpuRank(merged[i]) > gpuRank(merged[bestIdx]) {
			bestIdx = i
		}
	}
	return GPUMetrics{
		Available: true,
		Primary:   merged[bestIdx],
		Adapters:  merged,
	}
}

func gpuRank(a GPUAdapter) uint64 {
	var score uint64
	if a.HasTemp {
		score += 1 << 50
	}
	score += a.VRAMTotal
	if a.UsagePercent > 5 {
		score += uint64(a.UsagePercent) << 20
	}
	return score
}

func sampleDXGIAdapters(pdhData pdhSample) []GPUAdapter {
	if procCreateDXGIFactory1.Find() != nil {
		return nil
	}
	var factory unsafe.Pointer
	hr, _, _ := procCreateDXGIFactory1.Call(uintptr(unsafe.Pointer(&iidIDXGIFactory1)), uintptr(unsafe.Pointer(&factory)))
	if int32(hr) < 0 || factory == nil {
		return nil
	}
	defer comRelease(factory)

	var adapters []GPUAdapter
	for idx := uint32(0); idx < 8; idx++ {
		var adapter1 unsafe.Pointer
		// IDXGIFactory1::EnumAdapters1 is vtable slot 12.
		hr := comCall(factory, 12, uintptr(idx), uintptr(unsafe.Pointer(&adapter1)))
		if int32(hr) < 0 || adapter1 == nil {
			break
		}
		var desc dxgiAdapterDesc1
		// IDXGIAdapter1::GetDesc1 is vtable slot 10.
		if int32(comCall(adapter1, 10, uintptr(unsafe.Pointer(&desc)))) >= 0 && (desc.Flags&dxgiFlagSw) == 0 {
			name := strings.TrimSpace(windows.UTF16ToString(desc.Description[:]))
			vendor := vendorName(desc.VendorId)
			item := GPUAdapter{
				Name:      name,
				Vendor:    vendor,
				VRAMTotal: uint64(desc.DedicatedVideoMemory),
			}
			var adapter3 unsafe.Pointer
			if int32(comCall(adapter1, 0, uintptr(unsafe.Pointer(&iidIDXGIAdapter3)), uintptr(unsafe.Pointer(&adapter3)))) >= 0 && adapter3 != nil {
				var localInfo, sharedInfo dxgiQueryVideoMemoryInfo
				// IDXGIAdapter3::QueryVideoMemoryInfo is vtable slot 14.
				if int32(comCall(adapter3, 14, 0, 0, uintptr(unsafe.Pointer(&localInfo)))) >= 0 {
					item.VRAMUsed = localInfo.CurrentUsage
					if item.VRAMTotal == 0 && localInfo.Budget > 0 {
						item.VRAMTotal = localInfo.Budget
					}
				}
				if int32(comCall(adapter3, 14, 0, 1, uintptr(unsafe.Pointer(&sharedInfo)))) >= 0 {
					item.SharedUsed = sharedInfo.CurrentUsage
				}
				comRelease(adapter3)
			}
			luidKey := fmt.Sprintf("0x%08x_0x%08x", uint32(desc.AdapterLuidHigh), desc.AdapterLuidLow)
			if usage, ok := pdhData.gpuByLuid[luidKey]; ok {
				item.UsagePercent = usage
				item.HasUsage = true
			}
			adapters = append(adapters, item)
		}
		comRelease(adapter1)
	}
	return adapters
}

func vendorName(vendorID uint32) string {
	switch vendorID {
	case 0x10DE:
		return "NVIDIA"
	case 0x1002, 0x1022:
		return "AMD"
	case 0x8086:
		return "Intel"
	default:
		return "Generic"
	}
}

func comCall(obj unsafe.Pointer, slot uintptr, args ...uintptr) uintptr {
	vtbl := *(*unsafe.Pointer)(obj)
	fn := *(*uintptr)(unsafe.Add(vtbl, slot*unsafe.Sizeof(uintptr(0))))
	callArgs := make([]uintptr, 0, len(args)+1)
	callArgs = append(callArgs, uintptr(obj))
	callArgs = append(callArgs, args...)
	r0, _, _ := syscall.SyscallN(fn, callArgs...)
	return r0
}

func comRelease(obj unsafe.Pointer) {
	if obj != nil {
		comCall(obj, 2)
	}
}

func cString(b []byte) string {
	for i, c := range b {
		if c == 0 {
			return strings.TrimSpace(string(b[:i]))
		}
	}
	return strings.TrimSpace(string(b))
}
