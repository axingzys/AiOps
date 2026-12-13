package server

import (
	"encoding/json"
	"testing"
	"time"

	"github.com/ydcloud-dy/opshub/plugins/nginx/model"
)

func TestAggregationAccumulatorClassifiesAndBuckets(t *testing.T) {
	acc := &aggregationAccumulator{
		hourly: make(map[string]*aggBucket),
		daily:  make(map[string]*aggBucket),
	}
	ts := time.Date(2026, 5, 16, 9, 30, 0, 0, time.Local)

	acc.add(3, model.NginxAccessLog{
		Timestamp:     ts,
		RemoteAddr:    "1.1.1.1",
		URI:           "/",
		Method:        "GET",
		Status:        200,
		BodyBytesSent: 100,
		RequestTime:   0.2,
		RequestType:   "page",
		HTTPReferer:   "-",
		Country:       "CN",
		Browser:       "Chrome",
		DeviceType:    "desktop",
	})
	acc.add(3, model.NginxAccessLog{
		Timestamp:     ts.Add(10 * time.Minute),
		RemoteAddr:    "1.1.1.1",
		URI:           "/assets/app.js",
		Method:        "GET",
		Status:        200,
		BodyBytesSent: 50,
		RequestTime:   0.1,
		RequestType:   "static",
		HTTPReferer:   "https://example.com",
		Country:       "CN",
		Browser:       "Chrome",
		DeviceType:    "desktop",
	})

	if acc.total != 2 {
		t.Fatalf("unexpected total: %d", acc.total)
	}
	if len(acc.hourly) != 1 || len(acc.daily) != 1 {
		t.Fatalf("unexpected buckets: hourly=%d daily=%d", len(acc.hourly), len(acc.daily))
	}
	day := acc.daily["2026-05-16"]
	if day == nil {
		t.Fatal("expected daily bucket")
	}
	if day.totalRequests != 2 || day.pvCount != 1 || len(day.uniqueIPs) != 1 {
		t.Fatalf("unexpected daily counts: requests=%d pv=%d ips=%d", day.totalRequests, day.pvCount, len(day.uniqueIPs))
	}
	if day.totalBandwidth != 150 {
		t.Fatalf("unexpected bandwidth: %d", day.totalBandwidth)
	}
}

func TestMarshalTopCounterSortsAndLimits(t *testing.T) {
	raw := marshalTopCounter(map[string]int64{
		"/b": 3,
		"/a": 3,
		"/c": 1,
	}, "uri", 2)

	var items []map[string]interface{}
	if err := json.Unmarshal([]byte(raw), &items); err != nil {
		t.Fatalf("invalid top json: %v", err)
	}
	if len(items) != 2 {
		t.Fatalf("unexpected top item count: %d", len(items))
	}
	if items[0]["uri"] != "/a" || items[1]["uri"] != "/b" {
		t.Fatalf("unexpected sort order: %#v", items)
	}
}

func TestChooseAggregationSourceTable(t *testing.T) {
	cases := []struct {
		name       string
		factRows   int64
		legacyRows int64
		want       string
	}{
		{name: "facts cover range", factRows: 10, legacyRows: 10, want: "nginx_fact_access_logs"},
		{name: "facts ahead", factRows: 12, legacyRows: 10, want: "nginx_fact_access_logs"},
		{name: "legacy has old-only rows", factRows: 3, legacyRows: 10, want: "nginx_access_logs"},
		{name: "no facts", factRows: 0, legacyRows: 10, want: "nginx_access_logs"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := chooseAggregationSourceTable(tc.factRows, tc.legacyRows); got != tc.want {
				t.Fatalf("unexpected source table: got %q want %q", got, tc.want)
			}
		})
	}
}

func TestParseAggregationRangeUsesInclusiveEndDate(t *testing.T) {
	start, end, err := parseAggregationRange(aggregationRebuildRequest{
		StartDate: "2026-05-15",
		EndDate:   "2026-05-16",
	})
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if start.Format("2006-01-02 15:04:05") != "2026-05-15 00:00:00" {
		t.Fatalf("unexpected start: %s", start)
	}
	if end.Format("2006-01-02 15:04:05") != "2026-05-17 00:00:00" {
		t.Fatalf("unexpected end: %s", end)
	}
}

func TestDailyRebuildPlanForHourlyPlanExpandsToWholeDays(t *testing.T) {
	plan := aggregationRebuildPlan{
		sourceID:  2,
		startTime: time.Date(2026, 5, 30, 17, 0, 0, 0, time.Local),
		endTime:   time.Date(2026, 5, 30, 18, 0, 0, 0, time.Local),
	}

	dailyPlan := dailyRebuildPlanForHourlyPlan(plan)
	if dailyPlan.sourceID != plan.sourceID {
		t.Fatalf("unexpected source id: %d", dailyPlan.sourceID)
	}
	if dailyPlan.startTime.Format("2006-01-02 15:04:05") != "2026-05-30 00:00:00" {
		t.Fatalf("unexpected daily start: %s", dailyPlan.startTime)
	}
	if dailyPlan.endTime.Format("2006-01-02 15:04:05") != "2026-05-31 00:00:00" {
		t.Fatalf("unexpected daily end: %s", dailyPlan.endTime)
	}
}
