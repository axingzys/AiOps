package server

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"math"
	"net/http"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/gin-gonic/gin"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/client-go/kubernetes"

	"github.com/ydcloud-dy/opshub/plugins/kubernetes/service"
)

const storageUsageMetricSource = "prometheus:kubelet_volume_stats"
const storageUsagePrometheusTimeout = 2 * time.Second
const storageUsageCacheTTL = 15 * time.Second

var storagePVCUsageCache sync.Map

type storagePVCUsageCacheEntry struct {
	Usage     map[string]service.StorageRuntimeUsage
	Status    storageMetricsStatus
	ExpiresAt time.Time
}

type storagePVCMetricTarget struct {
	NFS           *service.StorageNFSDirectoryTarget
	Scope         string
	SharedBackend bool
	UID           string
	CreatedAt     string
	Namespace     string
	Name          string
	Phase         string
	VolumeMode    string
	CapacityBytes *int64
}

type storagePVCMetricValues struct {
	Used      *int64
	Available *int64
	Capacity  *int64
}

type storageUsageHistoryPoint struct {
	Time          string   `json:"time"`
	UsedBytes     *int64   `json:"usedBytes,omitempty"`
	CapacityBytes *int64   `json:"capacityBytes,omitempty"`
	UsagePercent  *float64 `json:"usagePercent,omitempty"`
}

type storageUsageHistorySummary struct {
	LatestUsedBytes     *int64   `json:"latestUsedBytes,omitempty"`
	LatestCapacityBytes *int64   `json:"latestCapacityBytes,omitempty"`
	LatestUsagePercent  *float64 `json:"latestUsagePercent,omitempty"`
	PeakUsedBytes       *int64   `json:"peakUsedBytes,omitempty"`
	PeakUsagePercent    *float64 `json:"peakUsagePercent,omitempty"`
	PeakTime            string   `json:"peakTime,omitempty"`
	PointCount          int      `json:"pointCount"`
}

type storageUsageHistoryResponse struct {
	Measurement  string                     `json:"measurement,omitempty"`
	MetricScope  string                     `json:"metricScope,omitempty"`
	ScopeNote    string                     `json:"scopeNote,omitempty"`
	UID          string                     `json:"uid,omitempty"`
	IdentityMode string                     `json:"identityMode,omitempty"`
	Supported    bool                       `json:"supported"`
	Status       string                     `json:"status"`
	Reason       string                     `json:"reason,omitempty"`
	Namespace    string                     `json:"namespace"`
	PVCName      string                     `json:"pvcName"`
	Range        string                     `json:"range"`
	StepSeconds  int                        `json:"stepSeconds"`
	Start        string                     `json:"start,omitempty"`
	End          string                     `json:"end,omitempty"`
	Source       map[string]string          `json:"source,omitempty"`
	Summary      storageUsageHistorySummary `json:"summary"`
	Points       []storageUsageHistoryPoint `json:"points"`
}

func (h *StorageOverviewHandler) GetVolumeUsageHistory(c *gin.Context) {
	clusterID, _, clientset, ok := h.clientsetForRequest(c)
	if !ok {
		return
	}
	namespace := strings.TrimSpace(c.Param("namespace"))
	pvcName := strings.TrimSpace(c.Param("pvcName"))
	if namespace == "" || pvcName == "" {
		c.JSON(http.StatusBadRequest, gin.H{"code": 400, "message": "命名空间和 PVC 名称不能为空"})
		return
	}
	rangeSpec, ok := validateMonitorRange(c)
	if !ok {
		return
	}

	pvc, err := clientset.CoreV1().PersistentVolumeClaims(namespace).Get(c.Request.Context(), pvcName, metav1.GetOptions{})
	if err != nil {
		HandleK8sError(c, err, "PVC")
		return
	}
	if uid := c.Query("uid"); uid != "" && uid != string(pvc.UID) {
		c.JSON(409, gin.H{"code": 409, "reasonCode": "RESOURCE_REPLACED", "message": "原 PVC 已不存在或已重建"})
		return
	}
	volumeMode := "Filesystem"
	if pvc.Spec.VolumeMode != nil {
		volumeMode = string(*pvc.Spec.VolumeMode)
	}
	if strings.EqualFold(volumeMode, "Block") {
		storageHistoryJSON(c, storageUsageHistoryResponse{
			UID: string(pvc.UID), IdentityMode: "name_time_bounded",
			Supported:   false,
			Status:      "not_supported",
			Reason:      "block_volume",
			Namespace:   namespace,
			PVCName:     pvcName,
			Range:       rangeSpec.Key,
			StepSeconds: rangeSpec.StepSeconds,
		})
		return
	}

	addonHandler := NewAddonHandler(h.clusterService, h.db)
	binding, candidate, bound, err := addonHandler.loadBoundPrometheusCandidate(c.Request.Context(), clusterID)
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"code": 500, "message": "读取 Prometheus 绑定配置失败: " + err.Error()})
		return
	}
	if !bound {
		storageHistoryJSON(c, storageUsageHistoryResponse{
			UID: string(pvc.UID), IdentityMode: "name_time_bounded",
			Supported:   false,
			Status:      "not_collected",
			Reason:      "prometheus_not_configured",
			Namespace:   namespace,
			PVCName:     pvcName,
			Range:       rangeSpec.Key,
			StepSeconds: rangeSpec.StepSeconds,
		})
		return
	}

	ctx, cancel := context.WithTimeout(c.Request.Context(), 12*time.Second)
	defer cancel()
	start, end := monitorQueryWindow(rangeSpec)
	if c.Query("from") != "" || c.Query("to") != "" {
		var e1, e2 error
		start, e1 = time.Parse(time.RFC3339, c.Query("from"))
		end, e2 = time.Parse(time.RFC3339, c.Query("to"))
		if e1 != nil || e2 != nil || !end.After(start) || end.Sub(start) > 24*time.Hour {
			c.JSON(400, gin.H{"code": 400, "message": "故障窗口须为 24 小时以内的有效范围"})
			return
		}
	}
	if !pvc.CreationTimestamp.IsZero() && start.Before(pvc.CreationTimestamp.Time) {
		start = pvc.CreationTimestamp.Time
	}
	if !start.Before(end) {
		storageHistoryJSON(c, storageUsageHistoryResponse{UID: string(pvc.UID), IdentityMode: "name_time_bounded", Status: "not_collected", Reason: "lifetime_outside_window", Points: []storageUsageHistoryPoint{}})
		return
	}
	filter := fmt.Sprintf(`namespace="%s",persistentvolumeclaim="%s"`, escapePrometheusLabelValue(namespace), escapePrometheusLabelValue(pvcName))
	var directory *service.StorageNFSDirectoryTarget
	if pvc.Spec.VolumeName != "" {
		pv, pvErr := clientset.CoreV1().PersistentVolumes().Get(ctx, pvc.Spec.VolumeName, metav1.GetOptions{})
		if pvErr == nil && pv.Spec.NFS != nil && pv.Spec.ClaimRef != nil && pv.Spec.ClaimRef.UID == pvc.UID && pv.Spec.ClaimRef.Namespace == pvc.Namespace && pv.Spec.ClaimRef.Name == pvc.Name && pv.UID != "" {
			directory = &service.StorageNFSDirectoryTarget{Server: pv.Spec.NFS.Server, Path: pv.Spec.NFS.Path, PVUID: string(pv.UID), CreatedAt: pv.CreationTimestamp.UTC().Format(time.RFC3339)}
			if start.Before(pv.CreationTimestamp.Time) {
				start = pv.CreationTimestamp.Time
			}
		}
	}
	usedQuery := fmt.Sprintf(`max by (namespace, persistentvolumeclaim) (kubelet_volume_stats_used_bytes{%s})`, filter)
	if directory != nil {
		usedQuery = storageNFSDirectoryHistoryQuery(*directory, pvc.CreationTimestamp.Time)
	}
	usedValues, err := prometheusRangeQuery(ctx, clientset, candidate, usedQuery, start, end, rangeSpec.StepSeconds)
	if err != nil {
		writePrometheusQueryError(c, err)
		return
	}
	capacityValues := map[int64]float64{}
	if directory == nil {
		capacityValues, err = queryRangeTemplate(ctx, clientset, candidate, start, end, rangeSpec.StepSeconds, `max by (namespace, persistentvolumeclaim) (kubelet_volume_stats_capacity_bytes{%s})`, filter)
		if err != nil {
			writePrometheusQueryError(c, err)
			return
		}
	}
	fresh, checkErr := clientset.CoreV1().PersistentVolumeClaims(namespace).Get(c.Request.Context(), pvcName, metav1.GetOptions{})
	if checkErr != nil {
		HandleK8sError(c, checkErr, "PVC")
		return
	}
	if fresh.UID != pvc.UID {
		c.JSON(409, gin.H{"code": 409, "reasonCode": "RESOURCE_REPLACED", "message": "PVC 已重建"})
		return
	}
	if directory != nil {
		pv, e := clientset.CoreV1().PersistentVolumes().Get(ctx, fresh.Spec.VolumeName, metav1.GetOptions{})
		if e != nil {
			HandleK8sError(c, e, "PV")
			return
		}
		if string(pv.UID) != directory.PVUID || pv.Spec.NFS == nil || pv.Spec.NFS.Server != directory.Server || pv.Spec.NFS.Path != directory.Path || pv.Spec.ClaimRef == nil || pv.Spec.ClaimRef.UID != fresh.UID {
			c.JSON(409, gin.H{"code": 409, "reasonCode": "RESOURCE_REPLACED", "message": "卷绑定或目录已变化，请刷新"})
			return
		}
	}
	points, summary := storageUsageHistoryPoints(usedValues, capacityValues)
	status := "collected"
	reason := ""
	if len(points) == 0 {
		status = "not_collected"
		reason = "usage_metrics_missing"
	}
	response := storageUsageHistoryResponse{
		UID: string(pvc.UID), IdentityMode: "name_time_bounded",
		Supported:   true,
		Status:      status,
		Reason:      reason,
		Namespace:   namespace,
		PVCName:     pvcName,
		Range:       rangeSpec.Key,
		StepSeconds: rangeSpec.StepSeconds,
		Start:       start.Format(time.RFC3339),
		End:         end.Format(time.RFC3339),
		Source: map[string]string{
			"mode":       "prometheus",
			"accessMode": binding.AccessMode,
			"prometheus": binding.LogicalURL,
		},
		Summary: summary,
		Points:  points,
	}
	if directory != nil {
		response.Measurement, response.MetricScope, response.IdentityMode = "directory_allocated_bytes", "pvc", "pv_path_lifetime_bounded"
		response.ScopeNote = "统计当前 PVC 对应 NFS 目录占用，每 15 分钟采集；不代表配额，采集启用前的历史无法补齐"
		response.Source["metric"] = storageDirectoryMetricSource
	}
	storageHistoryJSON(c, response)
}

func (h *StorageOverviewHandler) enrichOverviewWithPrometheusUsage(ctx context.Context, clusterID uint, userID uint, clientset *kubernetes.Clientset, data *service.StorageOverviewResponse, query service.StorageOverviewQuery) {
	if data == nil || h.db == nil {
		return
	}
	targets := make([]storagePVCMetricTarget, 0, len(data.Preview.PersistentVolumeClaims.Items))
	for _, item := range data.Preview.PersistentVolumeClaims.Items {
		targets = append(targets, storagePVCMetricTarget{
			UID: item.UID, CreatedAt: item.CreationTimestamp, Namespace: item.Namespace,
			Name:          firstNonEmpty(item.PVCName, item.Name),
			Phase:         item.Phase,
			VolumeMode:    item.VolumeMode,
			CapacityBytes: item.CapacityBytes,
		})
	}
	usageByKey, metricsStatus := h.collectPVCVolumeStats(ctx, clusterID, userID, clientset, targets)
	data.DataSources.Prometheus = metricsStatus.prometheus
	data.DataSources.Metrics = metricsStatus.metrics
	if metricsStatus.err != nil {
		return
	}
	for i := range data.Preview.PersistentVolumeClaims.Items {
		applyStorageUsageToItem(&data.Preview.PersistentVolumeClaims.Items[i], usageByKey, query, metricsStatus.prometheus == "ok")
	}
	for gi := range data.Groups {
		for vi := range data.Groups[gi].Volumes {
			applyStorageUsageToItem(&data.Groups[gi].Volumes[vi], usageByKey, query, metricsStatus.prometheus == "ok")
		}
	}
	for gi := range data.StorageClasses {
		for vi := range data.StorageClasses[gi].Volumes {
			applyStorageUsageToItem(&data.StorageClasses[gi].Volumes[vi], usageByKey, query, metricsStatus.prometheus == "ok")
		}
	}
}

func (h *StorageOverviewHandler) enrichPVCPageWithPrometheusUsage(ctx context.Context, clusterID uint, userID uint, clientset *kubernetes.Clientset, page *service.StoragePVCListPage, query service.StorageOverviewQuery) {
	if page == nil || h.db == nil {
		return
	}
	targets := make([]storagePVCMetricTarget, 0, len(page.Items))
	for _, item := range page.Items {
		targets = append(targets, storagePVCMetricTarget{
			UID: item.UID, CreatedAt: item.CreationTimestamp, Namespace: item.Namespace,
			Name:          firstNonEmpty(item.PVCName, item.Name),
			Phase:         item.Phase,
			VolumeMode:    item.VolumeMode,
			CapacityBytes: item.CapacityBytes,
		})
	}
	usageByKey, metricsStatus := h.collectPVCVolumeStats(ctx, clusterID, userID, clientset, targets)
	if metricsStatus.err != nil {
		return
	}
	for i := range page.Items {
		applyStorageUsageToItem(&page.Items[i], usageByKey, query, metricsStatus.prometheus == "ok")
	}
}

func (h *StorageOverviewHandler) enrichPVCDetailWithPrometheusUsage(ctx context.Context, clusterID uint, userID uint, clientset *kubernetes.Clientset, data *service.StorageVolumeDetailResponse, query service.StorageOverviewQuery) {
	if data == nil || h.db == nil {
		return
	}
	if strings.EqualFold(data.PVC.VolumeMode, "Block") {
		data.Usage.Status = "not_supported"
		data.Usage.Reason = "block_volume"
		data.Usage.UsageUnavailableReason = "Block volume 不支持文件系统用量采集"
		data.Usage.Scope = "unknown"
		return
	}
	target := storagePVCMetricTarget{
		UID: data.PVC.UID, CreatedAt: data.PVC.CreatedAt, Namespace: data.PVC.Namespace,
		Name:          data.PVC.Name,
		Phase:         data.PVC.Phase,
		VolumeMode:    data.PVC.VolumeMode,
		CapacityBytes: data.Usage.CapacityBytes,
	}
	usageByKey, metricsStatus := h.collectPVCVolumeStats(ctx, clusterID, userID, clientset, []storagePVCMetricTarget{target})
	if metricsStatus.err != nil || metricsStatus.prometheus != "ok" {
		return
	}
	key := storagePVCMetricKey(target.Namespace, target.Name)
	if usage, ok := usageByKey[key]; ok {
		data.Usage.UsedBytes = usage.UsedBytes
		data.Usage.AvailableBytes = usage.AvailableBytes
		data.Usage.CapacityBytes = usage.CapacityBytes
		data.Usage.UsagePercent = usage.UsagePercent
		data.Usage.UsageSource = "prometheus"
		data.Usage.UsageCollectedAt = usage.CollectedAt
		data.Usage.UsageUnavailableReason = ""
		data.Usage.Status = usage.Status
		data.Usage.Reason = usage.Reason
		data.Usage.Source = usage.Source
		data.Usage.Scope = firstNonEmpty(usage.Scope, storageUsageScopeForBackend(data.Backend, data.PVC.VolumeMode))
		data.Usage.SharedBackend = usage.SharedBackend || storageBackendShared(data.Backend)
		data.Usage.CollectedAt = usage.CollectedAt
		if usage.UsagePercent != nil && *usage.UsagePercent >= storageWarningUsagePercent(query) {
			data.Findings = upsertStorageFinding(data.Findings, storageUsageHighFinding(*usage.UsagePercent, query))
			data.RiskReasons = data.Findings
		}
		return
	}
	if strings.EqualFold(target.Phase, "Bound") && !strings.EqualFold(target.VolumeMode, "Block") {
		data.Usage.Status = "not_collected"
		data.Usage.Reason = "usage_metrics_missing"
		data.Usage.Source = storageUsageMetricSource
		data.Findings = upsertStorageFinding(data.Findings, storageUsageMissingFinding())
		data.RiskReasons = data.Findings
	}
}

type storageMetricsStatus struct {
	prometheus string
	metrics    string
	err        error
}

func (h *StorageOverviewHandler) collectPVCVolumeStats(ctx context.Context, clusterID uint, userID uint, clientset *kubernetes.Clientset, targets []storagePVCMetricTarget) (map[string]service.StorageRuntimeUsage, storageMetricsStatus) {
	result := map[string]service.StorageRuntimeUsage{}
	targets = normalizedMetricTargets(targets)
	if len(targets) == 0 {
		return result, storageMetricsStatus{prometheus: "not_configured", metrics: "not_collected"}
	}
	addonHandler := NewAddonHandler(h.clusterService, h.db)
	binding, candidate, bound, err := addonHandler.loadBoundPrometheusCandidate(ctx, clusterID)
	if err != nil {
		return result, storageMetricsStatus{prometheus: "error", metrics: "error", err: err}
	}
	if !bound {
		return result, storageMetricsStatus{prometheus: "not_configured", metrics: "not_collected"}
	}

	cacheKey := storagePVCUsageCacheKey(clusterID, userID, candidate, targets) + service.StorageMetricConfigDigest(binding)
	if cached, ok := loadStoragePVCUsageCache(cacheKey); ok {
		return cached.Usage, cached.Status
	}

	queryCtx, cancel := context.WithTimeout(ctx, storageUsagePrometheusTimeout)
	defer cancel()
	filter := storagePVCMetricFilter(targets)
	queries := map[string]string{
		"used":      fmt.Sprintf(`max by (namespace, persistentvolumeclaim) (kubelet_volume_stats_used_bytes%s)`, filter),
		"available": fmt.Sprintf(`max by (namespace, persistentvolumeclaim) (kubelet_volume_stats_available_bytes%s)`, filter),
		"capacity":  fmt.Sprintf(`max by (namespace, persistentvolumeclaim) (kubelet_volume_stats_capacity_bytes%s)`, filter),
	}
	type directoryResult struct {
		usage map[string]service.StorageRuntimeUsage
		err   error
	}
	directoryCh := make(chan directoryResult, 1)
	go func() {
		usage, queryErr := queryStorageNFSDirectoryUsage(queryCtx, clientset, candidate, targets)
		directoryCh <- directoryResult{usage, queryErr}
	}()
	metricResults, err := queryStoragePVCMetrics(queryCtx, clientset, candidate, queries)
	directory := <-directoryCh
	if err != nil && len(directory.usage) == 0 {
		return result, storageMetricsStatus{prometheus: "ok", metrics: "error", err: err}
	}
	used := metricResults["used"]
	available := metricResults["available"]
	capacity := metricResults["capacity"]

	targetSet := make(map[string]storagePVCMetricTarget, len(targets))
	for _, target := range targets {
		targetSet[storagePVCMetricKey(target.Namespace, target.Name)] = target
	}
	collectedAt := time.Now().UTC().Format(time.RFC3339)
	for key, target := range targetSet {
		values := storagePVCMetricValues{Used: used[key], Available: available[key], Capacity: capacity[key]}
		if values.Used == nil && values.Available == nil && values.Capacity == nil {
			continue
		}
		capacityBytes := firstInt64Ptr(values.Capacity, target.CapacityBytes)
		usage := service.StorageRuntimeUsage{
			Scope: target.Scope, SharedBackend: target.SharedBackend,
			Status:         "partial",
			Reason:         "partial_metrics",
			UsedBytes:      values.Used,
			AvailableBytes: values.Available,
			CapacityBytes:  capacityBytes,
			Source:         storageUsageMetricSource,
			CollectedAt:    collectedAt,
		}
		if values.Used != nil && capacityBytes != nil && *capacityBytes > 0 {
			percent := math.Round((float64(*values.Used)/float64(*capacityBytes))*10000) / 100
			usage.UsagePercent = &percent
		}
		if values.Used != nil && values.Available != nil && capacityBytes != nil {
			usage.Status = "collected"
			usage.Reason = ""
		}
		result[key] = usage
	}
	for key, value := range directory.usage {
		if backend, ok := result[key]; ok {
			backend.Scope, backend.SharedBackend = "backend", true
			value.Backend = &backend
		}
		result[key] = value
	}
	metricStatus := storagePVCMetricCollectionStatus(len(targetSet), result)
	if directory.err != nil || err != nil {
		metricStatus = "partial"
	}
	status := storageMetricsStatus{prometheus: "ok", metrics: metricStatus}
	storeStoragePVCUsageCache(cacheKey, result, status)
	return result, status
}

func storagePVCMetricCollectionStatus(targetCount int, usage map[string]service.StorageRuntimeUsage) string {
	if targetCount <= 0 || len(usage) == 0 {
		return "not_collected"
	}
	if len(usage) != targetCount {
		return "partial"
	}
	for _, item := range usage {
		if item.Status != "collected" || item.Scope == "backend" || item.SharedBackend {
			return "partial"
		}
	}
	return "collected"
}

func queryStoragePVCMetrics(ctx context.Context, clientset *kubernetes.Clientset, candidate prometheusServiceCandidate, queries map[string]string) (map[string]map[string]*int64, error) {
	type queryResult struct {
		key    string
		values map[string]*int64
		err    error
	}
	ch := make(chan queryResult, len(queries))
	var wg sync.WaitGroup
	for key, query := range queries {
		wg.Add(1)
		go func(key string, query string) {
			defer wg.Done()
			values, err := queryStoragePVCMetric(ctx, clientset, candidate, query)
			ch <- queryResult{key: key, values: values, err: err}
		}(key, query)
	}
	wg.Wait()
	close(ch)

	result := make(map[string]map[string]*int64, len(queries))
	for item := range ch {
		if item.err != nil {
			return nil, item.err
		}
		result[item.key] = item.values
	}
	return result, nil
}

func queryStoragePVCMetric(ctx context.Context, clientset *kubernetes.Clientset, candidate prometheusServiceCandidate, query string) (map[string]*int64, error) {
	var data prometheusInstantVectorData
	if err := prometheusProxyAPI(ctx, clientset, candidate, "/api/v1/query", map[string]string{"query": query}, &data); err != nil {
		return nil, err
	}
	result := map[string]*int64{}
	for _, item := range data.Result {
		namespace := strings.TrimSpace(item.Metric["namespace"])
		pvc := strings.TrimSpace(item.Metric["persistentvolumeclaim"])
		if namespace == "" || pvc == "" || len(item.Value) < 2 {
			continue
		}
		raw, ok := item.Value[1].(string)
		if !ok {
			continue
		}
		value, err := strconv.ParseFloat(raw, 64)
		if err != nil || math.IsNaN(value) || math.IsInf(value, 0) {
			continue
		}
		rounded := int64(math.Round(value))
		result[storagePVCMetricKey(namespace, pvc)] = &rounded
	}
	return result, nil
}

func storageUsageHistoryPoints(usedValues, capacityValues map[int64]float64) ([]storageUsageHistoryPoint, storageUsageHistorySummary) {
	keys := map[int64]bool{}
	for ts := range usedValues {
		keys[ts] = true
	}
	for ts := range capacityValues {
		keys[ts] = true
	}
	timestamps := make([]int64, 0, len(keys))
	for ts := range keys {
		timestamps = append(timestamps, ts)
	}
	sort.Slice(timestamps, func(i, j int) bool { return timestamps[i] < timestamps[j] })
	points := make([]storageUsageHistoryPoint, 0, len(timestamps))
	summary := storageUsageHistorySummary{}
	for _, ts := range timestamps {
		point := storageUsageHistoryPoint{Time: time.Unix(ts, 0).Format(time.RFC3339)}
		if value, ok := usedValues[ts]; ok {
			used := int64(math.Round(value))
			point.UsedBytes = &used
			if len(capacityValues) == 0 && (summary.PeakUsedBytes == nil || used > *summary.PeakUsedBytes) {
				peak := used
				summary.PeakUsedBytes, summary.PeakTime = &peak, point.Time
			}
		}
		if value, ok := capacityValues[ts]; ok {
			capacity := int64(math.Round(value))
			point.CapacityBytes = &capacity
		}
		if point.UsedBytes != nil && point.CapacityBytes != nil && *point.CapacityBytes > 0 {
			percent := math.Round((float64(*point.UsedBytes)/float64(*point.CapacityBytes))*10000) / 100
			point.UsagePercent = &percent
		}
		if point.UsagePercent != nil && (summary.PeakUsagePercent == nil || *point.UsagePercent > *summary.PeakUsagePercent) {
			peak := *point.UsagePercent
			summary.PeakUsagePercent = &peak
			summary.PeakTime = point.Time
			if point.UsedBytes != nil {
				used := *point.UsedBytes
				summary.PeakUsedBytes = &used
			}
		}
		if point.UsedBytes != nil || point.CapacityBytes != nil || point.UsagePercent != nil {
			points = append(points, point)
			if point.UsedBytes != nil {
				used := *point.UsedBytes
				summary.LatestUsedBytes = &used
			}
			if point.CapacityBytes != nil {
				capacity := *point.CapacityBytes
				summary.LatestCapacityBytes = &capacity
			}
			if point.UsagePercent != nil {
				percent := *point.UsagePercent
				summary.LatestUsagePercent = &percent
			}
		}
	}
	summary.PointCount = len(points)
	return points, summary
}

func applyStorageUsageToItem(item *service.StorageVolumeCardItem, usageByKey map[string]service.StorageRuntimeUsage, query service.StorageOverviewQuery, prometheusOK bool) {
	if strings.EqualFold(item.VolumeMode, "Block") {
		item.Usage = service.StorageRuntimeUsage{
			Status:        "not_supported",
			Reason:        "block_volume",
			CapacityBytes: item.CapacityBytes,
			Scope:         "unknown",
			SharedBackend: storageUsageItemSharedBackend(item),
		}
		item.UsageSource = service.VolumeUsageSourceNone
		item.UsageUnavailableReason = "Block volume 不支持文件系统用量采集"
		return
	}
	key := storagePVCMetricKey(item.Namespace, firstNonEmpty(item.PVCName, item.Name))
	if usage, ok := usageByKey[key]; ok {
		if usage.Scope == "" {
			usage.Scope = storageUsageScopeForItem(item)
		}
		usage.SharedBackend = usage.SharedBackend || storageUsageItemSharedBackend(item)
		item.Usage = usage
		item.UsageSource = "prometheus"
		item.UsageCollectedAt = usage.CollectedAt
		item.UsageUnavailableReason = ""
		item.UsedBytes = usage.UsedBytes
		item.AvailableBytes = usage.AvailableBytes
		item.CapacityBytes = usage.CapacityBytes
		item.UsagePercent = usage.UsagePercent
		if usage.CapacityBytes != nil {
			item.PVCapacityBytes = firstInt64Ptr(item.PVCapacityBytes, usage.CapacityBytes)
		}
		if usage.UsagePercent != nil && *usage.UsagePercent >= storageWarningUsagePercent(query) {
			item.Findings = upsertStorageFinding(item.Findings, storageUsageHighFinding(*usage.UsagePercent, query))
			item.RiskReasons = item.Findings
		}
		return
	}
	if prometheusOK && strings.EqualFold(item.Phase, "Bound") && !strings.EqualFold(item.VolumeMode, "Block") {
		item.Usage = service.StorageRuntimeUsage{
			Status:        "not_collected",
			Reason:        "usage_metrics_missing",
			CapacityBytes: item.CapacityBytes,
			Source:        storageUsageMetricSource,
			Scope:         storageUsageScopeForItem(item),
			SharedBackend: storageUsageItemSharedBackend(item),
		}
		item.UsageSource = "prometheus"
		item.UsageUnavailableReason = "usage_metrics_missing"
		item.Findings = upsertStorageFinding(item.Findings, storageUsageMissingFinding())
		item.RiskReasons = item.Findings
	}
}

func storageUsageScopeForItem(item *service.StorageVolumeCardItem) string {
	if storageUsageItemSharedBackend(item) {
		return "backend"
	}
	if item.BackendType == "" || strings.EqualFold(item.BackendType, "unknown") {
		return "unknown"
	}
	return "pvc"
}

func storageUsageItemSharedBackend(item *service.StorageVolumeCardItem) bool {
	backendType := strings.ToLower(item.BackendType)
	summary := strings.ToLower(item.BackendSummary)
	return strings.Contains(backendType, "nfs") || strings.Contains(summary, "nfs") || strings.Contains(summary, "shared")
}

func storageUsageScopeForBackend(backend service.StorageBackendInfo, volumeMode string) string {
	if strings.EqualFold(volumeMode, "Block") {
		return "unknown"
	}
	if storageBackendShared(backend) {
		return "backend"
	}
	if backend.Type == "" || strings.EqualFold(backend.Type, "unknown") {
		return "unknown"
	}
	return "pvc"
}

func storageBackendShared(backend service.StorageBackendInfo) bool {
	backendType := strings.ToLower(backend.Type)
	summary := strings.ToLower(backend.Summary)
	return strings.Contains(backendType, "nfs") || strings.Contains(summary, "nfs") || strings.Contains(summary, "shared")
}

func normalizedMetricTargets(targets []storagePVCMetricTarget) []storagePVCMetricTarget {
	seen := map[string]struct{}{}
	result := make([]storagePVCMetricTarget, 0, len(targets))
	for _, target := range targets {
		target.Namespace = strings.TrimSpace(target.Namespace)
		target.Name = strings.TrimSpace(target.Name)
		if target.Namespace == "" || target.Name == "" {
			continue
		}
		key := storagePVCMetricKey(target.Namespace, target.Name)
		if _, exists := seen[key]; exists {
			continue
		}
		seen[key] = struct{}{}
		result = append(result, target)
	}
	return result
}

func storagePVCMetricFilter(targets []storagePVCMetricTarget) string {
	namespaces := map[string]struct{}{}
	for _, target := range targets {
		namespaces[target.Namespace] = struct{}{}
	}
	values := make([]string, 0, len(namespaces))
	for namespace := range namespaces {
		values = append(values, namespace)
	}
	sort.Strings(values)
	if len(values) == 1 {
		return fmt.Sprintf(`{namespace="%s"}`, escapePrometheusLabelValue(values[0]))
	}
	parts := make([]string, 0, len(values))
	for _, namespace := range values {
		parts = append(parts, regexp.QuoteMeta(namespace))
	}
	return fmt.Sprintf(`{namespace=~"^(%s)$"}`, strings.Join(parts, "|"))
}

func storagePVCUsageCacheKey(clusterID uint, userID uint, candidate prometheusServiceCandidate, targets []storagePVCMetricTarget) string {
	keys := make([]string, 0, len(targets))
	for _, target := range targets {
		identity, _ := json.Marshal(target)
		keys = append(keys, string(identity))
	}
	sort.Strings(keys)
	return fmt.Sprintf("%d|%d|%s|%q|%q|%q|%s", clusterID, userID, prometheusCandidateLogicalURL(candidate), candidate.Scope, candidate.ClusterLabel, candidate.ClusterValue, strings.Join(keys, ","))
}

func loadStoragePVCUsageCache(key string) (storagePVCUsageCacheEntry, bool) {
	if key == "" {
		return storagePVCUsageCacheEntry{}, false
	}
	raw, ok := storagePVCUsageCache.Load(key)
	if !ok {
		return storagePVCUsageCacheEntry{}, false
	}
	entry, ok := raw.(storagePVCUsageCacheEntry)
	if !ok || time.Now().After(entry.ExpiresAt) {
		storagePVCUsageCache.Delete(key)
		return storagePVCUsageCacheEntry{}, false
	}
	entry.Usage = copyStorageUsageMap(entry.Usage)
	return entry, true
}

func storeStoragePVCUsageCache(key string, usage map[string]service.StorageRuntimeUsage, status storageMetricsStatus) {
	if key == "" {
		return
	}
	count := 0
	storagePVCUsageCache.Range(func(k, v interface{}) bool {
		count++
		entry, ok := v.(storagePVCUsageCacheEntry)
		if !ok || time.Now().After(entry.ExpiresAt) || count > 256 {
			storagePVCUsageCache.Delete(k)
		}
		return true
	})
	storagePVCUsageCache.Store(key, storagePVCUsageCacheEntry{
		Usage:     copyStorageUsageMap(usage),
		Status:    status,
		ExpiresAt: time.Now().Add(storageUsageCacheTTL),
	})
}

func copyStorageUsageMap(source map[string]service.StorageRuntimeUsage) map[string]service.StorageRuntimeUsage {
	result := make(map[string]service.StorageRuntimeUsage, len(source))
	for key, value := range source {
		result[key] = value
	}
	return result
}

func storagePVCMetricKey(namespace, name string) string {
	return namespace + "/" + name
}

func firstInt64Ptr(values ...*int64) *int64 {
	for _, value := range values {
		if value != nil {
			return value
		}
	}
	return nil
}

func storageWarningUsagePercent(query service.StorageOverviewQuery) float64 {
	if query.WarningUsagePercent > 0 {
		return query.WarningUsagePercent
	}
	return 80
}

func storageCriticalUsagePercent(query service.StorageOverviewQuery) float64 {
	if query.CriticalUsagePercent > 0 {
		return query.CriticalUsagePercent
	}
	return 90
}

func storageUsageHighFinding(percent float64, query service.StorageOverviewQuery) service.StorageFinding {
	severity := "warning"
	if percent >= storageCriticalUsagePercent(query) {
		severity = "error"
	}
	return service.StorageFinding{
		Code:       "usage_high",
		Severity:   severity,
		Scope:      "pvc",
		Message:    fmt.Sprintf("PVC 运行时用量 %.2f%%，已超过阈值", percent),
		Suggestion: "结合业务负载确认是否需要扩容或清理数据",
		Evidence: map[string]interface{}{
			"strongEvidence": map[string]interface{}{
				"usagePercent":         percent,
				"warningUsagePercent":  storageWarningUsagePercent(query),
				"criticalUsagePercent": storageCriticalUsagePercent(query),
				"source":               storageUsageMetricSource,
			},
		},
		Type:  "usage_high",
		Level: storageFindingLevel(severity),
	}
}

func storageUsageMissingFinding() service.StorageFinding {
	return service.StorageFinding{
		Code:       "usage_metrics_missing",
		Severity:   "info",
		Scope:      "metrics",
		Message:    "Prometheus 已配置，但当前 PVC 未找到 kubelet volume stats 指标",
		Suggestion: "确认 kubelet volume stats 是否被 Prometheus 采集；Block volume 不按文件系统用量处理",
		Evidence: map[string]interface{}{
			"strongEvidence": map[string]interface{}{
				"source": storageUsageMetricSource,
				"status": "not_collected",
			},
		},
		Type:  "usage_metrics_missing",
		Level: "info",
	}
}

func upsertStorageFinding(items []service.StorageFinding, next service.StorageFinding) []service.StorageFinding {
	for i := range items {
		if items[i].Code == next.Code {
			items[i] = next
			return items
		}
	}
	return append(items, next)
}

func storageFindingLevel(severity string) string {
	switch severity {
	case "error":
		return "danger"
	case "warning":
		return "warning"
	default:
		return "info"
	}
}

// v3 uses decimal byte strings and explicitly retains unknown/shared scope.
func storageHistoryJSON(c *gin.Context, data storageUsageHistoryResponse) {
	if !strings.Contains(c.Request.URL.Path, "/storage/v3/") {
		c.JSON(200, gin.H{"code": 0, "data": data})
		return
	}
	raw, _ := json.Marshal(data)
	var projection map[string]interface{}
	decoder := json.NewDecoder(bytes.NewReader(raw))
	decoder.UseNumber()
	_ = decoder.Decode(&projection)
	var convert func(interface{})
	convert = func(value interface{}) {
		switch v := value.(type) {
		case map[string]interface{}:
			for key, item := range v {
				if strings.HasSuffix(key, "Bytes") {
					if n, ok := item.(json.Number); ok {
						v[key] = n.String()
					}
				} else {
					convert(item)
				}
			}
		case []interface{}:
			for _, item := range v {
				convert(item)
			}
		}
	}
	convert(projection)
	if data.MetricScope == "pvc" {
		projection["sharedScope"] = false
	} else {
		projection["metricScope"] = "unknown"
		projection["sharedScope"] = nil
		projection["scopeNote"] = "指标按名称和当前对象时间窗匹配；无法证明独占卷容量，不能用于独占容量告警"
	}
	if source, ok := projection["source"].(map[string]interface{}); ok {
		delete(source, "prometheus")
	}
	c.JSON(200, gin.H{"code": 0, "data": projection})
}
