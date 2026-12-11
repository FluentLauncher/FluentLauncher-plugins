//go:build windows

package main

import (
	"crypto/sha256"
	_ "embed"
	"encoding/binary"
	"encoding/hex"
	"errors"
	"math"
	"os"
	"path/filepath"
	"strings"
	"time"
	"unsafe"

	"golang.org/x/sys/windows"
	"golang.org/x/sys/windows/registry"
)

//go:embed pawnio_assets/PawnIO_setup.exe
var embeddedPawnIOSetup []byte

//go:embed pawnio_assets/IntelMSR.bin
var embeddedIntelMSR []byte

//go:embed pawnio_assets/AMDFamily17.bin
var embeddedAMDFamily17 []byte

const (
	pawnIOSetupSHA256    = "1f519a22e47187f70a1379a48ca604981c4fcf694f4e65b734aaa74a9fba3032"
	sensorShmName        = `Global\FluentLauncherMonitorSensors`
	sensorShmMagic       = uint32(0x464C4D53) // "FLMS"
	sensorShmVersion     = uint32(1)
	sensorShmSize        = 64
	sensorFlagHasTemp    = uint32(1 << 0)
	sensorFlagHasPower   = uint32(1 << 1)
	sensorFlagVendorAMD  = uint32(1 << 2)
)

// Intel MSR addresses (from IntelMSR.p)
const (
	msrIA32ThermStatus        = 0x0000019C
	msrIA32TemperatureTarget  = 0x000001A2
	msrIA32PackageThermStatus = 0x000001B1
	msrIntelRAPLPowerUnit     = 0x00000606
	msrIntelPkgEnergyStatus   = 0x00000611
)

// AMD Family 17h-1Ah addresses (from AMDFamily17.p)
const (
	smnAMDThermCurTmp   = 0x00059800
	msrAMDPwrUnit       = 0xC0010299
	msrAMDPkgEnergyStat = 0xC001029B
)

type cpuVendor int

const (
	cpuVendorUnknown cpuVendor = iota
	cpuVendorIntel
	cpuVendorAMD
)

func detectCPUVendor() cpuVendor {
	k, err := registry.OpenKey(registry.LOCAL_MACHINE, `HARDWARE\DESCRIPTION\System\CentralProcessor\0`, registry.QUERY_VALUE)
	if err != nil {
		return cpuVendorUnknown
	}
	defer k.Close()
	v, _, err := k.GetStringValue("VendorIdentifier")
	if err != nil {
		return cpuVendorUnknown
	}
	v = strings.ToLower(strings.TrimSpace(v))
	switch {
	case strings.Contains(v, "intel"):
		return cpuVendorIntel
	case strings.Contains(v, "amd"):
		return cpuVendorAMD
	default:
		return cpuVendorUnknown
	}
}

func pawnIOLibPath() string {
	pf := os.Getenv("ProgramFiles")
	if pf == "" {
		pf = `C:\Program Files`
	}
	return filepath.Join(pf, "PawnIO", "PawnIOLib.dll")
}

func isPawnIOInstalled() bool {
	if _, err := os.Stat(pawnIOLibPath()); err == nil {
		return true
	}
	return detectPawnIODriver()
}

// pawnIOReader talks to the installed PawnIO kernel driver via PawnIOLib.dll.
// Opening \Device\PawnIO requires LocalSystem or Administrator privileges.
type pawnIOReader struct {
	dll         *windows.LazyDLL
	procOpen    *windows.LazyProc
	procLoad    *windows.LazyProc
	procExec    *windows.LazyProc
	procClose   *windows.LazyProc
	handle      uintptr
	vendor      cpuVendor
	tjMax       float64
	energyUnit  float64
	prevEnergy  uint32
	prevTime    time.Time
	hasPrevEner bool
}

func newPawnIOReader() (*pawnIOReader, error) {
	libPath := pawnIOLibPath()
	if _, err := os.Stat(libPath); err != nil {
		return nil, err
	}
	dll := windows.NewLazyDLL(libPath)
	if err := dll.Load(); err != nil {
		return nil, err
	}
	r := &pawnIOReader{
		dll:       dll,
		procOpen:  dll.NewProc("pawnio_open"),
		procLoad:  dll.NewProc("pawnio_load"),
		procExec:  dll.NewProc("pawnio_execute"),
		procClose: dll.NewProc("pawnio_close"),
		vendor:    detectCPUVendor(),
		tjMax:     100.0,
	}
	if r.procOpen.Find() != nil || r.procLoad.Find() != nil || r.procExec.Find() != nil || r.procClose.Find() != nil {
		return nil, errors.New("PawnIOLib.dll exports incomplete")
	}

	var handle uintptr
	hr, _, _ := r.procOpen.Call(uintptr(unsafe.Pointer(&handle)))
	if int32(hr) < 0 || handle == 0 {
		return nil, errors.New("pawnio_open failed (requires driver & elevated/service privilege)")
	}
	r.handle = handle

	var blob []byte
	switch r.vendor {
	case cpuVendorIntel:
		blob = embeddedIntelMSR
	case cpuVendorAMD:
		blob = embeddedAMDFamily17
	default:
		r.close()
		return nil, errors.New("unsupported CPU vendor for PawnIO")
	}

	hr, _, _ = r.procLoad.Call(r.handle, uintptr(unsafe.Pointer(&blob[0])), uintptr(len(blob)))
	if int32(hr) < 0 {
		r.close()
		return nil, errors.New("pawnio_load failed")
	}

	r.initCalibration()
	return r, nil
}

func (r *pawnIOReader) close() {
	if r != nil && r.handle != 0 {
		_, _, _ = r.procClose.Call(r.handle)
		r.handle = 0
	}
}

func (r *pawnIOReader) exec1(fnName string, arg uint64) (uint64, bool) {
	if r == nil || r.handle == 0 {
		return 0, false
	}
	nameBytes := append([]byte(fnName), 0)
	in := [1]uint64{arg}
	var out [1]uint64
	var retSize uintptr
	hr, _, _ := r.procExec.Call(
		r.handle,
		uintptr(unsafe.Pointer(&nameBytes[0])),
		uintptr(unsafe.Pointer(&in[0])),
		1,
		uintptr(unsafe.Pointer(&out[0])),
		1,
		uintptr(unsafe.Pointer(&retSize)),
	)
	if int32(hr) < 0 || retSize < 1 {
		return 0, false
	}
	return out[0], true
}

func (r *pawnIOReader) initCalibration() {
	switch r.vendor {
	case cpuVendorIntel:
		if val, ok := r.exec1("ioctl_read_msr", msrIA32TemperatureTarget); ok {
			tj := float64((val >> 16) & 0xFF)
			if tj >= 60 && tj <= 115 {
				r.tjMax = tj
			}
		}
		if val, ok := r.exec1("ioctl_read_msr", msrIntelRAPLPowerUnit); ok {
			exp := (val >> 8) & 0x1F
			if exp < 32 {
				r.energyUnit = 1.0 / float64(uint64(1)<<exp)
			}
		}
	case cpuVendorAMD:
		if val, ok := r.exec1("ioctl_read_msr", msrAMDPwrUnit); ok {
			exp := (val >> 8) & 0x1F
			if exp < 32 {
				r.energyUnit = 1.0 / float64(uint64(1)<<exp)
			}
		}
	}
}

func (r *pawnIOReader) sample(now time.Time) (tempC float64, hasTemp bool, powerW float64, hasPower bool) {
	if r == nil || r.handle == 0 {
		return 0, false, 0, false
	}
	switch r.vendor {
	case cpuVendorIntel:
		// Package thermal status first, fall back to core 0 thermal status.
		if val, ok := r.exec1("ioctl_read_msr", msrIA32PackageThermStatus); ok {
			delta := float64((val >> 16) & 0x7F)
			t := r.tjMax - delta
			if t > 5 && t < 125 {
				tempC, hasTemp = t, true
			}
		}
		if !hasTemp {
			if val, ok := r.exec1("ioctl_read_msr", msrIA32ThermStatus); ok && (val&(1<<31)) != 0 {
				delta := float64((val >> 16) & 0x7F)
				t := r.tjMax - delta
				if t > 5 && t < 125 {
					tempC, hasTemp = t, true
				}
			}
		}
		if r.energyUnit > 0 {
			if val, ok := r.exec1("ioctl_read_msr", msrIntelPkgEnergyStatus); ok {
				powerW, hasPower = r.computePower(uint32(val), now)
			}
		}

	case cpuVendorAMD:
		if val, ok := r.exec1("ioctl_read_smn", smnAMDThermCurTmp); ok {
			raw := uint32(val)
			t := float64((raw>>21)&0x7FF) * 0.125
			if (raw & 0x80000) != 0 {
				t -= 49.0
			}
			if t > 5 && t < 125 {
				tempC, hasTemp = t, true
			}
		}
		if r.energyUnit > 0 {
			if val, ok := r.exec1("ioctl_read_msr", msrAMDPkgEnergyStat); ok {
				powerW, hasPower = r.computePower(uint32(val), now)
			}
		}
	}
	return tempC, hasTemp, powerW, hasPower
}

func (r *pawnIOReader) computePower(cur uint32, now time.Time) (float64, bool) {
	if !r.hasPrevEner {
		r.prevEnergy = cur
		r.prevTime = now
		r.hasPrevEner = true
		return 0, false
	}
	dt := now.Sub(r.prevTime).Seconds()
	delta := cur - r.prevEnergy // unsigned wrap-around handles 32-bit counter rollover
	r.prevEnergy = cur
	r.prevTime = now
	if dt < 0.1 || dt > 30 {
		return 0, false
	}
	w := float64(delta) * r.energyUnit / dt
	if w < 0 || w > 1000 || math.IsNaN(w) || math.IsInf(w, 0) {
		return 0, false
	}
	return w, true
}

// sensorShmData is the fixed 64-byte binary layout published by the LocalSystem sensor service.
type sensorShmData struct {
	CPUTempC  float64
	CPUPowerW float64
	HasTemp   bool
	HasPower  bool
	IsAMD     bool
	Fresh     bool
}

func encodeSensorShm(dst []byte, now time.Time, tempC float64, hasTemp bool, powerW float64, hasPower bool, vendor cpuVendor) {
	if len(dst) < sensorShmSize {
		return
	}
	var flags uint32
	if hasTemp {
		flags |= sensorFlagHasTemp
	}
	if hasPower {
		flags |= sensorFlagHasPower
	}
	if vendor == cpuVendorAMD {
		flags |= sensorFlagVendorAMD
	}
	binary.LittleEndian.PutUint32(dst[0:4], sensorShmMagic)
	binary.LittleEndian.PutUint32(dst[4:8], sensorShmVersion)
	binary.LittleEndian.PutUint64(dst[8:16], uint64(now.UnixMilli()))
	binary.LittleEndian.PutUint64(dst[16:24], math.Float64bits(tempC))
	binary.LittleEndian.PutUint64(dst[24:32], math.Float64bits(powerW))
	binary.LittleEndian.PutUint32(dst[32:36], flags)
}

func decodeSensorShm(src []byte, now time.Time) sensorShmData {
	if len(src) < sensorShmSize {
		return sensorShmData{}
	}
	if binary.LittleEndian.Uint32(src[0:4]) != sensorShmMagic || binary.LittleEndian.Uint32(src[4:8]) != sensorShmVersion {
		return sensorShmData{}
	}
	ts := int64(binary.LittleEndian.Uint64(src[8:16]))
	age := now.UnixMilli() - ts
	if age < -5000 || age > 8000 {
		return sensorShmData{}
	}
	tempC := math.Float64frombits(binary.LittleEndian.Uint64(src[16:24]))
	powerW := math.Float64frombits(binary.LittleEndian.Uint64(src[24:32]))
	flags := binary.LittleEndian.Uint32(src[32:36])
	hasTemp := (flags&sensorFlagHasTemp) != 0 && tempC > 5 && tempC < 125 && !math.IsNaN(tempC)
	hasPower := (flags&sensorFlagHasPower) != 0 && powerW >= 0 && powerW < 1000 && !math.IsNaN(powerW)
	return sensorShmData{
		CPUTempC:  tempC,
		CPUPowerW: powerW,
		HasTemp:   hasTemp,
		HasPower:  hasPower,
		IsAMD:     (flags & sensorFlagVendorAMD) != 0,
		Fresh:     true,
	}
}

func readPawnIOSharedMemory(now time.Time) sensorShmData {
	namePtr, err := windows.UTF16PtrFromString(sensorShmName)
	if err != nil {
		return sensorShmData{}
	}
	hMap, _, _ := procOpenFileMappingW.Call(fileMapRead, 0, uintptr(unsafe.Pointer(namePtr)))
	if hMap == 0 {
		return sensorShmData{}
	}
	defer windows.CloseHandle(windows.Handle(hMap))

	viewPtr, _, _ := procMapViewOfFile.Call(hMap, fileMapRead, 0, 0, sensorShmSize)
	if viewPtr == 0 {
		return sensorShmData{}
	}
	defer procUnmapViewOfFile.Call(viewPtr)

	buf := unsafe.Slice((*byte)(unsafe.Add(nil, viewPtr)), sensorShmSize)
	return decodeSensorShm(buf, now)
}

func verifyEmbeddedPawnIOSetup() error {
	sum := sha256.Sum256(embeddedPawnIOSetup)
	if hex.EncodeToString(sum[:]) != pawnIOSetupSHA256 {
		return errors.New("embedded PawnIO_setup.exe checksum mismatch")
	}
	return nil
}
