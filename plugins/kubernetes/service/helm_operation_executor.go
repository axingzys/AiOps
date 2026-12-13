package service

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"time"

	"github.com/ydcloud-dy/opshub/plugins/kubernetes/model"
)

type helmOperationPlanReference struct {
	PlanID     string `json:"planId"`
	PlanDigest string `json:"planDigest"`
}

type helmOperationExecutor struct{ plans *HelmPlanService }

func RegisterHelmOperationExecutors(operations *ResourceOperationService, plans *HelmPlanService) error {
	for _, kind := range []string{"helm.install", "helm.upgrade", "helm.rollback"} {
		if err := operations.Register(kind, ClusterGovernanceExecute, &helmOperationExecutor{plans: plans}); err != nil {
			return err
		}
	}
	return nil
}

func (e *helmOperationExecutor) loadRequest(ctx context.Context, request ResourceOperationRequest) (*model.HelmReleasePlan, helmPlanMaterial, error) {
	var reference helmOperationPlanReference
	decoder := json.NewDecoder(bytes.NewReader(request.Payload))
	decoder.DisallowUnknownFields()
	if decoder.Decode(&reference) != nil || decoder.Decode(new(interface{})) != io.EOF {
		return nil, helmPlanMaterial{}, ErrHelmPlanRejected
	}
	plan, material, err := e.plans.load(ctx, request.ActorID, request.Target.ClusterID, reference.PlanID)
	if err != nil {
		return nil, helmPlanMaterial{}, err
	}
	if reference.PlanDigest != plan.Digest || request.Kind != "helm."+plan.Action || request.Target.APIGroup != "helm.sh" || request.Target.Resource != "releases" || request.Target.Kind != "HelmRelease" || request.Target.Version != "v3" || request.Target.Namespace != plan.Namespace || request.Target.Name != plan.ReleaseName || request.Target.UID != material.Baseline.UID || request.Target.ResourceVersion != material.Baseline.ResourceVersion {
		return nil, helmPlanMaterial{}, ErrHelmPlanRejected
	}
	return plan, material, nil
}

func (e *helmOperationExecutor) Authorize(ctx context.Context, request ResourceOperationRequest) error {
	plan, material, err := e.loadRequest(ctx, request)
	if err != nil {
		return err
	}
	config, err := e.plans.resolveConfig(ctx, plan.ClusterID, request.ActorID)
	if err != nil {
		return err
	}
	return e.plans.runtime.Authorize(ctx, config, plan.Namespace, material)
}

func (e *helmOperationExecutor) Validate(ctx context.Context, request ResourceOperationRequest) error {
	plan, material, err := e.loadRequest(ctx, request)
	if err != nil {
		return err
	}
	if !plan.ExpiresAt.After(time.Now()) || plan.SubmissionKey != "" && plan.SubmissionKey != request.IdempotencyKey {
		return ErrHelmPlanRejected
	}
	config, err := e.plans.resolveConfig(ctx, plan.ClusterID, request.ActorID)
	if err != nil {
		return err
	}
	if err := e.plans.runtime.Recheck(ctx, helmReadOnlyConfig(ctx, config, plan.Namespace), plan, material); err != nil {
		return err
	}
	if plan.SubmissionKey == "" {
		result := e.plans.db.WithContext(ctx).Model(&model.HelmReleasePlan{}).Where("id = ? AND submission_key = ''", plan.ID).Update("submission_key", request.IdempotencyKey)
		if result.Error != nil {
			return ErrHelmPlanRejected
		}
		if result.RowsAffected != 1 {
			var count int64
			if err := e.plans.db.WithContext(ctx).Model(&model.HelmReleasePlan{}).Where("id = ? AND submission_key = ?", plan.ID, request.IdempotencyKey).Count(&count).Error; err != nil || count != 1 {
				return ErrHelmPlanRejected
			}
		}
	}
	return nil
}

func (e *helmOperationExecutor) Execute(ctx context.Context, execution *ResourceOperationExecution) (json.RawMessage, error) {
	request := ResourceOperationRequest{ActorID: execution.Operation.ActorID, Kind: execution.Operation.Kind, Target: execution.Target, IdempotencyKey: execution.Operation.IdempotencyKey, Payload: execution.Payload}
	plan, material, err := e.loadRequest(ctx, request)
	if err != nil || !plan.ExpiresAt.After(time.Now()) {
		return nil, ResourceOperationSafeFailure("helm_plan_expired", "计划失效，未执行变更，请重新生成")
	}
	config, err := e.plans.resolveConfig(ctx, plan.ClusterID, request.ActorID)
	if err != nil {
		return nil, ResourceOperationSafeFailure("helm_access_revoked", "用户访问授权已失效，未执行变更")
	}
	if err := execution.Check(ctx); err != nil {
		return nil, ResourceOperationSafeFailure("helm_guard_rejected", "任务执行许可已失效，未执行变更")
	}
	if err := e.plans.runtime.Recheck(ctx, helmReadOnlyConfig(ctx, config, plan.Namespace), plan, material); err != nil {
		return nil, ResourceOperationSafeFailure("helm_baseline_changed", "目标资源或 Release 已变化，未执行变更，请重新生成计划")
	}
	if err := execution.Emit(ctx, "helm_preflight_verified", "已重新核验用户授权、计划和目标版本，即将执行 Helm 变更"); err != nil {
		return nil, ResourceOperationSafeFailure("helm_guard_rejected", "任务已停止，未执行变更")
	}
	return e.plans.runtime.Execute(ctx, config, plan, material, execution.Check)
}
