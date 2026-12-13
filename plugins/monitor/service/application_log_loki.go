package service

import (
	"bytes"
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

	"github.com/ydcloud-dy/opshub/plugins/monitor/model"
)

type ApplicationLogLoki struct {
	base       string
	client     *http.Client
	historical bool
}

// History remains under the same application's access controls while live rule
// and incident queries continue to address their existing Loki tenant.
func (l *ApplicationLogLoki) Historical() *ApplicationLogLoki {
	copy := *l
	copy.historical = true
	return &copy
}

func NewApplicationLogLoki() *ApplicationLogLoki {
	base := strings.TrimRight(os.Getenv("OPSHUB_APPLICATION_LOGS_LOKI_URL"), "/")
	if base == "" {
		base = "http://application-logs-loki:3100"
	}
	return &ApplicationLogLoki{base: base, client: &http.Client{Timeout: 12 * time.Second, Transport: &http.Transport{Proxy: nil, MaxIdleConnsPerHost: 12}, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}}
}
func (l *ApplicationLogLoki) request(ctx context.Context, id uint, method, path string, query url.Values, body io.Reader, contentType string) (*http.Response, error) {
	endpoint, err := url.Parse(l.base + path)
	if err != nil || endpoint.Host == "" || (endpoint.Scheme != "http" && endpoint.Scheme != "https") {
		return nil, errors.New("日志存储地址配置无效")
	}
	endpoint.RawQuery = query.Encode()
	req, err := http.NewRequestWithContext(ctx, method, endpoint.String(), body)
	if err != nil {
		return nil, err
	}
	tenant := fmt.Sprintf("opshub-app-source-%d", id)
	if l.historical {
		tenant += "-history"
	}
	req.Header.Set("X-Scope-OrgID", tenant)
	if contentType != "" {
		req.Header.Set("Content-Type", contentType)
	}
	return l.client.Do(req)
}
func (l *ApplicationLogLoki) Push(ctx context.Context, id uint, body io.Reader, contentType string) error {
	resp, err := l.request(ctx, id, "POST", "/loki/api/v1/push", nil, body, contentType)
	if err != nil {
		return errors.New("日志存储暂时不可用")
	}
	defer resp.Body.Close()
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return errors.New("日志存储未接受本批记录，请检查时间、行大小和采集配置")
	}
	io.Copy(io.Discard, io.LimitReader(resp.Body, 4096))
	return nil
}
func logQueryExpression(r model.ApplicationLogRule) string {
	selector := `{job="opshub_application"`
	if r.Level != "" {
		selector += `,level=` + strconv.Quote(r.Level)
	}
	selector += `}`
	if r.Pattern != "" {
		op := " |= "
		if r.Regex {
			op = " |~ "
		}
		selector += op + strconv.Quote(r.Pattern)
	}
	if r.Exclude != "" {
		selector += ` != ` + strconv.Quote(r.Exclude)
	}
	return selector
}
func (l *ApplicationLogLoki) Count(ctx context.Context, id uint, r model.ApplicationLogRule, at time.Time, window int) (int64, error) {
	q := url.Values{"query": {fmt.Sprintf("sum(count_over_time(%s[%ds]))", logQueryExpression(r), window)}, "time": {strconv.FormatInt(at.UnixNano(), 10)}}
	resp, err := l.request(ctx, id, "GET", "/loki/api/v1/query", q, nil, "")
	if err != nil {
		return 0, errors.New("日志计数查询失败")
	}
	defer resp.Body.Close()
	if resp.StatusCode != 200 {
		return 0, errors.New("日志计数查询不可用")
	}
	var out struct {
		Status string `json:"status"`
		Data   struct {
			ResultType string `json:"resultType"`
			Result     []struct {
				Value []json.RawMessage `json:"value"`
			} `json:"result"`
		} `json:"data"`
	}
	if json.NewDecoder(io.LimitReader(resp.Body, 1<<20)).Decode(&out) != nil || out.Status != "success" || out.Data.ResultType != "vector" {
		return 0, errors.New("日志计数结果无效")
	}
	if len(out.Data.Result) == 0 {
		return 0, nil
	}
	var total int64
	for _, row := range out.Data.Result {
		if len(row.Value) != 2 {
			return 0, errors.New("日志计数结果不完整")
		}
		var s string
		if json.Unmarshal(row.Value[1], &s) != nil {
			return 0, errors.New("日志计数格式无效")
		}
		v, e := strconv.ParseFloat(s, 64)
		if e != nil || math.IsNaN(v) || math.IsInf(v, 0) || v < 0 || v > 1e12 {
			return 0, errors.New("日志计数超出范围")
		}
		total += int64(v)
	}
	return total, nil
}
func (l *ApplicationLogLoki) Lines(ctx context.Context, id uint, r model.ApplicationLogRule, start, end time.Time, limit int) ([]model.ApplicationLogLine, bool, error) {
	if limit < 1 || limit > 500 {
		limit = 200
	}
	q := url.Values{"query": {logQueryExpression(r)}, "start": {strconv.FormatInt(start.UnixNano(), 10)}, "end": {strconv.FormatInt(end.UnixNano(), 10)}, "limit": {strconv.Itoa(limit + 1)}, "direction": {"backward"}}
	resp, err := l.request(ctx, id, "GET", "/loki/api/v1/query_range", q, nil, "")
	if err != nil {
		return nil, false, errors.New("日志查询失败")
	}
	defer resp.Body.Close()
	if resp.StatusCode != 200 {
		return nil, false, errors.New("日志存储查询不可用")
	}
	var out struct {
		Status string `json:"status"`
		Data   struct {
			ResultType string `json:"resultType"`
			Result     []struct {
				Stream map[string]string `json:"stream"`
				Values [][]string        `json:"values"`
			} `json:"result"`
		} `json:"data"`
	}
	if json.NewDecoder(io.LimitReader(resp.Body, 24<<20)).Decode(&out) != nil || out.Status != "success" || out.Data.ResultType != "streams" {
		return nil, false, errors.New("日志查询结果无效")
	}
	lines := []model.ApplicationLogLine{}
	for _, stream := range out.Data.Result {
		for _, v := range stream.Values {
			if len(v) != 2 {
				continue
			}
			ns, err := strconv.ParseInt(v[0], 10, 64)
			if err != nil {
				continue
			}
			labels := map[string]string{}
			for _, key := range []string{"application", "host", "level", "filename", "job"} {
				if val := stream.Stream[key]; val != "" {
					labels[key] = val
				}
			}
			lines = append(lines, model.ApplicationLogLine{Timestamp: time.Unix(0, ns).UTC().Format(time.RFC3339Nano), Level: stream.Stream["level"], Message: RedactApplicationLog(v[1]), Labels: labels})
		}
	}
	sort.SliceStable(lines, func(i, j int) bool {
		a, _ := time.Parse(time.RFC3339Nano, lines[i].Timestamp)
		b, _ := time.Parse(time.RFC3339Nano, lines[j].Timestamp)
		return a.After(b)
	})
	more := len(lines) > limit
	if more {
		lines = lines[:limit]
	}
	return lines, more, nil
}

// Marshal only small sanitized evidence; raw log bodies stay in Loki.
func applicationLogSamplesJSON(lines []model.ApplicationLogLine) []byte {
	raw, _ := json.Marshal(lines)
	return bytes.TrimSpace(raw)
}
