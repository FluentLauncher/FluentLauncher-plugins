//go:build windows

package main

import (
	"unsafe"
)

var procGetSystemPowerStatus = kernel32Mod.NewProc("GetSystemPowerStatus")

type systemPowerStatus struct {
	ACLineStatus        byte
	BatteryFlag         byte
	BatteryLifePercent  byte
	SystemStatusFlag    byte
	BatteryLifeTime     uint32
	BatteryFullLifeTime uint32
}

func samplePower() PowerMetrics {
	var st systemPowerStatus
	r0, _, _ := procGetSystemPowerStatus.Call(uintptr(unsafe.Pointer(&st)))
	if r0 == 0 {
		return PowerMetrics{}
	}
	// BatteryFlag 128 = No system battery; 255 = Unknown.
	if (st.BatteryFlag&128) != 0 || st.BatteryLifePercent == 255 {
		return PowerMetrics{HasBattery: false, ACOnline: st.ACLineStatus == 1}
	}
	rem := -1
	if st.BatteryLifeTime != 0xFFFFFFFF {
		rem = int(st.BatteryLifeTime)
	}
	return PowerMetrics{
		HasBattery:   true,
		ACOnline:     st.ACLineStatus == 1,
		Charging:     (st.BatteryFlag & 8) != 0,
		Percent:      int(st.BatteryLifePercent),
		RemainingSec: rem,
	}
}
