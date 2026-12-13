// Copyright (c) 2026 DYCloud J.
//
// Permission is hereby granted, free of charge, to any person obtaining a copy of
// this software and associated documentation files (the "Software"), to deal in
// the Software without restriction, including without limitation the rights to
// use, copy, modify, merge, publish, distribute, sublicense, and/or sell copies
// of the Software, and to permit persons to whom the Software is furnished to do
// so, subject to the following conditions:
//
// The above copyright notice and this permission notice shall be included in all
// copies or substantial portions of the Software.
//
// THE SOFTWARE IS PROVIDED "AS IS", WITHOUT WARRANTY OF ANY KIND, EXPRESS OR
// IMPLIED, INCLUDING BUT NOT LIMITED TO THE WARRANTIES OF MERCHANTABILITY,
// FITNESS FOR A PARTICULAR PURPOSE AND NONINFRINGEMENT. IN NO EVENT SHALL THE
// AUTHORS OR COPYRIGHT HOLDERS BE LIABLE FOR ANY CLAIM, DAMAGES OR OTHER
// LIABILITY, WHETHER IN AN ACTION OF CONTRACT, TORT OR OTHERWISE, ARISING FROM,
// OUT OF OR IN CONNECTION WITH THE SOFTWARE OR THE USE OR OTHER DEALINGS IN THE
// SOFTWARE.

package asset

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"strings"
	"time"

	assetbiz "github.com/ydcloud-dy/opshub/internal/biz/asset"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

const maxAliyunBillDetailStageRawPayloadBytes = 2 << 20

type aliyunBillDetailStageRepo struct {
	db *gorm.DB
}

// NewAliyunBillDetailStageRepo creates the isolated store for Alibaba Cloud
// detail-bill enrichment candidates. This repository intentionally has no
// dependency on CloudBillingRepo, so it cannot replace existing bill snapshots.
func NewAliyunBillDetailStageRepo(db *gorm.DB) assetbiz.AliyunBillDetailStageRepo {
	return &aliyunBillDetailStageRepo{db: db}
}

// Stage upserts a provider detail payload as unvalidated data. It computes the
// stable source key itself and resets prior validation state whenever a source
// is refreshed. No CloudBillRecord is read or written here.
func (r *aliyunBillDetailStageRepo) Stage(ctx context.Context, detail *assetbiz.AliyunBillDetailStage) (*assetbiz.AliyunBillDetailStage, error) {
	item, err := normalizeAliyunBillDetailStage(detail)
	if err != nil {
		return nil, err
	}

	assignments := clause.AssignmentColumns([]string{
		"provider_record_id",
		"order_id",
		"sub_order_id",
		"payment_transaction_id",
		"resource_id",
		"product_code",
		"product_type",
		"billing_item",
		"billing_item_code",
		"payment_mode",
		"oss_import_id",
		"source_object_key",
		"source_object_etag",
		"source_line_number",
		"source_line_key",
		"source_account_uid",
		"period_kind",
		"payment_time",
		"usage_start_time",
		"usage_end_time",
		"service_period",
		"service_period_unit",
		"provider_request_id",
		"payload_sha256",
		"raw_payload",
		"observed_at",
		"validation_status",
		"validation_error",
		"validated_at",
		"deleted_at",
		"updated_at",
	})
	if err := r.db.WithContext(ctx).
		Clauses(clause.OnConflict{
			Columns:   []clause.Column{{Name: "source_key"}},
			DoUpdates: assignments,
		}).
		Create(item).Error; err != nil {
		return nil, err
	}
	return r.GetBySourceKey(ctx, item.SourceKey)
}

// Validate runs local consistency checks against an already persisted payload.
// A rejected detail stays available for troubleshooting, but remains ineligible
// for future enrichment. Validation never changes any resource-bill record.
func (r *aliyunBillDetailStageRepo) Validate(ctx context.Context, sourceKey string) (*assetbiz.AliyunBillDetailStage, error) {
	sourceKey = strings.TrimSpace(sourceKey)
	if sourceKey == "" {
		return nil, errors.New("阿里云账单详单来源键不能为空")
	}

	var item assetbiz.AliyunBillDetailStage
	if err := r.db.WithContext(ctx).Where("source_key = ?", sourceKey).First(&item).Error; err != nil {
		return nil, err
	}

	validatedAt := time.Now().UTC()
	status, validationError := validateAliyunBillDetailStage(&item)
	updates := map[string]any{
		"validation_status": status,
		"validation_error":  validationError,
		"validated_at":      validatedAt,
		"updated_at":        validatedAt,
	}
	if err := r.db.WithContext(ctx).
		Model(&assetbiz.AliyunBillDetailStage{}).
		Where("id = ?", item.ID).
		Updates(updates).Error; err != nil {
		return nil, err
	}
	item.ValidationStatus = status
	item.ValidationError = validationError
	item.ValidatedAt = &validatedAt
	item.UpdatedAt = validatedAt
	return &item, nil
}

// StageAndValidate is the safe default for callers that have a complete provider
// response. It persists the raw detail first, then marks it validated or
// rejected. A future enrichment flow must consume only validated rows.
func (r *aliyunBillDetailStageRepo) StageAndValidate(ctx context.Context, detail *assetbiz.AliyunBillDetailStage) (*assetbiz.AliyunBillDetailStage, error) {
	item, err := r.Stage(ctx, detail)
	if err != nil {
		return nil, err
	}
	return r.Validate(ctx, item.SourceKey)
}

func (r *aliyunBillDetailStageRepo) GetBySourceKey(ctx context.Context, sourceKey string) (*assetbiz.AliyunBillDetailStage, error) {
	sourceKey = strings.TrimSpace(sourceKey)
	if sourceKey == "" {
		return nil, errors.New("阿里云账单详单来源键不能为空")
	}
	var item assetbiz.AliyunBillDetailStage
	if err := r.db.WithContext(ctx).Where("source_key = ?", sourceKey).First(&item).Error; err != nil {
		return nil, err
	}
	return &item, nil
}

func (r *aliyunBillDetailStageRepo) List(ctx context.Context, query assetbiz.AliyunBillDetailStageQuery) ([]*assetbiz.AliyunBillDetailStage, int64, error) {
	var (
		items []*assetbiz.AliyunBillDetailStage
		total int64
	)
	db := r.filteredAliyunBillDetailStages(ctx, query)
	if err := db.Count(&total).Error; err != nil {
		return nil, 0, err
	}
	if query.Page <= 0 {
		query.Page = 1
	}
	if query.PageSize <= 0 {
		query.PageSize = 20
	}
	if query.PageSize > 200 {
		query.PageSize = 200
	}
	if err := db.Order("observed_at DESC, id DESC").
		Offset((query.Page - 1) * query.PageSize).
		Limit(query.PageSize).
		Find(&items).Error; err != nil {
		return nil, 0, err
	}
	return items, total, nil
}

func (r *aliyunBillDetailStageRepo) filteredAliyunBillDetailStages(ctx context.Context, query assetbiz.AliyunBillDetailStageQuery) *gorm.DB {
	db := r.db.WithContext(ctx).Model(&assetbiz.AliyunBillDetailStage{})
	if query.CloudAccountID > 0 {
		db = db.Where("cloud_account_id = ?", query.CloudAccountID)
	}
	if value := strings.TrimSpace(query.BillingMonth); value != "" {
		db = db.Where("billing_month = ?", value)
	}
	if value := strings.TrimSpace(query.SourceType); value != "" {
		db = db.Where("source_type = ?", strings.ToLower(value))
	}
	if value := strings.TrimSpace(query.ValidationStatus); value != "" {
		db = db.Where("validation_status = ?", strings.ToLower(value))
	}
	return db
}

func normalizeAliyunBillDetailStage(detail *assetbiz.AliyunBillDetailStage) (*assetbiz.AliyunBillDetailStage, error) {
	if detail == nil {
		return nil, errors.New("阿里云账单详单不能为空")
	}
	if detail.CloudAccountID == 0 {
		return nil, errors.New("阿里云账单详单云账号不能为空")
	}

	billingMonth := strings.TrimSpace(detail.BillingMonth)
	if !validAliyunBillDetailBillingMonth(billingMonth) {
		return nil, fmt.Errorf("无效的阿里云账单详单账期: %s", billingMonth)
	}

	sourceType := strings.ToLower(strings.TrimSpace(detail.SourceType))
	periodKind, ok := aliyunBillDetailPeriodKind(sourceType)
	if !ok {
		return nil, fmt.Errorf("不支持的阿里云账单详单来源: %s", sourceType)
	}

	providerRecordRequired := sourceType != assetbiz.AliyunBillDetailSourceOSSDetailFile
	providerRecordID, err := normalizeAliyunBillDetailField("provider record id", detail.ProviderRecordID, 255, providerRecordRequired)
	if err != nil {
		return nil, err
	}
	orderID, err := normalizeAliyunBillDetailField("order id", detail.OrderID, 255, false)
	if err != nil {
		return nil, err
	}
	subOrderID, err := normalizeAliyunBillDetailField("sub order id", detail.SubOrderID, 255, false)
	if err != nil {
		return nil, err
	}
	paymentTransactionID, err := normalizeAliyunBillDetailField("payment transaction id", detail.PaymentTransactionID, 255, false)
	if err != nil {
		return nil, err
	}
	resourceID, err := normalizeAliyunBillDetailField("resource id", detail.ResourceID, 255, false)
	if err != nil {
		return nil, err
	}
	productCode, err := normalizeAliyunBillDetailField("product code", detail.ProductCode, 100, false)
	if err != nil {
		return nil, err
	}
	productType, err := normalizeAliyunBillDetailField("product type", detail.ProductType, 255, false)
	if err != nil {
		return nil, err
	}
	billingItem, err := normalizeAliyunBillDetailField("billing item", detail.BillingItem, 255, false)
	if err != nil {
		return nil, err
	}
	billingItemCode, err := normalizeAliyunBillDetailField("billing item code", detail.BillingItemCode, 255, false)
	if err != nil {
		return nil, err
	}
	paymentMode, err := normalizeAliyunBillDetailField("payment mode", detail.PaymentMode, 100, false)
	if err != nil {
		return nil, err
	}
	sourceObjectKey, err := normalizeAliyunBillDetailField("source object key", detail.SourceObjectKey, 1024, false)
	if err != nil {
		return nil, err
	}
	sourceObjectETag, err := normalizeAliyunBillDetailField("source object etag", detail.SourceObjectETag, 255, false)
	if err != nil {
		return nil, err
	}
	sourceLineKey, err := normalizeAliyunBillDetailField("source line key", detail.SourceLineKey, 64, sourceType == assetbiz.AliyunBillDetailSourceOSSDetailFile)
	if err != nil {
		return nil, err
	}
	sourceAccountUID, err := normalizeAliyunBillDetailField("source account uid", detail.SourceAccountUID, 64, false)
	if err != nil {
		return nil, err
	}
	if sourceType == assetbiz.AliyunBillDetailSourceOSSDetailFile && detail.OSSImportID == nil {
		return nil, errors.New("阿里云 OSS 详单导入记录不能为空")
	}
	if detail.SourceLineNumber < 0 {
		return nil, errors.New("阿里云账单详单来源行号不能为负数")
	}
	paymentTime, err := normalizeAliyunBillDetailField("payment time", detail.PaymentTime, 40, false)
	if err != nil {
		return nil, err
	}
	usageStartTime, err := normalizeAliyunBillDetailField("usage start time", detail.UsageStartTime, 40, false)
	if err != nil {
		return nil, err
	}
	usageEndTime, err := normalizeAliyunBillDetailField("usage end time", detail.UsageEndTime, 40, false)
	if err != nil {
		return nil, err
	}
	servicePeriod, err := normalizeAliyunBillDetailField("service period", detail.ServicePeriod, 255, false)
	if err != nil {
		return nil, err
	}
	servicePeriodUnit, err := normalizeAliyunBillDetailField("service period unit", detail.ServicePeriodUnit, 32, false)
	if err != nil {
		return nil, err
	}
	providerRequestID, err := normalizeAliyunBillDetailField("provider request id", detail.ProviderRequestID, 255, false)
	if err != nil {
		return nil, err
	}

	rawPayload := strings.TrimSpace(detail.RawPayload)
	if len(rawPayload) > maxAliyunBillDetailStageRawPayloadBytes {
		return nil, fmt.Errorf("阿里云账单详单原始数据超过 %d 字节上限", maxAliyunBillDetailStageRawPayloadBytes)
	}

	observedAt := detail.ObservedAt.UTC()
	if observedAt.IsZero() {
		observedAt = time.Now().UTC()
	}
	payloadSHA256 := ""
	if rawPayload != "" {
		sum := sha256.Sum256([]byte(rawPayload))
		payloadSHA256 = hex.EncodeToString(sum[:])
	}

	sourceKey := aliyunBillDetailSourceKey(detail.CloudAccountID, billingMonth, sourceType, providerRecordID, subOrderID)
	if sourceType == assetbiz.AliyunBillDetailSourceOSSDetailFile {
		sourceKey = aliyunBillOSSDetailSourceKey(detail.CloudAccountID, billingMonth, sourceType, sourceLineKey)
	}

	return &assetbiz.AliyunBillDetailStage{
		CloudAccountID:       detail.CloudAccountID,
		BillingMonth:         billingMonth,
		SourceType:           sourceType,
		SourceKey:            sourceKey,
		ProviderRecordID:     providerRecordID,
		OrderID:              orderID,
		SubOrderID:           subOrderID,
		PaymentTransactionID: paymentTransactionID,
		ResourceID:           resourceID,
		ProductCode:          productCode,
		ProductType:          productType,
		BillingItem:          billingItem,
		BillingItemCode:      billingItemCode,
		PaymentMode:          paymentMode,
		OSSImportID:          detail.OSSImportID,
		SourceObjectKey:      sourceObjectKey,
		SourceObjectETag:     sourceObjectETag,
		SourceLineNumber:     detail.SourceLineNumber,
		SourceLineKey:        sourceLineKey,
		SourceAccountUID:     sourceAccountUID,
		PeriodKind:           periodKind,
		PaymentTime:          paymentTime,
		UsageStartTime:       usageStartTime,
		UsageEndTime:         usageEndTime,
		ServicePeriod:        servicePeriod,
		ServicePeriodUnit:    servicePeriodUnit,
		ProviderRequestID:    providerRequestID,
		PayloadSHA256:        payloadSHA256,
		RawPayload:           rawPayload,
		ObservedAt:           observedAt,
		ValidationStatus:     assetbiz.AliyunBillDetailStageStatusStaged,
	}, nil
}

func validateAliyunBillDetailStage(detail *assetbiz.AliyunBillDetailStage) (string, string) {
	if detail == nil {
		return assetbiz.AliyunBillDetailStageStatusRejected, "详单为空"
	}
	if _, ok := aliyunBillDetailPeriodKind(strings.TrimSpace(detail.SourceType)); !ok {
		return assetbiz.AliyunBillDetailStageStatusRejected, "详单来源不受支持"
	}
	if detail.CloudAccountID == 0 || !validAliyunBillDetailBillingMonth(strings.TrimSpace(detail.BillingMonth)) {
		return assetbiz.AliyunBillDetailStageStatusRejected, "详单来源标识不完整"
	}
	if detail.SourceType == assetbiz.AliyunBillDetailSourceOSSDetailFile {
		if detail.OSSImportID == nil || strings.TrimSpace(detail.SourceLineKey) == "" || strings.TrimSpace(detail.ResourceID) == "" || strings.TrimSpace(detail.ProductCode) == "" || strings.TrimSpace(detail.SourceAccountUID) == "" {
			return assetbiz.AliyunBillDetailStageStatusRejected, "OSS 详单缺少可安全关联的来源、账号、资源或产品标识"
		}
	} else if strings.TrimSpace(detail.ProviderRecordID) == "" {
		return assetbiz.AliyunBillDetailStageStatusRejected, "详单来源标识不完整"
	}

	_, err := parseAliyunBillDetailTime(detail.PaymentTime)
	if err != nil {
		return assetbiz.AliyunBillDetailStageStatusRejected, "扣费时间格式无效"
	}
	usageStartTime, err := parseAliyunBillDetailTime(detail.UsageStartTime)
	if err != nil {
		return assetbiz.AliyunBillDetailStageStatusRejected, "周期开始时间格式无效"
	}
	usageEndTime, err := parseAliyunBillDetailTime(detail.UsageEndTime)
	if err != nil {
		return assetbiz.AliyunBillDetailStageStatusRejected, "周期结束时间格式无效"
	}
	if !usageStartTime.IsZero() && !usageEndTime.IsZero() && usageStartTime.After(usageEndTime) {
		return assetbiz.AliyunBillDetailStageStatusRejected, "周期开始时间晚于结束时间"
	}
	if detail.SourceType == assetbiz.AliyunBillDetailSourceOrderDetail && strings.TrimSpace(detail.OrderID) == "" {
		return assetbiz.AliyunBillDetailStageStatusRejected, "订单详情缺少订单标识"
	}
	if detail.PeriodKind != aliyunBillDetailRequiredPeriodKind(detail.SourceType) {
		return assetbiz.AliyunBillDetailStageStatusRejected, "周期语义与详单来源不一致"
	}
	return assetbiz.AliyunBillDetailStageStatusValidated, ""
}

func aliyunBillDetailPeriodKind(sourceType string) (string, bool) {
	switch sourceType {
	case assetbiz.AliyunBillDetailSourceQueryBill, assetbiz.AliyunBillDetailSourceOSSDetailFile:
		return assetbiz.AliyunBillDetailPeriodBillingUsage, true
	case assetbiz.AliyunBillDetailSourceOrderDetail:
		return assetbiz.AliyunBillDetailPeriodService, true
	default:
		return "", false
	}
}

func aliyunBillDetailRequiredPeriodKind(sourceType string) string {
	periodKind, _ := aliyunBillDetailPeriodKind(sourceType)
	return periodKind
}

func aliyunBillDetailSourceKey(cloudAccountID uint, billingMonth, sourceType, providerRecordID, subOrderID string) string {
	parts := []string{
		fmt.Sprintf("%d", cloudAccountID),
		strings.TrimSpace(billingMonth),
		strings.ToLower(strings.TrimSpace(sourceType)),
		strings.TrimSpace(providerRecordID),
		strings.TrimSpace(subOrderID),
	}
	sum := sha256.Sum256([]byte(strings.Join(parts, "\x1f")))
	return hex.EncodeToString(sum[:])
}

func aliyunBillOSSDetailSourceKey(cloudAccountID uint, billingMonth, sourceType, sourceLineKey string) string {
	parts := []string{
		fmt.Sprintf("%d", cloudAccountID),
		strings.TrimSpace(billingMonth),
		strings.ToLower(strings.TrimSpace(sourceType)),
		strings.TrimSpace(sourceLineKey),
	}
	sum := sha256.Sum256([]byte(strings.Join(parts, "\x1f")))
	return hex.EncodeToString(sum[:])
}

func normalizeAliyunBillDetailField(name, value string, maxRunes int, required bool) (string, error) {
	value = strings.TrimSpace(value)
	if required && value == "" {
		return "", fmt.Errorf("阿里云账单详单 %s 不能为空", name)
	}
	if len([]rune(value)) > maxRunes {
		return "", fmt.Errorf("阿里云账单详单 %s 超过 %d 字符上限", name, maxRunes)
	}
	return value, nil
}

func validAliyunBillDetailBillingMonth(value string) bool {
	if len(value) != len("2006-01") {
		return false
	}
	parsed, err := time.Parse("2006-01", value)
	return err == nil && parsed.Format("2006-01") == value
}

func parseAliyunBillDetailTime(value string) (time.Time, error) {
	value = strings.TrimSpace(value)
	if value == "" {
		return time.Time{}, nil
	}
	for _, layout := range []string{
		time.RFC3339Nano,
		time.RFC3339,
		"2006-01-02 15:04:05.999999999 -07:00",
		"2006-01-02 15:04:05 -07:00",
		"2006-01-02 15:04:05.999999999 -0700",
		"2006-01-02 15:04:05 -0700",
		"2006-01-02 15:04:05.999999999",
		"2006-01-02 15:04:05",
		"2006-01-02T15:04:05.999999999",
		"2006-01-02T15:04:05",
	} {
		if parsed, err := time.Parse(layout, value); err == nil {
			return parsed, nil
		}
	}
	return time.Time{}, fmt.Errorf("unsupported time format: %s", value)
}
