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
	"fmt"

	assetbiz "github.com/ydcloud-dy/opshub/internal/biz/asset"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

type amapServiceUsageRepo struct {
	db *gorm.DB
}

func NewAmapServiceUsageRepo(db *gorm.DB) assetbiz.AmapServiceUsageRepo {
	return &amapServiceUsageRepo{db: db}
}

// UpsertSnapshots refreshes the same source/service/day in place. The source
// system may expose a live counter, so retaining the latest observation for a
// day is more useful than creating duplicate rows on every manual refresh.
func (r *amapServiceUsageRepo) UpsertSnapshots(ctx context.Context, items []*assetbiz.AmapServiceUsageSnapshot) error {
	if len(items) == 0 {
		return nil
	}
	if r == nil || r.db == nil {
		return fmt.Errorf("高德服务用量仓储未初始化")
	}
	rows := make([]assetbiz.AmapServiceUsageSnapshot, 0, len(items))
	for _, item := range items {
		if item == nil || item.AmapBillingSourceID == 0 || item.ServiceKey == "" || item.ObservedDate == "" {
			continue
		}
		rows = append(rows, *item)
	}
	if len(rows) == 0 {
		return nil
	}
	return r.db.WithContext(ctx).Clauses(clause.OnConflict{
		Columns: []clause.Column{
			{Name: "amap_billing_source_id"},
			{Name: "service_key"},
			{Name: "observed_date"},
		},
		DoUpdates: clause.AssignmentColumns([]string{
			"updated_at",
			"observed_at",
			"service_name",
			"product_code",
			"used_quantity",
			"total_quantity",
			"remaining_quantity",
			"usage_percent",
			"usage_unit",
			"purchase_channel",
			"available_apis",
			"billing_period",
			"expires_at",
			"data_quality_status",
			"data_quality_message",
			"source_endpoint",
		}),
	}).Create(&rows).Error
}

// ListLatest returns the newest snapshot for each source/service pair. Query
// ordering is deliberately explicit so callers do not accidentally show an
// old counter after a same-day refresh.
func (r *amapServiceUsageRepo) ListLatest(ctx context.Context, query assetbiz.AmapServiceUsageQuery) ([]*assetbiz.AmapServiceUsageSnapshot, error) {
	if r == nil || r.db == nil {
		return nil, fmt.Errorf("高德服务用量仓储未初始化")
	}
	rows := make([]*assetbiz.AmapServiceUsageSnapshot, 0)
	db := r.db.WithContext(ctx).Order("observed_at DESC").Order("id DESC")
	if query.AmapBillingSourceID > 0 {
		db = db.Where("amap_billing_source_id = ?", query.AmapBillingSourceID)
	}
	if err := db.Find(&rows).Error; err != nil {
		return nil, err
	}
	result := make([]*assetbiz.AmapServiceUsageSnapshot, 0, len(rows))
	seen := make(map[string]struct{}, len(rows))
	for _, row := range rows {
		if row == nil {
			continue
		}
		key := fmt.Sprintf("%d:%s", row.AmapBillingSourceID, row.ServiceKey)
		if _, ok := seen[key]; ok {
			continue
		}
		seen[key] = struct{}{}
		result = append(result, row)
	}
	return result, nil
}
