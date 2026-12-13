package asset

import (
	"context"
	"errors"
	"os"
	"strings"
	"sync"
	"testing"

	mysqldriver "github.com/go-sql-driver/mysql"
	assetbiz "github.com/ydcloud-dy/opshub/internal/biz/asset"
	"github.com/ydcloud-dy/opshub/internal/conf"
	"gorm.io/driver/mysql"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"
)

func TestHostInspectionTemplateRepository(t *testing.T) {
	dsn := os.Getenv("OPSHUB_HOST_INSPECTION_TEST_DSN")
	if dsn == "" {
		t.Skip("OPSHUB_HOST_INSPECTION_TEST_DSN is not set")
	}
	cfg, err := mysqldriver.ParseDSN(dsn)
	if err != nil || cfg.DBName != "host_inspection_test" {
		t.Fatal("requires disposable host_inspection_test database")
	}
	db, err := gorm.Open(mysql.Open(dsn), &gorm.Config{Logger: logger.Default.LogMode(logger.Silent)})
	if err != nil {
		t.Fatal(err)
	}
	sqlDB, _ := db.DB()
	t.Cleanup(func() { _ = sqlDB.Close() })
	if err = db.AutoMigrate(&assetbiz.HostInspectionTemplate{}, &assetbiz.HostInspectionSchedule{}, &assetbiz.HostInspectionReport{}, &assetbiz.HostInspectionBatch{}, &assetbiz.HostInspectionFinding{}); err != nil {
		t.Fatal(err)
	}
	if err = db.Session(&gorm.Session{AllowGlobalUpdate: true}).Unscoped().Delete(&assetbiz.HostInspectionSchedule{}).Error; err != nil {
		t.Fatal(err)
	}
	if err = db.Session(&gorm.Session{AllowGlobalUpdate: true}).Unscoped().Delete(&assetbiz.HostInspectionTemplate{}).Error; err != nil {
		t.Fatal(err)
	}
	repo := &hostInspectionRepo{db: db}
	uc := assetbiz.NewHostInspectionUseCase(repo, nil, nil, nil, nil, conf.HostInspectionConfig{}, conf.AgentConfig{})
	ctx := context.Background()
	t.Run("builtin seeding is concurrent and idempotent", func(t *testing.T) {
		var wg sync.WaitGroup
		errs := make(chan error, 4)
		for i := 0; i < 4; i++ {
			wg.Add(1)
			go func() { defer wg.Done(); _, err := uc.ListInspectionTemplates(ctx, 7); errs <- err }()
		}
		wg.Wait()
		close(errs)
		for err := range errs {
			if err != nil {
				t.Fatal(err)
			}
		}
		list, err := uc.ListInspectionTemplates(ctx, 7)
		if err != nil || len(list) != 3 {
			t.Fatalf("builtin templates = %d, %v", len(list), err)
		}
		if err = uc.DeleteInspectionTemplate(ctx, list[0].ID, 7); !errors.Is(err, assetbiz.ErrInspectionTemplateForbidden) {
			t.Fatalf("deleted builtin: %v", err)
		}
	})
	req := assetbiz.HostInspectionTemplateRequest{Name: "production", Categories: []string{"resource"}, Thresholds: map[string]float64{"cpuWarning": 81, "cpuHigh": 95}}
	created, err := uc.SaveInspectionTemplate(ctx, 0, req, 7)
	if err != nil {
		t.Fatal(err)
	}
	if _, err = uc.GetInspectionTemplate(ctx, created.ID, 8); !errors.Is(err, assetbiz.ErrInspectionTemplateForbidden) {
		t.Fatalf("owner bypass: %v", err)
	}
	foreign, err := uc.ListInspectionTemplates(ctx, 8)
	if err != nil || len(foreign) != 3 {
		t.Fatalf("private template in another owner's list: %d %v", len(foreign), err)
	}
	report := &assetbiz.HostInspectionReport{}
	assetbiz.ApplyHostInspectionTemplateSnapshot(report, created.HostInspectionTemplateSnapshot)
	originalHash := report.TemplateSnapshotHash
	t.Run("concurrent edits use an optimistic version", func(t *testing.T) {
		req.Version = created.Version
		var wg sync.WaitGroup
		errs := make(chan error, 2)
		for i := 0; i < 2; i++ {
			wg.Add(1)
			go func() { defer wg.Done(); _, err := uc.SaveInspectionTemplate(ctx, created.ID, req, 7); errs <- err }()
		}
		wg.Wait()
		close(errs)
		success, conflicts := 0, 0
		for err := range errs {
			if err == nil {
				success++
			} else if errors.Is(err, assetbiz.ErrInspectionTemplateConflict) {
				conflicts++
			} else {
				t.Fatal(err)
			}
		}
		if success != 1 || conflicts != 1 {
			t.Fatalf("writes/conflicts=%d/%d", success, conflicts)
		}
	})
	schedule := &assetbiz.HostInspectionSchedule{Name: "retains-template", TemplateID: created.ID, CreatedBy: 7}
	if err = db.Create(schedule).Error; err != nil {
		t.Fatal(err)
	}
	if err = uc.DeleteInspectionTemplate(ctx, created.ID, 7); !errors.Is(err, assetbiz.ErrInspectionTemplateInUse) {
		t.Fatalf("deleted scheduled template: %v", err)
	}
	if err = db.Delete(schedule).Error; err != nil {
		t.Fatal(err)
	}
	if err = uc.DeleteInspectionTemplate(ctx, created.ID, 7); err != nil {
		t.Fatal(err)
	}
	if _, err = uc.GetInspectionTemplate(ctx, created.ID, 7); !errors.Is(err, gorm.ErrRecordNotFound) {
		t.Fatalf("deleted template readable: %v", err)
	}
	restored, err := assetbiz.DecodeHostInspectionTemplateSnapshot(report.TemplateSnapshotJSON)
	if err != nil || restored.Thresholds.CPUWarning != 81 || report.TemplateSnapshotHash != originalHash {
		t.Fatalf("deletion invalidated old execution: %#v %v", restored, err)
	}
	t.Run("SQL migration can be applied twice", func(t *testing.T) {
		raw, err := os.ReadFile("../../../migrations/20261013_host_inspection_templates.sql")
		if err != nil {
			t.Fatal(err)
		}
		conn, err := sqlDB.Conn(ctx)
		if err != nil {
			t.Fatal(err)
		}
		defer conn.Close()
		for run := 0; run < 2; run++ {
			for _, stmt := range strings.Split(string(raw), ";") {
				if strings.TrimSpace(stmt) == "" {
					continue
				}
				if _, err = conn.ExecContext(ctx, stmt); err != nil {
					t.Fatalf("migration pass %d: %v", run, err)
				}
			}
		}
	})
}
