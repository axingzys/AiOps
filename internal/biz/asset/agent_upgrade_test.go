package asset

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"
)

type upgradeTestRepo struct {
	AgentUpgradeRepo
	batch      *AgentUpgradeBatch
	items      []*AgentUpgradeItem
	updates    []*AgentUpgradeItem
	updateErr  error
	acquireErr error
	released   bool
}

type upgradeReportRepo struct {
	AssetAgentRepo
	report *AssetAgent
	onRead func()
}

func (r *upgradeReportRepo) GetByHostID(context.Context, uint) (*AssetAgent, error) {
	if r.onRead != nil {
		r.onRead()
	}
	return r.report, nil
}

func (r *upgradeTestRepo) CreateBatch(_ context.Context, batch *AgentUpgradeBatch, items []*AgentUpgradeItem) (*AgentUpgradeBatch, error) {
	batch.ID, batch.CreatedAt = 41, time.Now()
	r.batch, r.items = batch, items
	for i, item := range items {
		item.ID, item.BatchID = uint(i+1), batch.ID
	}
	return batch, nil
}
func (r *upgradeTestRepo) GetBatch(context.Context, uint, uint) (*AgentUpgradeBatch, []*AgentUpgradeItem, error) {
	return r.batch, r.items, nil
}
func (r *upgradeTestRepo) ClaimNext(ctx context.Context) (*AgentUpgradeBatch, *AgentUpgradeItem, error) {
	if err := ctx.Err(); err != nil {
		return nil, nil, err
	}
	for _, item := range r.items {
		if item.Status == AgentUpgradePending {
			now := time.Now()
			item.Status, item.Stage, item.StartedAt = AgentUpgradeRunning, "precheck", &now
			return r.batch, item, nil
		}
	}
	return nil, nil, nil
}
func (r *upgradeTestRepo) UpdateItem(ctx context.Context, item *AgentUpgradeItem) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	copy := *item
	r.updates = append(r.updates, &copy)
	if item.Status == AgentUpgradeRunning {
		return r.updateErr
	}
	return nil
}
func (r *upgradeTestRepo) AcquireHost(context.Context, uint, string, time.Time) error {
	return r.acquireErr
}
func (r *upgradeTestRepo) ReleaseHost(context.Context, uint, string) error {
	r.released = true
	return nil
}

func upgradeTestUseCase(t *testing.T, count int) (*AgentUseCase, *upgradeTestRepo) {
	t.Helper()
	now := time.Now()
	records := make([]*AgentGovernanceRecord, 0, count)
	for i := 1; i <= count; i++ {
		records = append(records, &AgentGovernanceRecord{HostID: uint(i), HostName: "host", OSType: OSTypeLinux, SSHUser: "root", CredentialID: 1, AgentRecordID: uint(i), AgentStatus: AgentStatusRunning, AgentVersion: agentVersionMVP, LastHeartbeatAt: &now})
	}
	repo := &upgradeTestRepo{}
	uc := &AgentUseCase{upgradeRepo: repo, agentRepo: &governanceAgentRepo{records: records}}
	return uc, repo
}

func TestSafeUpgradeSubmissionDoesNotRunPreflightAndSurvivesRequestCancellation(t *testing.T) {
	uc, repo := upgradeTestUseCase(t, 64)
	preflightCalls, upgradeCalls := 0, 0
	uc.upgradePreflight = func(ctx context.Context, ids, _ []uint, _ string) (*AgentSafeUpgradePlan, error) {
		preflightCalls++
		if err := ctx.Err(); err != nil {
			t.Fatalf("worker inherited canceled request: %v", err)
		}
		return &AgentSafeUpgradePlan{EligibleHostIDs: ids}, nil
	}
	uc.upgradeReinstall = func(ctx context.Context, ids []uint, _ uint, _ string) ([]*AgentJobVO, error) {
		upgradeCalls++
		if ctx.Value(agentUpgradeOperationContextKey{}) != true {
			t.Fatal("lost upgrade reservation ownership")
		}
		return []*AgentJobVO{{HostID: ids[0], Status: AgentJobStatusFailed, Error: "simulated install failure"}}, nil
	}
	reqCtx, cancel := context.WithCancel(context.Background())
	batch, err := uc.SubmitSafeUpgrade(reqCtx, &AgentSafeUpgradeRequest{RequestID: "64-hosts"}, nil, 7, "http://example.test")
	if err != nil {
		t.Fatal(err)
	}
	cancel()
	if batch.ID == 0 || batch.Pending != 64 || len(batch.Items) != 64 || preflightCalls != 0 || upgradeCalls != 0 {
		t.Fatalf("submission performed remote work or lost tasks: %+v", batch)
	}
	for i := 0; i < 64; i++ {
		if worked, err := uc.RunSafeUpgradeWorkerOnce(context.Background()); err != nil || !worked {
			t.Fatalf("worker stopped at host %d: %v", i, err)
		}
	}
	if preflightCalls != 64 || upgradeCalls != 64 {
		t.Fatalf("preflight=%d upgrade=%d", preflightCalls, upgradeCalls)
	}
	for _, item := range repo.items {
		if item.Status != AgentUpgradeFailed || item.Message != "simulated install failure" || item.FinishedAt == nil {
			t.Fatalf("missing durable failure: %+v", item)
		}
	}
}

func TestSafeUpgradeRecordsSkippedWindowsReasonWithoutInstalling(t *testing.T) {
	uc, repo := upgradeTestUseCase(t, 1)
	_, err := uc.SubmitSafeUpgrade(context.Background(), &AgentSafeUpgradeRequest{}, nil, 7, "http://example.test")
	if err != nil {
		t.Fatal(err)
	}
	uc.upgradePreflight = func(context.Context, []uint, []uint, string) (*AgentSafeUpgradePlan, error) {
		return &AgentSafeUpgradePlan{Skipped: []*AgentSafeUpgradeSkippedVO{{HostID: 1, Reason: "WinRM 预检失败: 连接超时"}}}, nil
	}
	uc.upgradeReinstall = func(context.Context, []uint, uint, string) ([]*AgentJobVO, error) {
		t.Fatal("skipped host was installed")
		return nil, nil
	}
	if _, err := uc.RunSafeUpgradeWorkerOnce(context.Background()); err != nil {
		t.Fatal(err)
	}
	if got := repo.items[0]; got.Status != AgentUpgradeSkipped || !strings.Contains(got.Message, "WinRM") || got.FinishedAt == nil {
		t.Fatalf("skip reason missing: %+v", got)
	}
}

func TestSafeUpgradeDoesNotInstallWhenProgressCannotBePersisted(t *testing.T) {
	uc, repo := upgradeTestUseCase(t, 1)
	_, _ = uc.SubmitSafeUpgrade(context.Background(), &AgentSafeUpgradeRequest{}, nil, 7, "http://example.test")
	repo.updateErr = errors.New("database unavailable")
	uc.upgradePreflight = func(_ context.Context, ids, _ []uint, _ string) (*AgentSafeUpgradePlan, error) {
		return &AgentSafeUpgradePlan{EligibleHostIDs: ids}, nil
	}
	uc.upgradeReinstall = func(context.Context, []uint, uint, string) ([]*AgentJobVO, error) {
		t.Fatal("installation started after persistence failure")
		return nil, nil
	}
	_, _ = uc.RunSafeUpgradeWorkerOnce(context.Background())
	if repo.items[0].Status != AgentUpgradeFailed {
		t.Fatal("missing terminal failure")
	}
}

func TestSafeUpgradeRequiresTargetVersionReport(t *testing.T) {
	for _, version := range []string{agentVersionCurrent, agentVersionMVP} {
		t.Run(version, func(t *testing.T) {
			uc, repo := upgradeTestUseCase(t, 1)
			_, _ = uc.SubmitSafeUpgrade(context.Background(), &AgentSafeUpgradeRequest{}, nil, 7, "http://example.test")
			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			uc.upgradePreflight = func(_ context.Context, ids, _ []uint, _ string) (*AgentSafeUpgradePlan, error) {
				return &AgentSafeUpgradePlan{EligibleHostIDs: ids}, nil
			}
			uc.upgradeReinstall = func(context.Context, []uint, uint, string) ([]*AgentJobVO, error) {
				now := time.Now()
				reports := &upgradeReportRepo{report: &AssetAgent{HostID: 1, Version: version, Status: AgentStatusRunning, LastHeartbeatAt: &now}}
				if version != agentVersionCurrent {
					reports.onRead = cancel
				}
				uc.agentRepo = reports
				return []*AgentJobVO{{ID: 99, HostID: 1, Status: AgentJobStatusSuccess}}, nil
			}
			_, _ = uc.RunSafeUpgradeWorkerOnce(ctx)
			want := AgentUpgradeSuccess
			if version != agentVersionCurrent {
				want = AgentUpgradeFailed
			}
			if repo.items[0].Status != want || repo.items[0].JobID != 99 {
				t.Fatalf("result = %+v, want %s", repo.items[0], want)
			}
		})
	}
}

func TestAgentLifecycleCannotRunOnReservedUpgradeHost(t *testing.T) {
	uc, repo := upgradeTestUseCase(t, 1)
	repo.acquireErr = ErrAgentOperationBusy
	_, err := uc.withAgentOperation(context.Background(), 1, func(context.Context) (*AgentJobVO, error) { t.Fatal("duplicate operation ran"); return nil, nil })
	if !errors.Is(err, ErrAgentOperationBusy) || repo.released {
		t.Fatal("busy host reservation was bypassed or released")
	}
	repo.acquireErr = nil
	_, err = uc.withAgentOperation(context.Background(), 1, func(context.Context) (*AgentJobVO, error) { return nil, errors.New("install failed") })
	if err == nil || !repo.released {
		t.Fatal("failed operation did not release owned reservation")
	}
}

func TestSafeUpgradeRetainsMissingHostsButExcludesUnauthorizedHosts(t *testing.T) {
	uc, repo := upgradeTestUseCase(t, 1)
	batch, err := uc.SubmitSafeUpgrade(context.Background(), &AgentSafeUpgradeRequest{HostIDs: []uint{1, 2, 3}}, []uint{1, 2}, 7, "http://example.test")
	if err != nil {
		t.Fatal(err)
	}
	if batch.Total != 2 || len(repo.items) != 2 || repo.items[1].HostID != 2 {
		t.Fatalf("missing host lost or unauthorized host admitted: %+v", repo.items)
	}
}
