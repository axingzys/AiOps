// Copyright (c) 2026 DYCloud J.
//
// Permission is hereby granted, free of charge, to any person obtaining a copy
// of this software and associated documentation files (the "Software"), to deal
// in the Software without restriction, including without limitation the rights
// to use, copy, modify, merge, publish, distribute, sublicense, and/or sell
// copies of the Software, and to permit persons to whom the Software is
// furnished to do so, subject to the following conditions:
//
// The above copyright notice and this permission notice shall be included in
// all copies or substantial portions of the Software.

package asset

import (
	"context"
	"strings"
	"time"

	assetbiz "github.com/ydcloud-dy/opshub/internal/biz/asset"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

// amapBillingLockRepo owns short, renewable source/month leases. It does not
// contain a Cookie or any provider response data.
type amapBillingLockRepo struct {
	db *gorm.DB
}

func NewAmapBillingLockRepo(db *gorm.DB) assetbiz.AmapBillingLockRepo {
	return &amapBillingLockRepo{db: db}
}

func (r *amapBillingLockRepo) TryAcquire(ctx context.Context, sourceID uint, billingMonth, leaseToken string, leaseTTL time.Duration) (bool, error) {
	billingMonth = strings.TrimSpace(billingMonth)
	leaseToken = strings.TrimSpace(leaseToken)
	if sourceID == 0 || !validCloudBillBillingMonth(billingMonth) || leaseToken == "" {
		return false, nil
	}
	if leaseTTL <= 0 {
		leaseTTL = 35 * time.Minute
	}
	now := time.Now().UTC()
	leaseUntil := now.Add(leaseTTL)
	item := &assetbiz.AmapBillingSyncLock{
		AmapBillingSourceID: sourceID,
		BillingMonth:        billingMonth,
		LeaseToken:          leaseToken,
		LeaseUntil:          &leaseUntil,
	}
	result := r.db.WithContext(ctx).
		Clauses(clause.OnConflict{
			Columns:   []clause.Column{{Name: "amap_billing_source_id"}, {Name: "billing_month"}},
			DoNothing: true,
		}).
		Create(item)
	if result.Error != nil {
		return false, result.Error
	}
	if result.RowsAffected > 0 {
		return true, nil
	}

	result = r.db.WithContext(ctx).
		Unscoped().
		Model(&assetbiz.AmapBillingSyncLock{}).
		Where("amap_billing_source_id = ? AND billing_month = ?", sourceID, billingMonth).
		Where("deleted_at IS NOT NULL OR lease_token = ? OR lease_until IS NULL OR lease_until <= ?", leaseToken, now).
		Updates(map[string]any{
			"deleted_at":  nil,
			"lease_token": leaseToken,
			"lease_until": leaseUntil,
			"updated_at":  now,
		})
	if result.Error != nil {
		return false, result.Error
	}
	return result.RowsAffected > 0, nil
}

func (r *amapBillingLockRepo) Release(ctx context.Context, sourceID uint, billingMonth, leaseToken string) error {
	billingMonth = strings.TrimSpace(billingMonth)
	leaseToken = strings.TrimSpace(leaseToken)
	if sourceID == 0 || !validCloudBillBillingMonth(billingMonth) || leaseToken == "" {
		return nil
	}
	return r.db.WithContext(ctx).Unscoped().Model(&assetbiz.AmapBillingSyncLock{}).
		Where("amap_billing_source_id = ? AND billing_month = ? AND lease_token = ?", sourceID, billingMonth, leaseToken).
		Updates(map[string]any{"lease_token": "", "lease_until": nil, "updated_at": time.Now().UTC()}).Error
}
