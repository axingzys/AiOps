package asset

import (
	"context"
	"slices"
	"testing"
	"time"
)

func TestAssessAgentGovernanceMarksOnlyFreshManagedOldAgentEligible(t *testing.T) {
	now := time.Now()
	fresh := now.Add(-time.Minute)
	stale := now.Add(-agentHeartbeatTimeout - time.Second)
	host := &Host{
		OSType:       OSTypeLinux,
		SSHUser:      "root",
		CredentialID: 7,
	}

	eligible := assessAgentGovernance(host, &AssetAgent{
		Version:         agentVersionMVP,
		Status:          AgentStatusRunning,
		LastHeartbeatAt: &fresh,
	}, now)
	if !eligible.UpgradeEligible {
		t.Fatalf("fresh managed old agent should be eligible: %#v", eligible)
	}
	if eligible.RemediationCode != agentRemediationUpgrade {
		t.Fatalf("remediation = %q, want %q", eligible.RemediationCode, agentRemediationUpgrade)
	}

	blocked := assessAgentGovernance(host, &AssetAgent{
		Version:         agentVersionMVP,
		Status:          AgentStatusRunning,
		LastHeartbeatAt: &stale,
	}, now)
	if blocked.UpgradeEligible {
		t.Fatalf("stale agent must not be eligible: %#v", blocked)
	}
	if blocked.HeartbeatStatus != AgentHeartbeatStatusStale {
		t.Fatalf("heartbeat = %q, want stale", blocked.HeartbeatStatus)
	}
	if blocked.RemediationCode != agentRemediationRestoreHeartbeat {
		t.Fatalf("remediation = %q, want %q", blocked.RemediationCode, agentRemediationRestoreHeartbeat)
	}
}

func TestAssessAgentGovernanceRequiresManagementChannel(t *testing.T) {
	now := time.Now()
	fresh := now.Add(-time.Minute)
	assessment := assessAgentGovernance(&Host{OSType: OSTypeLinux}, &AssetAgent{
		Version:         agentVersionMVP,
		Status:          AgentStatusRunning,
		LastHeartbeatAt: &fresh,
	}, now)
	if assessment.UpgradeEligible {
		t.Fatal("agent without SSH configuration must not be eligible")
	}
	if assessment.RemediationCode != agentRemediationConfigureManagement {
		t.Fatalf("remediation = %q, want configure management", assessment.RemediationCode)
	}
}

func TestAgentGovernanceSummaryCountsFleetStates(t *testing.T) {
	now := time.Now()
	fresh := now.Add(-time.Minute)
	stale := now.Add(-agentHeartbeatTimeout - time.Second)
	repo := &governanceAgentRepo{records: []*AgentGovernanceRecord{
		{
			HostID: 1, HostName: "current", OSType: OSTypeLinux, SSHUser: "root", CredentialID: 1,
			AgentRecordID: 1, AgentVersion: agentVersionCurrent, AgentStatus: AgentStatusRunning, LastHeartbeatAt: &fresh,
		},
		{
			HostID: 2, HostName: "stale", OSType: OSTypeLinux, SSHUser: "root", CredentialID: 2,
			AgentRecordID: 2, AgentVersion: agentVersionMVP, AgentStatus: AgentStatusRunning, LastHeartbeatAt: &stale,
		},
		{
			HostID: 3, HostName: "upgrade", OSType: OSTypeWindows, ManagementMode: ManagementModeAgent, ManagementCredentialID: 3,
			AgentRecordID: 3, AgentVersion: agentVersionMVP, AgentStatus: AgentStatusRunning, LastHeartbeatAt: &fresh,
		},
		{HostID: 4, HostName: "not-installed", OSType: OSTypeLinux},
		{
			HostID: 5, HostName: "error", OSType: OSTypeLinux,
			AgentRecordID: 5, AgentStatus: AgentStatusError,
		},
		{HostID: 6, HostName: "cleared", OSType: OSTypeWindows, HostAgentID: "revoked:previous"},
	}}
	useCase := &AgentUseCase{agentRepo: repo}

	summary, err := useCase.GetGovernanceSummary(context.Background(), nil)
	if err != nil {
		t.Fatalf("GetGovernanceSummary() error = %v", err)
	}
	if summary.TotalHosts != 6 || summary.TotalAgents != 4 || summary.NotInstalled != 2 {
		t.Fatalf("fleet totals = %#v", summary)
	}
	if summary.Healthy != 2 || summary.HeartbeatStale != 1 || summary.HeartbeatMissing != 1 || summary.Error != 1 {
		t.Fatalf("health totals = %#v", summary)
	}
	if summary.CurrentVersionCount != 1 || summary.Outdated != 2 || summary.UnknownVersion != 1 {
		t.Fatalf("version totals = %#v", summary)
	}
	if summary.SafeUpgradeable != 1 || summary.BlockedUpgrade != 1 || len(summary.SafeUpgradeableHostIDs) != 1 || summary.SafeUpgradeableHostIDs[0] != 3 {
		t.Fatalf("upgrade totals = %#v", summary)
	}
	if summary.NeedsAttention != 3 {
		t.Fatalf("needs attention = %d, want 3", summary.NeedsAttention)
	}
}

func TestAgentAttentionFilterUsesGovernanceScopeAndMatchesBeforePagination(t *testing.T) {
	fresh := time.Now()
	repo := &governanceAgentRepo{records: []*AgentGovernanceRecord{
		{HostID: 1, AgentRecordID: 1, AgentVersion: agentVersionCurrent, AgentStatus: AgentStatusRunning, LastHeartbeatAt: &fresh},
		{HostID: 2, AgentRecordID: 2, AgentVersion: agentVersionMVP, AgentStatus: AgentStatusRunning, LastHeartbeatAt: &fresh},
		{HostID: 3, AgentRecordID: 3, AgentStatus: AgentStatusError},
		{HostID: 4, HostAgentID: "revoked:previous"},
		{HostID: 5},
	}}
	uc := &AgentUseCase{agentRepo: repo}
	scope := []uint{1, 2, 3, 4, 5}
	_, _, err := uc.List(context.Background(), AgentListQuery{NeedsAttention: true, Page: 2, PageSize: 1, AccessibleHostIDs: scope})
	if err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(repo.governanceScope, scope) || !slices.Equal(repo.listQuery.AccessibleHostIDs, []uint{2, 3}) {
		t.Fatalf("expected only the visible outdated and failed agents, got %+v", repo.listQuery)
	}
	if repo.listQuery.Page != 2 || repo.listQuery.PageSize != 1 {
		t.Fatalf("filtered query lost pagination: %+v", repo.listQuery)
	}
}

func TestAgentGovernanceSummaryReconcilesLifecycleTimeoutBeforeCounting(t *testing.T) {
	now := time.Now()
	startedAt := now.Add(-agentLifecycleRunningTimeout - time.Minute)
	agentModel := &AssetAgent{
		HostID:          11,
		Status:          AgentStatusWaiting,
		InstallProgress: 90,
		InstallStage:    "waiting_register",
		DeployedAt:      &startedAt,
	}
	agentModel.ID = 11
	job := &AssetAgentJob{
		HostID:    11,
		JobType:   AgentJobTypeDeploy,
		Status:    AgentJobStatusRunning,
		Progress:  90,
		Stage:     "waiting_register",
		StartedAt: &startedAt,
	}
	job.ID = 21

	agentRepo := &fakeAgentLifecycleAgentRepo{agents: map[uint]*AssetAgent{11: agentModel}}
	jobRepo := &fakeAgentLifecycleJobRepo{jobs: []*AssetAgentJob{job}}
	useCase := &AgentUseCase{agentRepo: agentRepo, jobRepo: jobRepo}

	summary, err := useCase.GetGovernanceSummary(context.Background(), nil)
	if err != nil {
		t.Fatalf("GetGovernanceSummary() error = %v", err)
	}
	if agentModel.Status != AgentStatusError || agentModel.InstallStage != "timeout" {
		t.Fatalf("agent lifecycle = status %q, stage %q; want error/timeout", agentModel.Status, agentModel.InstallStage)
	}
	if job.Status != AgentJobStatusFailed || job.Stage != "timeout" {
		t.Fatalf("job lifecycle = status %q, stage %q; want failed/timeout", job.Status, job.Stage)
	}
	if summary.TotalAgents != 1 || summary.Error != 1 || summary.HeartbeatMissing != 1 || summary.UnknownVersion != 1 || summary.NeedsAttention != 1 {
		t.Fatalf("summary after timeout reconciliation = %#v", summary)
	}
	if summary.InProgress != 0 {
		t.Fatalf("in progress = %d, want 0", summary.InProgress)
	}
}

func TestAgentHealthCheckURL(t *testing.T) {
	got, err := agentHealthCheckURL("https://opshub.example.com/base/")
	if err != nil {
		t.Fatalf("agentHealthCheckURL() error = %v", err)
	}
	if got != "https://opshub.example.com/base/health" {
		t.Fatalf("health url = %q", got)
	}
	if _, err := agentHealthCheckURL("javascript:alert(1)"); err == nil {
		t.Fatal("non-http base URL must be rejected")
	}
}

type governanceAgentRepo struct {
	records         []*AgentGovernanceRecord
	governanceScope []uint
	listQuery       AgentListQuery
}

func (r *governanceAgentRepo) Create(context.Context, *AssetAgent) error { return nil }
func (r *governanceAgentRepo) Update(context.Context, *AssetAgent) error { return nil }
func (r *governanceAgentRepo) GetByHostID(context.Context, uint) (*AssetAgent, error) {
	return nil, nil
}
func (r *governanceAgentRepo) GetByAgentID(context.Context, string) (*AssetAgent, error) {
	return nil, nil
}
func (r *governanceAgentRepo) List(_ context.Context, query AgentListQuery) ([]*AssetAgent, int64, error) {
	r.listQuery = query
	return nil, 0, nil
}
func (r *governanceAgentRepo) ListGovernance(_ context.Context, scope []uint) ([]*AgentGovernanceRecord, error) {
	r.governanceScope = scope
	return r.records, nil
}
func (r *governanceAgentRepo) ListUnconfirmedOlderThan(context.Context, time.Time, int) ([]*AssetAgent, error) {
	return nil, nil
}
func (r *governanceAgentRepo) DeleteByHostID(context.Context, uint) error { return nil }
