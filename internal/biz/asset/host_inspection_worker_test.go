package asset

import (
	"context"
	"errors"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/ydcloud-dy/opshub/internal/conf"
	"gorm.io/gorm"
)

type workerInspectionRepo struct {
	*fakeExportInspectionRepo
	mu          sync.Mutex
	reports     []*HostInspectionReport
	finalizeErr error
	attempts    int
	persistErr  error
	findings    []*HostInspectionFinding
}

func newWorkerInspectionRepo(count int) *workerInspectionRepo {
	r := &workerInspectionRepo{fakeExportInspectionRepo: &fakeExportInspectionRepo{}}
	for i := 1; i <= count; i++ {
		r.reports = append(r.reports, &HostInspectionReport{Model: gorm.Model{ID: uint(i)}, HostID: uint(i), Status: HostInspectionStatusPending})
	}
	return r
}

func (r *workerInspectionRepo) GetPendingReport(ctx context.Context) (*HostInspectionReport, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	for _, report := range r.reports {
		if report.Status == HostInspectionStatusPending {
			copy := *report
			return &copy, nil
		}
	}
	return nil, gorm.ErrRecordNotFound
}

func (r *workerInspectionRepo) ClaimReport(ctx context.Context, id uint, startedAt time.Time) (*HostInspectionReport, bool, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	for _, report := range r.reports {
		if report.ID == id && report.Status == HostInspectionStatusPending {
			report.Status, report.StartedAt = HostInspectionStatusRunning, &startedAt
			copy := *report
			return &copy, true, nil
		}
	}
	return nil, false, nil
}

func (r *workerInspectionRepo) GetRunningReportsOlderThan(ctx context.Context, cutoff time.Time, limit int) ([]*HostInspectionReport, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	var reports []*HostInspectionReport
	for _, report := range r.reports {
		if report.Status == HostInspectionStatusRunning && report.StartedAt.Before(cutoff) {
			copy := *report
			reports = append(reports, &copy)
		}
	}
	return reports, nil
}

func (r *workerInspectionRepo) FinalizeReport(ctx context.Context, report *HostInspectionReport, findings []*HostInspectionFinding) (bool, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.attempts++
	r.persistErr = ctx.Err()
	if r.finalizeErr != nil {
		return false, r.finalizeErr
	}
	for _, current := range r.reports {
		if current.ID == report.ID && current.Status == HostInspectionStatusRunning {
			*current = *report
			r.findings = findings
			return true, nil
		}
	}
	return false, nil
}

type blockingInspectionHostRepo struct {
	HostRepo
	started chan uint
	release <-chan struct{}
}

func (r *blockingInspectionHostRepo) GetByID(ctx context.Context, id uint) (*Host, error) {
	r.started <- id
	select {
	case <-ctx.Done():
		return nil, ctx.Err()
	case <-r.release:
		return nil, gorm.ErrRecordNotFound
	}
}

func TestHostInspectionWorkerRunsInParallelWithinInstanceLimit(t *testing.T) {
	repo := newWorkerInspectionRepo(5)
	release := make(chan struct{})
	hostRepo := &blockingInspectionHostRepo{started: make(chan uint, 5), release: release}
	uc := &HostInspectionUseCase{repo: repo, hostRepo: hostRepo, cfg: conf.HostInspectionConfig{MaxBatchConcurrency: 2}}
	worker := NewHostInspectionWorker(uc, 5*time.Millisecond)
	worker.Start(context.Background())
	t.Cleanup(func() {
		ctx, cancel := context.WithTimeout(context.Background(), time.Second)
		defer cancel()
		if err := worker.Stop(ctx); err != nil {
			t.Error(err)
		}
	})
	for i := 0; i < 2; i++ {
		select {
		case <-hostRepo.started:
		case <-time.After(time.Second):
			t.Fatal("expected two reports to execute concurrently")
		}
	}
	select {
	case <-hostRepo.started:
		t.Fatal("worker exceeded its instance concurrency limit")
	case <-time.After(30 * time.Millisecond):
	}
	close(release)
	for i := 0; i < 3; i++ {
		select {
		case <-hostRepo.started:
		case <-time.After(time.Second):
			t.Fatal("worker did not drain remaining queued reports")
		}
	}
}

func TestHostInspectionWorkerPersistsTimeoutAndShutdownAfterContextEnds(t *testing.T) {
	for _, cancelParent := range []bool{false, true} {
		name := "deadline"
		if cancelParent {
			name = "shutdown"
		}
		t.Run(name, func(t *testing.T) {
			repo := newWorkerInspectionRepo(1)
			hostRepo := &blockingInspectionHostRepo{started: make(chan uint, 1), release: make(chan struct{})}
			uc := &HostInspectionUseCase{repo: repo, hostRepo: hostRepo, cfg: conf.HostInspectionConfig{ReportTimeoutSeconds: 1}}
			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			done := make(chan error, 1)
			go func() { _, err := uc.RunWorkerOnce(ctx); done <- err }()
			<-hostRepo.started
			if cancelParent {
				cancel()
			}
			select {
			case err := <-done:
				if err != nil {
					t.Fatal(err)
				}
			case <-time.After(2 * time.Second):
				t.Fatal("report execution did not respect its deadline")
			}
			want := HostInspectionStatusTimeout
			if cancelParent {
				want = HostInspectionStatusCanceled
			}
			if repo.reports[0].Status != want || repo.reports[0].FinishedAt == nil {
				t.Fatalf("report = %#v, want persisted %s", repo.reports[0], want)
			}
			if repo.persistErr != nil {
				t.Fatalf("terminal write inherited canceled context: %v", repo.persistErr)
			}
		})
	}
}

func TestHostInspectionWorkerReturnsTerminalWriteFailures(t *testing.T) {
	repo := newWorkerInspectionRepo(1)
	repo.finalizeErr = errors.New("database unavailable")
	hostRepo := newFakeScheduleHostRepo()
	uc := &HostInspectionUseCase{repo: repo, hostRepo: hostRepo}
	worked, err := uc.RunWorkerOnce(context.Background())
	if !worked || !errors.Is(err, repo.finalizeErr) {
		t.Fatalf("RunWorkerOnce() = %v, %v, want persisted failure", worked, err)
	}
	if repo.attempts != 3 || repo.reports[0].Status != HostInspectionStatusRunning {
		t.Fatalf("attempts/status = %d/%s, want bounded retry and recoverable running state", repo.attempts, repo.reports[0].Status)
	}
}

func TestHostInspectionWorkerPublishesReportAndFindingsTogether(t *testing.T) {
	repo := newWorkerInspectionRepo(1)
	hostRepo := newFakeScheduleHostRepo()
	hostRepo.hosts[1] = newScheduleTestHost(1, "host-a", "10.0.0.1")
	now := time.Now()
	hostRepo.hosts[1].LastCollectAt = &now
	hostRepo.hosts[1].CollectStatus = CollectStatusOnline
	hostRepo.hosts[1].CPUUsage = 95
	snapshot := DefaultHostInspectionTemplateSnapshot()
	snapshot.Categories = []string{"resource"}
	ApplyHostInspectionTemplateSnapshot(repo.reports[0], snapshot)
	uc := &HostInspectionUseCase{repo: repo, hostRepo: hostRepo, inventoryRepo: &capabilityInventoryRepo{}}
	worked, err := uc.RunWorkerOnce(context.Background())
	if err != nil || !worked {
		t.Fatalf("RunWorkerOnce() = %v, %v", worked, err)
	}
	report := repo.reports[0]
	if report.Status != HostInspectionStatusSuccess || report.GeneratedAt == nil || len(repo.findings) == 0 {
		t.Fatalf("report/findings = %#v, %d", report, len(repo.findings))
	}
	for _, finding := range repo.findings {
		if finding.ReportID != report.ID || finding.HostID != report.HostID {
			t.Fatalf("finding belongs to another execution: %#v", finding)
		}
	}
}

func TestHostInspectionWorkerPublishesPartialReportAndFindingsTogether(t *testing.T) {
	repo := newWorkerInspectionRepo(1)
	hostRepo := newFakeScheduleHostRepo()
	hostRepo.hosts[1] = newScheduleTestHost(1, "host-a", "10.0.0.1")
	now := time.Now()
	hostRepo.hosts[1].LastCollectAt = &now
	hostRepo.hosts[1].CollectStatus = CollectStatusOnline
	hostRepo.hosts[1].CPUUsage = 95
	uc := &HostInspectionUseCase{repo: repo, hostRepo: hostRepo, inventoryRepo: &capabilityInventoryRepo{}}
	worked, err := uc.RunWorkerOnce(context.Background())
	if err != nil || !worked {
		t.Fatalf("RunWorkerOnce() = %v, %v", worked, err)
	}
	report := repo.reports[0]
	if report.Status != HostInspectionStatusPartialFailed || report.GeneratedAt == nil || len(repo.findings) == 0 {
		t.Fatalf("partial execution lost report/findings: %+v", report)
	}
	for _, finding := range repo.findings {
		if finding.ReportID != report.ID || finding.HostID != report.HostID {
			t.Fatal("partial report and findings were not published together")
		}
	}
}

func TestHostInspectionWorkerRecoversOnlyStaleRunningReports(t *testing.T) {
	repo := newWorkerInspectionRepo(1)
	startedAt := time.Now().Add(-10 * time.Minute)
	repo.reports[0].Status, repo.reports[0].StartedAt = HostInspectionStatusRunning, &startedAt
	uc := &HostInspectionUseCase{repo: repo}
	worked, err := uc.RunWorkerOnce(context.Background())
	if err != nil || worked || repo.reports[0].Status != HostInspectionStatusTimeout {
		t.Fatalf("recovery result = %v, %v, %s", worked, err, repo.reports[0].Status)
	}
}

func TestHostInspectionWorkerChecksCurrentManualAuthorization(t *testing.T) {
	repo := newWorkerInspectionRepo(1)
	repo.reports[0].OperatorID = 42
	repo.reports[0].TriggerType = HostInspectionTriggerTypeManual
	uc := &HostInspectionUseCase{repo: repo}
	uc.SetManualAuthorization(func(_ context.Context, userID, hostID uint) bool {
		if userID != 42 || hostID != 1 {
			t.Fatalf("authorization checked the wrong job: %d/%d", userID, hostID)
		}
		return false
	})
	worked, err := uc.RunWorkerOnce(context.Background())
	if !worked || err != nil {
		t.Fatalf("RunWorkerOnce() = %v, %v", worked, err)
	}
	report := repo.reports[0]
	if report.Status != HostInspectionStatusFailed || !strings.Contains(report.ErrorMessage, "巡检权限") || len(repo.findings) != 0 {
		t.Fatalf("revoked job did not end before collection: %s %s", report.Status, report.ErrorMessage)
	}
}
