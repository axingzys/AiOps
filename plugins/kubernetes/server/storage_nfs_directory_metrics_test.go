package server

import (
	"encoding/json"
	"strings"
	"testing"
	"time"

	"github.com/ydcloud-dy/opshub/plugins/kubernetes/service"
)

func directoryMetricData(server, path string, used any, timestamp int64, status int) prometheusInstantVectorData {
	samples := []map[string]any{}
	for suffix, value := range map[string]any{"used_bytes": used, "last_success_timestamp_seconds": timestamp, "scan_status": status} {
		encoded, _ := json.Marshal(value)
		samples = append(samples, map[string]any{"metric": map[string]string{"__name__": "opshub_nfs_directory_" + suffix, "nfs_server": server, "nfs_path": path, "instance": "exporter"}, "value": []any{timestamp, string(encoded)}})
	}
	b, _ := json.Marshal(map[string]any{"result": samples})
	var data prometheusInstantVectorData
	_ = json.Unmarshal(b, &data)
	return data
}

func TestStorageDirectoryHistoryExcludesStaleAndPreBindingSamples(t *testing.T) {
	created := time.Unix(1000, 0)
	query := storageNFSDirectoryHistoryQuery(service.StorageNFSDirectoryTarget{Server: "nfs", Path: "/export/a", CreatedAt: time.Unix(2000, 0).UTC().Format(time.RFC3339)}, created)
	scoped, err := scopePrometheusQuery(prometheusServiceCandidate{Scope: "shared", ClusterLabel: "cluster", ClusterValue: "prod"}, query)
	if err != nil {
		t.Fatal(err)
	}
	for _, match := range []string{"scan_status", "<= 2100", ">= 2000", `cluster="prod"`} {
		if !strings.Contains(scoped, match) {
			t.Fatalf("missing history guard %q: %s", match, scoped)
		}
	}
	points, summary := storageUsageHistoryPoints(map[int64]float64{1: 10, 2: 0, 3: 8}, nil)
	if len(points) != 3 || summary.LatestUsedBytes == nil || *summary.LatestUsedBytes != 8 || summary.PeakUsedBytes == nil || *summary.PeakUsedBytes != 10 || summary.PeakUsagePercent != nil {
		t.Fatalf("byte history must retain zero, latest and peak without a fake quota: %+v", summary)
	}
}

func TestStorageNFSDirectoryUsageIdentityFreshnessAndFailure(t *testing.T) {
	now := time.Now().Truncate(time.Second)
	target := storagePVCMetricTarget{UID: "pvc-current", Namespace: "prod", Name: "data", CreatedAt: now.Add(-time.Hour).Format(time.RFC3339), NFS: &service.StorageNFSDirectoryTarget{Server: "nfs", Path: "/export/current", PVUID: "pv-current"}}
	for _, tc := range []struct {
		name               string
		age                time.Duration
		status             int
		wantStatus, reason string
	}{
		{"fresh", time.Minute, 0, "collected", ""},
		{"old", 40 * time.Minute, 0, "stale", "directory_usage_stale"},
		{"failed", time.Minute, 2, "stale", "directory_scan_denied"},
		{"timeout", time.Minute, 1, "stale", "directory_scan_timeout"},
		{"budget", time.Minute, 6, "stale", "directory_scan_budget"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			usage := storageNFSDirectoryUsage(directoryMetricData("nfs", "/export/current", 0, now.Add(-tc.age).Unix(), tc.status), []storagePVCMetricTarget{target}, now)["prod/data"]
			if usage.Status != tc.wantStatus || usage.Reason != tc.reason || usage.UsedBytes == nil || *usage.UsedBytes != 0 || usage.UsagePercent != nil || usage.CapacityBytes != nil || usage.SharedBackend || usage.CapacityBasis != "request" {
				t.Fatalf("invalid directory semantics: %+v", usage)
			}
		})
	}
	for _, stamp := range []int64{now.Add(-2 * time.Hour).Unix(), now.Add(time.Hour).Unix()} {
		usage := storageNFSDirectoryUsage(directoryMetricData("nfs", "/export/current", 100, stamp, 0), []storagePVCMetricTarget{target}, now)["prod/data"]
		if usage.UsedBytes != nil || usage.Reason != "directory_identity_changed" {
			t.Fatalf("invalid lifetime must not reuse old sample: %+v", usage)
		}
	}
	for _, data := range []prometheusInstantVectorData{directoryMetricData("another-server", "/export/current", 10, now.Unix(), 0), directoryMetricData("nfs", "/export/other", 10, now.Unix(), 0)} {
		if len(storageNFSDirectoryUsage(data, []storagePVCMetricTarget{target}, now)) != 0 {
			t.Fatal("must use the exact visible PV server and path")
		}
	}
	data := directoryMetricData("nfs", "/export/current", -1, now.Unix(), 0)
	if usage := storageNFSDirectoryUsage(data, []storagePVCMetricTarget{target}, now)["prod/data"]; usage.UsedBytes != nil || usage.Status == "collected" {
		t.Fatalf("negative measurement accepted: %+v", usage)
	}
}

func TestStorageDirectoryCacheSeparatesPVIdentityAndPath(t *testing.T) {
	target := storagePVCMetricTarget{UID: "claim", NFS: &service.StorageNFSDirectoryTarget{Server: "nfs", Path: "/a", PVUID: "one"}}
	before := storagePVCUsageCacheKey(1, 1, prometheusServiceCandidate{}, []storagePVCMetricTarget{target})
	target.NFS.PVUID = "two"
	if before == storagePVCUsageCacheKey(1, 1, prometheusServiceCandidate{}, []storagePVCMetricTarget{target}) {
		t.Fatal("PV replacement must invalidate cached directory measurement")
	}
}
