package main

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"net/http"
	"time"

	"github.com/ydcloud-dy/opshub/pkg/agentdb"
)

func (a *agentApp) runDatabaseCapacity(ctx context.Context, client databaseMonitorClient, task agentdb.CapacityTask, slot chan struct{}) {
	select {
	case slot <- struct{}{}:
	case <-ctx.Done():
		return
	}
	probeCtx, cancel := context.WithTimeout(ctx, 25*time.Second)
	report := readAgentDatabaseCapacity(probeCtx, a.cfg.DatabaseMonitorCredentialsPath, task)
	cancel()
	<-slot
	report.InstanceID, report.Engine, report.RequestID = task.InstanceID, task.Engine, task.RequestID
	report.SampledAt = time.Now().UTC().Truncate(time.Millisecond)
	if !report.Valid() {
		report.Status = agentdb.StatusFailed
	} else if report.Status == agentdb.StatusOK {
		encoded, err := json.Marshal(report)
		if err != nil || len(encoded) > agentdb.CapacityRequestLimit {
			report.Status = agentdb.StatusCapacityTooLarge
		}
	}
	if report.Status != agentdb.StatusOK {
		report.Catalog, report.PostgreSQL, report.Redis = nil, nil, nil
	}
	for range 3 {
		statusCode, err := client.request(ctx, http.MethodPost, agentdb.CapacityPath, report, nil)
		if err == nil || (statusCode >= 400 && statusCode < 500) || !waitDatabaseMonitor(ctx, 2*time.Second) {
			return
		}
	}
}

func readAgentDatabaseCapacity(ctx context.Context, path string, task agentdb.CapacityTask) agentdb.CapacityReport {
	engine := agentdb.ReportEngine(task.Engine)
	credential, err := readDatabaseMonitorCredential(path, task.InstanceID, task.Address, task.CredentialRef, engine)
	if err != nil {
		return agentdb.CapacityReport{Status: agentdb.StatusCredentials}
	}
	switch engine {
	case agentdb.EngineMySQL:
		db, err := openAgentMySQL(credential, task.TLS)
		if err != nil {
			return agentdb.CapacityReport{Status: agentdb.StatusFailed}
		}
		defer db.Close()
		catalog, err := agentdb.ReadMySQLCapacity(ctx, db, true, agentdb.MaxCapacityObjects)
		if errors.Is(err, agentdb.ErrCapacityTooLarge) {
			return agentdb.CapacityReport{Status: agentdb.StatusCapacityTooLarge}
		}
		if err != nil {
			return agentdb.CapacityReport{Status: agentdb.MySQLStatus(err, agentdb.StatusFailed)}
		}
		return agentdb.CapacityReport{Status: agentdb.StatusOK, Catalog: catalog}
	case agentdb.EnginePostgreSQL:
		catalog, status := agentdb.ReadPostgreSQLCapacity(ctx, task, func(database string) (*sql.DB, error) {
			return agentdb.OpenPostgreSQL(task.Address, database, credential.Username, credential.Password, task.TLS)
		})
		return agentdb.CapacityReport{Status: status, PostgreSQL: catalog}
	case agentdb.EngineRedis:
		catalog, status := agentdb.ReadRedisCapacity(ctx, credential.redisTarget(task.Options, task.TLS))
		return agentdb.CapacityReport{Status: status, Redis: catalog}
	default:
		return agentdb.CapacityReport{Status: agentdb.StatusFailed}
	}
}
