package main

import (
	"context"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/prometheus/client_golang/prometheus"
	dto "github.com/prometheus/client_model/go"
	"github.com/shirou/gopsutil/v4/disk"
	gnet "github.com/shirou/gopsutil/v4/net"
)

func TestBuildMountedDiskIODeviceSet(t *testing.T) {
	disks := []diskInfo{
		{Device: "/dev/dm-0", MountPoint: "/", Fstype: "ext4"},
		{Device: "/dev/sda2", MountPoint: "/boot", Fstype: "ext4"},
		{Device: "/dev/loop0", MountPoint: "/snap/core20/1", Fstype: "squashfs"},
		{Device: "efivarfs", MountPoint: "/sys/firmware/efi/efivars", Fstype: "efivarfs"},
	}

	items := buildMountedDiskIODeviceSet(disks)
	if len(items) != 2 {
		t.Fatalf("expected 2 mounted devices, got %d", len(items))
	}
	if _, ok := items["dm-0"]; !ok {
		t.Fatalf("expected dm-0 in mounted device set")
	}
	if _, ok := items["sda2"]; !ok {
		t.Fatalf("expected sda2 in mounted device set")
	}
	if _, ok := items["loop0"]; ok {
		t.Fatalf("did not expect loop0 in mounted device set")
	}
}

func TestBuildMountedDiskIODeviceSetResolvesMapperSymlink(t *testing.T) {
	origEval := evalDiskDeviceSymlinks
	defer func() { evalDiskDeviceSymlinks = origEval }()
	evalDiskDeviceSymlinks = func(path string) (string, error) {
		if path == "/dev/mapper/centos-root" {
			return "/dev/dm-0", nil
		}
		return path, nil
	}
	disks := []diskInfo{
		{Device: "/dev/mapper/centos-root", MountPoint: "/", Fstype: "xfs"},
		{Device: "/dev/sda1", MountPoint: "/boot", Fstype: "xfs"},
	}
	items := buildMountedDiskIODeviceSet(disks)
	if _, ok := items["dm-0"]; !ok {
		t.Fatalf("expected resolved dm-0 in mounted device set, got %v", items)
	}
	if _, ok := items["mapper/centos-root"]; !ok {
		t.Fatalf("expected mapper/centos-root in mounted device set, got %v", items)
	}
	if _, ok := items["sda1"]; !ok {
		t.Fatalf("expected sda1 in mounted device set, got %v", items)
	}
}

func TestNormalizeMetricDiskDeviceName(t *testing.T) {
	if got := normalizeMetricDiskDeviceName(`/dev/dm-0`); got != "dm-0" {
		t.Fatalf("unexpected linux device normalization: %q", got)
	}
	if got := normalizeMetricDiskDeviceName(`C:\\`); got != "c:" {
		t.Fatalf("unexpected windows device normalization: %q", got)
	}
}

func TestBuildDiskIOInfoConvertsCountersToSeconds(t *testing.T) {
	item := buildDiskIOInfo("sda", disk.IOCountersStat{
		ReadCount:      10,
		WriteCount:     20,
		ReadBytes:      1024,
		WriteBytes:     2048,
		ReadTime:       1500,
		WriteTime:      2500,
		IoTime:         3500,
		WeightedIO:     4500,
		IopsInProgress: 3,
	})

	if item.ReadCount != 10 || item.WriteCount != 20 {
		t.Fatalf("unexpected op counters: %#v", item)
	}
	if item.ReadTimeSeconds != 1.5 || item.WriteTimeSeconds != 2.5 || item.IOTimeSeconds != 3.5 || item.WeightedIOTimeSeconds != 4.5 {
		t.Fatalf("unexpected second counters: %#v", item)
	}
	if item.InFlight != 3 {
		t.Fatalf("in flight = %d, want 3", item.InFlight)
	}
}

func TestShouldIgnoreDiskIODeviceDefaults(t *testing.T) {
	for _, name := range []string{"loop0", "ram1", "sr0", "fd0", "zram0"} {
		if !shouldIgnoreDiskIODevice(name) {
			t.Fatalf("%s should be ignored", name)
		}
	}
	for _, name := range []string{"sda", "dm-0", "nvme0n1"} {
		if shouldIgnoreDiskIODevice(name) {
			t.Fatalf("%s should not be ignored", name)
		}
	}
}

func TestFilesystemMetricLabelsIncludeFSType(t *testing.T) {
	labels := filesystemMetricLabels(diskInfo{
		Device:     "/dev/sda1",
		MountPoint: "/var/lib/mysql",
		Fstype:     "xfs",
	})
	if labels["mount_point"] != "/var/lib/mysql" || labels["device"] != "/dev/sda1" || labels["fstype"] != "xfs" {
		t.Fatalf("filesystem labels = %#v", labels)
	}
}

func TestUpdateMetricsSkipsIgnoredFilesystemReadonlyMounts(t *testing.T) {
	app := &agentApp{metrics: newAgentMetrics()}
	app.updateMetrics(&reportPayload{
		Disk: []diskInfo{
			{Device: "/dev/dm-0", MountPoint: "/", Fstype: "ext4"},
			{Device: "tmpfs", MountPoint: "/run/credentials/getty@tty1.service", Fstype: "tmpfs", ReadOnly: true},
		},
	})

	got := collectFilesystemReadonlyMetricLabels(t, app.metrics.filesystemReadonly)
	if len(got) != 1 {
		t.Fatalf("filesystem readonly metric count = %d, want 1: %#v", len(got), got)
	}
	if got[0]["mount_point"] != "/" || got[0]["device"] != "/dev/dm-0" || got[0]["fstype"] != "ext4" || got[0]["value"] != "0" {
		t.Fatalf("filesystem readonly metric = %#v, want root ext4 value 0", got[0])
	}
}

func collectFilesystemReadonlyMetricLabels(t *testing.T, metric interface {
	Collect(chan<- prometheus.Metric)
}) []map[string]string {
	t.Helper()
	ch := make(chan prometheus.Metric, 16)
	go func() {
		metric.Collect(ch)
		close(ch)
	}()

	var result []map[string]string
	for item := range ch {
		var dtoMetric dto.Metric
		if err := item.Write(&dtoMetric); err != nil {
			t.Fatalf("write metric: %v", err)
		}
		labels := map[string]string{}
		for _, label := range dtoMetric.GetLabel() {
			labels[label.GetName()] = label.GetValue()
		}
		labels["value"] = strconv.FormatFloat(dtoMetric.GetGauge().GetValue(), 'f', -1, 64)
		result = append(result, labels)
	}
	return result
}

func TestClassifyLinuxDiskDeviceType(t *testing.T) {
	tests := []struct {
		name       string
		device     string
		rotational *bool
		want       string
	}{
		{name: "hdd", device: "sda", rotational: boolPtr(true), want: "hdd"},
		{name: "ssd", device: "vda", rotational: boolPtr(false), want: "ssd"},
		{name: "nvme", device: "nvme0n1", rotational: nil, want: "nvme"},
		{name: "unknown", device: "xvdz", rotational: nil, want: "unknown"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := classifyLinuxDiskDeviceType(tt.device, tt.rotational); got != tt.want {
				t.Fatalf("classifyLinuxDiskDeviceType() = %q, want %q", got, tt.want)
			}
		})
	}
}

func TestParsePressureIOConvertsPercentToRatio(t *testing.T) {
	items := parsePressureIO([]byte("some avg10=0.23 avg60=1.50 avg300=2.00 total=123\nfull avg10=0.10 avg60=0.20 avg300=0.30 total=456\n"))
	if len(items) != 6 {
		t.Fatalf("pressure io len = %d, want 6: %#v", len(items), items)
	}
	values := map[string]float64{}
	for _, item := range items {
		values[item.Type+"/"+item.Window] = item.Ratio
	}
	if values["some/10s"] != 0.0023 || values["some/60s"] != 0.015 || values["full/300s"] != 0.003 {
		t.Fatalf("unexpected pressure ratios: %#v", values)
	}
}

func TestBuildNetworkIOInfoIncludesErrorsAndDrops(t *testing.T) {
	item := buildNetworkIOInfo(gnet.IOCountersStat{
		Name:      "eth0",
		BytesRecv: 100,
		BytesSent: 200,
		Errin:     3,
		Errout:    4,
		Dropin:    5,
		Dropout:   6,
	})
	if item.ErrorsRecv != 3 || item.ErrorsSent != 4 || item.DropRecv != 5 || item.DropSent != 6 {
		t.Fatalf("network io counters = %#v", item)
	}
}

func boolPtr(value bool) *bool {
	return &value
}

func TestBuildProcessDisplayNameForJavaCommands(t *testing.T) {
	tests := []struct {
		name        string
		processName string
		command     string
		want        string
	}{
		{
			name:        "spring application name",
			processName: "java",
			command:     "java -Xmx512m -Dspring.application.name=order-service -jar /opt/apps/bootstrap.jar",
			want:        "order-service",
		},
		{
			name:        "spring boot flag application name",
			processName: "java",
			command:     "java -jar /opt/apps/bootstrap.jar --spring.application.name=billing-api",
			want:        "billing-api",
		},
		{
			name:        "jar file",
			processName: "java",
			command:     "java -Xms256m -jar /opt/apps/payment-service-1.4.0.jar --server.port=8801",
			want:        "payment-service-1.4.0.jar",
		},
		{
			name:        "main class",
			processName: "java",
			command:     "java -cp '/opt/app/lib/*:/opt/app/classes' com.example.Worker --server.port=8891",
			want:        "com.example.Worker",
		},
		{
			name:        "windows java path",
			processName: "java.exe",
			command:     `"C:\Program Files\Java\bin\java.exe" -jar "C:\apps\settlement-service.jar"`,
			want:        "settlement-service.jar",
		},
		{
			name:        "non java process",
			processName: "mysqld",
			command:     "/usr/sbin/mysqld --daemonize",
			want:        "mysqld",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := buildProcessDisplayName(tt.processName, tt.command); got != tt.want {
				t.Fatalf("buildProcessDisplayName() = %q, want %q", got, tt.want)
			}
		})
	}
}

func TestSanitizeProcessCommandMasksSensitiveArguments(t *testing.T) {
	input := "java -Ddb.password=plain --token abc123 --access-key=secretkeyvalue password=inline -jar app.jar"
	got := sanitizeProcessCommand(input)

	for _, leaked := range []string{"plain", "abc123", "secretkeyvalue", "inline"} {
		if contains := strings.Contains(got, leaked); contains {
			t.Fatalf("sanitizeProcessCommand leaked %q in %q", leaked, got)
		}
	}
	for _, want := range []string{"-Ddb.password=******", "--token ******", "--access-key=******", "password=******"} {
		if !strings.Contains(got, want) {
			t.Fatalf("sanitizeProcessCommand() = %q, want fragment %q", got, want)
		}
	}
}

func TestBuildTopIOProcessesCalculatesRatesAndMasksCommands(t *testing.T) {
	before := map[int]processIOSample{
		101: {PID: 101, Name: "java", Command: "java -Ddb.password=plain -jar /opt/app/order.jar", ReadBytes: 1_000, WriteBytes: 2_000, ReadOps: 10, WriteOps: 20},
		202: {PID: 202, Name: "mysqld", Command: "mysqld --password secret", ReadBytes: 5_000, WriteBytes: 1_000, ReadOps: 50, WriteOps: 10},
		303: {PID: 303, Name: "gone", Command: "gone", ReadBytes: 1, WriteBytes: 1, ReadOps: 1, WriteOps: 1},
	}
	after := map[int]processIOSample{
		101: {PID: 101, Name: "java", Command: "java -Ddb.password=plain -jar /opt/app/order.jar", ReadBytes: 3_000, WriteBytes: 8_000, ReadOps: 30, WriteOps: 80},
		202: {PID: 202, Name: "mysqld", Command: "mysqld --password secret", ReadBytes: 7_000, WriteBytes: 2_000, ReadOps: 70, WriteOps: 20},
		404: {PID: 404, Name: "new", Command: "new", ReadBytes: 9_000, WriteBytes: 9_000, ReadOps: 90, WriteOps: 90},
	}

	items := buildTopIOProcesses(before, after, 2*time.Second, 10)
	if len(items) != 2 {
		t.Fatalf("top io len = %d, want 2", len(items))
	}
	if items[0].PID != 101 {
		t.Fatalf("first pid = %d, want 101: %#v", items[0].PID, items)
	}
	if items[0].ReadBytesRate != 1000 || items[0].WriteBytesRate != 3000 || items[0].ReadOpsRate != 10 || items[0].WriteOpsRate != 30 {
		t.Fatalf("unexpected rates for pid 101: %#v", items[0])
	}
	if items[0].DisplayName != "order.jar" {
		t.Fatalf("display name = %q, want order.jar", items[0].DisplayName)
	}
	if strings.Contains(items[0].Command, "plain") {
		t.Fatalf("top io command leaked secret: %q", items[0].Command)
	}
	if items[1].PID != 202 {
		t.Fatalf("second pid = %d, want 202: %#v", items[1].PID, items)
	}
}

func TestParseLinuxProcessIOStatsReadsCounters(t *testing.T) {
	stats, ok := parseLinuxProcessIOStats([]byte("rchar: 10\nwchar: 20\nsyscr: 30\nsyscw: 40\nread_bytes: 1024\nwrite_bytes: 2048\ncancelled_write_bytes: 0\n"))
	if !ok {
		t.Fatal("expected io stats to parse")
	}
	if stats.ReadBytes != 1024 || stats.WriteBytes != 2048 || stats.ReadOps != 30 || stats.WriteOps != 40 {
		t.Fatalf("unexpected parsed stats: %#v", stats)
	}
}

func TestMergeTopIOProcessesAddsIOOnlyProcessesAndSortsByResource(t *testing.T) {
	processes := []processInfo{
		{PID: 101, Name: "java", DisplayName: "api.jar", Command: "java -jar api.jar", CPUPercent: 90, MemoryPercent: 10},
		{PID: 202, Name: "nginx", Command: "nginx", CPUPercent: 10, MemoryPercent: 1},
	}
	topIO := []topIOProcessInfo{
		{PID: 202, Name: "nginx", DisplayName: "nginx", Command: "nginx", ReadBytesRate: 2048, WriteBytesRate: 1024, ReadOpsRate: 4, WriteOpsRate: 2},
		{PID: 303, Name: "mysql", DisplayName: "mysql", Command: "mysqld", ReadBytesRate: 8192, WriteBytesRate: 4096, ReadOpsRate: 16, WriteOpsRate: 8},
	}

	merged := mergeTopIOProcesses(processes, topIO, 20)
	if len(merged) != 3 {
		t.Fatalf("merged len = %d, want 3: %#v", len(merged), merged)
	}
	if merged[0].PID != 101 {
		t.Fatalf("highest cpu process should stay first, got pid %d", merged[0].PID)
	}
	var nginx processInfo
	var mysql processInfo
	for _, item := range merged {
		switch item.PID {
		case 202:
			nginx = item
		case 303:
			mysql = item
		}
	}
	if nginx.ReadBytesRate != 2048 || nginx.WriteOpsRate != 2 {
		t.Fatalf("existing process did not receive io fields: %#v", nginx)
	}
	if mysql.PID != 303 || mysql.ReadBytesRate != 8192 || mysql.CPUPercent != 0 {
		t.Fatalf("io-only process not appended correctly: %#v", mysql)
	}
}

func TestApplyProcessWatchRestartStateDetectsPidAndStartTimeChanges(t *testing.T) {
	state := map[string]watchRuntimeState{}
	first := watchResult{WatchID: "api", Type: "process", Count: 1, Matched: true, PID: 100, ProcessStartedAt: "2026-06-23 10:00:00"}
	applyProcessWatchRestartState(state, &first, time.Date(2026, 6, 23, 10, 1, 0, 0, time.UTC))
	if first.Restarted || first.RestartCount != 0 {
		t.Fatalf("first sample should not be restart: %#v", first)
	}

	second := watchResult{WatchID: "api", Type: "process", Count: 1, Matched: true, PID: 101, ProcessStartedAt: "2026-06-23 10:02:00"}
	applyProcessWatchRestartState(state, &second, time.Date(2026, 6, 23, 10, 3, 0, 0, time.UTC))
	if !second.Restarted || second.RestartCount != 1 || second.LastRestartAt == "" {
		t.Fatalf("second sample should record restart: %#v", second)
	}
}

func TestHTTPWatchTargetValidationBlocksMetadataAndLinkLocal(t *testing.T) {
	for _, rawURL := range []string{
		"http://169.254.169.254/latest/meta-data",
		"http://[fe80::1]/health",
		"ftp://example.com/health",
	} {
		if err := validateHTTPWatchURL(rawURL); err == nil {
			t.Fatalf("expected %s to be rejected", rawURL)
		}
	}
	if err := validateHTTPWatchURL("https://10.42.0.8:8443/actuator/health"); err != nil {
		t.Fatalf("private service target should be allowed: %v", err)
	}
}

func TestHTTPWatchTargetValidationBlocksHostnamesResolvingToLinkLocal(t *testing.T) {
	originalLookup := httpWatchLookupIP
	httpWatchLookupIP = func(host string) ([]net.IP, error) {
		if host != "metadata.internal" {
			t.Fatalf("unexpected hostname lookup: %s", host)
		}
		return []net.IP{net.ParseIP("169.254.169.254")}, nil
	}
	defer func() {
		httpWatchLookupIP = originalLookup
	}()

	if err := validateHTTPWatchURL("http://metadata.internal/latest/meta-data"); err == nil {
		t.Fatal("hostname resolving to link-local metadata address should be rejected")
	}
}

func TestEvaluateHTTPWatchResponseChecksStatusAndBody(t *testing.T) {
	watch := agentWatchConfig{ExpectedStatus: 204, BodyRegex: "UP"}
	result := evaluateHTTPWatchResponse(watch, http.StatusNoContent, []byte(`{"status":"UP"}`), 25*time.Millisecond, nil)
	if !result.Matched || result.Value != 1 || !result.Healthy || result.StatusCode != 204 || result.LatencyMs != 25 {
		t.Fatalf("expected healthy http result: %#v", result)
	}

	result = evaluateHTTPWatchResponse(watch, http.StatusOK, []byte(`{"status":"DOWN"}`), 30*time.Millisecond, nil)
	if result.Matched || result.Value != 0 || result.Healthy {
		t.Fatalf("expected unhealthy http result: %#v", result)
	}
}

func TestParseSmartctlAndNVMeHealthJSON(t *testing.T) {
	smart, ok := parseSmartctlHealthJSON("sda", []byte(`{"smart_status":{"passed":true},"temperature":{"current":38},"nvme_smart_health_information_log":{"media_errors":2,"critical_warning":0}}`))
	if !ok || smart.Device != "sda" || !smart.Healthy || smart.TemperatureCelsius != 38 || smart.MediaErrors != 2 || smart.CriticalWarning != 0 {
		t.Fatalf("unexpected smartctl health: %#v ok=%v", smart, ok)
	}
	nvme, ok := parseNVMeHealthJSON("nvme0n1", []byte(`{"critical_warning":1,"temperature":310,"media_errors":"7"}`))
	if !ok || nvme.Device != "nvme0n1" || nvme.Healthy || nvme.TemperatureCelsius != 37 || nvme.MediaErrors != 7 || nvme.CriticalWarning != 1 {
		t.Fatalf("unexpected nvme health: %#v ok=%v", nvme, ok)
	}
}

func TestParseJVMHTTPMetricsFromJMXExporterAndJolokia(t *testing.T) {
	jmx, ok := parseJVMHTTPMetrics([]byte(`jvm_memory_used_bytes{area="heap"} 512
jvm_memory_max_bytes{area="heap"} 1024
jvm_threads_current 42
jvm_gc_collection_seconds_count{gc="G1 Young Generation"} 7
jvm_gc_collection_seconds_sum{gc="G1 Young Generation"} 1.5
`))
	if !ok || jmx.HeapUsage != 50 || jmx.ThreadCount != 42 || jmx.GCCollectionCount != 7 || jmx.GCCollectionTimeSeconds != 1.5 {
		t.Fatalf("unexpected jmx exporter metrics: %#v ok=%v", jmx, ok)
	}

	jolokia, ok := parseJVMHTTPMetrics([]byte(`{"value":{"HeapMemoryUsage":{"used":256,"max":1024},"NonHeapMemoryUsage":{"used":100,"max":200},"ThreadCount":12,"CollectionCount":3,"CollectionTime":150}}`))
	if !ok || jolokia.HeapUsage != 25 || jolokia.NonHeapUsage != 50 || jolokia.ThreadCount != 12 || jolokia.GCCollectionCount != 3 || jolokia.GCCollectionTimeSeconds != 0.15 {
		t.Fatalf("unexpected jolokia metrics: %#v ok=%v", jolokia, ok)
	}
}

func TestParseSpringActuatorMetricValue(t *testing.T) {
	value, ok := parseSpringActuatorMetricValue([]byte(`{"name":"jvm.threads.live","measurements":[{"statistic":"VALUE","value":42}]}`), "VALUE")
	if !ok || value != 42 {
		t.Fatalf("actuator value = %.2f ok=%v, want 42 true", value, ok)
	}
}

func TestParseJVMHTTPClassMetricsFromPrometheusText(t *testing.T) {
	metrics, ok := parseJVMHTTPMetrics([]byte(`jvm_classes_loaded 1234
jvm_classes_unloaded_total 56
`))
	if !ok || metrics.ClassesLoaded != 1234 || metrics.ClassesUnloadedTotal != 56 {
		t.Fatalf("unexpected prometheus class metrics: %#v ok=%v", metrics, ok)
	}
}

func TestParseJVMHTTPClassMetricsFromJolokia(t *testing.T) {
	metrics, ok := parseJVMHTTPMetrics([]byte(`{"value":{"LoadedClassCount":1234,"UnloadedClassCount":56}}`))
	if !ok || metrics.ClassesLoaded != 1234 || metrics.ClassesUnloadedTotal != 56 {
		t.Fatalf("unexpected jolokia class metrics: %#v ok=%v", metrics, ok)
	}
}

func TestCollectSpringActuatorJVMMetrics(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch r.URL.Path {
		case "/actuator/metrics":
			_, _ = w.Write([]byte(`{"names":["jvm.memory.used","jvm.memory.max","jvm.threads.live","jvm.gc.pause"]}`))
		case "/actuator/metrics/jvm.memory.used":
			if r.URL.Query().Get("tag") == "area:heap" {
				_, _ = w.Write([]byte(`{"measurements":[{"statistic":"VALUE","value":512}]}`))
				return
			}
			_, _ = w.Write([]byte(`{"measurements":[{"statistic":"VALUE","value":100}]}`))
		case "/actuator/metrics/jvm.memory.max":
			if r.URL.Query().Get("tag") == "area:heap" {
				_, _ = w.Write([]byte(`{"measurements":[{"statistic":"VALUE","value":1024}]}`))
				return
			}
			_, _ = w.Write([]byte(`{"measurements":[{"statistic":"VALUE","value":200}]}`))
		case "/actuator/metrics/jvm.threads.live":
			_, _ = w.Write([]byte(`{"measurements":[{"statistic":"VALUE","value":42}]}`))
		case "/actuator/metrics/jvm.gc.pause":
			_, _ = w.Write([]byte(`{"measurements":[{"statistic":"COUNT","value":7},{"statistic":"TOTAL_TIME","value":1.5}]}`))
		case "/actuator/metrics/jvm.classes.loaded", "/actuator/metrics/jvm.classes.unloaded":
			_, _ = w.Write([]byte(`{"measurements":[{"statistic":"VALUE","value":0}]}`))
		default:
			http.NotFound(w, r)
		}
	}))
	defer server.Close()

	parsed, err := url.Parse(server.URL)
	if err != nil {
		t.Fatalf("parse server URL: %v", err)
	}
	_, portText, err := net.SplitHostPort(parsed.Host)
	if err != nil {
		t.Fatalf("split server host: %v", err)
	}
	port, err := strconv.Atoi(portText)
	if err != nil {
		t.Fatalf("parse server port: %v", err)
	}
	result := collectJVMHTTPWatchResult(context.Background(), agentWatchConfig{
		WatchID:        "spring",
		Type:           "jvm_http",
		Scheme:         "http",
		Address:        "127.0.0.1",
		Port:           port,
		Path:           "/actuator/metrics",
		Method:         http.MethodGet,
		ExpectedStatus: http.StatusOK,
		TimeoutSeconds: 3,
	}, server.Client())

	if !result.Healthy || result.HeapUsage != 50 || result.NonHeapUsage != 50 || result.ThreadCount != 42 || result.GCCollectionCount != 7 || result.GCCollectionTimeSeconds != 1.5 {
		t.Fatalf("unexpected actuator JVM result: %#v", result)
	}
}

func TestApplyAgentReportResponseUpdatesRuntimeWatches(t *testing.T) {
	cfg := &agentConfig{
		Watches: []agentWatchConfig{{WatchID: "old", Type: "process", NameRegex: "nginx"}},
	}
	body := []byte(`{"code":0,"message":"success","data":{"watches":[{"watchId":"api","type":"http","scheme":"http","address":"127.0.0.1","port":8080,"path":"/health","method":"GET","expectedStatus":200,"timeoutSeconds":3}]}}`)

	if err := applyAgentReportResponse(cfg, body); err != nil {
		t.Fatalf("applyAgentReportResponse() error = %v", err)
	}
	if len(cfg.Watches) != 1 {
		t.Fatalf("watch len = %d, want 1: %#v", len(cfg.Watches), cfg.Watches)
	}
	watch := cfg.Watches[0]
	if watch.WatchID != "api" || watch.Type != "http" || watch.Port != 8080 || watch.Path != "/health" {
		t.Fatalf("unexpected watch after response: %#v", watch)
	}
}

func TestApplyAgentReportResponseClearsWatchesWhenBackendReturnsEmptyList(t *testing.T) {
	cfg := &agentConfig{
		Watches: []agentWatchConfig{{WatchID: "old", Type: "process", NameRegex: "nginx"}},
	}
	body := []byte(`{"code":0,"message":"success","data":{"watches":[]}}`)

	if err := applyAgentReportResponse(cfg, body); err != nil {
		t.Fatalf("applyAgentReportResponse() error = %v", err)
	}
	if len(cfg.Watches) != 0 {
		t.Fatalf("watch len = %d, want 0: %#v", len(cfg.Watches), cfg.Watches)
	}
}

func TestApplyAgentReportResponseKeepsWatchesForLegacyEmptyData(t *testing.T) {
	cfg := &agentConfig{
		Watches: []agentWatchConfig{{WatchID: "old", Type: "process", NameRegex: "nginx"}},
	}

	if err := applyAgentReportResponse(cfg, []byte(`{"code":0,"message":"success"}`)); err != nil {
		t.Fatalf("applyAgentReportResponse() error = %v", err)
	}
	if len(cfg.Watches) != 1 || cfg.Watches[0].WatchID != "old" {
		t.Fatalf("legacy response should keep existing watches: %#v", cfg.Watches)
	}
}
