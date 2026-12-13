package asset

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"strings"
	"time"
)

var ErrHostInspectionIssueConflict = errors.New("问题已更新，请刷新后重试")

type HostInspectionIssue struct {
	ID                    uint       `gorm:"primaryKey" json:"id"`
	IssueKey              string     `gorm:"type:char(64);not null;uniqueIndex" json:"-"`
	HostID                uint       `gorm:"not null;index" json:"hostId"`
	HostName              string     `gorm:"type:varchar(100)" json:"hostName"`
	HostIP                string     `gorm:"type:varchar(50)" json:"hostIp"`
	CheckKey              string     `gorm:"type:varchar(80);not null;index" json:"checkKey"`
	ResourceKey           string     `gorm:"type:varchar(500);not null" json:"resourceKey"`
	Category              string     `gorm:"type:varchar(40);index" json:"category"`
	Title                 string     `gorm:"type:varchar(200)" json:"title"`
	Severity              string     `gorm:"type:varchar(20);index" json:"severity"`
	Status                string     `gorm:"type:varchar(20);not null;index" json:"status"`
	FirstReportID         uint       `gorm:"index" json:"firstReportId"`
	LastReportID          uint       `gorm:"index" json:"lastReportId"`
	LastEvaluatedReportID uint       `gorm:"index" json:"lastEvaluatedReportId"`
	TemplateSnapshotHash  string     `gorm:"type:varchar(64)" json:"-"`
	RuleVersion           string     `gorm:"type:varchar(30)" json:"ruleVersion"`
	FirstSeenAt           time.Time  `json:"firstSeenAt"`
	LastSeenAt            time.Time  `json:"lastSeenAt"`
	ResolvedAt            *time.Time `json:"resolvedAt"`
	AssigneeID            uint       `gorm:"index" json:"assigneeId"`
	AssigneeName          string     `gorm:"type:varchar(100)" json:"assigneeName"`
	IgnoreReason          string     `gorm:"type:varchar(1000)" json:"ignoreReason"`
	Version               uint       `gorm:"not null;default:1" json:"version"`
	CreatedAt             time.Time  `json:"createdAt"`
	UpdatedAt             time.Time  `json:"updatedAt"`
}

func (HostInspectionIssue) TableName() string { return "asset_host_inspection_issues" }

type HostInspectionIssueEvent struct {
	ID         uint      `gorm:"primaryKey" json:"id"`
	IssueID    uint      `gorm:"not null;index" json:"issueId"`
	ReportID   uint      `gorm:"index" json:"reportId"`
	Action     string    `gorm:"type:varchar(30);not null" json:"action"`
	FromStatus string    `gorm:"type:varchar(20)" json:"fromStatus"`
	ToStatus   string    `gorm:"type:varchar(20)" json:"toStatus"`
	ActorID    uint      `gorm:"index" json:"actorId"`
	ActorName  string    `gorm:"type:varchar(100)" json:"actorName"`
	Note       string    `gorm:"type:varchar(1000)" json:"note"`
	CreatedAt  time.Time `json:"createdAt"`
}

func (HostInspectionIssueEvent) TableName() string { return "asset_host_inspection_issue_events" }

type HostInspectionIssueOccurrence struct {
	ID          uint      `gorm:"primaryKey" json:"id"`
	IssueID     uint      `gorm:"index" json:"issueId"`
	IssueKey    string    `gorm:"type:char(64);not null;uniqueIndex:idx_inspection_occurrence,priority:2;index" json:"-"`
	ReportID    uint      `gorm:"not null;uniqueIndex:idx_inspection_occurrence,priority:1;index" json:"reportId"`
	CheckKey    string    `gorm:"type:varchar(80)" json:"checkKey"`
	ResourceKey string    `gorm:"type:varchar(500)" json:"resourceKey"`
	Status      string    `gorm:"type:varchar(30)" json:"status"`
	Change      string    `gorm:"type:varchar(20)" json:"change"`
	Trustworthy bool      `json:"trustworthy"`
	Reason      string    `gorm:"type:varchar(1000)" json:"reason"`
	ObservedAt  time.Time `json:"observedAt"`
	CreatedAt   time.Time `json:"createdAt"`
}

func (HostInspectionIssueOccurrence) TableName() string {
	return "asset_host_inspection_issue_occurrences"
}

type HostInspectionIssueHostState struct {
	HostID         uint `gorm:"primaryKey"`
	LastReportID   uint
	LastObservedAt time.Time
	UpdatedAt      time.Time
}

func (HostInspectionIssueHostState) TableName() string {
	return "asset_host_inspection_issue_host_states"
}

type HostInspectionRetryLink struct {
	ID             uint      `gorm:"primaryKey" json:"id"`
	RequestKeyHash string    `gorm:"type:char(64);not null;uniqueIndex" json:"-"`
	IssueID        uint      `gorm:"index" json:"issueId"`
	SourceReportID uint      `gorm:"index" json:"sourceReportId"`
	SourceBatchID  uint      `gorm:"index" json:"sourceBatchId"`
	ReportID       uint      `gorm:"index" json:"reportId"`
	BatchID        uint      `gorm:"index" json:"batchId"`
	OperatorID     uint      `gorm:"index" json:"operatorId"`
	CreatedAt      time.Time `json:"createdAt"`
}

func (HostInspectionRetryLink) TableName() string { return "asset_host_inspection_retry_links" }

type HostInspectionIssueQuery struct {
	Page, PageSize    int
	HostID            uint
	Status, Severity  string
	Keyword, Assignee string
	OperatorID        uint
	AccessibleHostIDs []uint
}

type HostInspectionIssueAction struct {
	Action  string `json:"action"`
	Note    string `json:"note"`
	Version uint   `json:"version"`
}

type HostInspectionIssueDetail struct {
	Issue       *HostInspectionIssue             `json:"issue"`
	Events      []*HostInspectionIssueEvent      `json:"events"`
	Occurrences []*HostInspectionIssueOccurrence `json:"occurrences"`
}

type HostInspectionRetryRequest struct {
	IdempotencyKey string `json:"idempotencyKey"`
}

// Follow-up operations are a separate repository capability so report-only
// adapters do not accidentally gain write access to issue state.
type HostInspectionFollowupRepo interface {
	ListInspectionIssues(context.Context, HostInspectionIssueQuery) ([]*HostInspectionIssue, int64, error)
	GetInspectionIssue(context.Context, uint) (*HostInspectionIssue, error)
	GetInspectionIssueDetail(context.Context, uint) (*HostInspectionIssueDetail, error)
	ListInspectionIssueEvents(context.Context, uint, int, int) ([]*HostInspectionIssueEvent, int64, error)
	ApplyInspectionIssueAction(context.Context, uint, HostInspectionIssueAction, HostInspectionOperator) (*HostInspectionIssue, error)
	FindInspectionComparisonBaseline(context.Context, *HostInspectionReport) (*HostInspectionReport, error)
	GetInspectionIssuesByKeys(context.Context, []string) ([]*HostInspectionIssue, error)
	CreateInspectionRecheck(context.Context, uint, *HostInspectionReport, *HostInspectionRetryLink, HostInspectionOperator) (*HostInspectionReport, error)
	CreateInspectionBatchRetry(context.Context, *HostInspectionBatch, []*HostInspectionBatchItem, []*HostInspectionReport, *HostInspectionRetryLink) (*HostInspectionBatch, error)
}

type HostInspectionFollowupLinkRepo interface {
	GetInspectionFollowupLink(context.Context, uint, uint) (*HostInspectionRetryLink, error)
}

func (uc *HostInspectionUseCase) inspectionFollowupLink(ctx context.Context, reportID, batchID uint) (*HostInspectionRetryLink, error) {
	if repo, ok := uc.repo.(HostInspectionFollowupLinkRepo); ok {
		return repo.GetInspectionFollowupLink(ctx, reportID, batchID)
	}
	return nil, nil
}

func (uc *HostInspectionUseCase) followupRepo() (HostInspectionFollowupRepo, error) {
	repo, ok := uc.repo.(HostInspectionFollowupRepo)
	if !ok {
		return nil, fmt.Errorf("巡检问题服务不可用")
	}
	return repo, nil
}

func HostInspectionIssueIdentity(hostID uint, checkKey, resourceKey string) string {
	digest := sha256.Sum256([]byte(fmt.Sprintf("%d\x00%s\x00%s", hostID, checkKey, resourceKey)))
	return hex.EncodeToString(digest[:])
}

func HostInspectionCheckIsMerged(check HostInspectionCheckResult) bool {
	switch resources := check.Evidence["mergedInto"].(type) {
	case []string:
		return len(resources) > 0
	case []any:
		return len(resources) > 0
	default:
		return false
	}
}

func HostInspectionObservedAt(report *HostInspectionReport) time.Time {
	if report.StartedAt != nil {
		return *report.StartedAt
	}
	return report.CreatedAt
}

func NormalizeHostInspectionIssueQuery(query HostInspectionIssueQuery) (HostInspectionIssueQuery, error) {
	if query.Page < 1 {
		query.Page = 1
	}
	if query.PageSize < 1 {
		query.PageSize = 20
	}
	if query.PageSize > 100 {
		query.PageSize = 100
	}
	query.Keyword = strings.TrimSpace(query.Keyword)
	switch query.Status {
	case "", "open", "acknowledged", "ignored", "resolved":
	default:
		return query, fmt.Errorf("无效的问题状态")
	}
	switch query.Severity {
	case "", HostInspectionSeverityInfo, HostInspectionSeverityWarning, HostInspectionSeverityHigh, HostInspectionSeverityCritical:
	default:
		return query, fmt.Errorf("无效的问题严重度")
	}
	switch query.Assignee {
	case "", "mine", "unassigned":
	default:
		return query, fmt.Errorf("无效的认领筛选")
	}
	return query, nil
}

func ValidateHostInspectionIssueAction(req HostInspectionIssueAction) (HostInspectionIssueAction, error) {
	req.Note = strings.TrimSpace(req.Note)
	if req.Version == 0 {
		return req, fmt.Errorf("请提供当前问题版本")
	}
	if len([]rune(req.Note)) > 1000 {
		return req, fmt.Errorf("处理说明不能超过1000字")
	}
	switch req.Action {
	case "claim":
	case "comment", "ignore", "reopen":
		if req.Note == "" {
			return req, fmt.Errorf("请填写处理说明")
		}
	default:
		return req, fmt.Errorf("不支持的问题操作")
	}
	req.Note = sanitizeInspectionText(req.Note)
	return req, nil
}

func (uc *HostInspectionUseCase) ListIssues(ctx context.Context, query HostInspectionIssueQuery) ([]*HostInspectionIssue, int64, error) {
	query, err := NormalizeHostInspectionIssueQuery(query)
	if err != nil {
		return nil, 0, err
	}
	repo, err := uc.followupRepo()
	if err != nil {
		return nil, 0, err
	}
	return repo.ListInspectionIssues(ctx, query)
}

func (uc *HostInspectionUseCase) GetIssue(ctx context.Context, id uint) (*HostInspectionIssue, error) {
	repo, err := uc.followupRepo()
	if err != nil {
		return nil, err
	}
	return repo.GetInspectionIssue(ctx, id)
}

func (uc *HostInspectionUseCase) GetIssueDetail(ctx context.Context, id uint) (*HostInspectionIssueDetail, error) {
	repo, err := uc.followupRepo()
	if err != nil {
		return nil, err
	}
	return repo.GetInspectionIssueDetail(ctx, id)
}

func (uc *HostInspectionUseCase) ListIssueEvents(ctx context.Context, id uint, page, pageSize int) ([]*HostInspectionIssueEvent, int64, error) {
	query, _ := NormalizeHostInspectionIssueQuery(HostInspectionIssueQuery{Page: page, PageSize: pageSize})
	repo, err := uc.followupRepo()
	if err != nil {
		return nil, 0, err
	}
	return repo.ListInspectionIssueEvents(ctx, id, query.Page, query.PageSize)
}

func (uc *HostInspectionUseCase) ApplyIssueAction(ctx context.Context, id uint, req HostInspectionIssueAction, operator HostInspectionOperator) (*HostInspectionIssue, error) {
	if operator.ID == 0 {
		return nil, fmt.Errorf("权限不足")
	}
	req, err := ValidateHostInspectionIssueAction(req)
	if err != nil {
		return nil, err
	}
	repo, err := uc.followupRepo()
	if err != nil {
		return nil, err
	}
	return repo.ApplyInspectionIssueAction(ctx, id, req, operator)
}
