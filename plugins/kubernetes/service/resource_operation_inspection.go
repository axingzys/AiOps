package service

import (
	"context"
	"encoding/json"
	"errors"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/ydcloud-dy/opshub/plugins/kubernetes/model"
	"gorm.io/gorm"
)

const ResourceOperationInspectionKind = "inspection.scan"

type resourceInspectionExecutor struct{ inspections *InspectionService }

func RegisterInspectionOperationExecutor(operations *ResourceOperationService, inspections *InspectionService) error {
	return operations.Register(ResourceOperationInspectionKind, ClusterGovernanceRead, &resourceInspectionExecutor{inspections})
}

func (e *resourceInspectionExecutor) Validate(_ context.Context, req ResourceOperationRequest) error {
	var options model.InspectionOptions
	if req.Target.Resource != "clusters" || req.Target.Name != strconv.FormatUint(uint64(req.Target.ClusterID), 10) || json.Unmarshal(req.Payload, &options) != nil {
		return ErrResourceOperationInvalid
	}
	return nil
}

func (e *resourceInspectionExecutor) Execute(ctx context.Context, execution *ResourceOperationExecution) (json.RawMessage, error) {
	if err := execution.Check(ctx); err != nil {
		return nil, err
	}
	var options model.InspectionOptions
	if json.Unmarshal(execution.Payload, &options) != nil {
		return nil, ResourceOperationSafeFailure("InvalidOptions", "巡检选项无效")
	}
	cluster, err := e.inspections.clusterService.GetCluster(ctx, execution.Target.ClusterID)
	if err != nil {
		return nil, ResourceOperationSafeFailure("ClusterUnavailable", "集群不可用")
	}
	inspection := &model.ClusterInspection{ClusterID: uint64(execution.Target.ClusterID), ClusterName: cluster.Name, Status: model.InspectionStatusRunning, UserID: uint64(execution.Operation.ActorID), StartTime: time.Now()}
	if err := e.inspections.db.WithContext(ctx).Create(inspection).Error; err != nil {
		return nil, err
	}
	if err := execution.Emit(ctx, "inspection-started", "已建立巡检报告，开始读取集群状态"); err != nil {
		e.inspections.updateInspectionFailed(inspection, err)
		return nil, err
	}
	if err := e.inspections.runInspection(ctx, inspection, options); err != nil {
		return nil, err
	}
	return json.Marshal(map[string]any{"inspectionId": inspection.ID, "score": inspection.Score, "checkCount": inspection.CheckCount, "failCount": inspection.FailCount})
}

type InspectionBatchRequest struct {
	ClusterIDs     []uint64                `json:"clusterIds"`
	Options        model.InspectionOptions `json:"options"`
	IdempotencyKey string                  `json:"idempotencyKey"`
}

type InspectionBatchView struct {
	model.ResourceOperationInspectionBatch
	Status   string                                   `json:"status"`
	Children []model.ResourceOperationInspectionChild `json:"children"`
}

func normalizeInspectionBatch(req InspectionBatchRequest) (InspectionBatchRequest, string, error) {
	if len(req.ClusterIDs) == 0 || len(req.ClusterIDs) > 50 || strings.TrimSpace(req.IdempotencyKey) == "" || len(req.IdempotencyKey) > 128 {
		return req, "", ErrResourceOperationInvalid
	}
	req.ClusterIDs = append([]uint64(nil), req.ClusterIDs...)
	sort.Slice(req.ClusterIDs, func(i, j int) bool { return req.ClusterIDs[i] < req.ClusterIDs[j] })
	for i, id := range req.ClusterIDs {
		if id == 0 || uint64(uint(id)) != id || (i > 0 && req.ClusterIDs[i-1] == id) {
			return req, "", ErrResourceOperationInvalid
		}
	}
	return req, operationDigest(struct {
		ClusterIDs []uint64
		Options    model.InspectionOptions
	}{req.ClusterIDs, req.Options}), nil
}

// StartInspectionBatch saves every requested cluster, including rejected ones.
// The batch and all accepted operations are committed together before workers
// can see them; cancellation of this HTTP request cannot interrupt their run.
func (s *InspectionService) StartInspectionBatch(ctx context.Context, operations *ResourceOperationService, actorID uint, req InspectionBatchRequest) (*InspectionBatchView, error) {
	req, hash, err := normalizeInspectionBatch(req)
	if err != nil {
		return nil, err
	}
	if _, err := resolveActivePlatformAdmin(ctx, s.db, actorID); err != nil {
		return nil, err
	}
	var existing model.ResourceOperationInspectionBatch
	err = s.db.WithContext(ctx).Where("actor_id = ? AND idempotency_key = ?", actorID, req.IdempotencyKey).First(&existing).Error
	if err == nil {
		if existing.RequestHash != hash {
			return nil, ErrResourceOperationConflict
		}
		return s.GetInspectionBatch(ctx, operations, actorID, existing.ID)
	}
	if !errors.Is(err, gorm.ErrRecordNotFound) {
		return nil, err
	}
	batch := model.ResourceOperationInspectionBatch{ID: uuid.NewString(), ActorID: actorID, IdempotencyKey: req.IdempotencyKey, RequestHash: hash}
	children := make([]model.ResourceOperationInspectionChild, 0, len(req.ClusterIDs))
	prepared := map[uint64]*model.ResourceOperation{}
	payload, _ := json.Marshal(req.Options)
	for _, clusterID := range req.ClusterIDs {
		child := model.ResourceOperationInspectionChild{BatchID: batch.ID, ClusterID: clusterID, Status: model.ResourceOperationPending}
		opReq := ResourceOperationRequest{ActorID: actorID, Kind: ResourceOperationInspectionKind, Target: model.ResourceRef{ClusterID: uint(clusterID), Version: "v1", Resource: "clusters", Kind: "Cluster", Name: strconv.FormatUint(clusterID, 10)}, IdempotencyKey: batch.ID + ":" + strconv.FormatUint(clusterID, 10), Payload: payload}
		if err := operations.authorize(ctx, opReq); err != nil {
			child.Status = model.ResourceOperationFailed
			child.ErrorCode = "AccessDenied"
			child.ErrorMessage = "该集群未通过当前授权验证"
		} else {
			opReq, opHash, _ := normalizeOperationRequest(opReq)
			op := newResourceOperation(opReq, opHash)
			prepared[clusterID] = op
			child.OperationID = op.ID
		}
		children = append(children, child)
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	err = s.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		if err := tx.Create(&batch).Error; err != nil {
			return err
		}
		for i := range children {
			child := &children[i]
			if op := prepared[child.ClusterID]; op != nil {
				if err := insertResourceOperation(tx, op); errors.Is(err, ErrResourceOperationTargetBusy) {
					child.OperationID = ""
					child.Status = model.ResourceOperationFailed
					child.ErrorCode = "TargetBusy"
					child.ErrorMessage = "该集群已有未完成或待核实巡检"
				} else if err != nil {
					return err
				}
			}
			if err := tx.Create(child).Error; err != nil {
				return err
			}
		}
		return nil
	})
	if err != nil {
		if e := s.db.WithContext(ctx).Where("actor_id = ? AND idempotency_key = ?", actorID, req.IdempotencyKey).First(&existing).Error; e == nil {
			if existing.RequestHash != hash {
				return nil, ErrResourceOperationConflict
			}
			return s.GetInspectionBatch(ctx, operations, actorID, existing.ID)
		}
		return nil, err
	}
	return &InspectionBatchView{ResourceOperationInspectionBatch: batch, Status: inspectionBatchStatus(children), Children: children}, nil
}

func (s *InspectionService) GetInspectionBatch(ctx context.Context, operations *ResourceOperationService, actorID uint, id string) (*InspectionBatchView, error) {
	if _, err := resolveActivePlatformAdmin(ctx, s.db, actorID); err != nil {
		return nil, err
	}
	var batch model.ResourceOperationInspectionBatch
	if err := s.db.WithContext(ctx).Where("id = ? AND actor_id = ?", id, actorID).First(&batch).Error; err != nil {
		return nil, err
	}
	children := []model.ResourceOperationInspectionChild{}
	if err := s.db.WithContext(ctx).Where("batch_id = ?", batch.ID).Order("cluster_id ASC").Find(&children).Error; err != nil {
		return nil, err
	}
	for i := range children {
		child := &children[i]
		if child.OperationID == "" {
			continue
		}
		op, err := operations.Get(ctx, actorID, child.OperationID)
		if err != nil {
			// Retain the submitted cluster ID/count, but never expose an operation's
			// results, names, events, or links after its authorization was revoked.
			child.OperationID = ""
			child.Status = model.ResourceOperationFailed
			child.ErrorCode = "AccessUnavailable"
			child.ErrorMessage = "当前无法访问该集群任务"
			continue
		}
		child.Status = op.Status
		child.ErrorCode = op.ErrorCode
		child.ErrorMessage = op.ErrorMessage
	}
	return &InspectionBatchView{ResourceOperationInspectionBatch: batch, Status: inspectionBatchStatus(children), Children: children}, nil
}

func inspectionBatchStatus(children []model.ResourceOperationInspectionChild) string {
	if len(children) == 0 {
		return model.ResourceOperationFailed
	}
	counts := map[string]int{}
	for _, child := range children {
		counts[child.Status]++
	}
	if counts[model.ResourceOperationNeedsAttention] > 0 {
		return model.ResourceOperationNeedsAttention
	}
	if counts[model.ResourceOperationRunning] > 0 {
		return model.ResourceOperationRunning
	}
	if counts[model.ResourceOperationPending] > 0 {
		if counts[model.ResourceOperationPending] == len(children) {
			return model.ResourceOperationPending
		}
		return model.ResourceOperationRunning
	}
	if counts[model.ResourceOperationSucceeded] == len(children) {
		return model.ResourceOperationSucceeded
	}
	if counts[model.ResourceOperationCancelled] == len(children) {
		return model.ResourceOperationCancelled
	}
	if counts[model.ResourceOperationSucceeded] > 0 {
		return "PartialFailed"
	}
	return model.ResourceOperationFailed
}
