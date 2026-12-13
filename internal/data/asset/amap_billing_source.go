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
	"time"

	assetbiz "github.com/ydcloud-dy/opshub/internal/biz/asset"
	"gorm.io/gorm"
)

type amapBillingSourceRepo struct {
	db *gorm.DB
}

func NewAmapBillingSourceRepo(db *gorm.DB) assetbiz.AmapBillingSourceRepo {
	return &amapBillingSourceRepo{db: db}
}

func (r *amapBillingSourceRepo) Create(ctx context.Context, source *assetbiz.AmapBillingSource) error {
	return r.db.WithContext(ctx).Create(source).Error
}

func (r *amapBillingSourceRepo) Update(ctx context.Context, source *assetbiz.AmapBillingSource) error {
	return r.db.WithContext(ctx).Save(source).Error
}

// Delete uses a hard delete because the row contains an encrypted browser
// session. Removing a source must remove the session material, not merely hide
// it behind a soft-delete timestamp.
func (r *amapBillingSourceRepo) Delete(ctx context.Context, id uint) error {
	return r.db.WithContext(ctx).Unscoped().Delete(&assetbiz.AmapBillingSource{}, id).Error
}

func (r *amapBillingSourceRepo) GetByID(ctx context.Context, id uint) (*assetbiz.AmapBillingSource, error) {
	var source assetbiz.AmapBillingSource
	if err := r.db.WithContext(ctx).First(&source, id).Error; err != nil {
		return nil, err
	}
	return &source, nil
}

func (r *amapBillingSourceRepo) List(ctx context.Context) ([]*assetbiz.AmapBillingSource, error) {
	items := make([]*assetbiz.AmapBillingSource, 0)
	if err := r.db.WithContext(ctx).Order("id DESC").Find(&items).Error; err != nil {
		return nil, err
	}
	return items, nil
}

func (r *amapBillingSourceRepo) ListEnabled(ctx context.Context) ([]*assetbiz.AmapBillingSource, error) {
	items := make([]*assetbiz.AmapBillingSource, 0)
	if err := r.db.WithContext(ctx).
		Where("enabled = ?", true).
		Order("id ASC").
		Find(&items).Error; err != nil {
		return nil, err
	}
	return items, nil
}

func (r *amapBillingSourceRepo) UpdateVerification(ctx context.Context, id uint, verifiedAt *time.Time, lastError string) error {
	updates := map[string]any{
		"last_verified_at": verifiedAt,
		"last_error":       lastError,
	}
	return r.db.WithContext(ctx).Model(&assetbiz.AmapBillingSource{}).Where("id = ?", id).Updates(updates).Error
}

func (r *amapBillingSourceRepo) UpdateRuntimeState(ctx context.Context, id uint, syncedAt, probedAt *time.Time, probeSummary, lastError string) error {
	updates := map[string]any{
		"last_error": lastError,
	}
	if syncedAt != nil {
		updates["last_sync_at"] = syncedAt
	}
	if probedAt != nil {
		updates["last_probed_at"] = probedAt
		updates["last_probe_summary"] = probeSummary
	}
	return r.db.WithContext(ctx).Model(&assetbiz.AmapBillingSource{}).Where("id = ?", id).Updates(updates).Error
}
