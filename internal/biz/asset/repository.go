// Copyright (c) 2026 DYCloud J.
//
// Permission is hereby granted, free of charge, to any person obtaining a copy of
// this software and associated documentation files (the "Software"), to deal in
// the Software without restriction, including without limitation the rights to
// use, copy, modify, merge, publish, distribute, sublicense, and/or sell copies of
// the Software, and to permit persons to whom the Software is furnished to do so,
// subject to the following conditions:
//
// The above copyright notice and this permission notice shall be included in all
// copies or substantial portions of the Software.
//
// THE SOFTWARE IS PROVIDED "AS IS", WITHOUT WARRANTY OF ANY KIND, EXPRESS OR
// IMPLIED, INCLUDING BUT NOT LIMITED TO THE WARRANTIES OF MERCHANTABILITY, FITNESS
// FOR A PARTICULAR PURPOSE AND NONINFRINGEMENT. IN NO EVENT SHALL THE AUTHORS OR
// COPYRIGHT HOLDERS BE LIABLE FOR ANY CLAIM, DAMAGES OR OTHER LIABILITY, WHETHER
// IN AN ACTION OF CONTRACT, TORT OR OTHERWISE, ARISING FROM, OUT OF OR IN
// CONNECTION WITH THE SOFTWARE OR THE USE OR OTHER DEALINGS IN THE SOFTWARE.

package asset

import (
	"context"
	"time"
)

type AssetGroupRepo interface {
	Create(ctx context.Context, group *AssetGroup) error
	Update(ctx context.Context, group *AssetGroup) error
	Delete(ctx context.Context, id uint) error
	GetByID(ctx context.Context, id uint) (*AssetGroup, error)
	GetAll(ctx context.Context) ([]*AssetGroup, error)
	CountHostsByGroup(ctx context.Context, accessibleHostIDs []uint) (map[uint]int, error)
	List(ctx context.Context, page, pageSize int, keyword string) ([]*AssetGroup, int64, error)
}

type HostRepo interface {
	Create(ctx context.Context, host *Host) error
	CreateOrUpdate(ctx context.Context, host *Host) error
	Update(ctx context.Context, host *Host) error
	UpdateFields(ctx context.Context, host *Host, fields ...string) error
	UpdateCollection(ctx context.Context, host *Host, success bool) error
	RegisterAgent(ctx context.Context, host *Host) error
	UpdateAgentReport(ctx context.Context, host *Host, previousAgentID string, decision HostMachineIdentityDecision) error
	Delete(ctx context.Context, id uint) error
	GetByID(ctx context.Context, id uint) (*Host, error)
	List(ctx context.Context, query HostListQuery) ([]*Host, int64, error)
	MachineTypeFacets(ctx context.Context, query HostListQuery) (*HostMachineTypeFacets, error)
	GetByGroupID(ctx context.Context, groupID uint) ([]*Host, error)
	GetByIP(ctx context.Context, ip string) (*Host, error)
	GetByCloudInstanceID(ctx context.Context, instanceID string) (*Host, error)
	CountByCredentialID(ctx context.Context, credentialID uint) (int64, error)
}

type HostMachineIdentityRepo interface {
	CreateEvent(ctx context.Context, event *HostMachineIdentityEvent) error
	ListEvents(ctx context.Context, hostID uint, limit int) ([]*HostMachineIdentityEvent, error)
}

type HostInspectionRepo interface {
	CreateReport(ctx context.Context, report *HostInspectionReport) error
	CreateBatch(ctx context.Context, batch *HostInspectionBatch, items []*HostInspectionBatchItem, reports []*HostInspectionReport) error
	UpdateReport(ctx context.Context, report *HostInspectionReport) error
	UpdateBatch(ctx context.Context, batch *HostInspectionBatch) error
	UpdateBatchItem(ctx context.Context, item *HostInspectionBatchItem) error
	ReplaceFindings(ctx context.Context, reportID uint, findings []*HostInspectionFinding) error
	GetReportByID(ctx context.Context, id uint) (*HostInspectionReport, error)
	GetReportsByIDs(ctx context.Context, ids []uint) ([]*HostInspectionReport, error)
	GetLatestReportByHostID(ctx context.Context, hostID uint) (*HostInspectionReport, error)
	GetFindingsByReportID(ctx context.Context, reportID uint) ([]*HostInspectionFinding, error)
	GetFindingsByReportIDs(ctx context.Context, reportIDs []uint) ([]*HostInspectionFinding, error)
	ListFiringAlerts(ctx context.Context, hostID uint) ([]HostInspectionAlert, error)
	ListReports(ctx context.Context, query HostInspectionReportQuery) ([]*HostInspectionReport, int64, error)
	ListBatches(ctx context.Context, query HostInspectionBatchQuery) ([]*HostInspectionBatch, int64, error)
	ListTasks(ctx context.Context, query HostInspectionTaskQuery) ([]*HostInspectionTaskVO, int64, error)
	SummarizeTasks(ctx context.Context, query HostInspectionTaskQuery) (HostInspectionTaskSummary, error)
	CreateSchedule(ctx context.Context, schedule *HostInspectionSchedule) error
	UpdateSchedule(ctx context.Context, schedule *HostInspectionSchedule) error
	DeleteSchedule(ctx context.Context, id uint) error
	GetScheduleByID(ctx context.Context, id uint) (*HostInspectionSchedule, error)
	ListSchedules(ctx context.Context, query HostInspectionScheduleQuery) ([]*HostInspectionSchedule, int64, error)
	ClaimDueSchedule(ctx context.Context, now time.Time) (*HostInspectionSchedule, bool, error)
	UpdateScheduleRunResult(ctx context.Context, scheduleID uint, batchID uint, lastRunAt time.Time, nextRunAt *time.Time, status string, errorMessage string) error
	ListCompletedUnnotifiedSchedules(ctx context.Context, limit int) ([]*HostInspectionSchedule, error)
	UpdateScheduleNotifyResult(ctx context.Context, scheduleID uint, batchID uint, status string, errorMessage string) error
	ListBatchesByScheduleID(ctx context.Context, scheduleID uint, query HostInspectionBatchQuery) ([]*HostInspectionBatch, int64, error)
	CreateEmailLog(ctx context.Context, log *HostInspectionEmailLog) error
	UpdateEmailLog(ctx context.Context, log *HostInspectionEmailLog) error
	ListEmailLogs(ctx context.Context, query HostInspectionEmailLogQuery) ([]*HostInspectionEmailLog, int64, error)
	GetPendingReport(ctx context.Context) (*HostInspectionReport, error)
	GetRunningReportsOlderThan(ctx context.Context, cutoff time.Time, limit int) ([]*HostInspectionReport, error)
	FindActiveReport(ctx context.Context, operatorID, hostID uint, mode string, since time.Time) (*HostInspectionReport, error)
	FindReportByIdempotencyKey(ctx context.Context, operatorID uint, key string) (*HostInspectionReport, error)
	ClaimReport(ctx context.Context, id uint, startedAt time.Time) (*HostInspectionReport, bool, error)
	FinalizeReport(ctx context.Context, report *HostInspectionReport, findings []*HostInspectionFinding) (bool, error)
	GetBatchByID(ctx context.Context, id uint) (*HostInspectionBatch, error)
	GetBatchItems(ctx context.Context, batchID uint) ([]*HostInspectionBatchItem, error)
	FindBatchByIdempotencyKey(ctx context.Context, operatorID uint, key string) (*HostInspectionBatch, error)
	UpdateBatchItemByReport(ctx context.Context, report *HostInspectionReport) error
	RefreshBatchStatus(ctx context.Context, batchID uint) (*HostInspectionBatch, error)
}

type AssetAgentRepo interface {
	Create(ctx context.Context, agent *AssetAgent) error
	Update(ctx context.Context, agent *AssetAgent) error
	GetByHostID(ctx context.Context, hostID uint) (*AssetAgent, error)
	GetByAgentID(ctx context.Context, agentID string) (*AssetAgent, error)
	List(ctx context.Context, query AgentListQuery) ([]*AssetAgent, int64, error)
	ListGovernance(ctx context.Context, accessibleHostIDs []uint) ([]*AgentGovernanceRecord, error)
	ListUnconfirmedOlderThan(ctx context.Context, cutoff time.Time, limit int) ([]*AssetAgent, error)
	DeleteByHostID(ctx context.Context, hostID uint) error
}

type AssetHostInventoryRepo interface {
	Upsert(ctx context.Context, inventory *AssetHostInventory) error
	GetByHostID(ctx context.Context, hostID uint) (*AssetHostInventory, error)
	DeleteByHostID(ctx context.Context, hostID uint) error
}

type AssetHostPublicIPHistoryRepo interface {
	Observe(ctx context.Context, hostID uint, ip, source string, observedAt time.Time) error
	ListByHostID(ctx context.Context, hostID uint, limit int) ([]*AssetHostPublicIPHistory, error)
}

type AssetAgentJobRepo interface {
	Create(ctx context.Context, job *AssetAgentJob) error
	Update(ctx context.Context, job *AssetAgentJob) error
	GetByID(ctx context.Context, id uint) (*AssetAgentJob, error)
	GetLatestByHostID(ctx context.Context, hostID uint) (*AssetAgentJob, error)
	ListRunningOlderThan(ctx context.Context, cutoff time.Time, limit int) ([]*AssetAgentJob, error)
}

type CredentialRepo interface {
	Create(ctx context.Context, credential *Credential) error
	Update(ctx context.Context, credential *Credential) error
	Delete(ctx context.Context, id uint) error
	GetByID(ctx context.Context, id uint) (*Credential, error)
	GetByIDDecrypted(ctx context.Context, id uint) (*Credential, error)
	List(ctx context.Context, query CredentialListQuery) ([]*Credential, int64, error)
	GetAll(ctx context.Context) ([]*Credential, error)
	ListBindings(ctx context.Context, credentialID uint) ([]*CredentialBinding, error)
	GetUsageSummaries(ctx context.Context, credentialIDs []uint) (map[uint]*CredentialUsageSummary, error)
	UpdateVerification(ctx context.Context, id uint, verifiedAt time.Time, status string) error
	CreateAuditEvent(ctx context.Context, event *CredentialAuditEvent) error
	ListSecretVersions(ctx context.Context, credentialID uint) ([]*CredentialSecretVersion, error)
	ListAuditEvents(ctx context.Context, credentialID uint, limit int) ([]*CredentialAuditEvent, error)
}

type CloudAccountRepo interface {
	Create(ctx context.Context, account *CloudAccount) error
	Update(ctx context.Context, account *CloudAccount) error
	Delete(ctx context.Context, id uint) error
	GetByID(ctx context.Context, id uint) (*CloudAccount, error)
	List(ctx context.Context, page, pageSize int) ([]*CloudAccount, int64, error)
	GetAll(ctx context.Context) ([]*CloudAccount, error)
}

// CloudBillingRepo persists normalized cloud billing data. Replacing an account
// month is transactional so a failed provider call cannot erase the last usable
// bill snapshot.
type CloudBillingRepo interface {
	ReplaceRecords(ctx context.Context, cloudAccountID uint, billingMonth string, records []*CloudBillRecord) error
	// ReplaceAmapRecords replaces a source/month only after the reader has
	// positively identified a complete provider snapshot. Incremental Amap
	// reads use UpsertAmapRecords instead so an incomplete console response can
	// never erase older bill rows.
	ReplaceAmapRecords(ctx context.Context, amapBillingSourceID uint, billingMonth string, records []*CloudBillRecord) error
	UpsertAmapRecords(ctx context.Context, records []*CloudBillRecord) error
	// ApplyAliyunTimingEnrichments only fills blank non-financial timing fields
	// after a caller has independently validated a detailed-bill fetch. It must
	// leave amounts, record identity and snapshot membership untouched.
	ApplyAliyunTimingEnrichments(ctx context.Context, cloudAccountID uint, billingMonth string, details []AliyunBillTimingEnrichment) (*AliyunBillTimingApplyResult, error)
	// ApplyAliyunBillDateEnrichments only fills an absent Alibaba Cloud
	// billing-date/range from DAILY resource bills. It must never change any
	// financial amount, time of day, or snapshot membership.
	ApplyAliyunBillDateEnrichments(ctx context.Context, cloudAccountID uint, billingMonth string, details []AliyunBillDateEnrichment) (*AliyunBillDateApplyResult, error)
	// ApplyAliyunOSSDetailTimingEnrichments is isolated from the QueryBill
	// matcher because OSS files carry a resource ID and a different source
	// identity. It only fills blank non-financial fields and treats collisions
	// as ambiguous.
	ApplyAliyunOSSDetailTimingEnrichments(ctx context.Context, cloudAccountID uint, billingMonth string, details []AliyunBillOSSDetailTimingEnrichment) (*AliyunBillTimingApplyResult, error)
	ListRecords(ctx context.Context, query CloudBillQuery) ([]*CloudBillRecord, int64, error)
	GetOverview(ctx context.Context, query CloudBillQuery) (*CloudBillOverviewAggregate, error)
	ListBreakdown(ctx context.Context, query CloudBillQuery, dimension string, limit int) ([]*CloudBillBreakdown, error)
	CreateSyncJob(ctx context.Context, job *CloudBillSyncJob) error
	UpdateSyncJob(ctx context.Context, job *CloudBillSyncJob) error
	ListSyncJobs(ctx context.Context, query CloudBillSyncJobQuery) ([]*CloudBillSyncJob, int64, error)
}

// AmapBillingSourceRepo keeps an authorized, read-only Amap browser session
// separately from cloud accounts. The encrypted session is never exposed by
// these methods' return values; callers may only decrypt it inside the billing
// use case when making an allowed provider request.
type AmapBillingSourceRepo interface {
	Create(ctx context.Context, source *AmapBillingSource) error
	Update(ctx context.Context, source *AmapBillingSource) error
	Delete(ctx context.Context, id uint) error
	GetByID(ctx context.Context, id uint) (*AmapBillingSource, error)
	List(ctx context.Context) ([]*AmapBillingSource, error)
	ListEnabled(ctx context.Context) ([]*AmapBillingSource, error)
	UpdateVerification(ctx context.Context, id uint, verifiedAt *time.Time, lastError string) error
	// UpdateRuntimeState is intentionally narrow so a collector cannot write a
	// stale administrative configuration back over an edited source row.
	UpdateRuntimeState(ctx context.Context, id uint, syncedAt, probedAt *time.Time, probeSummary, lastError string) error
}

// AmapBillingLockRepo serializes read-only Amap source/month collection across
// processes. It is separate from cloud account locks to prevent a SaaS source
// ID from colliding with a cloud account ID.
type AmapBillingLockRepo interface {
	TryAcquire(ctx context.Context, sourceID uint, billingMonth, leaseToken string, leaseTTL time.Duration) (bool, error)
	Release(ctx context.Context, sourceID uint, billingMonth, leaseToken string) error
}

// AmapServiceUsageRepo stores normalized, non-financial service-usage
// snapshots separately from supplier bill records. This boundary prevents
// quota counters from ever being aggregated as CNY cost.
type AmapServiceUsageRepo interface {
	UpsertSnapshots(ctx context.Context, items []*AmapServiceUsageSnapshot) error
	ListLatest(ctx context.Context, query AmapServiceUsageQuery) ([]*AmapServiceUsageSnapshot, error)
}

// AliyunBillDetailStageRepo retains detail-bill payloads separately from the
// normalized monthly resource snapshot. Callers must stage and validate data
// before any later enrichment flow may consume it; none of these methods may
// replace or update CloudBillRecord rows.
type AliyunBillDetailStageRepo interface {
	Stage(ctx context.Context, detail *AliyunBillDetailStage) (*AliyunBillDetailStage, error)
	Validate(ctx context.Context, sourceKey string) (*AliyunBillDetailStage, error)
	StageAndValidate(ctx context.Context, detail *AliyunBillDetailStage) (*AliyunBillDetailStage, error)
	GetBySourceKey(ctx context.Context, sourceKey string) (*AliyunBillDetailStage, error)
	List(ctx context.Context, query AliyunBillDetailStageQuery) ([]*AliyunBillDetailStage, int64, error)
}

// AliyunBillOSSSourceRepo persists non-secret OSS bill-source configuration
// and immutable object-import audits. It deliberately has no method for
// storing separate OSS credentials; reader credentials remain in CloudAccount.
type AliyunBillOSSSourceRepo interface {
	Create(ctx context.Context, source *AliyunBillOSSSource) error
	Update(ctx context.Context, source *AliyunBillOSSSource) error
	// UpdateRuntimeState changes only scan/import operational status. Keeping it
	// separate from Update prevents a long-running scan or import from writing a
	// stale copy of an administrator-edited source configuration back to storage.
	UpdateRuntimeState(ctx context.Context, id uint, scannedAt, importedAt *time.Time, lastError string) error
	Delete(ctx context.Context, id uint) error
	GetByID(ctx context.Context, id uint) (*AliyunBillOSSSource, error)
	List(ctx context.Context) ([]*AliyunBillOSSSource, error)
	CreateImport(ctx context.Context, item *AliyunBillOSSImport) error
	UpdateImport(ctx context.Context, item *AliyunBillOSSImport) error
	GetImportByKey(ctx context.Context, importKey string) (*AliyunBillOSSImport, error)
	GetLatestImportByContentKey(ctx context.Context, contentKey string) (*AliyunBillOSSImport, error)
	ListImports(ctx context.Context, query AliyunBillOSSImportQuery) ([]*AliyunBillOSSImport, int64, error)
}

// CloudBillingTaskRepo keeps automatic billing work durable. State-changing
// methods require the lease token returned by ClaimDue so a stale worker cannot
// overwrite a newer worker's result.
type CloudBillingTaskRepo interface {
	EnqueueIfAbsent(ctx context.Context, task *CloudBillSyncTask) (*CloudBillSyncTask, bool, error)
	ClaimDue(ctx context.Context, now time.Time, leaseToken string, leaseTTL time.Duration, limit int) ([]*CloudBillSyncTask, error)
	MarkSuccess(ctx context.Context, taskID uint, leaseToken string, lastJobID *uint, now time.Time) (bool, error)
	MarkRetry(ctx context.Context, taskID uint, leaseToken string, lastJobID *uint, nextRunAt time.Time, errorClass, errorMessage string, now time.Time) (*CloudBillSyncTask, bool, error)
	MarkFailed(ctx context.Context, taskID uint, leaseToken string, lastJobID *uint, errorClass, errorMessage string, now time.Time) (bool, error)
	MarkSkipped(ctx context.Context, taskID uint, leaseToken, reason string, now time.Time) (bool, error)
	GetByID(ctx context.Context, id uint) (*CloudBillSyncTask, error)
	List(ctx context.Context, query CloudBillSyncTaskQuery) ([]*CloudBillSyncTask, int64, error)
	GetStatusSummary(ctx context.Context, query CloudBillSyncTaskQuery) (*CloudBillSyncTaskStatusSummary, error)
}

// CloudBillingLockRepo holds an account-month lease while a provider import is
// running. The lock is intentionally independent of a task lease so manual and
// automatic syncs cannot replace the same bill snapshot concurrently.
type CloudBillingLockRepo interface {
	TryAcquire(ctx context.Context, cloudAccountID uint, billingMonth, leaseToken string, leaseTTL time.Duration) (bool, error)
	Release(ctx context.Context, cloudAccountID uint, billingMonth, leaseToken string) error
}

type DesktopSessionRepo interface {
	Create(ctx context.Context, session *DesktopSession) error
	Update(ctx context.Context, session *DesktopSession) error
	Touch(ctx context.Context, id uint, at time.Time) error
	Delete(ctx context.Context, id uint) error
	GetByID(ctx context.Context, id uint) (*DesktopSession, error)
	GetBySessionUUID(ctx context.Context, sessionUUID string) (*DesktopSession, error)
	List(ctx context.Context, page, pageSize int, keyword, status string, userID uint) ([]*DesktopSession, int64, error)
	ListStaleOpen(ctx context.Context, cutoff time.Time, limit int) ([]*DesktopSession, error)
}

type VirtualizationPlatformRepo interface {
	Create(ctx context.Context, platform *VirtualizationPlatform) error
	Update(ctx context.Context, platform *VirtualizationPlatform) error
	Delete(ctx context.Context, id uint) error
	GetByID(ctx context.Context, id uint) (*VirtualizationPlatform, error)
	List(ctx context.Context, page, pageSize int, keyword string) ([]*VirtualizationPlatform, int64, error)
	ListEnabled(ctx context.Context) ([]*VirtualizationPlatform, error)
}

type VirtualizationClusterRepo interface {
	UpsertBatch(ctx context.Context, items []*VirtualizationCluster) error
	GetByID(ctx context.Context, id uint) (*VirtualizationCluster, error)
	ListByPlatformID(ctx context.Context, platformID uint) ([]*VirtualizationCluster, error)
}

type VirtualizationHostRepo interface {
	UpsertBatch(ctx context.Context, items []*VirtualizationHost) error
	GetByID(ctx context.Context, id uint) (*VirtualizationHost, error)
	ListByPlatformID(ctx context.Context, platformID uint) ([]*VirtualizationHost, error)
}

type VirtualizationGuestRepo interface {
	UpsertBatch(ctx context.Context, items []*VirtualizationGuest) error
	GetByID(ctx context.Context, id uint) (*VirtualizationGuest, error)
	List(ctx context.Context, req *VirtualizationGuestListRequest) ([]*VirtualizationGuest, int64, error)
	ListByPlatformID(ctx context.Context, platformID uint) ([]*VirtualizationGuest, error)
}

type VirtualizationGuestBindingRepo interface {
	Create(ctx context.Context, binding *VirtualizationGuestBinding) error
	Update(ctx context.Context, binding *VirtualizationGuestBinding) error
	GetActiveByGuestID(ctx context.Context, guestID uint) (*VirtualizationGuestBinding, error)
	GetByGuestID(ctx context.Context, guestID uint) (*VirtualizationGuestBinding, error)
}

type VirtualizationSyncJobRepo interface {
	Create(ctx context.Context, job *VirtualizationSyncJob) error
	Update(ctx context.Context, job *VirtualizationSyncJob) error
	ListByPlatformID(ctx context.Context, platformID uint, page, pageSize int) ([]*VirtualizationSyncJob, int64, error)
}

type VirtualizationPlatformMetricRepo interface {
	Create(ctx context.Context, item *VirtualizationPlatformMetric) error
	ListByPlatformID(ctx context.Context, platformID uint, start, end time.Time) ([]*VirtualizationPlatformMetric, error)
}

type VirtualizationClusterMetricRepo interface {
	CreateBatch(ctx context.Context, items []*VirtualizationClusterMetric) error
	ListByClusterID(ctx context.Context, clusterID uint, start, end time.Time) ([]*VirtualizationClusterMetric, error)
}

type VirtualizationActionLogRepo interface {
	Create(ctx context.Context, item *VirtualizationActionLog) error
	Update(ctx context.Context, item *VirtualizationActionLog) error
	List(ctx context.Context, req *VirtualizationActionLogListRequest) ([]*VirtualizationActionLog, int64, error)
}

type VirtualizationPolicyRepo interface {
	GetOnboardConflictPolicy(ctx context.Context) (string, error)
	SaveOnboardConflictPolicy(ctx context.Context, policy string) error
	GetWriteOperationsEnabled(ctx context.Context) (bool, error)
	SaveWriteOperationsEnabled(ctx context.Context, enabled bool) error
}
