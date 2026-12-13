package asset

import "testing"

func TestBuildHostDiskProcessCorrelationsMatchesPressureDeviceToBusinessProcess(t *testing.T) {
	busy := 92.5
	await := 0.052
	queue := 6.4
	trend := &HostMetricTrendVO{
		HostID: 7,
		DiskPressureDevices: []HostDiskPressureDevicePoint{{
			Device:          "sda",
			Type:            "ssd",
			BusyRatioMax:    &busy,
			AwaitSecondsMax: &await,
			QueueDepthMax:   &queue,
		}},
	}
	inventory := &HostInventoryVO{
		HostID: 7,
		Disks: []collectorDiskVO{
			{Device: "/dev/sda1", MountPoint: "/data", Fstype: "xfs", Usage: 72.4},
			{Device: "/dev/sdb1", MountPoint: "/backup", Fstype: "ext4", Usage: 30},
		},
		TopProcesses: []AgentProcessInfo{
			{PID: 1507777, Name: "java", DisplayName: "order-service", Command: "java -jar order-service.jar", ReadBytesRate: 1024, WriteBytesRate: 4096, ReadOpsRate: 3, WriteOpsRate: 9},
			{PID: 3681758, Name: "mysqld", Command: "mysqld", ReadBytesRate: 1024, WriteBytesRate: 1024},
		},
		ListeningPorts: []AgentPortInfo{
			{Protocol: "tcp", Port: 8801, ProcessName: "java", DisplayName: "order-service", Command: "java -jar order-service.jar", PID: 1507777},
		},
		WatchResults: []AgentWatchResult{
			{WatchID: "jvm_http", Type: "jvm_http", Healthy: true, PID: 1507777, HeapUsage: 61},
		},
	}
	ApplyTopIOProcesses(inventory)

	items := BuildHostDiskProcessCorrelations(trend, inventory)
	if len(items) != 1 {
		t.Fatalf("correlations len = %d, want 1", len(items))
	}
	item := items[0]
	if item.Device != "sda" {
		t.Fatalf("device = %q, want sda", item.Device)
	}
	if len(item.MountPoints) != 1 || item.MountPoints[0].MountPoint != "/data" {
		t.Fatalf("mount points = %#v, want /data", item.MountPoints)
	}
	if len(item.TopProcesses) == 0 || item.TopProcesses[0].DisplayName != "order-service" {
		t.Fatalf("top processes = %#v, want order-service first", item.TopProcesses)
	}
	if len(item.Ports) != 1 || item.Ports[0].Port != 8801 {
		t.Fatalf("ports = %#v, want port 8801", item.Ports)
	}
	if len(item.JVMWatches) != 1 || item.JVMWatches[0].WatchID != "jvm_http" {
		t.Fatalf("jvm watches = %#v, want jvm_http", item.JVMWatches)
	}
	if item.Confidence != "candidate" {
		t.Fatalf("confidence = %q, want candidate", item.Confidence)
	}
	if !item.HasPressure {
		t.Fatal("has pressure = false, want true")
	}
	if item.HasCapacityRisk {
		t.Fatal("has capacity risk = true, want false")
	}
}

func TestBuildHostDiskProcessCorrelationsSeparatesCapacityRiskFromIOPressure(t *testing.T) {
	busy := 19.8
	await := 0.0
	queue := 0.4
	trend := &HostMetricTrendVO{
		HostID: 13,
		DiskPressureDevices: []HostDiskPressureDevicePoint{{
			Device:          "dm-1",
			Type:            "ssd",
			BusyRatioMax:    &busy,
			AwaitSecondsMax: &await,
			QueueDepthMax:   &queue,
		}},
	}
	inventory := &HostInventoryVO{
		HostID: 13,
		Disks: []collectorDiskVO{{
			Device:     "/dev/dm-1",
			MountPoint: "/",
			Fstype:     "ext4",
			Usage:      96.2,
		}},
		TopIOProcesses: []AgentProcessInfo{{PID: 1265, Name: "kvm", WriteBytesRate: 2.4 * 1024 * 1024}},
	}

	items := BuildHostDiskProcessCorrelations(trend, inventory)
	if len(items) != 1 {
		t.Fatalf("correlations len = %d, want 1", len(items))
	}
	item := items[0]
	if item.HasPressure {
		t.Fatal("has pressure = true, want false")
	}
	if !item.HasCapacityRisk {
		t.Fatal("has capacity risk = false, want true")
	}
	if got := item.Summary; got != "当前无明显 IO 压力；挂载点 / 容量使用率 96.2%，存在容量风险。" {
		t.Fatalf("summary = %q", got)
	}
	if got := item.Action; got != "优先清理或扩容挂载点 /；当前 IO 指标正常，进程列表仅供参考。" {
		t.Fatalf("action = %q", got)
	}
}

func TestHostDiskCorrelationPressureThresholds(t *testing.T) {
	busy := hostDiskBusyPressureThreshold
	await := hostDiskAwaitPressureThresholdSeconds
	queue := hostDiskQueuePressureThreshold

	tests := []struct {
		name string
		item HostDiskProcessCorrelation
	}{
		{name: "busy", item: HostDiskProcessCorrelation{BusyRatioMax: &busy}},
		{name: "await", item: HostDiskProcessCorrelation{AwaitSecondsMax: &await}},
		{name: "queue", item: HostDiskProcessCorrelation{QueueDepthMax: &queue}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if !hostDiskCorrelationHasPressure(tt.item) {
				t.Fatal("has pressure = false, want true at threshold")
			}
		})
	}
}

func TestBuildHostDiskProcessCorrelationsFallsBackToInventoryDisks(t *testing.T) {
	inventory := &HostInventoryVO{
		HostID: 7,
		Disks: []collectorDiskVO{
			{Device: "/dev/nvme0n1p1", MountPoint: "/", Fstype: "xfs"},
			{Device: "/dev/nvme0n1p2", MountPoint: "/data", Fstype: "xfs"},
		},
	}

	items := BuildHostDiskProcessCorrelations(&HostMetricTrendVO{HostID: 7}, inventory)
	if len(items) != 1 {
		t.Fatalf("correlations len = %d, want one physical disk", len(items))
	}
	if items[0].Device != "nvme0n1" {
		t.Fatalf("device = %q, want nvme0n1", items[0].Device)
	}
	if len(items[0].MountPoints) != 2 {
		t.Fatalf("mount points len = %d, want 2", len(items[0].MountPoints))
	}
}

func TestBuildHostDiskProcessCorrelationsOmitsKubeletSubpathMountNoise(t *testing.T) {
	busy := 96.2
	trend := &HostMetricTrendVO{
		HostID: 7,
		DiskPressureDevices: []HostDiskPressureDevicePoint{{
			Device:       "sda",
			Type:         "hdd",
			BusyRatioMax: &busy,
		}},
	}
	inventory := &HostInventoryVO{
		HostID: 7,
		Disks: []collectorDiskVO{
			{Device: "/dev/sda1", MountPoint: "/home", Fstype: "xfs", Usage: 43.4},
			{Device: "/dev/sda1", MountPoint: "/var/lib/kubelet/pods/8ad03802-c1fb-44a5-88dd-cae746493ddb/volume-subpaths/nginx-conf/menu-php-bj-50", Fstype: "xfs", Usage: 43.4},
			{Device: "/dev/sda1", MountPoint: "/var/lib/kubelet/pods/44e97bff-4124-a3b9-4751-6a1553f4c3110/volume-subpaths/nginx-conf/proxy", Fstype: "xfs", Usage: 43.4},
			{Device: "/dev/sdb1", MountPoint: "/backup", Fstype: "ext4", Usage: 21.0},
		},
	}

	items := BuildHostDiskProcessCorrelations(trend, inventory)
	if len(items) != 1 {
		t.Fatalf("correlations len = %d, want 1", len(items))
	}
	if len(items[0].MountPoints) != 1 {
		t.Fatalf("mount points = %#v, want only /home", items[0].MountPoints)
	}
	if items[0].MountPoints[0].MountPoint != "/home" {
		t.Fatalf("mount point = %q, want /home", items[0].MountPoints[0].MountPoint)
	}
}
