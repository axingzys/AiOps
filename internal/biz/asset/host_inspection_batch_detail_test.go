package asset

import (
	"context"
	"errors"
	"reflect"
	"testing"

	"gorm.io/gorm"
)

type inspectionBatchDetailRepo struct {
	HostInspectionRepo
	ids []uint
	err error
}

func (r *inspectionBatchDetailRepo) GetBatchByID(context.Context, uint) (*HostInspectionBatch, error) {
	return &HostInspectionBatch{Model: gorm.Model{ID: 1}, TotalHosts: 3}, nil
}
func (r *inspectionBatchDetailRepo) GetBatchItems(context.Context, uint) ([]*HostInspectionBatchItem, error) {
	return []*HostInspectionBatchItem{{ReportID: 3}, {ReportID: 4}, {ReportID: 5}}, nil
}
func (r *inspectionBatchDetailRepo) GetReportsByIDs(_ context.Context, ids []uint) ([]*HostInspectionReport, error) {
	r.ids = ids
	return []*HostInspectionReport{
		{Model: gorm.Model{ID: 4}, DataSourceStatus: "ok", DataFreshnessJSON: "legacy-invalid-json"},
		{Model: gorm.Model{ID: 3}, DataSourceStatus: "partial", DataFreshnessJSON: `{"confidenceLevel":"medium"}`, FindingTotal: 1, WarningCount: 1, RiskLevel: "low"},
	}, r.err
}
func TestInspectionBatchDetailIncludesAssessmentAndWarnings(t *testing.T) {
	repo := &inspectionBatchDetailRepo{}
	uc := &HostInspectionUseCase{repo: repo}
	result, err := uc.GetBatch(context.Background(), 1)
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(repo.ids, []uint{3, 4, 5}) {
		t.Fatalf("reports were not loaded in one batch: %v", repo.ids)
	}
	if item := result.Items[0]; item.DataSourceStatus != "partial" || item.ConfidenceLevel != "medium" || item.WarningCount != 1 || item.FindingTotal != 1 {
		t.Fatalf("assessment not matched by report ID: %+v", item)
	}
	if result.Items[1].ConfidenceLevel != "" || result.Items[2].DataSourceStatus != "" {
		t.Fatal("missing historical assessment must stay unknown")
	}
	repo.err = errors.New("database unavailable")
	if _, err := uc.GetBatch(context.Background(), 1); !errors.Is(err, repo.err) {
		t.Fatalf("report lookup error was lost: %v", err)
	}
}
