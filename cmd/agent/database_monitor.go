package main

import (
	"bytes"
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/url"
	"os"
	"runtime"
	"strings"
	"time"

	"github.com/go-sql-driver/mysql"
	"github.com/redis/go-redis/v9"
	"github.com/ydcloud-dy/opshub/pkg/agentdb"
)

type databaseMonitorCredential struct {
	InstanceID       uint   `json:"instanceId"`
	Engine           string `json:"engine,omitempty"`
	Address          string `json:"address"`
	Username         string `json:"username"`
	Password         string `json:"password"`
	NoAuthentication bool   `json:"noAuthentication,omitempty"`
	SentinelUsername string `json:"sentinelUsername,omitempty"`
	SentinelPassword string `json:"sentinelPassword,omitempty"`
}

type databaseMonitorClient struct {
	base, token, version string
	client               *http.Client
}

func (client databaseMonitorClient) request(ctx context.Context, method, path string, payload any, result any) (int, error) {
	var body []byte
	if payload != nil {
		var err error
		body, err = json.Marshal(payload)
		if err != nil {
			return 0, err
		}
	}
	req, err := http.NewRequestWithContext(ctx, method, client.base+path, bytes.NewReader(body))
	if err != nil {
		return 0, err
	}
	req.Header.Set("Authorization", "Bearer "+client.token)
	req.Header.Set("User-Agent", client.version)
	if payload != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	resp, err := client.client.Do(req)
	if err != nil {
		return 0, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return resp.StatusCode, errors.New("数据库采集接口拒绝请求")
	}
	if result == nil {
		return resp.StatusCode, nil
	}
	var envelope struct {
		Code *int            `json:"code"`
		Data json.RawMessage `json:"data"`
	}
	if err := json.NewDecoder(io.LimitReader(resp.Body, 1<<20)).Decode(&envelope); err != nil {
		return resp.StatusCode, err
	}
	if envelope.Code == nil || *envelope.Code != 0 || len(envelope.Data) == 0 {
		return resp.StatusCode, errors.New("无效的数据库采集配置")
	}
	return resp.StatusCode, json.Unmarshal(envelope.Data, result)
}

func (a *agentApp) runDatabaseMonitoring(ctx context.Context) {
	if a.cfg.DatabaseMonitorCredentialsPath == "" {
		return
	}
	endpoint, err := url.Parse(a.cfg.ReportURL)
	if err != nil || endpoint.Host == "" || endpoint.User != nil || (endpoint.Scheme != "http" && endpoint.Scheme != "https") {
		return
	}
	client := databaseMonitorClient{
		base: endpoint.Scheme + "://" + endpoint.Host, token: a.cfg.AccessToken, version: a.cfg.Version,
		client: &http.Client{Timeout: 8 * time.Second, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }},
	}
	defer client.client.CloseIdleConnections()

	type worker struct {
		cancel context.CancelFunc
		done   chan struct{}
	}
	tasks := map[string]worker{}
	stop := func(revision string) {
		tasks[revision].cancel()
		delete(tasks, revision)
	}
	defer func() {
		for revision := range tasks {
			stop(revision)
		}
	}()

	slots := make(chan struct{}, 4)
	capacitySlot := make(chan struct{}, 1)
	var lastSync time.Time
	syncTasks := func() {
		if lastSync.IsZero() {
			if _, err := os.Stat(a.cfg.DatabaseMonitorCredentialsPath); errors.Is(err, os.ErrNotExist) {
				return
			}
		}
		var assignment agentdb.Assignment
		status, err := client.request(ctx, http.MethodGet, agentdb.ConfigPath, nil, &assignment)
		if err != nil {
			if status == http.StatusUnauthorized || status == http.StatusForbidden || status == http.StatusNotFound ||
				time.Since(lastSync) > time.Minute {
				for revision := range tasks {
					stop(revision)
				}
			}
			return
		}
		lastSync = time.Now()
		work := make(map[string]func(context.Context), len(assignment.Performance)+len(assignment.Capacity))
		for _, task := range assignment.Performance {
			if task.InstanceID != 0 && task.Revision != "" && (task.IntervalSeconds == 10 || task.IntervalSeconds == 30) {
				work[task.Revision] = func(ctx context.Context) { a.runDatabasePerformance(ctx, client, task, slots) }
			}
		}
		for _, task := range assignment.Capacity {
			if task.InstanceID != 0 && task.RequestID != "" {
				work[task.RequestID] = func(ctx context.Context) { a.runDatabaseCapacity(ctx, client, task, capacitySlot) }
			}
		}
		for key := range tasks {
			if _, ok := work[key]; !ok {
				stop(key)
			}
		}
		for key, run := range work {
			if existing, ok := tasks[key]; ok {
				select {
				case <-existing.done:
					stop(key)
				default:
					continue
				}
			}
			taskCtx, cancel := context.WithCancel(ctx)
			done := make(chan struct{})
			tasks[key] = worker{cancel: cancel, done: done}
			go func() {
				defer close(done)
				run(taskCtx)
			}()
		}
	}

	syncTasks()
	ticker := time.NewTicker(15 * time.Second)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			syncTasks()
		}
	}
}

func (a *agentApp) runDatabasePerformance(ctx context.Context, client databaseMonitorClient, task agentdb.PerformanceTask, slots chan struct{}) {
	baseDelay := time.Duration(task.IntervalSeconds) * time.Second
	failures := 0
	for ctx.Err() == nil {
		started := time.Now()
		select {
		case slots <- struct{}{}:
		case <-ctx.Done():
			return
		}
		probeCtx, cancel := context.WithTimeout(ctx, 5*time.Second)
		result := readAgentDatabasePerformance(probeCtx, a.cfg.DatabaseMonitorCredentialsPath, task)
		cancel()
		<-slots
		report := agentdb.PerformanceReport{
			InstanceID: task.InstanceID, Engine: task.Engine, Revision: task.Revision,
			SampledAt: time.Now().UTC().Truncate(time.Millisecond), Result: result,
		}

		delay := baseDelay
		for {
			status, err := client.request(ctx, http.MethodPost, agentdb.SamplePath, report, nil)
			if err == nil {
				if task.Trial {
					return
				}
				break
			}
			if status == http.StatusConflict || status == http.StatusBadRequest || status == http.StatusUnauthorized || status == http.StatusForbidden ||
				!waitDatabaseMonitor(ctx, baseDelay) {
				return
			}
			if !task.Trial {
				break
			}
		}
		if result.Status == agentdb.StatusOK {
			failures = 0
		} else {
			failures = min(failures+1, 6)
			delay = min(delay*time.Duration(1<<(failures-1)), 5*time.Minute)
		}
		if !waitDatabaseMonitor(ctx, time.Until(started.Add(delay))) {
			return
		}
	}
}

func waitDatabaseMonitor(ctx context.Context, delay time.Duration) bool {
	timer := time.NewTimer(delay)
	defer timer.Stop()
	select {
	case <-ctx.Done():
		return false
	case <-timer.C:
		return true
	}
}

func readAgentDatabasePerformance(ctx context.Context, path string, task agentdb.PerformanceTask) agentdb.Performance {
	engine := agentdb.ReportEngine(task.Engine)
	credential, err := readDatabaseMonitorCredential(path, task.InstanceID, task.Address, task.CredentialRef, engine)
	if err != nil {
		return agentdb.Performance{Status: agentdb.StatusCredentials}
	}
	switch engine {
	case agentdb.EngineMySQL:
		db, err := openAgentMySQL(credential, task.TLS)
		if err != nil {
			return agentdb.Performance{Status: agentdb.StatusFailed}
		}
		defer db.Close()
		return agentdb.ReadMySQLPerformance(ctx, db)
	case agentdb.EnginePostgreSQL:
		db, err := agentdb.OpenPostgreSQL(task.Address, task.Options.Database, credential.Username, credential.Password, task.TLS)
		if err != nil {
			return agentdb.Performance{Status: agentdb.StatusFailed}
		}
		defer db.Close()
		return agentdb.ReadPostgreSQLPerformance(ctx, db)
	case agentdb.EngineRedis:
		target := credential.redisTarget(task.Options, task.TLS)
		client := target.Open("", 0)
		defer client.Close()
		return agentdb.ReadRedisPerformance(ctx, client, task.Options.SentinelMaster != "", func(address string) (*redis.Client, error) {
			return target.Open(address, 0), nil
		})
	default:
		return agentdb.Performance{Status: agentdb.StatusFailed}
	}
}

func (credential databaseMonitorCredential) redisTarget(options agentdb.Options, tlsEnabled bool) agentdb.RedisTarget {
	return agentdb.RedisTarget{
		Address: credential.Address, Username: credential.Username, Password: credential.Password, TLS: tlsEnabled,
		Options: options, SentinelUsername: credential.SentinelUsername, SentinelPassword: credential.SentinelPassword,
	}
}

func readDatabaseMonitorCredential(path string, instanceID uint, address, credentialRef, engine string) (databaseMonitorCredential, error) {
	file, err := os.Open(path)
	if err != nil {
		return databaseMonitorCredential{}, err
	}
	defer file.Close()
	info, err := file.Stat()
	const maxCredentialBytes = 128 << 10
	if err != nil || !info.Mode().IsRegular() || info.Size() > maxCredentialBytes ||
		(runtime.GOOS != "windows" && info.Mode().Perm()&0o077 != 0) {
		return databaseMonitorCredential{}, errors.New("数据库监控凭据文件无效")
	}
	data, err := io.ReadAll(io.LimitReader(file, maxCredentialBytes+1))
	if err != nil || len(data) > maxCredentialBytes {
		return databaseMonitorCredential{}, errors.New("无法读取数据库监控凭据")
	}
	var credentials map[string]databaseMonitorCredential
	if err := json.Unmarshal(data, &credentials); err != nil {
		return databaseMonitorCredential{}, errors.New("数据库监控凭据文件格式错误")
	}
	credential, found := credentials[credentialRef]
	credential.Username = strings.TrimSpace(credential.Username)
	if !found || credential.InstanceID != instanceID || credential.Address != address || agentdb.ReportEngine(credential.Engine) != engine ||
		(credential.Password == "" && !(engine == agentdb.EngineRedis && credential.NoAuthentication)) ||
		(engine != agentdb.EngineRedis && credential.Username == "") {
		return databaseMonitorCredential{}, errors.New("当前实例或地址未配置数据库监控凭据")
	}
	return credential, nil
}

func openAgentMySQL(credential databaseMonitorCredential, tlsEnabled bool) (*sql.DB, error) {
	cfg := mysql.NewConfig()
	cfg.Net, cfg.Addr = "tcp", credential.Address
	cfg.User, cfg.Passwd = credential.Username, credential.Password
	cfg.Timeout, cfg.ReadTimeout, cfg.WriteTimeout = 5*time.Second, 5*time.Second, 5*time.Second
	if tlsEnabled {
		cfg.TLSConfig = "true"
	}
	connector, err := mysql.NewConnector(cfg)
	if err != nil {
		return nil, err
	}
	db := sql.OpenDB(connector)
	db.SetMaxOpenConns(1)
	return db, nil
}
