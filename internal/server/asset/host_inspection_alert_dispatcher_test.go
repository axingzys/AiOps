package asset

import (
	"context"
	"reflect"
	"strings"
	"testing"

	assetbiz "github.com/ydcloud-dy/opshub/internal/biz/asset"
	monitormodel "github.com/ydcloud-dy/opshub/plugins/monitor/model"
	"gorm.io/driver/mysql"
	"gorm.io/gorm"
)

func TestConvertHostInspectionScheduleAlertMessageKeepsDirectEmailFields(t *testing.T) {
	input := assetbiz.HostInspectionScheduleAlertMessage{
		SubjectText:  "manual subject",
		DirectEmails: []string{"ops@example.com"},
	}

	converted := convertHostInspectionScheduleAlertMessage(input)
	if converted.SubjectText != "manual subject" {
		t.Fatalf("SubjectText = %q, want %q", converted.SubjectText, "manual subject")
	}
	if !reflect.DeepEqual(converted.DirectEmails, []string{"ops@example.com"}) {
		t.Fatalf("DirectEmails = %#v, want %#v", converted.DirectEmails, []string{"ops@example.com"})
	}

	input.DirectEmails[0] = "mutated@example.com"
	if converted.DirectEmails[0] != "ops@example.com" {
		t.Fatalf("DirectEmails should be copied defensively, got %#v", converted.DirectEmails)
	}
}

func TestConvertHostInspectionScheduleAlertCardData(t *testing.T) {
	input := &assetbiz.HostInspectionScheduleAlertCardData{
		TaskName:             "daily",
		BatchNo:              "HIB202606260001",
		Result:               "成功",
		MetricWindow:         "最近 24 小时",
		Duration:             "167毫秒",
		FinishedAt:           "2026-06-26 11:03:39",
		TotalHosts:           2,
		SuccessCount:         1,
		FailedCount:          1,
		RunningCount:         0,
		SkippedCount:         0,
		HostIPs:              []string{"192.168.1.12", "192.168.1.13"},
		CriticalCount:        0,
		HighCount:            2,
		WarningCount:         1,
		InfoCount:            0,
		PriorityFindingTotal: 12,
		FailedHostTotal:      7,
		PriorityFindings: []assetbiz.HostInspectionScheduleAlertFindingData{
			{HostName: "web-01", HostIP: "192.168.1.12", Severity: "高危", Title: "SSH 敏感端口监听范围较大"},
		},
		FailedHosts: []assetbiz.HostInspectionScheduleAlertFailedHostData{
			{HostName: "api-01", HostIP: "192.168.1.13", Status: "失败", Reason: "采集超时"},
		},
	}

	converted := convertHostInspectionScheduleAlertCardData(input)
	if converted == nil {
		t.Fatal("converted card is nil")
	}
	if converted.TaskName != input.TaskName || converted.BatchNo != input.BatchNo || converted.Result != input.Result {
		t.Fatalf("basic fields not copied: %#v", converted)
	}
	if converted.MetricWindow != input.MetricWindow || converted.Duration != input.Duration || converted.FinishedAt != input.FinishedAt {
		t.Fatalf("time/window fields not copied: %#v", converted)
	}
	if converted.TotalHosts != input.TotalHosts ||
		converted.SuccessCount != input.SuccessCount ||
		converted.FailedCount != input.FailedCount ||
		converted.RunningCount != input.RunningCount ||
		converted.SkippedCount != input.SkippedCount {
		t.Fatalf("host counts not copied: %#v", converted)
	}
	if converted.CriticalCount != input.CriticalCount ||
		converted.HighCount != input.HighCount ||
		converted.WarningCount != input.WarningCount ||
		converted.InfoCount != input.InfoCount {
		t.Fatalf("risk counts not copied: %#v", converted)
	}
	if converted.PriorityFindingTotal != input.PriorityFindingTotal || converted.FailedHostTotal != input.FailedHostTotal {
		t.Fatal("notification detail totals lost during dispatch conversion")
	}
	if !reflect.DeepEqual(converted.HostIPs, input.HostIPs) {
		t.Fatalf("HostIPs = %#v, want %#v", converted.HostIPs, input.HostIPs)
	}
	input.HostIPs[0] = "mutated"
	if converted.HostIPs[0] != "192.168.1.12" {
		t.Fatalf("HostIPs should be copied defensively, got %#v", converted.HostIPs)
	}
	if len(converted.PriorityFindings) != 1 || converted.PriorityFindings[0].Title != "SSH 敏感端口监听范围较大" {
		t.Fatalf("PriorityFindings = %#v", converted.PriorityFindings)
	}
	finding := converted.PriorityFindings[0]
	if finding.HostName != "web-01" || finding.HostIP != "192.168.1.12" || finding.Severity != "高危" || finding.Title != "SSH 敏感端口监听范围较大" {
		t.Fatalf("PriorityFindings fields = %#v", finding)
	}
	if len(converted.FailedHosts) != 1 {
		t.Fatalf("FailedHosts = %#v", converted.FailedHosts)
	}
	failed := converted.FailedHosts[0]
	if failed.HostName != "api-01" || failed.HostIP != "192.168.1.13" || failed.Status != "失败" || failed.Reason != "采集超时" {
		t.Fatalf("FailedHosts fields = %#v", failed)
	}
	if convertHostInspectionScheduleAlertCardData(nil) != nil {
		t.Fatal("nil input should convert to nil")
	}
}

func TestConvertHostInspectionEmailAttachments(t *testing.T) {
	input := []assetbiz.HostInspectionEmailAttachment{
		{Filename: "report.docx", ContentType: "application/docx", Data: []byte("abc")},
	}

	converted := convertHostInspectionEmailAttachments(input)
	if len(converted) != 1 {
		t.Fatalf("len(converted) = %d, want 1", len(converted))
	}
	if converted[0].Filename != "report.docx" {
		t.Fatalf("Filename = %q, want %q", converted[0].Filename, "report.docx")
	}
	if converted[0].ContentType != "application/docx" {
		t.Fatalf("ContentType = %q, want %q", converted[0].ContentType, "application/docx")
	}
	if string(converted[0].Data) != "abc" {
		t.Fatalf("Data = %q, want %q", string(converted[0].Data), "abc")
	}

	input[0].Data[0] = 'z'
	if string(converted[0].Data) != "abc" {
		t.Fatalf("Data should be copied defensively, got %q", string(converted[0].Data))
	}
}

func TestHostInspectionScheduleAlertDispatcherEmailChannelIDs(t *testing.T) {
	var capturedSQL string
	var capturedVars []any
	db, err := gorm.Open(mysql.New(mysql.Config{
		DSN:                       "gorm:gorm@tcp(localhost:9910)/gorm?charset=utf8&parseTime=True&loc=Local",
		SkipInitializeWithVersion: true,
	}), &gorm.Config{
		DryRun:                 true,
		DisableAutomaticPing:   true,
		SkipDefaultTransaction: true,
	})
	if err != nil {
		t.Fatalf("gorm.Open() error = %v", err)
	}
	if err := db.Callback().Query().After("gorm:query").Register("test:capture_email_channel_query", func(tx *gorm.DB) {
		capturedSQL = tx.Statement.SQL.String()
		capturedVars = append([]any(nil), tx.Statement.Vars...)
	}); err != nil {
		t.Fatalf("register callback error = %v", err)
	}

	dispatcher := &hostInspectionScheduleAlertDispatcher{db: db}
	ids, err := dispatcher.EmailChannelIDs(9, 3, 7)
	if err != nil {
		t.Fatalf("EmailChannelIDs() error = %v", err)
	}
	if ids != nil {
		t.Fatalf("ids = %#v, want nil in dry-run result", ids)
	}
	if !strings.Contains(capturedSQL, "SELECT `id` FROM `alert_channels`") {
		t.Fatalf("sql = %q, want id select from alert_channels", capturedSQL)
	}
	if !strings.Contains(capturedSQL, "enabled = ?") || !strings.Contains(capturedSQL, "channel_type = ?") || !strings.Contains(capturedSQL, "id IN (?,?,?)") {
		t.Fatalf("sql = %q, want enabled/email/id filters", capturedSQL)
	}
	if !strings.Contains(capturedSQL, "ORDER BY id ASC") {
		t.Fatalf("sql = %q, want id ASC order", capturedSQL)
	}
	if !reflect.DeepEqual(capturedVars, []any{true, "email", uint(9), uint(3), uint(7)}) {
		t.Fatalf("vars = %#v", capturedVars)
	}

	ids, err = (*hostInspectionScheduleAlertDispatcher)(nil).EmailChannelIDs(1)
	if err != nil {
		t.Fatalf("nil EmailChannelIDs() error = %v", err)
	}
	if ids != nil {
		t.Fatalf("nil dispatcher ids = %#v, want nil", ids)
	}
	ids, err = (&hostInspectionScheduleAlertDispatcher{}).EmailChannelIDs(1)
	if err != nil {
		t.Fatalf("nil db EmailChannelIDs() error = %v", err)
	}
	if ids != nil {
		t.Fatalf("nil db ids = %#v, want nil", ids)
	}
}

func TestHostInspectionAlertLogUsesMessageResourceType(t *testing.T) {
	tests := []struct {
		name         string
		resourceType string
		want         string
	}{
		{name: "message resource type", resourceType: "host_inspection_report", want: "host_inspection_report"},
		{name: "fallback schedule type", resourceType: " ", want: "host_inspection_schedule"},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var got string
			db, err := gorm.Open(mysql.New(mysql.Config{
				DSN:                       "gorm:gorm@tcp(localhost:9910)/gorm?charset=utf8&parseTime=True&loc=Local",
				SkipInitializeWithVersion: true,
			}), &gorm.Config{
				DryRun:                 true,
				DisableAutomaticPing:   true,
				SkipDefaultTransaction: true,
			})
			if err != nil {
				t.Fatalf("gorm.Open() error = %v", err)
			}
			if err := db.Callback().Create().Before("gorm:create").Register("test:capture_alert_log_resource_type", func(tx *gorm.DB) {
				alertLog, ok := tx.Statement.Dest.(*monitormodel.AlertLog)
				if ok {
					got = alertLog.ResourceType
				}
			}); err != nil {
				t.Fatalf("register callback error = %v", err)
			}

			dispatcher := &hostInspectionScheduleAlertDispatcher{db: db}
			err = dispatcher.writeAlertLog(context.Background(), assetbiz.HostInspectionScheduleAlertMessage{
				AlertType:      "host_inspection_report_email",
				ResourceType:   tt.resourceType,
				ResourceName:   "HIR-001",
				ResourceTarget: "10.0.0.1",
				Status:         "success",
				Message:        "sent",
			}, "email", "success", "")
			if err != nil {
				t.Fatalf("writeAlertLog() error = %v", err)
			}
			if got != tt.want {
				t.Fatalf("ResourceType = %q, want %q", got, tt.want)
			}
		})
	}
}
