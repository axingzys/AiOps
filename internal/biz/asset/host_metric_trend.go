package asset

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"math"
	"net/http"
	"net/url"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/ydcloud-dy/opshub/internal/conf"
	"github.com/ydcloud-dy/opshub/pkg/collector"
)

const (
	hostMetricTrendRange1H  = "1h"
	hostMetricTrendRange24H = "24h"
	hostMetricTrendRange7D  = "7d"
	hostMetricTrendRange15D = "15d"
	hostMetricTrendRange30D = "30d"
)

type HostMetricTrendVO struct {
	HostID                  uint                          `json:"hostId"`
	OSType                  string                        `json:"osType,omitempty"`
	Range                   string                        `json:"range"`
	StepSeconds             int64                         `json:"stepSeconds"`
	Start                   string                        `json:"start"`
	End                     string                        `json:"end"`
	Points                  []*HostMetricTrendPoint       `json:"points"`
	DiskPressureDevices     []HostDiskPressureDevicePoint `json:"diskPressureDevices,omitempty"`
	DiskProcessCorrelations []HostDiskProcessCorrelation  `json:"diskProcessCorrelations,omitempty"`
	WindowsDiskDevices      []WindowsDiskTrendDevice      `json:"windowsDiskDevices,omitempty"`
}

type HostMetricTrendPoint struct {
	WindowsPerformanceTrendPoint
	Timestamp               int64    `json:"timestamp"`
	Time                    string   `json:"time"`
	CPUUsage                *float64 `json:"cpuUsage"`
	MemoryUsage             *float64 `json:"memoryUsage"`
	DiskUsage               *float64 `json:"diskUsage"`
	Load1                   *float64 `json:"load1"`
	NetworkRecvRate         *float64 `json:"networkRecvRate"`
	NetworkSendRate         *float64 `json:"networkSendRate"`
	NetworkErrorRate        *float64 `json:"networkErrorRate"`
	NetworkDropRate         *float64 `json:"networkDropRate"`
	DiskReadRate            *float64 `json:"diskReadRate"`
	DiskWriteRate           *float64 `json:"diskWriteRate"`
	CPUIOWaitRatio          *float64 `json:"cpuIOWaitRatio"`
	PressureIOSomeRatio     *float64 `json:"pressureIOSomeRatio"`
	PressureIOFullRatio     *float64 `json:"pressureIOFullRatio"`
	DiskBusyRatio           *float64 `json:"diskBusyRatio"`
	DiskAwaitSeconds        *float64 `json:"diskAwaitSeconds"`
	DiskReadAwaitSeconds    *float64 `json:"diskReadAwaitSeconds"`
	DiskWriteAwaitSeconds   *float64 `json:"diskWriteAwaitSeconds"`
	DiskIOPS                *float64 `json:"diskIOPS"`
	DiskQueueDepth          *float64 `json:"diskQueueDepth"`
	DiskInFlight            *float64 `json:"diskInFlight"`
	InodeUsage              *float64 `json:"inodeUsage"`
	FilesystemReadonlyCount *float64 `json:"filesystemReadonlyCount"`
}

type HostDiskPressureDevicePoint struct {
	Device               string   `json:"device"`
	Type                 string   `json:"type,omitempty"`
	BusyRatioMax         *float64 `json:"busyRatioMax,omitempty"`
	AwaitSecondsMax      *float64 `json:"awaitSecondsMax,omitempty"`
	ReadAwaitSecondsMax  *float64 `json:"readAwaitSecondsMax,omitempty"`
	WriteAwaitSecondsMax *float64 `json:"writeAwaitSecondsMax,omitempty"`
	IOPSMax              *float64 `json:"iopsMax,omitempty"`
	QueueDepthMax        *float64 `json:"queueDepthMax,omitempty"`
	InFlightMax          *float64 `json:"inFlightMax,omitempty"`
}

type diskPressureTrendSeries struct {
	BusyRatio         map[int64]float64
	AwaitSeconds      map[int64]float64
	ReadAwaitSeconds  map[int64]float64
	WriteAwaitSeconds map[int64]float64
	IOPS              map[int64]float64
	QueueDepth        map[int64]float64
	InFlight          map[int64]float64
}

type hostMetricTrendWindow struct {
	Key      string
	Duration time.Duration
	Step     time.Duration
}

type prometheusQueryRangeResponse struct {
	Status    string `json:"status"`
	ErrorType string `json:"errorType"`
	Error     string `json:"error"`
	Data      struct {
		ResultType string                   `json:"resultType"`
		Result     []prometheusMatrixSeries `json:"result"`
	} `json:"data"`
}

type PrometheusMatrixSeries struct {
	Metric map[string]string `json:"metric"`
	Values [][]interface{}   `json:"values"`
}

type prometheusMatrixSeries = PrometheusMatrixSeries

type prometheusSample struct {
	Timestamp int64
	Value     float64
}

func (uc *HostUseCase) GetMetricTrend(ctx context.Context, hostID uint, rangeKey string) (*HostMetricTrendVO, error) {
	host, err := uc.hostRepo.GetByID(ctx, hostID)
	if err != nil {
		return nil, err
	}

	window := resolveHostMetricTrendWindow(rangeKey)
	end := time.Now()
	start := end.Add(-window.Duration)
	trend := &HostMetricTrendVO{
		HostID:      hostID,
		OSType:      host.OSType,
		Range:       window.Key,
		StepSeconds: int64(window.Step / time.Second),
		Start:       start.Format("2006-01-02 15:04:05"),
		End:         end.Format("2006-01-02 15:04:05"),
		Points:      make([]*HostMetricTrendPoint, 0),
	}

	if !uc.promCfg.Enabled && strings.TrimSpace(uc.promCfg.BaseURL) == "" {
		uc.applyHostDiskProcessCorrelations(ctx, host, trend)
		return trend, nil
	}
	if strings.TrimSpace(host.AgentID) == "" && host.AgentLastReportAt == nil {
		gateways, err := uc.siteGateway.selfGatewaysByHost(ctx, []uint{hostID})
		if err != nil {
			return nil, err
		}
		if _, bound := gateways[hostID]; !bound {
			uc.applyHostDiskProcessCorrelations(ctx, host, trend)
			return trend, nil
		}
	}

	hostLabel := strconv.FormatUint(uint64(hostID), 10)
	cpuSeries, err := uc.queryPrometheusRange(ctx, fmt.Sprintf(`opshub_agent_cpu_usage_percent{host_id=%q}`, hostLabel), start, end, window.Step)
	if err != nil {
		return nil, err
	}

	memorySeries, err := uc.queryPrometheusRange(ctx, fmt.Sprintf(`opshub_agent_memory_usage_percent{host_id=%q}`, hostLabel), start, end, window.Step)
	if err != nil {
		return nil, err
	}

	diskUsedSeries, err := uc.queryPrometheusRange(ctx, fmt.Sprintf(`opshub_agent_disk_used_bytes{host_id=%q}`, hostLabel), start, end, window.Step)
	if err != nil {
		return nil, err
	}

	diskTotalSeries, err := uc.queryPrometheusRange(ctx, fmt.Sprintf(`opshub_agent_disk_total_bytes{host_id=%q}`, hostLabel), start, end, window.Step)
	if err != nil {
		return nil, err
	}
	loadSeries, err := uc.queryPrometheusRange(ctx, fmt.Sprintf(`opshub_agent_load1{host_id=%q}`, hostLabel), start, end, window.Step)
	if err != nil {
		return nil, err
	}
	netRecvSeries, err := uc.queryPrometheusRange(ctx, fmt.Sprintf(`opshub_agent_network_receive_bytes_total{host_id=%q}`, hostLabel), start, end, window.Step)
	if err != nil {
		return nil, err
	}
	netSendSeries, err := uc.queryPrometheusRange(ctx, fmt.Sprintf(`opshub_agent_network_transmit_bytes_total{host_id=%q}`, hostLabel), start, end, window.Step)
	if err != nil {
		return nil, err
	}
	netRecvErrorsSeries, err := uc.queryPrometheusRange(ctx, fmt.Sprintf(`opshub_agent_network_receive_errors_total{host_id=%q}`, hostLabel), start, end, window.Step)
	if err != nil {
		return nil, err
	}
	netSendErrorsSeries, err := uc.queryPrometheusRange(ctx, fmt.Sprintf(`opshub_agent_network_transmit_errors_total{host_id=%q}`, hostLabel), start, end, window.Step)
	if err != nil {
		return nil, err
	}
	netRecvDropsSeries, err := uc.queryPrometheusRange(ctx, fmt.Sprintf(`opshub_agent_network_receive_drops_total{host_id=%q}`, hostLabel), start, end, window.Step)
	if err != nil {
		return nil, err
	}
	netSendDropsSeries, err := uc.queryPrometheusRange(ctx, fmt.Sprintf(`opshub_agent_network_transmit_drops_total{host_id=%q}`, hostLabel), start, end, window.Step)
	if err != nil {
		return nil, err
	}
	diskReadSeries, err := uc.queryPrometheusRange(ctx, fmt.Sprintf(`opshub_agent_disk_read_bytes_total{host_id=%q}`, hostLabel), start, end, window.Step)
	if err != nil {
		return nil, err
	}
	diskWriteSeries, err := uc.queryPrometheusRange(ctx, fmt.Sprintf(`opshub_agent_disk_write_bytes_total{host_id=%q}`, hostLabel), start, end, window.Step)
	if err != nil {
		return nil, err
	}
	cpuSecondsSeries, err := uc.queryPrometheusRange(ctx, fmt.Sprintf(`opshub_agent_cpu_seconds_total{host_id=%q}`, hostLabel), start, end, window.Step)
	if err != nil {
		return nil, err
	}
	diskReadCountSeries, err := uc.queryPrometheusRange(ctx, fmt.Sprintf(`opshub_agent_disk_reads_completed_total{host_id=%q}`, hostLabel), start, end, window.Step)
	if err != nil {
		return nil, err
	}
	diskWriteCountSeries, err := uc.queryPrometheusRange(ctx, fmt.Sprintf(`opshub_agent_disk_writes_completed_total{host_id=%q}`, hostLabel), start, end, window.Step)
	if err != nil {
		return nil, err
	}
	diskReadTimeSeries, err := uc.queryPrometheusRange(ctx, fmt.Sprintf(`opshub_agent_disk_read_time_seconds_total{host_id=%q}`, hostLabel), start, end, window.Step)
	if err != nil {
		return nil, err
	}
	diskWriteTimeSeries, err := uc.queryPrometheusRange(ctx, fmt.Sprintf(`opshub_agent_disk_write_time_seconds_total{host_id=%q}`, hostLabel), start, end, window.Step)
	if err != nil {
		return nil, err
	}
	diskIOTimeSeries, err := uc.queryPrometheusRange(ctx, fmt.Sprintf(`opshub_agent_disk_io_time_seconds_total{host_id=%q}`, hostLabel), start, end, window.Step)
	if err != nil {
		return nil, err
	}
	diskWeightedIOTimeSeries, err := uc.queryPrometheusRange(ctx, fmt.Sprintf(`opshub_agent_disk_io_weighted_time_seconds_total{host_id=%q}`, hostLabel), start, end, window.Step)
	if err != nil {
		return nil, err
	}
	diskInFlightSeries, err := uc.queryPrometheusRange(ctx, fmt.Sprintf(`opshub_agent_disk_io_in_flight{host_id=%q}`, hostLabel), start, end, window.Step)
	if err != nil {
		return nil, err
	}
	diskDeviceInfoSeries, err := uc.queryPrometheusRange(ctx, fmt.Sprintf(`opshub_agent_disk_device_info{host_id=%q}`, hostLabel), start, end, window.Step)
	if err != nil {
		return nil, err
	}
	inodeUsedSeries, err := uc.queryPrometheusRange(ctx, fmt.Sprintf(`opshub_agent_filesystem_files_used{host_id=%q}`, hostLabel), start, end, window.Step)
	if err != nil {
		return nil, err
	}
	inodeTotalSeries, err := uc.queryPrometheusRange(ctx, fmt.Sprintf(`opshub_agent_filesystem_files_total{host_id=%q}`, hostLabel), start, end, window.Step)
	if err != nil {
		return nil, err
	}
	readonlySeries, err := uc.queryPrometheusRange(ctx, fmt.Sprintf(`opshub_agent_filesystem_readonly{host_id=%q}`, hostLabel), start, end, window.Step)
	if err != nil {
		return nil, err
	}
	pressureIOSomeSeries, err := uc.queryPrometheusRange(ctx, fmt.Sprintf(`opshub_agent_pressure_io_some_ratio{host_id=%q,window="60s"}`, hostLabel), start, end, window.Step)
	if err != nil {
		return nil, err
	}
	pressureIOFullSeries, err := uc.queryPrometheusRange(ctx, fmt.Sprintf(`opshub_agent_pressure_io_full_ratio{host_id=%q,window="60s"}`, hostLabel), start, end, window.Step)
	if err != nil {
		return nil, err
	}
	var windowsPoints map[int64]WindowsPerformanceTrendPoint
	if host.OSType == OSTypeWindows {
		selector := fmt.Sprintf(`{host_id=%q,__name__=~"opshub_agent_windows_(processor_queue.*|disk_.*)"}`, hostLabel)
		if series, err := uc.queryPrometheusRange(ctx, selector, start, end, window.Step); err == nil {
			windowsPoints, trend.WindowsDiskDevices = buildWindowsPerformanceTrend(series)
		}
	}

	cpuValues := flattenPrometheusSeries(cpuSeries)
	memoryValues := flattenPrometheusSeries(memorySeries)
	diskValues := AggregateLocalDiskUsage(diskUsedSeries, diskTotalSeries)
	loadValues := flattenPrometheusSeries(loadSeries)
	netRecvRate := counterRateSeries(sumPrometheusSeries(netRecvSeries))
	netSendRate := counterRateSeries(sumPrometheusSeries(netSendSeries))
	netErrorRate := counterRateSeries(sumPrometheusSeries(concatPrometheusMatrixSeries(netRecvErrorsSeries, netSendErrorsSeries)))
	netDropRate := counterRateSeries(sumPrometheusSeries(concatPrometheusMatrixSeries(netRecvDropsSeries, netSendDropsSeries)))
	diskReadRate := counterRateSeries(sumPrometheusSeries(diskReadSeries))
	diskWriteRate := counterRateSeries(sumPrometheusSeries(diskWriteSeries))
	cpuIOWaitRatio := buildCPUIOWaitRatioSeries(cpuSecondsSeries)
	pressureIOSomeRatio := buildPressureIOWindowSeries(pressureIOSomeSeries, "60s")
	pressureIOFullRatio := buildPressureIOWindowSeries(pressureIOFullSeries, "60s")
	diskPressure := buildDiskPressureTrendSeries(diskReadCountSeries, diskWriteCountSeries, diskReadTimeSeries, diskWriteTimeSeries, diskIOTimeSeries, diskWeightedIOTimeSeries, diskInFlightSeries)
	trend.DiskPressureDevices = buildDiskPressureDeviceSummary(diskReadCountSeries, diskWriteCountSeries, diskReadTimeSeries, diskWriteTimeSeries, diskIOTimeSeries, diskWeightedIOTimeSeries, diskInFlightSeries, diskDeviceInfoSeries)
	uc.applyHostDiskProcessCorrelations(ctx, host, trend)
	inodeUsage := buildInodeUsageSeries(inodeUsedSeries, inodeTotalSeries, true)
	if len(inodeUsage) == 0 {
		inodeUsage = buildInodeUsageSeries(inodeUsedSeries, inodeTotalSeries, false)
	}
	filesystemReadonlyCount := buildFilesystemReadonlyCountSeries(readonlySeries, true)
	if len(filesystemReadonlyCount) == 0 {
		filesystemReadonlyCount = buildFilesystemReadonlyCountSeries(readonlySeries, false)
	}

	for ts := start.Unix(); ts <= end.Unix(); ts += int64(window.Step / time.Second) {
		point := &HostMetricTrendPoint{
			WindowsPerformanceTrendPoint: windowsPoints[ts],
			Timestamp:                    ts,
			Time:                         time.Unix(ts, 0).Format("2006-01-02 15:04"),
		}
		if value, ok := cpuValues[ts]; ok {
			v := roundMetricValue(value)
			point.CPUUsage = &v
		}
		if value, ok := memoryValues[ts]; ok {
			v := roundMetricValue(value)
			point.MemoryUsage = &v
		}
		if value, ok := diskValues[ts]; ok {
			v := roundMetricValue(value)
			point.DiskUsage = &v
		}
		if value, ok := loadValues[ts]; ok {
			v := roundMetricValue(value)
			point.Load1 = &v
		}
		if value, ok := netRecvRate[ts]; ok {
			v := roundMetricValue(value)
			point.NetworkRecvRate = &v
		}
		if value, ok := netSendRate[ts]; ok {
			v := roundMetricValue(value)
			point.NetworkSendRate = &v
		}
		if value, ok := netErrorRate[ts]; ok {
			v := roundMetricValue(value)
			point.NetworkErrorRate = &v
		}
		if value, ok := netDropRate[ts]; ok {
			v := roundMetricValue(value)
			point.NetworkDropRate = &v
		}
		if value, ok := diskReadRate[ts]; ok {
			v := roundMetricValue(value)
			point.DiskReadRate = &v
		}
		if value, ok := diskWriteRate[ts]; ok {
			v := roundMetricValue(value)
			point.DiskWriteRate = &v
		}
		if value, ok := cpuIOWaitRatio[ts]; ok {
			v := roundMetricValue(value)
			point.CPUIOWaitRatio = &v
		}
		if value, ok := pressureIOSomeRatio[ts]; ok {
			v := roundMetricValue(value)
			point.PressureIOSomeRatio = &v
		}
		if value, ok := pressureIOFullRatio[ts]; ok {
			v := roundMetricValue(value)
			point.PressureIOFullRatio = &v
		}
		if value, ok := diskPressure.BusyRatio[ts]; ok {
			v := roundMetricValue(value)
			point.DiskBusyRatio = &v
		}
		if value, ok := diskPressure.AwaitSeconds[ts]; ok {
			v := roundMetricValue(value)
			point.DiskAwaitSeconds = &v
		}
		if value, ok := diskPressure.ReadAwaitSeconds[ts]; ok {
			v := roundMetricValue(value)
			point.DiskReadAwaitSeconds = &v
		}
		if value, ok := diskPressure.WriteAwaitSeconds[ts]; ok {
			v := roundMetricValue(value)
			point.DiskWriteAwaitSeconds = &v
		}
		if value, ok := diskPressure.IOPS[ts]; ok {
			v := roundMetricValue(value)
			point.DiskIOPS = &v
		}
		if value, ok := diskPressure.QueueDepth[ts]; ok {
			v := roundMetricValue(value)
			point.DiskQueueDepth = &v
		}
		if value, ok := diskPressure.InFlight[ts]; ok {
			v := roundMetricValue(value)
			point.DiskInFlight = &v
		}
		if value, ok := inodeUsage[ts]; ok {
			v := roundMetricValue(value)
			point.InodeUsage = &v
		}
		if value, ok := filesystemReadonlyCount[ts]; ok {
			v := roundMetricValue(value)
			point.FilesystemReadonlyCount = &v
		}
		trend.Points = append(trend.Points, point)
	}

	return trend, nil
}
func resolveHostMetricTrendWindow(rangeKey string) hostMetricTrendWindow {
	switch strings.TrimSpace(rangeKey) {
	case hostMetricTrendRange24H:
		return hostMetricTrendWindow{
			Key:      hostMetricTrendRange24H,
			Duration: 24 * time.Hour,
			Step:     10 * time.Minute,
		}
	case hostMetricTrendRange7D:
		return hostMetricTrendWindow{
			Key:      hostMetricTrendRange7D,
			Duration: 7 * 24 * time.Hour,
			Step:     time.Hour,
		}
	case hostMetricTrendRange15D:
		return hostMetricTrendWindow{
			Key:      hostMetricTrendRange15D,
			Duration: 15 * 24 * time.Hour,
			Step:     2 * time.Hour,
		}
	case hostMetricTrendRange30D:
		return hostMetricTrendWindow{
			Key:      hostMetricTrendRange30D,
			Duration: 30 * 24 * time.Hour,
			Step:     4 * time.Hour,
		}
	default:
		return hostMetricTrendWindow{
			Key:      hostMetricTrendRange1H,
			Duration: time.Hour,
			Step:     time.Minute,
		}
	}
}

func (uc *HostUseCase) queryPrometheusRange(ctx context.Context, expr string, start, end time.Time, step time.Duration) ([]prometheusMatrixSeries, error) {
	return QueryPrometheusMetricRange(ctx, uc.promCfg, expr, start, end, step)
}

func QueryPrometheusMetricRange(ctx context.Context, settings conf.PrometheusConfig, expr string, start, end time.Time, step time.Duration) ([]PrometheusMatrixSeries, error) {
	baseURL := settings.GetBaseURL()
	values := url.Values{}
	values.Set("query", expr)
	values.Set("start", strconv.FormatInt(start.Unix(), 10))
	values.Set("end", strconv.FormatInt(end.Unix(), 10))
	values.Set("step", strconv.FormatInt(int64(step/time.Second), 10))

	queryCtx, cancel := context.WithTimeout(ctx, time.Duration(settings.GetQueryTimeoutSeconds())*time.Second)
	defer cancel()

	req, err := http.NewRequestWithContext(queryCtx, http.MethodGet, baseURL+"/api/v1/query_range?"+values.Encode(), nil)
	if err != nil {
		return nil, err
	}

	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		return nil, fmt.Errorf("请求 Prometheus 失败: %w", err)
	}
	defer resp.Body.Close()

	body, err := io.ReadAll(resp.Body)
	if err != nil {
		return nil, err
	}
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("Prometheus 返回异常状态 %d: %s", resp.StatusCode, strings.TrimSpace(string(body)))
	}

	var result prometheusQueryRangeResponse
	if err := json.Unmarshal(body, &result); err != nil {
		return nil, fmt.Errorf("解析 Prometheus 响应失败: %w", err)
	}
	if result.Status != "success" {
		errText := strings.TrimSpace(result.Error)
		if errText == "" {
			errText = "unknown error"
		}
		return nil, fmt.Errorf("Prometheus 查询失败: %s", errText)
	}

	return result.Data.Result, nil
}

func flattenPrometheusSeries(series []prometheusMatrixSeries) map[int64]float64 {
	grouped := make(map[int64][]float64)
	for _, item := range series {
		for _, sample := range parsePrometheusSamples(item.Values) {
			grouped[sample.Timestamp] = append(grouped[sample.Timestamp], sample.Value)
		}
	}

	values := make(map[int64]float64, len(grouped))
	for ts, items := range grouped {
		if len(items) == 0 {
			continue
		}
		var sum float64
		for _, item := range items {
			sum += item
		}
		values[ts] = sum / float64(len(items))
	}
	return values
}

func sumPrometheusSeries(series []prometheusMatrixSeries) map[int64]float64 {
	values := make(map[int64]float64)
	for _, item := range series {
		for _, sample := range parsePrometheusSamples(item.Values) {
			values[sample.Timestamp] += sample.Value
		}
	}
	return values
}

func concatPrometheusMatrixSeries(items ...[]prometheusMatrixSeries) []prometheusMatrixSeries {
	var total int
	for _, item := range items {
		total += len(item)
	}
	series := make([]prometheusMatrixSeries, 0, total)
	for _, item := range items {
		series = append(series, item...)
	}
	return series
}

func buildPressureIOWindowSeries(series []prometheusMatrixSeries, window string) map[int64]float64 {
	filtered := make([]prometheusMatrixSeries, 0, len(series))
	for _, item := range series {
		if strings.TrimSpace(item.Metric["window"]) == window {
			filtered = append(filtered, item)
		}
	}
	if len(filtered) > 0 {
		return flattenPrometheusSeries(filtered)
	}
	return flattenPrometheusSeries(series)
}

func counterRateSeries(values map[int64]float64) map[int64]float64 {
	timestamps := make([]int64, 0, len(values))
	for ts := range values {
		timestamps = append(timestamps, ts)
	}
	if len(timestamps) == 0 {
		return map[int64]float64{}
	}

	sort.Slice(timestamps, func(i, j int) bool { return timestamps[i] < timestamps[j] })
	rates := make(map[int64]float64, len(timestamps))
	for index := 1; index < len(timestamps); index++ {
		currentTS := timestamps[index]
		previousTS := timestamps[index-1]
		elapsed := currentTS - previousTS
		if elapsed <= 0 {
			continue
		}
		currentValue := values[currentTS]
		previousValue := values[previousTS]
		delta := currentValue - previousValue
		if delta < 0 {
			delta = 0
		}
		rates[currentTS] = delta / float64(elapsed)
	}
	return rates
}

// AggregateLocalDiskUsage applies the host capacity policy to historical samples.
// Asset detail, inspection and host monitoring share this calculation.
func AggregateLocalDiskUsage(usedSeries, totalSeries []PrometheusMatrixSeries) map[int64]float64 {
	usedValues := make(map[int64]float64)
	totalValues := make(map[int64]float64)
	usedByMount := make(map[string]map[int64]float64)
	for _, item := range usedSeries {
		key := item.Metric["device"] + "|" + item.Metric["mount_point"]
		if usedByMount[key] == nil {
			usedByMount[key] = make(map[int64]float64)
		}
		for _, sample := range parsePrometheusSamples(item.Values) {
			usedByMount[key][sample.Timestamp] = sample.Value
		}
	}
	// Select a complete used/total pair per filesystem and timestamp. Sorting
	// prefers the main mount while retaining historical samples from aliases.
	ordered := append([]prometheusMatrixSeries(nil), totalSeries...)
	sort.SliceStable(ordered, func(i, j int) bool {
		left, right := ordered[i].Metric["mount_point"], ordered[j].Metric["mount_point"]
		if len(left) != len(right) {
			return len(left) < len(right)
		}
		return left < right
	})
	seen := make(map[string]map[int64]bool)
	for _, item := range ordered {
		device, mountPoint := item.Metric["device"], item.Metric["mount_point"]
		if collector.DiskStorageType(device, item.Metric["fstype"]) != "local" {
			continue
		}
		key := collector.DiskFilesystemKey(device, mountPoint)
		if seen[key] == nil {
			seen[key] = make(map[int64]bool)
		}
		used := usedByMount[device+"|"+mountPoint]
		for _, sample := range parsePrometheusSamples(item.Values) {
			currentUsed, ok := used[sample.Timestamp]
			if !ok || sample.Value <= 0 || currentUsed < 0 || seen[key][sample.Timestamp] {
				continue
			}
			seen[key][sample.Timestamp] = true
			usedValues[sample.Timestamp] += currentUsed
			totalValues[sample.Timestamp] += sample.Value
		}
	}

	values := make(map[int64]float64, len(totalValues))
	for ts, total := range totalValues {
		if total <= 0 {
			continue
		}
		values[ts] = usedValues[ts] / total * 100
	}
	return values
}

func buildDiskPressureTrendSeries(readCountSeries, writeCountSeries, readTimeSeries, writeTimeSeries, ioTimeSeries, weightedIOTimeSeries, inFlightSeries []prometheusMatrixSeries) diskPressureTrendSeries {
	readOps := counterRateSeriesByLabel(readCountSeries, "device")
	writeOps := counterRateSeriesByLabel(writeCountSeries, "device")
	readTime := counterRateSeriesByLabel(readTimeSeries, "device")
	writeTime := counterRateSeriesByLabel(writeTimeSeries, "device")
	ioTime := counterRateSeriesByLabel(ioTimeSeries, "device")
	weightedIOTime := counterRateSeriesByLabel(weightedIOTimeSeries, "device")
	inFlight := gaugeSeriesByLabel(inFlightSeries, "device")

	result := diskPressureTrendSeries{
		BusyRatio:         make(map[int64]float64),
		AwaitSeconds:      make(map[int64]float64),
		ReadAwaitSeconds:  make(map[int64]float64),
		WriteAwaitSeconds: make(map[int64]float64),
		IOPS:              make(map[int64]float64),
		QueueDepth:        make(map[int64]float64),
		InFlight:          make(map[int64]float64),
	}

	devices := unionSeriesLabels(readOps, writeOps, readTime, writeTime, ioTime, weightedIOTime, inFlight)
	for _, device := range devices {
		timestamps := unionSeriesTimestamps(readOps[device], writeOps[device], readTime[device], writeTime[device], ioTime[device], weightedIOTime[device], inFlight[device])
		for _, ts := range timestamps {
			readRate, hasReadOps := readOps[device][ts]
			writeRate, hasWriteOps := writeOps[device][ts]
			readTimeRate, hasReadTime := readTime[device][ts]
			writeTimeRate, hasWriteTime := writeTime[device][ts]
			opRate := readRate + writeRate
			if opRate > 0 && (readRate == 0 || hasReadTime) && (writeRate == 0 || hasWriteTime) {
				setSeriesMax(result.AwaitSeconds, ts, (readTimeRate+writeTimeRate)/opRate)
			}
			if readRate > 0 && hasReadTime {
				setSeriesMax(result.ReadAwaitSeconds, ts, readTimeRate/readRate)
			}
			if writeRate > 0 && hasWriteTime {
				setSeriesMax(result.WriteAwaitSeconds, ts, writeTimeRate/writeRate)
			}
			if hasReadOps || hasWriteOps {
				result.IOPS[ts] += opRate
			}
			if value, ok := ioTime[device][ts]; ok {
				setSeriesMax(result.BusyRatio, ts, value*100)
			}
			if value, ok := weightedIOTime[device][ts]; ok {
				setSeriesMax(result.QueueDepth, ts, value)
			}
			if value, ok := inFlight[device][ts]; ok {
				setSeriesMax(result.InFlight, ts, value)
			}
		}
	}

	return result
}

func buildDiskPressureDeviceSummary(readCountSeries, writeCountSeries, readTimeSeries, writeTimeSeries, ioTimeSeries, weightedIOTimeSeries, inFlightSeries, deviceInfoSeries []prometheusMatrixSeries) []HostDiskPressureDevicePoint {
	readOps := counterRateSeriesByLabel(readCountSeries, "device")
	writeOps := counterRateSeriesByLabel(writeCountSeries, "device")
	readTime := counterRateSeriesByLabel(readTimeSeries, "device")
	writeTime := counterRateSeriesByLabel(writeTimeSeries, "device")
	ioTime := counterRateSeriesByLabel(ioTimeSeries, "device")
	weightedIOTime := counterRateSeriesByLabel(weightedIOTimeSeries, "device")
	inFlight := gaugeSeriesByLabel(inFlightSeries, "device")
	deviceTypes := diskDeviceTypesByDevice(deviceInfoSeries)

	devices := unionSeriesLabels(readOps, writeOps, readTime, writeTime, ioTime, weightedIOTime, inFlight)
	result := make([]HostDiskPressureDevicePoint, 0, len(devices))
	for _, device := range devices {
		item := HostDiskPressureDevicePoint{
			Device: device,
			Type:   deviceTypes[device],
		}
		timestamps := unionSeriesTimestamps(readOps[device], writeOps[device], readTime[device], writeTime[device], ioTime[device], weightedIOTime[device], inFlight[device])
		for _, ts := range timestamps {
			readRate := readOps[device][ts]
			writeRate := writeOps[device][ts]
			readTimeRate, hasReadTime := readTime[device][ts]
			writeTimeRate, hasWriteTime := writeTime[device][ts]
			opRate := readRate + writeRate
			if opRate > 0 {
				setFloatPointerMax(&item.IOPSMax, opRate)
				if (readRate == 0 || hasReadTime) && (writeRate == 0 || hasWriteTime) {
					setFloatPointerMax(&item.AwaitSecondsMax, (readTimeRate+writeTimeRate)/opRate)
				}
			}
			if readRate > 0 && hasReadTime {
				setFloatPointerMax(&item.ReadAwaitSecondsMax, readTimeRate/readRate)
			}
			if writeRate > 0 && hasWriteTime {
				setFloatPointerMax(&item.WriteAwaitSecondsMax, writeTimeRate/writeRate)
			}
			if value, ok := ioTime[device][ts]; ok {
				setFloatPointerMax(&item.BusyRatioMax, value*100)
			}
			if value, ok := weightedIOTime[device][ts]; ok {
				setFloatPointerMax(&item.QueueDepthMax, value)
			}
			if value, ok := inFlight[device][ts]; ok {
				setFloatPointerMax(&item.InFlightMax, value)
			}
		}
		if item.BusyRatioMax == nil && item.AwaitSecondsMax == nil && item.IOPSMax == nil && item.QueueDepthMax == nil && item.InFlightMax == nil {
			continue
		}
		result = append(result, item)
	}

	sort.Slice(result, func(i, j int) bool {
		leftBusy := pointerFloatValue(result[i].BusyRatioMax)
		rightBusy := pointerFloatValue(result[j].BusyRatioMax)
		if leftBusy != rightBusy {
			return leftBusy > rightBusy
		}
		leftAwait := pointerFloatValue(result[i].AwaitSecondsMax)
		rightAwait := pointerFloatValue(result[j].AwaitSecondsMax)
		if leftAwait != rightAwait {
			return leftAwait > rightAwait
		}
		return result[i].Device < result[j].Device
	})
	return result
}

func diskDeviceTypesByDevice(series []prometheusMatrixSeries) map[string]string {
	values := make(map[string]string)
	for _, item := range series {
		device := strings.TrimSpace(item.Metric["device"])
		if device == "" {
			continue
		}
		deviceType := strings.TrimSpace(item.Metric["type"])
		if deviceType == "" {
			continue
		}
		values[device] = deviceType
	}
	return values
}

func buildCPUIOWaitRatioSeries(series []prometheusMatrixSeries) map[int64]float64 {
	modeRates := counterRateSeriesByLabel(series, "mode")
	values := make(map[int64]float64)
	timestamps := make(map[int64]struct{})
	for _, samples := range modeRates {
		for ts := range samples {
			timestamps[ts] = struct{}{}
		}
	}
	for ts := range timestamps {
		var total float64
		for _, samples := range modeRates {
			total += samples[ts]
		}
		if total <= 0 {
			continue
		}
		values[ts] = modeRates["iowait"][ts] / total * 100
	}
	return values
}

func buildInodeUsageSeries(usedSeries, totalSeries []prometheusMatrixSeries, filtered bool) map[int64]float64 {
	usedByMount := gaugeSeriesByLabelFiltered(usedSeries, "mount_point", filtered)
	totalByMount := gaugeSeriesByLabelFiltered(totalSeries, "mount_point", filtered)
	values := make(map[int64]float64)
	for mountPoint, totalSamples := range totalByMount {
		for ts, total := range totalSamples {
			if total <= 0 {
				continue
			}
			usage := usedByMount[mountPoint][ts] / total * 100
			setSeriesMax(values, ts, usage)
		}
	}
	return values
}

func buildFilesystemReadonlyCountSeries(series []prometheusMatrixSeries, filtered bool) map[int64]float64 {
	values := make(map[int64]float64)
	for _, item := range series {
		if filtered && shouldIgnoreTrendDiskMetric(item.Metric) {
			continue
		}
		for _, sample := range parsePrometheusSamples(item.Values) {
			if math.IsNaN(sample.Value) || math.IsInf(sample.Value, 0) || sample.Value < 0 {
				continue
			}
			if _, ok := values[sample.Timestamp]; !ok {
				values[sample.Timestamp] = 0
			}
			if sample.Value > 0 {
				values[sample.Timestamp] += 1
			}
		}
	}
	return values
}

func counterRateSeriesByLabel(series []prometheusMatrixSeries, label string) map[string]map[int64]float64 {
	values := make(map[string]map[int64]float64)
	for _, item := range series {
		key := strings.TrimSpace(item.Metric[label])
		if key == "" {
			key = "unknown"
		}
		rates := counterRateSeries(seriesSamplesMap(item))
		if len(rates) == 0 {
			continue
		}
		if values[key] == nil {
			values[key] = make(map[int64]float64)
		}
		for ts, value := range rates {
			values[key][ts] += value
		}
	}
	return values
}

func gaugeSeriesByLabel(series []prometheusMatrixSeries, label string) map[string]map[int64]float64 {
	return gaugeSeriesByLabelFiltered(series, label, false)
}

func gaugeSeriesByLabelFiltered(series []prometheusMatrixSeries, label string, filtered bool) map[string]map[int64]float64 {
	values := make(map[string]map[int64]float64)
	for _, item := range series {
		if filtered && shouldIgnoreTrendDiskMetric(item.Metric) {
			continue
		}
		key := strings.TrimSpace(item.Metric[label])
		if key == "" {
			key = "unknown"
		}
		if values[key] == nil {
			values[key] = make(map[int64]float64)
		}
		for _, sample := range parsePrometheusSamples(item.Values) {
			values[key][sample.Timestamp] = sample.Value
		}
	}
	return values
}

func seriesSamplesMap(item prometheusMatrixSeries) map[int64]float64 {
	values := make(map[int64]float64)
	for _, sample := range parsePrometheusSamples(item.Values) {
		values[sample.Timestamp] = sample.Value
	}
	return values
}

func unionSeriesLabels(items ...map[string]map[int64]float64) []string {
	seen := make(map[string]struct{})
	for _, item := range items {
		for key := range item {
			seen[key] = struct{}{}
		}
	}
	keys := make([]string, 0, len(seen))
	for key := range seen {
		keys = append(keys, key)
	}
	sort.Strings(keys)
	return keys
}

func unionSeriesTimestamps(items ...map[int64]float64) []int64 {
	seen := make(map[int64]struct{})
	for _, item := range items {
		for ts := range item {
			seen[ts] = struct{}{}
		}
	}
	timestamps := make([]int64, 0, len(seen))
	for ts := range seen {
		timestamps = append(timestamps, ts)
	}
	sort.Slice(timestamps, func(i, j int) bool { return timestamps[i] < timestamps[j] })
	return timestamps
}

func setSeriesMax(values map[int64]float64, timestamp int64, value float64) {
	if existing, ok := values[timestamp]; !ok || value > existing {
		values[timestamp] = value
	}
}

func setFloatPointerMax(target **float64, value float64) {
	value = roundMetricValue(value)
	if *target == nil || value > **target {
		v := value
		*target = &v
	}
}

func pointerFloatValue(value *float64) float64 {
	if value == nil {
		return -math.MaxFloat64
	}
	return *value
}

func shouldIgnoreTrendDiskMetric(metric map[string]string) bool {
	device := strings.ToLower(strings.TrimSpace(metric["device"]))
	mountPoint := strings.TrimSpace(metric["mount_point"])

	if mountPoint == "" {
		return false
	}
	if device == "" && mountPoint == "/" {
		return false
	}

	ignoredDevices := []string{
		"tmpfs",
		"overlay",
		"proc",
		"sysfs",
		"cgroup",
		"cgroup2",
		"devtmpfs",
		"devpts",
		"autofs",
		"mqueue",
		"tracefs",
		"nsfs",
		"ramfs",
		"fusectl",
		"pstore",
		"securityfs",
		"debugfs",
		"configfs",
		"hugetlbfs",
	}
	for _, item := range ignoredDevices {
		if device == item {
			return true
		}
	}

	if strings.Contains(device, "loop") || strings.Contains(device, "overlay") {
		return true
	}

	ignoredMountPrefixes := []string{
		"/dev",
		"/proc",
		"/run",
		"/snap",
		"/sys",
		"/var/lib/docker",
		"/var/lib/containerd",
		"/var/lib/kubelet",
	}
	for _, prefix := range ignoredMountPrefixes {
		if mountPoint == prefix || strings.HasPrefix(mountPoint, prefix+"/") {
			return true
		}
	}

	return false
}

func parsePrometheusSamples(values [][]interface{}) []prometheusSample {
	samples := make([]prometheusSample, 0, len(values))
	for _, item := range values {
		if len(item) < 2 {
			continue
		}

		ts, ok := convertPrometheusFloat(item[0])
		if !ok {
			continue
		}
		value, ok := convertPrometheusFloat(item[1])
		if !ok {
			continue
		}

		samples = append(samples, prometheusSample{
			Timestamp: int64(ts),
			Value:     value,
		})
	}
	return samples
}

func convertPrometheusFloat(value interface{}) (float64, bool) {
	switch v := value.(type) {
	case float64:
		return v, true
	case float32:
		return float64(v), true
	case int64:
		return float64(v), true
	case int:
		return float64(v), true
	case json.Number:
		n, err := v.Float64()
		return n, err == nil
	case string:
		n, err := strconv.ParseFloat(v, 64)
		return n, err == nil
	default:
		return 0, false
	}
}

func roundMetricValue(value float64) float64 {
	return math.Round(value*100) / 100
}
