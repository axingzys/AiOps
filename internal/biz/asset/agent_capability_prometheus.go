package asset

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"sort"
	"strconv"
	"strings"
	"time"
)

func (uc *AgentUseCase) loadAgentCapabilityPSITrend(ctx context.Context, hostID uint) (*HostMetricTrendVO, error) {
	if uc == nil || !uc.promCfg.Enabled {
		return nil, nil
	}
	hostLabel := strconv.FormatUint(uint64(hostID), 10)
	end := time.Now()
	start := end.Add(-10 * time.Minute)
	step := time.Minute

	someSeries, err := uc.queryAgentPrometheusRange(ctx, fmt.Sprintf(`opshub_agent_pressure_io_some_ratio{host_id=%q,window="60s"}`, hostLabel), start, end, step)
	if err != nil {
		return nil, err
	}
	fullSeries, err := uc.queryAgentPrometheusRange(ctx, fmt.Sprintf(`opshub_agent_pressure_io_full_ratio{host_id=%q,window="60s"}`, hostLabel), start, end, step)
	if err != nil {
		return nil, err
	}

	someValues := buildPressureIOWindowSeries(someSeries, "60s")
	fullValues := buildPressureIOWindowSeries(fullSeries, "60s")
	timestamps := make([]int64, 0, len(someValues)+len(fullValues))
	seen := make(map[int64]bool, len(someValues)+len(fullValues))
	for ts := range someValues {
		if !seen[ts] {
			seen[ts] = true
			timestamps = append(timestamps, ts)
		}
	}
	for ts := range fullValues {
		if !seen[ts] {
			seen[ts] = true
			timestamps = append(timestamps, ts)
		}
	}
	sort.Slice(timestamps, func(i, j int) bool { return timestamps[i] < timestamps[j] })

	trend := &HostMetricTrendVO{
		HostID:      hostID,
		Range:       hostMetricTrendRange1H,
		StepSeconds: int64(step / time.Second),
		Start:       start.Format("2006-01-02 15:04:05"),
		End:         end.Format("2006-01-02 15:04:05"),
		Points:      make([]*HostMetricTrendPoint, 0, len(timestamps)),
	}
	for _, ts := range timestamps {
		point := &HostMetricTrendPoint{
			Timestamp: ts,
			Time:      time.Unix(ts, 0).Format("2006-01-02 15:04"),
		}
		if value, ok := someValues[ts]; ok {
			v := value
			point.PressureIOSomeRatio = &v
		}
		if value, ok := fullValues[ts]; ok {
			v := value
			point.PressureIOFullRatio = &v
		}
		trend.Points = append(trend.Points, point)
	}
	return trend, nil
}

func (uc *AgentUseCase) queryAgentPrometheusRange(ctx context.Context, expr string, start, end time.Time, step time.Duration) ([]prometheusMatrixSeries, error) {
	baseURL := uc.promCfg.GetBaseURL()
	values := url.Values{}
	values.Set("query", expr)
	values.Set("start", strconv.FormatInt(start.Unix(), 10))
	values.Set("end", strconv.FormatInt(end.Unix(), 10))
	values.Set("step", strconv.FormatInt(int64(step/time.Second), 10))

	queryCtx, cancel := context.WithTimeout(ctx, time.Duration(uc.promCfg.GetQueryTimeoutSeconds())*time.Second)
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

	body, err := io.ReadAll(io.LimitReader(resp.Body, 2*1024*1024))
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
