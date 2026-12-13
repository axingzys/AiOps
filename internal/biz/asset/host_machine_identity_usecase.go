package asset

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"

	"gorm.io/gorm"
)

func (uc *HostUseCase) SetMachineIdentityRepo(repo HostMachineIdentityRepo) {
	if uc != nil {
		uc.identityRepo = repo
	}
}

func (uc *AgentUseCase) SetMachineIdentityRepo(repo HostMachineIdentityRepo) {
	if uc != nil {
		uc.identityRepo = repo
	}
}

func (uc *VirtualizationUseCase) SetMachineIdentityRepo(repo HostMachineIdentityRepo) {
	if uc != nil {
		uc.identityRepo = repo
	}
}

func (uc *HostUseCase) recordInitialMachineIdentity(ctx context.Context, host *Host) {
	if uc == nil || uc.identityRepo == nil || host == nil || NormalizeHostMachineType(host.MachineType) == HostMachineTypeUnknown {
		return
	}
	observation := HostMachineIdentityObservation{
		MachineType:          host.MachineType,
		Source:               host.MachineTypeSource,
		Confidence:           host.MachineTypeConfidence,
		VirtualizationVendor: host.VirtualizationVendor,
		Evidence:             map[string]any{"reason": "创建主机时形成初始判定"},
		ObservedAt:           time.Now(),
	}
	decision := HostMachineIdentityDecision{Applied: true, Reason: "已保存初始判定"}
	_ = uc.identityRepo.CreateEvent(ctx, NewHostMachineIdentityEvent(host.ID, observation, decision, 0))
}

func (uc *HostUseCase) recordManualMachineIdentity(ctx context.Context, host *Host, operatorID uint, reason string) {
	if uc == nil || uc.identityRepo == nil || host == nil {
		return
	}
	machineType := NormalizeHostMachineType(host.MachineType)
	source := HostMachineTypeSourceManual
	confidence := 100
	if machineType == HostMachineTypeUnknown {
		source = HostMachineTypeSourceUnknown
		confidence = 0
	}
	observation := HostMachineIdentityObservation{
		MachineType: machineType,
		Source:      source,
		Confidence:  confidence,
		Evidence:    map[string]any{"reason": reason},
		ObservedAt:  time.Now(),
	}
	decision := HostMachineIdentityDecision{Applied: true, Reason: reason}
	_ = uc.identityRepo.CreateEvent(ctx, NewHostMachineIdentityEvent(host.ID, observation, decision, operatorID))
}

func (uc *HostUseCase) ObserveMachineIdentity(ctx context.Context, host *Host, observation HostMachineIdentityObservation, operatorID uint) (HostMachineIdentityDecision, error) {
	if uc == nil || host == nil {
		return HostMachineIdentityDecision{}, fmt.Errorf("主机不存在")
	}
	observation = normalizeMachineIdentityObservation(observation)
	decision := ApplyHostMachineIdentityObservation(host, observation)
	if err := uc.hostRepo.Update(ctx, host); err != nil {
		return decision, err
	}
	if uc.identityRepo != nil {
		if err := uc.identityRepo.CreateEvent(ctx, NewHostMachineIdentityEvent(host.ID, observation, decision, operatorID)); err != nil {
			return decision, err
		}
	}
	return decision, nil
}

func agentMachineIdentityObservation(identity AgentMachineIdentity, observedAt time.Time) HostMachineIdentityObservation {
	evidence := map[string]any{}
	if len(identity.Signals) > 0 {
		evidence["signals"] = identity.Signals
	}
	if strings.TrimSpace(identity.DetectorVersion) == "" && len(evidence) == 0 && strings.TrimSpace(identity.MachineType) == "" {
		evidence = nil
	}
	return normalizeMachineIdentityObservation(HostMachineIdentityObservation{
		MachineType:          identity.MachineType,
		Source:               HostMachineTypeSourceAgent,
		Confidence:           identity.Confidence,
		VirtualizationVendor: identity.VirtualizationVendor,
		DetectorVersion:      identity.DetectorVersion,
		Evidence:             evidence,
		ObservedAt:           observedAt,
	})
}

func (uc *HostUseCase) DetectMachineIdentity(ctx context.Context, hostID uint, operatorID uint) (*HostMachineIdentityVO, error) {
	host, err := uc.hostRepo.GetByID(ctx, hostID)
	if err != nil {
		return nil, fmt.Errorf("主机不存在")
	}

	observations, err := uc.machineIdentityCandidates(ctx, host)
	if err != nil {
		return nil, err
	}
	if len(observations) == 0 {
		observation := HostMachineIdentityObservation{
			MachineType: HostMachineTypeUnknown,
			Source:      HostMachineTypeSourceUnknown,
			Evidence:    map[string]any{"reason": "尚无 Agent、云平台或虚拟化平台的有效识别证据"},
			ObservedAt:  time.Now(),
		}
		decision, observeErr := uc.ObserveMachineIdentity(ctx, host, observation, operatorID)
		if observeErr != nil {
			return nil, observeErr
		}
		return HostMachineIdentityFromHost(host, &decision), nil
	}

	SortMachineIdentityObservations(observations)
	decision, err := uc.ObserveMachineIdentity(ctx, host, observations[0], operatorID)
	if err != nil {
		return nil, err
	}
	return HostMachineIdentityFromHost(host, &decision), nil
}

func (uc *HostUseCase) machineIdentityCandidates(ctx context.Context, host *Host) ([]HostMachineIdentityObservation, error) {
	observations := make([]HostMachineIdentityObservation, 0, 8)
	seen := make(map[string]struct{})
	appendObservation := func(observation HostMachineIdentityObservation) {
		observation = normalizeMachineIdentityObservation(observation)
		if observation.MachineType == HostMachineTypeUnknown || observation.Source == HostMachineTypeSourceManual || observation.Source == HostMachineTypeSourceUnknown {
			return
		}
		key := observation.Source + ":" + observation.MachineType
		if _, ok := seen[key]; ok {
			return
		}
		seen[key] = struct{}{}
		observations = append(observations, observation)
	}

	if uc.inventoryRepo != nil {
		inventory, inventoryErr := uc.inventoryRepo.GetByHostID(ctx, host.ID)
		if inventoryErr == nil && inventory != nil && strings.TrimSpace(inventory.MachineIdentityJSON) != "" {
			var identity AgentMachineIdentity
			if json.Unmarshal([]byte(inventory.MachineIdentityJSON), &identity) == nil {
				observedAt := inventory.UpdatedAt
				if inventory.CollectedAt != nil {
					observedAt = *inventory.CollectedAt
				}
				appendObservation(agentMachineIdentityObservation(identity, observedAt))
			}
		} else if inventoryErr != nil && !errors.Is(inventoryErr, gorm.ErrRecordNotFound) {
			return nil, fmt.Errorf("读取 Agent 识别证据失败: %w", inventoryErr)
		}
	}

	if uc.identityRepo != nil {
		events, listErr := uc.identityRepo.ListEvents(ctx, host.ID, 100)
		if listErr != nil {
			return nil, fmt.Errorf("读取识别历史失败: %w", listErr)
		}
		for _, event := range events {
			appendObservation(MachineIdentityObservationFromEvent(event))
		}
	}

	currentSource := NormalizeHostMachineTypeSource(host.MachineTypeSource)
	if currentSource != HostMachineTypeSourceManual && currentSource != HostMachineTypeSourceUnknown && NormalizeHostMachineType(host.MachineType) != HostMachineTypeUnknown {
		observedAt := host.UpdatedAt
		if host.MachineTypeDetectedAt != nil {
			observedAt = *host.MachineTypeDetectedAt
		}
		appendObservation(HostMachineIdentityObservation{
			MachineType:          host.MachineType,
			Source:               currentSource,
			Confidence:           host.MachineTypeConfidence,
			VirtualizationVendor: host.VirtualizationVendor,
			Evidence:             decodeMachineIdentityEvidenceDetails(host.MachineTypeEvidence),
			ObservedAt:           observedAt,
		})
	}

	if NormalizeHostSourceType(host.Type) == HostSourceTypeCloud {
		appendObservation(HostMachineIdentityObservation{
			MachineType: HostMachineTypeVirtual,
			Source:      HostMachineTypeSourceCloud,
			Confidence:  80,
			Evidence: map[string]any{
				"provider":   host.CloudProvider,
				"instanceId": host.CloudInstanceID,
				"reason":     "云实例基础元数据",
			},
			ObservedAt: time.Now(),
		})
	}
	return observations, nil
}

func (uc *HostUseCase) SetMachineIdentityLock(ctx context.Context, hostID uint, req *HostMachineIdentityLockRequest, operatorID uint) (*HostMachineIdentityVO, error) {
	if req == nil {
		return nil, fmt.Errorf("请求不能为空")
	}
	host, err := uc.hostRepo.GetByID(ctx, hostID)
	if err != nil {
		return nil, fmt.Errorf("主机不存在")
	}
	if !req.Locked {
		host.MachineType = HostMachineTypeUnknown
		host.MachineTypeSource = HostMachineTypeSourceUnknown
		host.MachineTypeLocked = false
		host.MachineTypeConfidence = 0
		host.MachineTypeDetectedAt = nil
		host.MachineTypeEvidence = ""
		host.MachineTypeConflict = false
		host.MachineTypeConflictMsg = ""
		host.VirtualizationVendor = ""
		if err := uc.hostRepo.Update(ctx, host); err != nil {
			return nil, err
		}
		uc.recordManualMachineIdentity(ctx, host, operatorID, "已恢复自动识别")
		return uc.DetectMachineIdentity(ctx, hostID, operatorID)
	}

	machineType := NormalizeHostMachineType(req.MachineType)
	if strings.TrimSpace(req.MachineType) == "" {
		machineType = NormalizeHostMachineType(host.MachineType)
	}
	if machineType == HostMachineTypeUnknown {
		return nil, fmt.Errorf("锁定前请选择物理机或虚拟机")
	}
	observation := HostMachineIdentityObservation{
		MachineType: machineType,
		Source:      HostMachineTypeSourceManual,
		Confidence:  100,
		Evidence:    map[string]any{"reason": "管理员人工确认并锁定"},
		ObservedAt:  time.Now(),
	}
	host.MachineTypeLocked = false
	decision := ApplyHostMachineIdentityObservation(host, observation)
	host.MachineTypeLocked = true
	if err := uc.hostRepo.Update(ctx, host); err != nil {
		return nil, err
	}
	if uc.identityRepo != nil {
		if err := uc.identityRepo.CreateEvent(ctx, NewHostMachineIdentityEvent(host.ID, observation, decision, operatorID)); err != nil {
			return nil, err
		}
	}
	return HostMachineIdentityFromHost(host, &decision), nil
}

func (uc *HostUseCase) ListMachineIdentityEvents(ctx context.Context, hostID uint, limit int) ([]*HostMachineIdentityEventVO, error) {
	if _, err := uc.hostRepo.GetByID(ctx, hostID); err != nil {
		return nil, fmt.Errorf("主机不存在")
	}
	if uc.identityRepo == nil {
		return []*HostMachineIdentityEventVO{}, nil
	}
	events, err := uc.identityRepo.ListEvents(ctx, hostID, limit)
	if err != nil {
		return nil, err
	}
	result := make([]*HostMachineIdentityEventVO, 0, len(events))
	for _, event := range events {
		result = append(result, HostMachineIdentityEventToVO(event))
	}
	return result, nil
}

func (uc *HostUseCase) BatchDetectMachineIdentity(ctx context.Context, hostIDs []uint, operatorID uint) *HostMachineIdentityBatchResult {
	result := &HostMachineIdentityBatchResult{Results: make([]*HostMachineIdentityVO, 0, len(hostIDs))}
	seen := make(map[uint]struct{}, len(hostIDs))
	for _, hostID := range hostIDs {
		if hostID == 0 {
			continue
		}
		if _, ok := seen[hostID]; ok {
			continue
		}
		seen[hostID] = struct{}{}
		result.Total++
		if result.Total > 500 {
			result.Failed++
			result.Errors = append(result.Errors, "单次最多识别 500 台主机")
			break
		}
		item, err := uc.DetectMachineIdentity(ctx, hostID, operatorID)
		if err != nil {
			result.Failed++
			result.Errors = append(result.Errors, fmt.Sprintf("主机 %d：%v", hostID, err))
			continue
		}
		result.Results = append(result.Results, item)
		if item.Conflict {
			result.Conflicts++
		}
		if item.MachineType == HostMachineTypeUnknown {
			result.Unknown++
		} else {
			result.Detected++
		}
	}
	return result
}
