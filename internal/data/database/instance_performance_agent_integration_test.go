package database

import (
	"context"
	"errors"
	"os"
	"testing"
	"time"

	dbbiz "github.com/ydcloud-dy/opshub/internal/biz/database"
	"github.com/ydcloud-dy/opshub/pkg/agentdb"
	"gorm.io/driver/mysql"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"
)

func TestInstancePerformanceAgentCutoverIntegration(t *testing.T) {
	dsn := os.Getenv("OPSHUB_MYSQL_PERFORMANCE_TEST_DSN")
	if dsn == "" {
		t.Skip("set OPSHUB_MYSQL_PERFORMANCE_TEST_DSN to a disposable MySQL database")
	}
	db, err := gorm.Open(mysql.Open(dsn), &gorm.Config{Logger: logger.Default.LogMode(logger.Silent)})
	if err != nil {
		t.Fatal("connect to disposable test database failed")
	}
	sqlDB, err := db.DB()
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = sqlDB.Close() })
	if err := db.AutoMigrate(&dbbiz.DatabaseInstance{}, &dbbiz.InstancePerformanceConfig{}, &dbbiz.InstancePerformanceSample{}, &dbbiz.DatabaseCapacitySnapshot{}); err != nil {
		t.Fatal(err)
	}
	instanceRepo, repo := NewInstanceRepo(db), NewInstancePerformanceRepo(db)
	capacityRepo := NewCapacitySnapshotRepo(db)
	uc := dbbiz.NewUseCase(instanceRepo, nil, nil, nil, nil, nil, nil, nil, nil, nil, nil, nil, nil, capacityRepo, nil, nil, nil, nil, nil)
	uc.WithInstancePerformance(repo)
	ctx := context.Background()
	instance := &dbbiz.DatabaseInstance{
		Name: "Agent performance cutover", DBType: dbbiz.DBTypeMySQL, Host: "db.example", Port: 3306,
		Status: dbbiz.DatabaseInstanceStatusEnabled, CredentialID: 1,
	}
	if err := instanceRepo.Create(ctx, instance); err != nil {
		t.Fatal(err)
	}
	if err := uc.ConfigureInstancePerformance(ctx, instance.ID, dbbiz.DBTypeMySQL, true, 10); err != nil {
		t.Fatal(err)
	}
	trial, err := uc.StartInstancePerformanceAgentTrial(ctx, instance.ID, 41, "Collector", "127.0.0.1:3306", "local-test")
	if err != nil {
		t.Fatal(err)
	}
	config, err := repo.GetConfig(ctx, instance.ID)
	if err != nil || config == nil || config.Collector != dbbiz.PerformanceCollectorServer {
		t.Fatalf("trial changed the serving collector: %+v, %v", config, err)
	}
	assignments, err := uc.InstancePerformanceAgentAssignments(ctx, 41, agentdb.CapacityMinimumVersion)
	if err != nil || len(assignments.Performance) != 1 || !assignments.Performance[0].Trial {
		t.Fatalf("expected one bound test assignment, got %+v, %v", assignments, err)
	}
	report := agentdb.PerformanceReport{
		InstanceID: instance.ID, Revision: trial.Revision, SampledAt: time.Now(),
		Result: agentdb.ReadMySQLPerformance(ctx, sqlDB),
	}
	if report.Result.Status != agentdb.StatusOK {
		t.Fatalf("reading MySQL status failed: %s", report.Result.Status)
	}
	report.SampledAt = time.Now()
	if err := uc.ReportInstancePerformanceAgent(ctx, 42, report); !errors.Is(err, dbbiz.ErrPerformanceAgentAssignment) {
		t.Fatalf("unassigned host report received %v", err)
	}
	if err := uc.ReportInstancePerformanceAgent(ctx, 41, report); err != nil {
		t.Fatal(err)
	}
	claimed, err := repo.Claim(ctx, *config, "server-in-flight", time.Now().Add(time.Second), time.Now().Add(time.Minute))
	if err != nil || !claimed {
		t.Fatalf("server collector should still be available after trial, %v", err)
	}
	if err := uc.ConfigureInstancePerformanceCollector(ctx, instance.ID, dbbiz.DBTypeMySQL, true, 10, dbbiz.PerformanceCollectorAgent, trial.Revision, nil); err != nil {
		t.Fatal(err)
	}
	if claimed, err := repo.Claim(ctx, *config, "server-retry", time.Now().Add(time.Hour), time.Now().Add(2*time.Hour)); err != nil || claimed {
		t.Fatalf("server acquired Agent assignment: %v", err)
	}
	if err := repo.Complete(ctx, instance.ID, "server-in-flight", &dbbiz.InstancePerformanceSample{}, time.Now(), 0); err != nil {
		t.Fatal(err)
	}
	assignments, err = uc.InstancePerformanceAgentAssignments(ctx, 41, agentdb.CapacityMinimumVersion)
	if err != nil || len(assignments.Performance) != 1 || assignments.Performance[0].Trial {
		t.Fatalf("expected a periodic Agent assignment, got %+v, %v", assignments, err)
	}
	report.Revision = assignments.Performance[0].Revision
	report.SampledAt = time.Now()
	for range 2 {
		if err := uc.ReportInstancePerformanceAgent(ctx, 41, report); err != nil {
			t.Fatal(err)
		}
	}
	config, err = repo.GetConfig(ctx, instance.ID)
	if err != nil {
		t.Fatal(err)
	}
	samples, err := repo.Trend(ctx, instance.ID, config.Agent.TargetKey, time.Now().Add(-time.Hour), time.Now().Add(time.Second))
	if err != nil || len(samples) != 1 {
		t.Fatalf("expected one sample after duplicate, got %d, %v", len(samples), err)
	}
	if samples[0].Values == nil || samples[0].Values.Connections == nil || samples[0].Values.QPS != nil {
		t.Fatal("first Agent sample should provide gauges and start a new rate baseline")
	}
	time.Sleep(20 * time.Millisecond)
	report.SampledAt = time.Now()
	report.Result.Counters["questions"]++
	if err := uc.ReportInstancePerformanceAgent(ctx, 41, report); err != nil {
		t.Fatal(err)
	}
	overview, err := uc.GetInstancePerformance(ctx, instance.ID, dbbiz.DBTypeMySQL, time.Hour, false)
	if err != nil || overview.Collector != dbbiz.PerformanceCollectorAgent || overview.Latest == nil || overview.Latest.Values.QPS == nil {
		t.Fatalf("Agent data was not exposed to the overview: %+v, %v", overview, err)
	}
	capacityEnabled := true
	if err := uc.ConfigureInstancePerformanceCollector(ctx, instance.ID, dbbiz.DBTypeMySQL, true, 10, dbbiz.PerformanceCollectorAgent, "", &capacityEnabled); err != nil {
		t.Fatal(err)
	}
	capacityConfig, err := repo.GetConfig(ctx, instance.ID)
	if err != nil || !capacityConfig.ChangedAt.Equal(config.ChangedAt) || capacityConfig.Agent.Revision != config.Agent.Revision {
		t.Fatalf("capacity activation changed the performance baseline: %+v, %v", capacityConfig, err)
	}
	assignments, err = uc.InstancePerformanceAgentAssignments(ctx, 41, agentdb.CapacityMinimumVersion)
	if err != nil || len(assignments.Capacity) != 1 {
		t.Fatalf("expected one automatic capacity task, got %+v, %v", assignments.Capacity, err)
	}
	catalog, err := agentdb.ReadMySQLCapacity(ctx, sqlDB, true, agentdb.MaxCapacityObjects)
	if err != nil {
		t.Fatal(err)
	}
	capacityReport := agentdb.CapacityReport{
		InstanceID: instance.ID, RequestID: assignments.Capacity[0].RequestID, SampledAt: time.Now(),
		Status: agentdb.StatusOK, Catalog: catalog,
	}
	if err := uc.ReportAgentCapacity(ctx, 42, capacityReport); !errors.Is(err, dbbiz.ErrPerformanceAgentAssignment) {
		t.Fatalf("unassigned capacity report returned %v", err)
	}
	for range 2 {
		if err := uc.ReportAgentCapacity(ctx, 41, capacityReport); err != nil {
			t.Fatal(err)
		}
	}
	scoped := dbbiz.WithDatabaseTarget(ctx, dbbiz.DatabaseTarget{InstanceID: instance.ID})
	points, err := capacityRepo.ListInstanceTrend(scoped, instance.ID, time.Time{})
	if err != nil || len(points) != 1 || points[0].SchemaCount != len(catalog.Schemas) || points[0].TableCount != len(catalog.Tables) {
		t.Fatalf("automatic Agent capacity snapshot or deduplication failed: %+v, %v", points, err)
	}
	assignments, err = uc.InstancePerformanceAgentAssignments(ctx, 41, agentdb.CapacityMinimumVersion)
	if err != nil || len(assignments.Capacity) != 0 {
		t.Fatalf("completed capacity snapshot was scheduled again: %+v, %v", assignments.Capacity, err)
	}

	onDemand, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	manualResult := make(chan error, 1)
	go func() {
		result, err := uc.CollectCapacitySnapshotForUser(onDemand, instance.ID, dbbiz.QueryOperator{})
		if err == nil && (result == nil || result.Message != "Agent 容量快照采集完成") {
			err = errors.New("manual request did not return its Agent snapshot")
		}
		manualResult <- err
	}()
	for onDemand.Err() == nil {
		assignments, err = uc.InstancePerformanceAgentAssignments(onDemand, 41, agentdb.CapacityMinimumVersion)
		if err != nil {
			t.Fatal(err)
		}
		if len(assignments.Capacity) == 1 {
			capacityReport.RequestID = assignments.Capacity[0].RequestID
			capacityReport.SampledAt = time.Now()
			if err := uc.ReportAgentCapacity(onDemand, 41, capacityReport); err != nil {
				t.Fatal(err)
			}
			break
		}
		time.Sleep(25 * time.Millisecond)
	}
	if err := <-manualResult; err != nil {
		t.Fatal(err)
	}
	if err := uc.ConfigureInstancePerformanceCollector(ctx, instance.ID, dbbiz.DBTypeMySQL, true, 10, dbbiz.PerformanceCollectorServer, "", nil); err != nil {
		t.Fatal(err)
	}
	if err := uc.ReportInstancePerformanceAgent(ctx, 41, report); !errors.Is(err, dbbiz.ErrPerformanceAgentAssignment) {
		t.Fatalf("revoked Agent assignment returned %v", err)
	}
}

func TestPostgreSQLAndRedisAgentAssignmentsIntegration(t *testing.T) {
	dsn := os.Getenv("OPSHUB_MYSQL_PERFORMANCE_TEST_DSN")
	if dsn == "" {
		t.Skip("set OPSHUB_MYSQL_PERFORMANCE_TEST_DSN to a disposable MySQL database")
	}
	db, err := gorm.Open(mysql.Open(dsn), &gorm.Config{Logger: logger.Default.LogMode(logger.Silent)})
	if err != nil {
		t.Fatal("connect to disposable test database failed")
	}
	rawDB, err := db.DB()
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = rawDB.Close() })
	if err := db.AutoMigrate(&dbbiz.DatabaseInstance{}, &dbbiz.InstancePerformanceConfig{}, &dbbiz.InstancePerformanceSample{}, &dbbiz.DatabaseCapacitySnapshot{}); err != nil {
		t.Fatal(err)
	}
	instanceRepo, repo := NewInstanceRepo(db), NewInstancePerformanceRepo(db)
	snapshots := NewCapacitySnapshotRepo(db)
	uc := dbbiz.NewUseCase(instanceRepo, nil, nil, nil, nil, nil, nil, nil, nil, nil, nil, nil, nil, snapshots, nil, nil, nil, nil, nil)
	uc.WithInstancePerformance(repo)

	for _, engine := range []string{dbbiz.DBTypePostgreSQL, dbbiz.DBTypeRedis} {
		t.Run(engine, func(t *testing.T) {
			ctx := context.Background()
			instance := &dbbiz.DatabaseInstance{
				Name: "Agent " + engine, DBType: engine, Host: "db.example", Port: 8765,
				DefaultDatabase: "postgres", Status: dbbiz.DatabaseInstanceStatusEnabled, CredentialID: 1,
				ShowAllDatabases: engine == dbbiz.DBTypePostgreSQL,
			}
			if engine == dbbiz.DBTypeRedis {
				instance.DefaultDatabase = ""
			}
			if err := instanceRepo.Create(ctx, instance); err != nil {
				t.Fatal(err)
			}
			trial, err := uc.StartInstancePerformanceAgentTrial(ctx, instance.ID, instance.ID, "collector", "", "local")
			if err != nil {
				t.Fatal(err)
			}
			staleAgent, err := uc.InstancePerformanceAgentAssignments(ctx, instance.ID, agentdb.CapacityMinimumVersion)
			if err != nil || len(staleAgent.Performance) != 0 {
				t.Fatalf("new task assigned to previous Agent: %+v, %v", staleAgent, err)
			}
			assignment, err := uc.InstancePerformanceAgentAssignments(ctx, instance.ID, agentdb.MultiEngineMinimumVersion)
			if err != nil || len(assignment.Performance) != 1 || assignment.Performance[0].Engine != engine {
				t.Fatalf("expected engine-specific trial, got %+v, %v", assignment, err)
			}
			identity := "0123456789abcdef0123456789abcdef0123456789abcdef0123456789abcdef"
			report := agentdb.PerformanceReport{
				InstanceID: instance.ID, Engine: engine, Revision: trial.Revision, SampledAt: time.Now(),
				Result: agentdb.Performance{Status: agentdb.StatusOK, Identity: identity, Version: "test"},
			}
			if engine == dbbiz.DBTypePostgreSQL {
				report.Result.ProbeIdentity, report.Result.ClusterIdentity, report.Result.Role = identity, "12345", "primary"
				report.Result.Counters = map[string]uint64{"uptime": 10, "connections": 2, "xact_commit": 20, "xact_rollback": 0}
			} else {
				report.Result.Role, report.Result.Mode = "primary", "standalone"
				report.Result.Counters = map[string]uint64{"uptime": 10, "used_memory": 1000, "total_commands_processed": 30}
			}
			if err := uc.ReportInstancePerformanceAgent(ctx, instance.ID, report); err != nil {
				t.Fatal(err)
			}
			enableCapacity := true
			if err := uc.ConfigureInstancePerformanceCollector(ctx, instance.ID, engine, true, 10, dbbiz.PerformanceCollectorAgent, trial.Revision, &enableCapacity); err != nil {
				t.Fatal(err)
			}
			assignment, err = uc.InstancePerformanceAgentAssignments(ctx, instance.ID, agentdb.MultiEngineMinimumVersion)
			if err != nil || len(assignment.Performance) != 1 || len(assignment.Capacity) != 1 {
				t.Fatalf("missing assignments after cutover: %+v, %v", assignment, err)
			}
			report.Revision, report.SampledAt = assignment.Performance[0].Revision, time.Now()
			if err := uc.ReportInstancePerformanceAgent(ctx, instance.ID, report); err != nil {
				t.Fatal(err)
			}
			capacity := agentdb.CapacityReport{
				InstanceID: instance.ID, Engine: engine, RequestID: assignment.Capacity[0].RequestID,
				Status: agentdb.StatusOK, SampledAt: time.Now(),
			}
			database := ""
			if engine == dbbiz.DBTypePostgreSQL {
				database = "other_database"
				if !assignment.Capacity[0].AllDatabases || assignment.Capacity[0].Options.Database != "postgres" {
					t.Fatalf("PostgreSQL capacity task lost its scope: %+v", assignment.Capacity[0])
				}
				capacity.PostgreSQL = &agentdb.PostgreSQLCapacity{
					InitialDatabase: "postgres", ClusterIdentity: "12345", ProbeIdentity: identity,
					Databases: []agentdb.PostgreSQLDatabaseCapacity{
						{Name: "postgres"},
						{Name: database, Tables: []*agentdb.TableCapacity{{SchemaName: "public", Name: "test", DataSizeBytes: 100}}},
					},
				}
			} else {
				capacity.Redis = &agentdb.RedisCapacity{Mode: "standalone", UsedMemory: 1000, DatasetMemory: 100, KeyCounts: map[int]int64{0: 3}}
			}
			for range 2 {
				if err := uc.ReportAgentCapacity(ctx, instance.ID, capacity); err != nil {
					t.Fatal(err)
				}
			}
			scoped := dbbiz.WithDatabaseTarget(ctx, dbbiz.DatabaseTarget{InstanceID: instance.ID, DatabaseName: database})
			points, err := snapshots.ListInstanceTrend(scoped, instance.ID, time.Time{})
			if err != nil || len(points) != 1 || points[0].TotalSizeBytes == 0 {
				t.Fatalf("expected one nonempty snapshot for %q: %+v, %v", database, points, err)
			}
		})
	}
}
