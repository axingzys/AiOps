package main

import (
	"context"
	"encoding/json"
	"log"
	"strings"
	"sync/atomic"
	"time"

	gnet "github.com/shirou/gopsutil/v4/net"
	assetbiz "github.com/ydcloud-dy/opshub/internal/biz/asset"
	"github.com/ydcloud-dy/opshub/pkg/agentgateway"
	"github.com/ydcloud-dy/opshub/pkg/collector"
	"github.com/yusufpapurcu/wmi"
)

type selfNetworkIO struct {
	Name       string `json:"name"`
	BytesRecv  uint64 `json:"bytesRecv"`
	BytesSent  uint64 `json:"bytesSent"`
	ErrorsRecv uint64 `json:"errorsRecv"`
	ErrorsSent uint64 `json:"errorsSent"`
	DropRecv   uint64 `json:"dropRecv"`
	DropSent   uint64 `json:"dropSent"`
}

type selfDiskIO struct {
	Device     string `json:"device"`
	ReadBytes  uint64 `json:"readBytes"`
	WriteBytes uint64 `json:"writeBytes"`
	ReadCount  uint64 `json:"readCount"`
	WriteCount uint64 `json:"writeCount"`
}

func collectSelfPerformance(ctx context.Context, report *assetbiz.AgentReportRequest, state *selfPerformanceState) {
	report.Network = collectSelfNetworkIO(ctx, report.Interfaces)
	report.DiskIO = collectSelfDiskIO(ctx)
	report.WindowsPerformance, _ = json.Marshal(collectWindowsPressure(ctx, state))
}

type windowsSystemPressure struct {
	ProcessorQueueLength uint32
}

// WMI queries cannot be interrupted through this provider. Keep at most one
// optional query in flight and reserve time for sending the base report.
var selfWindowsPressureInFlight atomic.Bool

func collectWindowsPressure(ctx context.Context, state *selfPerformanceState) agentgateway.WindowsPerformance {
	var result agentgateway.WindowsPerformance
	if ctx.Err() != nil || !selfWindowsPressureInFlight.CompareAndSwap(false, true) {
		state.sampleWindowsDisks(time.Now(), nil)
		return result
	}
	queue := make(chan *uint32, 1)
	disks := make(chan []windowsDiskPressureCounters, 1)
	queryCtx, cancel := context.WithTimeout(ctx, 2500*time.Millisecond)
	defer cancel()
	go func() {
		defer selfWindowsPressureInFlight.Store(false)
		// The optional queries must not hold the default WMI lock used by
		// the base inventory and throughput collectors.
		client, err := wmi.InitializeSWbemServices(&wmi.Client{})
		if err != nil {
			log.Printf("网关本机压力计数器连接失败: %v", err)
			queue <- nil
			disks <- nil
			return
		}
		defer client.Close()
		var system []windowsSystemPressure
		if err := client.Query("SELECT ProcessorQueueLength FROM Win32_PerfRawData_PerfOS_System", &system); err != nil {
			log.Printf("网关本机处理器队列采集失败: %v", err)
			system = nil
		}
		if len(system) == 1 {
			queue <- &system[0].ProcessorQueueLength
		} else {
			queue <- nil
		}
		var rows []windowsDiskPressureCounters
		if queryCtx.Err() == nil {
			if err := client.Query("SELECT Name, CurrentDiskQueueLength, PercentDiskReadTime, PercentDiskWriteTime, AvgDisksecPerRead_Base, AvgDisksecPerWrite_Base, PercentIdleTime, PercentIdleTime_Base FROM Win32_PerfRawData_PerfDisk_LogicalDisk", &rows); err != nil {
				log.Printf("网关本机磁盘压力采集失败: %v", err)
				rows = nil
			}
		}
		disks <- rows
	}()
	var rows []windowsDiskPressureCounters
	select {
	case result.ProcessorQueue = <-queue:
		select {
		case rows = <-disks:
		case <-queryCtx.Done():
		}
	case <-queryCtx.Done():
	}
	result.Disks = state.sampleWindowsDisks(time.Now(), rows)
	return result
}

func collectSelfNetworkIO(ctx context.Context, interfaces []collector.NetworkInterface) json.RawMessage {
	counters, err := gnet.IOCountersWithContext(ctx, true)
	if err != nil {
		log.Printf("网关本机网络计数器采集失败: %v", err)
		return nil
	}
	// The inventory already excludes loopback and link-local-only interfaces.
	names := make(map[string]bool, len(interfaces))
	for _, iface := range interfaces {
		if name := strings.TrimSpace(iface.Name); name != "" {
			names[name] = true
		}
	}
	items := make([]selfNetworkIO, 0, len(names))
	for _, counter := range counters {
		name := strings.TrimSpace(counter.Name)
		if names[name] {
			items = append(items, selfNetworkIO{
				Name: name, BytesRecv: counter.BytesRecv, BytesSent: counter.BytesSent,
				ErrorsRecv: counter.Errin, ErrorsSent: counter.Errout,
				DropRecv: counter.Dropin, DropSent: counter.Dropout,
			})
		}
	}
	if len(items) == 0 {
		return nil
	}
	payload, _ := json.Marshal(items)
	return payload
}

type windowsDiskPerformance struct {
	Name                 string
	DiskReadBytesPerSec  uint64
	DiskWriteBytesPerSec uint64
	DiskReadsPerSec      uint32
	DiskWritesPerSec     uint32
}

// Keep a timed-out WMI query from leaving another query pending every minute.
var selfDiskQueryInFlight atomic.Bool

func collectSelfDiskIO(ctx context.Context) json.RawMessage {
	if ctx.Err() != nil || !selfDiskQueryInFlight.CompareAndSwap(false, true) {
		return nil
	}
	counters := make(chan []windowsDiskPerformance, 1)
	go func() {
		defer selfDiskQueryInFlight.Store(false)
		defer close(counters)
		var rows []windowsDiskPerformance
		// Raw WMI fields are cumulative despite their PerSec suffix. LocalService
		// can query these counters without opening an administrative volume handle.
		if err := wmi.Query("SELECT Name, DiskReadBytesPerSec, DiskWriteBytesPerSec, DiskReadsPerSec, DiskWritesPerSec FROM Win32_PerfRawData_PerfDisk_LogicalDisk", &rows); err != nil {
			log.Printf("网关本机磁盘 I/O 计数器采集失败: %v", err)
			return
		}
		counters <- rows
	}()

	queryCtx, cancel := context.WithTimeout(ctx, 3*time.Second)
	defer cancel()
	select {
	case rows := <-counters:
		return encodeSelfDiskIO(rows)
	case <-queryCtx.Done():
		log.Printf("网关本机磁盘 I/O 计数器采集超时")
		return nil
	}
}

func encodeSelfDiskIO(rows []windowsDiskPerformance) json.RawMessage {
	items := make([]selfDiskIO, 0, len(rows))
	for _, row := range rows {
		device := windowsDriveLetter(row.Name)
		// Only named local drives match the filesystem inventory. Excluding
		// _Total also prevents counting the same I/O twice.
		if device == "" {
			continue
		}
		items = append(items, selfDiskIO{
			Device: device, ReadBytes: row.DiskReadBytesPerSec, WriteBytes: row.DiskWriteBytesPerSec,
			ReadCount: uint64(row.DiskReadsPerSec), WriteCount: uint64(row.DiskWritesPerSec),
		})
	}
	if len(items) == 0 {
		return nil
	}
	payload, _ := json.Marshal(items)
	return payload
}
