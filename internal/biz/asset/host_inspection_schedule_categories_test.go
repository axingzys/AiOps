package asset

import (
	"context"
	"encoding/json"
	"slices"
	"testing"
	"time"

	"github.com/ydcloud-dy/opshub/internal/conf"
)

type scheduleCategoriesTestRepo struct {
	*fakeScheduleInspectionRepo
	HostInspectionTemplateRepo
}

func TestInspectionAutoScheduleStillRequiresMonitorProvider(t *testing.T) {
	repo := newFakeScheduleInspectionRepo()
	hosts := newFakeScheduleHostRepo()
	hosts.hosts[1] = newScheduleTestHost(1, "host-a", "10.0.0.1")
	uc := &HostInspectionUseCase{repo: repo, hostRepo: hosts}
	_, err := uc.CreateScheduledBatchInspection(context.Background(), 1, []*Host{hosts.hosts[1]}, 0, BatchRunHostInspectionRequest{MetricWindow: "24h"}, HostInspectionOperator{ID: 7})
	if err == nil || len(repo.batches) != 0 || len(repo.reports) != 0 {
		t.Fatal("missing automatic monitor dependency accepted a scheduled run")
	}
}

func newScheduleCategoriesTestRepo(t *testing.T) *scheduleCategoriesTestRepo {
	t.Helper()
	template := &HostInspectionTemplate{
		Name:           "Capacity",
		Version:        3,
		CategoriesJSON: `["disk","resource"]`,
		ThresholdsJSON: mustScheduleTestJSON(t, DefaultHostInspectionThresholds()),
		CreatedBy:      7,
	}
	template.ID = 41
	return &scheduleCategoriesTestRepo{
		fakeScheduleInspectionRepo: newFakeScheduleInspectionRepo(),
		HostInspectionTemplateRepo: &inspectionTemplateTestRepo{templates: map[uint]*HostInspectionTemplate{41: template}},
	}
}

func TestHostInspectionScheduleCategoriesRoundTrip(t *testing.T) {
	for _, tc := range []struct {
		name       string
		categories []string
	}{
		{name: "omitted"},
		{name: "empty", categories: []string{}},
		{name: "selected", categories: []string{"disk", "resource"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			repo := newScheduleCategoriesTestRepo(t)
			hostRepo := newFakeScheduleHostRepo()
			inspectionUC := &HostInspectionUseCase{repo: repo, hostRepo: hostRepo}
			uc := NewHostInspectionScheduleUseCase(repo, hostRepo, inspectionUC, conf.HostInspectionConfig{}, nil)
			ctx := context.Background()
			created, err := uc.CreateSchedule(ctx, HostInspectionScheduleRequest{
				Name:           "Category regression",
				TemplateID:     41,
				Categories:     tc.categories,
				HostIDs:        []uint{1},
				ScheduleType:   HostInspectionScheduleTypeDaily,
				ScheduleTime:   "02:00",
				NotifyStatuses: []string{HostInspectionStatusFailed},
			}, HostInspectionOperator{ID: 7, Username: "admin"})
			if err != nil {
				t.Fatal(err)
			}
			loaded, err := uc.GetSchedule(ctx, created.ID, 7)
			if err != nil {
				t.Fatal(err)
			}
			listed, total, err := uc.ListSchedules(ctx, HostInspectionScheduleQuery{CreatedBy: 7})
			if err != nil || total != 1 || len(listed) != 1 {
				t.Fatalf("ListSchedules() = %v, %d, %v", listed, total, err)
			}
			for _, vo := range []*HostInspectionScheduleVO{created, loaded, listed[0]} {
				if !slices.Equal(vo.Categories, tc.categories) {
					t.Fatalf("Categories = %v, want %v", vo.Categories, tc.categories)
				}
				if !slices.Equal(vo.NotifyStatuses, []string{HostInspectionStatusFailed}) {
					t.Fatalf("NotifyStatuses = %v, want [failed]", vo.NotifyStatuses)
				}
			}
		})
	}
}

func TestHostInspectionScheduleCategoriesExecution(t *testing.T) {
	for _, trigger := range []string{"run_now", "due"} {
		for _, tc := range []struct {
			name       string
			raw        string
			templateID uint
			want       []string
		}{
			{name: "legacy_empty", want: HostInspectionCategories},
			{name: "null", raw: "null", want: HostInspectionCategories},
			{name: "empty_list", raw: "[]", want: HostInspectionCategories},
			{name: "selected", raw: `["disk","resource"]`, want: []string{"disk", "resource"}},
			{name: "template_inherited", raw: "null", templateID: 41, want: []string{"disk", "resource"}},
			{name: "template_override", raw: `["network"]`, templateID: 41, want: []string{"network"}},
		} {
			t.Run(trigger+"/"+tc.name, func(t *testing.T) {
				repo := newScheduleCategoriesTestRepo(t)
				hostRepo := newFakeScheduleHostRepo()
				hostRepo.hosts[1] = newScheduleTestHost(1, "host-a", "10.0.0.1")
				schedule := &HostInspectionSchedule{
					Name:           "Category regression",
					Enabled:        true,
					TemplateID:     tc.templateID,
					CategoriesJSON: tc.raw,
					HostIDsJSON:    "[1]",
					ScheduleType:   HostInspectionScheduleTypeDaily,
					ScheduleTime:   "02:00",
					CronExpr:       "0 2 * * *",
					Timezone:       "Asia/Shanghai",
					CreatedBy:      7,
				}
				schedule.ID = 13
				repo.schedules[schedule.ID] = schedule
				inspectionUC := &HostInspectionUseCase{repo: repo, hostRepo: hostRepo, cfg: conf.HostInspectionConfig{}, monitorProvider: &inspectionMonitorTestProvider{}}
				uc := NewHostInspectionScheduleUseCase(repo, hostRepo, inspectionUC, conf.HostInspectionConfig{}, nil)
				uc.now = func() time.Time { return time.Date(2026, 10, 29, 9, 0, 0, 0, time.UTC) }
				if trigger == "run_now" {
					if _, err := uc.RunScheduleNow(context.Background(), schedule.ID, HostInspectionOperator{ID: 7}); err != nil {
						t.Fatal(err)
					}
				} else {
					repo.dueSchedule, repo.dueClaimed = schedule, true
					if claimed, err := uc.RunDueOnce(context.Background()); err != nil || !claimed {
						t.Fatalf("RunDueOnce() = %v, %v", claimed, err)
					}
				}
				if len(repo.batches) != 1 || len(repo.reports) != 1 {
					t.Fatalf("created %d batches and %d reports, want one of each", len(repo.batches), len(repo.reports))
				}
				want := slices.Clone(tc.want)
				slices.Sort(want)
				checkSnapshot := func(raw string) {
					t.Helper()
					var snapshot HostInspectionTemplateSnapshot
					if err := json.Unmarshal([]byte(raw), &snapshot); err != nil {
						t.Fatal(err)
					}
					if !slices.Equal(snapshot.Categories, want) || snapshot.ID != tc.templateID {
						t.Fatalf("snapshot categories = %v, template = %d; want %v, %d", snapshot.Categories, snapshot.ID, want, tc.templateID)
					}
				}
				for _, batch := range repo.batches {
					checkSnapshot(batch.TemplateSnapshotJSON)
				}
				for _, report := range repo.reports {
					checkSnapshot(report.TemplateSnapshotJSON)
				}
			})
		}
	}
}
