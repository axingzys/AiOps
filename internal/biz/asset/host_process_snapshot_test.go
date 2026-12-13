package asset

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/ydcloud-dy/opshub/pkg/agentgateway"
	"github.com/ydcloud-dy/opshub/pkg/agentprocess"
)

const processSnapshotTestToken = "test-process-agent-token"

func processSnapshotTestServer(t *testing.T) *httptest.Server {
	t.Helper()
	return httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost || r.URL.Path != agentprocess.SnapshotPath ||
			r.Header.Get("Authorization") != "Bearer "+processSnapshotTestToken {
			t.Error("unexpected process snapshot request")
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		cpu, memory := 15.0, 2.0
		now := time.Now()
		_ = json.NewEncoder(w).Encode(agentprocess.Snapshot{
			Version: agentprocess.SnapshotVersion, StartedAt: now.Add(-time.Second),
			CollectedAt: now, Total: 1, Complete: true, LogicalCPUCount: 4,
			Items: []agentprocess.Process{{
				PID: 42, StartTime: 123, Name: "worker", Command: "worker --password=fixture-secret",
				CPUPercent: &cpu, MemoryPercent: &memory,
			}},
		})
	}))
}

func TestCollectProcessSnapshotDirectAgent(t *testing.T) {
	server := processSnapshotTestServer(t)
	defer server.Close()
	address, port := splitTestServerHostPort(t, server.URL)
	key := []byte("process-snapshot-test-key")
	token, err := encryptAgentSecret(key, processSnapshotTestToken)
	if err != nil {
		t.Fatal(err)
	}
	repo := &fakeSnapshotAgentRepo{item: &AssetAgent{ListenPort: port, AccessToken: token}}
	uc := &HostUseCase{agentRepo: repo, agentSecretKey: key}
	snapshot, err := uc.CollectProcessSnapshot(context.Background(), &Host{PrimaryPrivateIP: address})
	if err != nil {
		t.Fatal(err)
	}
	if !snapshot.Complete || snapshot.Total != 1 || repo.item.LastEndpoint != server.URL {
		t.Fatalf("unexpected direct result: complete=%v total=%d endpoint=%q", snapshot.Complete, snapshot.Total, repo.item.LastEndpoint)
	}
}

func TestCollectProcessSnapshotThroughSiteGateway(t *testing.T) {
	server := processSnapshotTestServer(t)
	defer server.Close()
	localAddress, port := splitTestServerHostPort(t, server.URL)
	key := []byte("process-snapshot-test-key")
	token, err := encryptAgentSecret(key, processSnapshotTestToken)
	if err != nil {
		t.Fatal(err)
	}

	for _, tc := range []struct {
		name         string
		gatewayError string
		wantError    string
	}{
		{name: "supported gateway"},
		{name: "legacy gateway", gatewayError: agentgateway.UnsupportedTaskError, wantError: "请升级站点网关"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			now := time.Now()
			host := &Host{IP: "192.0.2.10", AgentID: "fixture-agent", AgentSiteGatewayID: 6}
			host.ID = 19
			hosts := newFakeScheduleHostRepo()
			hosts.hosts[host.ID] = host
			repo := &processSnapshotSiteRepo{
				gateway: AgentSiteGateway{ID: 6, Enabled: true, URL: "https://gateway.example", LastSeenAt: &now},
			}
			gatewayUC := &AgentUseCase{
				hostRepo: hosts, siteGatewayRepo: repo, signingKey: key,
				agentRepo: &fakeSnapshotAgentRepo{item: &AssetAgent{AgentID: host.AgentID, ListenPort: port, AccessToken: token}},
			}
			repo.execute = func(ctx context.Context) error {
				lease := newSiteToken()
				assignment, err := gatewayUC.siteTaskAssignment(ctx, &repo.gateway, &repo.task, lease)
				if err != nil {
					return err
				}
				if assignment.Action != agentgateway.ActionProcessSnapshot ||
					assignment.Target.Address != host.IP || assignment.Target.Port != port ||
					assignment.SnapshotToken != processSnapshotTestToken {
					t.Fatal("wrong site process snapshot assignment")
				}
				result := agentgateway.Result{Lease: lease, Error: tc.gatewayError}
				if result.Error == "" {
					assignment.Target.Address = localAddress
					result.Snapshot, err = ExecuteSiteAssignment(ctx, assignment, nil, nil)
					if err != nil {
						return err
					}
				}
				return gatewayUC.CompleteSiteGatewayTask(ctx, repo.gateway.ID, assignment.ID, result)
			}

			snapshot, err := (&HostUseCase{siteGateway: gatewayUC}).CollectProcessSnapshot(context.Background(), host)
			if tc.wantError != "" {
				if err == nil || !strings.Contains(err.Error(), tc.wantError) || repo.task.Status != siteTaskFailed {
					t.Fatalf("legacy gateway returned status=%s error=%v", repo.task.Status, err)
				}
				return
			}
			if err != nil {
				t.Fatal(err)
			}
			if !snapshot.Complete || snapshot.Total != 1 || len(snapshot.Items) != 1 || snapshot.Items[0].PID != 42 {
				t.Fatalf("unexpected site process snapshot: %#v", snapshot)
			}
			if strings.Contains(string(repo.task.Snapshot), "fixture-secret") || !strings.Contains(snapshot.Items[0].Command, "******") {
				t.Error("process command was not masked before storing the gateway result")
			}
		})
	}
}

func TestMissingProcessSnapshotDisplaysReason(t *testing.T) {
	const reason = "站点网关无法连接主机的 Agent 全量进程接口"
	report := &HostInspectionReport{CheckResultsJSON: `[{
		"checkKey":"process_collection","status":"skipped",
		"currentValue":"进程采集失败，已读取 0 / 0 个进程","reason":"` + reason + `"
	}]`}
	checks := DecodeHostInspectionChecks(report)
	if len(checks) != 1 || checks[0].CurrentValue != reason || checks[0].Status != HostInspectionCheckSkipped {
		t.Fatalf("unexpected process check: %#v", checks)
	}
}

type processSnapshotSiteRepo struct {
	AgentSiteGatewayRepo
	gateway AgentSiteGateway
	task    AgentSiteTask
	execute func(context.Context) error
}

func (r *processSnapshotSiteRepo) GetGateway(context.Context, uint) (*AgentSiteGateway, error) {
	return &r.gateway, nil
}

func (r *processSnapshotSiteRepo) CreateSiteTask(ctx context.Context, task *AgentSiteTask) error {
	task.ID = 7
	r.task = *task
	return r.execute(ctx)
}

func (r *processSnapshotSiteRepo) GetSiteTask(context.Context, uint) (*AgentSiteTask, error) {
	return &r.task, nil
}

func (r *processSnapshotSiteRepo) CompleteSiteTask(_ context.Context, _, _ uint, _ string, status, reason string, snapshot []byte, _ time.Time) error {
	r.task.Status, r.task.Error, r.task.Snapshot = status, reason, snapshot
	return nil
}
