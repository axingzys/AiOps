package asset

import (
	"context"
	"errors"
	"fmt"
	"sort"
	"strings"
	"time"

	"github.com/ydcloud-dy/opshub/internal/biz/asset"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

func (r *hostInspectionRepo) ListInspectionIssues(ctx context.Context, q asset.HostInspectionIssueQuery) ([]*asset.HostInspectionIssue, int64, error) {
	items := make([]*asset.HostInspectionIssue, 0)
	db := r.db.WithContext(ctx).Model(&asset.HostInspectionIssue{})
	// An explicit host scope is mandatory for this new cross-report resource.
	if len(q.AccessibleHostIDs) == 0 {
		return items, 0, nil
	}
	db = db.Where("host_id IN ?", q.AccessibleHostIDs)
	if q.HostID > 0 {
		db = db.Where("host_id = ?", q.HostID)
	}
	if q.Status != "" {
		db = db.Where("status = ?", q.Status)
	}
	if q.Severity != "" {
		db = db.Where("severity = ?", q.Severity)
	}
	if q.Assignee == "mine" {
		db = db.Where("assignee_id = ?", q.OperatorID)
	}
	if q.Assignee == "unassigned" {
		db = db.Where("assignee_id = 0")
	}
	if q.Keyword != "" {
		like := "%" + q.Keyword + "%"
		db = db.Where("(title LIKE ? OR host_name LIKE ? OR host_ip LIKE ? OR resource_key LIKE ?)", like, like, like, like)
	}
	var total int64
	if err := db.Count(&total).Error; err != nil {
		return nil, 0, err
	}
	err := db.Order("last_seen_at DESC, id DESC").Offset((q.Page - 1) * q.PageSize).Limit(q.PageSize).Find(&items).Error
	return items, total, err
}

func (r *hostInspectionRepo) GetInspectionIssue(ctx context.Context, id uint) (*asset.HostInspectionIssue, error) {
	var issue asset.HostInspectionIssue
	if err := r.db.WithContext(ctx).First(&issue, id).Error; err != nil {
		return nil, err
	}
	return &issue, nil
}

func (r *hostInspectionRepo) GetInspectionIssueDetail(ctx context.Context, id uint) (*asset.HostInspectionIssueDetail, error) {
	issue, err := r.GetInspectionIssue(ctx, id)
	if err != nil {
		return nil, err
	}
	events, _, err := r.ListInspectionIssueEvents(ctx, id, 1, 100)
	if err != nil {
		return nil, err
	}
	occurrences := make([]*asset.HostInspectionIssueOccurrence, 0)
	if err := r.db.WithContext(ctx).Where("issue_key = ?", issue.IssueKey).Order("observed_at DESC, report_id DESC").Limit(100).Find(&occurrences).Error; err != nil {
		return nil, err
	}
	return &asset.HostInspectionIssueDetail{Issue: issue, Events: events, Occurrences: occurrences}, nil
}

func (r *hostInspectionRepo) ListInspectionIssueEvents(ctx context.Context, id uint, page, pageSize int) ([]*asset.HostInspectionIssueEvent, int64, error) {
	items := make([]*asset.HostInspectionIssueEvent, 0)
	db := r.db.WithContext(ctx).Model(&asset.HostInspectionIssueEvent{}).Where("issue_id = ?", id)
	var total int64
	if err := db.Count(&total).Error; err != nil {
		return nil, 0, err
	}
	err := db.Order("id DESC").Offset((page - 1) * pageSize).Limit(pageSize).Find(&items).Error
	return items, total, err
}

func (r *hostInspectionRepo) ApplyInspectionIssueAction(ctx context.Context, id uint, req asset.HostInspectionIssueAction, operator asset.HostInspectionOperator) (*asset.HostInspectionIssue, error) {
	var issue asset.HostInspectionIssue
	err := r.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		if err := tx.Clauses(clause.Locking{Strength: "UPDATE"}).First(&issue, id).Error; err != nil {
			return err
		}
		if issue.Version != req.Version {
			return asset.ErrHostInspectionIssueConflict
		}
		oldStatus := issue.Status
		switch req.Action {
		case "claim":
			if issue.Status != "open" && issue.Status != "acknowledged" {
				return fmt.Errorf("请先重新打开该问题再认领")
			}
			if issue.AssigneeID != 0 && issue.AssigneeID != operator.ID {
				return fmt.Errorf("问题已被其他用户认领")
			}
			issue.Status, issue.AssigneeID, issue.AssigneeName = "acknowledged", operator.ID, operator.Username
		case "ignore":
			if issue.Status == "resolved" {
				return fmt.Errorf("已恢复的问题无需忽略")
			}
			issue.Status, issue.IgnoreReason = "ignored", req.Note
		case "reopen":
			if issue.Status != "resolved" && issue.Status != "ignored" {
				return fmt.Errorf("只有已恢复或已忽略的问题可以重新打开")
			}
			issue.Status, issue.IgnoreReason, issue.ResolvedAt = "open", "", nil
		case "comment":
		default:
			return fmt.Errorf("不支持的问题操作")
		}
		issue.Version++
		if err := tx.Save(&issue).Error; err != nil {
			return err
		}
		return tx.Create(&asset.HostInspectionIssueEvent{IssueID: id, Action: req.Action, FromStatus: oldStatus, ToStatus: issue.Status, ActorID: operator.ID, ActorName: operator.Username, Note: req.Note}).Error
	})
	return &issue, err
}

func (r *hostInspectionRepo) FindInspectionComparisonBaseline(ctx context.Context, report *asset.HostInspectionReport) (*asset.HostInspectionReport, error) {
	var previous asset.HostInspectionReport
	observed := asset.HostInspectionObservedAt(report)
	err := r.db.WithContext(ctx).Where("host_id = ? AND id <> ?", report.HostID, report.ID).
		Where("status IN ? AND generated_at IS NOT NULL", []string{asset.HostInspectionStatusSuccess, asset.HostInspectionStatusPartialFailed}).
		Where("COALESCE(started_at, created_at) < ? OR (COALESCE(started_at, created_at) = ? AND id < ?)", observed, observed, report.ID).
		Order("COALESCE(started_at, created_at) DESC, id DESC").First(&previous).Error
	if err != nil {
		return nil, err
	}
	return &previous, nil
}

func (r *hostInspectionRepo) GetInspectionIssuesByKeys(ctx context.Context, keys []string) ([]*asset.HostInspectionIssue, error) {
	items := make([]*asset.HostInspectionIssue, 0)
	if len(keys) == 0 {
		return items, nil
	}
	err := r.db.WithContext(ctx).Where("issue_key IN ?", keys).Find(&items).Error
	return items, err
}

// reconcileInspectionIssues runs inside FinalizeReport's transaction. The host
// cursor orders concurrent reports by observation start and report ID, so a
// slower, older run records history without undoing a newer lifecycle decision.
func reconcileInspectionIssues(tx *gorm.DB, report *asset.HostInspectionReport) error {
	checks := asset.DecodeHostInspectionChecks(report)
	if len(checks) == 0 || report.GeneratedAt == nil {
		return nil
	}
	if report.Status != asset.HostInspectionStatusSuccess && report.Status != asset.HostInspectionStatusPartialFailed {
		return nil
	}
	observed := asset.HostInspectionObservedAt(report)
	state := asset.HostInspectionIssueHostState{HostID: report.HostID, LastObservedAt: observed}
	if err := tx.Clauses(clause.OnConflict{DoNothing: true}).Create(&state).Error; err != nil {
		return err
	}
	if err := tx.Clauses(clause.Locking{Strength: "UPDATE"}).First(&state, "host_id = ?", report.HostID).Error; err != nil {
		return err
	}
	stale := observed.Before(state.LastObservedAt) || (observed.Equal(state.LastObservedAt) && report.ID <= state.LastReportID)
	var issues []*asset.HostInspectionIssue
	if err := tx.Clauses(clause.Locking{Strength: "UPDATE"}).Where("host_id = ?", report.HostID).Order("id ASC").Find(&issues).Error; err != nil {
		return err
	}
	byKey := make(map[string]*asset.HostInspectionIssue, len(issues))
	for _, issue := range issues {
		byKey[issue.IssueKey] = issue
	}
	checkByKey := make(map[string]asset.HostInspectionCheckResult, len(checks))
	for _, check := range checks {
		if strings.TrimSpace(check.CheckKey) == "" {
			continue
		}
		key := asset.HostInspectionIssueIdentity(report.HostID, check.CheckKey, check.ResourceKey)
		checkByKey[key] = check
	}
	// A complete, fresh collection can explicitly prove absence for a bounded
	// inventory (firing alerts or listening ports). Top-process samples and
	// arbitrary missing checks never provide such proof.
	completeSources := make(map[string]asset.HostInspectionCheckResult)
	for _, check := range checks {
		if check.Status == "passed" && check.Trustworthy && (check.CheckKey == "alert_source" || check.CheckKey == "network_source") {
			completeSources[check.CheckKey] = check
		}
	}
	addedEvidence := false
	if !stale {
		for key, issue := range byKey {
			if _, present := checkByKey[key]; present || issue.TemplateSnapshotHash == "" || issue.TemplateSnapshotHash != report.TemplateSnapshotHash || issue.RuleVersion == "" || issue.RuleVersion != report.RuleVersion {
				continue
			}
			sourceKey, reason := "", ""
			switch issue.CheckKey {
			case "active_alert":
				sourceKey, reason = "alert_source", "完整当前告警查询成功，该指标已不存在 firing 告警"
			case "sensitive_port_exposed":
				sourceKey, reason = "network_source", "新鲜完整监听端口采集成功，该协议端口已不再监听"
			}
			source, complete := completeSources[sourceKey]
			if !complete {
				continue
			}
			check := asset.HostInspectionCheckResult{CheckKey: issue.CheckKey, ResourceKey: issue.ResourceKey, Category: issue.Category, Title: issue.Title, Status: "passed", Trustworthy: true, Source: source.Source, CollectedAt: source.CollectedAt, Reason: reason, Evidence: map[string]any{"completeSourceCheck": sourceKey, "absentFromCompleteCollection": true}}
			checkByKey[key] = check
			checks = append(checks, check)
			addedEvidence = true
		}
	}
	if addedEvidence {
		if err := asset.ApplyHostInspectionCheckResults(report, checks); err != nil {
			return err
		}
		if err := tx.Model(report).Updates(map[string]any{"check_results_json": report.CheckResultsJSON, "coverage_json": report.CoverageJSON, "data_freshness_json": report.DataFreshnessJSON, "data_source_status": report.DataSourceStatus, "summary": report.Summary}).Error; err != nil {
			return err
		}
	}
	keys := make([]string, 0, len(checkByKey)+len(byKey))
	for key := range checkByKey {
		keys = append(keys, key)
	}
	for key, issue := range byKey {
		if _, ok := checkByKey[key]; !ok {
			checkByKey[key] = asset.HostInspectionCheckResult{CheckKey: issue.CheckKey, ResourceKey: issue.ResourceKey, Status: "skipped", Reason: "本次未覆盖该检查或资源，无法确认恢复"}
			keys = append(keys, key)
		}
	}
	sort.Strings(keys)
	for _, key := range keys {
		check := checkByKey[key]
		issue := byKey[key]
		if issue == nil && asset.HostInspectionCheckIsMerged(check) {
			continue
		}
		if issue == nil && check.Status != "failed" {
			continue
		}
		occurrence := &asset.HostInspectionIssueOccurrence{IssueKey: key, ReportID: report.ID, CheckKey: check.CheckKey, ResourceKey: check.ResourceKey, Status: check.Status, Trustworthy: check.Trustworthy, Reason: check.Reason, ObservedAt: observed, Change: "unknown"}
		if issue != nil {
			occurrence.IssueID = issue.ID
		}
		if stale {
			occurrence.Reason = "较早执行的巡检晚于新巡检完成，仅记录历史，不更改当前问题状态"
		} else if asset.HostInspectionCheckIsMerged(check) {
			occurrence.Reason = "本次汇总风险已合并到具体资源，保留历史问题，不能直接判定持续或恢复"
		} else if check.Trustworthy && check.Status == "failed" {
			created := issue == nil
			if created {
				issue = &asset.HostInspectionIssue{IssueKey: key, HostID: report.HostID, CheckKey: check.CheckKey, ResourceKey: check.ResourceKey, FirstReportID: report.ID, FirstSeenAt: observed, Status: "open", Version: 0}
			}
			oldStatus := issue.Status
			occurrence.Change = "persistent"
			if created {
				occurrence.Change = "new"
			} else if issue.TemplateSnapshotHash == "" || issue.TemplateSnapshotHash != report.TemplateSnapshotHash || issue.RuleVersion == "" || issue.RuleVersion != report.RuleVersion {
				occurrence.Change = "unknown"
				occurrence.Reason = "巡检模板或规则口径已变化，不能直接比较"
			}
			if issue.Status == "resolved" {
				issue.Status, issue.ResolvedAt = "open", nil
			}
			issue.HostName, issue.HostIP = report.HostNameSnapshot, report.HostIPSnapshot
			issue.Title, issue.Category, issue.Severity = check.Title, check.Category, check.Severity
			issue.LastSeenAt, issue.LastReportID, issue.LastEvaluatedReportID = observed, report.ID, report.ID
			issue.TemplateSnapshotHash = report.TemplateSnapshotHash
			issue.RuleVersion = report.RuleVersion
			issue.Version++
			if err := tx.Save(issue).Error; err != nil {
				return err
			}
			occurrence.IssueID = issue.ID
			if created || oldStatus != issue.Status {
				action := "detected"
				if !created {
					action = "reopened"
				}
				if err := tx.Create(&asset.HostInspectionIssueEvent{IssueID: issue.ID, ReportID: report.ID, Action: action, FromStatus: oldStatus, ToStatus: issue.Status, Note: "巡检发现明确异常"}).Error; err != nil {
					return err
				}
			}
		} else if issue != nil {
			oldStatus := issue.Status
			if check.Status == "passed" && check.Trustworthy && issue.TemplateSnapshotHash != "" && issue.TemplateSnapshotHash == report.TemplateSnapshotHash && issue.RuleVersion != "" && issue.RuleVersion == report.RuleVersion {
				occurrence.Change = "resolved"
				if issue.Status != "resolved" {
					issue.Status = "resolved"
					issue.ResolvedAt = &observed
				}
			} else if issue.TemplateSnapshotHash != report.TemplateSnapshotHash || issue.RuleVersion != report.RuleVersion {
				occurrence.Reason = "巡检模板或规则口径已变化，不能判定问题恢复"
			} else if occurrence.Reason == "" {
				occurrence.Reason = "缺少同口径可信通过结果，问题保持原状态"
			}
			issue.LastEvaluatedReportID = report.ID
			issue.Version++
			if err := tx.Save(issue).Error; err != nil {
				return err
			}
			if oldStatus != issue.Status {
				if err := tx.Create(&asset.HostInspectionIssueEvent{IssueID: issue.ID, ReportID: report.ID, Action: "resolved", FromStatus: oldStatus, ToStatus: issue.Status, Note: "相同模板与资源的检查明确通过，自动恢复"}).Error; err != nil {
					return err
				}
			}
		}
		if err := tx.Create(occurrence).Error; err != nil {
			return err
		}
	}
	if !stale {
		state.LastReportID, state.LastObservedAt, state.UpdatedAt = report.ID, observed, time.Now()
		return tx.Save(&state).Error
	}
	return nil
}

func inspectionRetryExisting(tx *gorm.DB, link *asset.HostInspectionRetryLink) (*asset.HostInspectionRetryLink, error) {
	var existing asset.HostInspectionRetryLink
	err := tx.Where("request_key_hash = ?", link.RequestKeyHash).First(&existing).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	if existing.OperatorID != link.OperatorID || existing.IssueID != link.IssueID || existing.SourceBatchID != link.SourceBatchID {
		return nil, fmt.Errorf("幂等键已用于其他巡检操作")
	}
	return &existing, nil
}
