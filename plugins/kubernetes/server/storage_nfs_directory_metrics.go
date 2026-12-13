package server

import (
	"context"
	"fmt"
	"math"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/ydcloud-dy/opshub/plugins/kubernetes/service"
	"k8s.io/client-go/kubernetes"
)

const storageDirectoryMetricSource = "prometheus:opshub_nfs_directory"
const storageDirectoryMaxAge = 35 * time.Minute

func storageNFSDirectoryHistoryQuery(target service.StorageNFSDirectoryTarget, pvcCreated time.Time) string {
	birth := pvcCreated.Unix()
	if pvCreated, err := time.Parse(time.RFC3339, target.CreatedAt); err == nil && pvCreated.Unix() > birth {
		birth = pvCreated.Unix()
	}
	filter := fmt.Sprintf(`nfs_server="%s",nfs_path="%s"`, escapePrometheusLabelValue(target.Server), escapePrometheusLabelValue(target.Path))
	return fmt.Sprintf(`max(opshub_nfs_directory_used_bytes{%[1]s} and on(nfs_server,nfs_path,job,instance) (opshub_nfs_directory_scan_status{%[1]s} == 0) and on(nfs_server,nfs_path,job,instance) ((time() - opshub_nfs_directory_last_success_timestamp_seconds{%[1]s}) <= %[2]d) and on(nfs_server,nfs_path,job,instance) (opshub_nfs_directory_last_success_timestamp_seconds{%[1]s} >= %[3]d) and on(nfs_server,nfs_path,job,instance) (opshub_nfs_directory_last_success_timestamp_seconds{%[1]s} <= time()))`, filter, int(storageDirectoryMaxAge.Seconds()), birth)
}

func queryStorageNFSDirectoryUsage(ctx context.Context, k *kubernetes.Clientset, candidate prometheusServiceCandidate, targets []storagePVCMetricTarget) (map[string]service.StorageRuntimeUsage, error) {
	servers := map[string]bool{}
	for _, target := range targets {
		if target.NFS != nil && target.NFS.Server != "" && target.NFS.PVUID != "" {
			servers[target.NFS.Server] = true
		}
	}
	if len(servers) == 0 {
		return nil, nil
	}
	parts := make([]string, 0, len(servers))
	for server := range servers {
		parts = append(parts, regexp.QuoteMeta(server))
	}
	sort.Strings(parts)
	query := fmt.Sprintf(`{__name__=~"opshub_nfs_directory_(used_bytes|last_success_timestamp_seconds|scan_status)",nfs_server=~"%s"}`, escapePrometheusLabelValue(strings.Join(parts, "|")))
	var data prometheusInstantVectorData
	if err := prometheusProxyAPI(ctx, k, candidate, "/api/v1/query", map[string]string{"query": query}, &data); err != nil {
		return nil, err
	}
	return storageNFSDirectoryUsage(data, targets, time.Now()), nil
}

type storageDirectoryObservation struct {
	server, path            string
	used, timestamp, status *int64
}

func storageNFSDirectoryUsage(data prometheusInstantVectorData, targets []storagePVCMetricTarget, now time.Time) map[string]service.StorageRuntimeUsage {
	observations := map[string]*storageDirectoryObservation{}
	for _, sample := range data.Result {
		server, path := sample.Metric["nfs_server"], sample.Metric["nfs_path"]
		if server == "" || !strings.HasPrefix(path, "/") || len(sample.Value) != 2 {
			continue
		}
		raw, ok := sample.Value[1].(string)
		if !ok {
			continue
		}
		number, err := strconv.ParseFloat(raw, 64)
		if err != nil || math.IsNaN(number) || math.IsInf(number, 0) || number < 0 || number >= float64(math.MaxInt64) {
			continue
		}
		value := int64(number)
		// Keep used bytes, collection time and status from the same exporter.
		key := strings.Join([]string{server, path, sample.Metric["job"], sample.Metric["instance"]}, "\x00")
		o := observations[key]
		if o == nil {
			o = &storageDirectoryObservation{server: server, path: path}
			observations[key] = o
		}
		switch sample.Metric["__name__"] {
		case "opshub_nfs_directory_used_bytes":
			o.used = &value
		case "opshub_nfs_directory_last_success_timestamp_seconds":
			o.timestamp = &value
		case "opshub_nfs_directory_scan_status":
			o.status = &value
		}
	}
	byPath := map[string]*storageDirectoryObservation{}
	for _, o := range observations {
		if o.status == nil {
			continue
		}
		key := o.server + "\x00" + o.path
		previous := byPath[key]
		if previous == nil || o.timestamp != nil && (previous.timestamp == nil || *o.timestamp > *previous.timestamp) {
			byPath[key] = o
		}
	}
	result := map[string]service.StorageRuntimeUsage{}
	for _, target := range targets {
		if target.NFS == nil || target.UID == "" || target.NFS.PVUID == "" {
			continue
		}
		o := byPath[target.NFS.Server+"\x00"+target.NFS.Path]
		if o == nil {
			continue
		}
		u := service.StorageRuntimeUsage{Scope: "pvc", Measurement: "directory_allocated_bytes", CapacityBasis: "request", Source: storageDirectoryMetricSource, Status: "not_collected", Reason: "directory_usage_not_collected"}
		if o.timestamp != nil && *o.timestamp > 0 {
			collected := time.Unix(*o.timestamp, 0)
			identityValid := !collected.After(now.Add(time.Minute))
			for _, createdAt := range []string{target.CreatedAt, target.NFS.CreatedAt} {
				if created, err := time.Parse(time.RFC3339, createdAt); err == nil && collected.Before(created) {
					identityValid = false
				}
			}
			if identityValid {
				u.UsedBytes, u.CollectedAt = o.used, collected.UTC().Format(time.RFC3339)
				if o.used != nil {
					u.Status, u.Reason = "collected", ""
					if now.Sub(collected) > storageDirectoryMaxAge {
						u.Status, u.Reason = "stale", "directory_usage_stale"
					}
				}
			} else {
				u.Reason = "directory_identity_changed"
			}
		}
		if *o.status != 0 {
			u.Status, u.Reason = "error", "directory_scan_error"
			if u.UsedBytes != nil {
				u.Status = "stale"
			}
			switch *o.status {
			case 1:
				u.Reason = "directory_scan_timeout"
			case 2:
				u.Reason = "directory_scan_denied"
			case 3, 4:
				u.Reason, u.UsedBytes, u.CollectedAt = "directory_identity_changed", nil, ""
				u.Status = "not_collected"
			case 6:
				u.Reason = "directory_scan_budget"
			}
		}
		result[storagePVCMetricKey(target.Namespace, target.Name)] = u
	}
	return result
}
