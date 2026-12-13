package database

import (
	"context"
	"os"
	"strings"
	"testing"
	"time"

	dbbiz "github.com/ydcloud-dy/opshub/internal/biz/database"
	"gorm.io/driver/mysql"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"
)

func TestArchiveExpiredPerformanceSamplesMySQL(t *testing.T) {
	dsn := os.Getenv("OPSHUB_PERF_ARCHIVE_TEST_DSN")
	if dsn == "" {
		t.Skip("set OPSHUB_PERF_ARCHIVE_TEST_DSN to a disposable MySQL schema")
	}
	db, err := gorm.Open(mysql.Open(dsn), &gorm.Config{Logger: logger.Default.LogMode(logger.Silent)})
	if err != nil {
		t.Fatal("connect to disposable MySQL schema failed")
	}
	if err := db.AutoMigrate(&dbbiz.InstancePerformanceSample{}, &dbbiz.InstancePerformanceMinute{}); err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	repo := NewInstancePerformanceRepo(db)
	now := time.Now().Truncate(time.Minute)
	cutoff, oldest := now.Add(-24*time.Hour), now.Add(-15*24*time.Hour)
	minute := cutoff.Add(-time.Minute)
	key, otherKey := strings.Repeat("a", 64), strings.Repeat("b", 64)
	qpsLow, qpsHigh := 10.0, 20.0
	rows := []dbbiz.InstancePerformanceSample{
		{InstanceID: 1, TargetKey: key, SampledAt: oldest.Add(-time.Second), Status: dbbiz.InstancePerformanceOK},
		{InstanceID: 1, TargetKey: key, SampledAt: minute.Add(time.Second), Status: dbbiz.InstancePerformanceOK, Values: &dbbiz.InstancePerformanceValues{QPS: &qpsLow}},
		{InstanceID: 1, TargetKey: key, SampledAt: minute.Add(11 * time.Second), Status: dbbiz.InstancePerformanceOK, Values: &dbbiz.InstancePerformanceValues{QPS: &qpsHigh}},
		{InstanceID: 1, TargetKey: key, SampledAt: minute.Add(21 * time.Second), Status: "unreachable"},
		{InstanceID: 1, TargetKey: otherKey, SampledAt: minute.Add(21 * time.Second), Status: dbbiz.InstancePerformanceOK},
		{InstanceID: 1, TargetKey: key, SampledAt: cutoff, Status: dbbiz.InstancePerformanceOK, Values: &dbbiz.InstancePerformanceValues{QPS: &qpsHigh}},
	}
	if err := db.Create(&rows).Error; err != nil {
		t.Fatal(err)
	}
	expired := dbbiz.InstancePerformanceMinute{InstanceID: 1, TargetKey: key, MinuteAt: oldest.Add(-time.Minute), SuccessCount: 1}
	if err := db.Create(&expired).Error; err != nil {
		t.Fatal(err)
	}
	for i := 0; i < 5; i++ {
		// Split a minute across transactions and retry after all rows have moved.
		if _, err := repo.ArchiveExpiredSamples(ctx, cutoff, oldest, 2); err != nil {
			t.Fatal(err)
		}
	}
	archive, raw, err := repo.ArchivedTrend(ctx, 1, key, oldest.Add(-time.Hour), now)
	if err != nil {
		t.Fatal(err)
	}
	if len(raw) != 1 || !raw[0].SampledAt.Equal(cutoff) || len(archive) != 1 || !archive[0].MinuteAt.Equal(minute) {
		t.Fatalf("unexpected retention, got %d raw and %d minutes", len(raw), len(archive))
	}
	if archive[0].SuccessCount != 2 || archive[0].FailedCount != 1 || archive[0].Metrics["qps"] != (dbbiz.InstancePerformanceMetricSummary{Sum: 30, Peak: 20, Count: 2}) {
		t.Fatalf("unexpected summary: %+v", archive[0])
	}
	other, _, err := repo.ArchivedTrend(ctx, 1, otherKey, oldest, now)
	if err != nil || len(other) != 1 || other[0].SuccessCount != 1 {
		t.Fatalf("target identity must separate minute buckets: %+v, %v", other, err)
	}
}
