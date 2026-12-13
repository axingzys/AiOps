package asset

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/google/uuid"
	"github.com/ydcloud-dy/opshub/pkg/redact"
	"gorm.io/gorm"
)

type agentUpgradeOperationContextKey struct{}

func (uc *AgentUseCase) SetUpgradeRepo(repo AgentUpgradeRepo) { uc.upgradeRepo = repo }

func (uc *AgentUseCase) SetUpgradeAuthorization(check func(context.Context, uint, uint) bool) {
	uc.upgradeAuthorization = check
}

func (uc *AgentUseCase) SubmitSafeUpgrade(ctx context.Context, req *AgentSafeUpgradeRequest, accessibleHostIDs []uint, operatorID uint, baseURL string) (*AgentUpgradeBatchVO, error) {
	if uc.upgradeRepo == nil {
		return nil, fmt.Errorf("升级任务存储未初始化")
	}
	baseURL = resolveAgentBaseURL(baseURL)
	if len(baseURL) > 2048 {
		return nil, fmt.Errorf("OpsHub 回连地址过长")
	}
	if _, err := agentHealthCheckURL(baseURL); err != nil {
		return nil, fmt.Errorf("OpsHub 回连地址无效")
	}
	hostIDs := dedupeHostIDs(req.HostIDs)
	if len(req.HostIDs) > 0 && len(hostIDs) == 0 {
		return nil, fmt.Errorf("请选择有效主机")
	}
	if len(hostIDs) > 1000 {
		return nil, fmt.Errorf("单次最多升级 1000 台主机")
	}
	sort.Slice(hostIDs, func(i, j int) bool { return hostIDs[i] < hostIDs[j] })
	// Hash the requested scope, not mutable eligibility, so a retry after some
	// nodes finish still returns the original batch.
	payload, _ := json.Marshal([]any{hostIDs, baseURL, agentVersionCurrent})
	digest := sha256.Sum256(payload)
	requestID := strings.TrimSpace(req.RequestID)
	if requestID == "" {
		requestID = uuid.NewString()
	}
	if len(requestID) > 64 {
		return nil, fmt.Errorf("请求编号过长")
	}
	records, err := uc.agentRepo.ListGovernance(ctx, accessibleHostIDs)
	if err != nil {
		return nil, err
	}
	byID := make(map[uint]*AgentGovernanceRecord, len(records))
	for _, record := range records {
		if record == nil {
			continue
		}
		byID[record.HostID] = record
		if len(req.HostIDs) == 0 && record.AgentRecordID != 0 && agentVersionGovernanceStatus(firstNonEmpty([]string{record.AgentVersion, record.HostAgentVersion})) == AgentVersionStatusOutdated {
			hostIDs = append(hostIDs, record.HostID)
		}
	}
	if len(hostIDs) > 1000 {
		return nil, fmt.Errorf("单次最多升级 1000 台主机，请分批提交")
	}
	items := make([]*AgentUpgradeItem, 0, len(hostIDs))
	allowed := make(map[uint]bool, len(accessibleHostIDs))
	for _, id := range accessibleHostIDs {
		allowed[id] = true
	}
	for _, id := range hostIDs {
		// Recheck the permission scope here as well as in the HTTP handler.
		if accessibleHostIDs != nil && !allowed[id] {
			continue
		}
		hostName := fmt.Sprintf("主机 #%d", id)
		if record := byID[id]; record != nil {
			hostName = record.HostName
		}
		items = append(items, &AgentUpgradeItem{HostID: id, HostName: hostName, Owner: uuid.NewString(), Status: AgentUpgradePending, Stage: "queued", Message: "等待预检"})
	}
	batch, err := uc.upgradeRepo.CreateBatch(ctx, &AgentUpgradeBatch{OperatorID: operatorID, RequestID: requestID, RequestHash: hex.EncodeToString(digest[:]), CurrentVersion: agentVersionCurrent, BaseURL: baseURL}, items)
	if err != nil {
		return nil, err
	}
	return uc.GetSafeUpgrade(ctx, batch.ID, operatorID, accessibleHostIDs)
}

func (uc *AgentUseCase) GetSafeUpgrade(ctx context.Context, id, operatorID uint, accessibleHostIDs []uint) (*AgentUpgradeBatchVO, error) {
	batch, items, err := uc.upgradeRepo.GetBatch(ctx, id, operatorID)
	if err != nil {
		return nil, err
	}
	if accessibleHostIDs != nil {
		allowed := make(map[uint]bool, len(accessibleHostIDs))
		for _, id := range accessibleHostIDs {
			allowed[id] = true
		}
		visible := make([]*AgentUpgradeItem, 0, len(items))
		for _, item := range items {
			if allowed[item.HostID] {
				visible = append(visible, item)
			}
		}
		items = visible
	}
	return agentUpgradeBatchVO(batch, items), nil
}

func (uc *AgentUseCase) ListSafeUpgrades(ctx context.Context, operatorID uint, accessibleHostIDs []uint) ([]*AgentUpgradeBatchVO, error) {
	batches, err := uc.upgradeRepo.ListBatches(ctx, operatorID)
	if err != nil {
		return nil, err
	}
	result := make([]*AgentUpgradeBatchVO, 0, len(batches))
	for _, batch := range batches {
		vo, err := uc.GetSafeUpgrade(ctx, batch.ID, operatorID, accessibleHostIDs)
		if err != nil {
			return nil, err
		}
		if vo.Total == 0 {
			continue
		}
		vo.Items = nil
		result = append(result, vo)
	}
	return result, nil
}

func agentUpgradeBatchVO(batch *AgentUpgradeBatch, items []*AgentUpgradeItem) *AgentUpgradeBatchVO {
	vo := &AgentUpgradeBatchVO{ID: batch.ID, CurrentVersion: batch.CurrentVersion, CreatedAt: batch.CreatedAt, Total: len(items), Items: items}
	for _, item := range items {
		switch item.Status {
		case AgentUpgradePending:
			vo.Pending++
		case AgentUpgradeRunning:
			vo.Running++
		case AgentUpgradeSuccess:
			vo.Success++
		case AgentUpgradeFailed:
			vo.Failed++
		case AgentUpgradeSkipped:
			vo.Skipped++
		}
	}
	switch {
	case vo.Running > 0:
		vo.Status = AgentUpgradeRunning
	case vo.Pending > 0:
		vo.Status = AgentUpgradePending
	case vo.Failed > 0:
		vo.Status = AgentUpgradeFailed
	case vo.Success > 0:
		vo.Status = AgentUpgradeSuccess
	default:
		vo.Status = AgentUpgradeSkipped
	}
	return vo
}

// Workers poll persisted items, so pending work survives process restarts and
// request cancellation. ClaimNext uses row locking to support multiple servers.
func (uc *AgentUseCase) RunSafeUpgradeWorkers(ctx context.Context) {
	var workers sync.WaitGroup
	for i := 0; i < 4; i++ {
		workers.Add(1)
		go func() {
			defer workers.Done()
			for ctx.Err() == nil {
				worked, err := uc.RunSafeUpgradeWorkerOnce(ctx)
				if err != nil {
					log.Printf("Agent upgrade worker: %v", err)
				}
				if worked && err == nil {
					continue
				}
				select {
				case <-ctx.Done():
					return
				case <-time.After(2 * time.Second):
				}
			}
		}()
	}
	ticker := time.NewTicker(30 * time.Second)
	defer ticker.Stop()
	var nextSiteCleanup time.Time
	for {
		if uc.siteGatewayRepo != nil && time.Now().After(nextSiteCleanup) {
			if err := uc.PruneSiteGatewayTasks(ctx); err != nil && ctx.Err() == nil {
				log.Printf("Site gateway task cleanup: %v", err)
			}
			nextSiteCleanup = time.Now().Add(time.Hour)
		}
		if err := uc.upgradeRepo.RecoverInterrupted(ctx, time.Now().Add(-AgentOperationLeaseDuration)); err != nil && ctx.Err() == nil {
			log.Printf("Agent upgrade recovery: %v", err)
		}
		select {
		case <-ctx.Done():
			workers.Wait()
			return
		case <-ticker.C:
		}
	}
}

func (uc *AgentUseCase) RunSafeUpgradeWorkerOnce(ctx context.Context) (bool, error) {
	batch, item, err := uc.upgradeRepo.ClaimNext(ctx)
	if err != nil || item == nil {
		return false, err
	}
	return true, uc.runSafeUpgradeItem(ctx, batch, item)
}

func (uc *AgentUseCase) runSafeUpgradeItem(ctx context.Context, batch *AgentUpgradeBatch, item *AgentUpgradeItem) (resultErr error) {
	ctx, cancel := context.WithTimeout(ctx, AgentUpgradeExecutionTimeout)
	defer cancel()
	defer func() {
		if recovered := recover(); recovered != nil {
			log.Printf("Agent upgrade item %d panic: %s", item.ID, redact.MaskSensitive(fmt.Sprint(recovered)))
			item.Status, item.Stage, item.Message = AgentUpgradeFailed, "interrupted", "升级执行异常，请检查服务日志和主机状态"
		}
		if item.Status == AgentUpgradeRunning {
			item.Status = AgentUpgradeFailed
			if item.Message == "" {
				item.Message = "升级未完成，请检查主机状态后重试"
			}
		}
		now := time.Now()
		item.FinishedAt = &now
		item.Message = redact.MaskSensitive(item.Message)
		saveCtx, saveCancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer saveCancel()
		resultErr = errors.Join(resultErr, uc.upgradeRepo.UpdateItem(saveCtx, item))
	}()
	if batch.CurrentVersion != agentVersionCurrent {
		item.Status, item.Message = AgentUpgradeSkipped, "服务端目标版本已变化，请重新提交升级"
		return nil
	}
	if uc.upgradeAuthorization != nil && !uc.upgradeAuthorization(ctx, batch.OperatorID, item.HostID) {
		item.Status, item.Stage, item.Message = AgentUpgradeSkipped, "permission_revoked", "发起人已失去该主机的升级权限"
		return nil
	}
	preflight := uc.upgradePreflight
	if preflight == nil {
		preflight = uc.PrepareSafeUpgrade
	}
	checkCtx, checkCancel := context.WithTimeout(ctx, 30*time.Second)
	plan, err := preflight(checkCtx, []uint{item.HostID}, []uint{item.HostID}, batch.BaseURL)
	checkCancel()
	if err != nil {
		item.Status, item.Message = AgentUpgradeFailed, "预检失败: "+err.Error()
		return nil
	}
	if plan == nil || len(plan.EligibleHostIDs) == 0 {
		item.Status, item.Message = AgentUpgradeSkipped, "未通过升级预检"
		if plan != nil && len(plan.Skipped) > 0 {
			item.Message = plan.Skipped[0].Reason
		}
		return nil
	}
	if ctx.Err() != nil {
		item.Status, item.Message = AgentUpgradeFailed, "预检被中断: "+ctx.Err().Error()
		return nil
	}
	throughSite := false
	if uc.siteGatewayRepo != nil {
		host, _ := uc.hostRepo.GetByID(ctx, item.HostID)
		throughSite = host != nil && host.AgentSiteGatewayID != 0
	}
	if uc.upgradeAuthorization != nil && !uc.upgradeAuthorization(ctx, batch.OperatorID, item.HostID) {
		item.Status, item.Stage, item.Message = AgentUpgradeSkipped, "permission_revoked", "发起人已失去该主机的升级权限"
		return nil
	}
	item.Stage, item.Message = "upgrading", "预检通过，正在升级 Agent"
	if err := uc.upgradeRepo.UpdateItem(ctx, item); err != nil {
		item.Message = "保存升级进度失败: " + err.Error()
		return err
	}
	runner := uc.upgradeReinstall
	var siteCommandError error
	if runner == nil {
		progress := func(stage, message string) error {
			item.Stage, item.Message = stage, message
			return uc.upgradeRepo.UpdateItem(ctx, item)
		}
		if err := uc.upgradeInstalledAgent(ctx, item.HostID, batch.BaseURL, batch.CurrentVersion, progress); err != nil {
			if !throughSite {
				item.Status, item.Message = AgentUpgradeFailed, "升级失败: "+err.Error()
				return nil
			}
			siteCommandError = err
		}
	} else {
		// The injected runner uses the existing persistent host reservation.
		jobs, err := runner(context.WithValue(ctx, agentUpgradeOperationContextKey{}, true), []uint{item.HostID}, batch.OperatorID, batch.BaseURL)
		if err != nil {
			item.Status, item.Message = AgentUpgradeFailed, "升级失败: "+err.Error()
			return nil
		}
		if len(jobs) != 1 || jobs[0] == nil {
			item.Status, item.Message = AgentUpgradeFailed, "升级未返回主机执行结果"
			return nil
		}
		job := jobs[0]
		item.JobID = job.ID
		if job.Status == AgentJobStatusFailed {
			item.Status, item.Message = AgentUpgradeFailed, firstNonEmpty([]string{job.Error, job.Message, "升级失败"})
			return nil
		}
	}
	item.Stage, item.Message = "waiting_report", "安装命令已完成，等待目标版本心跳"
	if siteCommandError != nil {
		item.Message = "网关执行结果待核对，等待节点上报确认"
	}
	if err := uc.upgradeRepo.UpdateItem(ctx, item); err != nil {
		item.Message = "保存升级进度失败: " + err.Error()
		return err
	}
	verifyCtx, verifyCancel := context.WithTimeout(ctx, 2*time.Minute)
	defer verifyCancel()
	for {
		agent, err := uc.agentRepo.GetByHostID(verifyCtx, item.HostID)
		if err == nil && upgradeHasNewReport(agent, batch.CurrentVersion, item.StartedAt, throughSite) {
			item.Status, item.Stage, item.Message = AgentUpgradeSuccess, "completed", "升级成功，目标版本已上报"
			return nil
		}
		select {
		case <-verifyCtx.Done():
			item.Status, item.Message = AgentUpgradeFailed, "等待目标版本心跳超时或任务中断，请核实 Agent 服务状态"
			if siteCommandError != nil {
				item.Message = "网关升级未确认: " + siteCommandError.Error()
			}
			return nil
		case <-time.After(2 * time.Second):
		}
	}
}

func upgradeHasNewReport(agent *AssetAgent, version string, started *time.Time, throughSite bool) bool {
	if agent == nil || agent.Version != version || agent.Status != AgentStatusRunning || started == nil {
		return false
	}
	if throughSite {
		return agent.LastReportAt != nil && !agent.LastReportAt.Before(*started)
	}
	return hasAgentActivitySince(agent, *started)
}

func (uc *AgentUseCase) withAgentOperation(ctx context.Context, hostID uint, run func(context.Context) (*AgentJobVO, error)) (*AgentJobVO, error) {
	if uc.upgradeRepo == nil || ctx.Value(agentUpgradeOperationContextKey{}) == true {
		return run(ctx)
	}
	owner := uuid.NewString()
	if err := uc.upgradeRepo.AcquireHost(ctx, hostID, owner, time.Now().Add(AgentOperationLeaseDuration)); err != nil {
		// Uninstall also cleans orphan platform records after a host is deleted.
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return run(ctx)
		}
		return nil, err
	}
	defer func() {
		releaseCtx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		if err := uc.upgradeRepo.ReleaseHost(releaseCtx, hostID, owner); err != nil {
			log.Printf("Agent operation lock release for host %d: %v", hostID, err)
		}
	}()
	runCtx, cancel := context.WithTimeout(ctx, AgentUpgradeExecutionTimeout)
	defer cancel()
	return run(runCtx)
}
