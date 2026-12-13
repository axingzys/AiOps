package database

import (
	"encoding/json"
	"sort"
	"time"
)

const instancePerformanceArchiveRetention = 15 * 24 * time.Hour

type InstancePerformanceMetricSummary struct {
	Sum   float64 `json:"sum"`
	Peak  float64 `json:"peak"`
	Count uint64  `json:"count"`
}

type InstancePerformanceMinute struct {
	InstanceID   uint                                        `gorm:"primaryKey;autoIncrement:false"`
	TargetKey    string                                      `gorm:"type:char(64);primaryKey"`
	MinuteAt     time.Time                                   `gorm:"type:datetime(3);primaryKey;index:idx_db_perf_minute_retention"`
	SuccessCount uint64                                      `gorm:"not null"`
	FailedCount  uint64                                      `gorm:"not null"`
	BreakBefore  bool                                        `gorm:"not null;default:false"`
	Metrics      map[string]InstancePerformanceMetricSummary `gorm:"serializer:json;type:json"`
}

func (InstancePerformanceMinute) TableName() string { return "database_performance_minutes" }

func (m *InstancePerformanceMinute) AddSample(sample InstancePerformanceSample) error {
	m.BreakBefore = m.BreakBefore || sample.BreakBefore
	if sample.Status != InstancePerformanceOK {
		m.FailedCount++
		return nil
	}
	m.SuccessCount++
	if sample.Values == nil {
		return nil
	}
	encoded, err := json.Marshal(sample.Values)
	if err != nil {
		return err
	}
	var values map[string]float64
	if err := json.Unmarshal(encoded, &values); err != nil {
		return err
	}
	delete(values, "windowSeconds")
	for key, value := range values {
		m.addMetric(key, InstancePerformanceMetricSummary{Sum: value, Peak: value, Count: 1})
	}
	return nil
}

func (m *InstancePerformanceMinute) addMetric(key string, incoming InstancePerformanceMetricSummary) {
	if m.Metrics == nil {
		m.Metrics = make(map[string]InstancePerformanceMetricSummary)
	}
	current := m.Metrics[key]
	if current.Count == 0 || incoming.Peak > current.Peak {
		current.Peak = incoming.Peak
	}
	current.Sum += incoming.Sum
	current.Count += incoming.Count
	m.Metrics[key] = current
}

func (m *InstancePerformanceMinute) Merge(other InstancePerformanceMinute) {
	m.SuccessCount += other.SuccessCount
	m.FailedCount += other.FailedCount
	m.BreakBefore = m.BreakBefore || other.BreakBefore
	for key, value := range other.Metrics {
		m.addMetric(key, value)
	}
}

type InstancePerformanceTrendAggregate struct {
	Average     map[string]float64 `json:"average,omitempty"`
	Peak        map[string]float64 `json:"peak,omitempty"`
	SampleCount uint64             `json:"sampleCount"`
	FailedCount uint64             `json:"failedCount"`
}

func instancePerformanceArchivedSeries(minutes []InstancePerformanceMinute, raw []InstancePerformanceSample, from time.Time, width time.Duration) ([]InstancePerformancePoint, error) {
	buckets := make(map[time.Time]*InstancePerformanceMinute)
	bucketFor := func(at time.Time) *InstancePerformanceMinute {
		at = at.UTC().Truncate(width)
		if buckets[at] == nil {
			buckets[at] = &InstancePerformanceMinute{MinuteAt: at}
		}
		return buckets[at]
	}
	for _, minute := range minutes {
		bucketFor(minute.MinuteAt).Merge(minute)
	}
	for _, sample := range raw {
		if err := bucketFor(sample.SampledAt).AddSample(sample); err != nil {
			return nil, err
		}
	}
	times := make([]time.Time, 0, len(buckets))
	for at := range buckets {
		times = append(times, at)
	}
	sort.Slice(times, func(i, j int) bool { return times[i].Before(times[j]) })
	points := make([]InstancePerformancePoint, 0, len(times))
	for i, at := range times {
		bucket := buckets[at]
		if i > 0 && (at.Sub(times[i-1]) > width || bucket.BreakBefore) {
			gapAt := times[i-1].Add(at.Sub(times[i-1]) / 2)
			if gapAt.After(points[len(points)-1].At) {
				points = append(points, InstancePerformancePoint{At: gapAt})
			}
		}
		aggregate := &InstancePerformanceTrendAggregate{
			SampleCount: bucket.SuccessCount + bucket.FailedCount, FailedCount: bucket.FailedCount,
			Average: make(map[string]float64, len(bucket.Metrics)), Peak: make(map[string]float64, len(bucket.Metrics)),
		}
		for key, metric := range bucket.Metrics {
			if metric.Count > 0 {
				aggregate.Average[key] = metric.Sum / float64(metric.Count)
				aggregate.Peak[key] = metric.Peak
			}
		}
		if at.Before(from) {
			at = from
		}
		points = append(points, InstancePerformancePoint{At: at, Aggregate: aggregate})
	}
	return points, nil
}
