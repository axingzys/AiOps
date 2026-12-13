// Copyright (c) 2026 DYCloud J.
// SPDX-License-Identifier: MIT

package service

import (
	"bytes"
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"regexp"
	"strconv"
	"strings"
	"time"

	"github.com/ydcloud-dy/opshub/plugins/kubernetes/capability"
	"github.com/ydcloud-dy/opshub/plugins/kubernetes/model"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

const (
	DefaultCapabilityOperationEventLimit = 100
	MaximumCapabilityOperationEventLimit = 200
)

var (
	ErrCapabilityOperationNotFound              = errors.New("capability operation not found")
	ErrCapabilityOperationCursorExpired         = errors.New("capability operation event cursor expired")
	ErrCapabilityOperationCursorAhead           = errors.New("capability operation event cursor is ahead")
	ErrCapabilityOperationLiveStreamDisabled    = errors.New("capability operation live stream is disabled")
	ErrCapabilityOperationCancellationDisabled  = errors.New("capability operation cancellation is disabled")
	ErrCapabilityOperationNotCancellable        = errors.New("capability operation is not cancellable")
	ErrCapabilityOperationInvalidIdempotencyKey = errors.New("invalid capability operation cancellation idempotency key")
)

type CapabilityOperationScope struct {
	Operation  model.Operation
	PackageKey string
}

type capabilityOperationEventWindow struct {
	Count          int64
	OldestSequence uint64
	LatestSequence uint64
	Events         []model.OperationEvent
}

type capabilityOperationEventStore interface {
	GetOperationScope(ctx context.Context, clusterID uint64, operationUID string) (CapabilityOperationScope, error)
	ReadEventWindow(ctx context.Context, operationID uint64, afterSequence uint64, limit int) (capabilityOperationEventWindow, error)
	RequestCancellation(ctx context.Context, request CapabilityOperationCancellationMutation) (CapabilityOperationCancellationMutationResult, error)
}

// CapabilityOperationCancellationGate is deliberately supplied by the kind
// overlay. A missing gate or an unlisted cluster/package pair denies writes.
type CapabilityOperationCancellationGate interface {
	AllowsCancellation(ctx context.Context, clusterID uint64, packageKey string) (bool, error)
}

type CapabilityOperationCancellationTarget struct {
	ClusterID  uint64
	PackageKey string
}

// StaticKindOperationCancellationGate models an explicit pair allowlist. It
// does not infer kind from a name: the kind overlay must provide every allowed
// cluster/package pair.
type StaticKindOperationCancellationGate struct {
	targets map[string]struct{}
}

func NewStaticKindOperationCancellationGate(targets ...CapabilityOperationCancellationTarget) *StaticKindOperationCancellationGate {
	gate := &StaticKindOperationCancellationGate{targets: make(map[string]struct{}, len(targets))}
	for _, target := range targets {
		packageKey := strings.ToLower(strings.TrimSpace(target.PackageKey))
		if target.ClusterID == 0 || packageKey == "" {
			continue
		}
		gate.targets[cancellationTargetKey(target.ClusterID, packageKey)] = struct{}{}
	}
	return gate
}

func (g *StaticKindOperationCancellationGate) AllowsCancellation(_ context.Context, clusterID uint64, packageKey string) (bool, error) {
	if g == nil {
		return false, nil
	}
	_, allowed := g.targets[cancellationTargetKey(clusterID, strings.ToLower(strings.TrimSpace(packageKey)))]
	return allowed, nil
}

func cancellationTargetKey(clusterID uint64, packageKey string) string {
	return strconv.FormatUint(clusterID, 10) + "\x00" + packageKey
}

type CapabilityOperationSnapshot struct {
	ID                string                `json:"id"`
	ClusterID         string                `json:"clusterId"`
	TargetType        string                `json:"targetType"`
	TargetID          string                `json:"targetId"`
	Action            string                `json:"action"`
	Status            model.OperationStatus `json:"status"`
	ExecutionPhase    string                `json:"executionPhase"`
	CurrentStep       *string               `json:"currentStep"`
	CompletedSteps    uint32                `json:"completedSteps"`
	TotalSteps        uint32                `json:"totalSteps"`
	Attempt           uint32                `json:"attempt"`
	MaxAttempts       uint32                `json:"maxAttempts"`
	CancelRequestedAt *string               `json:"cancelRequestedAt"`
	CreatedAt         string                `json:"createdAt"`
	UpdatedAt         string                `json:"updatedAt"`
	FinishedAt        *string               `json:"finishedAt"`
}

type CapabilityOperationEvent struct {
	Sequence  uint64          `json:"sequence"`
	Type      string          `json:"type"`
	StepKey   string          `json:"stepKey"`
	Level     string          `json:"level"`
	Code      string          `json:"code"`
	Message   string          `json:"message"`
	Details   json.RawMessage `json:"details"`
	CreatedAt string          `json:"createdAt"`
}

type CapabilityOperationEventBatch struct {
	SchemaVersion  string                      `json:"schemaVersion"`
	Operation      CapabilityOperationSnapshot `json:"operation"`
	Items          []CapabilityOperationEvent  `json:"items"`
	AfterSequence  uint64                      `json:"afterSequence"`
	NextSequence   uint64                      `json:"nextSequence"`
	OldestSequence uint64                      `json:"oldestSequence"`
	LatestSequence uint64                      `json:"latestSequence"`
	HasMore        bool                        `json:"hasMore"`
	Terminal       bool                        `json:"terminal"`
}

type CapabilityOperationCancellationRequest struct {
	ClusterID      uint64
	OperationUID   string
	IdempotencyKey string
	ActorID        uint64
	ActorName      string
}

type CapabilityOperationCancellationMutation struct {
	ClusterID          uint64
	OperationUID       string
	PackageKey         string
	IdempotencyKeyHash string
	ActorID            uint64
	ActorName          string
	RequestedAt        time.Time
}

type CapabilityOperationCancellationMutationResult struct {
	Operation        model.Operation
	AlreadyRequested bool
}

type CapabilityOperationCancellationResult struct {
	SchemaVersion     string                `json:"schemaVersion"`
	OperationID       string                `json:"operationId"`
	Status            model.OperationStatus `json:"status"`
	Accepted          bool                  `json:"accepted"`
	AlreadyRequested  bool                  `json:"alreadyRequested"`
	CancelRequestedAt string                `json:"cancelRequestedAt"`
}

type CapabilityOperationEventService struct {
	store capabilityOperationEventStore
	gate  CapabilityOperationCancellationGate
	now   func() time.Time
}

func NewCapabilityOperationEventService(db *gorm.DB, gate CapabilityOperationCancellationGate) *CapabilityOperationEventService {
	return &CapabilityOperationEventService{
		store: &gormCapabilityOperationEventStore{db: db},
		gate:  gate,
		now:   func() time.Time { return time.Now().UTC() },
	}
}

func newCapabilityOperationEventServiceForTest(
	store capabilityOperationEventStore,
	gate CapabilityOperationCancellationGate,
	now func() time.Time,
) *CapabilityOperationEventService {
	if now == nil {
		now = func() time.Time { return time.Now().UTC() }
	}
	return &CapabilityOperationEventService{store: store, gate: gate, now: now}
}

func (s *CapabilityOperationEventService) ReadEvents(
	ctx context.Context,
	clusterID uint64,
	operationUID string,
	afterSequence uint64,
	limit int,
) (CapabilityOperationEventBatch, error) {
	if s == nil || s.store == nil {
		return CapabilityOperationEventBatch{}, errors.New("capability operation event store is unavailable")
	}
	if clusterID == 0 || !capabilityOperationUIDPattern.MatchString(operationUID) {
		return CapabilityOperationEventBatch{}, ErrCapabilityOperationNotFound
	}
	limit = normalizeCapabilityOperationEventLimit(limit)
	scope, err := s.store.GetOperationScope(ctx, clusterID, operationUID)
	if err != nil {
		return CapabilityOperationEventBatch{}, normalizeCapabilityOperationNotFound(err)
	}
	if scope.Operation.ClusterID == nil || *scope.Operation.ClusterID != clusterID || scope.Operation.UID != operationUID {
		return CapabilityOperationEventBatch{}, ErrCapabilityOperationNotFound
	}
	window, err := s.store.ReadEventWindow(ctx, scope.Operation.ID, afterSequence, limit+1)
	if err != nil {
		return CapabilityOperationEventBatch{}, err
	}
	if afterSequence > 0 {
		if window.Count > 0 && afterSequence > window.LatestSequence {
			return CapabilityOperationEventBatch{}, ErrCapabilityOperationCursorAhead
		}
		if window.Count == 0 || (afterSequence < ^uint64(0) && window.OldestSequence > afterSequence+1) {
			return CapabilityOperationEventBatch{}, ErrCapabilityOperationCursorExpired
		}
	}

	hasMore := len(window.Events) > limit
	if hasMore {
		window.Events = window.Events[:limit]
	}
	events := make([]CapabilityOperationEvent, 0, len(window.Events))
	nextSequence := afterSequence
	terminal := operationIsTerminal(scope.Operation.Status)
	for _, event := range window.Events {
		eventType := "operation.event"
		if terminal && event.Sequence == window.LatestSequence {
			eventType = "operation.terminal"
		}
		events = append(events, projectCapabilityOperationEvent(event, eventType))
		nextSequence = event.Sequence
	}
	return CapabilityOperationEventBatch{
		SchemaVersion:  capability.SchemaVersion,
		Operation:      projectCapabilityOperationSnapshot(scope.Operation),
		Items:          events,
		AfterSequence:  afterSequence,
		NextSequence:   nextSequence,
		OldestSequence: window.OldestSequence,
		LatestSequence: window.LatestSequence,
		HasMore:        hasMore,
		Terminal:       terminal,
	}, nil
}

// AuthorizeLiveStream keeps the long-lived operation drawer behind the same
// explicit kind cluster/package pair gate used by cancellation. Historical
// event pages remain read-only and can be queried without opening a live
// control channel.
func (s *CapabilityOperationEventService) AuthorizeLiveStream(
	ctx context.Context,
	clusterID uint64,
	operationUID string,
) error {
	if s == nil || s.store == nil {
		return errors.New("capability operation event store is unavailable")
	}
	operationUID = strings.ToUpper(strings.TrimSpace(operationUID))
	if clusterID == 0 || !capabilityOperationUIDPattern.MatchString(operationUID) {
		return ErrCapabilityOperationNotFound
	}
	scope, err := s.store.GetOperationScope(ctx, clusterID, operationUID)
	if err != nil {
		return normalizeCapabilityOperationNotFound(err)
	}
	if scope.Operation.ClusterID == nil || *scope.Operation.ClusterID != clusterID || scope.Operation.UID != operationUID {
		return ErrCapabilityOperationNotFound
	}
	packageKey := strings.ToLower(strings.TrimSpace(scope.PackageKey))
	if packageKey == "" || s.gate == nil {
		return ErrCapabilityOperationLiveStreamDisabled
	}
	allowed, err := s.gate.AllowsCancellation(ctx, clusterID, packageKey)
	if err != nil {
		return fmt.Errorf("check capability operation live stream gate: %w", err)
	}
	if !allowed {
		return ErrCapabilityOperationLiveStreamDisabled
	}
	return nil
}

func (s *CapabilityOperationEventService) RequestCancellation(
	ctx context.Context,
	request CapabilityOperationCancellationRequest,
) (CapabilityOperationCancellationResult, error) {
	if s == nil || s.store == nil {
		return CapabilityOperationCancellationResult{}, errors.New("capability operation event store is unavailable")
	}
	request.OperationUID = strings.ToUpper(strings.TrimSpace(request.OperationUID))
	request.IdempotencyKey = strings.TrimSpace(request.IdempotencyKey)
	request.ActorName = strings.TrimSpace(request.ActorName)
	if request.ClusterID == 0 || !capabilityOperationUIDPattern.MatchString(request.OperationUID) {
		return CapabilityOperationCancellationResult{}, ErrCapabilityOperationNotFound
	}
	if err := capability.ValidateIdempotencyKey(request.IdempotencyKey); err != nil {
		return CapabilityOperationCancellationResult{}, fmt.Errorf("%w: %v", ErrCapabilityOperationInvalidIdempotencyKey, err)
	}
	if request.ActorID == 0 {
		return CapabilityOperationCancellationResult{}, errors.New("cancel capability operation: actor id is required")
	}
	if request.ActorName == "" {
		request.ActorName = strconv.FormatUint(request.ActorID, 10)
	}
	request.ActorName = truncateCapabilityOperationText(request.ActorName, 160)

	scope, err := s.store.GetOperationScope(ctx, request.ClusterID, request.OperationUID)
	if err != nil {
		return CapabilityOperationCancellationResult{}, normalizeCapabilityOperationNotFound(err)
	}
	if scope.Operation.ClusterID == nil || *scope.Operation.ClusterID != request.ClusterID || scope.Operation.UID != request.OperationUID {
		return CapabilityOperationCancellationResult{}, ErrCapabilityOperationNotFound
	}
	packageKey := strings.ToLower(strings.TrimSpace(scope.PackageKey))
	if packageKey == "" || s.gate == nil {
		return CapabilityOperationCancellationResult{}, ErrCapabilityOperationCancellationDisabled
	}
	allowed, err := s.gate.AllowsCancellation(ctx, request.ClusterID, packageKey)
	if err != nil {
		return CapabilityOperationCancellationResult{}, fmt.Errorf("check capability operation cancellation gate: %w", err)
	}
	if !allowed {
		return CapabilityOperationCancellationResult{}, ErrCapabilityOperationCancellationDisabled
	}
	if scope.Operation.CancelRequestedAt == nil && scope.Operation.Status != model.OperationStatusPending && scope.Operation.Status != model.OperationStatusRunning {
		return CapabilityOperationCancellationResult{}, ErrCapabilityOperationNotCancellable
	}

	digest := sha256.Sum256([]byte(request.IdempotencyKey))
	mutation, err := s.store.RequestCancellation(ctx, CapabilityOperationCancellationMutation{
		ClusterID:          request.ClusterID,
		OperationUID:       request.OperationUID,
		PackageKey:         packageKey,
		IdempotencyKeyHash: hex.EncodeToString(digest[:]),
		ActorID:            request.ActorID,
		ActorName:          request.ActorName,
		RequestedAt:        s.now().UTC(),
	})
	if err != nil {
		return CapabilityOperationCancellationResult{}, normalizeCapabilityOperationNotFound(err)
	}
	if mutation.Operation.CancelRequestedAt == nil {
		return CapabilityOperationCancellationResult{}, errors.New("cancel capability operation: persistence returned no cancellation timestamp")
	}
	return CapabilityOperationCancellationResult{
		SchemaVersion:     capability.SchemaVersion,
		OperationID:       mutation.Operation.UID,
		Status:            mutation.Operation.Status,
		Accepted:          true,
		AlreadyRequested:  mutation.AlreadyRequested,
		CancelRequestedAt: mutation.Operation.CancelRequestedAt.UTC().Format(time.RFC3339Nano),
	}, nil
}

func normalizeCapabilityOperationEventLimit(limit int) int {
	if limit <= 0 {
		return DefaultCapabilityOperationEventLimit
	}
	if limit > MaximumCapabilityOperationEventLimit {
		return MaximumCapabilityOperationEventLimit
	}
	return limit
}

func normalizeCapabilityOperationNotFound(err error) error {
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return ErrCapabilityOperationNotFound
	}
	return err
}

func operationIsTerminal(status model.OperationStatus) bool {
	switch status {
	case model.OperationStatusSucceeded, model.OperationStatusFailed, model.OperationStatusCancelled:
		return true
	default:
		return false
	}
}

func projectCapabilityOperationSnapshot(operation model.Operation) CapabilityOperationSnapshot {
	clusterID := ""
	if operation.ClusterID != nil {
		clusterID = strconv.FormatUint(*operation.ClusterID, 10)
	}
	return CapabilityOperationSnapshot{
		ID:                operation.UID,
		ClusterID:         clusterID,
		TargetType:        operation.TargetType,
		TargetID:          operation.TargetUID,
		Action:            operation.Action,
		Status:            operation.Status,
		ExecutionPhase:    operation.ExecutionPhase,
		CurrentStep:       operation.CurrentStep,
		CompletedSteps:    operation.CompletedSteps,
		TotalSteps:        operation.TotalSteps,
		Attempt:           operation.Attempt,
		MaxAttempts:       operation.MaxAttempts,
		CancelRequestedAt: formatCapabilityOperationEventTime(operation.CancelRequestedAt),
		CreatedAt:         operation.CreatedAt.UTC().Format(time.RFC3339Nano),
		UpdatedAt:         operation.UpdatedAt.UTC().Format(time.RFC3339Nano),
		FinishedAt:        formatCapabilityOperationEventTime(operation.FinishedAt),
	}
}

func projectCapabilityOperationEvent(event model.OperationEvent, eventType string) CapabilityOperationEvent {
	return CapabilityOperationEvent{
		Sequence:  event.Sequence,
		Type:      eventType,
		StepKey:   safeCapabilityOperationText(event.StepKey),
		Level:     safeCapabilityOperationText(event.Level),
		Code:      safeCapabilityOperationText(event.Code),
		Message:   safeCapabilityOperationText(event.Message),
		Details:   safeCapabilityOperationDetails(event.DetailsJSON),
		CreatedAt: event.CreatedAt.UTC().Format(time.RFC3339Nano),
	}
}

func formatCapabilityOperationEventTime(value *time.Time) *string {
	if value == nil {
		return nil
	}
	formatted := value.UTC().Format(time.RFC3339Nano)
	return &formatted
}

var capabilityOperationSensitiveText = regexp.MustCompile(`(?i)(authorization|bearer\s+|password|passwd|private[ _-]?key|kubeconfig|client[ _-]?secret|access[ _-]?token|refresh[ _-]?token)`)
var capabilityOperationUIDPattern = regexp.MustCompile(`^[0-9A-HJKMNP-TV-Z]{26}$`)

func safeCapabilityOperationText(value string) string {
	value = strings.TrimSpace(value)
	if capabilityOperationSensitiveText.MatchString(value) {
		return "Sensitive event detail was redacted."
	}
	return value
}

func truncateCapabilityOperationText(value string, maximumRunes int) string {
	if maximumRunes <= 0 {
		return ""
	}
	runes := []rune(value)
	if len(runes) <= maximumRunes {
		return value
	}
	return string(runes[:maximumRunes])
}

func safeCapabilityOperationDetails(encoded string) json.RawMessage {
	decoder := json.NewDecoder(bytes.NewBufferString(encoded))
	decoder.UseNumber()
	var decoded any
	if err := decoder.Decode(&decoded); err != nil {
		return json.RawMessage(`{}`)
	}
	object, ok := decoded.(map[string]any)
	if !ok {
		return json.RawMessage(`{}`)
	}
	redacted, ok := redactCapabilityOperationValue(object).(map[string]any)
	if !ok {
		return json.RawMessage(`{}`)
	}
	result, err := json.Marshal(redacted)
	if err != nil {
		return json.RawMessage(`{}`)
	}
	return json.RawMessage(result)
}

func redactCapabilityOperationValue(value any) any {
	switch typed := value.(type) {
	case map[string]any:
		result := make(map[string]any, len(typed))
		for key, nested := range typed {
			if capabilityOperationSensitiveKey(key) {
				result[key] = "[REDACTED]"
				continue
			}
			result[key] = redactCapabilityOperationValue(nested)
		}
		return result
	case []any:
		result := make([]any, len(typed))
		for index, nested := range typed {
			result[index] = redactCapabilityOperationValue(nested)
		}
		return result
	case string:
		return safeCapabilityOperationText(typed)
	default:
		return typed
	}
}

func capabilityOperationSensitiveKey(key string) bool {
	normalized := strings.NewReplacer("_", "", "-", "", ".", "").Replace(strings.ToLower(key))
	for _, fragment := range []string{"password", "passwd", "secretmaterial", "clientsecret", "accesstoken", "refreshtoken", "authorization", "kubeconfig", "privatekey"} {
		if strings.Contains(normalized, fragment) {
			return true
		}
	}
	return normalized == "token" || normalized == "secret" || normalized == "credential"
}

type gormCapabilityOperationEventStore struct {
	db *gorm.DB
}

func (s *gormCapabilityOperationEventStore) GetOperationScope(ctx context.Context, clusterID uint64, operationUID string) (CapabilityOperationScope, error) {
	if s == nil || s.db == nil {
		return CapabilityOperationScope{}, errors.New("capability operation database is unavailable")
	}
	var operation model.Operation
	err := s.db.WithContext(ctx).
		Where("cluster_id = ? AND uid = ?", clusterID, operationUID).
		Take(&operation).Error
	if err != nil {
		return CapabilityOperationScope{}, err
	}
	scope := CapabilityOperationScope{Operation: operation}
	if strings.EqualFold(operation.TargetType, "installation") {
		var packageKey string
		err = s.db.WithContext(ctx).Table("k8s_addon_installations AS installations").
			Select("packages.package_key").
			Joins("INNER JOIN k8s_addon_packages AS packages ON packages.id = installations.package_id").
			Where("installations.cluster_id = ? AND installations.uid = ?", clusterID, operation.TargetUID).
			Scan(&packageKey).Error
		if err != nil {
			return CapabilityOperationScope{}, err
		}
		scope.PackageKey = packageKey
	}
	return scope, nil
}

func (s *gormCapabilityOperationEventStore) ReadEventWindow(
	ctx context.Context,
	operationID uint64,
	afterSequence uint64,
	limit int,
) (capabilityOperationEventWindow, error) {
	if s == nil || s.db == nil {
		return capabilityOperationEventWindow{}, errors.New("capability operation database is unavailable")
	}
	var window capabilityOperationEventWindow
	err := s.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		var bounds struct {
			Count          int64
			OldestSequence sql.NullInt64
			LatestSequence sql.NullInt64
		}
		if err := tx.Model(&model.OperationEvent{}).
			Where("operation_id = ?", operationID).
			Select("COUNT(*) AS count, MIN(sequence) AS oldest_sequence, MAX(sequence) AS latest_sequence").
			Scan(&bounds).Error; err != nil {
			return err
		}
		window.Count = bounds.Count
		if bounds.OldestSequence.Valid {
			window.OldestSequence = uint64(bounds.OldestSequence.Int64)
		}
		if bounds.LatestSequence.Valid {
			window.LatestSequence = uint64(bounds.LatestSequence.Int64)
		}
		if limit <= 0 {
			return nil
		}
		return tx.Where("operation_id = ? AND sequence > ?", operationID, afterSequence).
			Order("sequence ASC").
			Limit(limit).
			Find(&window.Events).Error
	})
	return window, err
}

func (s *gormCapabilityOperationEventStore) RequestCancellation(
	ctx context.Context,
	request CapabilityOperationCancellationMutation,
) (CapabilityOperationCancellationMutationResult, error) {
	if s == nil || s.db == nil {
		return CapabilityOperationCancellationMutationResult{}, errors.New("capability operation database is unavailable")
	}
	var mutation CapabilityOperationCancellationMutationResult
	err := s.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		var operation model.Operation
		if err := tx.Clauses(clause.Locking{Strength: "UPDATE"}).
			Where("cluster_id = ? AND uid = ?", request.ClusterID, request.OperationUID).
			Take(&operation).Error; err != nil {
			return err
		}
		if !strings.EqualFold(operation.TargetType, "installation") {
			return ErrCapabilityOperationCancellationDisabled
		}
		var packageKey string
		if err := tx.Table("k8s_addon_installations AS installations").
			Select("packages.package_key").
			Joins("INNER JOIN k8s_addon_packages AS packages ON packages.id = installations.package_id").
			Where("installations.cluster_id = ? AND installations.uid = ?", request.ClusterID, operation.TargetUID).
			Scan(&packageKey).Error; err != nil {
			return err
		}
		if packageKey == "" || packageKey != request.PackageKey {
			return ErrCapabilityOperationCancellationDisabled
		}
		if operation.CancelRequestedAt != nil {
			mutation = CapabilityOperationCancellationMutationResult{Operation: operation, AlreadyRequested: true}
			return nil
		}
		if operationIsTerminal(operation.Status) {
			return ErrCapabilityOperationNotCancellable
		}

		now, err := capabilityOperationDatabaseTime(tx)
		if err != nil {
			return err
		}
		updates := capabilityOperationCancellationUpdates(operation.Status, now)
		result := tx.Model(&model.Operation{}).
			Where("id = ? AND cluster_id = ? AND cancel_requested_at IS NULL AND status IN ?", operation.ID, request.ClusterID,
				[]model.OperationStatus{model.OperationStatusPending, model.OperationStatusRunning}).
			Updates(updates)
		if result.Error != nil {
			return result.Error
		}
		if result.RowsAffected != 1 {
			return ErrCapabilityOperationNotCancellable
		}

		details, err := json.Marshal(map[string]any{
			"idempotencyKeyHash": request.IdempotencyKeyHash,
			"requestedBy":        strconv.FormatUint(request.ActorID, 10),
		})
		if err != nil {
			return err
		}
		var sequence uint64
		if err := tx.Model(&model.OperationEvent{}).
			Where("operation_id = ?", operation.ID).
			Select("COALESCE(MAX(sequence), 0)").
			Scan(&sequence).Error; err != nil {
			return err
		}
		eventUID, err := capability.NewUID()
		if err != nil {
			return err
		}
		event := model.OperationEvent{
			CapabilityV2Identity: model.CapabilityV2Identity{UID: eventUID},
			OperationID:          operation.ID,
			Sequence:             sequence + 1,
			StepKey:              "cancel",
			Level:                "warning",
			Code:                 "CANCEL_REQUESTED",
			Message:              "Operation cancellation was requested.",
			DetailsJSON:          string(details),
			CreatedAt:            now,
		}
		if err := tx.Create(&event).Error; err != nil {
			return err
		}
		if err := createCapabilityOperationCancellationOutbox(tx, operation, request, now); err != nil {
			return err
		}
		operation.CancelRequestedAt = &now
		operation.ExecutionPhase = "CancellationRequested"
		operation.UpdatedAt = now
		if operation.Status == model.OperationStatusPending {
			operation.NotBefore = now
		}
		mutation = CapabilityOperationCancellationMutationResult{Operation: operation}
		return nil
	})
	return mutation, err
}

func capabilityOperationCancellationUpdates(status model.OperationStatus, now time.Time) map[string]any {
	updates := map[string]any{
		"cancel_requested_at": now,
		"execution_phase":     "CancellationRequested",
		"updated_at":          now,
	}
	if status == model.OperationStatusPending {
		// Wake a Pending operation out of retry/scope backoff so the worker can
		// claim its fencing lease and terminalize it without touching the
		// cluster. Running operations retain their scheduler timestamp.
		updates["not_before"] = now
	}
	return updates
}

func capabilityOperationDatabaseTime(tx *gorm.DB) (time.Time, error) {
	var now time.Time
	if err := tx.Raw("SELECT NOW(3)").Scan(&now).Error; err != nil {
		return time.Time{}, err
	}
	if now.IsZero() {
		return time.Time{}, errors.New("capability operation database returned an empty timestamp")
	}
	return now.UTC(), nil
}

func createCapabilityOperationCancellationOutbox(
	tx *gorm.DB,
	operation model.Operation,
	request CapabilityOperationCancellationMutation,
	now time.Time,
) error {
	uid, err := capability.NewUID()
	if err != nil {
		return err
	}
	payload, err := json.Marshal(map[string]any{
		"action":       operation.Action,
		"operationUid": operation.UID,
		"requestedBy":  strconv.FormatUint(request.ActorID, 10),
		"targetType":   operation.TargetType,
		"targetUid":    operation.TargetUID,
	})
	if err != nil {
		return err
	}
	operationID := operation.ID
	outbox := model.AuditOutbox{
		CapabilityV2Identity: model.CapabilityV2Identity{UID: uid},
		AggregateType:        operation.TargetType,
		AggregateUID:         operation.TargetUID,
		EventType:            "OperationCancellationRequested",
		PayloadRedactedJSON:  string(payload),
		RequestID:            operation.RequestID,
		TraceID:              operation.TraceID,
		ActorID:              request.ActorID,
		ActorName:            request.ActorName,
		OperationID:          &operationID,
		DedupeKey:            fmt.Sprintf("operation:%s:cancel:%s", operation.UID, request.IdempotencyKeyHash),
		DeliveryStatus:       "Pending",
		AvailableAt:          now,
		CapabilityV2Timestamps: model.CapabilityV2Timestamps{
			CreatedAt: now,
			UpdatedAt: now,
		},
	}
	return tx.Create(&outbox).Error
}
