package service

import (
	"archive/tar"
	"compress/gzip"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/robfig/cron/v3"
	assetbiz "github.com/ydcloud-dy/opshub/internal/biz/asset"
	rbacbiz "github.com/ydcloud-dy/opshub/internal/biz/rbac"
	"github.com/ydcloud-dy/opshub/internal/conf"
	assetdata "github.com/ydcloud-dy/opshub/internal/data/asset"
	rbacdata "github.com/ydcloud-dy/opshub/internal/data/rbac"
	"github.com/ydcloud-dy/opshub/plugins/monitor/model"
	"gorm.io/gorm"
)

const (
	fileBackupDefaultAnchorTime       = "02:00"
	fileBackupDefaultDestinationPath  = "./data/file-backups"
	fileBackupMaxManifestEntries      = 500
	fileBackupOverdueFallbackInterval = 24 * time.Hour
)

type FileBackupService struct {
	db              *gorm.DB
	dispatcher      *AlertDispatcher
	hostRepo        assetbiz.HostRepo
	credentialRepo  assetbiz.CredentialRepo
	runningMu       sync.Mutex
	runningPolicies map[uint]bool
}

type FileBackupPolicyListResult struct {
	List     []model.FileBackupPolicy `json:"list"`
	Total    int64                    `json:"total"`
	Page     int                      `json:"page"`
	PageSize int                      `json:"pageSize"`
}

type FileBackupRunListResult struct {
	List     []model.FileBackupRun `json:"list"`
	Total    int64                 `json:"total"`
	Page     int                   `json:"page"`
	PageSize int                   `json:"pageSize"`
}

type FileBackupAlertStateListResult struct {
	List     []model.FileBackupAlertState `json:"list"`
	Total    int64                        `json:"total"`
	Page     int                          `json:"page"`
	PageSize int                          `json:"pageSize"`
}

type FileBackupSummary struct {
	TotalPolicies      int64      `json:"totalPolicies"`
	EnabledPolicies    int64      `json:"enabledPolicies"`
	FiringAlerts       int64      `json:"firingAlerts"`
	SuccessfulRuns     int64      `json:"successfulRuns"`
	FailedRuns         int64      `json:"failedRuns"`
	LastSuccessAt      *time.Time `json:"lastSuccessAt"`
	TotalArtifactBytes int64      `json:"totalArtifactBytes"`
}

type FileBackupProbeResult struct {
	OK            bool                         `json:"ok"`
	Message       string                       `json:"message"`
	FileCount     int                          `json:"fileCount"`
	TotalBytes    int64                        `json:"totalBytes"`
	Paths         []string                     `json:"paths"`
	ScanStatus    string                       `json:"scanStatus"`
	BackupStatus  string                       `json:"backupStatus"`
	ReasonCode    string                       `json:"reasonCode"`
	RemoteHost    string                       `json:"remoteHost"`
	DurationMs    int64                        `json:"durationMs"`
	LatestModTime *time.Time                   `json:"latestModTime"`
	Truncated     bool                         `json:"truncated"`
	PathResults   []FileBackupRemotePathResult `json:"pathResults,omitempty"`
}

type fileBackupScanFile struct {
	Path    string    `json:"path"`
	RelPath string    `json:"relPath"`
	Size    int64     `json:"size"`
	ModTime time.Time `json:"modTime"`
	SHA256  string    `json:"sha256,omitempty"`
}

type fileBackupScanResult struct {
	Roots      []string             `json:"roots"`
	Files      []fileBackupScanFile `json:"files"`
	FileCount  int                  `json:"fileCount"`
	TotalBytes int64                `json:"totalBytes"`
}

type fileBackupArchiveResult struct {
	ArtifactPath  string                 `json:"artifactPath"`
	ArtifactName  string                 `json:"artifactName"`
	FileCount     int                    `json:"fileCount"`
	TotalBytes    int64                  `json:"totalBytes"`
	Checksum      string                 `json:"checksum"`
	ScanStatus    string                 `json:"scanStatus"`
	BackupStatus  string                 `json:"backupStatus"`
	ReasonCode    string                 `json:"reasonCode"`
	LatestModTime *time.Time             `json:"latestModTime"`
	Fingerprint   string                 `json:"fingerprint"`
	VerifyStatus  string                 `json:"verifyStatus"`
	VerifyMessage string                 `json:"verifyMessage"`
	CleanupCount  int                    `json:"cleanupCount"`
	CleanupBytes  int64                  `json:"cleanupBytes"`
	Manifest      map[string]interface{} `json:"manifest"`
}

func NewFileBackupService(db *gorm.DB) *FileBackupService {
	return &FileBackupService{
		db:             db,
		dispatcher:     NewAlertDispatcher(db),
		hostRepo:       assetdata.NewHostRepo(db),
		credentialRepo: assetdata.NewCredentialRepo(db),
	}
}

var (
	ErrFileBackupPolicyChanged = errors.New("备份策略已变更，请刷新后重试")
	ErrFileBackupPolicyRunning = errors.New("文件备份策略正在执行中，请勿重复启动")
)

func (s *FileBackupService) tryClaimPolicy(policyID uint) bool {
	if policyID == 0 {
		return true
	}
	s.runningMu.Lock()
	defer s.runningMu.Unlock()
	if s.runningPolicies == nil {
		s.runningPolicies = make(map[uint]bool)
	}
	if s.runningPolicies[policyID] {
		return false
	}
	s.runningPolicies[policyID] = true
	return true
}

func (s *FileBackupService) releasePolicy(policyID uint) {
	if policyID == 0 {
		return
	}
	s.runningMu.Lock()
	defer s.runningMu.Unlock()
	delete(s.runningPolicies, policyID)
}

// RecoverStaleRuns marks orphaned running backup records left behind by a previous process exit as failed.
func (s *FileBackupService) RecoverStaleRuns(ctx context.Context) error {
	if s == nil || s.db == nil {
		return nil
	}
	now := time.Now()
	const interruptMsg = "服务重启导致备份任务中断"
	if err := s.db.WithContext(ctx).
		Model(&model.FileBackupRun{}).
		Where("status = ?", model.FileBackupRunStatusRunning).
		Updates(map[string]any{
			"status":        model.FileBackupRunStatusFailed,
			"verify_status": model.FileBackupVerifySkipped,
			"error_message": interruptMsg,
			"finished_at":   &now,
		}).Error; err != nil {
		return err
	}
	return s.db.WithContext(ctx).
		Model(&model.FileBackupPolicy{}).
		Where("last_status = ?", model.FileBackupRunStatusRunning).
		Updates(map[string]any{
			"last_status":  model.FileBackupRunStatusFailed,
			"last_message": interruptMsg,
		}).Error
}

type FileBackupReadScope struct {
	Admin   bool
	HostIDs []uint
}

func (scope FileBackupReadScope) policies(query *gorm.DB) *gorm.DB {
	if scope.Admin {
		return query
	}
	if len(scope.HostIDs) == 0 {
		return query.Where("1 = 0")
	}
	// Legacy rows can have empty or malformed text in source_config_json.
	const hostID = "JSON_EXTRACT(CASE WHEN JSON_VALID(source_config_json) THEN source_config_json ELSE '{}' END, '$.assetHostId')"
	return query.Where("source_type = ?", model.FileBackupSourceSSHHost).
		Where("JSON_TYPE("+hostID+") = 'INTEGER' AND CAST("+hostID+" AS UNSIGNED) IN ?", scope.HostIDs)
}

func (scope FileBackupReadScope) history(query, policies *gorm.DB) *gorm.DB {
	if scope.Admin {
		return query
	}
	return query.Where("policy_id IN (?)", scope.policies(policies).Select("id"))
}

// Historical evidence can still refer to a previous source after a policy is
// edited. Keep paths and diagnostic bodies out of delegated history.
func (scope FileBackupReadScope) RedactPolicy(policy *model.FileBackupPolicy) {
	if !scope.Admin {
		policy.DestinationPath = ""
		policy.LastMessage = ""
		policy.LastSeenFingerprint = ""
	}
}

func (scope FileBackupReadScope) filterRun(run *model.FileBackupRun) {
	if !scope.Admin {
		run.SourceSnapshot = nil
		run.ArtifactURI = ""
		run.ArtifactName = ""
		run.VerifyMessage = ""
		run.ErrorMessage = ""
		run.Manifest = nil
	}
}

func (s *FileBackupService) ListPolicies(ctx context.Context, keyword, status, mode, sourceType string, page, pageSize int, scope FileBackupReadScope) (*FileBackupPolicyListResult, error) {
	page, pageSize = normalizePage(page, pageSize)
	query := scope.policies(s.db.WithContext(ctx).Model(&model.FileBackupPolicy{}))
	if keyword = strings.TrimSpace(keyword); keyword != "" {
		like := "%" + keyword + "%"
		if scope.Admin {
			query = query.Where("(name LIKE ? OR destination_path LIKE ?)", like, like)
		} else {
			query = query.Where("name LIKE ?", like)
		}
	}
	if status = strings.TrimSpace(status); status != "" {
		query = query.Where("last_status = ?", status)
	}
	if mode = strings.TrimSpace(mode); mode != "" {
		query = query.Where("mode = ?", mode)
	}
	if sourceType = strings.TrimSpace(sourceType); sourceType != "" {
		query = query.Where("source_type = ?", sourceType)
	}

	var total int64
	if err := query.Count(&total).Error; err != nil {
		return nil, err
	}

	var policies []model.FileBackupPolicy
	if err := query.Order("updated_at DESC").Offset((page - 1) * pageSize).Limit(pageSize).Find(&policies).Error; err != nil {
		return nil, err
	}
	for i := range policies {
		decodeFileBackupPolicyRuntimeFields(&policies[i])
		applyFileBackupPolicyResponseDefaults(&policies[i])
		scope.RedactPolicy(&policies[i])
	}
	return &FileBackupPolicyListResult{List: policies, Total: total, Page: page, PageSize: pageSize}, nil
}

func (s *FileBackupService) GetPolicy(ctx context.Context, id uint) (*model.FileBackupPolicy, error) {
	var policy model.FileBackupPolicy
	if err := s.db.WithContext(ctx).First(&policy, id).Error; err != nil {
		return nil, err
	}
	decodeFileBackupPolicyRuntimeFields(&policy)
	applyFileBackupPolicyResponseDefaults(&policy)
	return &policy, nil
}

func (s *FileBackupService) CreatePolicy(ctx context.Context, policy *model.FileBackupPolicy) error {
	if policy == nil {
		return errors.New("备份策略不能为空")
	}
	normalizeFileBackupPolicyForSave(policy)
	if policy.SourceType == model.FileBackupSourceSSHHost {
		if _, err := s.resolveSSHConnectionMetadata(ctx, policy); err != nil {
			return err
		}
	}
	if err := s.refreshPolicyNextRun(policy, time.Now()); err != nil {
		return err
	}
	encodeFileBackupPolicyRuntimeFields(policy)
	if err := s.db.WithContext(ctx).Create(policy).Error; err != nil {
		return err
	}
	decodeFileBackupPolicyRuntimeFields(policy)
	applyFileBackupPolicyResponseDefaults(policy)
	return nil
}

func (s *FileBackupService) UpdatePolicy(ctx context.Context, policy, req *model.FileBackupPolicy) (*model.FileBackupPolicy, error) {
	if policy == nil || req == nil {
		return nil, errors.New("备份策略不能为空")
	}
	version := policy.UpdatedAt

	policy.Name = req.Name
	if req.CreatedBy > 0 {
		policy.CreatedBy = req.CreatedBy
	}
	policy.Enabled = req.Enabled
	policy.Mode = req.Mode
	policy.SourceType = req.SourceType
	policy.SourcePaths = req.SourcePaths
	policy.IncludeGlobs = req.IncludeGlobs
	policy.ExcludeGlobs = req.ExcludeGlobs
	policy.SourceConfig = req.SourceConfig
	policy.RuleConfig = req.RuleConfig
	policy.ScheduleType = req.ScheduleType
	policy.Schedule = req.Schedule
	policy.IntervalDays = req.IntervalDays
	policy.AnchorTime = req.AnchorTime
	policy.GraceMinutes = req.GraceMinutes
	policy.StabilitySeconds = req.StabilitySeconds
	policy.DestinationType = req.DestinationType
	policy.DestinationPath = req.DestinationPath
	policy.RetentionDays = req.RetentionDays
	policy.MinFileCount = req.MinFileCount
	policy.MinTotalBytes = req.MinTotalBytes
	policy.ChecksumMode = req.ChecksumMode
	policy.ChannelIDs = req.ChannelIDs

	normalizeFileBackupPolicyForSave(policy)
	if policy.SourceType == model.FileBackupSourceSSHHost {
		if _, err := s.resolveSSHConnectionMetadata(ctx, policy); err != nil {
			return nil, err
		}
	}
	if err := s.refreshPolicyNextRun(policy, time.Now()); err != nil {
		return nil, err
	}
	encodeFileBackupPolicyRuntimeFields(policy)
	policy.UpdatedAt = time.Now()
	result := s.db.WithContext(ctx).Model(policy).Where("updated_at = ?", version).Select("*").Omit("ID").Updates(policy)
	if result.Error != nil {
		return nil, result.Error
	}
	if result.RowsAffected == 0 {
		return nil, ErrFileBackupPolicyChanged
	}
	decodeFileBackupPolicyRuntimeFields(policy)
	applyFileBackupPolicyResponseDefaults(policy)
	return policy, nil
}

func (s *FileBackupService) DeletePolicy(ctx context.Context, policy *model.FileBackupPolicy) error {
	return s.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		result := tx.Where("updated_at = ?", policy.UpdatedAt).Delete(&model.FileBackupPolicy{}, policy.ID)
		if result.Error != nil {
			return result.Error
		}
		if result.RowsAffected == 0 {
			return ErrFileBackupPolicyChanged
		}
		if err := tx.Where("policy_id = ?", policy.ID).Delete(&model.FileBackupRun{}).Error; err != nil {
			return err
		}
		return tx.Where("policy_id = ?", policy.ID).Delete(&model.FileBackupAlertState{}).Error
	})
}

func (s *FileBackupService) RunPolicy(ctx context.Context, id uint, triggerType string) (*model.FileBackupRun, error) {
	policy, err := s.GetPolicy(ctx, id)
	if err != nil {
		return nil, err
	}
	return s.RunPolicySnapshot(ctx, policy, triggerType)
}

// RunPolicySnapshot uses the same source and configuration that the caller authorized.
func (s *FileBackupService) RunPolicySnapshot(ctx context.Context, policy *model.FileBackupPolicy, triggerType string) (*model.FileBackupRun, error) {
	if policy == nil {
		return nil, errors.New("备份策略不能为空")
	}
	if !s.tryClaimPolicy(policy.ID) {
		return nil, ErrFileBackupPolicyRunning
	}
	defer s.releasePolicy(policy.ID)

	if policy.ID > 0 && s.hasRunningPolicy(ctx, policy.ID) {
		return nil, ErrFileBackupPolicyRunning
	}

	version := policy.UpdatedAt
	if triggerType = strings.TrimSpace(triggerType); triggerType == "" {
		triggerType = model.FileBackupTriggerManual
	}
	startedAt := time.Now()
	run := &model.FileBackupRun{
		PolicyID:     policy.ID,
		PolicyName:   policy.Name,
		TriggerType:  triggerType,
		Status:       model.FileBackupRunStatusRunning,
		VerifyStatus: model.FileBackupVerifyPending,
		StartedAt:    startedAt,
	}
	if err := s.db.WithContext(ctx).Create(run).Error; err != nil {
		return nil, err
	}

	var execErr error
	var archiveResult *fileBackupArchiveResult
	func() {
		defer func() {
			if recovered := recover(); recovered != nil {
				execErr = fmt.Errorf("执行备份异常中断: %v", recovered)
			}
		}()
		switch {
		case policy.SourceType == model.FileBackupSourceSSHHost:
			archiveResult, execErr = s.executeSSHMonitorBackup(ctx, policy, startedAt)
		case policy.Mode == model.FileBackupModeMonitorOnly:
			archiveResult, execErr = s.executeMonitorOnlyBackup(ctx, policy, startedAt)
		default:
			archiveResult, execErr = s.executeManagedBackup(ctx, policy, startedAt)
		}
	}()

	saveCtx, saveCancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer saveCancel()

	finishedAt := time.Now()
	run.FinishedAt = &finishedAt
	run.DurationMs = finishedAt.Sub(startedAt).Milliseconds()
	if archiveResult != nil {
		run.ArtifactURI = archiveResult.ArtifactPath
		run.ArtifactName = archiveResult.ArtifactName
		run.FileCount = archiveResult.FileCount
		run.TotalBytes = archiveResult.TotalBytes
		run.ChecksumSHA256 = archiveResult.Checksum
		run.ScanStatus = archiveResult.ScanStatus
		run.BackupStatus = archiveResult.BackupStatus
		run.ReasonCode = archiveResult.ReasonCode
		run.LatestModTime = archiveResult.LatestModTime
		run.VerifyStatus = archiveResult.VerifyStatus
		run.VerifyMessage = archiveResult.VerifyMessage
		run.CleanupCount = archiveResult.CleanupCount
		run.CleanupBytes = archiveResult.CleanupBytes
		run.Manifest = archiveResult.Manifest
		run.ManifestJSON = mustMarshalJSON(archiveResult.Manifest)
	}
	run.SourceSnapshot = effectiveFileBackupSourcePaths(policy)
	run.SourceSnapshotJSON = mustMarshalJSON(run.SourceSnapshot)

	if execErr != nil {
		run.Status = model.FileBackupRunStatusFailed
		run.ErrorMessage = execErr.Error()
	} else {
		run.Status = model.FileBackupRunStatusSuccess
	}

	updateErr := s.db.WithContext(saveCtx).Save(run).Error
	if updateErr != nil && execErr == nil {
		execErr = updateErr
	}

	policy.LastRunAt = &finishedAt
	policy.LastScanAt = &finishedAt
	policy.LastStatus = run.Status
	if run.Status == model.FileBackupRunStatusSuccess {
		policy.LastSuccessAt = &finishedAt
		if archiveResult != nil {
			if strings.TrimSpace(archiveResult.Fingerprint) != "" {
				policy.LastSeenFingerprint = archiveResult.Fingerprint
			}
			if archiveResult.LatestModTime != nil {
				policy.LastSeenLatestModTime = archiveResult.LatestModTime
			}
		}
		policy.LastMessage = fmt.Sprintf("备份检查成功，文件数 %d，总大小 %s", run.FileCount, formatFileBackupBytes(run.TotalBytes))
	} else {
		policy.LastMessage = run.ErrorMessage
	}
	_ = s.refreshPolicyNextRun(policy, finishedAt)
	update := s.db.WithContext(saveCtx).Model(policy).Where("updated_at = ?", version).Updates(map[string]any{
		"last_run_at":               policy.LastRunAt,
		"last_scan_at":              policy.LastScanAt,
		"last_status":               policy.LastStatus,
		"last_success_at":           policy.LastSuccessAt,
		"last_seen_fingerprint":     policy.LastSeenFingerprint,
		"last_seen_latest_mod_time": policy.LastSeenLatestModTime,
		"last_message":              policy.LastMessage,
		"next_run_at":               policy.NextRunAt,
	})
	if update.Error != nil {
		return run, update.Error
	}
	if update.RowsAffected == 0 {
		return run, ErrFileBackupPolicyChanged
	}

	if run.Status == model.FileBackupRunStatusSuccess {
		s.resolvePolicyAlerts(saveCtx, policy)
	} else {
		issue := classifyFileBackupRunIssue(run.ErrorMessage, archiveResult)
		s.firePolicyAlert(saveCtx, policy, issue, run.ErrorMessage, "critical", map[string]interface{}{
			"runId":        run.ID,
			"triggerType":  triggerType,
			"scanStatus":   run.ScanStatus,
			"backupStatus": run.BackupStatus,
			"reasonCode":   run.ReasonCode,
		})
	}

	decodeFileBackupRunRuntimeFields(run)
	if execErr != nil {
		return run, execErr
	}
	return run, updateErr
}

func (s *FileBackupService) authorizeScheduledPolicy(ctx context.Context, policy *model.FileBackupPolicy) error {
	if policy == nil || policy.CreatedBy == 0 || s.db == nil {
		return nil
	}
	active, err := rbacdata.IsActiveUser(ctx, s.db, policy.CreatedBy)
	if err != nil || !active {
		return errors.New("定时备份已中止：创建人账号已停用或删除")
	}
	if strings.TrimSpace(policy.SourceType) == model.FileBackupSourceSSHHost {
		if policy.SourceConfig.AssetHostID == 0 {
			return errors.New("定时备份已中止：未绑定资产主机")
		}
		canBind, bindErr := rbacdata.NewMenuPermissionChecker(s.db)(ctx, policy.CreatedBy, "credential:bind")
		if bindErr != nil || !canBind {
			return errors.New("定时备份已中止：创建人已失去凭据绑定权限")
		}
		canFile, hostErr := rbacdata.NewAssetPermissionRepo(s.db).CheckHostOperationPermission(ctx, policy.CreatedBy, policy.SourceConfig.AssetHostID, rbacbiz.PermissionFile)
		if hostErr != nil || !canFile {
			return errors.New("定时备份已中止：创建人已失去目标主机文件权限")
		}
	}
	return nil
}

func (s *FileBackupService) RunDuePolicies(ctx context.Context) error {
	now := time.Now()
	var policies []model.FileBackupPolicy
	if err := s.db.WithContext(ctx).
		Where("enabled = ?", true).
		Where("next_run_at IS NULL OR next_run_at <= ?", now).
		Order("next_run_at ASC").
		Find(&policies).Error; err != nil {
		return err
	}
	for i := range policies {
		policy := policies[i]
		decodeFileBackupPolicyRuntimeFields(&policy)
		if policy.NextRunAt == nil {
			if err := s.refreshPolicyNextRun(&policy, now); err == nil {
				encodeFileBackupPolicyRuntimeFields(&policy)
				_ = s.db.WithContext(ctx).Save(&policy).Error
			}
			if policy.NextRunAt == nil || policy.NextRunAt.After(now) {
				continue
			}
		}
		if s.hasRunningPolicy(ctx, policy.ID) {
			continue
		}
		if authErr := s.authorizeScheduledPolicy(ctx, &policy); authErr != nil {
			_ = s.refreshPolicyNextRun(&policy, now)
			_ = s.db.WithContext(ctx).Model(&model.FileBackupPolicy{}).Where("id = ?", policy.ID).Updates(map[string]any{
				"last_run_at":  &now,
				"last_scan_at": &now,
				"last_status":  model.FileBackupRunStatusFailed,
				"last_message": authErr.Error(),
				"next_run_at":  policy.NextRunAt,
			}).Error
			continue
		}
		go func(policyID uint) {
			_, _ = s.RunPolicy(context.Background(), policyID, model.FileBackupTriggerSchedule)
		}(policy.ID)
	}
	return nil
}

func (s *FileBackupService) EvaluateOverduePolicies(ctx context.Context) error {
	now := time.Now()
	var policies []model.FileBackupPolicy
	if err := s.db.WithContext(ctx).Where("enabled = ?", true).Find(&policies).Error; err != nil {
		return err
	}
	for i := range policies {
		policy := policies[i]
		decodeFileBackupPolicyRuntimeFields(&policy)
		overdueAt := fileBackupPolicyOverdueAt(&policy)
		if overdueAt.IsZero() || now.Before(overdueAt) {
			continue
		}
		message := fmt.Sprintf("文件备份策略 %s 已超过计划周期和宽限时间，最近成功时间：%s", policy.Name, formatTimePtr(policy.LastSuccessAt))
		s.firePolicyAlert(ctx, &policy, model.FileBackupAlertOverdue, message, "critical", map[string]interface{}{
			"overdueAt": overdueAt,
			"now":       now,
		})
	}
	return nil
}

func (s *FileBackupService) ListRuns(ctx context.Context, policyID uint, status string, page, pageSize int, scope FileBackupReadScope) (*FileBackupRunListResult, error) {
	page, pageSize = normalizePage(page, pageSize)
	query := scope.history(s.db.WithContext(ctx).Model(&model.FileBackupRun{}), s.db.WithContext(ctx).Model(&model.FileBackupPolicy{}))
	if policyID > 0 {
		query = query.Where("policy_id = ?", policyID)
	}
	if status = strings.TrimSpace(status); status != "" {
		query = query.Where("status = ?", status)
	}
	var total int64
	if err := query.Count(&total).Error; err != nil {
		return nil, err
	}
	var runs []model.FileBackupRun
	if err := query.Order("started_at DESC").Offset((page - 1) * pageSize).Limit(pageSize).Find(&runs).Error; err != nil {
		return nil, err
	}
	for i := range runs {
		decodeFileBackupRunRuntimeFields(&runs[i])
		scope.filterRun(&runs[i])
	}
	return &FileBackupRunListResult{List: runs, Total: total, Page: page, PageSize: pageSize}, nil
}

func (s *FileBackupService) GetRunArtifact(ctx context.Context, runID uint) (string, string, error) {
	var run model.FileBackupRun
	if err := s.db.WithContext(ctx).First(&run, runID).Error; err != nil {
		return "", "", err
	}
	if run.Status != model.FileBackupRunStatusSuccess {
		return "", "", errors.New("仅成功的备份记录允许下载")
	}
	if strings.TrimSpace(run.ArtifactURI) == "" {
		return "", "", errors.New("备份记录没有可下载产物")
	}
	policy, err := s.GetPolicy(ctx, run.PolicyID)
	if err != nil {
		return "", "", err
	}
	if policy.Mode != model.FileBackupModeManaged {
		return "", "", errors.New("外部备份监控记录不提供 OpsHub 产物下载")
	}
	destination := strings.TrimSpace(policy.DestinationPath)
	if destination == "" {
		destination = fileBackupDefaultDestinationPath
	}
	artifactPath, err := filepath.Abs(run.ArtifactURI)
	if err != nil {
		return "", "", err
	}
	destinationPath, err := filepath.Abs(destination)
	if err != nil {
		return "", "", err
	}
	if !isPathInsideDirectory(artifactPath, destinationPath) {
		return "", "", errors.New("备份产物路径不在策略目标目录内")
	}
	info, err := os.Stat(artifactPath)
	if err != nil {
		return "", "", err
	}
	if info.IsDir() {
		return "", "", errors.New("备份产物不是文件")
	}
	name := strings.TrimSpace(run.ArtifactName)
	if name == "" {
		name = filepath.Base(artifactPath)
	}
	return artifactPath, name, nil
}

func (s *FileBackupService) ListAlertStates(ctx context.Context, policyID uint, status string, page, pageSize int, scope FileBackupReadScope) (*FileBackupAlertStateListResult, error) {
	page, pageSize = normalizePage(page, pageSize)
	query := scope.history(s.db.WithContext(ctx).Model(&model.FileBackupAlertState{}), s.db.WithContext(ctx).Model(&model.FileBackupPolicy{}))
	if policyID > 0 {
		query = query.Where("policy_id = ?", policyID)
	}
	if status = strings.TrimSpace(status); status != "" {
		query = query.Where("status = ?", status)
	}
	var total int64
	if err := query.Count(&total).Error; err != nil {
		return nil, err
	}
	var states []model.FileBackupAlertState
	if err := query.Order("updated_at DESC").Offset((page - 1) * pageSize).Limit(pageSize).Find(&states).Error; err != nil {
		return nil, err
	}
	for i := range states {
		decodeFileBackupAlertRuntimeFields(&states[i])
		if !scope.Admin {
			states[i].Message = ""
			states[i].Raw = nil
			states[i].Fingerprint = ""
		}
	}
	return &FileBackupAlertStateListResult{List: states, Total: total, Page: page, PageSize: pageSize}, nil
}

func (s *FileBackupService) GetSummary(ctx context.Context, scope FileBackupReadScope) (*FileBackupSummary, error) {
	summary := &FileBackupSummary{}
	policyQuery := func() *gorm.DB { return s.db.WithContext(ctx).Model(&model.FileBackupPolicy{}) }
	runQuery := func() *gorm.DB {
		return scope.history(s.db.WithContext(ctx).Model(&model.FileBackupRun{}), policyQuery())
	}
	alertQuery := scope.history(s.db.WithContext(ctx).Model(&model.FileBackupAlertState{}), policyQuery())
	if err := scope.policies(policyQuery()).Count(&summary.TotalPolicies).Error; err != nil {
		return nil, err
	}
	if err := scope.policies(policyQuery()).Where("enabled = ?", true).Count(&summary.EnabledPolicies).Error; err != nil {
		return nil, err
	}
	if err := alertQuery.Where("status = ?", model.FileBackupAlertStatusFiring).Count(&summary.FiringAlerts).Error; err != nil {
		return nil, err
	}
	if err := runQuery().Where("status = ?", model.FileBackupRunStatusSuccess).Count(&summary.SuccessfulRuns).Error; err != nil {
		return nil, err
	}
	if err := runQuery().Where("status = ?", model.FileBackupRunStatusFailed).Count(&summary.FailedRuns).Error; err != nil {
		return nil, err
	}
	var last model.FileBackupPolicy
	if err := scope.policies(policyQuery()).Where("last_success_at IS NOT NULL").Order("last_success_at DESC").First(&last).Error; err != nil && !errors.Is(err, gorm.ErrRecordNotFound) {
		return nil, err
	}
	summary.LastSuccessAt = last.LastSuccessAt
	if err := runQuery().
		Where("status = ?", model.FileBackupRunStatusSuccess).
		Select("COALESCE(SUM(total_bytes), 0)").
		Scan(&summary.TotalArtifactBytes).Error; err != nil {
		return nil, err
	}
	return summary, nil
}

func (s *FileBackupService) TestPolicySource(ctx context.Context, policy *model.FileBackupPolicy) (*FileBackupProbeResult, error) {
	normalizeFileBackupPolicyForSave(policy)
	if policy.SourceType == model.FileBackupSourceSSHHost {
		return s.testSSHPolicySource(ctx, policy)
	}
	result, err := scanFileBackupSource(policy, time.Now())
	probe := &FileBackupProbeResult{
		OK:           err == nil,
		FileCount:    0,
		TotalBytes:   0,
		Paths:        effectiveFileBackupSourcePaths(policy),
		ScanStatus:   model.FileBackupScanStatusSuccess,
		BackupStatus: model.FileBackupStatusOK,
	}
	if result != nil {
		probe.FileCount = result.FileCount
		probe.TotalBytes = result.TotalBytes
	}
	if err != nil {
		probe.Message = err.Error()
		probe.ScanStatus = model.FileBackupScanStatusFailed
		probe.BackupStatus = model.FileBackupStatusMissing
		probe.ReasonCode = "artifact_missing"
		return probe, err
	}
	probe.Message = "源路径检查通过"
	return probe, nil
}

func (s *FileBackupService) TestPolicyDestination(ctx context.Context, policy *model.FileBackupPolicy) (*FileBackupProbeResult, error) {
	_ = ctx
	normalizeFileBackupPolicyForSave(policy)
	if policy.SourceType == model.FileBackupSourceSSHHost {
		return &FileBackupProbeResult{
			OK:           true,
			Message:      "SSH/SFTP 远端监控不需要 OpsHub 目标路径",
			Paths:        effectiveFileBackupSourcePaths(policy),
			ScanStatus:   model.FileBackupScanStatusSuccess,
			BackupStatus: model.FileBackupStatusOK,
		}, nil
	}
	path := strings.TrimSpace(policy.DestinationPath)
	if path == "" {
		path = fileBackupDefaultDestinationPath
	}
	probe := &FileBackupProbeResult{Paths: []string{path}}
	info, err := os.Stat(path)
	if err != nil {
		if os.IsNotExist(err) && policy.Mode != model.FileBackupModeMonitorOnly {
			if mkdirErr := os.MkdirAll(path, 0755); mkdirErr != nil {
				probe.Message = mkdirErr.Error()
				return probe, mkdirErr
			}
			probe.OK = true
			probe.Message = "目标目录已创建"
			return probe, nil
		}
		probe.Message = err.Error()
		return probe, err
	}
	if !info.IsDir() {
		err := fmt.Errorf("目标路径不是目录: %s", path)
		probe.Message = err.Error()
		return probe, err
	}
	probe.OK = true
	probe.Message = "目标目录检查通过"
	return probe, nil
}

func (s *FileBackupService) executeManagedBackup(ctx context.Context, policy *model.FileBackupPolicy, now time.Time) (*fileBackupArchiveResult, error) {
	_ = ctx
	scan, err := scanFileBackupSource(policy, now)
	if err != nil {
		return nil, err
	}
	if policy.MinFileCount > 0 && scan.FileCount < policy.MinFileCount {
		return nil, fmt.Errorf("%s: 文件数 %d 小于最小要求 %d", model.FileBackupAlertArtifactMissing, scan.FileCount, policy.MinFileCount)
	}
	if policy.MinTotalBytes > 0 && scan.TotalBytes < policy.MinTotalBytes {
		return nil, fmt.Errorf("%s: 文件总大小 %s 小于最小要求 %s", model.FileBackupAlertArtifactTooSmall, formatFileBackupBytes(scan.TotalBytes), formatFileBackupBytes(policy.MinTotalBytes))
	}
	destination := strings.TrimSpace(policy.DestinationPath)
	if destination == "" {
		destination = fileBackupDefaultDestinationPath
	}
	return createFileBackupArchive(policy, scan, destination, now)
}

func (s *FileBackupService) executeMonitorOnlyBackup(ctx context.Context, policy *model.FileBackupPolicy, now time.Time) (*fileBackupArchiveResult, error) {
	_ = ctx
	destination := strings.TrimSpace(policy.DestinationPath)
	if destination == "" {
		return nil, fmt.Errorf("%s: 外部备份监控必须配置目标路径", model.FileBackupAlertArtifactMissing)
	}
	window := fileBackupExpectedInterval(policy) + time.Duration(policy.GraceMinutes)*time.Minute
	if window <= 0 {
		window = fileBackupOverdueFallbackInterval
	}
	cutoff := now.Add(-window)
	files, totalBytes, err := scanRecentBackupArtifacts(destination, cutoff, policy.IncludeGlobs, policy.ExcludeGlobs)
	if err != nil {
		return nil, err
	}
	if policy.MinFileCount > 0 && len(files) < policy.MinFileCount {
		return nil, fmt.Errorf("%s: 最近窗口内产物文件数 %d 小于最小要求 %d", model.FileBackupAlertArtifactMissing, len(files), policy.MinFileCount)
	}
	if policy.MinTotalBytes > 0 && totalBytes < policy.MinTotalBytes {
		return nil, fmt.Errorf("%s: 最近窗口内产物总大小 %s 小于最小要求 %s", model.FileBackupAlertArtifactTooSmall, formatFileBackupBytes(totalBytes), formatFileBackupBytes(policy.MinTotalBytes))
	}
	manifestFiles := buildManifestFileItems(files)
	return &fileBackupArchiveResult{
		ArtifactPath:  destination,
		ArtifactName:  filepath.Base(destination),
		FileCount:     len(files),
		TotalBytes:    totalBytes,
		ScanStatus:    model.FileBackupScanStatusSuccess,
		BackupStatus:  model.FileBackupStatusOK,
		VerifyStatus:  model.FileBackupVerifySkipped,
		VerifyMessage: "外部备份监控模式不校验 OpsHub 归档",
		Manifest: map[string]interface{}{
			"mode":       policy.Mode,
			"checkedAt":  now,
			"windowFrom": cutoff,
			"files":      manifestFiles,
		},
	}, nil
}

func (s *FileBackupService) hasRunningPolicy(ctx context.Context, policyID uint) bool {
	var count int64
	_ = s.db.WithContext(ctx).Model(&model.FileBackupRun{}).
		Where("policy_id = ? AND status = ?", policyID, model.FileBackupRunStatusRunning).
		Count(&count).Error
	return count > 0
}

func (s *FileBackupService) refreshPolicyNextRun(policy *model.FileBackupPolicy, now time.Time) error {
	next, err := nextFileBackupRunAt(policy, now)
	if err != nil {
		return err
	}
	policy.NextRunAt = next
	return nil
}

func (s *FileBackupService) firePolicyAlert(ctx context.Context, policy *model.FileBackupPolicy, issueType, message, severity string, raw map[string]interface{}) {
	if policy == nil {
		return
	}
	now := time.Now()
	if issueType = strings.TrimSpace(issueType); issueType == "" {
		issueType = model.FileBackupAlertFailed
	}
	if severity = strings.TrimSpace(severity); severity == "" {
		severity = "warning"
	}
	fingerprint := fmt.Sprintf("file_backup:%d:%s", policy.ID, issueType)
	state := model.FileBackupAlertState{}
	err := s.db.WithContext(ctx).Where("fingerprint = ?", fingerprint).First(&state).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		state = model.FileBackupAlertState{
			PolicyID:     policy.ID,
			PolicyName:   policy.Name,
			Fingerprint:  fingerprint,
			IssueType:    issueType,
			AlertType:    issueType,
			Severity:     severity,
			Status:       model.FileBackupAlertStatusFiring,
			Message:      message,
			FirstFiredAt: &now,
			LastFiredAt:  &now,
			RawJSON:      mustMarshalJSON(raw),
		}
		_ = s.db.WithContext(ctx).Create(&state).Error
	} else if err == nil {
		state.PolicyName = policy.Name
		state.Severity = severity
		state.Status = model.FileBackupAlertStatusFiring
		state.Message = message
		state.LastFiredAt = &now
		state.ResolvedAt = nil
		state.RawJSON = mustMarshalJSON(raw)
		_ = s.db.WithContext(ctx).Save(&state).Error
	} else {
		return
	}

	alert := AlertMessage{
		AlertType:      issueType,
		ResourceType:   "file_backup",
		ResourceID:     policy.ID,
		ResourceName:   policy.Name,
		ResourceTarget: strings.TrimSpace(policy.DestinationPath),
		Metric:         issueType,
		Severity:       severity,
		Domain:         policy.Name,
		Status:         model.FileBackupAlertStatusFiring,
		Message:        message,
		Timestamp:      now.Format("2006-01-02 15:04:05"),
	}
	channelSummary, dispatchErr := s.dispatcher.Dispatch(alert, policy.ChannelIDs...)
	status := "success"
	errorMsg := ""
	if dispatchErr != nil {
		status = "failed"
		errorMsg = dispatchErr.Error()
	}
	s.writePolicyAlertLog(ctx, policy, alert, status, channelSummary, errorMsg)
	state.LastNotifiedAt = &now
	state.NotifyCount++
	_ = s.db.WithContext(ctx).Save(&state).Error
}

func (s *FileBackupService) resolvePolicyAlerts(ctx context.Context, policy *model.FileBackupPolicy) {
	if policy == nil {
		return
	}
	now := time.Now()
	var states []model.FileBackupAlertState
	if err := s.db.WithContext(ctx).
		Where("policy_id = ? AND status = ?", policy.ID, model.FileBackupAlertStatusFiring).
		Find(&states).Error; err != nil {
		return
	}
	for i := range states {
		states[i].Status = model.FileBackupAlertStatusResolved
		states[i].ResolvedAt = &now
		states[i].Message = "文件备份已恢复成功"
		_ = s.db.WithContext(ctx).Save(&states[i]).Error
	}
}

func (s *FileBackupService) writePolicyAlertLog(ctx context.Context, policy *model.FileBackupPolicy, alert AlertMessage, status, channel, errorMsg string) {
	alertLog := &model.AlertLog{
		AlertType:       alert.AlertType,
		ResourceType:    "file_backup",
		ResourceID:      policy.ID,
		ResourceName:    policy.Name,
		ResourceTarget:  strings.TrimSpace(policy.DestinationPath),
		Metric:          alert.Metric,
		Severity:        alert.Severity,
		DomainMonitorID: 0,
		Domain:          policy.Name,
		Status:          status,
		Message:         alert.Message,
		ChannelType:     channel,
		ErrorMsg:        errorMsg,
		SentAt:          time.Now(),
	}
	_ = s.db.WithContext(ctx).Create(alertLog).Error
}

func normalizeFileBackupPolicyForSave(policy *model.FileBackupPolicy) {
	policy.Name = strings.TrimSpace(policy.Name)
	if policy.Mode = strings.TrimSpace(policy.Mode); policy.Mode == "" {
		policy.Mode = model.FileBackupModeManaged
	}
	if policy.SourceType = strings.TrimSpace(policy.SourceType); policy.SourceType == "" {
		policy.SourceType = model.FileBackupSourceLocalPath
	}
	policy.SourcePaths = sanitizeStringSlice(policy.SourcePaths)
	policy.IncludeGlobs = sanitizeStringSlice(policy.IncludeGlobs)
	policy.ExcludeGlobs = sanitizeStringSlice(policy.ExcludeGlobs)
	normalizeFileBackupPolicyConfig(policy)
	if policy.ScheduleType = strings.TrimSpace(policy.ScheduleType); policy.ScheduleType == "" {
		policy.ScheduleType = model.FileBackupScheduleIntervalDays
	}
	policy.Schedule = strings.TrimSpace(policy.Schedule)
	if policy.IntervalDays <= 0 {
		policy.IntervalDays = 1
	}
	if policy.AnchorTime = strings.TrimSpace(policy.AnchorTime); policy.AnchorTime == "" {
		policy.AnchorTime = fileBackupDefaultAnchorTime
	}
	if policy.GraceMinutes < 0 {
		policy.GraceMinutes = 0
	}
	if policy.GraceMinutes == 0 {
		policy.GraceMinutes = 60
	}
	if policy.StabilitySeconds < 0 {
		policy.StabilitySeconds = 0
	}
	if policy.StabilitySeconds == 0 {
		policy.StabilitySeconds = 120
	}
	if policy.DestinationType = strings.TrimSpace(policy.DestinationType); policy.DestinationType == "" {
		policy.DestinationType = model.FileBackupDestinationLocal
	}
	policy.DestinationPath = strings.TrimSpace(policy.DestinationPath)
	if policy.RetentionDays < 0 {
		policy.RetentionDays = 0
	}
	if policy.RetentionDays == 0 {
		policy.RetentionDays = 30
	}
	if policy.MinFileCount < 0 {
		policy.MinFileCount = 0
	}
	if policy.MinFileCount == 0 {
		policy.MinFileCount = 1
	}
	if policy.MinTotalBytes < 0 {
		policy.MinTotalBytes = 0
	}
	if policy.MinTotalBytes == 0 {
		policy.MinTotalBytes = 1
	}
	if policy.ChecksumMode = strings.TrimSpace(policy.ChecksumMode); policy.ChecksumMode == "" {
		policy.ChecksumMode = model.FileBackupChecksumSHA256
	}
	policy.ChannelIDs = sanitizeUintSlice(policy.ChannelIDs)
	normalizeFileBackupPolicyConfig(policy)
	if policy.LastStatus == "" {
		policy.LastStatus = "pending"
	}
	if policy.SourceType == model.FileBackupSourceSSHHost {
		policy.Mode = model.FileBackupModeMonitorOnly
	}
}

func applyFileBackupPolicyResponseDefaults(policy *model.FileBackupPolicy) {
	if policy == nil {
		return
	}
	if policy.SourcePaths == nil {
		policy.SourcePaths = []string{}
	}
	if policy.IncludeGlobs == nil {
		policy.IncludeGlobs = []string{}
	}
	if policy.ExcludeGlobs == nil {
		policy.ExcludeGlobs = []string{}
	}
	if policy.ChannelIDs == nil {
		policy.ChannelIDs = []uint{}
	}
	if policy.SourceConfig.Paths == nil {
		policy.SourceConfig.Paths = []string{}
	}
	if policy.RuleConfig.Include == nil {
		policy.RuleConfig.Include = []string{}
	}
	if policy.RuleConfig.Exclude == nil {
		policy.RuleConfig.Exclude = []string{}
	}
	if policy.LastStatus == "" {
		policy.LastStatus = "pending"
	}
}

func encodeFileBackupPolicyRuntimeFields(policy *model.FileBackupPolicy) {
	if policy == nil {
		return
	}
	policy.SourcePathsJSON = mustMarshalJSON(sanitizeStringSlice(policy.SourcePaths))
	policy.IncludeGlobsJSON = mustMarshalJSON(sanitizeStringSlice(policy.IncludeGlobs))
	policy.ExcludeGlobsJSON = mustMarshalJSON(sanitizeStringSlice(policy.ExcludeGlobs))
	policy.SourceConfigJSON = mustMarshalJSON(policy.SourceConfig)
	policy.RuleConfigJSON = mustMarshalJSON(policy.RuleConfig)
	policy.ChannelIDsJSON = mustMarshalJSON(sanitizeUintSlice(policy.ChannelIDs))
}

func decodeFileBackupPolicyRuntimeFields(policy *model.FileBackupPolicy) {
	if policy == nil {
		return
	}
	policy.SourcePaths = decodeStringSlice(policy.SourcePathsJSON)
	policy.IncludeGlobs = decodeStringSlice(policy.IncludeGlobsJSON)
	policy.ExcludeGlobs = decodeStringSlice(policy.ExcludeGlobsJSON)
	if strings.TrimSpace(policy.SourceConfigJSON) != "" {
		_ = json.Unmarshal([]byte(policy.SourceConfigJSON), &policy.SourceConfig)
	}
	if strings.TrimSpace(policy.RuleConfigJSON) != "" {
		_ = json.Unmarshal([]byte(policy.RuleConfigJSON), &policy.RuleConfig)
	}
	policy.ChannelIDs = decodeUintSlice(policy.ChannelIDsJSON)
	normalizeFileBackupPolicyConfig(policy)
}

func decodeFileBackupRunRuntimeFields(run *model.FileBackupRun) {
	if run == nil {
		return
	}
	run.SourceSnapshot = decodeStringSlice(run.SourceSnapshotJSON)
	if strings.TrimSpace(run.ManifestJSON) != "" {
		var manifest map[string]interface{}
		if json.Unmarshal([]byte(run.ManifestJSON), &manifest) == nil {
			run.Manifest = manifest
		}
	}
}

func decodeFileBackupAlertRuntimeFields(state *model.FileBackupAlertState) {
	if state == nil || strings.TrimSpace(state.RawJSON) == "" {
		return
	}
	var raw map[string]interface{}
	if json.Unmarshal([]byte(state.RawJSON), &raw) == nil {
		state.Raw = raw
	}
}

func nextFileBackupRunAt(policy *model.FileBackupPolicy, now time.Time) (*time.Time, error) {
	if policy == nil || !policy.Enabled {
		return nil, nil
	}
	switch strings.TrimSpace(policy.ScheduleType) {
	case model.FileBackupScheduleCron:
		spec := strings.TrimSpace(policy.Schedule)
		if spec == "" {
			return nil, errors.New("cron 调度表达式不能为空")
		}
		parser := cron.NewParser(cron.Minute | cron.Hour | cron.Dom | cron.Month | cron.Dow | cron.Descriptor)
		schedule, err := parser.Parse(spec)
		if err != nil {
			return nil, fmt.Errorf("cron 调度表达式无效: %w", err)
		}
		next := schedule.Next(now)
		return &next, nil
	default:
		next, err := nextIntervalFileBackupRunAt(policy, now)
		if err != nil {
			return nil, err
		}
		return &next, nil
	}
}

func nextIntervalFileBackupRunAt(policy *model.FileBackupPolicy, now time.Time) (time.Time, error) {
	intervalDays := policy.IntervalDays
	if intervalDays <= 0 {
		intervalDays = 1
	}
	hour, minute, err := parseAnchorTime(policy.AnchorTime)
	if err != nil {
		return time.Time{}, err
	}
	base := now
	if policy.LastRunAt != nil {
		base = *policy.LastRunAt
	} else if !policy.CreatedAt.IsZero() {
		base = policy.CreatedAt
	}
	anchor := time.Date(base.Year(), base.Month(), base.Day(), hour, minute, 0, 0, now.Location())
	if !anchor.After(base) {
		anchor = anchor.AddDate(0, 0, intervalDays)
	}
	for !anchor.After(now) {
		anchor = anchor.AddDate(0, 0, intervalDays)
	}
	return anchor, nil
}

func parseAnchorTime(value string) (int, int, error) {
	value = strings.TrimSpace(value)
	if value == "" {
		value = fileBackupDefaultAnchorTime
	}
	parts := strings.Split(value, ":")
	if len(parts) != 2 {
		return 0, 0, fmt.Errorf("锚点时间格式错误: %s", value)
	}
	hour, err := strconv.Atoi(parts[0])
	if err != nil || hour < 0 || hour > 23 {
		return 0, 0, fmt.Errorf("锚点小时无效: %s", value)
	}
	minute, err := strconv.Atoi(parts[1])
	if err != nil || minute < 0 || minute > 59 {
		return 0, 0, fmt.Errorf("锚点分钟无效: %s", value)
	}
	return hour, minute, nil
}

func fileBackupPolicyOverdueAt(policy *model.FileBackupPolicy) time.Time {
	if policy == nil {
		return time.Time{}
	}
	grace := time.Duration(max(0, policy.GraceMinutes)) * time.Minute
	var base time.Time
	switch {
	case policy.LastSuccessAt != nil:
		base = *policy.LastSuccessAt
	case !policy.CreatedAt.IsZero():
		base = policy.CreatedAt
	case policy.NextRunAt != nil:
		return policy.NextRunAt.Add(grace)
	case policy.LastRunAt != nil:
		base = *policy.LastRunAt
	default:
		return time.Time{}
	}
	expectedAt := nextScheduledFileBackupAfter(policy, base)
	if expectedAt.IsZero() {
		return time.Time{}
	}
	return expectedAt.Add(grace)
}

func nextScheduledFileBackupAfter(policy *model.FileBackupPolicy, base time.Time) time.Time {
	if policy == nil || base.IsZero() {
		return time.Time{}
	}
	if strings.TrimSpace(policy.ScheduleType) == model.FileBackupScheduleCron {
		spec := strings.TrimSpace(policy.Schedule)
		if spec != "" {
			parser := cron.NewParser(cron.Minute | cron.Hour | cron.Dom | cron.Month | cron.Dow | cron.Descriptor)
			if schedule, err := parser.Parse(spec); err == nil {
				return schedule.Next(base)
			}
		}
	}
	intervalDays := policy.IntervalDays
	if intervalDays <= 0 {
		intervalDays = 1
	}
	if hour, minute, err := parseAnchorTime(policy.AnchorTime); err == nil {
		anchor := time.Date(base.Year(), base.Month(), base.Day(), hour, minute, 0, 0, base.Location())
		if !anchor.After(base) {
			anchor = anchor.AddDate(0, 0, intervalDays)
		}
		return anchor
	}
	return base.Add(time.Duration(intervalDays) * 24 * time.Hour)
}

func fileBackupExpectedInterval(policy *model.FileBackupPolicy) time.Duration {
	if policy == nil {
		return fileBackupOverdueFallbackInterval
	}
	if strings.TrimSpace(policy.ScheduleType) == model.FileBackupScheduleCron {
		if spec := strings.TrimSpace(policy.Schedule); spec != "" {
			parser := cron.NewParser(cron.Minute | cron.Hour | cron.Dom | cron.Month | cron.Dow | cron.Descriptor)
			if schedule, err := parser.Parse(spec); err == nil {
				ref := time.Now()
				if policy.LastSuccessAt != nil {
					ref = *policy.LastSuccessAt
				}
				first := schedule.Next(ref)
				second := schedule.Next(first)
				if d := second.Sub(first); d > 0 {
					return d
				}
			}
		}
	}
	if policy.IntervalDays <= 0 {
		return fileBackupOverdueFallbackInterval
	}
	return time.Duration(policy.IntervalDays) * 24 * time.Hour
}

func scanFileBackupSource(policy *model.FileBackupPolicy, now time.Time) (*fileBackupScanResult, error) {
	rawRoots := effectiveFileBackupSourcePaths(policy)
	cleanRoots := make([]string, 0, len(rawRoots))
	for _, root := range rawRoots {
		if trimmed := strings.TrimSpace(root); trimmed != "" {
			cleanRoots = append(cleanRoots, trimmed)
		}
	}
	if len(cleanRoots) == 0 {
		return nil, errors.New("未配置源路径")
	}
	multiRoot := len(cleanRoots) > 1
	result := &fileBackupScanResult{Roots: cleanRoots, Files: make([]fileBackupScanFile, 0)}
	stabilityCutoff := now.Add(-time.Duration(policy.StabilitySeconds) * time.Second)
	for rootIdx, root := range cleanRoots {
		absRoot, err := filepath.Abs(root)
		if err != nil {
			return nil, fmt.Errorf("解析源路径失败 %s: %w", root, err)
		}
		info, err := os.Stat(absRoot)
		if err != nil {
			return nil, fmt.Errorf("读取源路径失败 %s: %w", root, err)
		}
		rootPrefix := ""
		if multiRoot {
			rootPrefix = fmt.Sprintf("source-%d-%s", rootIdx+1, slugFileBackupName(filepath.Base(absRoot)))
		}
		if !info.IsDir() {
			if info.ModTime().After(stabilityCutoff) {
				continue
			}
			baseName := filepath.Base(absRoot)
			if matchesFileBackupGlobs(baseName, baseName, policy.IncludeGlobs, policy.ExcludeGlobs) {
				relPath := baseName
				if rootPrefix != "" {
					relPath = path.Join(rootPrefix, baseName)
				}
				result.Files = append(result.Files, fileBackupScanFile{
					Path:    absRoot,
					RelPath: relPath,
					Size:    info.Size(),
					ModTime: info.ModTime(),
				})
				result.FileCount++
				result.TotalBytes += info.Size()
			}
			continue
		}
		err = filepath.WalkDir(absRoot, func(filePath string, d os.DirEntry, walkErr error) error {
			if walkErr != nil {
				return walkErr
			}
			if d.IsDir() {
				return nil
			}
			info, err := d.Info()
			if err != nil {
				return err
			}
			if info.ModTime().After(stabilityCutoff) {
				return nil
			}
			rel, err := filepath.Rel(absRoot, filePath)
			if err != nil {
				rel = filepath.Base(filePath)
			}
			if !matchesFileBackupGlobs(rel, filepath.Base(filePath), policy.IncludeGlobs, policy.ExcludeGlobs) {
				return nil
			}
			archiveRel := filepath.ToSlash(rel)
			if rootPrefix != "" {
				archiveRel = path.Join(rootPrefix, archiveRel)
			}
			result.Files = append(result.Files, fileBackupScanFile{
				Path:    filePath,
				RelPath: archiveRel,
				Size:    info.Size(),
				ModTime: info.ModTime(),
			})
			result.FileCount++
			result.TotalBytes += info.Size()
			return nil
		})
		if err != nil {
			return nil, fmt.Errorf("扫描源路径失败 %s: %w", root, err)
		}
	}
	sort.Slice(result.Files, func(i, j int) bool { return result.Files[i].RelPath < result.Files[j].RelPath })
	if result.FileCount == 0 {
		return result, errors.New("未扫描到满足条件且已稳定的文件")
	}
	return result, nil
}

func effectiveFileBackupSourcePaths(policy *model.FileBackupPolicy) []string {
	if policy == nil {
		return []string{}
	}
	if policy.SourceType == model.FileBackupSourceSSHHost {
		paths := sanitizeStringSlice(policy.SourceConfig.Paths)
		if len(paths) > 0 {
			return paths
		}
	}
	paths := sanitizeStringSlice(policy.SourcePaths)
	if len(paths) > 0 {
		return paths
	}
	cfg := conf.Get()
	switch policy.SourceType {
	case model.FileBackupSourceTerminalRecordings:
		if cfg != nil {
			return []string{cfg.Terminal.GetRecordingPath()}
		}
		return []string{"./data/terminal-recordings"}
	case model.FileBackupSourceDesktopRecordings:
		if cfg != nil && strings.TrimSpace(cfg.Desktop.RecordingPath) != "" {
			return []string{cfg.Desktop.RecordingPath}
		}
		return []string{"./data/desktop-recordings"}
	default:
		return []string{}
	}
}

func matchesFileBackupGlobs(relPath, baseName string, includeGlobs, excludeGlobs []string) bool {
	relPath = filepath.ToSlash(relPath)
	if len(includeGlobs) > 0 && !matchesAnyFileBackupGlob(relPath, baseName, includeGlobs) {
		return false
	}
	if len(excludeGlobs) > 0 && matchesAnyFileBackupGlob(relPath, baseName, excludeGlobs) {
		return false
	}
	return true
}

func matchesAnyFileBackupGlob(relPath, baseName string, globs []string) bool {
	for _, pattern := range sanitizeStringSlice(globs) {
		pattern = filepath.ToSlash(pattern)
		if fileBackupGlobMatch(pattern, relPath) {
			return true
		}
		if fileBackupGlobMatch(pattern, baseName) {
			return true
		}
		if strings.Contains(pattern, "/") {
			continue
		}
		if strings.Contains(baseName, pattern) {
			return true
		}
	}
	return false
}

func managedPolicyArchiveDir(policy *model.FileBackupPolicy, destination string) string {
	if policy != nil && policy.ID > 0 {
		return filepath.Join(destination, fmt.Sprintf("policy-%d", policy.ID))
	}
	return destination
}

func managedPolicyArchivePrefix(policy *model.FileBackupPolicy) string {
	name := ""
	if policy != nil {
		name = strings.TrimSpace(policy.Name)
	}
	slug := slugFileBackupName(name)
	if policy != nil && policy.ID > 0 {
		return fmt.Sprintf("policy-%d-%s", policy.ID, slug)
	}
	for _, r := range name {
		if r > 127 {
			sum := sha256.Sum256([]byte(name))
			return fmt.Sprintf("%s-%x", slug, sum[:4])
		}
	}
	return slug
}

func createExclusiveArchiveFile(archiveDir, basePrefix string, now time.Time) (*os.File, string, string, error) {
	ts := now.Format("20060102-150405")
	for seq := 0; seq < 1000; seq++ {
		var artifactName string
		if seq == 0 {
			artifactName = fmt.Sprintf("%s-%s.tar.gz", basePrefix, ts)
		} else {
			artifactName = fmt.Sprintf("%s-%s-%d.tar.gz", basePrefix, ts, seq)
		}
		artifactPath := filepath.Join(archiveDir, artifactName)
		file, err := os.OpenFile(artifactPath, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0640)
		if err == nil {
			return file, artifactName, artifactPath, nil
		}
		if errors.Is(err, os.ErrExist) {
			continue
		}
		return nil, "", "", fmt.Errorf("创建备份归档失败: %w", err)
	}
	return nil, "", "", errors.New("创建备份归档失败: 同秒归档序号耗尽")
}

func createFileBackupArchive(policy *model.FileBackupPolicy, scan *fileBackupScanResult, destination string, now time.Time) (*fileBackupArchiveResult, error) {
	if scan == nil || len(scan.Files) == 0 {
		return nil, errors.New("无可归档文件")
	}
	archiveDir := managedPolicyArchiveDir(policy, destination)
	if err := os.MkdirAll(archiveDir, 0755); err != nil {
		return nil, fmt.Errorf("创建目标目录失败: %w", err)
	}
	file, artifactName, artifactPath, err := createExclusiveArchiveFile(archiveDir, managedPolicyArchivePrefix(policy), now)
	if err != nil {
		return nil, err
	}
	closeFile := true
	removeOnAbort := true
	defer func() {
		if closeFile {
			_ = file.Close()
		}
		if removeOnAbort {
			_ = os.Remove(artifactPath)
		}
	}()

	gzw := gzip.NewWriter(file)
	tw := tar.NewWriter(gzw)
	if err := writeFileBackupArchiveEntries(tw, scan); err != nil {
		_ = tw.Close()
		_ = gzw.Close()
		return nil, err
	}
	if err := tw.Close(); err != nil {
		_ = gzw.Close()
		return nil, fmt.Errorf("关闭 tar 失败: %w", err)
	}
	if err := gzw.Close(); err != nil {
		return nil, fmt.Errorf("关闭 gzip 失败: %w", err)
	}
	if err := file.Close(); err != nil {
		return nil, fmt.Errorf("关闭归档文件失败: %w", err)
	}
	closeFile = false

	checksum := ""
	if policy == nil || policy.ChecksumMode == "" || policy.ChecksumMode == model.FileBackupChecksumSHA256 {
		sum, err := sha256File(artifactPath)
		if err != nil {
			return nil, err
		}
		checksum = sum
	}
	verifyStatus := model.FileBackupVerifySuccess
	verifyMessage := "归档可读性校验通过"
	verifyErr := verifyFileBackupArchive(artifactPath, scan.FileCount)
	var cleanupCount int
	var cleanupBytes int64
	cleanupMessage := ""
	if verifyErr != nil {
		verifyStatus = model.FileBackupVerifyFailed
		verifyMessage = verifyErr.Error()
	} else {
		removeOnAbort = false
		var cleanupErr error
		cleanupCount, cleanupBytes, cleanupErr = cleanupExpiredFileBackupArchives(policy, archiveDir, artifactName, now)
		if cleanupErr != nil {
			cleanupMessage = cleanupErr.Error()
			verifyMessage = "归档可读性校验通过；过期归档清理失败: " + cleanupMessage
		}
	}
	manifest := map[string]interface{}{
		"mode":           policy.Mode,
		"sourceType":     policy.SourceType,
		"sourceRoots":    scan.Roots,
		"artifactName":   artifactName,
		"createdAt":      now,
		"fileCount":      scan.FileCount,
		"totalBytes":     scan.TotalBytes,
		"checksumMode":   policy.ChecksumMode,
		"checksumSHA256": checksum,
		"verifyStatus":   verifyStatus,
		"verifyMessage":  verifyMessage,
		"cleanupCount":   cleanupCount,
		"cleanupBytes":   cleanupBytes,
		"cleanupError":   cleanupMessage,
		"files":          buildManifestFileItems(scan.Files),
	}
	result := &fileBackupArchiveResult{
		ArtifactPath:  artifactPath,
		ArtifactName:  artifactName,
		FileCount:     scan.FileCount,
		TotalBytes:    scan.TotalBytes,
		Checksum:      checksum,
		ScanStatus:    model.FileBackupScanStatusSuccess,
		BackupStatus:  model.FileBackupStatusOK,
		VerifyStatus:  verifyStatus,
		VerifyMessage: verifyMessage,
		CleanupCount:  cleanupCount,
		CleanupBytes:  cleanupBytes,
		Manifest:      manifest,
	}
	if verifyErr != nil {
		return result, verifyErr
	}
	return result, nil
}

func writeFileBackupArchiveEntries(tw *tar.Writer, scan *fileBackupScanResult) error {
	seen := make(map[string]struct{}, len(scan.Files))
	for idx := range scan.Files {
		item := &scan.Files[idx]
		entryName := strings.TrimPrefix(filepath.ToSlash(item.RelPath), "/")
		if entryName == "" {
			return fmt.Errorf("归档相对路径为空: %s", item.Path)
		}
		if _, exists := seen[entryName]; exists {
			return fmt.Errorf("归档存在重复路径: %s", entryName)
		}
		seen[entryName] = struct{}{}

		info, err := os.Stat(item.Path)
		if err != nil {
			return fmt.Errorf("读取文件失败 %s: %w", item.Path, err)
		}
		header, err := tar.FileInfoHeader(info, "")
		if err != nil {
			return fmt.Errorf("生成归档头失败 %s: %w", item.Path, err)
		}
		header.Name = entryName
		if err := tw.WriteHeader(header); err != nil {
			return fmt.Errorf("写入归档头失败 %s: %w", item.Path, err)
		}
		src, err := os.Open(item.Path)
		if err != nil {
			return fmt.Errorf("打开文件失败 %s: %w", item.Path, err)
		}
		fileHash := sha256.New()
		if _, err := io.Copy(io.MultiWriter(tw, fileHash), src); err != nil {
			_ = src.Close()
			return fmt.Errorf("写入归档内容失败 %s: %w", item.Path, err)
		}
		if err := src.Close(); err != nil {
			return fmt.Errorf("关闭文件失败 %s: %w", item.Path, err)
		}
		item.SHA256 = hex.EncodeToString(fileHash.Sum(nil))
	}
	return nil
}

func scanRecentBackupArtifacts(root string, cutoff time.Time, includeGlobs, excludeGlobs []string) ([]fileBackupScanFile, int64, error) {
	info, err := os.Stat(root)
	if err != nil {
		return nil, 0, fmt.Errorf("读取目标路径失败 %s: %w", root, err)
	}
	if !info.IsDir() {
		return nil, 0, fmt.Errorf("目标路径不是目录: %s", root)
	}
	files := make([]fileBackupScanFile, 0)
	var totalBytes int64
	err = filepath.WalkDir(root, func(path string, d os.DirEntry, walkErr error) error {
		if walkErr != nil {
			return walkErr
		}
		if d.IsDir() {
			return nil
		}
		info, err := d.Info()
		if err != nil {
			return err
		}
		if info.ModTime().Before(cutoff) {
			return nil
		}
		rel, err := filepath.Rel(root, path)
		if err != nil {
			rel = filepath.Base(path)
		}
		if !matchesFileBackupGlobs(rel, filepath.Base(path), includeGlobs, excludeGlobs) {
			return nil
		}
		files = append(files, fileBackupScanFile{
			Path:    path,
			RelPath: filepath.ToSlash(rel),
			Size:    info.Size(),
			ModTime: info.ModTime(),
		})
		totalBytes += info.Size()
		return nil
	})
	if err != nil {
		return nil, 0, fmt.Errorf("扫描目标路径失败 %s: %w", root, err)
	}
	sort.Slice(files, func(i, j int) bool { return files[i].RelPath < files[j].RelPath })
	return files, totalBytes, nil
}

func buildManifestFileItems(files []fileBackupScanFile) []map[string]interface{} {
	limit := len(files)
	if limit > fileBackupMaxManifestEntries {
		limit = fileBackupMaxManifestEntries
	}
	items := make([]map[string]interface{}, 0, limit)
	for i := 0; i < limit; i++ {
		entry := map[string]interface{}{
			"path":    files[i].RelPath,
			"size":    files[i].Size,
			"modTime": files[i].ModTime,
		}
		if files[i].SHA256 != "" {
			entry["sha256"] = files[i].SHA256
		}
		items = append(items, entry)
	}
	return items
}

func sha256File(path string) (string, error) {
	file, err := os.Open(path)
	if err != nil {
		return "", fmt.Errorf("打开归档计算 checksum 失败: %w", err)
	}
	defer file.Close()
	h := sha256.New()
	if _, err := io.Copy(h, file); err != nil {
		return "", fmt.Errorf("计算 checksum 失败: %w", err)
	}
	return hex.EncodeToString(h.Sum(nil)), nil
}

func verifyFileBackupArchive(path string, expectedFileCount int) error {
	file, err := os.Open(path)
	if err != nil {
		return fmt.Errorf("打开归档校验失败: %w", err)
	}
	defer file.Close()
	gzr, err := gzip.NewReader(file)
	if err != nil {
		return fmt.Errorf("读取 gzip 归档失败: %w", err)
	}
	defer gzr.Close()
	tr := tar.NewReader(gzr)
	count := 0
	seen := make(map[string]struct{})
	for {
		header, err := tr.Next()
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil {
			return fmt.Errorf("读取 tar 归档失败: %w", err)
		}
		if header == nil || header.FileInfo().IsDir() {
			continue
		}
		entryName := strings.TrimPrefix(filepath.ToSlash(header.Name), "/")
		if _, exists := seen[entryName]; exists {
			return fmt.Errorf("归档校验发现重复路径: %s", entryName)
		}
		seen[entryName] = struct{}{}
		if _, err := io.Copy(io.Discard, tr); err != nil {
			return fmt.Errorf("读取归档文件内容失败: %w", err)
		}
		count++
	}
	if expectedFileCount > 0 && count != expectedFileCount {
		return fmt.Errorf("归档文件数量校验失败: got %d want %d", count, expectedFileCount)
	}
	return nil
}

func isArchiveTimestampRest(rest string) bool {
	if len(rest) < 15 || rest[8] != '-' {
		return false
	}
	for i := 0; i < 15; i++ {
		if i == 8 {
			continue
		}
		if rest[i] < '0' || rest[i] > '9' {
			return false
		}
	}
	if len(rest) == 15 {
		return true
	}
	if rest[15] != '-' || len(rest) == 16 {
		return false
	}
	for i := 16; i < len(rest); i++ {
		if rest[i] < '0' || rest[i] > '9' {
			return false
		}
	}
	return true
}

func matchesManagedPolicyArchive(policy *model.FileBackupPolicy, fileName string) bool {
	if !strings.HasSuffix(fileName, ".tar.gz") {
		return false
	}
	if policy != nil && policy.ID > 0 {
		return strings.HasPrefix(fileName, fmt.Sprintf("policy-%d-", policy.ID))
	}
	prefix := managedPolicyArchivePrefix(policy) + "-"
	if !strings.HasPrefix(fileName, prefix) {
		return false
	}
	rest := strings.TrimSuffix(strings.TrimPrefix(fileName, prefix), ".tar.gz")
	return isArchiveTimestampRest(rest)
}

func cleanupExpiredFileBackupArchives(policy *model.FileBackupPolicy, destination, currentArtifactName string, now time.Time) (int, int64, error) {
	if policy == nil || policy.RetentionDays <= 0 {
		return 0, 0, nil
	}
	archiveDir := destination
	if policy.ID > 0 && filepath.Base(destination) != fmt.Sprintf("policy-%d", policy.ID) {
		archiveDir = managedPolicyArchiveDir(policy, destination)
	}
	info, err := os.Stat(archiveDir)
	if err != nil {
		if os.IsNotExist(err) {
			return 0, 0, nil
		}
		return 0, 0, err
	}
	if !info.IsDir() {
		return 0, 0, fmt.Errorf("目标路径不是目录: %s", archiveDir)
	}
	cutoff := now.Add(-time.Duration(policy.RetentionDays) * 24 * time.Hour)
	entries, err := os.ReadDir(archiveDir)
	if err != nil {
		return 0, 0, err
	}
	var cleanupCount int
	var cleanupBytes int64
	for _, entry := range entries {
		if entry.IsDir() {
			continue
		}
		name := entry.Name()
		if name == currentArtifactName || !matchesManagedPolicyArchive(policy, name) {
			continue
		}
		archivePath := filepath.Join(archiveDir, name)
		info, err := entry.Info()
		if err != nil {
			return cleanupCount, cleanupBytes, err
		}
		if info.ModTime().After(cutoff) {
			continue
		}
		size := info.Size()
		if err := os.Remove(archivePath); err != nil {
			return cleanupCount, cleanupBytes, err
		}
		cleanupCount++
		cleanupBytes += size
	}
	return cleanupCount, cleanupBytes, nil
}

func isPathInsideDirectory(path, dir string) bool {
	rel, err := filepath.Rel(dir, path)
	if err != nil {
		return false
	}
	return rel == "." || (!strings.HasPrefix(rel, "..") && !filepath.IsAbs(rel))
}

func classifyFileBackupIssue(message string) string {
	switch {
	case strings.Contains(message, model.FileBackupAlertScanFailed):
		return model.FileBackupAlertScanFailed
	case strings.Contains(message, model.FileBackupAlertArtifactMissing):
		return model.FileBackupAlertArtifactMissing
	case strings.Contains(message, model.FileBackupAlertArtifactTooSmall):
		return model.FileBackupAlertArtifactTooSmall
	case strings.Contains(message, model.FileBackupAlertOverdue):
		return model.FileBackupAlertOverdue
	default:
		return model.FileBackupAlertFailed
	}
}

func classifyFileBackupRunIssue(message string, result *fileBackupArchiveResult) string {
	if result == nil {
		return classifyFileBackupIssue(message)
	}
	switch result.BackupStatus {
	case model.FileBackupStatusScanFailed, model.FileBackupStatusPartial:
		return model.FileBackupAlertScanFailed
	case model.FileBackupStatusMissing:
		return model.FileBackupAlertArtifactMissing
	case model.FileBackupStatusTooSmall:
		return model.FileBackupAlertArtifactTooSmall
	case model.FileBackupStatusStale:
		return model.FileBackupAlertOverdue
	default:
		return classifyFileBackupIssue(message)
	}
}

func sanitizeStringSlice(items []string) []string {
	result := make([]string, 0, len(items))
	seen := map[string]struct{}{}
	for _, item := range items {
		item = strings.TrimSpace(item)
		if item == "" {
			continue
		}
		if _, ok := seen[item]; ok {
			continue
		}
		seen[item] = struct{}{}
		result = append(result, item)
	}
	return result
}

func sanitizeUintSlice(items []uint) []uint {
	result := make([]uint, 0, len(items))
	seen := map[uint]struct{}{}
	for _, item := range items {
		if item == 0 {
			continue
		}
		if _, ok := seen[item]; ok {
			continue
		}
		seen[item] = struct{}{}
		result = append(result, item)
	}
	return result
}

func decodeStringSlice(raw string) []string {
	if strings.TrimSpace(raw) == "" {
		return []string{}
	}
	var items []string
	if err := json.Unmarshal([]byte(raw), &items); err != nil {
		return []string{}
	}
	return sanitizeStringSlice(items)
}

func decodeUintSlice(raw string) []uint {
	if strings.TrimSpace(raw) == "" {
		return []uint{}
	}
	var items []uint
	if err := json.Unmarshal([]byte(raw), &items); err != nil {
		return []uint{}
	}
	return sanitizeUintSlice(items)
}

func mustMarshalJSON(value interface{}) string {
	data, err := json.Marshal(value)
	if err != nil {
		return "{}"
	}
	return string(data)
}

func slugFileBackupName(value string) string {
	value = strings.ToLower(strings.TrimSpace(value))
	if value == "" {
		return "file-backup"
	}
	var builder strings.Builder
	lastDash := false
	for _, r := range value {
		if (r >= 'a' && r <= 'z') || (r >= '0' && r <= '9') {
			builder.WriteRune(r)
			lastDash = false
			continue
		}
		if !lastDash {
			builder.WriteByte('-')
			lastDash = true
		}
	}
	result := strings.Trim(builder.String(), "-")
	if result == "" {
		return "file-backup"
	}
	return result
}

func normalizePage(page, pageSize int) (int, int) {
	if page <= 0 {
		page = 1
	}
	if pageSize <= 0 {
		pageSize = 20
	}
	if pageSize > 200 {
		pageSize = 200
	}
	return page, pageSize
}

func formatFileBackupBytes(size int64) string {
	if size < 1024 {
		return fmt.Sprintf("%d B", size)
	}
	units := []string{"KB", "MB", "GB", "TB"}
	value := float64(size)
	for _, unit := range units {
		value = value / 1024
		if value < 1024 {
			return fmt.Sprintf("%.2f %s", value, unit)
		}
	}
	return fmt.Sprintf("%.2f PB", value/1024)
}

func formatTimePtr(value *time.Time) string {
	if value == nil {
		return "从未成功"
	}
	return value.Format("2006-01-02 15:04:05")
}
