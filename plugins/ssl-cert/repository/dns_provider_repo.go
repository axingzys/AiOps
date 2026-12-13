package repository

import (
	"context"
	"errors"

	assetdata "github.com/ydcloud-dy/opshub/internal/data/asset"
	"github.com/ydcloud-dy/opshub/plugins/ssl-cert/model"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

// DNSProviderRepository DNS服务商仓库
type DNSProviderRepository struct {
	db *gorm.DB
}

// NewDNSProviderRepository 创建DNS服务商仓库
func NewDNSProviderRepository(db *gorm.DB) *DNSProviderRepository {
	return &DNSProviderRepository{db: db}
}

// Create 创建DNS服务商
func (r *DNSProviderRepository) Create(ctx context.Context, provider *model.DNSProvider) error {
	stored := *provider
	plaintext := stored.Config
	stored.Config = ""
	err := r.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		if err := tx.Create(&stored).Error; err != nil {
			return err
		}
		cfg, err := assetdata.EncryptCompatibleResourceSecret(ctx, tx, assetdata.SSLDNSProviderConfigScope, stored.ID, plaintext)
		if err != nil {
			return errors.New("DNS 配置加密失败")
		}
		return tx.Model(&stored).UpdateColumn("config", cfg).Error
	})
	if err != nil {
		return err
	}
	stored.Config = plaintext
	*provider = stored
	return nil
}

// Update 更新DNS服务商
func (r *DNSProviderRepository) Update(ctx context.Context, id uint, modify func(*model.DNSProvider) error) error {
	return r.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		var provider model.DNSProvider
		if err := tx.Clauses(clause.Locking{Strength: "UPDATE"}).First(&provider, id).Error; err != nil {
			return err
		}
		if err := r.readConfig(ctx, &provider); err != nil {
			return err
		}
		if err := modify(&provider); err != nil {
			return err
		}
		encrypted, err := assetdata.EncryptCompatibleResourceSecret(ctx, tx, assetdata.SSLDNSProviderConfigScope, provider.ID, provider.Config)
		if err != nil {
			return errors.New("DNS 配置加密失败")
		}
		provider.Config = encrypted
		return tx.Model(&provider).Select("name", "enabled", "email", "phone", "config").Updates(&provider).Error
	})
}

// Delete 删除DNS服务商
func (r *DNSProviderRepository) Delete(ctx context.Context, id uint) error {
	return r.db.WithContext(ctx).Delete(&model.DNSProvider{}, id).Error
}

// GetByID 根据ID获取DNS服务商
func (r *DNSProviderRepository) GetByID(ctx context.Context, id uint) (*model.DNSProvider, error) {
	var provider model.DNSProvider
	err := r.db.WithContext(ctx).First(&provider, id).Error
	if err != nil {
		return nil, err
	}
	if err := r.readConfig(ctx, &provider); err != nil {
		return nil, err
	}
	return &provider, nil
}

func (r *DNSProviderRepository) readConfig(ctx context.Context, provider *model.DNSProvider) error {
	config, err := assetdata.ReadCompatibleResourceSecret(ctx, r.db, assetdata.SSLDNSProviderConfigScope, provider.ID, provider.Config)
	if err != nil {
		return errors.New("DNS 配置解密失败")
	}
	provider.Config = config
	return nil
}

// List DNS服务商列表
func (r *DNSProviderRepository) List(ctx context.Context, page, pageSize int, filters map[string]interface{}) ([]model.DNSProvider, int64, error) {
	var providers []model.DNSProvider
	var total int64

	query := r.db.WithContext(ctx).Model(&model.DNSProvider{})

	// 应用过滤条件
	if name, ok := filters["name"].(string); ok && name != "" {
		query = query.Where("name LIKE ?", "%"+name+"%")
	}
	if providerType, ok := filters["provider"].(string); ok && providerType != "" {
		query = query.Where("provider = ?", providerType)
	}
	if enabled, ok := filters["enabled"].(bool); ok {
		query = query.Where("enabled = ?", enabled)
	}

	// 计数
	if err := query.Count(&total).Error; err != nil {
		return nil, 0, err
	}

	// 分页查询
	offset := (page - 1) * pageSize
	err := query.Offset(offset).Limit(pageSize).Omit("config").
		Order("created_at DESC").
		Find(&providers).Error
	if err != nil {
		return nil, 0, err
	}

	return providers, total, nil
}

// ListAll 获取所有DNS服务商
func (r *DNSProviderRepository) ListAll(ctx context.Context) ([]model.DNSProvider, error) {
	var providers []model.DNSProvider
	err := r.db.WithContext(ctx).Omit("config").
		Where("enabled = ?", true).
		Order("name ASC").
		Find(&providers).Error
	if err != nil {
		return nil, err
	}
	return providers, nil
}

// UpdateTestResult 更新测试结果
func (r *DNSProviderRepository) UpdateTestResult(ctx context.Context, id uint, ok bool, testAt interface{}) error {
	updates := map[string]interface{}{
		"last_test_ok": ok,
		"last_test_at": testAt,
	}
	return r.db.WithContext(ctx).Model(&model.DNSProvider{}).Where("id = ?", id).Updates(updates).Error
}
