package main

import (
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/ydcloud-dy/opshub/pkg/agentlogs"
)

func TestApplicationLogBackfillPreservesTimestampAndRecordBoundaries(t *testing.T) {
	first := "2026-11-27 14:00:00.123 [test] WARN message\njava.lang.IllegalStateException: test\n password=private\n"
	log := "historical line without a timestamp\n" + first
	for i := 0; i < 200; i++ {
		log += fmt.Sprintf("2026-11-27 14:01:%02d.000 [test] WARN sample-%d\n", i%60, i)
	}
	log += "2026-11-27 14:10:00.000 [test] WARN after the requested window\n"
	tz := time.FixedZone("Asia/Shanghai", 8*3600)
	start := time.Date(2026, 11, 27, 14, 0, 0, 0, tz)
	task := agentlogs.BackfillTask{StartAt: start, EndAt: start.Add(10 * time.Minute)}
	firstBatch, err := readApplicationLogBackfillBatch(strings.NewReader(log), task, "log_warn.log", "snapshot", int64(len(log)), 0, false)
	if err != nil {
		t.Fatal(err)
	}
	if firstBatch.Done || firstBatch.NextOffset <= 0 || firstBatch.Skipped != 1 {
		t.Fatalf("first batch did not preserve the offset or skip undated data: %+v", firstBatch)
	}
	initial := firstBatch.Entries[0]
	if initial.Timestamp != start.Add(123*time.Millisecond).UnixNano() || initial.Level != "WARN" ||
		!strings.Contains(initial.Message, "IllegalStateException") || strings.Contains(initial.Message, "private") {
		t.Fatalf("original time, stack or redaction lost: %+v", initial)
	}
	resumed, err := readApplicationLogBackfillBatch(strings.NewReader(log[firstBatch.NextOffset:]), task, "log_warn.log", "snapshot",
		int64(len(log)), firstBatch.NextOffset, false)
	if err != nil {
		t.Fatal(err)
	}
	if !resumed.Done || len(firstBatch.Entries)+len(resumed.Entries) != 201 {
		t.Fatalf("resumed batch lost or repeated entries: %d + %d, done=%v", len(firstBatch.Entries), len(resumed.Entries), resumed.Done)
	}
}
