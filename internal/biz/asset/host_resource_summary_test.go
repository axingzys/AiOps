package asset

import (
	"context"
	"testing"
	"time"

	"github.com/ydcloud-dy/opshub/internal/conf"
	"gorm.io/gorm"
)

func TestListResourceSummariesReturnsOnlyRequestedSavedSnapshots(t *testing.T) {
	staleHeartbeat := time.Now().Add(-3*time.Minute - time.Second)
	lastCollectAt := time.Date(2026, time.August, 13, 8, 9, 10, 0, time.Local)
	lastReportAt := time.Date(2026, time.August, 13, 8, 8, 9, 0, time.Local)
	hosts := newResourceSummaryHostRepo(
		&Host{
			Model:                gorm.Model{ID: 11},
			ManagementMode:       ManagementModeAgent,
			AgentID:              "agent-11",
			Status:               1,
			CollectStatus:        CollectStatusOnline,
			CollectError:         "saved collection warning",
			CPUCores:             8,
			CPUUsage:             37.5,
			MemoryTotal:          16,
			MemoryUsed:           8,
			MemoryUsage:          50,
			DiskTotal:            100,
			DiskUsed:             25,
			DiskUsage:            25,
			LastCollectAt:        &lastCollectAt,
			AgentLastHeartbeatAt: &staleHeartbeat,
			AgentLastReportAt:    &lastReportAt,
		},
		&Host{Model: gorm.Model{ID: 12}, ManagementMode: ManagementModeSSH, CPUUsage: 99},
	)
	uc := NewHostUseCase(hosts, nil, nil, nil, nil, nil, conf.PrometheusConfig{}, nil)

	got, err := uc.ListResourceSummaries(context.Background(), []uint{11, 11})

	if err != nil {
		t.Fatalf("ListResourceSummaries() error = %v", err)
	}
	if len(got) != 1 {
		t.Fatalf("ListResourceSummaries() returned %d summaries, want 1: %#v", len(got), got)
	}
	if hosts.listCalls != 1 || hosts.page != 1 || hosts.pageSize != 1 {
		t.Fatalf("repository calls = %d page=%d pageSize=%d, want one call with page=1 pageSize=1", hosts.listCalls, hosts.page, hosts.pageSize)
	}

	summary := got[0]
	if summary.ID != 11 {
		t.Fatalf("summary ID = %d, want 11", summary.ID)
	}
	if summary.Status != 0 || summary.StatusText != "离线" || summary.CollectStatus != CollectStatusOffline || summary.CollectStatusText != "离线" {
		t.Fatalf("runtime state = status=%d statusText=%q collectStatus=%q collectStatusText=%q, want offline Agent state", summary.Status, summary.StatusText, summary.CollectStatus, summary.CollectStatusText)
	}
	if summary.CollectError != "saved collection warning" {
		t.Fatalf("CollectError = %q, want saved collection warning", summary.CollectError)
	}
	if summary.CPUCores != 8 || summary.CPUUsage != 37.5 {
		t.Fatalf("CPU snapshot = cores=%d usage=%v, want 8/37.5", summary.CPUCores, summary.CPUUsage)
	}
	if summary.MemoryTotal != 16 || summary.MemoryUsed != 8 || summary.MemoryUsage != 50 {
		t.Fatalf("memory snapshot = total=%d used=%d usage=%v, want 16/8/50", summary.MemoryTotal, summary.MemoryUsed, summary.MemoryUsage)
	}
	if summary.DiskTotal != 100 || summary.DiskUsed != 25 || summary.DiskUsage != 25 {
		t.Fatalf("disk snapshot = total=%d used=%d usage=%v, want 100/25/25", summary.DiskTotal, summary.DiskUsed, summary.DiskUsage)
	}
	if summary.LastCollectAt != "2026-08-13 08:09:10" || summary.AgentLastReportAt != "2026-08-13 08:08:09" {
		t.Fatalf("saved timestamps = lastCollectAt=%q agentLastReportAt=%q, want exact saved values", summary.LastCollectAt, summary.AgentLastReportAt)
	}
	if summary.AgentLastHeartbeatAt != staleHeartbeat.Format("2006-01-02 15:04:05") {
		t.Fatalf("AgentLastHeartbeatAt = %q, want %q", summary.AgentLastHeartbeatAt, staleHeartbeat.Format("2006-01-02 15:04:05"))
	}
}

func TestListResourceSummariesReturnsEmptyNonNilListForNoIDs(t *testing.T) {
	repo := newResourceSummaryHostRepo(&Host{Model: gorm.Model{ID: 11}})
	uc := NewHostUseCase(repo, nil, nil, nil, nil, nil, conf.PrometheusConfig{}, nil)

	got, err := uc.ListResourceSummaries(context.Background(), []uint{0, 0})

	if err != nil {
		t.Fatalf("ListResourceSummaries() error = %v", err)
	}
	if got == nil || len(got) != 0 {
		t.Fatalf("ListResourceSummaries() = %#v, want non-nil empty list", got)
	}
	if repo.listCalls != 0 {
		t.Fatalf("repository list calls = %d, want 0", repo.listCalls)
	}
}

type resourceSummaryHostRepo struct {
	HostRepo
	hosts     []*Host
	listCalls int
	page      int
	pageSize  int
}

func newResourceSummaryHostRepo(hosts ...*Host) *resourceSummaryHostRepo {
	return &resourceSummaryHostRepo{hosts: hosts}
}

func (r *resourceSummaryHostRepo) Create(context.Context, *Host) error         { return nil }
func (r *resourceSummaryHostRepo) CreateOrUpdate(context.Context, *Host) error { return nil }
func (r *resourceSummaryHostRepo) Update(context.Context, *Host) error         { return nil }
func (r *resourceSummaryHostRepo) Delete(context.Context, uint) error          { return nil }
func (r *resourceSummaryHostRepo) GetByID(_ context.Context, id uint) (*Host, error) {
	for _, host := range r.hosts {
		if host.ID == id {
			return host, nil
		}
	}
	return nil, gorm.ErrRecordNotFound
}
func (r *resourceSummaryHostRepo) List(_ context.Context, query HostListQuery) ([]*Host, int64, error) {
	r.listCalls++
	r.page = query.Page
	r.pageSize = query.PageSize
	allowed := make(map[uint]struct{}, len(query.AccessibleHostIDs))
	for _, id := range query.AccessibleHostIDs {
		allowed[id] = struct{}{}
	}
	list := make([]*Host, 0, len(query.AccessibleHostIDs))
	for _, host := range r.hosts {
		if _, ok := allowed[host.ID]; ok {
			list = append(list, host)
		}
	}
	return list, int64(len(list)), nil
}
func (r *resourceSummaryHostRepo) MachineTypeFacets(context.Context, HostListQuery) (*HostMachineTypeFacets, error) {
	return &HostMachineTypeFacets{}, nil
}
func (r *resourceSummaryHostRepo) GetByGroupID(context.Context, uint) ([]*Host, error) {
	return nil, nil
}
func (r *resourceSummaryHostRepo) GetByIP(context.Context, string) (*Host, error) {
	return nil, gorm.ErrRecordNotFound
}
func (r *resourceSummaryHostRepo) GetByCloudInstanceID(context.Context, string) (*Host, error) {
	return nil, gorm.ErrRecordNotFound
}
func (r *resourceSummaryHostRepo) CountByCredentialID(context.Context, uint) (int64, error) {
	return 0, nil
}
