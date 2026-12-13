package asset

import (
	"testing"

	"github.com/ydcloud-dy/opshub/pkg/collector"
)

func TestDiskTrendUsesOneLocalFilesystemPerTimestamp(t *testing.T) {
	makeSeries := func(device, mount string, first, second float64) prometheusMatrixSeries {
		return sampleSeries(map[string]string{"device": device, "mount_point": mount},
			[]prometheusSample{{Timestamp: 60, Value: first}, {Timestamp: 120, Value: second}})
	}
	used := []prometheusMatrixSeries{
		makeSeries("/dev/dm-0", "/", 40, 50),
		makeSeries("/dev/dm-0", "/var/lib/kubelet/pods/a/config", 40, 50),
		makeSeries("/dev/sdb", "/data", 10, 20),
		makeSeries("192.0.2.23:/share", "/nfs", 1, 1),
		makeSeries("tmpfs", "/run", 1, 1),
	}
	total := []prometheusMatrixSeries{
		makeSeries("/dev/dm-0", "/", 100, 100),
		makeSeries("/dev/dm-0", "/var/lib/kubelet/pods/a/config", 100, 100),
		makeSeries("/dev/sdb", "/data", 100, 100),
		makeSeries("192.0.2.23:/share", "/nfs", 1000, 1000),
		makeSeries("tmpfs", "/run", 1000, 1000),
	}
	values := AggregateLocalDiskUsage(used, total)
	if values[60] != 25 || values[120] != 35 {
		t.Fatalf("trend values = %+v", values)
	}
	if remoteOnly := AggregateLocalDiskUsage(used[3:], total[3:]); len(remoteOnly) != 0 {
		t.Fatalf("network-only data became a local trend: %+v", remoteOnly)
	}
}

func TestDiskInventoryAndInspectionExportSeparateNetworkStorage(t *testing.T) {
	disks := []collector.DiskInfo{
		{Device: "/dev/dm-0", MountPoint: "/", Fstype: "xfs", Total: 100},
		{Device: "/dev/dm-0", MountPoint: "/config", Fstype: "xfs", Total: 100},
		{Device: "192.0.2.23:/share", MountPoint: "/data", Fstype: "nfs4", Total: 1000},
	}
	if summary := summarizeReportedDisks(disks); len(summary) != 1 || summary[0].MountPoint != "/" {
		t.Fatalf("host summary = %+v", summary)
	}
	inventory := convertDiskInventory(disks)
	if len(inventory) != 3 || inventory[1].SummaryMountPoint != "/" || inventory[2].StorageType != "network" {
		t.Fatalf("inventory = %+v", inventory)
	}
	appendices := docxDiskAppendices(decodeInspectionJSON(encodeInspectionJSON(inventory)))
	if len(appendices) != 2 || len(appendices[0].Rows) != 2 || len(appendices[1].Rows) != 1 {
		t.Fatalf("inspection disk appendices = %+v", appendices)
	}
}
