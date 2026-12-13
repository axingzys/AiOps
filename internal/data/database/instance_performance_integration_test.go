package database

import (
	"context"
	"encoding/json"
	"net"
	"net/url"
	"os"
	"strconv"
	"strings"
	"testing"
	"time"

	dbbiz "github.com/ydcloud-dy/opshub/internal/biz/database"
	"gorm.io/driver/mysql"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"
)

func TestPostgreSQLAndRedisPerformanceSchedulerIntegration(t *testing.T) {
	dsn := os.Getenv("OPSHUB_PERFORMANCE_TEST_CONTROL_DSN")
	postgresURL := os.Getenv("OPSHUB_PERFORMANCE_TEST_PG_URL")
	redisAddress := os.Getenv("OPSHUB_PERFORMANCE_TEST_REDIS_ADDR")
	if dsn == "" || postgresURL == "" || redisAddress == "" {
		t.Skip("set disposable control MySQL, PostgreSQL and Redis test targets")
	}

	db, err := gorm.Open(mysql.Open(dsn), &gorm.Config{Logger: logger.Default.LogMode(logger.Silent)})
	if err != nil {
		t.Fatal("connect to disposable control database failed")
	}
	control, err := db.DB()
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = control.Close() })
	if err := db.AutoMigrate(&dbbiz.DatabaseInstance{}, &dbbiz.InstancePerformanceConfig{}, &dbbiz.InstancePerformanceSample{}, &dbbiz.InstancePerformanceMinute{}); err != nil {
		t.Fatal(err)
	}

	pg, err := url.Parse(postgresURL)
	if err != nil || pg.User == nil || pg.Port() == "" {
		t.Fatal("invalid fixture PostgreSQL URL")
	}
	pgPassword, _ := pg.User.Password()
	credentials := map[uint]*dbbiz.ConnectionCredential{
		1: {Username: pg.User.Username(), Password: pgPassword},
		2: {Password: os.Getenv("OPSHUB_PERFORMANCE_TEST_REDIS_PASSWORD")},
		3: {Password: os.Getenv("OPSHUB_PERFORMANCE_TEST_SENTINEL_PASSWORD")},
	}
	target := func(engine, address, database string, credentialID uint) dbbiz.DatabaseInstance {
		t.Helper()
		host, portText, err := net.SplitHostPort(address)
		if err != nil {
			t.Fatal("invalid disposable target address")
		}
		port, err := strconv.Atoi(portText)
		if err != nil {
			t.Fatal(err)
		}
		return dbbiz.DatabaseInstance{Name: engine, DBType: engine, Host: host, Port: port, DefaultDatabase: database,
			Status: dbbiz.DatabaseInstanceStatusEnabled, CredentialID: credentialID}
	}
	type engineFixture struct {
		instance dbbiz.DatabaseInstance
		mode     string
	}
	fixtures := []engineFixture{
		{target(dbbiz.DBTypePostgreSQL, pg.Host, strings.TrimPrefix(pg.Path, "/"), 1), ""},
		{target(dbbiz.DBTypeRedis, redisAddress, "", 2), "standalone"},
	}
	if cluster := os.Getenv("OPSHUB_PERFORMANCE_TEST_REDIS_CLUSTER_ADDR"); cluster != "" {
		fixtures = append(fixtures, engineFixture{target(dbbiz.DBTypeRedis, cluster, "", 2), "cluster"})
	}
	if sentinel := os.Getenv("OPSHUB_PERFORMANCE_TEST_SENTINEL_ADDR"); sentinel != "" {
		instance := target(dbbiz.DBTypeRedis, sentinel, "", 3)
		params, _ := json.Marshal(map[string]string{"masterName": "performance-master", "sentinelPassword": credentials[3].Password})
		instance.ConnectionParams = string(params)
		fixtures = append(fixtures, engineFixture{instance, "sentinel"})
	}

	instanceRepo := NewInstanceRepo(db)
	uc := dbbiz.NewUseCase(instanceRepo, nil, nil, nil, nil, nil, nil, nil, nil, nil, nil, nil, nil, nil, nil, nil,
		func(_ context.Context, id uint) (*dbbiz.ConnectionCredential, error) { return credentials[id], nil }, nil, nil)
	uc.WithInstancePerformance(NewInstancePerformanceRepo(db))
	ctx, cancel := context.WithTimeout(context.Background(), 36*time.Second)
	defer cancel()
	for i := range fixtures {
		instance := &fixtures[i].instance
		if err := instanceRepo.Create(ctx, instance); err != nil {
			t.Fatal(err)
		}
		if err := uc.ConfigureInstancePerformance(ctx, instance.ID, instance.DBType, true, 10); err != nil {
			t.Fatal(err)
		}
	}
	done := make(chan struct{})
	go func() { defer close(done); uc.RunInstancePerformanceScheduler(ctx) }()
	defer func() { cancel(); <-done }()

	waiting := make(map[uint]string)
	for {
		for _, fixture := range fixtures {
			instance := fixture.instance
			result, err := uc.GetInstancePerformance(ctx, instance.ID, instance.DBType, time.Hour, false)
			if err != nil {
				t.Fatal(err)
			}
			waiting[instance.ID] = result.Status
			if result.Status != "ok" || result.Latest == nil || result.Latest.Values.WindowSeconds == 0 {
				continue
			}
			if result.Engine != instance.DBType || len(result.Points) < 2 || result.Latest.Values.Connections == nil {
				t.Fatalf("expected complete %s history", instance.DBType)
			}
			if instance.DBType == dbbiz.DBTypePostgreSQL {
				if result.Latest.Role != "primary" || result.Latest.Values.TransactionsPS == nil ||
					result.Latest.Values.CommitsPS == nil || result.Latest.Values.TempBytesPS == nil {
					t.Fatalf("missing PostgreSQL transaction counters: %+v", result.Latest.Values)
				}
			} else {
				if result.Latest.Mode != fixture.mode || result.Latest.Values.UsedMemoryBytes == nil ||
					result.Latest.Values.OpsPerSecond == nil || result.Latest.Values.EvictedDelta == nil {
					t.Fatalf("missing Redis metrics for %s: %+v", fixture.mode, result.Latest)
				}
				if fixture.mode == "cluster" && result.Latest.PrimaryCount < 3 {
					t.Fatalf("cluster total did not cover all fixture primaries: %d", result.Latest.PrimaryCount)
				}
			}
			delete(waiting, instance.ID)
		}
		if len(waiting) == 0 {
			return
		}
		select {
		case <-ctx.Done():
			t.Fatalf("missing complete performance samples: %v", waiting)
		case <-time.After(400 * time.Millisecond):
		}
	}
}
