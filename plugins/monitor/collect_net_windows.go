//go:build windows

package main

import (
	"strings"
	"time"
	"unsafe"

	"golang.org/x/sys/windows"
)

var (
	iphlpapiMod = windows.NewLazySystemDLL("iphlpapi.dll")

	procGetIfTable2   = iphlpapiMod.NewProc("GetIfTable2")
	procFreeMibTable  = iphlpapiMod.NewProc("FreeMibTable")
)

const (
	ifTypeSoftwareLoopback = 24
	ifTypeTunnel           = 131
	ifOperStatusUp         = 1
)

// mibIfRow2 matches Windows SDK MIB_IF_ROW2 on amd64 (exact size: 1352 bytes).
type mibIfRow2 struct {
	InterfaceLuid               uint64
	InterfaceIndex              uint32
	InterfaceGuid               [16]byte
	Alias                       [257]uint16
	Description                 [257]uint16
	PhysicalAddressLength       uint32
	PhysicalAddress             [32]byte
	PermanentPhysicalAddress    [32]byte
	Mtu                         uint32
	Type                        uint32
	TunnelType                  uint32
	MediaType                   uint32
	PhysicalMediumType          uint32
	AccessType                  uint32
	DirectionType               uint32
	InterfaceAndOperStatusFlags uint8
	_                           [3]byte
	OperStatus                  uint32
	AdminStatus                 uint32
	MediaConnectState           uint32
	NetworkGuid                 [16]byte
	ConnectionType              uint32
	_                           uint32
	TransmitLinkSpeed           uint64
	ReceiveLinkSpeed            uint64
	InOctets                    uint64
	InUcastPkts                 uint64
	InNUcastPkts                uint64
	InDiscards                  uint64
	InErrors                    uint64
	InUnknownProtos             uint64
	InUcastOctets               uint64
	InMulticastOctets           uint64
	InBroadcastOctets           uint64
	OutOctets                   uint64
	OutUcastPkts                uint64
	OutNUcastPkts               uint64
	OutDiscards                 uint64
	OutErrors                   uint64
	OutUcastOctets              uint64
	OutMulticastOctets          uint64
	OutBroadcastOctets          uint64
	OutQLen                     uint64
}

type netCounter struct {
	inOctets  uint64
	outOctets uint64
}

type netCollector struct {
	prev     map[uint64]netCounter
	prevTime time.Time
	store    *TrafficStore
}

func newNetCollector(store *TrafficStore) *netCollector {
	return &netCollector{
		prev:  make(map[uint64]netCounter),
		store: store,
	}
}

func (c *netCollector) sample(now time.Time, filter string) NetMetrics {
	var tablePtr unsafe.Pointer
	r0, _, _ := procGetIfTable2.Call(uintptr(unsafe.Pointer(&tablePtr)))
	if r0 != 0 || tablePtr == nil {
		return NetMetrics{}
	}
	defer procFreeMibTable.Call(uintptr(tablePtr))

	numEntries := *(*uint32)(tablePtr)
	if numEntries == 0 {
		return NetMetrics{}
	}
	// Table array begins at offset 8 on amd64.
	rows := unsafe.Slice((*mibIfRow2)(unsafe.Add(tablePtr, 8)), int(numEntries))

	dt := now.Sub(c.prevTime).Seconds()
	hasPrev := !c.prevTime.IsZero() && dt > 0.05 && dt < 30.0
	nextPrev := make(map[uint64]netCounter, len(rows))
	filterLower := strings.ToLower(strings.TrimSpace(filter))

	var totalDownDelta, totalUpDelta uint64
	var totalDownBps, totalUpBps float64
	var adapters []NetAdapterInfo
	var primaryName string
	var primaryTraffic float64

	for i := range rows {
		row := &rows[i]
		if row.Type == ifTypeSoftwareLoopback || row.Type == ifTypeTunnel {
			continue
		}
		// Bit 0: HardwareInterface, Bit 1: FilterInterface. Skip NDIS filter layers to avoid double-counting.
		isHardware := (row.InterfaceAndOperStatusFlags & 0x01) != 0
		isFilter := (row.InterfaceAndOperStatusFlags & 0x02) != 0
		if isFilter {
			continue
		}
		if row.OperStatus != ifOperStatusUp {
			continue
		}
		alias := windows.UTF16ToString(row.Alias[:])
		desc := windows.UTF16ToString(row.Description[:])
		// When no explicit filter is provided, skip non-hardware virtual adapters unless none exist.
		if filterLower == "" && !isHardware {
			descLower := strings.ToLower(desc)
			if strings.Contains(descLower, "virtual") ||
				strings.Contains(descLower, "hyper-v") ||
				strings.Contains(descLower, "vmware") ||
				strings.Contains(descLower, "loopback") ||
				strings.Contains(descLower, "teredo") ||
				strings.Contains(descLower, "qos") ||
				strings.Contains(descLower, "wfp") {
				continue
			}
		}

		nextPrev[row.InterfaceLuid] = netCounter{inOctets: row.InOctets, outOctets: row.OutOctets}

		var downDelta, upDelta uint64
		var downBps, upBps float64
		if hasPrev {
			if prev, ok := c.prev[row.InterfaceLuid]; ok {
				if row.InOctets >= prev.inOctets {
					downDelta = row.InOctets - prev.inOctets
				}
				if row.OutOctets >= prev.outOctets {
					upDelta = row.OutOctets - prev.outOctets
				}
				downBps = float64(downDelta) / dt
				upBps = float64(upDelta) / dt
			}
		}

		matched := filterLower == "" ||
			strings.Contains(strings.ToLower(alias), filterLower) ||
			strings.Contains(strings.ToLower(desc), filterLower)

		linkMbps := row.ReceiveLinkSpeed / 1_000_000
		if linkMbps > 1_000_000 { // invalid sentinel
			linkMbps = 0
		}
		adapters = append(adapters, NetAdapterInfo{
			Name:        alias,
			Description: desc,
			DownBps:     downBps,
			UpBps:       upBps,
			LinkMbps:    linkMbps,
			Active:      matched,
		})

		if matched {
			totalDownDelta += downDelta
			totalUpDelta += upDelta
			totalDownBps += downBps
			totalUpBps += upBps
			if downBps+upBps > primaryTraffic || primaryName == "" {
				primaryTraffic = downBps + upBps
				primaryName = alias
			}
		}
	}

	c.prev = nextPrev
	c.prevTime = now

	var todayDown, todayUp, sessDown, sessUp uint64
	if c.store != nil {
		todayDown, todayUp, sessDown, sessUp = c.store.Add(totalDownDelta, totalUpDelta, now)
	}

	return NetMetrics{
		DownBps:        totalDownBps,
		UpBps:          totalUpBps,
		ActiveAdapter:  primaryName,
		Adapters:       adapters,
		TodayDownBytes: todayDown,
		TodayUpBytes:   todayUp,
		SessionDown:    sessDown,
		SessionUp:      sessUp,
	}
}
