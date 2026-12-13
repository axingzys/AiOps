// Copyright (c) 2026 DYCloud J.
// SPDX-License-Identifier: MIT

package operation

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"strings"
	"time"

	"github.com/google/uuid"
	auditbiz "github.com/ydcloud-dy/opshub/internal/biz/audit"
	"github.com/ydcloud-dy/opshub/plugins/kubernetes/model"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

const (
	DefaultAuditOutboxBatchSize    = 32
	MaximumAuditOutboxBatchSize    = 32
	DefaultAuditOutboxLeaseTTL     = 30 * time.Second
	DefaultAuditOutboxPollInterval = time.Second
)

const claimAuditOutboxCandidateSQL = `SELECT id
FROM k8s_addon_audit_outbox
WHERE available_at <= NOW(3)
  AND (
    delivery_status = 'Pending'
    OR (delivery_status = 'Delivering' AND (lease_expires_at IS NULL OR lease_expires_at <= NOW(3)))
  )
ORDER BY available_at, created_at, id
LIMIT 1
FOR UPDATE SKIP LOCKED`

type AuditOutboxClaim struct {
	Record     model.AuditOutbox
	WorkerID   string
	LeaseToken string
}

type AuditOutboxSink interface {
	Publish(ctx context.Context, tx *gorm.DB, record model.AuditOutbox) error
}

type AuditOutboxStore interface {
	Claim(ctx context.Context, workerID string, limit int, leaseTTL time.Duration) ([]AuditOutboxClaim, error)
	Publish(ctx context.Context, claim AuditOutboxClaim, sink AuditOutboxSink) error
	Retry(ctx context.Context, claim AuditOutboxClaim, availableAt time.Time, code, message string) error
}

type AuditOutboxDispatcherConfig struct {
	WorkerID     string
	BatchSize    int
	LeaseTTL     time.Duration
	PollInterval time.Duration
	Clock        Clock
	Logger       *slog.Logger
}

type AuditOutboxDispatcher struct {
	config AuditOutboxDispatcherConfig
	store  AuditOutboxStore
	sink   AuditOutboxSink
}

func NewAuditOutboxDispatcher(config AuditOutboxDispatcherConfig, store AuditOutboxStore, sink AuditOutboxSink) (*AuditOutboxDispatcher, error) {
	config.WorkerID = strings.TrimSpace(config.WorkerID)
	if config.WorkerID == "" || store == nil || sink == nil {
		return nil, errors.New("audit outbox dispatcher requires worker id, store, and sink")
	}
	if config.BatchSize <= 0 {
		config.BatchSize = DefaultAuditOutboxBatchSize
	}
	if config.BatchSize > MaximumAuditOutboxBatchSize {
		config.BatchSize = MaximumAuditOutboxBatchSize
	}
	if config.LeaseTTL <= 0 {
		config.LeaseTTL = DefaultAuditOutboxLeaseTTL
	}
	if config.PollInterval <= 0 {
		config.PollInterval = DefaultAuditOutboxPollInterval
	}
	if config.Clock == nil {
		config.Clock = systemClock{}
	}
	if config.Logger == nil {
		config.Logger = slog.Default()
	}
	return &AuditOutboxDispatcher{config: config, store: store, sink: sink}, nil
}

func (dispatcher *AuditOutboxDispatcher) Run(ctx context.Context) error {
	if err := dispatcher.Cycle(ctx); err != nil && ctx.Err() == nil {
		dispatcher.config.Logger.ErrorContext(ctx, "initial capability audit outbox cycle failed", "error", err)
	}
	ticker := time.NewTicker(dispatcher.config.PollInterval)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-ticker.C:
			if err := dispatcher.Cycle(ctx); err != nil && ctx.Err() == nil {
				dispatcher.config.Logger.ErrorContext(ctx, "capability audit outbox cycle failed", "error", err)
			}
		}
	}
}

func (dispatcher *AuditOutboxDispatcher) Cycle(ctx context.Context) error {
	claims, err := dispatcher.store.Claim(ctx, dispatcher.config.WorkerID, dispatcher.config.BatchSize, dispatcher.config.LeaseTTL)
	if err != nil {
		return fmt.Errorf("claim capability audit outbox: %w", err)
	}
	var deliveryErrors []error
	for _, claim := range claims {
		if err := dispatcher.store.Publish(ctx, claim, dispatcher.sink); err != nil {
			retryAt := dispatcher.config.Clock.Now().UTC().Add(auditOutboxRetryDelay(claim.Record.Attempt))
			if retryErr := dispatcher.store.Retry(ctx, claim, retryAt, "AUDIT_DELIVERY_FAILED", "Audit delivery will be retried."); retryErr != nil {
				deliveryErrors = append(deliveryErrors, fmt.Errorf("publish outbox %s: %w; persist retry: %v", claim.Record.UID, err, retryErr))
				continue
			}
			deliveryErrors = append(deliveryErrors, fmt.Errorf("publish outbox %s: %w", claim.Record.UID, err))
		}
	}
	return errors.Join(deliveryErrors...)
}

func auditOutboxRetryDelay(attempt uint32) time.Duration {
	switch {
	case attempt <= 1:
		return 5 * time.Second
	case attempt == 2:
		return 10 * time.Second
	case attempt == 3:
		return 20 * time.Second
	default:
		return 30 * time.Second
	}
}

type GormAuditOutboxStore struct{ db *gorm.DB }

func NewGormAuditOutboxStore(db *gorm.DB) (*GormAuditOutboxStore, error) {
	if db == nil {
		return nil, errors.New("audit outbox database is required")
	}
	return &GormAuditOutboxStore{db: db}, nil
}

func (store *GormAuditOutboxStore) Claim(ctx context.Context, workerID string, limit int, leaseTTL time.Duration) ([]AuditOutboxClaim, error) {
	workerID = strings.TrimSpace(workerID)
	if store == nil || store.db == nil || workerID == "" || leaseTTL <= 0 {
		return nil, errors.New("invalid audit outbox claim request")
	}
	if limit <= 0 {
		limit = DefaultAuditOutboxBatchSize
	}
	if limit > MaximumAuditOutboxBatchSize {
		limit = MaximumAuditOutboxBatchSize
	}
	claims := make([]AuditOutboxClaim, 0, limit)
	for inspected := 0; inspected < limit; inspected++ {
		var claim AuditOutboxClaim
		found := false
		err := store.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
			var candidateID uint64
			result := tx.Raw(claimAuditOutboxCandidateSQL).Scan(&candidateID)
			if result.Error != nil {
				return result.Error
			}
			if candidateID == 0 {
				return nil
			}
			var record model.AuditOutbox
			if err := tx.Clauses(clause.Locking{Strength: "UPDATE"}).Where("id = ?", candidateID).Take(&record).Error; err != nil {
				if errors.Is(err, gorm.ErrRecordNotFound) {
					return nil
				}
				return err
			}
			var databaseNow time.Time
			if err := tx.Raw("SELECT NOW(3)").Scan(&databaseNow).Error; err != nil {
				return err
			}
			token := uuid.NewString()
			expiresAt := databaseNow.UTC().Add(leaseTTL)
			result = tx.Model(&model.AuditOutbox{}).Where("id = ?", record.ID).Updates(map[string]any{
				"delivery_status": "Delivering", "attempt": gorm.Expr("attempt + 1"),
				"lease_owner": workerID, "lease_token": token, "lease_expires_at": expiresAt,
				"last_error_code": nil, "last_error_message": nil, "updated_at": databaseNow.UTC(),
			})
			if result.Error != nil {
				return result.Error
			}
			if result.RowsAffected != 1 {
				return errors.New("audit outbox claim lost")
			}
			record.DeliveryStatus = "Delivering"
			record.Attempt++
			record.LeaseOwner = &workerID
			record.LeaseToken = &token
			record.LeaseExpiresAt = &expiresAt
			claim = AuditOutboxClaim{Record: record, WorkerID: workerID, LeaseToken: token}
			found = true
			return nil
		})
		if err != nil {
			return claims, err
		}
		if !found {
			break
		}
		claims = append(claims, claim)
	}
	return claims, nil
}

func (store *GormAuditOutboxStore) Publish(ctx context.Context, claim AuditOutboxClaim, sink AuditOutboxSink) error {
	if store == nil || store.db == nil || sink == nil {
		return errors.New("audit outbox publish dependencies are incomplete")
	}
	return store.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		record, err := lockAuditOutboxClaim(tx, claim)
		if err != nil {
			return err
		}
		if err := sink.Publish(ctx, tx, record); err != nil {
			return err
		}
		var databaseNow time.Time
		if err := tx.Raw("SELECT NOW(3)").Scan(&databaseNow).Error; err != nil {
			return err
		}
		result := tx.Model(&model.AuditOutbox{}).
			Where("id = ? AND delivery_status = ? AND lease_owner = ? AND lease_token = ? AND lease_expires_at > NOW(3)",
				record.ID, "Delivering", claim.WorkerID, claim.LeaseToken).
			Updates(map[string]any{
				"delivery_status": "Published", "published_at": databaseNow.UTC(),
				"lease_owner": nil, "lease_token": nil, "lease_expires_at": nil, "updated_at": databaseNow.UTC(),
			})
		if result.Error != nil {
			return result.Error
		}
		if result.RowsAffected != 1 {
			return ErrLeaseLost
		}
		return nil
	})
}

func (store *GormAuditOutboxStore) Retry(ctx context.Context, claim AuditOutboxClaim, availableAt time.Time, code, message string) error {
	if store == nil || store.db == nil {
		return errors.New("audit outbox database is unavailable")
	}
	code = truncateAuditText(strings.TrimSpace(code), 96)
	message = truncateAuditText(strings.TrimSpace(message), 500)
	if code == "" || message == "" {
		return errors.New("audit retry requires a stable code and safe message")
	}
	result := store.db.WithContext(ctx).Model(&model.AuditOutbox{}).
		Where("id = ? AND delivery_status = ? AND lease_owner = ? AND lease_token = ?",
			claim.Record.ID, "Delivering", claim.WorkerID, claim.LeaseToken).
		Updates(map[string]any{
			"delivery_status": "Pending", "available_at": availableAt.UTC(),
			"lease_owner": nil, "lease_token": nil, "lease_expires_at": nil,
			"last_error_code": code, "last_error_message": message, "updated_at": time.Now().UTC(),
		})
	if result.Error != nil {
		return result.Error
	}
	if result.RowsAffected != 1 {
		return ErrLeaseLost
	}
	return nil
}

func lockAuditOutboxClaim(tx *gorm.DB, claim AuditOutboxClaim) (model.AuditOutbox, error) {
	if tx == nil || claim.Record.ID == 0 || strings.TrimSpace(claim.WorkerID) == "" || strings.TrimSpace(claim.LeaseToken) == "" {
		return model.AuditOutbox{}, errors.New("invalid audit outbox claim")
	}
	var record model.AuditOutbox
	err := tx.Clauses(clause.Locking{Strength: "UPDATE"}).
		Where("id = ? AND delivery_status = ? AND lease_owner = ? AND lease_token = ? AND lease_expires_at > NOW(3)",
			claim.Record.ID, "Delivering", claim.WorkerID, claim.LeaseToken).
		Take(&record).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return model.AuditOutbox{}, ErrLeaseLost
	}
	return record, err
}

// SystemOperationAuditSink writes to OpsHub's existing operation audit table.
// Because the sink receives the outbox transaction, the audit row and the
// Published marker commit or roll back together.
type SystemOperationAuditSink struct{}

func (SystemOperationAuditSink) Publish(ctx context.Context, tx *gorm.DB, record model.AuditOutbox) error {
	if tx == nil {
		return errors.New("system audit sink requires an outbox transaction")
	}
	entry, err := capabilityAuditLog(record)
	if err != nil {
		return err
	}
	return tx.WithContext(ctx).Create(&entry).Error
}

func capabilityAuditLog(record model.AuditOutbox) (auditbiz.SysOperationLog, error) {
	var payload any
	decoder := json.NewDecoder(strings.NewReader(record.PayloadRedactedJSON))
	decoder.UseNumber()
	if err := decoder.Decode(&payload); err != nil {
		return auditbiz.SysOperationLog{}, errors.New("audit outbox payload is invalid JSON")
	}
	payload = redactAuditPayload(payload)
	params, err := json.Marshal(map[string]any{
		"outboxUid": record.UID, "dedupeKey": record.DedupeKey,
		"aggregateType": record.AggregateType, "aggregateUid": record.AggregateUID,
		"requestId": record.RequestID, "traceId": record.TraceID,
		"operationId": record.OperationID, "payload": payload,
	})
	if err != nil {
		return auditbiz.SysOperationLog{}, err
	}
	status := 200
	lowerEvent := strings.ToLower(record.EventType)
	if strings.Contains(lowerEvent, "failed") || strings.Contains(lowerEvent, "recoveryrequired") {
		status = 500
	}
	return auditbiz.SysOperationLog{
		UserID: uint(record.ActorID), Username: truncateAuditText(record.ActorName, 50),
		Module: "集群能力中心", Action: truncateAuditText(record.EventType, 50),
		Description: truncateAuditText("能力中心事件："+record.EventType, 200),
		Method:      "WORKER", Path: "/internal/kubernetes/capability-operations",
		Params: string(params), Status: status,
	}, nil
}

func redactAuditPayload(value any) any {
	switch typed := value.(type) {
	case map[string]any:
		result := make(map[string]any, len(typed))
		for key, nested := range typed {
			if auditSensitiveKey(key) {
				result[key] = "[REDACTED]"
			} else {
				result[key] = redactAuditPayload(nested)
			}
		}
		return result
	case []any:
		result := make([]any, len(typed))
		for index, nested := range typed {
			result[index] = redactAuditPayload(nested)
		}
		return result
	default:
		return typed
	}
}

func auditSensitiveKey(key string) bool {
	normalized := strings.NewReplacer("_", "", "-", "", ".", "").Replace(strings.ToLower(key))
	for _, fragment := range []string{"password", "passwd", "secretmaterial", "clientsecret", "accesstoken", "refreshtoken", "authorization", "kubeconfig", "privatekey"} {
		if strings.Contains(normalized, fragment) {
			return true
		}
	}
	return normalized == "token" || normalized == "secret" || normalized == "credential"
}

func truncateAuditText(value string, maximum int) string {
	runes := []rune(strings.TrimSpace(value))
	if len(runes) <= maximum {
		return string(runes)
	}
	return string(runes[:maximum])
}
