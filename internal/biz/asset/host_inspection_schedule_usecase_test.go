package asset

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/ydcloud-dy/opshub/internal/conf"
	"gorm.io/gorm"
)

func TestHostInspectionScheduleUseCaseCreateDefaultsToCompletionNotifications(t *testing.T) {
	repo := newFakeScheduleInspectionRepo()
	hostRepo := newFakeScheduleHostRepo()
	uc := NewHostInspectionScheduleUseCase(
		repo,
		hostRepo,
		&HostInspectionUseCase{repo: repo, hostRepo: hostRepo, cfg: conf.HostInspectionConfig{}},
		conf.HostInspectionConfig{DefaultBatchConcurrency: 3, MaxBatchConcurrency: 5},
		&fakeScheduleAlertDispatcher{},
	)
	uc.now = func() time.Time { return time.Date(2026, 6, 25, 9, 0, 0, 0, time.Local) }

	vo, err := uc.CreateSchedule(context.Background(), HostInspectionScheduleRequest{
		Name:             "  每日生产主机巡检  ",
		Enabled:          true,
		HostIDs:          []uint{0, 1, 1, 2},
		Concurrency:      9,
		ScheduleType:     HostInspectionScheduleTypeDaily,
		ScheduleTime:     "02:30",
		NotifyChannelIDs: []uint{0, 7, 7, 9},
		Remark:           "  生产窗口  ",
	}, HostInspectionOperator{ID: 42, Username: "admin"})
	if err != nil {
		t.Fatalf("CreateSchedule() error = %v", err)
	}
	if vo == nil {
		t.Fatal("CreateSchedule() vo is nil")
	}

	created := repo.schedules[vo.ID]
	if created == nil {
		t.Fatalf("created schedule %d not stored", vo.ID)
	}
	if created.Name != "每日生产主机巡检" {
		t.Fatalf("Name = %q, want trimmed name", created.Name)
	}
	if created.Remark != "生产窗口" || vo.Remark != "生产窗口" {
		t.Fatalf("Remark = %q, vo.Remark = %q, want trimmed remark", created.Remark, vo.Remark)
	}
	if created.CollectMode != HostInspectionModeQuick {
		t.Fatalf("CollectMode = %q, want %q", created.CollectMode, HostInspectionModeQuick)
	}
	if created.TargetType != HostInspectionScheduleTargetSelectedHosts {
		t.Fatalf("TargetType = %q, want %q", created.TargetType, HostInspectionScheduleTargetSelectedHosts)
	}
	if created.OverlapPolicy != HostInspectionScheduleOverlapSkip {
		t.Fatalf("OverlapPolicy = %q, want %q", created.OverlapPolicy, HostInspectionScheduleOverlapSkip)
	}
	if created.Concurrency != 5 {
		t.Fatalf("Concurrency = %d, want capped 5", created.Concurrency)
	}
	if created.Timezone != "Asia/Shanghai" {
		t.Fatalf("Timezone = %q, want Asia/Shanghai", created.Timezone)
	}
	if created.CronExpr != "30 2 * * *" {
		t.Fatalf("CronExpr = %q, want 30 2 * * *", created.CronExpr)
	}
	if created.NextRunAt == nil {
		t.Fatal("NextRunAt is nil")
	}
	if got := decodeScheduleTestUintSlice(t, created.HostIDsJSON); !reflect.DeepEqual(got, []uint{1, 2}) {
		t.Fatalf("HostIDsJSON = %#v, want [1 2]", got)
	}
	if got := decodeScheduleTestUintSlice(t, created.NotifyChannelIDsJSON); !reflect.DeepEqual(got, []uint{7, 9}) {
		t.Fatalf("NotifyChannelIDsJSON = %#v, want [7 9]", got)
	}
	wantStatuses := []string{
		HostInspectionStatusSuccess,
		HostInspectionStatusPartialFailed,
		HostInspectionStatusFailed,
		HostInspectionStatusTimeout,
	}
	if got := decodeScheduleTestStringSlice(t, created.NotifyStatusesJSON); !reflect.DeepEqual(got, wantStatuses) {
		t.Fatalf("NotifyStatusesJSON = %#v, want %#v", got, wantStatuses)
	}
}

func TestHostInspectionScheduleUseCaseCreateRejectsEmptyHosts(t *testing.T) {
	repo := newFakeScheduleInspectionRepo()
	hostRepo := newFakeScheduleHostRepo()
	uc := NewHostInspectionScheduleUseCase(
		repo,
		hostRepo,
		&HostInspectionUseCase{repo: repo, hostRepo: hostRepo, cfg: conf.HostInspectionConfig{}},
		conf.HostInspectionConfig{},
		nil,
	)

	_, err := uc.CreateSchedule(context.Background(), HostInspectionScheduleRequest{
		Name:         "empty",
		HostIDs:      []uint{0, 0},
		ScheduleType: HostInspectionScheduleTypeDaily,
		ScheduleTime: "02:30",
	}, HostInspectionOperator{ID: 1, Username: "admin"})
	if err == nil {
		t.Fatal("CreateSchedule() error = nil, want host validation error")
	}
}

func TestHostInspectionScheduleUseCaseCreateRejectsExtendedWindowForLargeBatch(t *testing.T) {
	repo := newFakeScheduleInspectionRepo()
	hostRepo := newFakeScheduleHostRepo()
	uc := NewHostInspectionScheduleUseCase(
		repo,
		hostRepo,
		&HostInspectionUseCase{repo: repo, hostRepo: hostRepo, cfg: conf.HostInspectionConfig{}},
		conf.HostInspectionConfig{},
		nil,
	)

	hostIDs := make([]uint, 0, hostInspectionExtendedWindowMaxHosts+1)
	for i := 0; i < hostInspectionExtendedWindowMaxHosts+1; i++ {
		hostIDs = append(hostIDs, uint(i+1))
	}
	_, err := uc.CreateSchedule(context.Background(), HostInspectionScheduleRequest{
		Name:         "extended",
		HostIDs:      hostIDs,
		MetricWindow: "30d",
		ScheduleType: HostInspectionScheduleTypeDaily,
		ScheduleTime: "02:30",
	}, HostInspectionOperator{ID: 1, Username: "admin"})
	if err == nil || !strings.Contains(err.Error(), "批量巡检超过 10 台时数据范围最多支持 24 小时") {
		t.Fatalf("CreateSchedule() error = %v, want extended window limit", err)
	}
}

func TestHostInspectionScheduleUseCaseCreateHonorsDisabledNotifications(t *testing.T) {
	repo := newFakeScheduleInspectionRepo()
	hostRepo := newFakeScheduleHostRepo()
	uc := NewHostInspectionScheduleUseCase(
		repo,
		hostRepo,
		&HostInspectionUseCase{repo: repo, hostRepo: hostRepo, cfg: conf.HostInspectionConfig{}},
		conf.HostInspectionConfig{},
		nil,
	)

	vo, err := uc.CreateSchedule(context.Background(), HostInspectionScheduleRequest{
		Name:          "no notify",
		HostIDs:       []uint{1},
		ScheduleType:  HostInspectionScheduleTypeDaily,
		ScheduleTime:  "02:30",
		NotifyEnabled: false,
	}, HostInspectionOperator{ID: 1, Username: "admin"})
	if err != nil {
		t.Fatalf("CreateSchedule() error = %v", err)
	}
	if repo.schedules[vo.ID].NotifyEnabled {
		t.Fatal("NotifyEnabled = true, want false")
	}
}

func TestHostInspectionScheduleStoresEmailAttachmentSettings(t *testing.T) {
	repo := newFakeScheduleInspectionRepo()
	hostRepo := newFakeScheduleHostRepo()
	uc := NewHostInspectionScheduleUseCase(
		repo,
		hostRepo,
		&HostInspectionUseCase{repo: repo, hostRepo: hostRepo, cfg: conf.HostInspectionConfig{}},
		conf.HostInspectionConfig{},
		nil,
	)

	vo, err := uc.CreateSchedule(context.Background(), HostInspectionScheduleRequest{
		Name:                         "attachment settings",
		Enabled:                      true,
		HostIDs:                      []uint{1},
		ScheduleType:                 HostInspectionScheduleTypeDaily,
		ScheduleTime:                 "02:30",
		NotifyEmailAttachmentEnabled: hostInspectionBoolPtr(true),
		NotifyEmailAttachmentFormat:  hostInspectionStringPtr("xlsx"),
	}, HostInspectionOperator{ID: 1, Username: "admin"})
	if err != nil {
		t.Fatalf("CreateSchedule() error = %v", err)
	}
	if vo == nil {
		t.Fatal("CreateSchedule() vo is nil")
	}
	if !vo.NotifyEmailAttachmentEnabled {
		t.Fatal("VO NotifyEmailAttachmentEnabled = false, want true")
	}
	if vo.NotifyEmailAttachmentFormat != "xlsx" {
		t.Fatalf("VO NotifyEmailAttachmentFormat = %q, want xlsx", vo.NotifyEmailAttachmentFormat)
	}

	created := repo.schedules[vo.ID]
	if created == nil {
		t.Fatalf("created schedule %d not stored", vo.ID)
	}
	if !hostInspectionScheduleEmailAttachmentEnabled(created) {
		t.Fatal("stored NotifyEmailAttachmentEnabled = false, want true")
	}
	if created.NotifyEmailAttachmentFormat != "xlsx" {
		t.Fatalf("stored NotifyEmailAttachmentFormat = %q, want xlsx", created.NotifyEmailAttachmentFormat)
	}
}

func TestHostInspectionScheduleCanDisableEmailAttachment(t *testing.T) {
	repo := newFakeScheduleInspectionRepo()
	hostRepo := newFakeScheduleHostRepo()
	uc := NewHostInspectionScheduleUseCase(
		repo,
		hostRepo,
		&HostInspectionUseCase{repo: repo, hostRepo: hostRepo, cfg: conf.HostInspectionConfig{}},
		conf.HostInspectionConfig{},
		nil,
	)

	vo, err := uc.CreateSchedule(context.Background(), HostInspectionScheduleRequest{
		Name:                         "disabled attachment",
		Enabled:                      true,
		HostIDs:                      []uint{1},
		ScheduleType:                 HostInspectionScheduleTypeDaily,
		ScheduleTime:                 "02:30",
		NotifyEmailAttachmentEnabled: hostInspectionBoolPtr(false),
		NotifyEmailAttachmentFormat:  hostInspectionStringPtr("xlsx"),
	}, HostInspectionOperator{ID: 1, Username: "admin"})
	if err != nil {
		t.Fatalf("CreateSchedule() error = %v", err)
	}
	if vo == nil {
		t.Fatal("CreateSchedule() vo is nil")
	}
	if vo.NotifyEmailAttachmentEnabled {
		t.Fatal("VO NotifyEmailAttachmentEnabled = true, want false")
	}
	if vo.NotifyEmailAttachmentFormat != "xlsx" {
		t.Fatalf("VO NotifyEmailAttachmentFormat = %q, want xlsx", vo.NotifyEmailAttachmentFormat)
	}

	created := repo.schedules[vo.ID]
	if created == nil {
		t.Fatalf("created schedule %d not stored", vo.ID)
	}
	if hostInspectionScheduleEmailAttachmentEnabled(created) {
		t.Fatal("stored NotifyEmailAttachmentEnabled = true, want false")
	}
	if created.NotifyEmailAttachmentFormat != "xlsx" {
		t.Fatalf("stored NotifyEmailAttachmentFormat = %q, want xlsx", created.NotifyEmailAttachmentFormat)
	}
}

func TestHostInspectionScheduleDefaultsEmailAttachmentWhenOmitted(t *testing.T) {
	repo := newFakeScheduleInspectionRepo()
	hostRepo := newFakeScheduleHostRepo()
	uc := NewHostInspectionScheduleUseCase(
		repo,
		hostRepo,
		&HostInspectionUseCase{repo: repo, hostRepo: hostRepo, cfg: conf.HostInspectionConfig{}},
		conf.HostInspectionConfig{},
		nil,
	)

	vo, err := uc.CreateSchedule(context.Background(), HostInspectionScheduleRequest{
		Name:         "default attachment",
		Enabled:      true,
		HostIDs:      []uint{1},
		ScheduleType: HostInspectionScheduleTypeDaily,
		ScheduleTime: "02:30",
	}, HostInspectionOperator{ID: 1, Username: "admin"})
	if err != nil {
		t.Fatalf("CreateSchedule() error = %v", err)
	}
	if vo == nil {
		t.Fatal("CreateSchedule() vo is nil")
	}
	if !vo.NotifyEmailAttachmentEnabled {
		t.Fatal("VO NotifyEmailAttachmentEnabled = false, want true")
	}
	if vo.NotifyEmailAttachmentFormat != "docx" {
		t.Fatalf("VO NotifyEmailAttachmentFormat = %q, want docx", vo.NotifyEmailAttachmentFormat)
	}

	created := repo.schedules[vo.ID]
	if created == nil {
		t.Fatalf("created schedule %d not stored", vo.ID)
	}
	if !hostInspectionScheduleEmailAttachmentEnabled(created) {
		t.Fatal("stored NotifyEmailAttachmentEnabled = false, want true")
	}
	if created.NotifyEmailAttachmentFormat != "docx" {
		t.Fatalf("stored NotifyEmailAttachmentFormat = %q, want docx", created.NotifyEmailAttachmentFormat)
	}
}

func TestHostInspectionScheduleStoresAutoEmailReportSettings(t *testing.T) {
	repo := newFakeScheduleInspectionRepo()
	hostRepo := newFakeScheduleHostRepo()
	uc := NewHostInspectionScheduleUseCase(
		repo,
		hostRepo,
		&HostInspectionUseCase{repo: repo, hostRepo: hostRepo, cfg: conf.HostInspectionConfig{}},
		conf.HostInspectionConfig{},
		&fakeScheduleAlertDispatcher{emailChannelIDs: []uint{7}},
	)

	vo, err := uc.CreateSchedule(context.Background(), HostInspectionScheduleRequest{
		Name:                        "auto email settings",
		Enabled:                     true,
		HostIDs:                     []uint{1},
		ScheduleType:                HostInspectionScheduleTypeDaily,
		ScheduleTime:                "02:30",
		NotifyChannelIDs:            []uint{7},
		NotifyEmailReportEnabled:    hostInspectionBoolPtr(true),
		NotifyEmailReportStatuses:   []string{HostInspectionStatusFailed, "bad", HostInspectionStatusSuccess, HostInspectionStatusFailed},
		NotifyEmailReportScope:      hostInspectionStringPtr(HostInspectionEmailReportScopeSingleReportsZip),
		NotifyEmailAttachmentFormat: hostInspectionStringPtr("excel"),
	}, HostInspectionOperator{ID: 1, Username: "admin"})
	if err != nil {
		t.Fatalf("CreateSchedule() error = %v", err)
	}
	created := repo.schedules[vo.ID]
	if created == nil {
		t.Fatalf("created schedule %d not stored", vo.ID)
	}
	if created.NotifyEmailReportEnabled == nil || !*created.NotifyEmailReportEnabled {
		t.Fatalf("NotifyEmailReportEnabled = %#v, want true", created.NotifyEmailReportEnabled)
	}
	if got := decodeScheduleTestStringSlice(t, created.NotifyEmailReportStatusesJSON); !reflect.DeepEqual(got, []string{HostInspectionStatusFailed, HostInspectionStatusSuccess}) {
		t.Fatalf("NotifyEmailReportStatusesJSON = %#v", got)
	}
	if created.NotifyEmailReportScope != HostInspectionEmailReportScopeSingleReportsZip {
		t.Fatalf("NotifyEmailReportScope = %q, want %q", created.NotifyEmailReportScope, HostInspectionEmailReportScopeSingleReportsZip)
	}
	if created.NotifyEmailAttachmentFormat != "xlsx" {
		t.Fatalf("NotifyEmailAttachmentFormat = %q, want xlsx", created.NotifyEmailAttachmentFormat)
	}

	defaultVO, err := uc.CreateSchedule(context.Background(), HostInspectionScheduleRequest{
		Name:         "auto email defaults",
		Enabled:      true,
		HostIDs:      []uint{2},
		ScheduleType: HostInspectionScheduleTypeDaily,
		ScheduleTime: "03:30",
	}, HostInspectionOperator{ID: 1, Username: "admin"})
	if err != nil {
		t.Fatalf("CreateSchedule() defaults error = %v", err)
	}
	defaulted := repo.schedules[defaultVO.ID]
	if defaulted.NotifyEmailReportEnabled == nil || *defaulted.NotifyEmailReportEnabled {
		t.Fatalf("default NotifyEmailReportEnabled = %#v, want false", defaulted.NotifyEmailReportEnabled)
	}
	if got := decodeScheduleTestStringSlice(t, defaulted.NotifyEmailReportStatusesJSON); !reflect.DeepEqual(got, []string{HostInspectionStatusSuccess}) {
		t.Fatalf("default NotifyEmailReportStatusesJSON = %#v, want success", got)
	}
	if defaulted.NotifyEmailReportScope != HostInspectionEmailReportScopeBatchSummaryAndSingleZip {
		t.Fatalf("default NotifyEmailReportScope = %q, want %q", defaulted.NotifyEmailReportScope, HostInspectionEmailReportScopeBatchSummaryAndSingleZip)
	}

	updatedVO, err := uc.UpdateSchedule(context.Background(), vo.ID, HostInspectionScheduleRequest{
		Name:             "auto email settings updated",
		Enabled:          true,
		HostIDs:          []uint{1},
		ScheduleType:     HostInspectionScheduleTypeDaily,
		ScheduleTime:     "04:30",
		NotifyChannelIDs: []uint{7},
	}, HostInspectionOperator{ID: 1, Username: "admin"})
	if err != nil {
		t.Fatalf("UpdateSchedule() error = %v", err)
	}
	updated := repo.schedules[updatedVO.ID]
	if updated.NotifyEmailReportEnabled == nil || !*updated.NotifyEmailReportEnabled {
		t.Fatalf("updated NotifyEmailReportEnabled = %#v, want preserved true", updated.NotifyEmailReportEnabled)
	}
	if got := decodeScheduleTestStringSlice(t, updated.NotifyEmailReportStatusesJSON); !reflect.DeepEqual(got, []string{HostInspectionStatusFailed, HostInspectionStatusSuccess}) {
		t.Fatalf("updated NotifyEmailReportStatusesJSON = %#v, want preserved statuses", got)
	}
	if updated.NotifyEmailReportScope != HostInspectionEmailReportScopeSingleReportsZip {
		t.Fatalf("updated NotifyEmailReportScope = %q, want preserved %q", updated.NotifyEmailReportScope, HostInspectionEmailReportScopeSingleReportsZip)
	}
}

func TestHostInspectionScheduleStoresAutoEmailReportReceivers(t *testing.T) {
	repo := newFakeScheduleInspectionRepo()
	hostRepo := newFakeScheduleHostRepo()
	uc := NewHostInspectionScheduleUseCase(
		repo,
		hostRepo,
		&HostInspectionUseCase{repo: repo, hostRepo: hostRepo, cfg: conf.HostInspectionConfig{}},
		conf.HostInspectionConfig{},
		&fakeScheduleAlertDispatcher{emailChannelIDs: []uint{7}},
	)

	vo, err := uc.CreateSchedule(context.Background(), HostInspectionScheduleRequest{
		Name:                      "auto email receivers",
		Enabled:                   true,
		HostIDs:                   []uint{1},
		ScheduleType:              HostInspectionScheduleTypeDaily,
		ScheduleTime:              "02:30",
		NotifyChannelIDs:          []uint{7},
		NotifyEmailReportEnabled:  hostInspectionBoolPtr(true),
		NotifyEmailReceiverEmails: []string{" Ops@Example.com ", "ops@example.com", "dba@example.com"},
	}, HostInspectionOperator{ID: 1, Username: "admin"})
	if err != nil {
		t.Fatalf("CreateSchedule() error = %v", err)
	}
	created := repo.schedules[vo.ID]
	if created == nil {
		t.Fatalf("created schedule %d not stored", vo.ID)
	}
	wantReceivers := []string{"ops@example.com", "dba@example.com"}
	if got := decodeScheduleTestStringSlice(t, created.NotifyEmailReceiverEmailsJSON); !reflect.DeepEqual(got, wantReceivers) {
		t.Fatalf("NotifyEmailReceiverEmailsJSON = %#v, want %#v", got, wantReceivers)
	}
	if !reflect.DeepEqual(vo.NotifyEmailReceiverEmails, wantReceivers) {
		t.Fatalf("VO NotifyEmailReceiverEmails = %#v, want %#v", vo.NotifyEmailReceiverEmails, wantReceivers)
	}

	updatedVO, err := uc.UpdateSchedule(context.Background(), vo.ID, HostInspectionScheduleRequest{
		Name:             "auto email receivers updated",
		Enabled:          true,
		HostIDs:          []uint{1},
		ScheduleType:     HostInspectionScheduleTypeDaily,
		ScheduleTime:     "03:30",
		NotifyChannelIDs: []uint{7},
	}, HostInspectionOperator{ID: 1, Username: "admin"})
	if err != nil {
		t.Fatalf("UpdateSchedule() error = %v", err)
	}
	updated := repo.schedules[updatedVO.ID]
	if got := decodeScheduleTestStringSlice(t, updated.NotifyEmailReceiverEmailsJSON); !reflect.DeepEqual(got, wantReceivers) {
		t.Fatalf("updated NotifyEmailReceiverEmailsJSON = %#v, want preserved %#v", got, wantReceivers)
	}
}

func TestHostInspectionScheduleAutoEmailReportRequiresEnabledEmailChannelOnSave(t *testing.T) {
	tests := []struct {
		name            string
		channelIDs      []uint
		emailChannelIDs []uint
	}{
		{name: "empty channels"},
		{name: "non email channel", channelIDs: []uint{8}, emailChannelIDs: []uint{}},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			repo := newFakeScheduleInspectionRepo()
			hostRepo := newFakeScheduleHostRepo()
			uc := NewHostInspectionScheduleUseCase(
				repo,
				hostRepo,
				&HostInspectionUseCase{repo: repo, hostRepo: hostRepo, cfg: conf.HostInspectionConfig{}},
				conf.HostInspectionConfig{},
				&fakeScheduleAlertDispatcher{emailChannelIDs: tt.emailChannelIDs},
			)
			_, err := uc.CreateSchedule(context.Background(), HostInspectionScheduleRequest{
				Name:                     "auto email invalid channels",
				Enabled:                  true,
				HostIDs:                  []uint{1},
				ScheduleType:             HostInspectionScheduleTypeDaily,
				ScheduleTime:             "02:30",
				NotifyChannelIDs:         tt.channelIDs,
				NotifyEmailReportEnabled: hostInspectionBoolPtr(true),
			}, HostInspectionOperator{ID: 1, Username: "admin"})
			if err == nil || !strings.Contains(err.Error(), "邮件通道") {
				t.Fatalf("CreateSchedule() error = %v, want email channel validation error", err)
			}
		})
	}
}

func TestHostInspectionScheduleAutoEmailReportAllowsMixedNotifyChannelsOnSave(t *testing.T) {
	repo := newFakeScheduleInspectionRepo()
	hostRepo := newFakeScheduleHostRepo()
	uc := NewHostInspectionScheduleUseCase(
		repo,
		hostRepo,
		&HostInspectionUseCase{repo: repo, hostRepo: hostRepo, cfg: conf.HostInspectionConfig{}},
		conf.HostInspectionConfig{},
		&fakeScheduleAlertDispatcher{emailChannelIDs: []uint{7}},
	)

	vo, err := uc.CreateSchedule(context.Background(), HostInspectionScheduleRequest{
		Name:                     "auto email mixed channels",
		Enabled:                  true,
		HostIDs:                  []uint{1},
		ScheduleType:             HostInspectionScheduleTypeDaily,
		ScheduleTime:             "02:30",
		NotifyEnabled:            true,
		NotifyChannelIDs:         []uint{7, 8},
		NotifyEmailReportEnabled: hostInspectionBoolPtr(true),
	}, HostInspectionOperator{ID: 1, Username: "admin"})
	if err != nil {
		t.Fatalf("CreateSchedule() error = %v", err)
	}
	created := repo.schedules[vo.ID]
	if created == nil {
		t.Fatalf("created schedule %d not stored", vo.ID)
	}
	if got := decodeScheduleTestUintSlice(t, created.NotifyChannelIDsJSON); !reflect.DeepEqual(got, []uint{7, 8}) {
		t.Fatalf("NotifyChannelIDsJSON = %#v, want [7 8]", got)
	}
}

func TestHostInspectionScheduleUpdatePreservesEmailAttachmentEnabledWhenOmitted(t *testing.T) {
	repo := newFakeScheduleInspectionRepo()
	hostRepo := newFakeScheduleHostRepo()
	uc := NewHostInspectionScheduleUseCase(
		repo,
		hostRepo,
		&HostInspectionUseCase{repo: repo, hostRepo: hostRepo, cfg: conf.HostInspectionConfig{}},
		conf.HostInspectionConfig{},
		nil,
	)

	createdVO, err := uc.CreateSchedule(context.Background(), HostInspectionScheduleRequest{
		Name:                         "disabled attachment",
		Enabled:                      true,
		HostIDs:                      []uint{1},
		ScheduleType:                 HostInspectionScheduleTypeDaily,
		ScheduleTime:                 "02:30",
		NotifyEmailAttachmentEnabled: hostInspectionBoolPtr(false),
		NotifyEmailAttachmentFormat:  hostInspectionStringPtr("xlsx"),
	}, HostInspectionOperator{ID: 1, Username: "admin"})
	if err != nil {
		t.Fatalf("CreateSchedule() error = %v", err)
	}

	updatedVO, err := uc.UpdateSchedule(context.Background(), createdVO.ID, HostInspectionScheduleRequest{
		Name:                        "disabled attachment updated",
		Enabled:                     true,
		HostIDs:                     []uint{1},
		ScheduleType:                HostInspectionScheduleTypeDaily,
		ScheduleTime:                "03:30",
		NotifyEmailAttachmentFormat: hostInspectionStringPtr("xlsx"),
	}, HostInspectionOperator{ID: 1, Username: "admin"})
	if err != nil {
		t.Fatalf("UpdateSchedule() error = %v", err)
	}
	if updatedVO == nil {
		t.Fatal("UpdateSchedule() vo is nil")
	}
	if updatedVO.NotifyEmailAttachmentEnabled {
		t.Fatal("VO NotifyEmailAttachmentEnabled = true, want false")
	}
	if updatedVO.NotifyEmailAttachmentFormat != "xlsx" {
		t.Fatalf("VO NotifyEmailAttachmentFormat = %q, want xlsx", updatedVO.NotifyEmailAttachmentFormat)
	}

	updated := repo.schedules[createdVO.ID]
	if updated == nil {
		t.Fatalf("updated schedule %d not stored", createdVO.ID)
	}
	if hostInspectionScheduleEmailAttachmentEnabled(updated) {
		t.Fatal("stored NotifyEmailAttachmentEnabled = true, want false")
	}
	if updated.NotifyEmailAttachmentFormat != "xlsx" {
		t.Fatalf("stored NotifyEmailAttachmentFormat = %q, want xlsx", updated.NotifyEmailAttachmentFormat)
	}
}

func TestHostInspectionScheduleUpdatePreservesEmailAttachmentFormatWhenOmitted(t *testing.T) {
	repo := newFakeScheduleInspectionRepo()
	hostRepo := newFakeScheduleHostRepo()
	uc := NewHostInspectionScheduleUseCase(
		repo,
		hostRepo,
		&HostInspectionUseCase{repo: repo, hostRepo: hostRepo, cfg: conf.HostInspectionConfig{}},
		conf.HostInspectionConfig{},
		nil,
	)

	createdVO, err := uc.CreateSchedule(context.Background(), HostInspectionScheduleRequest{
		Name:                         "xlsx attachment",
		Enabled:                      true,
		HostIDs:                      []uint{1},
		ScheduleType:                 HostInspectionScheduleTypeDaily,
		ScheduleTime:                 "02:30",
		NotifyEmailAttachmentEnabled: hostInspectionBoolPtr(true),
		NotifyEmailAttachmentFormat:  hostInspectionStringPtr("xlsx"),
	}, HostInspectionOperator{ID: 1, Username: "admin"})
	if err != nil {
		t.Fatalf("CreateSchedule() error = %v", err)
	}

	updatedVO, err := uc.UpdateSchedule(context.Background(), createdVO.ID, HostInspectionScheduleRequest{
		Name:         "xlsx attachment updated",
		Enabled:      true,
		HostIDs:      []uint{1},
		ScheduleType: HostInspectionScheduleTypeDaily,
		ScheduleTime: "03:30",
	}, HostInspectionOperator{ID: 1, Username: "admin"})
	if err != nil {
		t.Fatalf("UpdateSchedule() error = %v", err)
	}
	if updatedVO == nil {
		t.Fatal("UpdateSchedule() vo is nil")
	}
	if updatedVO.NotifyEmailAttachmentFormat != "xlsx" {
		t.Fatalf("VO NotifyEmailAttachmentFormat = %q, want xlsx", updatedVO.NotifyEmailAttachmentFormat)
	}

	updated := repo.schedules[createdVO.ID]
	if updated == nil {
		t.Fatalf("updated schedule %d not stored", createdVO.ID)
	}
	if updated.NotifyEmailAttachmentFormat != "xlsx" {
		t.Fatalf("stored NotifyEmailAttachmentFormat = %q, want xlsx", updated.NotifyEmailAttachmentFormat)
	}
}

func TestHostInspectionScheduleUseCaseCreateDisabledDoesNotSetNextRunAt(t *testing.T) {
	repo := newFakeScheduleInspectionRepo()
	hostRepo := newFakeScheduleHostRepo()
	uc := NewHostInspectionScheduleUseCase(
		repo,
		hostRepo,
		&HostInspectionUseCase{repo: repo, hostRepo: hostRepo, cfg: conf.HostInspectionConfig{}},
		conf.HostInspectionConfig{},
		nil,
	)
	uc.now = func() time.Time { return time.Date(2026, 6, 25, 9, 0, 0, 0, time.Local) }

	vo, err := uc.CreateSchedule(context.Background(), HostInspectionScheduleRequest{
		Name:         "disabled",
		Enabled:      false,
		HostIDs:      []uint{1},
		ScheduleType: HostInspectionScheduleTypeDaily,
		ScheduleTime: "02:30",
	}, HostInspectionOperator{ID: 1, Username: "admin"})
	if err != nil {
		t.Fatalf("CreateSchedule() error = %v", err)
	}
	if repo.schedules[vo.ID].NextRunAt != nil {
		t.Fatalf("NextRunAt = %v, want nil for disabled schedule", repo.schedules[vo.ID].NextRunAt)
	}
}

func TestHostInspectionScheduleUseCaseUpdateDisabledClearsNextRunAt(t *testing.T) {
	repo := newFakeScheduleInspectionRepo()
	hostRepo := newFakeScheduleHostRepo()
	nextRunAt := time.Date(2026, 6, 26, 2, 30, 0, 0, time.Local)
	repo.schedules[55] = &HostInspectionSchedule{
		Name:        "daily",
		Enabled:     true,
		NextRunAt:   &nextRunAt,
		LastStatus:  HostInspectionStatusSuccess,
		HostIDsJSON: mustScheduleTestJSON(t, []uint{1}),
		CreatedBy:   1,
	}
	repo.schedules[55].ID = 55
	uc := NewHostInspectionScheduleUseCase(
		repo,
		hostRepo,
		&HostInspectionUseCase{repo: repo, hostRepo: hostRepo, cfg: conf.HostInspectionConfig{}},
		conf.HostInspectionConfig{},
		nil,
	)
	uc.now = func() time.Time { return time.Date(2026, 6, 25, 9, 0, 0, 0, time.Local) }

	_, err := uc.UpdateSchedule(context.Background(), 55, HostInspectionScheduleRequest{
		Name:         "daily disabled",
		Enabled:      false,
		HostIDs:      []uint{1},
		ScheduleType: HostInspectionScheduleTypeDaily,
		ScheduleTime: "02:30",
	}, HostInspectionOperator{ID: 1, Username: "admin"})
	if err != nil {
		t.Fatalf("UpdateSchedule() error = %v", err)
	}
	if repo.schedules[55].NextRunAt != nil {
		t.Fatalf("NextRunAt = %v, want nil after disabling schedule", repo.schedules[55].NextRunAt)
	}
}

func TestHostInspectionScheduleUseCaseRunDueCreatesScheduledBatch(t *testing.T) {
	repo := newFakeScheduleInspectionRepo()
	hostRepo := newFakeScheduleHostRepo()
	hostRepo.hosts[1] = newScheduleTestHost(1, "host-a", "10.0.0.1")
	hostRepo.hosts[2] = newScheduleTestHost(2, "host-b", "10.0.0.2")

	now := time.Date(2026, 6, 25, 9, 0, 0, 0, time.Local)
	schedule := &HostInspectionSchedule{
		Name:         "daily",
		Enabled:      true,
		HostIDsJSON:  mustScheduleTestJSON(t, []uint{1, 2}),
		CollectMode:  HostInspectionModeQuick,
		MetricWindow: "24h",
		Concurrency:  2,
		ScheduleType: HostInspectionScheduleTypeDaily,
		ScheduleTime: "10:30",
		CronExpr:     "30 10 * * *",
		Timezone:     "Asia/Shanghai",
		CreatedBy:    7,
	}
	schedule.ID = 11
	repo.dueSchedule = schedule
	repo.dueClaimed = true

	inspectionUC := &HostInspectionUseCase{
		repo:            repo,
		hostRepo:        hostRepo,
		cfg:             conf.HostInspectionConfig{DefaultBatchConcurrency: 2, MaxBatchConcurrency: 4, MaxBatchHosts: 50},
		monitorProvider: &inspectionMonitorTestProvider{},
	}
	uc := NewHostInspectionScheduleUseCase(repo, hostRepo, inspectionUC, conf.HostInspectionConfig{}, nil)
	uc.now = func() time.Time { return now }

	claimed, err := uc.RunDueOnce(context.Background())
	if err != nil {
		t.Fatalf("RunDueOnce() error = %v", err)
	}
	if !claimed {
		t.Fatal("RunDueOnce() claimed = false, want true")
	}
	if repo.lastStatusAtCreateBatch != "dispatching" {
		t.Fatalf("LastStatus before CreateBatch = %q, want dispatching", repo.lastStatusAtCreateBatch)
	}
	if len(repo.batches) != 1 {
		t.Fatalf("created batches = %d, want 1", len(repo.batches))
	}
	var batch *HostInspectionBatch
	for _, item := range repo.batches {
		batch = item
	}
	if batch.ScheduleID != schedule.ID {
		t.Fatalf("batch.ScheduleID = %d, want %d", batch.ScheduleID, schedule.ID)
	}
	if batch.TriggerType != HostInspectionTriggerTypeSchedule {
		t.Fatalf("batch.TriggerType = %q, want %q", batch.TriggerType, HostInspectionTriggerTypeSchedule)
	}
	for _, report := range repo.reports {
		if report.ScheduleID != schedule.ID {
			t.Fatalf("report.ScheduleID = %d, want %d", report.ScheduleID, schedule.ID)
		}
		if report.TriggerType != HostInspectionTriggerTypeSchedule {
			t.Fatalf("report.TriggerType = %q, want %q", report.TriggerType, HostInspectionTriggerTypeSchedule)
		}
	}
	if len(repo.runResults) == 0 {
		t.Fatal("UpdateScheduleRunResult was not called")
	}
	got := repo.runResults[len(repo.runResults)-1]
	if got.status != HostInspectionStatusPending {
		t.Fatalf("run result status = %q, want %q", got.status, HostInspectionStatusPending)
	}
	if got.batchID != batch.ID {
		t.Fatalf("run result batchID = %d, want %d", got.batchID, batch.ID)
	}
}

func TestHostInspectionScheduleUseCaseRunDueSkipsWhenPreviousBatchActive(t *testing.T) {
	for _, status := range []string{HostInspectionStatusPending, HostInspectionStatusRunning} {
		t.Run(status, func(t *testing.T) {
			repo := newFakeScheduleInspectionRepo()
			hostRepo := newFakeScheduleHostRepo()
			now := time.Date(2026, 6, 25, 9, 0, 0, 0, time.Local)
			schedule := &HostInspectionSchedule{
				Name:         "daily",
				Enabled:      true,
				HostIDsJSON:  mustScheduleTestJSON(t, []uint{1}),
				MetricWindow: "24h",
				Concurrency:  1,
				ScheduleType: HostInspectionScheduleTypeDaily,
				ScheduleTime: "10:30",
				CronExpr:     "30 10 * * *",
				Timezone:     "Asia/Shanghai",
				LastBatchID:  99,
				CreatedBy:    7,
			}
			schedule.ID = 12
			repo.dueSchedule = schedule
			repo.dueClaimed = true
			repo.batches[99] = &HostInspectionBatch{Status: status}
			repo.batches[99].ID = 99

			inspectionUC := &HostInspectionUseCase{repo: repo, hostRepo: hostRepo, cfg: conf.HostInspectionConfig{}}
			uc := NewHostInspectionScheduleUseCase(repo, hostRepo, inspectionUC, conf.HostInspectionConfig{}, nil)
			uc.now = func() time.Time { return now }

			claimed, err := uc.RunDueOnce(context.Background())
			if err != nil {
				t.Fatalf("RunDueOnce() error = %v", err)
			}
			if !claimed {
				t.Fatal("RunDueOnce() claimed = false, want true")
			}
			if len(repo.reports) != 0 {
				t.Fatalf("created reports = %d, want 0", len(repo.reports))
			}
			if len(repo.runResults) == 0 {
				t.Fatal("UpdateScheduleRunResult was not called")
			}
			got := repo.runResults[len(repo.runResults)-1]
			if got.status != "skipped" {
				t.Fatalf("run result status = %q, want skipped", got.status)
			}
			if got.errorMessage != "上一轮定时巡检仍在执行，本次已跳过" {
				t.Fatalf("run result error = %q", got.errorMessage)
			}
		})
	}
}

func TestHostInspectionScheduleUseCaseRunScheduleNowUpdatesLastBatchForNotification(t *testing.T) {
	repo := newFakeScheduleInspectionRepo()
	hostRepo := newFakeScheduleHostRepo()
	hostRepo.hosts[1] = newScheduleTestHost(1, "host-a", "10.0.0.1")
	now := time.Date(2026, 6, 25, 9, 0, 0, 0, time.UTC)
	nextRunAt := time.Date(2026, 6, 26, 2, 30, 0, 0, time.UTC)
	schedule := &HostInspectionSchedule{
		Name:                "daily",
		Enabled:             true,
		HostIDsJSON:         mustScheduleTestJSON(t, []uint{1}),
		CollectMode:         HostInspectionModeQuick,
		MetricWindow:        "24h",
		Concurrency:         1,
		ScheduleType:        HostInspectionScheduleTypeDaily,
		ScheduleTime:        "10:30",
		CronExpr:            "30 10 * * *",
		Timezone:            "Asia/Shanghai",
		NextRunAt:           &nextRunAt,
		NotifyEnabled:       true,
		NotifyStatusesJSON:  mustScheduleTestJSON(t, []string{HostInspectionStatusSuccess, HostInspectionStatusFailed}),
		LastNotifiedBatchID: 0,
		CreatedBy:           7,
	}
	schedule.ID = 13
	repo.schedules[schedule.ID] = schedule

	inspectionUC := &HostInspectionUseCase{
		repo:            repo,
		hostRepo:        hostRepo,
		cfg:             conf.HostInspectionConfig{DefaultBatchConcurrency: 1, MaxBatchConcurrency: 4, MaxBatchHosts: 50},
		monitorProvider: &inspectionMonitorTestProvider{},
	}
	uc := NewHostInspectionScheduleUseCase(repo, hostRepo, inspectionUC, conf.HostInspectionConfig{}, nil)
	uc.now = func() time.Time { return now }

	batch, err := uc.RunScheduleNow(context.Background(), schedule.ID, HostInspectionOperator{ID: 7, Username: "admin"})
	if err != nil {
		t.Fatalf("RunScheduleNow() error = %v", err)
	}
	if batch == nil {
		t.Fatal("RunScheduleNow() batch is nil")
	}
	if len(repo.runResults) == 0 {
		t.Fatal("UpdateScheduleRunResult was not called")
	}
	got := repo.runResults[len(repo.runResults)-1]
	if got.batchID != batch.ID {
		t.Fatalf("run result batchID = %d, want %d", got.batchID, batch.ID)
	}
	if got.status != HostInspectionStatusPending {
		t.Fatalf("run result status = %q, want %q", got.status, HostInspectionStatusPending)
	}
	if got.errorMessage != "" {
		t.Fatalf("run result error = %q, want empty", got.errorMessage)
	}
	if !got.lastRunAt.Equal(now) {
		t.Fatalf("lastRunAt = %v, want %v", got.lastRunAt, now)
	}
	if got.nextRunAt == nil || !got.nextRunAt.Equal(nextRunAt) {
		t.Fatalf("nextRunAt = %v, want existing %v", got.nextRunAt, nextRunAt)
	}
	stored := repo.schedules[schedule.ID]
	if stored.LastBatchID != batch.ID {
		t.Fatalf("schedule.LastBatchID = %d, want %d", stored.LastBatchID, batch.ID)
	}
	if stored.LastNotifiedBatchID == stored.LastBatchID {
		t.Fatalf("schedule is already marked notified for batch %d", stored.LastBatchID)
	}
}

func TestHostInspectionScheduleUseCaseRunScheduleNowRejectsActivePreviousBatch(t *testing.T) {
	for _, status := range []string{HostInspectionStatusPending, HostInspectionStatusRunning} {
		t.Run(status, func(t *testing.T) {
			repo := newFakeScheduleInspectionRepo()
			hostRepo := newFakeScheduleHostRepo()
			hostRepo.hosts[1] = newScheduleTestHost(1, "host-a", "10.0.0.1")
			now := time.Date(2026, 6, 25, 9, 0, 0, 0, time.UTC)
			nextRunAt := time.Date(2026, 6, 26, 2, 30, 0, 0, time.UTC)
			schedule := &HostInspectionSchedule{
				Name:         "daily",
				Enabled:      true,
				HostIDsJSON:  mustScheduleTestJSON(t, []uint{1}),
				MetricWindow: "24h",
				Concurrency:  1,
				ScheduleType: HostInspectionScheduleTypeDaily,
				ScheduleTime: "10:30",
				CronExpr:     "30 10 * * *",
				Timezone:     "Asia/Shanghai",
				NextRunAt:    &nextRunAt,
				LastBatchID:  99,
				CreatedBy:    7,
			}
			schedule.ID = 14
			repo.schedules[schedule.ID] = schedule
			repo.batches[99] = &HostInspectionBatch{Status: status}
			repo.batches[99].ID = 99

			inspectionUC := &HostInspectionUseCase{
				repo:     repo,
				hostRepo: hostRepo,
				cfg:      conf.HostInspectionConfig{DefaultBatchConcurrency: 1, MaxBatchConcurrency: 4, MaxBatchHosts: 50},
			}
			uc := NewHostInspectionScheduleUseCase(repo, hostRepo, inspectionUC, conf.HostInspectionConfig{}, nil)
			uc.now = func() time.Time { return now }

			_, err := uc.RunScheduleNow(context.Background(), schedule.ID, HostInspectionOperator{ID: 7, Username: "admin"})
			if err == nil || !strings.Contains(err.Error(), hostInspectionScheduleSkipError) {
				t.Fatalf("RunScheduleNow() error = %v, want overlap skip error", err)
			}
			if len(repo.batches) != 1 {
				t.Fatalf("created batches = %d, want only previous batch", len(repo.batches))
			}
			if len(repo.runResults) == 0 {
				t.Fatal("UpdateScheduleRunResult was not called")
			}
			got := repo.runResults[len(repo.runResults)-1]
			if got.batchID != 99 {
				t.Fatalf("run result batchID = %d, want 99", got.batchID)
			}
			if got.status != hostInspectionScheduleSkippedStatus {
				t.Fatalf("run result status = %q, want skipped", got.status)
			}
			if got.errorMessage != hostInspectionScheduleSkipError {
				t.Fatalf("run result error = %q", got.errorMessage)
			}
		})
	}
}

func TestHostInspectionScheduleUseCaseDispatchCompletedNotificationsSyncsFinalBatchStatusWhenSkipped(t *testing.T) {
	repo := newFakeScheduleInspectionRepo()
	hostRepo := newFakeScheduleHostRepo()
	lastRunAt := time.Date(2026, 6, 25, 9, 0, 0, 0, time.Local)
	nextRunAt := time.Date(2026, 6, 26, 2, 30, 0, 0, time.Local)
	finishedAt := time.Date(2026, 6, 25, 9, 3, 0, 0, time.Local)
	schedule := &HostInspectionSchedule{
		Name:               "daily",
		LastBatchID:        77,
		LastRunAt:          &lastRunAt,
		NextRunAt:          &nextRunAt,
		LastStatus:         "dispatching",
		NotifyEnabled:      true,
		NotifyStatusesJSON: mustScheduleTestJSON(t, []string{HostInspectionStatusFailed}),
	}
	schedule.ID = 66
	batch := &HostInspectionBatch{
		BatchNo:      "HIB202606250001",
		Status:       HostInspectionStatusCanceled,
		ErrorMessage: "operator canceled",
		FinishedAt:   &finishedAt,
	}
	batch.ID = 77
	repo.completedSchedules = []*HostInspectionSchedule{schedule}
	repo.schedules[schedule.ID] = schedule
	repo.batches[batch.ID] = batch

	uc := NewHostInspectionScheduleUseCase(
		repo,
		hostRepo,
		&HostInspectionUseCase{repo: repo, hostRepo: hostRepo, cfg: conf.HostInspectionConfig{}},
		conf.HostInspectionConfig{},
		&fakeScheduleAlertDispatcher{},
	)
	uc.now = func() time.Time { return time.Date(2026, 6, 25, 10, 0, 0, 0, time.Local) }

	worked, err := uc.DispatchCompletedNotificationsOnce(context.Background())
	if err != nil {
		t.Fatalf("DispatchCompletedNotificationsOnce() error = %v", err)
	}
	if !worked {
		t.Fatal("DispatchCompletedNotificationsOnce() worked = false, want true")
	}
	if len(repo.runResults) == 0 {
		t.Fatal("UpdateScheduleRunResult was not called")
	}
	got := repo.runResults[len(repo.runResults)-1]
	if got.status != HostInspectionStatusCanceled {
		t.Fatalf("run result status = %q, want %q", got.status, HostInspectionStatusCanceled)
	}
	if got.errorMessage != "operator canceled" {
		t.Fatalf("run result error = %q, want operator canceled", got.errorMessage)
	}
	if !got.lastRunAt.Equal(lastRunAt) {
		t.Fatalf("lastRunAt = %v, want existing %v", got.lastRunAt, lastRunAt)
	}
	if got.nextRunAt == nil || !got.nextRunAt.Equal(nextRunAt) {
		t.Fatalf("nextRunAt = %v, want existing %v", got.nextRunAt, nextRunAt)
	}
	if schedule.LastStatus != HostInspectionStatusCanceled {
		t.Fatalf("schedule.LastStatus = %q, want %q", schedule.LastStatus, HostInspectionStatusCanceled)
	}
	if schedule.LastError != "operator canceled" {
		t.Fatalf("schedule.LastError = %q, want operator canceled", schedule.LastError)
	}
}

func TestDispatchCompletedNotificationsAddsBatchSummaryAttachment(t *testing.T) {
	repo := newFakeScheduleInspectionRepo()
	hostRepo := newFakeScheduleHostRepo()
	finishedAt := time.Date(2026, 6, 26, 9, 3, 0, 0, time.UTC)
	attachmentEnabled := true
	schedule := &HostInspectionSchedule{
		Name:                         "daily",
		NotifyEnabled:                true,
		NotifyStatusesJSON:           mustScheduleTestJSON(t, []string{HostInspectionStatusSuccess}),
		NotifyEmailAttachmentEnabled: &attachmentEnabled,
		NotifyEmailAttachmentFormat:  "docx",
		LastBatchID:                  10,
		LastNotifiedBatchID:          0,
	}
	schedule.ID = 1
	batch := &HostInspectionBatch{
		BatchNo:      "HIB202606260001",
		BatchName:    "每日巡检",
		CollectMode:  HostInspectionModeQuick,
		MetricWindow: "24h",
		Status:       HostInspectionStatusSuccess,
		TotalHosts:   1,
		SuccessCount: 1,
		FinishedAt:   &finishedAt,
	}
	batch.ID = 10
	report := &HostInspectionReport{
		ReportNo:         "HIR202606260001",
		BatchID:          10,
		HostID:           1001,
		HostNameSnapshot: "app-01",
		HostIPSnapshot:   "10.0.0.1",
		ReportType:       HostInspectionReportTypeBatch,
		CollectMode:      HostInspectionModeQuick,
		MetricWindow:     "24h",
		Status:           HostInspectionStatusSuccess,
		HealthScore:      96,
		RiskLevel:        HostInspectionRiskLow,
		DataSourceStatus: "ok",
		GeneratedAt:      &finishedAt,
	}
	report.ID = 100
	repo.completedSchedules = []*HostInspectionSchedule{schedule}
	repo.schedules[schedule.ID] = schedule
	repo.batches[batch.ID] = batch
	repo.batchItems[batch.ID] = []*HostInspectionBatchItem{
		{BatchID: batch.ID, HostID: 1001, ReportID: report.ID, HostNameSnapshot: "app-01", HostIPSnapshot: "10.0.0.1", Status: HostInspectionStatusSuccess, HealthScore: 96, RiskLevel: HostInspectionRiskLow},
	}
	repo.reports[report.ID] = report

	inspectionUC := &HostInspectionUseCase{repo: repo, hostRepo: hostRepo, cfg: conf.HostInspectionConfig{}}
	dispatcher := &fakeScheduleAlertDispatcher{}
	uc := NewHostInspectionScheduleUseCase(repo, hostRepo, inspectionUC, conf.HostInspectionConfig{}, dispatcher)

	worked, err := uc.DispatchCompletedNotificationsOnce(context.Background())
	if err != nil {
		t.Fatalf("DispatchCompletedNotificationsOnce() error = %v", err)
	}
	if !worked {
		t.Fatal("DispatchCompletedNotificationsOnce() worked = false, want true")
	}
	if len(dispatcher.message.Attachments) != 1 {
		t.Fatalf("attachments len = %d, want 1", len(dispatcher.message.Attachments))
	}
	attachment := dispatcher.message.Attachments[0]
	if attachment.Filename != "HIB202606260001.docx" {
		t.Fatalf("attachment filename = %q, want HIB202606260001.docx", attachment.Filename)
	}
	if attachment.ContentType != "application/vnd.openxmlformats-officedocument.wordprocessingml.document" {
		t.Fatalf("attachment content type = %q", attachment.ContentType)
	}
	if len(attachment.Data) == 0 {
		t.Fatal("attachment data is empty")
	}
}

func TestDispatchCompletedNotificationsSkipsAttachmentWhenNoEmailChannel(t *testing.T) {
	repo := newFakeScheduleInspectionRepo()
	hostRepo := newFakeScheduleHostRepo()
	attachmentEnabled := true
	emailSupported := false
	schedule := &HostInspectionSchedule{
		Name:                         "daily",
		NotifyEnabled:                true,
		NotifyStatusesJSON:           mustScheduleTestJSON(t, []string{HostInspectionStatusSuccess}),
		NotifyEmailAttachmentEnabled: &attachmentEnabled,
		NotifyEmailAttachmentFormat:  "docx",
		NotifyChannelIDsJSON:         mustScheduleTestJSON(t, []uint{2}),
		LastBatchID:                  10,
		LastNotifiedBatchID:          0,
	}
	schedule.ID = 1
	batch := &HostInspectionBatch{
		BatchNo:      "HIB202606260001",
		BatchName:    "每日巡检",
		CollectMode:  HostInspectionModeQuick,
		MetricWindow: "24h",
		Status:       HostInspectionStatusSuccess,
		TotalHosts:   1,
		SuccessCount: 1,
	}
	batch.ID = 10
	repo.completedSchedules = []*HostInspectionSchedule{schedule}
	repo.schedules[schedule.ID] = schedule
	repo.batches[batch.ID] = batch

	inspectionUC := &HostInspectionUseCase{repo: repo, hostRepo: hostRepo, cfg: conf.HostInspectionConfig{}}
	dispatcher := &fakeScheduleAlertDispatcher{emailSupported: &emailSupported}
	uc := NewHostInspectionScheduleUseCase(repo, hostRepo, inspectionUC, conf.HostInspectionConfig{}, dispatcher)

	worked, err := uc.DispatchCompletedNotificationsOnce(context.Background())
	if err != nil {
		t.Fatalf("DispatchCompletedNotificationsOnce() error = %v", err)
	}
	if !worked {
		t.Fatal("DispatchCompletedNotificationsOnce() worked = false, want true")
	}
	if len(dispatcher.message.Attachments) != 0 {
		t.Fatalf("attachments len = %d, want 0", len(dispatcher.message.Attachments))
	}
	if len(repo.notifyResults) == 0 {
		t.Fatal("UpdateScheduleNotifyResult was not called")
	}
	got := repo.notifyResults[len(repo.notifyResults)-1]
	if got.status != HostInspectionStatusSuccess {
		t.Fatalf("notify result status = %q, want %q", got.status, HostInspectionStatusSuccess)
	}
	if got.errorMessage != "" {
		t.Fatalf("notify result error = %q, want empty", got.errorMessage)
	}
}

func TestDispatchCompletedNotificationsAutoEmailReportOnlyUsesEmailChannelsAndZip(t *testing.T) {
	repo := newFakeScheduleEmailLogRepo()
	hostRepo := newFakeScheduleHostRepo()
	finishedAt := time.Date(2026, 6, 26, 9, 3, 0, 0, time.UTC)
	emailReportEnabled := true
	schedule := &HostInspectionSchedule{
		Name:                          "daily",
		NotifyEnabled:                 true,
		NotifyChannelIDsJSON:          mustScheduleTestJSON(t, []uint{2, 5, 8}),
		NotifyStatusesJSON:            mustScheduleTestJSON(t, []string{HostInspectionStatusFailed}),
		NotifyEmailAttachmentFormat:   "docx",
		NotifyEmailReportEnabled:      &emailReportEnabled,
		NotifyEmailReportStatusesJSON: mustScheduleTestJSON(t, []string{HostInspectionStatusSuccess}),
		NotifyEmailReportScope:        HostInspectionEmailReportScopeBatchSummaryAndSingleZip,
		NotifyEmailReceiverEmailsJSON: mustScheduleTestJSON(t, []string{"ops@example.com", "dba@example.com"}),
		LastBatchID:                   10,
		CreatedBy:                     42,
		CreatedByName:                 "admin",
	}
	schedule.ID = 1
	batch := &HostInspectionBatch{
		BatchNo:      "HIB202606260001",
		BatchName:    "每日巡检",
		CollectMode:  HostInspectionModeQuick,
		MetricWindow: "24h",
		Status:       HostInspectionStatusSuccess,
		TotalHosts:   1,
		SuccessCount: 1,
		FinishedAt:   &finishedAt,
	}
	batch.ID = 10
	report := &HostInspectionReport{
		ReportNo:         "HIR202606260001",
		BatchID:          10,
		HostID:           1001,
		HostNameSnapshot: "app-01",
		HostIPSnapshot:   "10.0.0.1",
		ReportType:       HostInspectionReportTypeBatch,
		CollectMode:      HostInspectionModeQuick,
		MetricWindow:     "24h",
		Status:           HostInspectionStatusSuccess,
		HealthScore:      96,
		RiskLevel:        HostInspectionRiskLow,
		DataSourceStatus: "ok",
		GeneratedAt:      &finishedAt,
	}
	report.ID = 100
	repo.completedSchedules = []*HostInspectionSchedule{schedule}
	repo.schedules[schedule.ID] = schedule
	repo.batches[batch.ID] = batch
	repo.batchItems[batch.ID] = []*HostInspectionBatchItem{
		{BatchID: batch.ID, HostID: 1001, ReportID: report.ID, HostNameSnapshot: "app-01", HostIPSnapshot: "10.0.0.1", Status: HostInspectionStatusSuccess, HealthScore: 96, RiskLevel: HostInspectionRiskLow},
	}
	repo.reports[report.ID] = report

	inspectionUC := &HostInspectionUseCase{repo: repo, hostRepo: hostRepo, cfg: conf.HostInspectionConfig{}}
	dispatcher := &fakeScheduleAlertDispatcher{emailChannelIDs: []uint{5, 8}}
	uc := NewHostInspectionScheduleUseCase(repo, hostRepo, inspectionUC, conf.HostInspectionConfig{}, dispatcher)

	worked, err := uc.DispatchCompletedNotificationsOnce(context.Background())
	if err != nil {
		t.Fatalf("DispatchCompletedNotificationsOnce() error = %v", err)
	}
	if !worked {
		t.Fatal("DispatchCompletedNotificationsOnce() worked = false, want true")
	}
	if !reflect.DeepEqual(dispatcher.channelIDs, []uint{5, 8}) {
		t.Fatalf("dispatch channel IDs = %#v, want email IDs [5 8]", dispatcher.channelIDs)
	}
	if !reflect.DeepEqual(dispatcher.message.DirectEmails, []string{"ops@example.com", "dba@example.com"}) {
		t.Fatalf("direct emails = %#v, want configured receivers", dispatcher.message.DirectEmails)
	}
	if len(dispatcher.message.Attachments) != 2 {
		t.Fatalf("attachments len = %d, want 2", len(dispatcher.message.Attachments))
	}
	if dispatcher.message.Attachments[0].Filename != "HIB202606260001.docx" {
		t.Fatalf("summary attachment filename = %q, want HIB202606260001.docx", dispatcher.message.Attachments[0].Filename)
	}
	if dispatcher.message.Attachments[1].ContentType != "application/zip" {
		t.Fatalf("zip attachment content type = %q, want application/zip", dispatcher.message.Attachments[1].ContentType)
	}
	if len(repo.emailLogs) != 1 {
		t.Fatalf("email log len = %d, want 1", len(repo.emailLogs))
	}
	log := repo.emailLogs[0]
	if log.SourceType != HostInspectionEmailLogSourceSchedule || log.TargetType != HostInspectionEmailLogTargetBatch || log.Status != HostInspectionEmailLogStatusSuccess {
		t.Fatalf("email log basic fields = %#v", log)
	}
	if log.BatchID != batch.ID || log.ScheduleID != schedule.ID || log.CreatedBy != schedule.CreatedBy || log.CreatedByName != schedule.CreatedByName {
		t.Fatalf("email log target/operator fields = %#v", log)
	}
	if log.AttachmentScope != HostInspectionEmailReportScopeBatchSummaryAndSingleZip || log.AttachmentFormat != "docx" {
		t.Fatalf("email log attachment scope/format = %q/%q", log.AttachmentScope, log.AttachmentFormat)
	}
	if log.ReceiverCount != 2 {
		t.Fatalf("email log receiver count = %d, want 2", log.ReceiverCount)
	}
	assertEmailLogJSON(t, log.ChannelIDsJSON, []uint{5, 8})
	assertEmailLogJSON(t, log.ReceiverEmailsMaskedJSON, []string{"op***@example.com", "db***@example.com"})
	assertEmailLogJSON(t, log.AttachmentFilesJSON, []string{"HIB202606260001.docx", "HIB202606260001-host-reports.zip"})
}

func TestDispatchCompletedNotificationsAutoEmailProcessesWhenGeneralNotifyDisabled(t *testing.T) {
	repo := newFakeScheduleEmailLogRepo()
	hostRepo := newFakeScheduleHostRepo()
	finishedAt := time.Date(2026, 6, 26, 9, 3, 0, 0, time.UTC)
	emailReportEnabled := true
	schedule := &HostInspectionSchedule{
		Name:                          "daily",
		NotifyEnabled:                 false,
		NotifyChannelIDsJSON:          mustScheduleTestJSON(t, []uint{2, 5, 8}),
		NotifyStatusesJSON:            mustScheduleTestJSON(t, []string{HostInspectionStatusSuccess}),
		NotifyEmailAttachmentFormat:   "docx",
		NotifyEmailReportEnabled:      &emailReportEnabled,
		NotifyEmailReportStatusesJSON: mustScheduleTestJSON(t, []string{HostInspectionStatusSuccess}),
		NotifyEmailReportScope:        HostInspectionEmailReportScopeBatchSummary,
		LastBatchID:                   10,
		LastNotifiedBatchID:           0,
		CreatedBy:                     42,
		CreatedByName:                 "admin",
	}
	schedule.ID = 1
	batch := &HostInspectionBatch{
		BatchNo:      "HIB202606260001",
		BatchName:    "每日巡检",
		CollectMode:  HostInspectionModeQuick,
		MetricWindow: "24h",
		Status:       HostInspectionStatusSuccess,
		TotalHosts:   1,
		SuccessCount: 1,
		FinishedAt:   &finishedAt,
	}
	batch.ID = 10
	report := &HostInspectionReport{
		ReportNo:         "HIR202606260001",
		BatchID:          10,
		HostID:           1001,
		HostNameSnapshot: "app-01",
		HostIPSnapshot:   "10.0.0.1",
		ReportType:       HostInspectionReportTypeBatch,
		CollectMode:      HostInspectionModeQuick,
		MetricWindow:     "24h",
		Status:           HostInspectionStatusSuccess,
		HealthScore:      96,
		RiskLevel:        HostInspectionRiskLow,
		DataSourceStatus: "ok",
		GeneratedAt:      &finishedAt,
	}
	report.ID = 100
	repo.completedSchedules = []*HostInspectionSchedule{schedule}
	repo.schedules[schedule.ID] = schedule
	repo.batches[batch.ID] = batch
	repo.batchItems[batch.ID] = []*HostInspectionBatchItem{
		{BatchID: batch.ID, HostID: 1001, ReportID: report.ID, HostNameSnapshot: "app-01", HostIPSnapshot: "10.0.0.1", Status: HostInspectionStatusSuccess, HealthScore: 96, RiskLevel: HostInspectionRiskLow},
	}
	repo.reports[report.ID] = report

	inspectionUC := &HostInspectionUseCase{repo: repo, hostRepo: hostRepo, cfg: conf.HostInspectionConfig{}}
	dispatcher := &fakeScheduleAlertDispatcher{emailChannelIDs: []uint{5}}
	uc := NewHostInspectionScheduleUseCase(repo, hostRepo, inspectionUC, conf.HostInspectionConfig{}, dispatcher)

	worked, err := uc.DispatchCompletedNotificationsOnce(context.Background())
	if err != nil {
		t.Fatalf("DispatchCompletedNotificationsOnce() error = %v", err)
	}
	if !worked {
		t.Fatal("DispatchCompletedNotificationsOnce() worked = false, want true")
	}
	if !reflect.DeepEqual(dispatcher.channelIDs, []uint{5}) {
		t.Fatalf("dispatch channel IDs = %#v, want email IDs [5]", dispatcher.channelIDs)
	}
	if len(dispatcher.message.Attachments) != 1 {
		t.Fatalf("attachments len = %d, want 1", len(dispatcher.message.Attachments))
	}
	if len(repo.emailLogs) != 1 || repo.emailLogs[0].Status != HostInspectionEmailLogStatusSuccess {
		t.Fatalf("email logs = %#v, want one success log", repo.emailLogs)
	}
	if len(repo.notifyResults) == 0 || repo.notifyResults[len(repo.notifyResults)-1].status != HostInspectionStatusSuccess {
		t.Fatalf("notify results = %#v, want success", repo.notifyResults)
	}
}

func TestDispatchCompletedNotificationsAutoEmailNoEmailChannelFailsAndDoesNotDispatch(t *testing.T) {
	repo := newFakeScheduleEmailLogRepo()
	hostRepo := newFakeScheduleHostRepo()
	emailReportEnabled := true
	schedule := &HostInspectionSchedule{
		Name:                          "daily",
		NotifyEnabled:                 true,
		NotifyChannelIDsJSON:          mustScheduleTestJSON(t, []uint{2}),
		NotifyStatusesJSON:            mustScheduleTestJSON(t, []string{HostInspectionStatusFailed}),
		NotifyEmailAttachmentFormat:   "docx",
		NotifyEmailReportEnabled:      &emailReportEnabled,
		NotifyEmailReportStatusesJSON: mustScheduleTestJSON(t, []string{HostInspectionStatusSuccess}),
		NotifyEmailReportScope:        HostInspectionEmailReportScopeBatchSummaryAndSingleZip,
		LastBatchID:                   10,
	}
	schedule.ID = 1
	batch := &HostInspectionBatch{
		BatchNo:      "HIB202606260001",
		BatchName:    "每日巡检",
		CollectMode:  HostInspectionModeQuick,
		MetricWindow: "24h",
		Status:       HostInspectionStatusSuccess,
		TotalHosts:   1,
		SuccessCount: 1,
	}
	batch.ID = 10
	repo.completedSchedules = []*HostInspectionSchedule{schedule}
	repo.schedules[schedule.ID] = schedule
	repo.batches[batch.ID] = batch

	inspectionUC := &HostInspectionUseCase{repo: repo, hostRepo: hostRepo, cfg: conf.HostInspectionConfig{}}
	dispatcher := &fakeScheduleAlertDispatcher{emailChannelIDs: []uint{}}
	uc := NewHostInspectionScheduleUseCase(repo, hostRepo, inspectionUC, conf.HostInspectionConfig{}, dispatcher)

	worked, err := uc.DispatchCompletedNotificationsOnce(context.Background())
	if err == nil || !strings.Contains(err.Error(), "未配置启用的邮件通道") {
		t.Fatalf("DispatchCompletedNotificationsOnce() error = %v, want no email channel", err)
	}
	if !worked {
		t.Fatal("DispatchCompletedNotificationsOnce() worked = false, want true")
	}
	if dispatcher.message.AlertType != "" {
		t.Fatalf("dispatcher called with message %#v, want no dispatch", dispatcher.message)
	}
	if len(repo.emailLogs) != 0 {
		t.Fatalf("email log len = %d, want 0", len(repo.emailLogs))
	}
	if len(repo.notifyResults) == 0 {
		t.Fatal("UpdateScheduleNotifyResult was not called")
	}
	got := repo.notifyResults[len(repo.notifyResults)-1]
	if got.status != HostInspectionStatusFailed || !strings.Contains(got.errorMessage, "未配置启用的邮件通道") {
		t.Fatalf("notify result = %#v, want failed no email channel", got)
	}
}

func TestDispatchCompletedNotificationsAutoEmailRequiresExplicitChannelIDs(t *testing.T) {
	repo := newFakeScheduleEmailLogRepo()
	hostRepo := newFakeScheduleHostRepo()
	emailReportEnabled := true
	schedule := &HostInspectionSchedule{
		Name:                          "daily",
		NotifyEnabled:                 false,
		NotifyChannelIDsJSON:          mustScheduleTestJSON(t, []uint{}),
		NotifyEmailAttachmentFormat:   "docx",
		NotifyEmailReportEnabled:      &emailReportEnabled,
		NotifyEmailReportStatusesJSON: mustScheduleTestJSON(t, []string{HostInspectionStatusSuccess}),
		NotifyEmailReportScope:        HostInspectionEmailReportScopeBatchSummary,
		LastBatchID:                   10,
	}
	schedule.ID = 1
	batch := &HostInspectionBatch{
		BatchNo:      "HIB202606260001",
		BatchName:    "每日巡检",
		CollectMode:  HostInspectionModeQuick,
		MetricWindow: "24h",
		Status:       HostInspectionStatusSuccess,
		TotalHosts:   1,
		SuccessCount: 1,
	}
	batch.ID = 10
	repo.completedSchedules = []*HostInspectionSchedule{schedule}
	repo.schedules[schedule.ID] = schedule
	repo.batches[batch.ID] = batch

	inspectionUC := &HostInspectionUseCase{repo: repo, hostRepo: hostRepo, cfg: conf.HostInspectionConfig{}}
	dispatcher := &fakeScheduleAlertDispatcher{emailChannelIDs: []uint{5}}
	uc := NewHostInspectionScheduleUseCase(repo, hostRepo, inspectionUC, conf.HostInspectionConfig{}, dispatcher)

	worked, err := uc.DispatchCompletedNotificationsOnce(context.Background())
	if err == nil || !strings.Contains(err.Error(), "未配置启用的邮件通道") {
		t.Fatalf("DispatchCompletedNotificationsOnce() error = %v, want explicit email channel error", err)
	}
	if !worked {
		t.Fatal("DispatchCompletedNotificationsOnce() worked = false, want true")
	}
	if dispatcher.message.AlertType != "" {
		t.Fatalf("dispatcher called with message %#v, want no dispatch", dispatcher.message)
	}
	if len(repo.emailLogs) != 0 {
		t.Fatalf("email log len = %d, want 0", len(repo.emailLogs))
	}
}

func TestDispatchCompletedNotificationsAutoEmailLogUpdateFailureMarksNotifyFailed(t *testing.T) {
	repo := newFakeScheduleEmailLogRepo()
	repo.updateEmailLogErr = errors.New("email log update failed")
	hostRepo := newFakeScheduleHostRepo()
	finishedAt := time.Date(2026, 6, 26, 9, 3, 0, 0, time.UTC)
	emailReportEnabled := true
	schedule := &HostInspectionSchedule{
		Name:                          "daily",
		NotifyEnabled:                 false,
		NotifyChannelIDsJSON:          mustScheduleTestJSON(t, []uint{5}),
		NotifyEmailAttachmentFormat:   "docx",
		NotifyEmailReportEnabled:      &emailReportEnabled,
		NotifyEmailReportStatusesJSON: mustScheduleTestJSON(t, []string{HostInspectionStatusSuccess}),
		NotifyEmailReportScope:        HostInspectionEmailReportScopeBatchSummary,
		LastBatchID:                   10,
		LastNotifiedBatchID:           0,
	}
	schedule.ID = 1
	batch := &HostInspectionBatch{
		BatchNo:      "HIB202606260001",
		BatchName:    "每日巡检",
		CollectMode:  HostInspectionModeQuick,
		MetricWindow: "24h",
		Status:       HostInspectionStatusSuccess,
		TotalHosts:   1,
		SuccessCount: 1,
		FinishedAt:   &finishedAt,
	}
	batch.ID = 10
	report := &HostInspectionReport{
		ReportNo:         "HIR202606260001",
		BatchID:          10,
		HostID:           1001,
		HostNameSnapshot: "app-01",
		HostIPSnapshot:   "10.0.0.1",
		ReportType:       HostInspectionReportTypeBatch,
		CollectMode:      HostInspectionModeQuick,
		MetricWindow:     "24h",
		Status:           HostInspectionStatusSuccess,
		HealthScore:      96,
		RiskLevel:        HostInspectionRiskLow,
		DataSourceStatus: "ok",
		GeneratedAt:      &finishedAt,
	}
	report.ID = 100
	repo.completedSchedules = []*HostInspectionSchedule{schedule}
	repo.schedules[schedule.ID] = schedule
	repo.batches[batch.ID] = batch
	repo.batchItems[batch.ID] = []*HostInspectionBatchItem{
		{BatchID: batch.ID, HostID: 1001, ReportID: report.ID, HostNameSnapshot: "app-01", HostIPSnapshot: "10.0.0.1", Status: HostInspectionStatusSuccess, HealthScore: 96, RiskLevel: HostInspectionRiskLow},
	}
	repo.reports[report.ID] = report

	inspectionUC := &HostInspectionUseCase{repo: repo, hostRepo: hostRepo, cfg: conf.HostInspectionConfig{}}
	dispatcher := &fakeScheduleAlertDispatcher{emailChannelIDs: []uint{5}}
	uc := NewHostInspectionScheduleUseCase(repo, hostRepo, inspectionUC, conf.HostInspectionConfig{}, dispatcher)

	worked, err := uc.DispatchCompletedNotificationsOnce(context.Background())
	if !worked {
		t.Fatal("DispatchCompletedNotificationsOnce() worked = false, want true")
	}
	if !errors.Is(err, repo.updateEmailLogErr) {
		t.Fatalf("DispatchCompletedNotificationsOnce() error = %v, want %v", err, repo.updateEmailLogErr)
	}
	if len(repo.notifyResults) == 0 {
		t.Fatal("UpdateScheduleNotifyResult was not called")
	}
	got := repo.notifyResults[len(repo.notifyResults)-1]
	if got.status != HostInspectionStatusFailed || got.errorMessage != repo.updateEmailLogErr.Error() {
		t.Fatalf("notify result = %#v, want failed email log update", got)
	}
	if len(repo.emailLogs) != 1 || repo.emailLogs[0].Status != HostInspectionEmailLogStatusPending {
		t.Fatalf("email logs = %#v, want pending log after update failure", repo.emailLogs)
	}
}

func TestBuildScheduleEmailAttachmentDisabled(t *testing.T) {
	repo := newFakeScheduleInspectionRepo()
	hostRepo := newFakeScheduleHostRepo()
	attachmentEnabled := false
	schedule := &HostInspectionSchedule{NotifyEmailAttachmentEnabled: &attachmentEnabled, NotifyEmailAttachmentFormat: "docx"}
	batch := &HostInspectionBatch{Status: HostInspectionStatusSuccess}
	uc := NewHostInspectionScheduleUseCase(
		repo,
		hostRepo,
		&HostInspectionUseCase{repo: repo, hostRepo: hostRepo, cfg: conf.HostInspectionConfig{}},
		conf.HostInspectionConfig{},
		nil,
	)

	attachments, err := uc.buildScheduleEmailAttachment(context.Background(), schedule, batch)
	if err != nil {
		t.Fatalf("buildScheduleEmailAttachment() error = %v", err)
	}
	if attachments != nil {
		t.Fatalf("attachments = %#v, want nil", attachments)
	}
}

func TestBuildScheduleEmailReportAttachmentsScopeSingleZip(t *testing.T) {
	repo := newFakeScheduleInspectionRepo()
	hostRepo := newFakeScheduleHostRepo()
	finishedAt := time.Date(2026, 6, 26, 9, 3, 0, 0, time.UTC)
	schedule := &HostInspectionSchedule{
		NotifyEmailAttachmentFormat: "docx",
		NotifyEmailReportScope:      HostInspectionEmailReportScopeSingleReportsZip,
	}
	batch := &HostInspectionBatch{BatchNo: "HIB202606260001", Status: HostInspectionStatusSuccess}
	batch.ID = 10
	report := &HostInspectionReport{
		ReportNo:         "HIR202606260001",
		BatchID:          10,
		HostID:           1001,
		HostNameSnapshot: "app-01",
		HostIPSnapshot:   "10.0.0.1",
		ReportType:       HostInspectionReportTypeBatch,
		CollectMode:      HostInspectionModeQuick,
		MetricWindow:     "24h",
		Status:           HostInspectionStatusSuccess,
		GeneratedAt:      &finishedAt,
	}
	report.ID = 100
	repo.batches[batch.ID] = batch
	repo.batchItems[batch.ID] = []*HostInspectionBatchItem{
		{BatchID: batch.ID, HostID: 1001, ReportID: report.ID, HostNameSnapshot: "app-01", HostIPSnapshot: "10.0.0.1", Status: HostInspectionStatusSuccess},
	}
	repo.reports[report.ID] = report
	uc := NewHostInspectionScheduleUseCase(
		repo,
		hostRepo,
		&HostInspectionUseCase{repo: repo, hostRepo: hostRepo, cfg: conf.HostInspectionConfig{}},
		conf.HostInspectionConfig{},
		nil,
	)

	attachments, scope, err := uc.buildScheduleEmailReportAttachments(context.Background(), schedule, batch)
	if err != nil {
		t.Fatalf("buildScheduleEmailReportAttachments() error = %v", err)
	}
	if scope != HostInspectionEmailReportScopeSingleReportsZip {
		t.Fatalf("scope = %q, want %q", scope, HostInspectionEmailReportScopeSingleReportsZip)
	}
	if len(attachments) != 1 {
		t.Fatalf("attachments len = %d, want 1", len(attachments))
	}
	if attachments[0].ContentType != "application/zip" {
		t.Fatalf("content type = %q, want application/zip", attachments[0].ContentType)
	}
}

func TestHostInspectionScheduleUseCaseShouldNotifyStatus(t *testing.T) {
	schedule := &HostInspectionSchedule{}
	if !hostInspectionScheduleShouldNotifyStatus(schedule, HostInspectionStatusSuccess) {
		t.Fatal("default statuses should notify success")
	}
	if !hostInspectionScheduleShouldNotifyStatus(schedule, HostInspectionStatusPartialFailed) {
		t.Fatal("default statuses should notify partial_failed")
	}
	if !hostInspectionScheduleShouldNotifyStatus(schedule, HostInspectionStatusFailed) {
		t.Fatal("default statuses should notify failed")
	}
	if !hostInspectionScheduleShouldNotifyStatus(schedule, HostInspectionStatusTimeout) {
		t.Fatal("default statuses should notify timeout")
	}
	if hostInspectionScheduleShouldNotifyStatus(schedule, HostInspectionStatusCanceled) {
		t.Fatal("default statuses should not notify canceled")
	}

	schedule.NotifyStatusesJSON = mustScheduleTestJSON(t, []string{HostInspectionStatusFailed})
	if hostInspectionScheduleShouldNotifyStatus(schedule, HostInspectionStatusSuccess) {
		t.Fatal("custom statuses should not notify success")
	}
	if !hostInspectionScheduleShouldNotifyStatus(schedule, HostInspectionStatusFailed) {
		t.Fatal("custom statuses should notify failed")
	}
}

func TestBuildHostInspectionScheduleAlertMessage(t *testing.T) {
	now := time.Date(2026, 6, 25, 9, 0, 0, 0, time.Local)
	finishedAt := time.Date(2026, 6, 25, 9, 1, 2, 0, time.Local)
	uc := &HostInspectionScheduleUseCase{now: func() time.Time { return now }}
	schedule := &HostInspectionSchedule{
		Name:         "每日生产主机巡检",
		MetricWindow: "24h",
	}
	schedule.ID = 88
	batch := &HostInspectionBatch{
		BatchNo:      "HIB202606250001",
		Status:       HostInspectionStatusSuccess,
		MetricWindow: "24h",
		TotalHosts:   3,
		SuccessCount: 2,
		FailedCount:  1,
		RunningCount: 0,
		SkippedCount: 1,
		DurationMS:   2000,
		FinishedAt:   &finishedAt,
	}
	summary := &HostInspectionBatchSummaryVO{
		CriticalCount: 1,
		HighCount:     2,
		WarningCount:  3,
	}

	summary.Coverage = HostInspectionCoverage{Total: 6, Applicable: 6, Evaluated: 6, Passed: 3, Failed: 3}
	summary.AlertHistory = HostInspectionAlertHistory{PeriodStart: now.Add(-24 * time.Hour), PeriodEnd: now, DataStatus: "complete", Total: 1, Recovered: 1}
	message := uc.buildHostInspectionScheduleAlertMessage(schedule, batch, summary)
	if message.AlertType != "host_inspection_schedule_completed" {
		t.Fatalf("AlertType = %q", message.AlertType)
	}
	if message.ResourceType != "host_inspection_schedule" || message.ResourceID != schedule.ID {
		t.Fatalf("resource = %q/%d, want schedule %d", message.ResourceType, message.ResourceID, schedule.ID)
	}
	if message.ResourceTarget != schedule.Name {
		t.Fatalf("ResourceTarget = %q, want fallback schedule name", message.ResourceTarget)
	}
	if message.Metric != "host_inspection_batch_status" {
		t.Fatalf("Metric = %q", message.Metric)
	}
	if message.Severity != HostInspectionSeverityInfo {
		t.Fatalf("success Severity = %q, want info", message.Severity)
	}
	if message.Timestamp != "2026-06-25 09:00:00" {
		t.Fatalf("Timestamp = %q", message.Timestamp)
	}
	for _, line := range []string{
		"巡检计划：每日生产主机巡检",
		"报告编号：HIB202606250001",
		"执行状态：成功",
		"数据范围：最近 24 小时",
		"检查项 6",
		"共 1 次",
		"耗时：2秒",
		"完成时间：2026-06-25 09:01:02",
		"主机结果：总数 3，成功 2，失败 1，运行中 0，跳过 1",
		"巡检主机：-",
		"风险统计：严重 1，高危 2，警告 3，信息 0",
		"重点风险：3 条，明细请查看巡检报告",
	} {
		if !strings.Contains(message.Message, line) {
			t.Fatalf("message missing %q:\n%s", line, message.Message)
		}
	}

	for status, want := range map[string]string{
		HostInspectionStatusPartialFailed: HostInspectionSeverityWarning,
		HostInspectionStatusFailed:        HostInspectionSeverityCritical,
		HostInspectionStatusTimeout:       HostInspectionSeverityCritical,
	} {
		batch.Status = status
		if got := uc.buildHostInspectionScheduleAlertMessage(schedule, batch, summary).Severity; got != want {
			t.Fatalf("status %q severity = %q, want %q", status, got, want)
		}
	}
}

func TestBuildHostInspectionScheduleAlertMessageIncludesHostIPsAndRisks(t *testing.T) {
	now := time.Date(2026, 6, 25, 15, 53, 33, 0, time.Local)
	finishedAt := time.Date(2026, 6, 25, 15, 53, 33, 0, time.Local)
	uc := &HostInspectionScheduleUseCase{now: func() time.Time { return now }}
	schedule := &HostInspectionSchedule{
		Name:         "test",
		MetricWindow: "24h",
	}
	schedule.ID = 88
	batch := &HostInspectionBatch{
		BatchNo:      "HIB20260625155303023501",
		Status:       HostInspectionStatusSuccess,
		MetricWindow: "24h",
		TotalHosts:   2,
		SuccessCount: 1,
		FailedCount:  0,
		RunningCount: 0,
		SkippedCount: 0,
		DurationMS:   122,
		FinishedAt:   &finishedAt,
	}
	summary := &HostInspectionBatchSummaryVO{
		CriticalCount: 1,
		HighCount:     2,
		WarningCount:  2,
		Hosts: []*HostInspectionHostSummaryVO{
			{HostName: "mysql-01", HostIP: "192.168.1.12", Status: HostInspectionStatusSuccess, CriticalCount: 1, HighCount: 1},
			{HostName: "web-01", HostIP: "192.168.1.13", Status: HostInspectionStatusSuccess, WarningCount: 1},
		},
		PriorityFindings: []*HostInspectionPriorityFindingVO{
			{HostName: "mysql-01", HostIP: "192.168.1.12", Severity: HostInspectionSeverityHigh, Title: "Agent 心跳已过期"},
			{HostName: "web-01", HostIP: "192.168.1.13", Severity: HostInspectionSeverityWarning, Title: "挂载点磁盘使用率偏高"},
		},
	}

	summary.Coverage = HostInspectionCoverage{Total: 6, Applicable: 6, Evaluated: 6, Passed: 3, Failed: 3}
	summary.AlertHistory = HostInspectionAlertHistory{PeriodStart: now.Add(-24 * time.Hour), PeriodEnd: now, DataStatus: "complete", Total: 1, Recovered: 1}
	message := uc.buildHostInspectionScheduleAlertMessage(schedule, batch, summary)

	if message.ResourceType != "host_inspection_schedule" {
		t.Fatalf("ResourceType = %q", message.ResourceType)
	}
	if message.ResourceTarget != "192.168.1.12, 192.168.1.13" {
		t.Fatalf("ResourceTarget = %q", message.ResourceTarget)
	}
	for _, want := range []string{
		"巡检计划：test",
		"报告编号：HIB20260625155303023501",
		"执行状态：成功",
		"数据范围：最近 24 小时",
		"检查项 6",
		"共 1 次",
		"耗时：122毫秒",
		"完成时间：2026-06-25 15:53:33",
		"主机结果：总数 2，成功 1，失败 0，运行中 0，跳过 0",
		"巡检主机：192.168.1.12、192.168.1.13",
		"风险统计：严重 1，高危 2，警告 2，信息 0",
		"重点风险：",
		"1. 192.168.1.12 / mysql-01：Agent 心跳已过期（高危）",
		"2. 192.168.1.13 / web-01：挂载点磁盘使用率偏高（警告）",
	} {
		if !strings.Contains(message.Message, want) {
			t.Fatalf("message missing %q:\n%s", want, message.Message)
		}
	}
	if strings.Contains(message.Message, "域名：") || strings.Contains(message.Message, "目标：") {
		t.Fatalf("scheduled inspection message should not include domain/target labels:\n%s", message.Message)
	}
}

func TestBuildHostInspectionScheduleAlertMessageIncludesCardData(t *testing.T) {
	finishedAt := time.Date(2026, 6, 26, 11, 3, 39, 0, time.Local)
	now := time.Date(2026, 6, 26, 11, 3, 59, 0, time.Local)
	uc := &HostInspectionScheduleUseCase{now: func() time.Time { return now }}
	schedule := &HostInspectionSchedule{Name: "test", MetricWindow: "24h"}
	schedule.ID = 88
	batch := &HostInspectionBatch{
		BatchNo:      "HIB20260626110337332806",
		Status:       HostInspectionStatusSuccess,
		MetricWindow: "24h",
		TotalHosts:   1,
		SuccessCount: 1,
		FailedCount:  0,
		RunningCount: 0,
		SkippedCount: 0,
		DurationMS:   167,
		FinishedAt:   &finishedAt,
	}
	summary := &HostInspectionBatchSummaryVO{
		HighCount:    2,
		WarningCount: 2,
		Hosts: []*HostInspectionHostSummaryVO{
			{HostName: "host-88", HostIP: "192.168.1.88", Status: HostInspectionStatusSuccess},
		},
		PriorityFindings: []*HostInspectionPriorityFindingVO{
			{HostName: "192.168.1.88", HostIP: "192.168.1.88", Severity: HostInspectionSeverityHigh, Title: "SSH 敏感端口监听范围较大"},
		},
	}

	message := uc.buildHostInspectionScheduleAlertMessage(schedule, batch, summary)
	if message.Inspection == nil {
		t.Fatal("Inspection card data is nil")
	}
	card := message.Inspection
	if card.TaskName != "test" {
		t.Fatalf("TaskName = %q", card.TaskName)
	}
	if card.BatchNo != "HIB20260626110337332806" {
		t.Fatalf("BatchNo = %q", card.BatchNo)
	}
	if card.Result != "成功" {
		t.Fatalf("Result = %q", card.Result)
	}
	if card.MetricWindow != "最近 24 小时" {
		t.Fatalf("MetricWindow = %q", card.MetricWindow)
	}
	if card.Duration != "167毫秒" {
		t.Fatalf("Duration = %q", card.Duration)
	}
	if card.FinishedAt != "2026-06-26 11:03:39" {
		t.Fatalf("FinishedAt = %q", card.FinishedAt)
	}
	if card.TotalHosts != 1 || card.SuccessCount != 1 || card.FailedCount != 0 || card.RunningCount != 0 || card.SkippedCount != 0 {
		t.Fatalf("host counts = %#v", card)
	}
	if len(card.HostIPs) != 1 || card.HostIPs[0] != "192.168.1.88" {
		t.Fatalf("HostIPs = %#v", card.HostIPs)
	}
	if card.CriticalCount != 0 || card.HighCount != 2 || card.WarningCount != 2 || card.InfoCount != 0 {
		t.Fatalf("risk counts = critical %d high %d warning %d info %d", card.CriticalCount, card.HighCount, card.WarningCount, card.InfoCount)
	}
	if len(card.PriorityFindings) != 1 {
		t.Fatalf("PriorityFindings len = %d", len(card.PriorityFindings))
	}
	finding := card.PriorityFindings[0]
	if finding.HostIP != "192.168.1.88" || finding.HostName != "192.168.1.88" || finding.Title != "SSH 敏感端口监听范围较大" || finding.Severity != "高危" {
		t.Fatalf("finding = %#v", finding)
	}
	if message.Timestamp != "2026-06-26 11:03:59" {
		t.Fatalf("Timestamp = %q", message.Timestamp)
	}
}

func TestBuildHostInspectionScheduleAlertCardDataIncludesFailedHosts(t *testing.T) {
	schedule := &HostInspectionSchedule{Name: "daily", MetricWindow: "24h"}
	batch := &HostInspectionBatch{
		BatchNo:      "HIB202606260002",
		Status:       HostInspectionStatusPartialFailed,
		MetricWindow: "24h",
		TotalHosts:   2,
		SuccessCount: 1,
		FailedCount:  1,
		DurationMS:   61000,
	}
	summary := &HostInspectionBatchSummaryVO{
		Hosts: []*HostInspectionHostSummaryVO{
			{HostName: "api-01", HostIP: "192.168.1.14", Status: HostInspectionStatusFailed},
			{HostName: "web-01", HostIP: "192.168.1.15", Status: HostInspectionStatusSuccess},
		},
		FailedItems: []*HostInspectionFailedItemVO{
			{HostName: "api-01", HostIP: "192.168.1.14", Status: HostInspectionStatusFailed, ErrorMessage: "采集超时"},
		},
	}

	card := buildHostInspectionScheduleAlertCardData(schedule, batch, summary)
	if card == nil {
		t.Fatal("card data is nil")
	}
	if card.Result != "部分失败" {
		t.Fatalf("Result = %q", card.Result)
	}
	if card.Duration != "1分1秒" {
		t.Fatalf("Duration = %q", card.Duration)
	}
	if len(card.FailedHosts) != 1 {
		t.Fatalf("FailedHosts len = %d", len(card.FailedHosts))
	}
	failed := card.FailedHosts[0]
	if failed.HostIP != "192.168.1.14" || failed.HostName != "api-01" || failed.Status != "失败" || failed.Reason != "采集超时" {
		t.Fatalf("failed host = %#v", failed)
	}
	if len(card.HostIPs) != 2 || card.HostIPs[0] != "192.168.1.14" || card.HostIPs[1] != "192.168.1.15" {
		t.Fatalf("HostIPs = %#v", card.HostIPs)
	}
}

func TestInspectionNoticePreservesTotalsBeforeTruncation(t *testing.T) {
	batch := &HostInspectionBatch{BatchNo: "HIB-details", Status: HostInspectionStatusPartialFailed, TotalHosts: 12, FailedCount: 7, MetricWindow: "24h"}
	summary := &HostInspectionBatchSummaryVO{TotalHosts: 12, HighCount: 8, FailedHosts: 7}
	for i := 1; i <= 12; i++ {
		ip := fmt.Sprintf("10.0.0.%d", i)
		summary.Hosts = append(summary.Hosts, &HostInspectionHostSummaryVO{HostIP: ip})
		if i <= 8 {
			summary.PriorityFindings = append(summary.PriorityFindings, &HostInspectionPriorityFindingVO{HostIP: ip, Severity: HostInspectionSeverityHigh, Title: fmt.Sprintf("risk-%d", i)})
		}
		if i <= 7 {
			summary.FailedItems = append(summary.FailedItems, &HostInspectionFailedItemVO{HostIP: ip, Status: HostInspectionStatusFailed, ErrorMessage: fmt.Sprintf("failed-%d", i)})
		}
	}
	card := buildHostInspectionScheduleAlertCardData(nil, batch, summary)
	if len(card.HostIPs) != 10 || len(card.PriorityFindings) != 5 || len(card.FailedHosts) != 5 || card.PriorityFindingTotal != 8 || card.FailedHostTotal != 7 || card.HostIPs[0] != "10.0.0.1" {
		t.Fatalf("bounded card lost original totals: %+v", card)
	}
	message := buildHostInspectionScheduleMessage(nil, batch, summary)
	for _, want := range []string{"另有 3 条重点风险", "另有 2 台失败主机", "等 12 台", "risk-5", "failed-5"} {
		if !strings.Contains(message, want) {
			t.Fatalf("text and card details diverged: missing %q in %s", want, message)
		}
	}
	for _, omitted := range []string{"risk-6", "failed-6"} {
		if strings.Contains(message, omitted) {
			t.Fatalf("notice exceeded its detail budget: %s", omitted)
		}
	}
	// Summary generation already chooses representative findings. Its severity
	// totals must survive even when fewer examples reach the notice builder.
	summary.HighCount = 30
	card = buildHostInspectionScheduleAlertCardData(nil, batch, summary)
	if card.PriorityFindingTotal != 30 || !strings.Contains(buildHostInspectionScheduleMessage(nil, batch, summary), "另有 25 条重点风险") {
		t.Fatal("representative summary list replaced the real risk total")
	}
}

func TestBuildHostInspectionScheduleAlertMessagePrioritizesFailedAndRiskHostIPs(t *testing.T) {
	now := time.Date(2026, 6, 25, 16, 0, 0, 0, time.Local)
	finishedAt := time.Date(2026, 6, 25, 16, 0, 30, 0, time.Local)
	uc := &HostInspectionScheduleUseCase{now: func() time.Time { return now }}
	schedule := &HostInspectionSchedule{Name: "priority schedule", MetricWindow: "24h"}
	schedule.ID = 99
	batch := &HostInspectionBatch{
		BatchNo:      "HIB202606250003",
		Status:       HostInspectionStatusPartialFailed,
		MetricWindow: "24h",
		TotalHosts:   11,
		SuccessCount: 10,
		FailedCount:  1,
		DurationMS:   30000,
		FinishedAt:   &finishedAt,
	}
	summary := &HostInspectionBatchSummaryVO{
		Hosts: make([]*HostInspectionHostSummaryVO, 0, 11),
		FailedItems: []*HostInspectionFailedItemVO{
			{HostName: "risk-11", HostIP: "192.168.1.99", Status: HostInspectionStatusFailed, ErrorMessage: "采集超时"},
		},
		PriorityFindings: []*HostInspectionPriorityFindingVO{
			{HostName: "risk-11", HostIP: "192.168.1.99", Severity: HostInspectionSeverityHigh, Title: "Agent 心跳已过期"},
		},
	}
	for i := 1; i <= 10; i++ {
		summary.Hosts = append(summary.Hosts, &HostInspectionHostSummaryVO{
			HostName: fmt.Sprintf("healthy-%02d", i),
			HostIP:   fmt.Sprintf("10.0.0.%d", i),
			Status:   HostInspectionStatusSuccess,
		})
	}
	summary.Hosts = append(summary.Hosts, &HostInspectionHostSummaryVO{
		HostName: "risk-11",
		HostIP:   "192.168.1.99",
		Status:   HostInspectionStatusFailed,
	})

	message := uc.buildHostInspectionScheduleAlertMessage(schedule, batch, summary)

	if !strings.Contains(message.ResourceTarget, "192.168.1.99") {
		t.Fatalf("ResourceTarget should include failed/risk host IP:\n%s", message.ResourceTarget)
	}
	if !strings.Contains(message.Message, "巡检主机：192.168.1.99、10.0.0.1、10.0.0.2、10.0.0.3、10.0.0.4、10.0.0.5、10.0.0.6、10.0.0.7、10.0.0.8、10.0.0.9 等 11 台") {
		t.Fatalf("巡检主机 should prioritize failed/risk host IP:\n%s", message.Message)
	}
}

func TestBuildHostInspectionScheduleMessageLimitsPriorityFindingsAndShowsSummary(t *testing.T) {
	schedule := &HostInspectionSchedule{Name: "risk schedule", MetricWindow: "24h"}
	batch := &HostInspectionBatch{
		BatchNo:      "HIB202606250004",
		Status:       HostInspectionStatusPartialFailed,
		MetricWindow: "24h",
		TotalHosts:   7,
		SuccessCount: 7,
		DurationMS:   45000,
	}
	summary := &HostInspectionBatchSummaryVO{
		Hosts:            make([]*HostInspectionHostSummaryVO, 0, 7),
		PriorityFindings: make([]*HostInspectionPriorityFindingVO, 0, 7),
	}
	for i := 1; i <= 7; i++ {
		hostIP := fmt.Sprintf("10.0.1.%d", i)
		hostName := fmt.Sprintf("risk-%02d", i)
		summary.Hosts = append(summary.Hosts, &HostInspectionHostSummaryVO{
			HostName: hostName,
			HostIP:   hostIP,
			Status:   HostInspectionStatusSuccess,
		})
		summary.PriorityFindings = append(summary.PriorityFindings, &HostInspectionPriorityFindingVO{
			HostName: hostName,
			HostIP:   hostIP,
			Severity: HostInspectionSeverityHigh,
			Title:    fmt.Sprintf("风险项-%02d", i),
		})
	}

	message := buildHostInspectionScheduleMessage(schedule, batch, summary)
	for _, want := range []string{
		"重点风险：",
		"1. 10.0.1.1 / risk-01：风险项-01（高危）",
		"5. 10.0.1.5 / risk-05：风险项-05（高危）",
		"另有 2 条重点风险",
	} {
		if !strings.Contains(message, want) {
			t.Fatalf("message missing %q:\n%s", want, message)
		}
	}
	if strings.Contains(message, "6. 10.0.1.6 / risk-06") {
		t.Fatalf("message should truncate priority finding details after 5 entries:\n%s", message)
	}
}

func TestBuildHostInspectionScheduleMessageLimitsHostsAndShowsFailedHosts(t *testing.T) {
	schedule := &HostInspectionSchedule{Name: "large schedule", MetricWindow: "24h"}
	batch := &HostInspectionBatch{
		BatchNo:      "HIB202606250002",
		Status:       HostInspectionStatusPartialFailed,
		MetricWindow: "24h",
		TotalHosts:   12,
		SuccessCount: 5,
		FailedCount:  7,
		DurationMS:   61000,
	}
	summary := &HostInspectionBatchSummaryVO{
		Hosts: make([]*HostInspectionHostSummaryVO, 0, 12),
		FailedItems: []*HostInspectionFailedItemVO{
			{HostName: "api-01", HostIP: "192.168.1.14", Status: HostInspectionStatusFailed, ErrorMessage: "采集超时"},
			{HostName: "web-02", HostIP: "192.168.1.15", Status: HostInspectionStatusFailed, ErrorMessage: "巡检报告未生成"},
		},
	}
	for i := 3; i <= 7; i++ {
		summary.FailedItems = append(summary.FailedItems, &HostInspectionFailedItemVO{
			HostName:     fmt.Sprintf("failed-%02d", i),
			HostIP:       fmt.Sprintf("192.168.1.%d", 13+i),
			Status:       HostInspectionStatusFailed,
			ErrorMessage: fmt.Sprintf("失败原因-%02d", i),
		})
	}
	for i := 1; i <= 12; i++ {
		summary.Hosts = append(summary.Hosts, &HostInspectionHostSummaryVO{
			HostName: fmt.Sprintf("host-%02d", i),
			HostIP:   fmt.Sprintf("192.168.1.%d", i),
			Status:   HostInspectionStatusSuccess,
		})
	}

	message := buildHostInspectionScheduleMessage(schedule, batch, summary)
	for _, want := range []string{
		"巡检主机：192.168.1.14、192.168.1.15、192.168.1.16、192.168.1.17、192.168.1.18、192.168.1.19、192.168.1.20、192.168.1.1、192.168.1.2、192.168.1.3 等 12 台",
		"失败主机：",
		"1. 192.168.1.14 / api-01：采集超时",
		"2. 192.168.1.15 / web-02：巡检报告未生成",
		"5. 192.168.1.18 / failed-05：失败原因-05",
		"另有 2 台失败主机",
		"重点风险：无",
	} {
		if !strings.Contains(message, want) {
			t.Fatalf("message missing %q:\n%s", want, message)
		}
	}
	if strings.Contains(message, "6. 192.168.1.19 / failed-06") {
		t.Fatalf("message should truncate failed host details after 5 entries:\n%s", message)
	}
}

func TestBuildHostInspectionScheduleEmailSubjectUsesOpscenterBrand(t *testing.T) {
	subject := buildHostInspectionScheduleEmailSubject(
		&HostInspectionSchedule{Name: "nightly"},
		&HostInspectionBatch{BatchNo: "HIB202606270001"},
	)
	want := "opscenter 定时主机巡检报告 - nightly - HIB202606270001"
	if subject != want {
		t.Fatalf("subject = %q, want %q", subject, want)
	}
}

type fakeScheduleInspectionRepo struct {
	scheduleSeq             uint
	batchSeq                uint
	reportSeq               uint
	itemSeq                 uint
	schedules               map[uint]*HostInspectionSchedule
	batches                 map[uint]*HostInspectionBatch
	batchItems              map[uint][]*HostInspectionBatchItem
	reports                 map[uint]*HostInspectionReport
	findings                map[uint][]*HostInspectionFinding
	dueSchedule             *HostInspectionSchedule
	dueClaimed              bool
	runResults              []fakeScheduleRunResult
	notifyResults           []fakeScheduleNotifyResult
	completedSchedules      []*HostInspectionSchedule
	lastStatusAtCreateBatch string
}

type fakeScheduleRunResult struct {
	scheduleID   uint
	batchID      uint
	lastRunAt    time.Time
	nextRunAt    *time.Time
	status       string
	errorMessage string
}

type fakeScheduleNotifyResult struct {
	scheduleID   uint
	batchID      uint
	status       string
	errorMessage string
}

func newFakeScheduleInspectionRepo() *fakeScheduleInspectionRepo {
	return &fakeScheduleInspectionRepo{
		scheduleSeq: 100,
		batchSeq:    200,
		reportSeq:   300,
		itemSeq:     400,
		schedules:   make(map[uint]*HostInspectionSchedule),
		batches:     make(map[uint]*HostInspectionBatch),
		batchItems:  make(map[uint][]*HostInspectionBatchItem),
		reports:     make(map[uint]*HostInspectionReport),
		findings:    make(map[uint][]*HostInspectionFinding),
	}
}

func (r *fakeScheduleInspectionRepo) CreateReport(ctx context.Context, report *HostInspectionReport) error {
	r.reportSeq++
	report.ID = r.reportSeq
	r.reports[report.ID] = report
	return nil
}

func (r *fakeScheduleInspectionRepo) CreateBatch(ctx context.Context, batch *HostInspectionBatch, items []*HostInspectionBatchItem, reports []*HostInspectionReport) error {
	if r.dueSchedule != nil {
		r.lastStatusAtCreateBatch = r.dueSchedule.LastStatus
	}
	r.batchSeq++
	batch.ID = r.batchSeq
	if batch.CreatedAt.IsZero() {
		batch.CreatedAt = time.Now()
	}
	r.batches[batch.ID] = batch
	for i, report := range reports {
		r.reportSeq++
		report.ID = r.reportSeq
		report.BatchID = batch.ID
		report.ScheduleID = batch.ScheduleID
		if strings.TrimSpace(report.TriggerType) == "" {
			report.TriggerType = batch.TriggerType
		}
		r.reports[report.ID] = report
		if i < len(items) {
			r.itemSeq++
			items[i].ID = r.itemSeq
			items[i].BatchID = batch.ID
			items[i].ReportID = report.ID
			r.batchItems[batch.ID] = append(r.batchItems[batch.ID], items[i])
		}
	}
	return nil
}

func (r *fakeScheduleInspectionRepo) FinalizeReport(ctx context.Context, report *HostInspectionReport, findings []*HostInspectionFinding) (bool, error) {
	return true, nil
}
func (r *fakeScheduleInspectionRepo) UpdateReport(ctx context.Context, report *HostInspectionReport) error {
	r.reports[report.ID] = report
	return nil
}

func (r *fakeScheduleInspectionRepo) UpdateBatch(ctx context.Context, batch *HostInspectionBatch) error {
	r.batches[batch.ID] = batch
	return nil
}

func (r *fakeScheduleInspectionRepo) UpdateBatchItem(ctx context.Context, item *HostInspectionBatchItem) error {
	return nil
}

func (r *fakeScheduleInspectionRepo) ReplaceFindings(ctx context.Context, reportID uint, findings []*HostInspectionFinding) error {
	r.findings[reportID] = findings
	return nil
}

func (r *fakeScheduleInspectionRepo) GetReportByID(ctx context.Context, id uint) (*HostInspectionReport, error) {
	report := r.reports[id]
	if report == nil {
		return nil, gorm.ErrRecordNotFound
	}
	return report, nil
}

func (r *fakeScheduleInspectionRepo) GetReportsByIDs(ctx context.Context, ids []uint) ([]*HostInspectionReport, error) {
	result := make([]*HostInspectionReport, 0, len(ids))
	for _, id := range ids {
		if report := r.reports[id]; report != nil {
			result = append(result, report)
		}
	}
	return result, nil
}

func (r *fakeScheduleInspectionRepo) GetLatestReportByHostID(ctx context.Context, hostID uint) (*HostInspectionReport, error) {
	return nil, gorm.ErrRecordNotFound
}

func (r *fakeScheduleInspectionRepo) GetFindingsByReportID(ctx context.Context, reportID uint) ([]*HostInspectionFinding, error) {
	return r.findings[reportID], nil
}

func (r *fakeScheduleInspectionRepo) GetFindingsByReportIDs(ctx context.Context, reportIDs []uint) ([]*HostInspectionFinding, error) {
	result := make([]*HostInspectionFinding, 0)
	for _, id := range reportIDs {
		result = append(result, r.findings[id]...)
	}
	return result, nil
}

func (r *fakeScheduleInspectionRepo) ListFiringAlerts(ctx context.Context, hostID uint) ([]HostInspectionAlert, error) {
	return nil, nil
}

func (r *fakeScheduleInspectionRepo) ListReports(ctx context.Context, query HostInspectionReportQuery) ([]*HostInspectionReport, int64, error) {
	return nil, 0, nil
}

func (r *fakeScheduleInspectionRepo) ListBatches(ctx context.Context, query HostInspectionBatchQuery) ([]*HostInspectionBatch, int64, error) {
	result := make([]*HostInspectionBatch, 0, len(r.batches))
	for _, batch := range r.batches {
		result = append(result, batch)
	}
	return result, int64(len(result)), nil
}

func (r *fakeScheduleInspectionRepo) CreateSchedule(ctx context.Context, schedule *HostInspectionSchedule) error {
	r.scheduleSeq++
	schedule.ID = r.scheduleSeq
	if schedule.CreatedAt.IsZero() {
		schedule.CreatedAt = time.Now()
	}
	r.schedules[schedule.ID] = schedule
	return nil
}

func (r *fakeScheduleInspectionRepo) UpdateSchedule(ctx context.Context, schedule *HostInspectionSchedule) error {
	r.schedules[schedule.ID] = schedule
	return nil
}

func (r *fakeScheduleInspectionRepo) DeleteSchedule(ctx context.Context, id uint) error {
	delete(r.schedules, id)
	return nil
}

func (r *fakeScheduleInspectionRepo) GetScheduleByID(ctx context.Context, id uint) (*HostInspectionSchedule, error) {
	if r.dueSchedule != nil && r.dueSchedule.ID == id {
		return r.dueSchedule, nil
	}
	schedule := r.schedules[id]
	if schedule == nil {
		return nil, gorm.ErrRecordNotFound
	}
	return schedule, nil
}

func (r *fakeScheduleInspectionRepo) ListSchedules(ctx context.Context, query HostInspectionScheduleQuery) ([]*HostInspectionSchedule, int64, error) {
	result := make([]*HostInspectionSchedule, 0, len(r.schedules))
	for _, schedule := range r.schedules {
		if query.CreatedBy > 0 && schedule.CreatedBy != query.CreatedBy {
			continue
		}
		result = append(result, schedule)
	}
	return result, int64(len(result)), nil
}

func (r *fakeScheduleInspectionRepo) ClaimDueSchedule(ctx context.Context, now time.Time) (*HostInspectionSchedule, bool, error) {
	if !r.dueClaimed || r.dueSchedule == nil {
		return nil, false, nil
	}
	r.dueSchedule.LastStatus = "dispatching"
	r.dueSchedule.LastRunAt = &now
	r.dueSchedule.LastError = ""
	return r.dueSchedule, true, nil
}

func (r *fakeScheduleInspectionRepo) UpdateScheduleRunResult(ctx context.Context, scheduleID uint, batchID uint, lastRunAt time.Time, nextRunAt *time.Time, status string, errorMessage string) error {
	r.runResults = append(r.runResults, fakeScheduleRunResult{
		scheduleID:   scheduleID,
		batchID:      batchID,
		lastRunAt:    lastRunAt,
		nextRunAt:    nextRunAt,
		status:       status,
		errorMessage: errorMessage,
	})
	if r.dueSchedule != nil && r.dueSchedule.ID == scheduleID {
		r.dueSchedule.LastBatchID = batchID
		r.dueSchedule.LastRunAt = &lastRunAt
		r.dueSchedule.NextRunAt = nextRunAt
		r.dueSchedule.LastStatus = status
		r.dueSchedule.LastError = errorMessage
	}
	if schedule := r.schedules[scheduleID]; schedule != nil {
		schedule.LastBatchID = batchID
		schedule.LastRunAt = &lastRunAt
		schedule.NextRunAt = nextRunAt
		schedule.LastStatus = status
		schedule.LastError = errorMessage
	}
	return nil
}

func (r *fakeScheduleInspectionRepo) ListCompletedUnnotifiedSchedules(ctx context.Context, limit int) ([]*HostInspectionSchedule, error) {
	if limit <= 0 || limit > len(r.completedSchedules) {
		limit = len(r.completedSchedules)
	}
	result := make([]*HostInspectionSchedule, 0, limit)
	for _, schedule := range r.completedSchedules {
		if schedule == nil || schedule.LastBatchID == 0 || schedule.LastNotifiedBatchID == schedule.LastBatchID {
			continue
		}
		if !schedule.NotifyEnabled && !hostInspectionScheduleEmailReportEnabled(schedule) {
			continue
		}
		result = append(result, schedule)
		if len(result) >= limit {
			break
		}
	}
	return result, nil
}

func (r *fakeScheduleInspectionRepo) UpdateScheduleNotifyResult(ctx context.Context, scheduleID uint, batchID uint, status string, errorMessage string) error {
	r.notifyResults = append(r.notifyResults, fakeScheduleNotifyResult{
		scheduleID:   scheduleID,
		batchID:      batchID,
		status:       status,
		errorMessage: errorMessage,
	})
	return nil
}

func (r *fakeScheduleInspectionRepo) ListBatchesByScheduleID(ctx context.Context, scheduleID uint, query HostInspectionBatchQuery) ([]*HostInspectionBatch, int64, error) {
	result := make([]*HostInspectionBatch, 0)
	for _, batch := range r.batches {
		if batch.ScheduleID == scheduleID {
			result = append(result, batch)
		}
	}
	return result, int64(len(result)), nil
}

func (r *fakeScheduleInspectionRepo) GetPendingReport(ctx context.Context) (*HostInspectionReport, error) {
	return nil, gorm.ErrRecordNotFound
}

func (r *fakeScheduleInspectionRepo) GetRunningReportsOlderThan(ctx context.Context, cutoff time.Time, limit int) ([]*HostInspectionReport, error) {
	return nil, nil
}

func (r *fakeScheduleInspectionRepo) FindActiveReport(ctx context.Context, operatorID, hostID uint, mode string, since time.Time) (*HostInspectionReport, error) {
	return nil, gorm.ErrRecordNotFound
}

func (r *fakeScheduleInspectionRepo) FindReportByIdempotencyKey(ctx context.Context, operatorID uint, key string) (*HostInspectionReport, error) {
	return nil, gorm.ErrRecordNotFound
}

func (r *fakeScheduleInspectionRepo) ClaimReport(ctx context.Context, id uint, startedAt time.Time) (*HostInspectionReport, bool, error) {
	return nil, false, gorm.ErrRecordNotFound
}

func (r *fakeScheduleInspectionRepo) GetBatchByID(ctx context.Context, id uint) (*HostInspectionBatch, error) {
	batch := r.batches[id]
	if batch == nil {
		return nil, gorm.ErrRecordNotFound
	}
	return batch, nil
}

func (r *fakeScheduleInspectionRepo) GetBatchItems(ctx context.Context, batchID uint) ([]*HostInspectionBatchItem, error) {
	return r.batchItems[batchID], nil
}

func (r *fakeScheduleInspectionRepo) FindBatchByIdempotencyKey(ctx context.Context, operatorID uint, key string) (*HostInspectionBatch, error) {
	return nil, gorm.ErrRecordNotFound
}

func (r *fakeScheduleInspectionRepo) UpdateBatchItemByReport(ctx context.Context, report *HostInspectionReport) error {
	return nil
}

func (r *fakeScheduleInspectionRepo) RefreshBatchStatus(ctx context.Context, batchID uint) (*HostInspectionBatch, error) {
	return r.GetBatchByID(ctx, batchID)
}

func (r *fakeScheduleInspectionRepo) MarkRunningBatchesTimeout(ctx context.Context, cutoff time.Time) error {
	return nil
}

type fakeScheduleHostRepo struct {
	HostRepo
	hosts map[uint]*Host
}

func newFakeScheduleHostRepo() *fakeScheduleHostRepo {
	return &fakeScheduleHostRepo{hosts: make(map[uint]*Host)}
}

func (r *fakeScheduleHostRepo) Create(ctx context.Context, host *Host) error {
	r.hosts[host.ID] = host
	return nil
}

func (r *fakeScheduleHostRepo) CreateOrUpdate(ctx context.Context, host *Host) error {
	r.hosts[host.ID] = host
	return nil
}

func (r *fakeScheduleHostRepo) Update(ctx context.Context, host *Host) error {
	r.hosts[host.ID] = host
	return nil
}

func (r *fakeScheduleHostRepo) Delete(ctx context.Context, id uint) error {
	delete(r.hosts, id)
	return nil
}

func (r *fakeScheduleHostRepo) GetByID(ctx context.Context, id uint) (*Host, error) {
	host := r.hosts[id]
	if host == nil {
		return nil, gorm.ErrRecordNotFound
	}
	return host, nil
}

func (r *fakeScheduleHostRepo) List(ctx context.Context, query HostListQuery) ([]*Host, int64, error) {
	return nil, 0, nil
}

func (r *fakeScheduleHostRepo) MachineTypeFacets(ctx context.Context, query HostListQuery) (*HostMachineTypeFacets, error) {
	return &HostMachineTypeFacets{}, nil
}

func (r *fakeScheduleHostRepo) GetByGroupID(ctx context.Context, groupID uint) ([]*Host, error) {
	return nil, nil
}

func (r *fakeScheduleHostRepo) GetByIP(ctx context.Context, ip string) (*Host, error) {
	return nil, gorm.ErrRecordNotFound
}

func (r *fakeScheduleHostRepo) GetByCloudInstanceID(ctx context.Context, instanceID string) (*Host, error) {
	return nil, gorm.ErrRecordNotFound
}

func (r *fakeScheduleHostRepo) CountByCredentialID(ctx context.Context, credentialID uint) (int64, error) {
	return 0, nil
}

type fakeScheduleAlertDispatcher struct {
	message          HostInspectionScheduleAlertMessage
	channelIDs       []uint
	err              error
	emailSupported   *bool
	supportsEmailErr error
	emailChannelIDs  []uint
	emailChannelErr  error
}

func (d *fakeScheduleAlertDispatcher) Dispatch(message HostInspectionScheduleAlertMessage, channelIDs ...uint) (string, error) {
	d.message = message
	d.channelIDs = append([]uint(nil), channelIDs...)
	if d.err != nil {
		return "", d.err
	}
	return "email", nil
}

func (d *fakeScheduleAlertDispatcher) SupportsEmail(channelIDs ...uint) (bool, error) {
	if d.supportsEmailErr != nil {
		return false, d.supportsEmailErr
	}
	if d.emailSupported == nil {
		return true, nil
	}
	return *d.emailSupported, nil
}

func (d *fakeScheduleAlertDispatcher) EmailChannelIDs(channelIDs ...uint) ([]uint, error) {
	if d.emailChannelErr != nil {
		return nil, d.emailChannelErr
	}
	if d.emailChannelIDs != nil {
		return append([]uint(nil), d.emailChannelIDs...), nil
	}
	return append([]uint(nil), channelIDs...), nil
}

type fakeScheduleEmailLogRepo struct {
	*fakeScheduleInspectionRepo
	emailLogs         []*HostInspectionEmailLog
	updateEmailLogErr error
}

func newFakeScheduleEmailLogRepo() *fakeScheduleEmailLogRepo {
	return &fakeScheduleEmailLogRepo{fakeScheduleInspectionRepo: newFakeScheduleInspectionRepo()}
}

func (r *fakeScheduleEmailLogRepo) CreateEmailLog(ctx context.Context, log *HostInspectionEmailLog) error {
	log.ID = uint(len(r.emailLogs) + 1)
	r.emailLogs = append(r.emailLogs, copyHostInspectionEmailLogForTest(log))
	return nil
}

func (r *fakeScheduleEmailLogRepo) UpdateEmailLog(ctx context.Context, log *HostInspectionEmailLog) error {
	if r.updateEmailLogErr != nil {
		return r.updateEmailLogErr
	}
	for i := range r.emailLogs {
		if r.emailLogs[i].ID == log.ID {
			r.emailLogs[i] = copyHostInspectionEmailLogForTest(log)
			return nil
		}
	}
	r.emailLogs = append(r.emailLogs, copyHostInspectionEmailLogForTest(log))
	return nil
}

func (r *fakeScheduleEmailLogRepo) ListEmailLogs(ctx context.Context, query HostInspectionEmailLogQuery) ([]*HostInspectionEmailLog, int64, error) {
	return r.emailLogs, int64(len(r.emailLogs)), nil
}

func newScheduleTestHost(id uint, name, ip string) *Host {
	host := &Host{Name: name, IP: ip}
	host.ID = id
	return host
}

func hostInspectionStringPtr(value string) *string {
	return &value
}

func decodeScheduleTestUintSlice(t *testing.T, raw string) []uint {
	t.Helper()
	var values []uint
	if err := json.Unmarshal([]byte(raw), &values); err != nil {
		t.Fatalf("decode uint slice %q: %v", raw, err)
	}
	return values
}

func decodeScheduleTestStringSlice(t *testing.T, raw string) []string {
	t.Helper()
	var values []string
	if err := json.Unmarshal([]byte(raw), &values); err != nil {
		t.Fatalf("decode string slice %q: %v", raw, err)
	}
	return values
}

func mustScheduleTestJSON(t *testing.T, value any) string {
	t.Helper()
	data, err := json.Marshal(value)
	if err != nil {
		t.Fatalf("marshal json: %v", err)
	}
	return string(data)
}

var _ HostInspectionRepo = (*fakeScheduleInspectionRepo)(nil)
var _ HostRepo = (*fakeScheduleHostRepo)(nil)
var _ HostInspectionAlertDispatcher = (*fakeScheduleAlertDispatcher)(nil)
