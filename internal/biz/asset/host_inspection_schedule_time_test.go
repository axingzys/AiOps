package asset

import (
	"testing"
	"time"
)

func TestBuildHostInspectionScheduleCronExprDaily(t *testing.T) {
	req := HostInspectionScheduleRequest{
		ScheduleType: HostInspectionScheduleTypeDaily,
		ScheduleTime: "09:30",
		Timezone:     "Asia/Shanghai",
	}
	expr, err := BuildHostInspectionScheduleCronExpr(req)
	if err != nil {
		t.Fatalf("BuildHostInspectionScheduleCronExpr() error = %v", err)
	}
	if expr != "30 9 * * *" {
		t.Fatalf("expr = %q, want %q", expr, "30 9 * * *")
	}
}

func TestBuildHostInspectionScheduleCronExprWeekly(t *testing.T) {
	req := HostInspectionScheduleRequest{
		ScheduleType: HostInspectionScheduleTypeWeekly,
		ScheduleTime: "21:05",
		Weekdays:     []int{1, 3, 5},
		Timezone:     "Asia/Shanghai",
	}
	expr, err := BuildHostInspectionScheduleCronExpr(req)
	if err != nil {
		t.Fatalf("BuildHostInspectionScheduleCronExpr() error = %v", err)
	}
	if expr != "5 21 * * 1,3,5" {
		t.Fatalf("expr = %q, want %q", expr, "5 21 * * 1,3,5")
	}
}

func TestBuildHostInspectionScheduleCronExprRejectsInvalidTime(t *testing.T) {
	req := HostInspectionScheduleRequest{
		ScheduleType: HostInspectionScheduleTypeDaily,
		ScheduleTime: "25:00",
	}
	if _, err := BuildHostInspectionScheduleCronExpr(req); err == nil {
		t.Fatalf("expected invalid time error")
	}
}

func TestNextHostInspectionScheduleRunAt(t *testing.T) {
	loc, err := time.LoadLocation("Asia/Shanghai")
	if err != nil {
		t.Fatalf("LoadLocation() error = %v", err)
	}
	schedule := &HostInspectionSchedule{
		ScheduleType: HostInspectionScheduleTypeDaily,
		CronExpr:     "30 9 * * *",
		Timezone:     "Asia/Shanghai",
	}
	from := time.Date(2026, 6, 25, 9, 0, 0, 0, loc)
	next, err := NextHostInspectionScheduleRunAt(schedule, from)
	if err != nil {
		t.Fatalf("NextHostInspectionScheduleRunAt() error = %v", err)
	}
	want := time.Date(2026, 6, 25, 9, 30, 0, 0, loc)
	if !next.Equal(want) {
		t.Fatalf("next = %s, want %s", next, want)
	}
}

func TestNextHostInspectionScheduleRunAtStoresUTCInstant(t *testing.T) {
	loc, err := time.LoadLocation("Asia/Shanghai")
	if err != nil {
		t.Fatalf("LoadLocation() error = %v", err)
	}
	schedule := &HostInspectionSchedule{
		ScheduleType: HostInspectionScheduleTypeDaily,
		CronExpr:     "0 2 * * *",
		Timezone:     "Asia/Shanghai",
	}
	from := time.Date(2026, 6, 25, 1, 0, 0, 0, loc)
	next, err := NextHostInspectionScheduleRunAt(schedule, from)
	if err != nil {
		t.Fatalf("NextHostInspectionScheduleRunAt() error = %v", err)
	}
	want := time.Date(2026, 6, 24, 18, 0, 0, 0, time.UTC)
	if !next.Equal(want) {
		t.Fatalf("next = %s, want UTC instant %s", next, want)
	}
	if next.Location() != time.UTC {
		t.Fatalf("next location = %s, want UTC", next.Location())
	}
}

func TestNextHostInspectionScheduleRunAtRejectsInvalidCron(t *testing.T) {
	schedule := &HostInspectionSchedule{
		CronExpr: "bad cron",
		Timezone: "Asia/Shanghai",
	}
	if _, err := NextHostInspectionScheduleRunAt(schedule, time.Now()); err == nil {
		t.Fatalf("expected invalid cron error")
	}
}
