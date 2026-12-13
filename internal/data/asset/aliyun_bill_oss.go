// Copyright (c) 2026 DYCloud J.
//
// Permission is hereby granted, free of charge, to any person obtaining a copy
// of this software and associated documentation files (the "Software"), to deal
// in the Software without restriction, including without limitation the rights
// to use, copy, modify, merge, publish, distribute, sublicense, and/or sell
// copies of the Software, and to permit persons to whom the Software is
// furnished to do so, subject to the following conditions:
//
// The above copyright notice and this permission notice shall be included in all
// copies or substantial portions of the Software.
//
// THE SOFTWARE IS PROVIDED "AS IS", WITHOUT WARRANTY OF ANY KIND, EXPRESS OR
// IMPLIED, INCLUDING BUT NOT LIMITED TO THE WARRANTIES OF MERCHANTABILITY,
// FITNESS FOR A PARTICULAR PURPOSE AND NONINFRINGEMENT. IN NO EVENT SHALL THE
// AUTHORS OR COPYRIGHT HOLDERS BE LIABLE FOR ANY CLAIM, DAMAGES OR OTHER
// LIABILITY, WHETHER IN AN ACTION OF CONTRACT, TORT OR OTHERWISE, ARISING FROM,
// OUT OF OR IN CONNECTION WITH THE SOFTWARE OR THE USE OR OTHER DEALINGS IN
// THE SOFTWARE.

package asset

import (
	"context"
	"errors"
	"strings"
	"time"

	assetbiz "github.com/ydcloud-dy/opshub/internal/biz/asset"
	"gorm.io/gorm"
)

type aliyunBillOSSSourceRepo struct {
	db *gorm.DB
}

func NewAliyunBillOSSSourceRepo(db *gorm.DB) assetbiz.AliyunBillOSSSourceRepo {
	return &aliyunBillOSSSourceRepo{db: db}
}

func (r *aliyunBillOSSSourceRepo) Create(ctx context.Context, source *assetbiz.AliyunBillOSSSource) error {
	if source == nil {
		return errors.New("阿里云 OSS 账单来源不能为空")
	}
	return r.db.WithContext(ctx).Create(source).Error
}

func (r *aliyunBillOSSSourceRepo) Update(ctx context.Context, source *assetbiz.AliyunBillOSSSource) error {
	if source == nil || source.ID == 0 {
		return errors.New("阿里云 OSS 账单来源不能为空")
	}
	return r.db.WithContext(ctx).Save(source).Error
}

// UpdateRuntimeState deliberately updates a narrow set of operational fields
// instead of saving a source instance read before a potentially long OSS call.
// This preserves concurrent administrator edits to bucket, endpoint, prefix,
// and account routing.
func (r *aliyunBillOSSSourceRepo) UpdateRuntimeState(ctx context.Context, id uint, scannedAt, importedAt *time.Time, lastError string) error {
	if id == 0 {
		return errors.New("阿里云 OSS 账单来源不能为空")
	}
	updates := map[string]any{
		"last_error": strings.TrimSpace(lastError),
	}
	if scannedAt != nil {
		updates["last_scanned_at"] = *scannedAt
	}
	if importedAt != nil {
		updates["last_imported_at"] = *importedAt
	}
	return r.db.WithContext(ctx).
		Model(&assetbiz.AliyunBillOSSSource{}).
		Where("id = ?", id).
		Updates(updates).Error
}

func (r *aliyunBillOSSSourceRepo) Delete(ctx context.Context, id uint) error {
	if id == 0 {
		return errors.New("阿里云 OSS 账单来源 ID 不能为空")
	}
	return r.db.WithContext(ctx).Delete(&assetbiz.AliyunBillOSSSource{}, id).Error
}

func (r *aliyunBillOSSSourceRepo) GetByID(ctx context.Context, id uint) (*assetbiz.AliyunBillOSSSource, error) {
	if id == 0 {
		return nil, errors.New("阿里云 OSS 账单来源 ID 不能为空")
	}
	var source assetbiz.AliyunBillOSSSource
	if err := r.db.WithContext(ctx).First(&source, id).Error; err != nil {
		return nil, err
	}
	return &source, nil
}

func (r *aliyunBillOSSSourceRepo) List(ctx context.Context) ([]*assetbiz.AliyunBillOSSSource, error) {
	var sources []*assetbiz.AliyunBillOSSSource
	if err := r.db.WithContext(ctx).Order("id DESC").Find(&sources).Error; err != nil {
		return nil, err
	}
	return sources, nil
}

func (r *aliyunBillOSSSourceRepo) CreateImport(ctx context.Context, item *assetbiz.AliyunBillOSSImport) error {
	if item == nil {
		return errors.New("阿里云 OSS 账单导入记录不能为空")
	}
	return r.db.WithContext(ctx).Create(item).Error
}

func (r *aliyunBillOSSSourceRepo) UpdateImport(ctx context.Context, item *assetbiz.AliyunBillOSSImport) error {
	if item == nil || item.ID == 0 {
		return errors.New("阿里云 OSS 账单导入记录不能为空")
	}
	return r.db.WithContext(ctx).Save(item).Error
}

func (r *aliyunBillOSSSourceRepo) GetImportByKey(ctx context.Context, importKey string) (*assetbiz.AliyunBillOSSImport, error) {
	importKey = strings.TrimSpace(importKey)
	if importKey == "" {
		return nil, errors.New("阿里云 OSS 账单导入键不能为空")
	}
	var item assetbiz.AliyunBillOSSImport
	if err := r.db.WithContext(ctx).Where("import_key = ?", importKey).First(&item).Error; err != nil {
		return nil, err
	}
	return &item, nil
}

func (r *aliyunBillOSSSourceRepo) GetLatestImportByContentKey(ctx context.Context, contentKey string) (*assetbiz.AliyunBillOSSImport, error) {
	contentKey = strings.TrimSpace(contentKey)
	if contentKey == "" {
		return nil, errors.New("阿里云 OSS 账单文件内容键不能为空")
	}
	var item assetbiz.AliyunBillOSSImport
	if err := r.db.WithContext(ctx).
		Where("content_key = ?", contentKey).
		Order("started_at DESC, id DESC").
		First(&item).Error; err != nil {
		return nil, err
	}
	return &item, nil
}

func (r *aliyunBillOSSSourceRepo) ListImports(ctx context.Context, query assetbiz.AliyunBillOSSImportQuery) ([]*assetbiz.AliyunBillOSSImport, int64, error) {
	var (
		items []*assetbiz.AliyunBillOSSImport
		total int64
	)
	db := r.db.WithContext(ctx).Model(&assetbiz.AliyunBillOSSImport{})
	if query.SourceID > 0 {
		db = db.Where("source_id = ?", query.SourceID)
	}
	if billingMonth := strings.TrimSpace(query.BillingMonth); billingMonth != "" {
		db = db.Where("billing_month = ?", billingMonth)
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
	if err := db.Order("started_at DESC, id DESC").Offset((query.Page - 1) * query.PageSize).Limit(query.PageSize).Find(&items).Error; err != nil {
		return nil, 0, err
	}
	return items, total, nil
}
