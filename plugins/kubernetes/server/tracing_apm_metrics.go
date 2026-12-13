package server

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math"
	"net/http"
	"net/url"
	"os"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/prometheus/common/model"
)

const (
	apmJob            = "opshub_apm_spans"
	apmScrapeLookback = 90 * time.Second
)

// Only the server constructs the PromQL. Keep both identity labels in every
// selector, before aggregation. The query API never accepts a datasource URL.
type apmQuery struct {
	view, namespace, clusterUID, service, serviceGroup, search, sort, order string
	start, end                                                              time.Time
	page, pageSize                                                          int
	entityName                                                              string
	depth                                                                   int
}

func (q apmQuery) entityLabel() string {
	switch q.view {
	case "endpoints":
		return "endpoint"
	case "instances":
		return "service_instance"
	default:
		return ""
	}
}

func (q apmQuery) labels() string {
	scope := "service"
	if q.view == "endpoints" {
		scope = "endpoint"
	}
	if q.view == "instances" {
		scope = "instance"
	}
	if q.browser() {
		scope = "browser"
	}
	labels := fmt.Sprintf("job=%q,scope=%q,cluster_uid=%q,namespace=%q", q.job(), scope, q.clusterUID, q.namespace)
	if q.service != "" {
		labels += fmt.Sprintf(",service=%q,service_group=%q", q.service, q.serviceGroup)
	}
	if q.entityName != "" {
		labels += fmt.Sprintf(",%s=%q", q.entityLabel(), q.entityName)
	}
	return labels
}

func (q apmQuery) browser() bool {
	return q.view == "browser" || q.view == "browser-services"
}

func (q apmQuery) job() string {
	if q.browser() {
		return "opshub_apm_browser"
	}
	if q.view == "topology" {
		return "opshub_apm_graph"
	}
	return apmJob
}

func (q apmQuery) targetLabels() string {
	labels := fmt.Sprintf("job=%q,apm_cluster_uid=%q,apm_namespace=%q", q.job(), q.clusterUID, q.namespace)
	if q.service != "" && q.job() == apmJob {
		labels += fmt.Sprintf(",apm_service=%q", q.service)
	}
	return labels
}

func (q apmQuery) previousScrape(duration string) string {
	lookback := fmt.Sprintf("%ds", apmScrapeLookback/time.Second)
	return fmt.Sprintf(`last_over_time(up{%s}[%s] offset %s) == 1`, q.targetLabels(), lookback, duration)
}

// After a successful scrape where the series was missing or zero, include
// the first observation. Otherwise increase handles the baseline and resets.
func apmCounterIncrease(selector, duration, previousScrape string) string {
	interval := fmt.Sprintf(`%s[%s]`, selector, duration)
	lookback := fmt.Sprintf("%ds", apmScrapeLookback/time.Second)
	previous := fmt.Sprintf(`(last_over_time(%s[%s] offset %s) > 0)`, selector, lookback, duration)
	first := fmt.Sprintf(`(((last_over_time(%[1]s) unless %[2]s) unless (resets(%[1]s) > 0)) and on (job,instance,apm_cluster_uid,apm_namespace,apm_service) (%[3]s))`, interval, previous, previousScrape)
	return fmt.Sprintf(`%s or increase(%s)`, first, interval)
}

// Get counts, duration sums and cumulative buckets in one upstream request.
// Compute the increase before summing across Collector targets.
func (q apmQuery) expression(window time.Duration) string {
	keys := "service,service_group"
	if label := q.entityLabel(); label != "" {
		keys += "," + label
	}
	labels := q.labels()
	duration := fmt.Sprintf("%dms", max(int64(1), window.Milliseconds()))
	previousScrape := q.previousScrape(duration)
	stat := func(name, metric, keys string) string {
		selector := fmt.Sprintf(`%s{%s}`, metric, labels)
		return fmt.Sprintf(`label_replace(sum by (%s) (%s), "apm_stat", "%s", "", "")`, keys, apmCounterIncrease(selector, duration, previousScrape), name)
	}
	result := []string{
		stat("count", "opshub_apm_calls_total", keys+",outcome"),
		stat("sum", "opshub_apm_duration_milliseconds_sum", keys),
	}
	if q.view != "instances" {
		result = append(result, stat("bucket", "opshub_apm_duration_milliseconds_bucket", keys+",outcome,le"))
	}
	return strings.Join(result, " or ")
}

var apmHTTPClient = &http.Client{
	Timeout:       8 * time.Second,
	CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
}

func apmPrometheus(ctx context.Context, api string, values url.Values) ([]model.SampleStream, error) {
	base := os.Getenv("OPSHUB_MONITORING_PROMETHEUS_BASE_URL")
	if base == "" {
		base = "http://prometheus:9090"
	}
	u, err := url.Parse(base)
	if err != nil || u.Host == "" || (u.Scheme != "http" && u.Scheme != "https") || u.User != nil || u.RawQuery != "" || u.Fragment != "" {
		return nil, errors.New("invalid APM Prometheus source")
	}
	u.Path = strings.TrimRight(u.Path, "/") + "/api/v1/" + api
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, u.String(), strings.NewReader(values.Encode()))
	if err != nil {
		return nil, err
	}
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	resp, err := apmHTTPClient.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("prometheus status %d", resp.StatusCode)
	}
	const maxBody = 12 << 20
	body, err := io.ReadAll(io.LimitReader(resp.Body, maxBody+1))
	if err != nil || len(body) > maxBody {
		return nil, errors.New("invalid or oversized Prometheus response")
	}
	var reply struct {
		Status string
		Data   struct {
			ResultType string
			Result     json.RawMessage
		}
	}
	if json.Unmarshal(body, &reply) != nil || reply.Status != "success" {
		return nil, errors.New("invalid Prometheus response")
	}
	if api == "query_range" && reply.Data.ResultType == "matrix" {
		var matrix []model.SampleStream
		err := json.Unmarshal(reply.Data.Result, &matrix)
		return matrix, err
	}
	if api != "query" || reply.Data.ResultType != "vector" {
		return nil, errors.New("unexpected Prometheus result type")
	}
	var vector model.Vector
	if err := json.Unmarshal(reply.Data.Result, &vector); err != nil {
		return nil, err
	}
	matrix := make([]model.SampleStream, 0, len(vector))
	for _, s := range vector {
		if s == nil {
			return nil, errors.New("invalid Prometheus sample")
		}
		matrix = append(matrix, model.SampleStream{Metric: s.Metric, Values: []model.SamplePair{{Timestamp: s.Timestamp, Value: s.Value}}})
	}
	return matrix, nil
}

type apmRow struct {
	Name             string   `json:"name"`
	ServiceNamespace string   `json:"serviceNamespace"`
	Requests         *float64 `json:"requests"`
	RPM              *float64 `json:"rpm"`
	FailedRequests   *float64 `json:"failedRequests"`
	ErrorRate        *float64 `json:"errorRate"`
	SuccessRate      *float64 `json:"successRate"`
	AvgMs            *float64 `json:"avgMs"`
	P50Ms            *float64 `json:"p50Ms"`
	P75Ms            *float64 `json:"p75Ms"`
	P90Ms            *float64 `json:"p90Ms"`
	P95Ms            *float64 `json:"p95Ms"`
	P99Ms            *float64 `json:"p99Ms"`
	Apdex            *float64 `json:"apdex"`
}

type apmTrend struct {
	Time time.Time `json:"time"`
	apmRow
}

type apmEntity struct{ Name, Group string }
type apmObservation struct {
	count, failed, sum      float64
	sawCount, sawSum        bool
	buckets, successBuckets map[float64]float64
}

func apmNumber(n float64) *float64 {
	if math.IsNaN(n) || math.IsInf(n, 0) {
		return nil
	}
	return &n
}

func (a *apmObservation) add(metric model.Metric, value float64) {
	if math.IsNaN(value) || math.IsInf(value, 0) || value < 0 {
		return
	}
	switch metric["apm_stat"] {
	case "count":
		a.sawCount = true
		a.count += value
		if metric["outcome"] == "error" {
			a.failed += value
		}
	case "sum":
		a.sawSum = true
		a.sum += value
	case "bucket":
		le, err := strconv.ParseFloat(string(metric["le"]), 64)
		if err != nil || math.IsNaN(le) || le < 0 {
			return
		}
		if a.buckets == nil {
			a.buckets = make(map[float64]float64)
			a.successBuckets = make(map[float64]float64)
		}
		a.buckets[le] += value
		if metric["outcome"] == "ok" {
			a.successBuckets[le] += value
		}
	}
}

func (a *apmObservation) row(entity apmEntity, window time.Duration) apmRow {
	row := apmRow{Name: entity.Name, ServiceNamespace: entity.Group}
	if !a.sawCount {
		return row
	}
	row.Requests = apmNumber(a.count)
	row.RPM = apmNumber(a.count / window.Minutes())
	row.FailedRequests = apmNumber(a.failed)
	if a.count <= 0 {
		return row
	}
	errorRate := 100 * (a.failed / a.count)
	row.ErrorRate = apmNumber(errorRate)
	row.SuccessRate = apmNumber(100 - errorRate)
	if a.sawSum {
		row.AvgMs = apmNumber(a.sum / a.count)
	}
	if _, ok := a.buckets[500]; ok {
		if _, ok := a.buckets[2000]; ok {
			row.Apdex = apmNumber(math.Min(1, (a.successBuckets[500]+a.successBuckets[2000])/(2*a.count)))
		}
	}
	// Match classic histogram interpolation. If the rank is in +Inf,
	// report the last finite bound, as histogram_quantile does.
	total := a.buckets[math.Inf(1)]
	if total <= 0 {
		return row
	}
	bounds := make([]float64, 0, len(a.buckets))
	for le := range a.buckets {
		if !math.IsInf(le, 1) {
			bounds = append(bounds, le)
		}
	}
	sort.Float64s(bounds)
	for _, p := range []struct {
		fraction float64
		target   **float64
	}{{.50, &row.P50Ms}, {.75, &row.P75Ms}, {.90, &row.P90Ms}, {.95, &row.P95Ms}, {.99, &row.P99Ms}} {
		rank := p.fraction * total
		prevBound, prevCount := 0.0, 0.0
		for _, le := range bounds {
			count := a.buckets[le]
			if count >= rank && count > prevCount {
				*p.target = apmNumber(prevBound + (le-prevBound)*(rank-prevCount)/(count-prevCount))
				break
			}
			prevCount, prevBound = count, le
		}
		if *p.target == nil && len(bounds) > 0 {
			*p.target = apmNumber(bounds[len(bounds)-1])
		}
	}
	return row
}

func (q apmQuery) entity(metric model.Metric) apmEntity {
	name := metric["service"]
	if label := q.entityLabel(); label != "" {
		name = metric[model.LabelName(label)]
	}
	return apmEntity{string(name), string(metric["service_group"])}
}

func (q apmQuery) rows(series []model.SampleStream) []apmRow {
	byName := make(map[apmEntity]*apmObservation)
	for _, s := range series {
		key := q.entity(s.Metric)
		if key.Name == "" || len(s.Values) != 1 {
			continue
		}
		if q.search != "" && !strings.Contains(strings.ToLower(key.Name), strings.ToLower(q.search)) {
			continue
		}
		if byName[key] == nil {
			byName[key] = &apmObservation{}
		}
		byName[key].add(s.Metric, float64(s.Values[0].Value))
	}
	rows := make([]apmRow, 0, len(byName))
	for key, a := range byName {
		if a.sawCount {
			rows = append(rows, a.row(key, q.end.Sub(q.start)))
		}
	}
	sortAPMRows(rows, q.sort, q.order)
	return rows
}

func sortAPMRows(rows []apmRow, key, order string) {
	sort.Slice(rows, func(i, j int) bool {
		left, right := rows[i], rows[j]
		l, r := apmOrderValue(left, key), apmOrderValue(right, key)
		if (l == nil) != (r == nil) {
			return r == nil
		}
		if l != nil && *l != *r {
			if order == "asc" {
				return *l < *r
			}
			return *l > *r
		}
		if left.Name != right.Name {
			return left.Name < right.Name
		}
		return left.ServiceNamespace < right.ServiceNamespace
	})
}

// The overview reuses the same observed set as the paged instance list.
// Sort the entire set for each ranking before limiting it.
func apmInstanceRankings(rows []apmRow, limit int) map[string][]apmRow {
	rankings := make(map[string][]apmRow, 3)
	for _, key := range []string{"rpm", "avgMs", "successRate"} {
		ranked := make([]apmRow, 0, len(rows))
		for _, row := range rows {
			if apmOrderValue(row, key) != nil {
				ranked = append(ranked, row)
			}
		}
		order := "desc"
		if key == "successRate" {
			order = "asc"
		}
		sortAPMRows(ranked, key, order)
		rankings[key] = ranked[:min(len(ranked), limit)]
	}
	return rankings
}

func apmOrderValue(r apmRow, sort string) *float64 {
	switch sort {
	case "avgMs":
		return r.AvgMs
	case "errorRate":
		return r.ErrorRate
	case "failedRequests":
		return r.FailedRequests
	case "successRate":
		return r.SuccessRate
	case "p95Ms":
		return r.P95Ms
	case "apdex":
		return r.Apdex
	default:
		return r.RPM
	}
}

func (q apmQuery) trendParams() (time.Duration, time.Duration, time.Time) {
	span := q.end.Sub(q.start)
	step := max(15*time.Second, ((span/160+(15*time.Second-1))/(15*time.Second))*15*time.Second)
	window := min(span, max(time.Minute, step))
	return step, window, q.start.Add(window)
}

func (q apmQuery) trends(ctx context.Context) ([]apmTrend, error) {
	step, window, start := q.trendParams()
	series, err := apmPrometheus(ctx, "query_range", url.Values{"query": {q.expression(window)}, "start": {start.Format(time.RFC3339Nano)}, "end": {q.end.Format(time.RFC3339Nano)}, "step": {strconv.FormatInt(int64(step/time.Second), 10)}})
	if err != nil {
		return nil, err
	}
	points := map[int64]*apmObservation{}
	for _, s := range series {
		for _, v := range s.Values {
			t := int64(v.Timestamp)
			if points[t] == nil {
				points[t] = &apmObservation{}
			}
			points[t].add(s.Metric, float64(v.Value))
		}
	}
	out := make([]apmTrend, 0, len(points))
	entity := q.service
	if q.entityName != "" {
		entity = q.entityName
	}
	for t := start; t.Compare(q.end) <= 0; t = t.Add(step) {
		a := points[t.UnixMilli()]
		if a == nil {
			a = &apmObservation{}
		}
		out = append(out, apmTrend{Time: t, apmRow: a.row(apmEntity{entity, q.serviceGroup}, window)})
	}
	return out, nil
}
