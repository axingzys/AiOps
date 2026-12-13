package asset

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"testing"
	"time"

	"gorm.io/gorm"
)

type explicitAgentCredentialRepo struct {
	credentialCenterRepoStub
	credentials    map[uint]*Credential
	decryptedCalls []uint
	getAllCalls    int
}

func (r *explicitAgentCredentialRepo) GetByIDDecrypted(_ context.Context, id uint) (*Credential, error) {
	r.decryptedCalls = append(r.decryptedCalls, id)
	credential := r.credentials[id]
	if credential == nil {
		return nil, fmt.Errorf("credential %d unavailable", id)
	}
	return credential, nil
}

func (r *explicitAgentCredentialRepo) GetAll(context.Context) ([]*Credential, error) {
	r.getAllCalls++
	items := make([]*Credential, 0, len(r.credentials))
	for _, credential := range r.credentials {
		items = append(items, credential)
	}
	return items, nil
}

func TestResolveLinuxCredentialUsesOnlyExplicitHostBindings(t *testing.T) {
	fallbackCredential := &Credential{ID: 99, Name: "linux-host", Username: "root", Protocol: "ssh", Type: "password"}
	repo := &explicitAgentCredentialRepo{credentials: map[uint]*Credential{99: fallbackCredential}}
	uc := &AgentUseCase{credentialRepo: repo}

	_, _, err := uc.resolveLinuxCredential(context.Background(), &Host{Name: "linux-host", SSHUser: "root"})
	if err == nil || !strings.Contains(err.Error(), "未配置 SSH 凭证") {
		t.Fatalf("resolveLinuxCredential() error = %v, want explicit binding error", err)
	}
	if repo.getAllCalls != 0 {
		t.Fatalf("GetAll() calls = %d, want 0", repo.getAllCalls)
	}
	if len(repo.decryptedCalls) != 0 {
		t.Fatalf("decrypted credential IDs = %v, want none", repo.decryptedCalls)
	}
}

func TestResolveLinuxCredentialKeepsLegacyExplicitBinding(t *testing.T) {
	credential := &Credential{ID: 7, Protocol: "ssh", Type: "password", Password: "secret"}
	repo := &explicitAgentCredentialRepo{credentials: map[uint]*Credential{7: credential}}
	uc := &AgentUseCase{credentialRepo: repo}

	got, credentialID, err := uc.resolveLinuxCredential(context.Background(), &Host{SSHUser: "root", CredentialID: 7})
	if err != nil {
		t.Fatalf("resolveLinuxCredential() error = %v", err)
	}
	if got != credential || credentialID != 7 {
		t.Fatalf("resolved credential = (%p, %d), want (%p, 7)", got, credentialID, credential)
	}
	if repo.getAllCalls != 0 {
		t.Fatalf("GetAll() calls = %d, want 0", repo.getAllCalls)
	}
}

func TestResolvePrometheusTargetIP(t *testing.T) {
	tests := []struct {
		name string
		host *Host
		want string
	}{
		{
			name: "cloud host prefers primary public ip",
			host: &Host{
				Type:             "cloud",
				IP:               "8.138.94.218",
				PrimaryPrivateIP: "172.24.154.111",
				PrimaryPublicIP:  "8.138.94.218",
			},
			want: "8.138.94.218",
		},
		{
			name: "cloud host falls back to public management ip",
			host: &Host{
				Type:             "cloud",
				IP:               "47.96.10.20",
				PrimaryPrivateIP: "172.24.154.111",
			},
			want: "47.96.10.20",
		},
		{
			name: "cloud host falls back to private ip when no public address exists",
			host: &Host{
				Type:             "cloud",
				IP:               "172.24.154.111",
				PrimaryPrivateIP: "172.24.154.111",
			},
			want: "172.24.154.111",
		},
		{
			name: "non cloud host keeps private ip priority",
			host: &Host{
				Type:             "self",
				IP:               "203.132.61.87",
				PrimaryPrivateIP: "192.168.1.12",
				PrimaryPublicIP:  "203.132.61.87",
			},
			want: "192.168.1.12",
		},
		{
			name: "non cloud host falls back to management ip",
			host: &Host{
				Type: "self",
				IP:   "192.168.1.15",
			},
			want: "192.168.1.15",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := resolvePrometheusTargetIP(tt.host); got != tt.want {
				t.Fatalf("resolvePrometheusTargetIP() = %q, want %q", got, tt.want)
			}
		})
	}
}

func TestShouldCleanupWindowsAgentWithoutRemote(t *testing.T) {
	now := time.Now()

	tests := []struct {
		name               string
		host               *Host
		agent              *AssetAgent
		missingAgentRecord bool
		want               bool
	}{
		{
			name: "failed deploy with no runtime identity can be cleaned locally",
			host: &Host{OSType: OSTypeWindows},
			agent: &AssetAgent{
				Status:          AgentStatusError,
				InstallProgress: 25,
				InstallStage:    "configuring",
			},
			want: true,
		},
		{
			name:               "missing record with no host runtime identity can be cleaned locally",
			host:               &Host{OSType: OSTypeWindows},
			want:               true,
			missingAgentRecord: true,
		},
		{
			name: "waiting registration still needs remote uninstall attempt",
			host: &Host{OSType: OSTypeWindows},
			agent: &AssetAgent{
				Status:          AgentStatusWaiting,
				InstallProgress: 90,
				InstallStage:    "waiting_register",
			},
			want: false,
		},
		{
			name: "registered agent id prevents local-only cleanup",
			host: &Host{OSType: OSTypeWindows},
			agent: &AssetAgent{
				AgentID: "agent-1",
				Status:  AgentStatusError,
			},
			want: false,
		},
		{
			name: "host heartbeat prevents local-only cleanup even when record is missing",
			host: &Host{
				OSType:               OSTypeWindows,
				AgentLastHeartbeatAt: &now,
			},
			want:               false,
			missingAgentRecord: true,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := shouldCleanupWindowsAgentWithoutRemote(tt.host, tt.agent, tt.missingAgentRecord); got != tt.want {
				t.Fatalf("shouldCleanupWindowsAgentWithoutRemote() = %v, want %v", got, tt.want)
			}
		})
	}
}

func TestShouldCleanupWindowsAgentAfterRemoteUnavailable(t *testing.T) {
	tests := []struct {
		name string
		err  error
		want bool
	}{
		{
			name: "missing WinRM credential can be cleaned locally",
			err:  errors.New("获取 WinRM 凭证失败: record not found"),
			want: true,
		},
		{
			name: "connection refused can be cleaned locally",
			err:  errors.New(`WinRM执行失败: dial tcp 192.168.1.9:5589: connect: connection refused`),
			want: true,
		},
		{
			name: "unrelated script failure should not be cleaned locally",
			err:  errors.New("PowerShell 脚本退出码 1"),
			want: false,
		},
		{
			name: "nil error should not be cleaned locally",
			want: false,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := shouldCleanupWindowsAgentAfterRemoteUnavailable(tt.err); got != tt.want {
				t.Fatalf("shouldCleanupWindowsAgentAfterRemoteUnavailable() = %v, want %v", got, tt.want)
			}
		})
	}
}

func TestBuildRevokedAgentID(t *testing.T) {
	got := buildRevokedAgentID(&Host{AgentID: "host-agent"}, &AssetAgent{AgentID: "agent-record"})
	if got != "revoked:agent-record" {
		t.Fatalf("buildRevokedAgentID() = %q, want %q", got, "revoked:agent-record")
	}

	got = buildRevokedAgentID(&Host{AgentID: "host-agent"}, nil)
	if got != "revoked:host-agent" {
		t.Fatalf("buildRevokedAgentID() = %q, want %q", got, "revoked:host-agent")
	}

	got = buildRevokedAgentID(nil, nil)
	if !strings.HasPrefix(got, "revoked:") {
		t.Fatalf("buildRevokedAgentID() = %q, want revoked prefix", got)
	}
}

func TestHasAgentActivitySinceIgnoresDeploymentTimestamp(t *testing.T) {
	startedAt := time.Now()
	deployedAt := startedAt.Add(time.Second)

	if hasAgentActivitySince(&AssetAgent{DeployedAt: &deployedAt}, startedAt) {
		t.Fatal("DeployedAt should not count as Agent activity")
	}

	heartbeatAt := startedAt.Add(time.Second)
	if !hasAgentActivitySince(&AssetAgent{LastHeartbeatAt: &heartbeatAt}, startedAt) {
		t.Fatal("LastHeartbeatAt should count as Agent activity")
	}

	reportAt := startedAt.Add(time.Second)
	if !hasAgentActivitySince(&AssetAgent{LastReportAt: &reportAt}, startedAt) {
		t.Fatal("LastReportAt should count as Agent activity")
	}
}

func TestResolvedAgentDisplayStatusTreatsFreshCompletedAgentAsRunning(t *testing.T) {
	now := time.Now()

	agent := &AssetAgent{
		Status:          AgentStatusError,
		InstallProgress: 100,
		InstallStage:    "running",
		LastHeartbeatAt: &now,
	}
	if got := resolvedAgentDisplayStatus(agent); got != AgentStatusRunning {
		t.Fatalf("resolvedAgentDisplayStatus() = %q, want %q", got, AgentStatusRunning)
	}
}

func TestResolvedAgentDisplayStatusKeepsStaleErrorStatus(t *testing.T) {
	stale := time.Now().Add(-agentHeartbeatTimeout - time.Second)

	agent := &AssetAgent{
		Status:          AgentStatusError,
		InstallProgress: 100,
		InstallStage:    "running",
		LastHeartbeatAt: &stale,
	}
	if got := resolvedAgentDisplayStatus(agent); got != AgentStatusError {
		t.Fatalf("resolvedAgentDisplayStatus() = %q, want %q", got, AgentStatusError)
	}
}

func TestMarkStaleRunningAgentJobsFailsLatestAgent(t *testing.T) {
	now := time.Now()
	startedAt := now.Add(-agentLifecycleRunningTimeout - time.Minute)
	job := &AssetAgentJob{
		Model:     gorm.Model{ID: 1},
		HostID:    11,
		JobType:   AgentJobTypeDeploy,
		Status:    AgentJobStatusRunning,
		Progress:  20,
		Stage:     "uploading",
		StartedAt: &startedAt,
	}
	agent := &AssetAgent{
		HostID:          11,
		Status:          AgentStatusDeploying,
		InstallProgress: 20,
		InstallStage:    "uploading",
	}
	jobRepo := &fakeAgentLifecycleJobRepo{jobs: []*AssetAgentJob{job}}
	agentRepo := &fakeAgentLifecycleAgentRepo{agents: map[uint]*AssetAgent{11: agent}}
	uc := &AgentUseCase{jobRepo: jobRepo, agentRepo: agentRepo}

	if err := uc.markStaleRunningAgentJobs(context.Background(), now); err != nil {
		t.Fatalf("markStaleRunningAgentJobs() error = %v", err)
	}

	if job.Status != AgentJobStatusFailed {
		t.Fatalf("job status = %q, want failed", job.Status)
	}
	if job.Stage != "timeout" {
		t.Fatalf("job stage = %q, want timeout", job.Stage)
	}
	if job.FinishedAt == nil {
		t.Fatal("job FinishedAt should be set")
	}
	if agent.Status != AgentStatusError {
		t.Fatalf("agent status = %q, want error", agent.Status)
	}
	if agent.InstallStage != "timeout" {
		t.Fatalf("agent stage = %q, want timeout", agent.InstallStage)
	}
	if !strings.Contains(agent.LastError, "超时") {
		t.Fatalf("agent last error = %q, want timeout message", agent.LastError)
	}
}

func TestMarkStaleUnconfirmedAgentFailsFalseSuccessfulDeploy(t *testing.T) {
	now := time.Now()
	deployedAt := now.Add(-agentLifecycleRunningTimeout - time.Minute)
	finishedAt := deployedAt.Add(2 * time.Minute)
	job := &AssetAgentJob{
		Model:      gorm.Model{ID: 2},
		HostID:     11,
		JobType:    AgentJobTypeDeploy,
		Status:     AgentJobStatusSuccess,
		Progress:   100,
		Stage:      "running",
		Message:    "Agent 激活成功",
		StartedAt:  &deployedAt,
		FinishedAt: &finishedAt,
	}
	agent := &AssetAgent{
		HostID:          11,
		Status:          AgentStatusRunning,
		InstallProgress: 100,
		InstallStage:    "running",
		DeployedAt:      &deployedAt,
	}
	jobRepo := &fakeAgentLifecycleJobRepo{jobs: []*AssetAgentJob{job}}
	agentRepo := &fakeAgentLifecycleAgentRepo{agents: map[uint]*AssetAgent{11: agent}}
	uc := &AgentUseCase{jobRepo: jobRepo, agentRepo: agentRepo}

	if err := uc.markStaleUnconfirmedAgents(context.Background(), now); err != nil {
		t.Fatalf("markStaleUnconfirmedAgents() error = %v", err)
	}

	if job.Status != AgentJobStatusFailed {
		t.Fatalf("job status = %q, want failed", job.Status)
	}
	if job.Stage != "timeout" {
		t.Fatalf("job stage = %q, want timeout", job.Stage)
	}
	if agent.Status != AgentStatusError {
		t.Fatalf("agent status = %q, want error", agent.Status)
	}
	if agent.InstallStage != "timeout" {
		t.Fatalf("agent stage = %q, want timeout", agent.InstallStage)
	}
	if !strings.Contains(agent.LastError, "首次上报") {
		t.Fatalf("agent last error = %q, want first-report timeout message", agent.LastError)
	}
}

type fakeAgentLifecycleJobRepo struct {
	jobs []*AssetAgentJob
}

func (r *fakeAgentLifecycleJobRepo) Create(ctx context.Context, job *AssetAgentJob) error {
	r.jobs = append(r.jobs, job)
	return nil
}

func (r *fakeAgentLifecycleJobRepo) Update(ctx context.Context, job *AssetAgentJob) error {
	return nil
}

func (r *fakeAgentLifecycleJobRepo) GetByID(ctx context.Context, id uint) (*AssetAgentJob, error) {
	for _, job := range r.jobs {
		if job.ID == id {
			return job, nil
		}
	}
	return nil, gorm.ErrRecordNotFound
}

func (r *fakeAgentLifecycleJobRepo) GetLatestByHostID(ctx context.Context, hostID uint) (*AssetAgentJob, error) {
	var latest *AssetAgentJob
	for _, job := range r.jobs {
		if job.HostID != hostID {
			continue
		}
		if latest == nil || job.ID > latest.ID {
			latest = job
		}
	}
	if latest == nil {
		return nil, gorm.ErrRecordNotFound
	}
	return latest, nil
}

func (r *fakeAgentLifecycleJobRepo) ListRunningOlderThan(ctx context.Context, cutoff time.Time, limit int) ([]*AssetAgentJob, error) {
	var list []*AssetAgentJob
	for _, job := range r.jobs {
		if job.Status != AgentJobStatusRunning || job.StartedAt == nil || !job.StartedAt.Before(cutoff) {
			continue
		}
		list = append(list, job)
		if limit > 0 && len(list) >= limit {
			break
		}
	}
	return list, nil
}

type fakeAgentLifecycleAgentRepo struct {
	agents map[uint]*AssetAgent
}

func (r *fakeAgentLifecycleAgentRepo) Create(ctx context.Context, agent *AssetAgent) error {
	r.agents[agent.HostID] = agent
	return nil
}

func (r *fakeAgentLifecycleAgentRepo) Update(ctx context.Context, agent *AssetAgent) error {
	r.agents[agent.HostID] = agent
	return nil
}

func (r *fakeAgentLifecycleAgentRepo) GetByHostID(ctx context.Context, hostID uint) (*AssetAgent, error) {
	agent, ok := r.agents[hostID]
	if !ok {
		return nil, gorm.ErrRecordNotFound
	}
	return agent, nil
}

func (r *fakeAgentLifecycleAgentRepo) GetByAgentID(ctx context.Context, agentID string) (*AssetAgent, error) {
	for _, agent := range r.agents {
		if agent.AgentID == agentID {
			return agent, nil
		}
	}
	return nil, gorm.ErrRecordNotFound
}

func (r *fakeAgentLifecycleAgentRepo) List(ctx context.Context, query AgentListQuery) ([]*AssetAgent, int64, error) {
	list := make([]*AssetAgent, 0, len(r.agents))
	for _, agent := range r.agents {
		list = append(list, agent)
	}
	return list, int64(len(list)), nil
}

func (r *fakeAgentLifecycleAgentRepo) ListGovernance(ctx context.Context, accessibleHostIDs []uint) ([]*AgentGovernanceRecord, error) {
	list := make([]*AgentGovernanceRecord, 0, len(r.agents))
	for hostID, agentModel := range r.agents {
		list = append(list, &AgentGovernanceRecord{
			HostID:          hostID,
			AgentRecordID:   agentModel.ID,
			AgentID:         agentModel.AgentID,
			AgentVersion:    agentModel.Version,
			AgentStatus:     agentModel.Status,
			LastHeartbeatAt: agentModel.LastHeartbeatAt,
		})
	}
	return list, nil
}

func (r *fakeAgentLifecycleAgentRepo) ListUnconfirmedOlderThan(ctx context.Context, cutoff time.Time, limit int) ([]*AssetAgent, error) {
	list := make([]*AssetAgent, 0, len(r.agents))
	for _, agent := range r.agents {
		if agent.DeployedAt == nil || !agent.DeployedAt.Before(cutoff) {
			continue
		}
		if agent.LastHeartbeatAt != nil || agent.LastReportAt != nil {
			continue
		}
		if agent.Status != AgentStatusRunning && agent.Status != AgentStatusWaiting {
			continue
		}
		list = append(list, agent)
		if limit > 0 && len(list) >= limit {
			break
		}
	}
	return list, nil
}

func (r *fakeAgentLifecycleAgentRepo) DeleteByHostID(ctx context.Context, hostID uint) error {
	delete(r.agents, hostID)
	return nil
}

func TestAgentListHostIPFallsBackToPrimaryAddresses(t *testing.T) {
	tests := []struct {
		name string
		host *Host
		want string
	}{
		{
			name: "uses management ip first",
			host: &Host{IP: "192.168.1.9", PrimaryPrivateIP: "10.0.0.9", PrimaryPublicIP: "203.0.113.9"},
			want: "192.168.1.9",
		},
		{
			name: "falls back to primary private ip",
			host: &Host{PrimaryPrivateIP: "10.0.0.9", PrimaryPublicIP: "203.0.113.9"},
			want: "10.0.0.9",
		},
		{
			name: "falls back to primary public ip",
			host: &Host{PrimaryPublicIP: "203.0.113.9"},
			want: "203.0.113.9",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := agentListHostIP(tt.host); got != tt.want {
				t.Fatalf("agentListHostIP() = %q, want %q", got, tt.want)
			}
		})
	}
}

func TestApplyAgentMonitorStatusMarksRunningAgentErrorOnPrometheusDown(t *testing.T) {
	item := &AgentListItemVO{
		HostID:       1,
		Status:       AgentStatusRunning,
		StatusText:   AgentStatusText(AgentStatusRunning),
		HealthStatus: "healthy",
		Version:      agentVersionMVP,
	}

	host := &Host{OSType: OSTypeLinux}
	host.ID = 1

	applyAgentMonitorStatus(host, nil, item, agentMonitorSnapshot{
		Enabled: true,
		Targets: map[uint]agentPrometheusTargetHealth{
			1: {
				Health:    "down",
				LastError: "connect: connection refused",
			},
		},
	})

	if item.Status != AgentStatusError {
		t.Fatalf("status = %q, want %q", item.Status, AgentStatusError)
	}
	if item.HealthStatus != "degraded" {
		t.Fatalf("health = %q, want degraded", item.HealthStatus)
	}
	if !strings.Contains(item.LastError, "connect: connection refused") {
		t.Fatalf("last error = %q, want Prometheus scrape error", item.LastError)
	}
}

func TestApplyAgentMonitorStatusKeepsRecentlyDeployedAgentCollectingOnConnectionRefused(t *testing.T) {
	now := time.Now()
	item := &AgentListItemVO{
		HostID:           1,
		Status:           AgentStatusRunning,
		StatusText:       AgentStatusText(AgentStatusRunning),
		HealthStatus:     AgentHealthStatusHealthy,
		Version:          agentVersionMVP,
		InstallProgress:  100,
		InstallStageText: "运行中",
	}

	host := &Host{OSType: OSTypeLinux}
	host.ID = 1
	agentModel := &AssetAgent{DeployedAt: &now}

	applyAgentMonitorStatus(host, agentModel, item, agentMonitorSnapshot{
		Enabled: true,
		Targets: map[uint]agentPrometheusTargetHealth{
			1: {
				Health:    "down",
				LastError: `Get "http://192.168.1.12:19100/metrics": dial tcp 192.168.1.12:19100: connect: connection refused`,
			},
		},
	})

	if item.Status != AgentStatusRunning {
		t.Fatalf("status = %q, want %q", item.Status, AgentStatusRunning)
	}
	if item.LastError != "" {
		t.Fatalf("last error = %q, want empty", item.LastError)
	}
	if item.HealthStatus != AgentHealthStatusCollecting {
		t.Fatalf("health status = %q, want %q", item.HealthStatus, AgentHealthStatusCollecting)
	}
	if item.MonitorMessage != agentPrometheusCollectingMessage {
		t.Fatalf("monitor message = %q, want %q", item.MonitorMessage, agentPrometheusCollectingMessage)
	}
	if item.InstallStageText != agentPrometheusCollectingStage {
		t.Fatalf("install stage text = %q, want %q", item.InstallStageText, agentPrometheusCollectingStage)
	}
}

func TestApplyAgentMonitorStatusKeepsRunningAgentWhenPrometheusUp(t *testing.T) {
	item := &AgentListItemVO{
		HostID:       1,
		Status:       AgentStatusRunning,
		StatusText:   AgentStatusText(AgentStatusRunning),
		HealthStatus: "healthy",
		Version:      agentVersionMVP,
	}

	host := &Host{OSType: OSTypeLinux}
	host.ID = 1

	applyAgentMonitorStatus(host, nil, item, agentMonitorSnapshot{
		Enabled: true,
		Targets: map[uint]agentPrometheusTargetHealth{
			1: {Health: "up"},
		},
	})

	if item.Status != AgentStatusRunning {
		t.Fatalf("status = %q, want %q", item.Status, AgentStatusRunning)
	}
	if item.LastError != "" {
		t.Fatalf("last error = %q, want empty", item.LastError)
	}
}

func TestApplyAgentMonitorStatusKeepsRecentlyDeployedAgentWhenPrometheusTargetMissing(t *testing.T) {
	now := time.Now()
	item := &AgentListItemVO{
		HostID:           2,
		Status:           AgentStatusRunning,
		StatusText:       AgentStatusText(AgentStatusRunning),
		HealthStatus:     AgentHealthStatusHealthy,
		Version:          agentVersionMVP,
		InstallProgress:  100,
		InstallStageText: "运行中",
	}

	host := &Host{OSType: OSTypeWindows}
	host.ID = 2
	agentModel := &AssetAgent{DeployedAt: &now}

	applyAgentMonitorStatus(host, agentModel, item, agentMonitorSnapshot{
		Enabled: true,
		Targets: map[uint]agentPrometheusTargetHealth{},
	})

	if item.Status != AgentStatusRunning {
		t.Fatalf("status = %q, want %q", item.Status, AgentStatusRunning)
	}
	if item.LastError != "" {
		t.Fatalf("last error = %q, want empty", item.LastError)
	}
	if item.HealthStatus != AgentHealthStatusCollecting {
		t.Fatalf("health status = %q, want %q", item.HealthStatus, AgentHealthStatusCollecting)
	}
	if item.MonitorMessage != agentPrometheusCollectingMessage {
		t.Fatalf("monitor message = %q, want %q", item.MonitorMessage, agentPrometheusCollectingMessage)
	}
	if item.InstallStageText != agentPrometheusCollectingStage {
		t.Fatalf("install stage text = %q, want %q", item.InstallStageText, agentPrometheusCollectingStage)
	}
}

func TestApplyAgentMonitorStatusMarksOldAgentErrorWhenPrometheusTargetMissing(t *testing.T) {
	old := time.Now().Add(-agentPrometheusGrace - time.Second)
	item := &AgentListItemVO{
		HostID:       2,
		Status:       AgentStatusRunning,
		StatusText:   AgentStatusText(AgentStatusRunning),
		HealthStatus: "healthy",
		Version:      agentVersionMVP,
	}

	host := &Host{OSType: OSTypeWindows}
	host.ID = 2
	agentModel := &AssetAgent{DeployedAt: &old}

	applyAgentMonitorStatus(host, agentModel, item, agentMonitorSnapshot{
		Enabled: true,
		Targets: map[uint]agentPrometheusTargetHealth{},
	})

	if item.Status != AgentStatusError {
		t.Fatalf("status = %q, want %q", item.Status, AgentStatusError)
	}
	if !strings.Contains(item.LastError, "未发现") {
		t.Fatalf("last error = %q, want missing target", item.LastError)
	}
}

func TestApplyAgentMonitorStatusKeepsUnknownPrometheusTargetCollectingInGrace(t *testing.T) {
	now := time.Now()
	item := &AgentListItemVO{
		HostID:           2,
		Status:           AgentStatusRunning,
		StatusText:       AgentStatusText(AgentStatusRunning),
		HealthStatus:     AgentHealthStatusHealthy,
		Version:          agentVersionMVP,
		InstallProgress:  100,
		InstallStageText: "运行中",
	}

	host := &Host{OSType: OSTypeWindows}
	host.ID = 2
	agentModel := &AssetAgent{DeployedAt: &now}

	applyAgentMonitorStatus(host, agentModel, item, agentMonitorSnapshot{
		Enabled: true,
		Targets: map[uint]agentPrometheusTargetHealth{
			2: {
				Health:     "unknown",
				LastScrape: time.Now().Format(time.RFC3339),
			},
		},
	})

	if item.Status != AgentStatusRunning {
		t.Fatalf("status = %q, want %q", item.Status, AgentStatusRunning)
	}
	if item.LastError != "" {
		t.Fatalf("last error = %q, want empty", item.LastError)
	}
	if item.HealthStatus != AgentHealthStatusCollecting {
		t.Fatalf("health status = %q, want %q", item.HealthStatus, AgentHealthStatusCollecting)
	}
	if item.InstallStageText != agentPrometheusCollectingStage {
		t.Fatalf("install stage text = %q, want %q", item.InstallStageText, agentPrometheusCollectingStage)
	}
}

func TestApplyAgentMonitorStatusMarksOldUnknownPrometheusTargetError(t *testing.T) {
	old := time.Now().Add(-agentPrometheusGrace - time.Second)
	item := &AgentListItemVO{
		HostID:       2,
		Status:       AgentStatusRunning,
		StatusText:   AgentStatusText(AgentStatusRunning),
		HealthStatus: AgentHealthStatusHealthy,
		Version:      agentVersionMVP,
	}

	host := &Host{OSType: OSTypeWindows}
	host.ID = 2
	agentModel := &AssetAgent{DeployedAt: &old}

	applyAgentMonitorStatus(host, agentModel, item, agentMonitorSnapshot{
		Enabled: true,
		Targets: map[uint]agentPrometheusTargetHealth{
			2: {Health: "unknown"},
		},
	})

	if item.Status != AgentStatusError {
		t.Fatalf("status = %q, want %q", item.Status, AgentStatusError)
	}
	if !strings.Contains(item.LastError, "target health=unknown") {
		t.Fatalf("last error = %q, want target health unknown", item.LastError)
	}
}
