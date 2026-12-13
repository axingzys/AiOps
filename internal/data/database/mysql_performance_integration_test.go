package database

import (
	"context"
	"net"
	"os"
	"strconv"
	"testing"
	"time"

	mysqlDriver "github.com/go-sql-driver/mysql"
	dbbiz "github.com/ydcloud-dy/opshub/internal/biz/database"
	"gorm.io/driver/mysql"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"
)

func TestMySQLPerformanceSchedulerIntegration(t *testing.T) {
	dsn := os.Getenv("OPSHUB_MYSQL_PERFORMANCE_TEST_DSN")
	if dsn == "" {
		t.Skip("set OPSHUB_MYSQL_PERFORMANCE_TEST_DSN to a disposable MySQL database")
	}
	target, err := mysqlDriver.ParseDSN(dsn)
	if err != nil {
		t.Fatal("invalid test database DSN")
	}
	host, portText, err := net.SplitHostPort(target.Addr)
	if err != nil {
		t.Fatal("a TCP test database is required")
	}
	port, err := strconv.Atoi(portText)
	if err != nil {
		t.Fatal(err)
	}
	db, err := gorm.Open(mysql.Open(dsn), &gorm.Config{Logger: logger.Default.LogMode(logger.Silent)})
	if err != nil {
		t.Fatal("connect to disposable test database failed")
	}
	control, err := db.DB()
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = control.Close() })
	if err := db.AutoMigrate(&dbbiz.DatabaseInstance{}, &dbbiz.InstancePerformanceConfig{}, &dbbiz.InstancePerformanceSample{}, &dbbiz.InstancePerformanceMinute{}); err != nil {
		t.Fatal(err)
	}

	instanceRepo := NewInstanceRepo(db)
	repo := NewInstancePerformanceRepo(db)
	instance := &dbbiz.DatabaseInstance{
		Name: "Performance fixture", DBType: dbbiz.DBTypeMySQL, Host: host, Port: port,
		Status: dbbiz.DatabaseInstanceStatusEnabled, CredentialID: 1,
	}
	ctx, cancel := context.WithTimeout(context.Background(), 26*time.Second)
	defer cancel()
	if err := instanceRepo.Create(ctx, instance); err != nil {
		t.Fatal(err)
	}
	uc := dbbiz.NewUseCase(instanceRepo, nil, nil, nil, nil, nil, nil, nil, nil, nil, nil, nil, nil, nil, nil, nil,
		func(context.Context, uint) (*dbbiz.ConnectionCredential, error) {
			return &dbbiz.ConnectionCredential{Username: target.User, Password: target.Passwd}, nil
		}, nil, nil)
	uc.WithInstancePerformance(repo)

	before, err := uc.GetInstancePerformance(ctx, instance.ID, dbbiz.DBTypeMySQL, time.Hour, false)
	if err != nil || before.Status != "disabled" || before.Latest != nil || len(before.Points) != 0 {
		t.Fatalf("instance should start with monitoring off: %+v, %v", before, err)
	}
	if err := uc.ConfigureInstancePerformance(ctx, instance.ID, dbbiz.DBTypeMySQL, true, 10); err != nil {
		t.Fatal(err)
	}

	// Two workers share one durable schedule. Only one may sample each slot.
	runCtx, stop := context.WithCancel(ctx)
	done := make(chan struct{}, 2)
	for range 2 {
		go func() {
			uc.RunInstancePerformanceScheduler(runCtx)
			done <- struct{}{}
		}()
	}
	defer func() { stop(); <-done; <-done }()
	ticker := time.NewTicker(300 * time.Millisecond)
	defer ticker.Stop()

	for {
		result, err := uc.GetInstancePerformance(ctx, instance.ID, dbbiz.DBTypeMySQL, time.Hour, false)
		if err != nil {
			t.Fatal(err)
		}
		if result.Latest != nil && result.Latest.Values.QPS != nil {
			if result.Status != "ok" || result.Latest.Version == "" || result.Latest.MaxConnections == 0 ||
				len(result.Points) != 2 || result.Latest.Values.WindowSeconds < 4 || result.CapacityStatus != "denied" {
				t.Fatalf("expected two real samples and a usable rate: %+v", result)
			}
			if err := uc.ConfigureInstancePerformance(ctx, instance.ID, dbbiz.DBTypeMySQL, false, 10); err != nil {
				t.Fatal(err)
			}
			paused, err := uc.GetInstancePerformance(ctx, instance.ID, dbbiz.DBTypeMySQL, time.Hour, false)
			if err != nil || paused.Status != "disabled" || paused.Latest == nil || len(paused.Points) != 2 {
				t.Fatalf("pausing should preserve history: %+v, %v", paused, err)
			}
			return
		}
		select {
		case <-ctx.Done():
			t.Fatalf("real MySQL performance samples did not arrive: %+v", result)
		case <-ticker.C:
		}
	}
}
