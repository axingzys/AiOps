package database

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"time"
)

type DatabaseProtectionBootstrapRequest struct {
	DatabaseMySQLPITRWizardRequest
	RunFullNow          *bool  `json:"runFullNow"`
	GenerateRestorePlan *bool  `json:"generateRestorePlan"`
	RestoreTargetValue  string `json:"restoreTargetValue" binding:"omitempty,max=255"`
	WaitTimeoutSeconds  int    `json:"waitTimeoutSeconds" binding:"omitempty,min=30,max=43200"`

	ReuseBarmanServerID      uint   `json:"reuseBarmanServerId"`
	Name                     string `json:"name" binding:"omitempty,max=120"`
	BarmanServerName         string `json:"barmanServerName" binding:"omitempty,max=120"`
	BarmanHome               string `json:"barmanHome" binding:"omitempty,max=500"`
	ConfigPath               string `json:"configPath" binding:"omitempty,max=500"`
	RetentionPolicy          string `json:"retentionPolicy" binding:"omitempty,max=255"`
	BackupMethod             string `json:"backupMethod" binding:"omitempty,max=60"`
	StreamingArchiverEnabled *bool  `json:"streamingArchiverEnabled"`
	ArchiverEnabled          *bool  `json:"archiverEnabled"`
	SlotName                 string `json:"slotName" binding:"omitempty,max=120"`
	ConfigJSON               string `json:"configJson" binding:"omitempty,max=4000"`
}

type DatabaseProtectionBootstrapJobListRequest struct {
	Page               int    `form:"page"`
	PageSize           int    `form:"pageSize"`
	InstanceID         uint   `form:"instanceId"`
	SourceInstanceID   uint   `form:"sourceInstanceId"`
	RunnerHostID       uint   `form:"runnerHostId"`
	Status             string `form:"status"`
	RestrictToAllowed  bool   `form:"-" json:"-"`
	AllowedInstanceIDs []uint `form:"-" json:"-"`
}

type DatabaseProtectionBootstrapStepVO struct {
	Step         string `json:"step"`
	Label        string `json:"label"`
	Status       string `json:"status"`
	Message      string `json:"message"`
	ResourceType string `json:"resourceType,omitempty"`
	ResourceID   uint   `json:"resourceId,omitempty"`
	StartedAt    string `json:"startedAt,omitempty"`
	FinishedAt   string `json:"finishedAt,omitempty"`
}

type DatabaseProtectionBootstrapPreviewVO struct {
	Engine         string                                  `json:"engine"`
	Wizard         *DatabaseMySQLPITRWizardResult          `json:"wizard,omitempty"`
	PostgresWizard *DatabasePostgresBarmanPITRWizardResult `json:"postgresWizard,omitempty"`
	Steps          []DatabaseProtectionBootstrapStepVO     `json:"steps"`
	CanRun         bool                                    `json:"canRun"`
}

type DatabaseProtectionBootstrapJobVO struct {
	ID                 uint                                `json:"id"`
	InstanceID         uint                                `json:"instanceId"`
	SourceInstanceID   uint                                `json:"sourceInstanceId"`
	RunnerHostID       uint                                `json:"runnerHostId"`
	PolicyID           uint                                `json:"policyId"`
	LogArchiveStreamID uint                                `json:"logArchiveStreamId"`
	FullRunnerJobID    uint                                `json:"fullRunnerJobId"`
	CatchUpRunnerJobID uint                                `json:"catchUpRunnerJobId"`
	RestorePlanID      uint                                `json:"restorePlanId"`
	Status             string                              `json:"status"`
	StatusText         string                              `json:"statusText"`
	CurrentStep        string                              `json:"currentStep"`
	Steps              []DatabaseProtectionBootstrapStepVO `json:"steps"`
	ResultJSON         string                              `json:"resultJson"`
	ErrorMessage       string                              `json:"errorMessage"`
	OperatorID         uint                                `json:"operatorId"`
	OperatorName       string                              `json:"operatorName"`
	StartedAt          string                              `json:"startedAt"`
	FinishedAt         string                              `json:"finishedAt"`
	DurationMs         int64                               `json:"durationMs"`
	CreatedAt          string                              `json:"createdAt"`
	UpdatedAt          string                              `json:"updatedAt"`
}

func (uc *UseCase) PreviewProtectionBootstrap(ctx context.Context, req *DatabaseProtectionBootstrapRequest) (*DatabaseProtectionBootstrapPreviewVO, error) {
	if req == nil {
		return nil, fmt.Errorf("请求不能为空")
	}
	engine, err := uc.protectionBootstrapEngine(ctx, req.InstanceID)
	if err != nil {
		return nil, err
	}
	if engine == DBTypePostgreSQL {
		wizardReq := postgresProtectionBootstrapWizardRequest(req, false)
		wizard, err := uc.PreviewPostgresBarmanPITRWizard(ctx, wizardReq)
		if err != nil {
			return nil, err
		}
		return &DatabaseProtectionBootstrapPreviewVO{
			Engine:         engine,
			PostgresWizard: wizard,
			Steps:          postgresProtectionBootstrapInitialSteps(false),
			CanRun:         wizard.CanApply,
		}, nil
	}
	wizardReq := protectionBootstrapWizardRequest(req, false)
	wizard, err := uc.PreviewMySQLPITRWizard(ctx, wizardReq)
	if err != nil {
		return nil, err
	}
	return &DatabaseProtectionBootstrapPreviewVO{
		Engine: engine,
		Wizard: wizard,
		Steps:  protectionBootstrapInitialSteps(),
		CanRun: wizard.CanApply,
	}, nil
}

func (uc *UseCase) RunProtectionBootstrap(ctx context.Context, req *DatabaseProtectionBootstrapRequest, operator QueryOperator) (*DatabaseProtectionBootstrapJobVO, error) {
	if req == nil {
		return nil, fmt.Errorf("请求不能为空")
	}
	if uc.protectionBootstrapRepo == nil {
		return nil, fmt.Errorf("PITR 启用编排仓库未配置")
	}
	lockKey := fmt.Sprintf("database:protection-bootstrap:%d", req.InstanceID)
	lockOwner := uc.operationLockOwner("protection-bootstrap")
	acquired, err := uc.acquireOperationLock(ctx, lockKey, lockOwner, 24*time.Hour)
	if err != nil {
		return nil, fmt.Errorf("获取一键启用 PITR 锁失败: %w", err)
	}
	if !acquired {
		return nil, fmt.Errorf("该实例已有 PITR 启用任务正在执行中，请稍后重试")
	}
	engine, err := uc.protectionBootstrapEngine(ctx, req.InstanceID)
	if err != nil {
		_ = uc.releaseOperationLock(ctx, lockKey, lockOwner)
		return nil, err
	}
	steps := protectionBootstrapInitialSteps()
	if engine == DBTypePostgreSQL {
		steps = postgresProtectionBootstrapInitialSteps(false)
	}
	requestJSON, _ := json.Marshal(req)
	stepJSON, _ := json.Marshal(steps)
	now := time.Now()
	job := &DatabaseProtectionBootstrapJob{
		InstanceID:       req.InstanceID,
		SourceInstanceID: normalizeBackupSourceInstanceID(req.SourceInstanceID, req.InstanceID),
		RunnerHostID:     req.RunnerHostID,
		Status:           DatabaseProtectionBootstrapStatusPending,
		CurrentStep:      DatabaseProtectionBootstrapStepPrecheck,
		RequestJSON:      trimText(string(requestJSON), 20000),
		StepJSON:         string(stepJSON),
		OperatorID:       operator.ID,
		OperatorName:     trimText(operator.Username, 120),
		StartedAt:        &now,
	}
	if err := uc.protectionBootstrapRepo.Create(ctx, job); err != nil {
		_ = uc.releaseOperationLock(ctx, lockKey, lockOwner)
		return nil, err
	}
	go uc.executeProtectionBootstrap(context.Background(), engine, job.ID, req, operator, lockKey, lockOwner)
	return uc.toProtectionBootstrapJobVO(job), nil
}

func (uc *UseCase) GetProtectionBootstrapJob(ctx context.Context, id uint) (*DatabaseProtectionBootstrapJobVO, error) {
	if uc.protectionBootstrapRepo == nil {
		return nil, fmt.Errorf("PITR 启用编排仓库未配置")
	}
	item, err := uc.protectionBootstrapRepo.GetByID(ctx, id)
	if err != nil {
		return nil, err
	}
	return uc.toProtectionBootstrapJobVO(item), nil
}

func (uc *UseCase) ListProtectionBootstrapJobs(ctx context.Context, req *DatabaseProtectionBootstrapJobListRequest) ([]*DatabaseProtectionBootstrapJobVO, int64, error) {
	if uc.protectionBootstrapRepo == nil {
		return nil, 0, fmt.Errorf("PITR 启用编排仓库未配置")
	}
	items, total, err := uc.protectionBootstrapRepo.List(ctx, req)
	if err != nil {
		return nil, 0, err
	}
	list := make([]*DatabaseProtectionBootstrapJobVO, 0, len(items))
	for _, item := range items {
		list = append(list, uc.toProtectionBootstrapJobVO(item))
	}
	return list, total, nil
}

func (uc *UseCase) executeProtectionBootstrap(ctx context.Context, engine string, jobID uint, req *DatabaseProtectionBootstrapRequest, operator QueryOperator, lockKey, lockOwner string) {
	if engine == DBTypePostgreSQL {
		uc.executePostgresProtectionBootstrap(ctx, jobID, req, operator, lockKey, lockOwner)
		return
	}
	uc.executeMySQLProtectionBootstrap(ctx, jobID, req, operator, lockKey, lockOwner)
}

func (uc *UseCase) executeMySQLProtectionBootstrap(ctx context.Context, jobID uint, req *DatabaseProtectionBootstrapRequest, operator QueryOperator, lockKey, lockOwner string) {
	defer uc.releaseOperationLock(context.Background(), lockKey, lockOwner)
	job, err := uc.protectionBootstrapRepo.GetByID(ctx, jobID)
	if err != nil || job == nil {
		return
	}
	uc.updateProtectionBootstrapStatus(ctx, job, DatabaseProtectionBootstrapStatusRunning, DatabaseProtectionBootstrapStepPrecheck, "")

	wizardReq := protectionBootstrapWizardRequest(req, false)
	uc.updateProtectionBootstrapStep(ctx, job, DatabaseProtectionBootstrapStepPrecheck, DatabaseRunnerJobStatusRunning, "检测源库、Runner、binlog 和归档流", "", 0, true)
	preview, err := uc.PreviewMySQLPITRWizard(ctx, wizardReq)
	if err != nil {
		uc.failProtectionBootstrap(ctx, job, DatabaseProtectionBootstrapStepPrecheck, err)
		return
	}
	if !preview.CanApply {
		uc.blockProtectionBootstrap(ctx, job, DatabaseProtectionBootstrapStepPrecheck, strings.Join(preview.BlockingReasons, "；"))
		return
	}
	uc.updateProtectionBootstrapStep(ctx, job, DatabaseProtectionBootstrapStepPrecheck, DatabaseRunnerJobStatusSuccess, "预检通过，可以启用 PITR", "", 0, false)

	uc.updateProtectionBootstrapStep(ctx, job, DatabaseProtectionBootstrapStepApplyPolicy, DatabaseRunnerJobStatusRunning, "创建或复用备份策略和 binlog polling 归档流", "", 0, true)
	applyReq := protectionBootstrapWizardRequest(req, false)
	applyRes, err := uc.ApplyMySQLPITRWizard(ctx, applyReq, operator)
	if err != nil {
		uc.failProtectionBootstrap(ctx, job, DatabaseProtectionBootstrapStepApplyPolicy, err)
		return
	}
	if applyRes.BackupPolicy != nil {
		job.PolicyID = applyRes.BackupPolicy.ID
	}
	if applyRes.LogArchiveStream != nil {
		job.LogArchiveStreamID = applyRes.LogArchiveStream.ID
	}
	job.RunnerHostID = applyRes.RunnerHostID
	_ = uc.protectionBootstrapRepo.Update(ctx, job)
	uc.updateProtectionBootstrapStep(ctx, job, DatabaseProtectionBootstrapStepApplyPolicy, DatabaseRunnerJobStatusSuccess, "备份策略和归档流已就绪，归档流已启动", "backup_policy", job.PolicyID, false)

	if boolDefault(req.RunFullNow, true) {
		if job.PolicyID == 0 {
			uc.failProtectionBootstrap(ctx, job, DatabaseProtectionBootstrapStepRunFull, fmt.Errorf("备份策略未创建成功"))
			return
		}
		uc.updateProtectionBootstrapStep(ctx, job, DatabaseProtectionBootstrapStepRunFull, DatabaseRunnerJobStatusRunning, "下发首次 Full 备份并等待完成", "backup_policy", job.PolicyID, true)
		fullRun, err := uc.RunBackupPolicyFull(ctx, job.PolicyID, operator)
		if err != nil {
			uc.failProtectionBootstrap(ctx, job, DatabaseProtectionBootstrapStepRunFull, err)
			return
		}
		job.FullRunnerJobID = fullRun.RunnerJobID
		_ = uc.protectionBootstrapRepo.Update(ctx, job)
		fullJob, err := uc.waitRunnerJobTerminal(ctx, fullRun.RunnerJobID, protectionBootstrapWaitTimeout(req, 6*time.Hour))
		if err != nil {
			uc.failProtectionBootstrap(ctx, job, DatabaseProtectionBootstrapStepRunFull, err)
			return
		}
		if fullJob.Status != DatabaseRunnerJobStatusSuccess {
			uc.failProtectionBootstrap(ctx, job, DatabaseProtectionBootstrapStepRunFull, fmt.Errorf("%s", firstNonEmpty(fullJob.ErrorMessage, "首次 Full 备份失败")))
			return
		}
		uc.updateProtectionBootstrapStep(ctx, job, DatabaseProtectionBootstrapStepRunFull, DatabaseRunnerJobStatusSuccess, "首次 Full 备份完成，物理基线已建立", "runner_job", fullRun.RunnerJobID, false)
	} else {
		uc.updateProtectionBootstrapStep(ctx, job, DatabaseProtectionBootstrapStepRunFull, "skipped", "已按请求跳过首次 Full", "", 0, false)
	}

	if job.LogArchiveStreamID > 0 && job.RunnerHostID > 0 {
		uc.updateProtectionBootstrapStep(ctx, job, DatabaseProtectionBootstrapStepCatchUpBinlog, DatabaseRunnerJobStatusRunning, "追平已完成 binlog，默认不包含当前活跃文件", "log_archive_stream", job.LogArchiveStreamID, true)
		catchUp, err := uc.RunLogArchiveCatchUp(ctx, job.LogArchiveStreamID, &DatabaseRunLogArchiveCatchUpRequest{
			RunnerHostID:   job.RunnerHostID,
			MaxFiles:       20,
			IncludeCurrent: false,
		}, operator)
		if err != nil {
			message := err.Error()
			if strings.Contains(message, "没有需要追平") {
				uc.updateProtectionBootstrapStep(ctx, job, DatabaseProtectionBootstrapStepCatchUpBinlog, DatabaseRunnerJobStatusSuccess, "当前没有已完成 binlog 需要追平；等待轮转或执行 FLUSH BINARY LOGS 后可再次追平", "log_archive_stream", job.LogArchiveStreamID, false)
			} else if isMySQLBinlogPurgeGapMessage(message) {
				uc.blockProtectionBootstrap(ctx, job, DatabaseProtectionBootstrapStepCatchUpBinlog, "源库已不再保留所需 binlog，当前恢复点无法证明可恢复；请重新做 full backup")
				return
			} else {
				uc.failProtectionBootstrap(ctx, job, DatabaseProtectionBootstrapStepCatchUpBinlog, err)
				return
			}
		} else {
			job.CatchUpRunnerJobID = catchUp.ID
			_ = uc.protectionBootstrapRepo.Update(ctx, job)
			catchUpJob, waitErr := uc.waitRunnerJobTerminal(ctx, catchUp.ID, protectionBootstrapWaitTimeout(req, 2*time.Hour))
			if waitErr != nil {
				uc.failProtectionBootstrap(ctx, job, DatabaseProtectionBootstrapStepCatchUpBinlog, waitErr)
				return
			}
			if catchUpJob.Status != DatabaseRunnerJobStatusSuccess {
				uc.failProtectionBootstrap(ctx, job, DatabaseProtectionBootstrapStepCatchUpBinlog, fmt.Errorf("%s", firstNonEmpty(catchUpJob.ErrorMessage, "binlog 追平失败")))
				return
			}
			uc.updateProtectionBootstrapStep(ctx, job, DatabaseProtectionBootstrapStepCatchUpBinlog, DatabaseRunnerJobStatusSuccess, "binlog 追平完成", "runner_job", catchUp.ID, false)
		}
	} else {
		uc.updateProtectionBootstrapStep(ctx, job, DatabaseProtectionBootstrapStepCatchUpBinlog, "skipped", "未获取到归档流或 Runner，跳过追平", "", 0, false)
	}

	var plan *DatabaseRestorePlanVO
	if boolDefault(req.GenerateRestorePlan, true) {
		uc.updateProtectionBootstrapStep(ctx, job, DatabaseProtectionBootstrapStepRestorePlan, DatabaseRunnerJobStatusRunning, "生成最近已归档日志覆盖的恢复计划", "", 0, true)
		targetValue := strings.TrimSpace(req.RestoreTargetValue)
		profile, _ := uc.GetProtectionProfile(ctx, fmt.Sprintf("%s%d", protectionProfileIDPrefix, req.InstanceID))
		if targetValue == "" {
			targetValue = uc.latestFinalizedLogEventTime(ctx, req.InstanceID, job.LogArchiveStreamID, DatabaseArchiveTypeBinlog)
		}
		if targetValue == "" && profile != nil {
			targetValue = firstNonEmpty(profile.RecoverableUntil, profile.LastLogArchiveAt, profile.LastIncrementalAt, profile.LastFullAt)
		}
		if targetValue == "" {
			targetValue = time.Now().Format("2006-01-02 15:04:05")
		}
		plan, err = uc.CreateRestorePlan(ctx, &DatabaseRestorePlanRequest{
			SourceInstanceID:       req.InstanceID,
			RestoreMode:            "isolated_restore",
			RestoreTargetType:      "time",
			RestoreTargetValue:     targetValue,
			RestoreTargetInclusive: true,
		}, operator)
		if err != nil {
			uc.failProtectionBootstrap(ctx, job, DatabaseProtectionBootstrapStepRestorePlan, err)
			return
		}
		job.RestorePlanID = plan.ID
		_ = uc.protectionBootstrapRepo.Update(ctx, job)
		if plan.ValidationStatus != DatabasePlanValidationPassed {
			uc.blockProtectionBootstrap(ctx, job, DatabaseProtectionBootstrapStepRestorePlan, firstNonEmpty(plan.Message, plan.ValidationStatusText, "恢复计划预校验未通过"))
			return
		}
		uc.updateProtectionBootstrapStep(ctx, job, DatabaseProtectionBootstrapStepRestorePlan, DatabaseRunnerJobStatusSuccess, fmt.Sprintf("恢复计划已生成并通过预校验，目标时间 %s", plan.RestoreTargetValue), "restore_plan", plan.ID, false)
	} else {
		uc.updateProtectionBootstrapStep(ctx, job, DatabaseProtectionBootstrapStepRestorePlan, "skipped", "已按请求跳过恢复计划生成", "", 0, false)
	}

	uc.updateProtectionBootstrapStep(ctx, job, DatabaseProtectionBootstrapStepProfile, DatabaseRunnerJobStatusRunning, "刷新保护概览和可恢复窗口", "", 0, true)
	profile, _ := uc.GetProtectionProfile(ctx, fmt.Sprintf("%s%d", protectionProfileIDPrefix, req.InstanceID))
	resultJSON, _ := json.Marshal(map[string]any{
		"profile":     profile,
		"restorePlan": plan,
	})
	job.ResultJSON = trimText(string(resultJSON), 40000)
	uc.updateProtectionBootstrapStep(ctx, job, DatabaseProtectionBootstrapStepProfile, DatabaseRunnerJobStatusSuccess, "PITR 启用完成，保护概览已可展示可恢复窗口", "", 0, false)
	uc.updateProtectionBootstrapStatus(ctx, job, DatabaseProtectionBootstrapStatusReady, DatabaseProtectionBootstrapStepProfile, "")
}

func (uc *UseCase) executePostgresProtectionBootstrap(ctx context.Context, jobID uint, req *DatabaseProtectionBootstrapRequest, operator QueryOperator, lockKey, lockOwner string) {
	defer uc.releaseOperationLock(context.Background(), lockKey, lockOwner)
	job, err := uc.protectionBootstrapRepo.GetByID(ctx, jobID)
	if err != nil || job == nil {
		return
	}
	uc.updateProtectionBootstrapStatus(ctx, job, DatabaseProtectionBootstrapStatusRunning, DatabaseProtectionBootstrapStepPrecheck, "")

	wizardReq := postgresProtectionBootstrapWizardRequest(req, false)
	uc.updateProtectionBootstrapStep(ctx, job, DatabaseProtectionBootstrapStepPrecheck, DatabaseRunnerJobStatusRunning, "检测源库、Runner、Barman 工具和 WAL 链路", "", 0, true)
	preview, err := uc.PreviewPostgresBarmanPITRWizard(ctx, wizardReq)
	if err != nil {
		uc.failProtectionBootstrap(ctx, job, DatabaseProtectionBootstrapStepPrecheck, err)
		return
	}
	if !preview.CanApply {
		uc.blockProtectionBootstrap(ctx, job, DatabaseProtectionBootstrapStepPrecheck, strings.Join(preview.BlockingReasons, "；"))
		return
	}
	uc.updateProtectionBootstrapStep(ctx, job, DatabaseProtectionBootstrapStepPrecheck, DatabaseRunnerJobStatusSuccess, "预检通过，可以启用 PostgreSQL Barman PITR", "", 0, false)

	uc.updateProtectionBootstrapStep(ctx, job, DatabaseProtectionBootstrapStepApplyPolicy, DatabaseRunnerJobStatusRunning, "创建或复用 Barman Server 配置", "", 0, true)
	resolved, err := uc.resolvePostgresBarmanPITRWizard(ctx, wizardReq)
	if err != nil {
		uc.failProtectionBootstrap(ctx, job, DatabaseProtectionBootstrapStepApplyPolicy, err)
		return
	}
	if len(resolved.BlockingReasons) > 0 {
		uc.blockProtectionBootstrap(ctx, job, DatabaseProtectionBootstrapStepApplyPolicy, strings.Join(resolved.BlockingReasons, "；"))
		return
	}
	serverVO, err := uc.applyPostgresBarmanWizardServer(ctx, resolved)
	if err != nil {
		uc.failProtectionBootstrap(ctx, job, DatabaseProtectionBootstrapStepApplyPolicy, err)
		return
	}
	if serverVO != nil {
		job.PolicyID = serverVO.ID
		job.RunnerHostID = serverVO.RunnerHostID
	}
	if job.PolicyID == 0 {
		uc.failProtectionBootstrap(ctx, job, DatabaseProtectionBootstrapStepApplyPolicy, fmt.Errorf("Barman Server 未创建成功"))
		return
	}
	_ = uc.protectionBootstrapRepo.Update(ctx, job)
	uc.updateProtectionBootstrapStep(ctx, job, DatabaseProtectionBootstrapStepApplyPolicy, DatabaseRunnerJobStatusSuccess, "Barman Server 已就绪", "barman_server", job.PolicyID, false)

	if boolDefault(req.RunFullNow, true) {
		uc.updateProtectionBootstrapStep(ctx, job, DatabaseProtectionBootstrapStepRunFull, DatabaseRunnerJobStatusRunning, "下发首次 Barman base backup 并等待完成", "barman_server", job.PolicyID, true)
		backupJob, err := uc.BackupBarmanServer(ctx, job.PolicyID, operator)
		if err != nil {
			uc.failProtectionBootstrap(ctx, job, DatabaseProtectionBootstrapStepRunFull, err)
			return
		}
		job.FullRunnerJobID = backupJob.ID
		_ = uc.protectionBootstrapRepo.Update(ctx, job)
		finishedJob, err := uc.waitRunnerJobTerminal(ctx, backupJob.ID, protectionBootstrapWaitTimeout(req, 6*time.Hour))
		if err != nil {
			uc.failProtectionBootstrap(ctx, job, DatabaseProtectionBootstrapStepRunFull, err)
			return
		}
		if finishedJob.Status != DatabaseRunnerJobStatusSuccess {
			uc.failProtectionBootstrap(ctx, job, DatabaseProtectionBootstrapStepRunFull, fmt.Errorf("%s", firstNonEmpty(finishedJob.ErrorMessage, "Barman base backup 失败")))
			return
		}
		uc.updateProtectionBootstrapStep(ctx, job, DatabaseProtectionBootstrapStepRunFull, DatabaseRunnerJobStatusSuccess, "首次 Barman base backup 完成", "runner_job", backupJob.ID, false)
	} else {
		uc.updateProtectionBootstrapStep(ctx, job, DatabaseProtectionBootstrapStepRunFull, "skipped", "已按请求跳过首次 Barman base backup", "", 0, false)
	}

	uc.updateProtectionBootstrapStep(ctx, job, DatabaseProtectionBootstrapStepSyncBarmanCatalog, DatabaseRunnerJobStatusRunning, "同步 Barman catalog 到备份记录", "barman_server", job.PolicyID, true)
	catalogJob, err := uc.SyncBarmanCatalog(ctx, job.PolicyID, operator)
	if err != nil {
		uc.failProtectionBootstrap(ctx, job, DatabaseProtectionBootstrapStepSyncBarmanCatalog, err)
		return
	}
	finishedCatalogJob, err := uc.waitRunnerJobTerminal(ctx, catalogJob.ID, protectionBootstrapWaitTimeout(req, 2*time.Hour))
	if err != nil {
		uc.failProtectionBootstrap(ctx, job, DatabaseProtectionBootstrapStepSyncBarmanCatalog, err)
		return
	}
	if finishedCatalogJob.Status != DatabaseRunnerJobStatusSuccess {
		uc.failProtectionBootstrap(ctx, job, DatabaseProtectionBootstrapStepSyncBarmanCatalog, fmt.Errorf("%s", firstNonEmpty(finishedCatalogJob.ErrorMessage, "Barman catalog 同步失败")))
		return
	}
	uc.updateProtectionBootstrapStep(ctx, job, DatabaseProtectionBootstrapStepSyncBarmanCatalog, DatabaseRunnerJobStatusSuccess, "Barman catalog 已同步", "runner_job", catalogJob.ID, false)

	uc.updateProtectionBootstrapStep(ctx, job, DatabaseProtectionBootstrapStepSyncWAL, DatabaseRunnerJobStatusRunning, "同步 Barman WAL catalog 并建立 WAL 归档流", "barman_server", job.PolicyID, true)
	walJob, err := uc.SyncBarmanWAL(ctx, job.PolicyID, operator)
	if err != nil {
		uc.failProtectionBootstrap(ctx, job, DatabaseProtectionBootstrapStepSyncWAL, err)
		return
	}
	job.CatchUpRunnerJobID = walJob.ID
	if stream := uc.findPostgresBarmanWizardStream(ctx, req.InstanceID, job.PolicyID); stream != nil {
		job.LogArchiveStreamID = stream.ID
	}
	_ = uc.protectionBootstrapRepo.Update(ctx, job)
	finishedWALJob, err := uc.waitRunnerJobTerminal(ctx, walJob.ID, protectionBootstrapWaitTimeout(req, 2*time.Hour))
	if err != nil {
		uc.failProtectionBootstrap(ctx, job, DatabaseProtectionBootstrapStepSyncWAL, err)
		return
	}
	if finishedWALJob.Status != DatabaseRunnerJobStatusSuccess {
		uc.failProtectionBootstrap(ctx, job, DatabaseProtectionBootstrapStepSyncWAL, fmt.Errorf("%s", firstNonEmpty(finishedWALJob.ErrorMessage, "Barman WAL 同步失败")))
		return
	}
	if stream := uc.findPostgresBarmanWizardStream(ctx, req.InstanceID, job.PolicyID); stream != nil {
		job.LogArchiveStreamID = stream.ID
		_ = uc.protectionBootstrapRepo.Update(ctx, job)
	}
	uc.updateProtectionBootstrapStep(ctx, job, DatabaseProtectionBootstrapStepSyncWAL, DatabaseRunnerJobStatusSuccess, "Barman WAL catalog 已同步", "runner_job", walJob.ID, false)

	uc.updateProtectionBootstrapStep(ctx, job, DatabaseProtectionBootstrapStepBarmanCheck, DatabaseRunnerJobStatusRunning, "执行 Barman check 校验 Server 状态", "barman_server", job.PolicyID, true)
	checkJob, err := uc.CheckBarmanServer(ctx, job.PolicyID, operator)
	if err != nil {
		uc.failProtectionBootstrap(ctx, job, DatabaseProtectionBootstrapStepBarmanCheck, err)
		return
	}
	finishedCheckJob, err := uc.waitRunnerJobTerminal(ctx, checkJob.ID, protectionBootstrapWaitTimeout(req, 2*time.Hour))
	if err != nil {
		uc.failProtectionBootstrap(ctx, job, DatabaseProtectionBootstrapStepBarmanCheck, err)
		return
	}
	if finishedCheckJob.Status != DatabaseRunnerJobStatusSuccess {
		uc.failProtectionBootstrap(ctx, job, DatabaseProtectionBootstrapStepBarmanCheck, fmt.Errorf("%s", firstNonEmpty(finishedCheckJob.ErrorMessage, "Barman check 失败")))
		return
	}
	uc.updateProtectionBootstrapStep(ctx, job, DatabaseProtectionBootstrapStepBarmanCheck, DatabaseRunnerJobStatusSuccess, "Barman check 通过", "runner_job", checkJob.ID, false)

	var plan *DatabaseRestorePlanVO
	if boolDefault(req.GenerateRestorePlan, true) {
		uc.updateProtectionBootstrapStep(ctx, job, DatabaseProtectionBootstrapStepRestorePlan, DatabaseRunnerJobStatusRunning, "生成最近已归档 WAL 覆盖的恢复计划", "", 0, true)
		targetValue := strings.TrimSpace(req.RestoreTargetValue)
		profile, _ := uc.GetProtectionProfile(ctx, fmt.Sprintf("%s%d", protectionProfileIDPrefix, req.InstanceID))
		if targetValue == "" {
			targetValue = uc.latestFinalizedLogEventTime(ctx, req.InstanceID, job.LogArchiveStreamID, DatabaseArchiveTypeWAL)
		}
		if targetValue == "" && profile != nil {
			targetValue = firstNonEmpty(profile.RecoverableUntil, profile.LastLogArchiveAt, profile.LastFullAt)
		}
		if targetValue == "" {
			targetValue = time.Now().Format("2006-01-02 15:04:05")
		}
		plan, err = uc.CreateRestorePlan(ctx, &DatabaseRestorePlanRequest{
			SourceInstanceID:       req.InstanceID,
			RestoreMode:            "isolated_restore",
			RestoreTargetType:      "time",
			RestoreTargetValue:     targetValue,
			RestoreTargetInclusive: true,
		}, operator)
		if err != nil {
			uc.failProtectionBootstrap(ctx, job, DatabaseProtectionBootstrapStepRestorePlan, err)
			return
		}
		job.RestorePlanID = plan.ID
		_ = uc.protectionBootstrapRepo.Update(ctx, job)
		if plan.ValidationStatus != DatabasePlanValidationPassed {
			uc.blockProtectionBootstrap(ctx, job, DatabaseProtectionBootstrapStepRestorePlan, firstNonEmpty(plan.Message, plan.ValidationStatusText, "PostgreSQL 恢复计划预校验未通过"))
			return
		}
		uc.updateProtectionBootstrapStep(ctx, job, DatabaseProtectionBootstrapStepRestorePlan, DatabaseRunnerJobStatusSuccess, fmt.Sprintf("恢复计划已生成并通过预校验，目标时间 %s", plan.RestoreTargetValue), "restore_plan", plan.ID, false)
	} else {
		uc.updateProtectionBootstrapStep(ctx, job, DatabaseProtectionBootstrapStepRestorePlan, "skipped", "已按请求跳过恢复计划生成", "", 0, false)
	}

	uc.updateProtectionBootstrapStep(ctx, job, DatabaseProtectionBootstrapStepProfile, DatabaseRunnerJobStatusRunning, "刷新保护概览和可恢复窗口", "", 0, true)
	profile, _ := uc.GetProtectionProfile(ctx, fmt.Sprintf("%s%d", protectionProfileIDPrefix, req.InstanceID))
	resultJSON, _ := json.Marshal(map[string]any{
		"profile":          profile,
		"restorePlan":      plan,
		"barmanServerId":   job.PolicyID,
		"logArchiveStream": job.LogArchiveStreamID,
	})
	job.ResultJSON = trimText(string(resultJSON), 40000)
	uc.updateProtectionBootstrapStep(ctx, job, DatabaseProtectionBootstrapStepProfile, DatabaseRunnerJobStatusSuccess, "PostgreSQL Barman PITR 启用完成，保护概览已可展示可恢复窗口", "", 0, false)
	uc.updateProtectionBootstrapStatus(ctx, job, DatabaseProtectionBootstrapStatusReady, DatabaseProtectionBootstrapStepProfile, "")
}

func (uc *UseCase) protectionBootstrapEngine(ctx context.Context, instanceID uint) (string, error) {
	if instanceID == 0 {
		return "", fmt.Errorf("请选择数据库实例")
	}
	if uc.instanceRepo == nil {
		return "", fmt.Errorf("数据库实例仓库未配置")
	}
	instance, err := uc.instanceRepo.GetByID(ctx, instanceID)
	if err != nil || instance == nil {
		return "", fmt.Errorf("数据库实例不存在")
	}
	engine := normalizeDBType(instance.DBType)
	switch engine {
	case DBTypeMySQL, DBTypeMariaDB, DBTypePostgreSQL:
		return engine, nil
	default:
		return "", fmt.Errorf("一键启用 PITR 暂不支持 %s", DBTypeText(instance.DBType))
	}
}

func (uc *UseCase) latestFinalizedLogEventTime(ctx context.Context, instanceID, streamID uint, archiveType string) string {
	if uc.logArchiveRepo == nil || instanceID == 0 || strings.TrimSpace(archiveType) == "" {
		return ""
	}
	req := &DatabaseLogArchiveListRequest{
		Page:        1,
		PageSize:    50,
		InstanceID:  instanceID,
		StreamID:    streamID,
		ArchiveType: archiveType,
		Status:      DatabaseLogArchiveStatusArchived,
	}
	items, _, err := uc.logArchiveRepo.List(ctx, req)
	if err != nil {
		return ""
	}
	var latest *time.Time
	for _, item := range items {
		if item == nil || item.LastEventTime == nil {
			continue
		}
		if latest == nil || item.LastEventTime.After(*latest) {
			value := *item.LastEventTime
			latest = &value
		}
	}
	if latest == nil {
		return ""
	}
	return latest.Format("2006-01-02 15:04:05")
}

func protectionBootstrapWizardRequest(req *DatabaseProtectionBootstrapRequest, runInitialFull bool) *DatabaseMySQLPITRWizardRequest {
	if req == nil {
		return &DatabaseMySQLPITRWizardRequest{}
	}
	runFull := runInitialFull
	archiveMode := strings.TrimSpace(req.BinlogArchiveMode)
	if archiveMode == "" {
		archiveMode = DatabaseArchiveModePolling
	}
	return &DatabaseMySQLPITRWizardRequest{
		InstanceID:                        req.InstanceID,
		SourceInstanceID:                  req.SourceInstanceID,
		SourceRole:                        req.SourceRole,
		RunnerHostID:                      req.RunnerHostID,
		StorageProfileID:                  req.StorageProfileID,
		SecretProfileID:                   req.SecretProfileID,
		TemplateKey:                       req.TemplateKey,
		PolicyName:                        req.PolicyName,
		BackupEngine:                      req.BackupEngine,
		ToolExecutionMode:                 req.ToolExecutionMode,
		ToolImage:                         req.ToolImage,
		ToolImageDigest:                   req.ToolImageDigest,
		ContainerDatadirPath:              req.ContainerDatadirPath,
		ContainerWorkdirPath:              req.ContainerWorkdirPath,
		ContainerNetworkMode:              req.ContainerNetworkMode,
		ContainerDatadirRO:                req.ContainerDatadirRO,
		ReuseLogArchiveStreamID:           req.ReuseLogArchiveStreamID,
		ReuseBackupPolicyID:               req.ReuseBackupPolicyID,
		FullSchedule:                      req.FullSchedule,
		IncrementalSchedule:               firstNonEmpty(req.IncrementalSchedule, "0 3 * * *"),
		RunInitialFullNow:                 &runFull,
		BinlogArchiveMode:                 archiveMode,
		BinlogRPOTargetSeconds:            intDefault(req.BinlogRPOTargetSeconds, 300),
		BinlogRetentionDays:               intDefault(req.BinlogRetentionDays, 45),
		SyntheticEnabled:                  boolPtr(boolDefault(req.SyntheticEnabled, true)),
		SyntheticAutoRun:                  req.SyntheticAutoRun,
		SyntheticTriggerAfterIncrementals: req.SyntheticTriggerAfterIncrementals,
		SyntheticMergeOldestIncrementals:  req.SyntheticMergeOldestIncrementals,
		SyntheticRequireRestoreProof:      req.SyntheticRequireRestoreProof,
		SyntheticNeverDeleteWithoutProof:  req.SyntheticNeverDeleteWithoutProof,
		SyntheticMarkSupersededAfterProof: req.SyntheticMarkSupersededAfterProof,
		SyntheticSupersededKeepDays:       req.SyntheticSupersededKeepDays,
		RestoreDrillRequired:              boolPtr(boolDefault(req.RestoreDrillRequired, true)),
		RetentionFullKeepMonths:           req.RetentionFullKeepMonths,
		RetentionIncrementalKeepDays:      req.RetentionIncrementalKeepDays,
		RetentionBinlogKeepDays:           req.RetentionBinlogKeepDays,
		RetentionNeverDeleteWithoutProof:  req.RetentionNeverDeleteWithoutProof,
		ArchiveConfigJSON:                 req.ArchiveConfigJSON,
		ExpectedMonthlyDataChangeGB:       req.ExpectedMonthlyDataChangeGB,
	}
}

func postgresProtectionBootstrapWizardRequest(req *DatabaseProtectionBootstrapRequest, runInitialBackup bool) *DatabasePostgresBarmanPITRWizardRequest {
	if req == nil {
		return &DatabasePostgresBarmanPITRWizardRequest{}
	}
	runCheck := true
	syncCatalog := true
	syncWAL := true
	runBackup := runInitialBackup
	streaming := boolDefault(req.StreamingArchiverEnabled, true)
	archiver := boolDefault(req.ArchiverEnabled, false)
	return &DatabasePostgresBarmanPITRWizardRequest{
		InstanceID:               req.InstanceID,
		RunnerHostID:             req.RunnerHostID,
		ReuseBarmanServerID:      req.ReuseBarmanServerID,
		Name:                     strings.TrimSpace(req.Name),
		BarmanServerName:         strings.TrimSpace(req.BarmanServerName),
		BarmanHome:               strings.TrimSpace(req.BarmanHome),
		ConfigPath:               strings.TrimSpace(req.ConfigPath),
		RetentionPolicy:          firstNonEmpty(strings.TrimSpace(req.RetentionPolicy), "RECOVERY WINDOW OF 30 DAYS"),
		BackupMethod:             firstNonEmpty(strings.TrimSpace(req.BackupMethod), "postgres"),
		StreamingArchiverEnabled: &streaming,
		ArchiverEnabled:          &archiver,
		SlotName:                 strings.TrimSpace(req.SlotName),
		ConfigJSON:               strings.TrimSpace(req.ConfigJSON),
		RunCheckNow:              &runCheck,
		SyncCatalogNow:           &syncCatalog,
		SyncWALNow:               &syncWAL,
		RunInitialBackupNow:      &runBackup,
		RepairMode:               true,
	}
}

func protectionBootstrapInitialSteps() []DatabaseProtectionBootstrapStepVO {
	return []DatabaseProtectionBootstrapStepVO{
		{Step: DatabaseProtectionBootstrapStepPrecheck, Label: "预检", Status: DatabaseProtectionBootstrapStatusPending, Message: "检测源库、Runner、binlog 和工具兼容性"},
		{Step: DatabaseProtectionBootstrapStepApplyPolicy, Label: "创建/复用策略", Status: DatabaseProtectionBootstrapStatusPending, Message: "创建或更新物理备份策略与 binlog 归档流"},
		{Step: DatabaseProtectionBootstrapStepRunFull, Label: "首次 Full", Status: DatabaseProtectionBootstrapStatusPending, Message: "执行首次全量备份建立物理基线"},
		{Step: DatabaseProtectionBootstrapStepCatchUpBinlog, Label: "追平 binlog", Status: DatabaseProtectionBootstrapStatusPending, Message: "归档已完成的 binlog 文件"},
		{Step: DatabaseProtectionBootstrapStepRestorePlan, Label: "恢复计划", Status: DatabaseProtectionBootstrapStatusPending, Message: "生成最新可恢复点的恢复计划"},
		{Step: DatabaseProtectionBootstrapStepProfile, Label: "保护概览", Status: DatabaseProtectionBootstrapStatusPending, Message: "刷新保护状态和可恢复窗口"},
	}
}

func postgresProtectionBootstrapInitialSteps(_ bool) []DatabaseProtectionBootstrapStepVO {
	return []DatabaseProtectionBootstrapStepVO{
		{Step: DatabaseProtectionBootstrapStepPrecheck, Label: "预检", Status: DatabaseProtectionBootstrapStatusPending, Message: "检测源库、Runner、Barman 工具和 WAL 链路"},
		{Step: DatabaseProtectionBootstrapStepApplyPolicy, Label: "创建/复用 Barman", Status: DatabaseProtectionBootstrapStatusPending, Message: "创建或更新 Barman Server 配置"},
		{Step: DatabaseProtectionBootstrapStepRunFull, Label: "首次 Base Backup", Status: DatabaseProtectionBootstrapStatusPending, Message: "执行首次 Barman base backup 建立物理基线"},
		{Step: DatabaseProtectionBootstrapStepSyncBarmanCatalog, Label: "同步 Catalog", Status: DatabaseProtectionBootstrapStatusPending, Message: "同步 Barman backup catalog 到备份记录"},
		{Step: DatabaseProtectionBootstrapStepSyncWAL, Label: "同步 WAL", Status: DatabaseProtectionBootstrapStatusPending, Message: "同步 Barman WAL catalog 并建立 WAL 归档流"},
		{Step: DatabaseProtectionBootstrapStepBarmanCheck, Label: "Barman check", Status: DatabaseProtectionBootstrapStatusPending, Message: "执行 Barman check 校验 Server 状态"},
		{Step: DatabaseProtectionBootstrapStepRestorePlan, Label: "恢复计划", Status: DatabaseProtectionBootstrapStatusPending, Message: "生成最新可恢复点的恢复计划"},
		{Step: DatabaseProtectionBootstrapStepProfile, Label: "保护概览", Status: DatabaseProtectionBootstrapStatusPending, Message: "刷新保护状态和可恢复窗口"},
	}
}

func (uc *UseCase) waitRunnerJobTerminal(ctx context.Context, id uint, timeout time.Duration) (*DatabaseRunnerJob, error) {
	if id == 0 {
		return nil, fmt.Errorf("Runner Job ID 不能为空")
	}
	if timeout <= 0 {
		timeout = 6 * time.Hour
	}
	deadline := time.Now().Add(timeout)
	for {
		job, err := uc.runnerJobRepo.GetByID(ctx, id)
		if err != nil {
			return nil, err
		}
		switch job.Status {
		case DatabaseRunnerJobStatusSuccess, DatabaseRunnerJobStatusFailed, DatabaseRunnerJobStatusCancelled:
			return job, nil
		}
		if time.Now().After(deadline) {
			return job, fmt.Errorf("等待 Runner Job #%d 超时，当前状态 %s", id, RunnerJobStatusText(job.Status))
		}
		select {
		case <-ctx.Done():
			return job, ctx.Err()
		case <-time.After(5 * time.Second):
		}
	}
}

func protectionBootstrapWaitTimeout(req *DatabaseProtectionBootstrapRequest, fallback time.Duration) time.Duration {
	if req == nil || req.WaitTimeoutSeconds <= 0 {
		return fallback
	}
	return time.Duration(req.WaitTimeoutSeconds) * time.Second
}

func (uc *UseCase) updateProtectionBootstrapStep(ctx context.Context, job *DatabaseProtectionBootstrapJob, step, status, message, resourceType string, resourceID uint, markStarted bool) {
	if job == nil || uc.protectionBootstrapRepo == nil {
		return
	}
	steps := protectionBootstrapStepsFromJSON(job.StepJSON)
	now := time.Now().Format("2006-01-02 15:04:05")
	for idx := range steps {
		if steps[idx].Step != step {
			continue
		}
		steps[idx].Status = status
		steps[idx].Message = trimText(message, 1000)
		steps[idx].ResourceType = resourceType
		steps[idx].ResourceID = resourceID
		if markStarted && steps[idx].StartedAt == "" {
			steps[idx].StartedAt = now
		}
		if status != DatabaseRunnerJobStatusRunning && status != DatabaseProtectionBootstrapStatusPending {
			steps[idx].FinishedAt = now
		}
		break
	}
	raw, _ := json.Marshal(steps)
	job.StepJSON = string(raw)
	job.CurrentStep = step
	if status == DatabaseRunnerJobStatusRunning {
		job.Status = DatabaseProtectionBootstrapStatusRunning
	}
	_ = uc.protectionBootstrapRepo.Update(ctx, job)
}

func (uc *UseCase) updateProtectionBootstrapStatus(ctx context.Context, job *DatabaseProtectionBootstrapJob, status, step, message string) {
	if job == nil || uc.protectionBootstrapRepo == nil {
		return
	}
	now := time.Now()
	job.Status = status
	job.CurrentStep = step
	job.ErrorMessage = trimText(message, 1000)
	if status == DatabaseProtectionBootstrapStatusReady || status == DatabaseProtectionBootstrapStatusFailed || status == DatabaseProtectionBootstrapStatusBlocked || status == DatabaseProtectionBootstrapStatusCanceled {
		job.FinishedAt = &now
		if job.StartedAt != nil {
			job.DurationMs = now.Sub(*job.StartedAt).Milliseconds()
		}
	}
	_ = uc.protectionBootstrapRepo.Update(ctx, job)
}

func (uc *UseCase) failProtectionBootstrap(ctx context.Context, job *DatabaseProtectionBootstrapJob, step string, err error) {
	message := "PITR 启用失败"
	if err != nil {
		message = err.Error()
	}
	uc.updateProtectionBootstrapStep(ctx, job, step, DatabaseRunnerJobStatusFailed, message, "", 0, false)
	uc.updateProtectionBootstrapStatus(ctx, job, DatabaseProtectionBootstrapStatusFailed, step, message)
}

func (uc *UseCase) blockProtectionBootstrap(ctx context.Context, job *DatabaseProtectionBootstrapJob, step, message string) {
	if strings.TrimSpace(message) == "" {
		message = "PITR 启用被预检阻断"
	}
	uc.updateProtectionBootstrapStep(ctx, job, step, DatabaseProtectionBootstrapStatusBlocked, message, "", 0, false)
	uc.updateProtectionBootstrapStatus(ctx, job, DatabaseProtectionBootstrapStatusBlocked, step, message)
}

func (uc *UseCase) toProtectionBootstrapJobVO(item *DatabaseProtectionBootstrapJob) *DatabaseProtectionBootstrapJobVO {
	if item == nil {
		return nil
	}
	return &DatabaseProtectionBootstrapJobVO{
		ID:                 item.ID,
		InstanceID:         item.InstanceID,
		SourceInstanceID:   item.SourceInstanceID,
		RunnerHostID:       item.RunnerHostID,
		PolicyID:           item.PolicyID,
		LogArchiveStreamID: item.LogArchiveStreamID,
		FullRunnerJobID:    item.FullRunnerJobID,
		CatchUpRunnerJobID: item.CatchUpRunnerJobID,
		RestorePlanID:      item.RestorePlanID,
		Status:             item.Status,
		StatusText:         protectionBootstrapStatusText(item.Status),
		CurrentStep:        item.CurrentStep,
		Steps:              protectionBootstrapStepsFromJSON(item.StepJSON),
		ResultJSON:         item.ResultJSON,
		ErrorMessage:       item.ErrorMessage,
		OperatorID:         item.OperatorID,
		OperatorName:       item.OperatorName,
		StartedAt:          formatTime(item.StartedAt),
		FinishedAt:         formatTime(item.FinishedAt),
		DurationMs:         item.DurationMs,
		CreatedAt:          formatTime(&item.CreatedAt),
		UpdatedAt:          formatTime(&item.UpdatedAt),
	}
}

func protectionBootstrapStepsFromJSON(raw string) []DatabaseProtectionBootstrapStepVO {
	var steps []DatabaseProtectionBootstrapStepVO
	if strings.TrimSpace(raw) != "" {
		_ = json.Unmarshal([]byte(raw), &steps)
	}
	if len(steps) == 0 {
		steps = protectionBootstrapInitialSteps()
	}
	return steps
}

func protectionBootstrapStatusText(status string) string {
	switch status {
	case DatabaseProtectionBootstrapStatusPending:
		return "待执行"
	case DatabaseProtectionBootstrapStatusRunning:
		return "执行中"
	case DatabaseProtectionBootstrapStatusReady:
		return "PITR 已启用"
	case DatabaseProtectionBootstrapStatusBlocked:
		return "被阻断"
	case DatabaseProtectionBootstrapStatusFailed:
		return "失败"
	case DatabaseProtectionBootstrapStatusCanceled:
		return "已取消"
	default:
		return firstNonEmpty(status, "未知")
	}
}

func boolPtr(value bool) *bool {
	return &value
}
