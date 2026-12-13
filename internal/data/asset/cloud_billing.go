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

package asset

import (
	"context"
	"database/sql"
	"fmt"
	"sort"
	"strings"
	"time"

	assetbiz "github.com/ydcloud-dy/opshub/internal/biz/asset"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

type cloudBillingRepo struct {
	db *gorm.DB
}

func NewCloudBillingRepo(db *gorm.DB) assetbiz.CloudBillingRepo {
	return &cloudBillingRepo{db: db}
}

func (r *cloudBillingRepo) ReplaceRecords(ctx context.Context, cloudAccountID uint, billingMonth string, records []*assetbiz.CloudBillRecord) error {
	return r.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		// A provider refresh replaces the financial snapshot, but it must not
		// discard an already validated, non-financial timing value just because
		// the summary API still omits it. Preserve only Alibaba Cloud values that
		// can be matched conservatively within the same account/month; new API
		// values always win and no amount or row identity is carried forward.
		if len(records) > 0 {
			var previous []*assetbiz.CloudBillRecord
			if err := tx.Where("cloud_account_id = ? AND billing_month = ?", cloudAccountID, billingMonth).Find(&previous).Error; err != nil {
				return err
			}
			preserveAliyunBillTiming(previous, records)
		}
		// Billing data is a refreshed source-of-truth snapshot. Use a hard delete
		// so a unique provider record may be imported again during the next sync.
		if err := tx.Unscoped().Where("cloud_account_id = ? AND billing_month = ?", cloudAccountID, billingMonth).Delete(&assetbiz.CloudBillRecord{}).Error; err != nil {
			return err
		}
		if len(records) == 0 {
			return nil
		}
		return tx.CreateInBatches(records, 300).Error
	})
}

// ReplaceAmapRecords is intentionally separate from ReplaceRecords: an Amap
// source has no CloudAccount and must never be included in a cloud-account
// deletion predicate. Callers use it only when the reader has positively
// identified a complete source/month snapshot.
func (r *cloudBillingRepo) ReplaceAmapRecords(ctx context.Context, amapBillingSourceID uint, billingMonth string, records []*assetbiz.CloudBillRecord) error {
	if amapBillingSourceID == 0 {
		return fmt.Errorf("高德费用数据源不能为空")
	}
	return r.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		if err := tx.Unscoped().
			Where("provider = ? AND amap_billing_source_id = ? AND billing_month = ?", assetbiz.CloudBillingProviderAmap, amapBillingSourceID, billingMonth).
			Delete(&assetbiz.CloudBillRecord{}).Error; err != nil {
			return err
		}
		if len(records) == 0 {
			return nil
		}
		return tx.CreateInBatches(records, 300).Error
	})
}

// UpsertAmapRecords safely accepts an incremental/latest charge read. The
// source record key is stable and contains no Cookie or raw provider payload;
// updates retain older rows rather than treating a partial response as a full
// monthly replacement.
func (r *cloudBillingRepo) UpsertAmapRecords(ctx context.Context, records []*assetbiz.CloudBillRecord) error {
	if len(records) == 0 {
		return nil
	}
	return r.db.WithContext(ctx).Clauses(clause.OnConflict{
		Columns: []clause.Column{{Name: "record_key"}},
		DoUpdates: clause.AssignmentColumns([]string{
			"updated_at", "amap_billing_source_id", "provider", "billing_month", "billing_date", "payment_time",
			"source_record_id", "product_code", "product_name", "product_type", "region", "region_name",
			"resource_id", "resource_name", "billing_item", "payment_mode", "charge_type", "project_name",
			"cost_center", "data_quality_status", "data_quality_message", "currency", "amount", "original_amount",
			"discount_amount", "cash_amount", "usage_quantity", "usage_unit", "free_quota", "deduction_quantity",
			"balance_amount", "package_name", "usage_start_time", "usage_end_time", "service_period",
			"service_period_unit", "raw_payload", "synced_at",
		}),
	}).CreateInBatches(records, 300).Error
}

// preserveAliyunBillTiming carries only blank display timing fields from the
// immediately preceding snapshot into a replacement snapshot. It is purposely
// stricter than a generic resource join: a provider record/sub-order pair must
// be unique on both sides, or, when neither side has that provider identity,
// the resource/product pair and all locally available billing metadata must be
// identical and unique. This prevents a daily bill refresh from erasing a
// previously validated OSS detail while never reusing financial data.
func preserveAliyunBillTiming(previous, replacements []*assetbiz.CloudBillRecord) {
	if len(previous) == 0 || len(replacements) == 0 {
		return
	}

	previousByIdentity := make(map[string][]*assetbiz.CloudBillRecord)
	replacementsByIdentity := make(map[string][]*assetbiz.CloudBillRecord)
	for _, record := range previous {
		if key := aliyunBillTimingProviderIdentity(record); key != "" && hasAliyunBillDisplayTiming(record) {
			previousByIdentity[key] = append(previousByIdentity[key], record)
		}
	}
	for _, record := range replacements {
		if key := aliyunBillTimingProviderIdentity(record); key != "" {
			replacementsByIdentity[key] = append(replacementsByIdentity[key], record)
		}
	}

	matchedPrevious := make(map[*assetbiz.CloudBillRecord]struct{})
	matchedReplacements := make(map[*assetbiz.CloudBillRecord]struct{})
	for key, currentItems := range replacementsByIdentity {
		previousItems := previousByIdentity[key]
		if len(previousItems) != 1 || len(currentItems) != 1 {
			continue
		}
		if !sameAliyunBillTimingDirectIdentity(previousItems[0], currentItems[0]) {
			continue
		}
		preserveCloudBillTimingFields(currentItems[0], previousItems[0])
		matchedPrevious[previousItems[0]] = struct{}{}
		matchedReplacements[currentItems[0]] = struct{}{}
	}

	// A missing or changed provider record ID is not downgraded to a weaker
	// resource match. The fallback is only available to snapshots that omitted
	// a provider identity on both sides.
	previousByResource := make(map[string][]*assetbiz.CloudBillRecord)
	replacementsByResource := make(map[string][]*assetbiz.CloudBillRecord)
	for _, record := range previous {
		if record == nil || !hasAliyunBillDisplayTiming(record) {
			continue
		}
		if _, matched := matchedPrevious[record]; matched || aliyunBillTimingProviderIdentity(record) != "" {
			continue
		}
		if key := aliyunBillTimingResourceIdentity(record); key != "" {
			previousByResource[key] = append(previousByResource[key], record)
		}
	}
	for _, record := range replacements {
		if record == nil {
			continue
		}
		if _, matched := matchedReplacements[record]; matched || aliyunBillTimingProviderIdentity(record) != "" {
			continue
		}
		if key := aliyunBillTimingResourceIdentity(record); key != "" {
			replacementsByResource[key] = append(replacementsByResource[key], record)
		}
	}
	for key, currentItems := range replacementsByResource {
		previousItems := previousByResource[key]
		if len(previousItems) != 1 || len(currentItems) != 1 {
			continue
		}
		if !sameAliyunBillTimingMetadata(previousItems[0], currentItems[0]) {
			continue
		}
		preserveCloudBillTimingFields(currentItems[0], previousItems[0])
	}
}

func aliyunBillTimingProviderIdentity(record *assetbiz.CloudBillRecord) string {
	if record == nil || !strings.EqualFold(strings.TrimSpace(record.Provider), assetbiz.CloudBillingProviderAliyun) {
		return ""
	}
	providerRecordID := strings.TrimSpace(record.ProviderRecordID)
	if providerRecordID == "" {
		return ""
	}
	return providerRecordID + "\x1f" + strings.TrimSpace(record.SubOrderID)
}

func aliyunBillTimingResourceIdentity(record *assetbiz.CloudBillRecord) string {
	if record == nil || !strings.EqualFold(strings.TrimSpace(record.Provider), assetbiz.CloudBillingProviderAliyun) {
		return ""
	}
	return aliyunTimingResourceProductKey(record.ResourceID, record.ProductCode)
}

func sameAliyunBillTimingMetadata(left, right *assetbiz.CloudBillRecord) bool {
	if left == nil || right == nil {
		return false
	}
	return strings.TrimSpace(left.ProductType) == strings.TrimSpace(right.ProductType) &&
		strings.TrimSpace(left.BillingItem) == strings.TrimSpace(right.BillingItem) &&
		strings.TrimSpace(left.PaymentMode) == strings.TrimSpace(right.PaymentMode) &&
		strings.TrimSpace(left.ChargeType) == strings.TrimSpace(right.ChargeType) &&
		strings.TrimSpace(left.Region) == strings.TrimSpace(right.Region) &&
		strings.TrimSpace(left.RegionName) == strings.TrimSpace(right.RegionName)
}

// sameAliyunBillTimingDirectIdentity cross-checks the resource/product pair
// even when an Alibaba provider record/sub-order pair is available. Provider
// record IDs are not allowed to carry a timing value into a different resource
// should the summary provider reuse or reshape a record.
func sameAliyunBillTimingDirectIdentity(left, right *assetbiz.CloudBillRecord) bool {
	if left == nil || right == nil {
		return false
	}
	leftResourceID := strings.TrimSpace(left.ResourceID)
	leftProductCode := strings.TrimSpace(left.ProductCode)
	return leftResourceID != "" && leftProductCode != "" &&
		leftResourceID == strings.TrimSpace(right.ResourceID) &&
		leftProductCode == strings.TrimSpace(right.ProductCode)
}

func hasCloudBillTiming(record *assetbiz.CloudBillRecord) bool {
	return record != nil && (strings.TrimSpace(record.PaymentTime) != "" ||
		strings.TrimSpace(record.UsageStartTime) != "" ||
		strings.TrimSpace(record.UsageEndTime) != "" ||
		strings.TrimSpace(record.ServicePeriod) != "" ||
		strings.TrimSpace(record.ServicePeriodUnit) != "")
}

func hasAliyunBillDisplayTiming(record *assetbiz.CloudBillRecord) bool {
	return hasCloudBillTiming(record) || (record != nil && strings.TrimSpace(record.BillingDate) != "")
}

func preserveCloudBillTimingFields(target, source *assetbiz.CloudBillRecord) {
	if target == nil || source == nil {
		return
	}
	if strings.TrimSpace(target.PaymentTime) == "" {
		target.PaymentTime = strings.TrimSpace(source.PaymentTime)
	}
	if strings.TrimSpace(target.UsageStartTime) == "" {
		target.UsageStartTime = strings.TrimSpace(source.UsageStartTime)
	}
	if strings.TrimSpace(target.UsageEndTime) == "" {
		target.UsageEndTime = strings.TrimSpace(source.UsageEndTime)
	}
	if strings.TrimSpace(target.ServicePeriod) == "" {
		target.ServicePeriod = strings.TrimSpace(source.ServicePeriod)
	}
	if strings.TrimSpace(target.ServicePeriodUnit) == "" {
		target.ServicePeriodUnit = strings.TrimSpace(source.ServicePeriodUnit)
	}
	if strings.TrimSpace(target.BillingDate) == "" {
		target.BillingDate = strings.TrimSpace(source.BillingDate)
		target.BillingDateEnd = strings.TrimSpace(source.BillingDateEnd)
		target.BillingDateCount = source.BillingDateCount
	}
}

// ApplyAliyunTimingEnrichments only fills missing displayable timing fields on
// a refreshed Alibaba Cloud summary snapshot. Detailed-bill amounts are never
// accepted here, and ambiguous matches are deliberately skipped.
func (r *cloudBillingRepo) ApplyAliyunTimingEnrichments(ctx context.Context, cloudAccountID uint, billingMonth string, details []assetbiz.AliyunBillTimingEnrichment) (*assetbiz.AliyunBillTimingApplyResult, error) {
	result := &assetbiz.AliyunBillTimingApplyResult{}
	if cloudAccountID == 0 {
		return nil, fmt.Errorf("阿里云账号不能为空")
	}
	billingMonth = strings.TrimSpace(billingMonth)
	if billingMonth == "" {
		return nil, fmt.Errorf("阿里云账期不能为空")
	}
	if len(details) == 0 {
		return result, nil
	}

	err := r.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		var records []*assetbiz.CloudBillRecord
		if err := tx.Where("cloud_account_id = ? AND provider = ? AND billing_month = ?", cloudAccountID, assetbiz.CloudBillingProviderAliyun, billingMonth).
			Find(&records).Error; err != nil {
			return err
		}

		directKeys := make(map[string][]int, len(records))
		providerRecordKeys := make(map[string][]int, len(records))
		resourceProductKeys := make(map[string][]int, len(records))
		for index, record := range records {
			if record == nil {
				continue
			}
			if identity := aliyunTimingIdentity(record.ProviderRecordID, record.SubOrderID); identity != "" {
				directKeys[identity] = append(directKeys[identity], index)
			}
			if providerRecordID := strings.TrimSpace(record.ProviderRecordID); providerRecordID != "" {
				providerRecordKeys[providerRecordID] = append(providerRecordKeys[providerRecordID], index)
			}
			if key := aliyunTimingResourceProductKey(record.ResourceID, record.ProductCode); key != "" {
				resourceProductKeys[key] = append(resourceProductKeys[key], index)
			}
		}

		type match struct {
			detailIndex int
			recordIndex int
		}
		matches := make([]match, 0, len(details))
		for detailIndex, detail := range details {
			if !hasAliyunTiming(detail) {
				result.NoTimingCount++
				continue
			}

			recordIndex, found, ambiguous := findAliyunTimingTarget(detail, directKeys, providerRecordKeys, resourceProductKeys)
			if ambiguous {
				result.AmbiguousCount++
				continue
			}
			if !found {
				result.UnmatchedCount++
				continue
			}
			matches = append(matches, match{detailIndex: detailIndex, recordIndex: recordIndex})
		}

		// A summary row must not receive timing from two independent detailed
		// rows. Treat every such collision as ambiguous rather than choosing the
		// first row by query order.
		matchesByRecord := make(map[int][]int, len(matches))
		for index, matched := range matches {
			matchesByRecord[matched.recordIndex] = append(matchesByRecord[matched.recordIndex], index)
		}
		for _, matchedIndexes := range matchesByRecord {
			if len(matchedIndexes) <= 1 {
				continue
			}
			result.AmbiguousCount += len(matchedIndexes)
			for _, matchIndex := range matchedIndexes {
				matches[matchIndex].recordIndex = -1
			}
		}

		for _, matched := range matches {
			if matched.recordIndex < 0 || matched.recordIndex >= len(records) {
				continue
			}
			record := records[matched.recordIndex]
			if record == nil {
				continue
			}
			result.MatchedCount++
			updates := missingAliyunTimingUpdates(record, details[matched.detailIndex])
			if len(updates) == 0 {
				result.AlreadyPresentCount++
				continue
			}
			if err := tx.Model(&assetbiz.CloudBillRecord{}).Where("id = ?", record.ID).Updates(updates).Error; err != nil {
				return err
			}
			result.AppliedCount++
		}
		return nil
	})
	if err != nil {
		return nil, err
	}
	return result, nil
}

// ApplyAliyunBillDateEnrichments fills only a missing date/range on the
// existing monthly resource snapshot. DAILY results for the same resource are
// deliberately grouped into one range; this keeps resource rows and monthly
// cost aggregates stable while still showing the bill's day-level coverage.
func (r *cloudBillingRepo) ApplyAliyunBillDateEnrichments(ctx context.Context, cloudAccountID uint, billingMonth string, details []assetbiz.AliyunBillDateEnrichment) (*assetbiz.AliyunBillDateApplyResult, error) {
	result := &assetbiz.AliyunBillDateApplyResult{}
	if cloudAccountID == 0 {
		return nil, fmt.Errorf("阿里云账号不能为空")
	}
	billingMonth = strings.TrimSpace(billingMonth)
	if billingMonth == "" {
		return nil, fmt.Errorf("阿里云账期不能为空")
	}
	if len(details) == 0 {
		return result, nil
	}

	err := r.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		var records []*assetbiz.CloudBillRecord
		if err := tx.Where("cloud_account_id = ? AND provider = ? AND billing_month = ?", cloudAccountID, assetbiz.CloudBillingProviderAliyun, billingMonth).
			Find(&records).Error; err != nil {
			return err
		}
		resourceProductKeys := make(map[string][]int, len(records))
		for index, record := range records {
			if record == nil {
				continue
			}
			if key := aliyunTimingResourceProductKey(record.ResourceID, record.ProductCode); key != "" {
				resourceProductKeys[key] = append(resourceProductKeys[key], index)
			}
		}

		matchedDates := make(map[int]map[string]struct{})
		for _, detail := range details {
			if !isAliyunBillingDateInMonth(detail.BillingDate, billingMonth) {
				result.InvalidDateCount++
				continue
			}
			key := aliyunTimingResourceProductKey(detail.ResourceID, detail.ProductCode)
			candidates := resourceProductKeys[key]
			if len(candidates) == 0 {
				result.UnmatchedCount++
				continue
			}
			if len(candidates) != 1 {
				result.AmbiguousCount++
				continue
			}
			recordIndex := candidates[0]
			// The two Alibaba Cloud resource-bill APIs represent fields such
			// as region and billing item differently. A unique resource ID plus
			// product code is the stable provider-level association here; adding
			// display metadata would incorrectly reject the same resource.
			if recordIndex < 0 || recordIndex >= len(records) || records[recordIndex] == nil {
				result.UnmatchedCount++
				continue
			}
			if matchedDates[recordIndex] == nil {
				matchedDates[recordIndex] = make(map[string]struct{})
			}
			matchedDates[recordIndex][strings.TrimSpace(detail.BillingDate)] = struct{}{}
		}

		for recordIndex, dateSet := range matchedDates {
			if recordIndex < 0 || recordIndex >= len(records) || records[recordIndex] == nil {
				continue
			}
			record := records[recordIndex]
			result.MatchedCount++
			if strings.TrimSpace(record.BillingDate) != "" {
				result.AlreadyPresentCount++
				continue
			}
			dates := make([]string, 0, len(dateSet))
			for date := range dateSet {
				dates = append(dates, date)
			}
			sort.Strings(dates)
			updates := map[string]any{
				"billing_date":       dates[0],
				"billing_date_end":   "",
				"billing_date_count": len(dates),
			}
			if len(dates) > 1 {
				updates["billing_date_end"] = dates[len(dates)-1]
			}
			if err := tx.Model(&assetbiz.CloudBillRecord{}).Where("id = ?", record.ID).Updates(updates).Error; err != nil {
				return err
			}
			result.AppliedCount++
		}
		return nil
	})
	if err != nil {
		return nil, err
	}
	return result, nil
}

func isAliyunBillingDateInMonth(value, billingMonth string) bool {
	value = strings.TrimSpace(value)
	if len(value) != len("2006-01-02") || !strings.HasPrefix(value, strings.TrimSpace(billingMonth)+"-") {
		return false
	}
	parsed, err := time.Parse("2006-01-02", value)
	return err == nil && parsed.Format("2006-01-02") == value
}

// ApplyAliyunOSSDetailTimingEnrichments consumes only validated OSS detail
// rows. Its matching policy is deliberately independent from QueryBill:
// InstanceDetailForBillingPeriod/consumeDetailBillV2 provides ResourceID, but
// it may legitimately have an order ID that is absent from QueryInstanceBill.
// A resource/product candidate therefore remains eligible only when it is
// unique after every shared metadata field has been considered. No financial
// value is read or changed here.
func (r *cloudBillingRepo) ApplyAliyunOSSDetailTimingEnrichments(ctx context.Context, cloudAccountID uint, billingMonth string, details []assetbiz.AliyunBillOSSDetailTimingEnrichment) (*assetbiz.AliyunBillTimingApplyResult, error) {
	result := &assetbiz.AliyunBillTimingApplyResult{}
	if cloudAccountID == 0 {
		return nil, fmt.Errorf("阿里云账号不能为空")
	}
	billingMonth = strings.TrimSpace(billingMonth)
	if billingMonth == "" {
		return nil, fmt.Errorf("阿里云账期不能为空")
	}
	if len(details) == 0 {
		return result, nil
	}

	err := r.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		var records []*assetbiz.CloudBillRecord
		if err := tx.Where("cloud_account_id = ? AND provider = ? AND billing_month = ?", cloudAccountID, assetbiz.CloudBillingProviderAliyun, billingMonth).
			Find(&records).Error; err != nil {
			return err
		}

		directKeys := make(map[string][]int, len(records))
		providerRecordKeys := make(map[string][]int, len(records))
		resourceProductKeys := make(map[string][]int, len(records))
		for index, record := range records {
			if record == nil {
				continue
			}
			if identity := aliyunTimingIdentity(record.ProviderRecordID, record.SubOrderID); identity != "" {
				directKeys[identity] = append(directKeys[identity], index)
			}
			if providerRecordID := strings.TrimSpace(record.ProviderRecordID); providerRecordID != "" {
				providerRecordKeys[providerRecordID] = append(providerRecordKeys[providerRecordID], index)
			}
			if key := aliyunTimingResourceProductKey(record.ResourceID, record.ProductCode); key != "" {
				resourceProductKeys[key] = append(resourceProductKeys[key], index)
			}
		}

		type match struct {
			detailIndex int
			recordIndex int
		}
		matches := make([]match, 0, len(details))
		for detailIndex, detail := range details {
			if !hasAliyunOSSTiming(detail) {
				result.NoTimingCount++
				continue
			}
			recordIndex, found, ambiguous := findAliyunOSSTimingTarget(detail, records, directKeys, providerRecordKeys, resourceProductKeys)
			if ambiguous {
				result.AmbiguousCount++
				continue
			}
			if !found {
				result.UnmatchedCount++
				continue
			}
			matches = append(matches, match{detailIndex: detailIndex, recordIndex: recordIndex})
		}

		matchesByRecord := make(map[int][]int, len(matches))
		for index, matched := range matches {
			matchesByRecord[matched.recordIndex] = append(matchesByRecord[matched.recordIndex], index)
		}
		for _, matchedIndexes := range matchesByRecord {
			if len(matchedIndexes) <= 1 {
				continue
			}
			// Multiple file rows may represent individual billing items for the
			// same resource snapshot. Do not choose one based on import order.
			result.AmbiguousCount += len(matchedIndexes)
			for _, matchIndex := range matchedIndexes {
				matches[matchIndex].recordIndex = -1
			}
		}

		for _, matched := range matches {
			if matched.recordIndex < 0 || matched.recordIndex >= len(records) {
				continue
			}
			record := records[matched.recordIndex]
			if record == nil {
				continue
			}
			result.MatchedCount++
			updates := missingAliyunOSSTimingUpdates(record, details[matched.detailIndex])
			if len(updates) == 0 {
				result.AlreadyPresentCount++
				continue
			}
			if err := tx.Model(&assetbiz.CloudBillRecord{}).Where("id = ?", record.ID).Updates(updates).Error; err != nil {
				return err
			}
			result.AppliedCount++
		}
		return nil
	})
	if err != nil {
		return nil, err
	}
	return result, nil
}

func findAliyunOSSTimingTarget(
	detail assetbiz.AliyunBillOSSDetailTimingEnrichment,
	records []*assetbiz.CloudBillRecord,
	directKeys, providerRecordKeys, resourceProductKeys map[string][]int,
) (recordIndex int, found, ambiguous bool) {
	providerRecordID := strings.TrimSpace(detail.ProviderRecordID)
	subOrderID := strings.TrimSpace(detail.SubOrderID)
	if providerRecordID != "" {
		var candidates []int
		if subOrderID != "" {
			if matched, exists := directKeys[aliyunTimingIdentity(providerRecordID, subOrderID)]; exists {
				candidates = matched
			} else {
				// If the local snapshot has this provider record but a different sub
				// order, do not downgrade the mismatch to a resource-only match.
				if _, exists := providerRecordKeys[providerRecordID]; exists {
					return 0, false, false
				}
			}
		} else if matched, exists := providerRecordKeys[providerRecordID]; exists {
			candidates = matched
		}
		if len(candidates) > 0 {
			return uniqueAliyunOSSCompatibleCandidate(candidates, records, detail, true)
		}
	}

	key := aliyunTimingResourceProductKey(detail.ResourceID, detail.ProductCode)
	candidates, exists := resourceProductKeys[key]
	if !exists || len(candidates) == 0 {
		return 0, false, false
	}
	return uniqueAliyunOSSCompatibleCandidate(candidates, records, detail, false)
}

// uniqueAliyunOSSCompatibleCandidate applies source metadata to a candidate
// set before considering it unique. Direct provider-record matches are not an
// exception: when the OSS row supplies a resource ID and product code, the
// local snapshot must carry those exact values as well. This prevents a bill
// order or record ID shared by two products from bypassing resource validation.
func uniqueAliyunOSSCompatibleCandidate(candidates []int, records []*assetbiz.CloudBillRecord, detail assetbiz.AliyunBillOSSDetailTimingEnrichment, requireResourceProduct bool) (recordIndex int, found, ambiguous bool) {
	var incompatible bool
	if requireResourceProduct {
		candidates, incompatible = requireAliyunOSSCandidatesEqual(candidates, records, detail.ResourceID, func(record *assetbiz.CloudBillRecord) string {
			return record.ResourceID
		})
		if incompatible || len(candidates) == 0 {
			return 0, false, false
		}
		candidates, incompatible = requireAliyunOSSCandidatesEqual(candidates, records, detail.ProductCode, func(record *assetbiz.CloudBillRecord) string {
			return record.ProductCode
		})
		if incompatible || len(candidates) == 0 {
			return 0, false, false
		}
	}
	candidates, incompatible = narrowAliyunOSSCandidates(candidates, records, detail.ProductType, func(record *assetbiz.CloudBillRecord) string {
		return record.ProductType
	})
	if incompatible || len(candidates) == 0 {
		return 0, false, false
	}
	candidates, incompatible = narrowAliyunOSSCandidates(candidates, records, detail.BillingItem, func(record *assetbiz.CloudBillRecord) string {
		return record.BillingItem
	})
	if incompatible || len(candidates) == 0 {
		return 0, false, false
	}
	candidates, incompatible = narrowAliyunOSSCandidates(candidates, records, detail.PaymentMode, func(record *assetbiz.CloudBillRecord) string {
		return record.PaymentMode
	})
	if incompatible || len(candidates) == 0 {
		return 0, false, false
	}
	return uniqueAliyunTimingCandidate(candidates)
}

// requireAliyunOSSCandidatesEqual is used for the resource/product cross-check
// attached to a direct provider-record match. Empty local values never count as
// a match: a direct ID alone is not sufficient to enrich an OSS detail row.
func requireAliyunOSSCandidatesEqual(candidates []int, records []*assetbiz.CloudBillRecord, sourceValue string, field func(*assetbiz.CloudBillRecord) string) ([]int, bool) {
	sourceValue = strings.TrimSpace(sourceValue)
	if sourceValue == "" || len(candidates) == 0 {
		return nil, true
	}
	matched := make([]int, 0, len(candidates))
	for _, index := range candidates {
		if index < 0 || index >= len(records) || records[index] == nil {
			continue
		}
		if strings.TrimSpace(field(records[index])) == sourceValue {
			matched = append(matched, index)
		}
	}
	if len(matched) == 0 {
		return nil, true
	}
	return matched, false
}

// narrowAliyunOSSCandidates uses a source metadata field only when the local
// snapshot exposes that field. If local values are entirely absent, it does not
// pretend the missing metadata matched; uniqueness of the resource/product key
// is still required by the caller.
func narrowAliyunOSSCandidates(candidates []int, records []*assetbiz.CloudBillRecord, sourceValue string, field func(*assetbiz.CloudBillRecord) string) ([]int, bool) {
	sourceValue = strings.TrimSpace(sourceValue)
	if sourceValue == "" || len(candidates) == 0 {
		return candidates, false
	}
	matched := make([]int, 0, len(candidates))
	anyLocalValue := false
	for _, index := range candidates {
		if index < 0 || index >= len(records) || records[index] == nil {
			continue
		}
		value := strings.TrimSpace(field(records[index]))
		if value != "" {
			anyLocalValue = true
		}
		if value == sourceValue {
			matched = append(matched, index)
		}
	}
	if len(matched) > 0 {
		return matched, false
	}
	if anyLocalValue {
		return nil, true
	}
	return candidates, false
}

func hasAliyunOSSTiming(detail assetbiz.AliyunBillOSSDetailTimingEnrichment) bool {
	return strings.TrimSpace(detail.PaymentTime) != "" ||
		strings.TrimSpace(detail.UsageStartTime) != "" ||
		strings.TrimSpace(detail.UsageEndTime) != "" ||
		strings.TrimSpace(detail.ServicePeriod) != "" ||
		strings.TrimSpace(detail.ServicePeriodUnit) != ""
}

func missingAliyunOSSTimingUpdates(record *assetbiz.CloudBillRecord, detail assetbiz.AliyunBillOSSDetailTimingEnrichment) map[string]any {
	return missingAliyunTimingUpdates(record, assetbiz.AliyunBillTimingEnrichment{
		PaymentTime:       detail.PaymentTime,
		UsageStartTime:    detail.UsageStartTime,
		UsageEndTime:      detail.UsageEndTime,
		ServicePeriod:     detail.ServicePeriod,
		ServicePeriodUnit: detail.ServicePeriodUnit,
	})
}

func findAliyunTimingTarget(
	detail assetbiz.AliyunBillTimingEnrichment,
	directKeys, providerRecordKeys, resourceProductKeys map[string][]int,
) (recordIndex int, found, ambiguous bool) {
	providerRecordID := strings.TrimSpace(detail.ProviderRecordID)
	subOrderID := strings.TrimSpace(detail.SubOrderID)
	if providerRecordID != "" {
		if subOrderID != "" {
			if candidates, exists := directKeys[aliyunTimingIdentity(providerRecordID, subOrderID)]; exists {
				return uniqueAliyunTimingCandidate(candidates)
			}
		} else if candidates, exists := providerRecordKeys[providerRecordID]; exists {
			return uniqueAliyunTimingCandidate(candidates)
		}
		// A detailed bill that has a stable provider identity must never fall
		// back to a weaker resource/product match when that identity cannot be
		// found. Otherwise a provider-side record mismatch could enrich a
		// different bill row that happens to share the same resource.
		return 0, false, false
	}
	if key := aliyunTimingResourceProductKey(detail.ResourceID, detail.ProductCode); key != "" {
		if candidates, exists := resourceProductKeys[key]; exists {
			return uniqueAliyunTimingCandidate(candidates)
		}
	}
	return 0, false, false
}

func uniqueAliyunTimingCandidate(candidates []int) (recordIndex int, found, ambiguous bool) {
	if len(candidates) == 1 {
		return candidates[0], true, false
	}
	if len(candidates) > 1 {
		return 0, false, true
	}
	return 0, false, false
}

func aliyunTimingIdentity(providerRecordID, subOrderID string) string {
	providerRecordID = strings.TrimSpace(providerRecordID)
	if providerRecordID == "" {
		return ""
	}
	return providerRecordID + "\x1f" + strings.TrimSpace(subOrderID)
}

func aliyunTimingResourceProductKey(resourceID, productCode string) string {
	resourceID = strings.TrimSpace(resourceID)
	productCode = strings.TrimSpace(productCode)
	if resourceID == "" || productCode == "" {
		return ""
	}
	return resourceID + "\x1f" + productCode
}

func hasAliyunTiming(detail assetbiz.AliyunBillTimingEnrichment) bool {
	return strings.TrimSpace(detail.PaymentTime) != "" ||
		strings.TrimSpace(detail.UsageStartTime) != "" ||
		strings.TrimSpace(detail.UsageEndTime) != "" ||
		strings.TrimSpace(detail.ServicePeriod) != "" ||
		strings.TrimSpace(detail.ServicePeriodUnit) != ""
}

func missingAliyunTimingUpdates(record *assetbiz.CloudBillRecord, detail assetbiz.AliyunBillTimingEnrichment) map[string]any {
	updates := make(map[string]any, 5)
	if strings.TrimSpace(record.PaymentTime) == "" && strings.TrimSpace(detail.PaymentTime) != "" {
		updates["payment_time"] = strings.TrimSpace(detail.PaymentTime)
	}
	if strings.TrimSpace(record.UsageStartTime) == "" && strings.TrimSpace(detail.UsageStartTime) != "" {
		updates["usage_start_time"] = strings.TrimSpace(detail.UsageStartTime)
	}
	if strings.TrimSpace(record.UsageEndTime) == "" && strings.TrimSpace(detail.UsageEndTime) != "" {
		updates["usage_end_time"] = strings.TrimSpace(detail.UsageEndTime)
	}
	if strings.TrimSpace(record.ServicePeriod) == "" && strings.TrimSpace(detail.ServicePeriod) != "" {
		updates["service_period"] = strings.TrimSpace(detail.ServicePeriod)
	}
	if strings.TrimSpace(record.ServicePeriodUnit) == "" && strings.TrimSpace(detail.ServicePeriodUnit) != "" {
		updates["service_period_unit"] = strings.TrimSpace(detail.ServicePeriodUnit)
	}
	return updates
}

func (r *cloudBillingRepo) ListRecords(ctx context.Context, query assetbiz.CloudBillQuery) ([]*assetbiz.CloudBillRecord, int64, error) {
	var records []*assetbiz.CloudBillRecord
	var total int64

	db := r.filteredRecords(ctx, query)
	// Keep source snapshots intact, but omit Tencent Cloud zero-payable detail
	// rows from the resource list by default. This condition is deliberately
	// applied here instead of filteredRecords so overview and breakdown
	// aggregates continue to represent the complete stored billing snapshot.
	if !query.IncludeTencentZero {
		db = db.Where("(provider <> ? OR amount <> ?)", assetbiz.CloudBillingProviderTencent, 0)
	}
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
	if err := db.Order("billing_month DESC, amount DESC, id DESC").Offset((query.Page - 1) * query.PageSize).Limit(query.PageSize).Find(&records).Error; err != nil {
		return nil, 0, err
	}
	return records, total, nil
}

func (r *cloudBillingRepo) GetOverview(ctx context.Context, query assetbiz.CloudBillQuery) (*assetbiz.CloudBillOverviewAggregate, error) {
	type aggregateRow struct {
		TotalAmount        float64      `gorm:"column:total_amount"`
		OriginalAmount     float64      `gorm:"column:original_amount"`
		DiscountAmount     float64      `gorm:"column:discount_amount"`
		CashAmount         float64      `gorm:"column:cash_amount"`
		RecordCount        int64        `gorm:"column:record_count"`
		AccountCount       int64        `gorm:"column:account_count"`
		MatchedRecordCount int64        `gorm:"column:matched_record_count"`
		MatchedAmount      float64      `gorm:"column:matched_amount"`
		LatestSyncedAt     sql.NullTime `gorm:"column:latest_synced_at"`
	}

	var row aggregateRow
	err := r.filteredRecords(ctx, query).Select(`
		COALESCE(SUM(amount), 0) AS total_amount,
		COALESCE(SUM(original_amount), 0) AS original_amount,
		COALESCE(SUM(discount_amount), 0) AS discount_amount,
		COALESCE(SUM(cash_amount), 0) AS cash_amount,
		COUNT(*) AS record_count,
		COUNT(DISTINCT CASE WHEN provider = 'amap' THEN 1000000000 + amap_billing_source_id ELSE cloud_account_id END) AS account_count,
		COALESCE(SUM(CASE WHEN (provider = 'amap' AND (NULLIF(project_name, '') IS NOT NULL OR NULLIF(cost_center, '') IS NOT NULL)) OR (provider <> 'amap' AND host_id IS NOT NULL) THEN 1 ELSE 0 END), 0) AS matched_record_count,
		COALESCE(SUM(CASE WHEN (provider = 'amap' AND (NULLIF(project_name, '') IS NOT NULL OR NULLIF(cost_center, '') IS NOT NULL)) OR (provider <> 'amap' AND host_id IS NOT NULL) THEN amount ELSE 0 END), 0) AS matched_amount,
		MAX(synced_at) AS latest_synced_at
	`).Scan(&row).Error
	if err != nil {
		return nil, err
	}

	result := &assetbiz.CloudBillOverviewAggregate{
		TotalAmount:        row.TotalAmount,
		OriginalAmount:     row.OriginalAmount,
		DiscountAmount:     row.DiscountAmount,
		CashAmount:         row.CashAmount,
		RecordCount:        row.RecordCount,
		AccountCount:       row.AccountCount,
		MatchedRecordCount: row.MatchedRecordCount,
		MatchedAmount:      row.MatchedAmount,
	}
	if row.LatestSyncedAt.Valid {
		value := row.LatestSyncedAt.Time
		result.LatestSyncedAt = &value
	}
	return result, nil
}

func (r *cloudBillingRepo) ListBreakdown(ctx context.Context, query assetbiz.CloudBillQuery, dimension string, limit int) ([]*assetbiz.CloudBillBreakdown, error) {
	if limit <= 0 || limit > 100 {
		limit = 20
	}

	groupBy := ""
	selectColumns := ""
	switch strings.TrimSpace(dimension) {
	case "account":
		groupBy = "provider, cloud_account_id, amap_billing_source_id"
		selectColumns = "CASE WHEN provider = 'amap' THEN CONCAT('amap:', amap_billing_source_id) ELSE CAST(cloud_account_id AS CHAR) END AS `key`, CASE WHEN provider = 'amap' THEN CONCAT('高德费用源 #', amap_billing_source_id) ELSE CAST(cloud_account_id AS CHAR) END AS name"
	case "provider":
		groupBy = "provider"
		selectColumns = "provider AS `key`, provider AS name"
	case "product":
		groupBy = "product_code, product_name"
		selectColumns = "COALESCE(NULLIF(product_code, ''), product_name) AS `key`, COALESCE(NULLIF(product_name, ''), product_code) AS name"
	case "region":
		groupBy = "region, region_name"
		selectColumns = "COALESCE(NULLIF(region, ''), region_name) AS `key`, COALESCE(NULLIF(region_name, ''), region) AS name"
	case "payment_mode":
		groupBy = "payment_mode"
		selectColumns = "payment_mode AS `key`, payment_mode AS name"
	default:
		return nil, fmt.Errorf("不支持的费用汇总维度: %s", dimension)
	}

	rows := make([]*assetbiz.CloudBillBreakdown, 0)
	err := r.filteredRecords(ctx, query).Select(selectColumns + `,
		COALESCE(SUM(amount), 0) AS amount,
		COALESCE(SUM(original_amount), 0) AS original_amount,
		COALESCE(SUM(discount_amount), 0) AS discount_amount,
		COUNT(*) AS record_count`).Group(groupBy).Order("amount DESC").Limit(limit).Scan(&rows).Error
	if err != nil {
		return nil, err
	}
	for _, row := range rows {
		row.Dimension = dimension
	}
	return rows, nil
}

func (r *cloudBillingRepo) CreateSyncJob(ctx context.Context, job *assetbiz.CloudBillSyncJob) error {
	return r.db.WithContext(ctx).Create(job).Error
}

func (r *cloudBillingRepo) UpdateSyncJob(ctx context.Context, job *assetbiz.CloudBillSyncJob) error {
	return r.db.WithContext(ctx).Save(job).Error
}

func (r *cloudBillingRepo) ListSyncJobs(ctx context.Context, query assetbiz.CloudBillSyncJobQuery) ([]*assetbiz.CloudBillSyncJob, int64, error) {
	var jobs []*assetbiz.CloudBillSyncJob
	var total int64
	db := r.db.WithContext(ctx).Model(&assetbiz.CloudBillSyncJob{})
	if query.BillingMonth != "" {
		db = db.Where("billing_month = ?", query.BillingMonth)
	}
	if query.AccountID > 0 {
		db = db.Where("cloud_account_id = ?", query.AccountID)
	}
	if query.AmapSourceID > 0 {
		db = db.Where("amap_billing_source_id = ?", query.AmapSourceID)
	}
	if query.Status != "" {
		db = db.Where("status = ?", query.Status)
	}
	if err := db.Count(&total).Error; err != nil {
		return nil, 0, err
	}
	if query.Page <= 0 {
		query.Page = 1
	}
	if query.PageSize <= 0 {
		query.PageSize = 20
	}
	if query.PageSize > 100 {
		query.PageSize = 100
	}
	if err := db.Order("created_at DESC, id DESC").Offset((query.Page - 1) * query.PageSize).Limit(query.PageSize).Find(&jobs).Error; err != nil {
		return nil, 0, err
	}
	return jobs, total, nil
}

func (r *cloudBillingRepo) filteredRecords(ctx context.Context, query assetbiz.CloudBillQuery) *gorm.DB {
	db := r.db.WithContext(ctx).Model(&assetbiz.CloudBillRecord{})
	if value := strings.TrimSpace(query.BillingMonth); value != "" {
		db = db.Where("billing_month = ?", value)
	}
	if value := strings.TrimSpace(query.Provider); value != "" {
		db = db.Where("provider = ?", value)
	}
	if query.AccountID > 0 {
		db = db.Where("cloud_account_id = ?", query.AccountID)
	}
	if query.AmapSourceID > 0 {
		db = db.Where("amap_billing_source_id = ?", query.AmapSourceID)
	}
	if value := strings.TrimSpace(query.Product); value != "" {
		like := "%" + value + "%"
		db = db.Where("product_code LIKE ? OR product_name LIKE ?", like, like)
	}
	if value := strings.TrimSpace(query.Region); value != "" {
		like := "%" + value + "%"
		db = db.Where("region LIKE ? OR region_name LIKE ?", like, like)
	}
	if value := strings.TrimSpace(query.Keyword); value != "" {
		like := "%" + value + "%"
		db = db.Where("resource_id LIKE ? OR resource_name LIKE ? OR product_name LIKE ? OR billing_item LIKE ? OR project_name LIKE ? OR cost_center LIKE ?", like, like, like, like, like, like)
	}
	switch strings.TrimSpace(query.MatchStatus) {
	case "matched":
		db = db.Where("(provider = ? AND (NULLIF(project_name, '') IS NOT NULL OR NULLIF(cost_center, '') IS NOT NULL)) OR (provider <> ? AND host_id IS NOT NULL)", assetbiz.CloudBillingProviderAmap, assetbiz.CloudBillingProviderAmap)
	case "unmatched":
		db = db.Where("(provider = ? AND COALESCE(NULLIF(project_name, ''), NULLIF(cost_center, '')) IS NULL) OR (provider <> ? AND host_id IS NULL)", assetbiz.CloudBillingProviderAmap, assetbiz.CloudBillingProviderAmap)
	}
	return db
}
