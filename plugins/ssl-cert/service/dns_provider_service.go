package service

import (
	"context"
	"encoding/json"
	"fmt"
	"time"

	"github.com/ydcloud-dy/opshub/plugins/ssl-cert/model"
	"github.com/ydcloud-dy/opshub/plugins/ssl-cert/provider/dns"
	"github.com/ydcloud-dy/opshub/plugins/ssl-cert/repository"
	"gorm.io/gorm"
)

// DNSProviderService DNS服务商服务
type DNSProviderService struct {
	db         *gorm.DB
	repo       *repository.DNSProviderRepository
	dnsFactory *dns.Factory
}

// NewDNSProviderService 创建DNS服务商服务
func NewDNSProviderService(db *gorm.DB) *DNSProviderService {
	return &DNSProviderService{
		db:         db,
		repo:       repository.NewDNSProviderRepository(db),
		dnsFactory: dns.NewFactory(),
	}
}

// CreateDNSProviderRequest 创建DNS服务商请求
type CreateDNSProviderRequest struct {
	Name     string      `json:"name"`
	Provider string      `json:"provider"`
	Config   interface{} `json:"config"`
	Email    string      `json:"email"`
	Phone    string      `json:"phone"`
	Enabled  bool        `json:"enabled"`
}

// CreateDNSProvider 创建DNS服务商
func (s *DNSProviderService) CreateDNSProvider(ctx context.Context, req *CreateDNSProviderRequest) (*model.DNSProvider, error) {
	// 序列化配置
	configJSON, err := json.Marshal(req.Config)
	if err != nil {
		return nil, fmt.Errorf("marshal config failed: %w", err)
	}

	provider := &model.DNSProvider{
		Name:     req.Name,
		Provider: req.Provider,
		Config:   string(configJSON),
		Email:    req.Email,
		Phone:    req.Phone,
		Enabled:  req.Enabled,
	}

	if err := s.repo.Create(ctx, provider); err != nil {
		return nil, fmt.Errorf("create dns provider failed: %w", err)
	}

	return provider, nil
}

// GetDNSProvider 获取DNS服务商
func (s *DNSProviderService) GetDNSProvider(ctx context.Context, id uint) (*model.DNSProvider, error) {
	return s.repo.GetByID(ctx, id)
}

// ListDNSProviders DNS服务商列表
func (s *DNSProviderService) ListDNSProviders(ctx context.Context, page, pageSize int, filters map[string]interface{}) ([]model.DNSProvider, int64, error) {
	return s.repo.List(ctx, page, pageSize, filters)
}

// ListAllDNSProviders 获取所有启用的DNS服务商
func (s *DNSProviderService) ListAllDNSProviders(ctx context.Context) ([]model.DNSProvider, error) {
	return s.repo.ListAll(ctx)
}

// UpdateDNSProvider 更新DNS服务商
func (s *DNSProviderService) UpdateDNSProvider(ctx context.Context, id uint, updates map[string]interface{}) error {
	return s.repo.Update(ctx, id, func(provider *model.DNSProvider) error {
		if name, ok := updates["name"].(string); ok {
			provider.Name = name
		}
		if enabled, ok := updates["enabled"].(bool); ok {
			provider.Enabled = enabled
		}
		if email, ok := updates["email"].(string); ok {
			provider.Email = email
		}
		if phone, ok := updates["phone"].(string); ok {
			provider.Phone = phone
		}
		if config, ok := updates["config"]; ok && config != nil {
			patch, ok := config.(map[string]interface{})
			if !ok {
				return fmt.Errorf("DNS 配置必须是对象")
			}
			var saved map[string]interface{}
			if err := json.Unmarshal([]byte(provider.Config), &saved); err != nil {
				return fmt.Errorf("无法读取已保存的 DNS 配置")
			}
			if saved == nil {
				saved = make(map[string]interface{})
			}
			for key, value := range patch {
				if !publicDNSConfigField(key) && value == maskedDNSConfig {
					continue
				}
				saved[key] = value
			}
			configJSON, err := json.Marshal(saved)
			if err != nil {
				return fmt.Errorf("无法保存 DNS 配置")
			}
			provider.Config = string(configJSON)
		}

		return nil
	})
}

// DeleteDNSProvider 删除DNS服务商
func (s *DNSProviderService) DeleteDNSProvider(ctx context.Context, id uint) error {
	return s.repo.Delete(ctx, id)
}

// TestDNSProvider 测试DNS服务商连接
func (s *DNSProviderService) TestDNSProvider(ctx context.Context, id uint) error {
	provider, err := s.repo.GetByID(ctx, id)
	if err != nil {
		return fmt.Errorf("get dns provider failed: %w", err)
	}

	dnsP, err := s.dnsFactory.Create(provider)
	if err != nil {
		return fmt.Errorf("create dns provider failed: %w", err)
	}

	err = dnsP.TestConnection(ctx)
	now := time.Now()
	if err != nil {
		s.repo.UpdateTestResult(ctx, id, false, &now)
		return fmt.Errorf("test connection failed: %w", err)
	}

	s.repo.UpdateTestResult(ctx, id, true, &now)
	return nil
}

// GetDNSProviderConfig 获取DNS服务商配置(脱敏)
func (s *DNSProviderService) GetDNSProviderConfig(ctx context.Context, id uint) (map[string]interface{}, error) {
	provider, err := s.repo.GetByID(ctx, id)
	if err != nil {
		return nil, err
	}

	var config map[string]interface{}
	if err := json.Unmarshal([]byte(provider.Config), &config); err != nil {
		return nil, fmt.Errorf("unmarshal config failed: %w", err)
	}

	maskDNSConfig(config)

	return config, nil
}

// DNSProviderDetailResponse DNS服务商详情响应(包含配置)
type DNSProviderDetailResponse struct {
	ID         uint                   `json:"id"`
	Name       string                 `json:"name"`
	Provider   string                 `json:"provider"`
	Config     map[string]interface{} `json:"config"`
	Email      string                 `json:"email"`
	Phone      string                 `json:"phone"`
	Enabled    bool                   `json:"enabled"`
	LastTestAt *time.Time             `json:"last_test_at"`
	LastTestOK bool                   `json:"last_test_ok"`
}

// GetDNSProviderDetail 获取DNS服务商详情(包含完整配置,用于编辑)
func (s *DNSProviderService) GetDNSProviderDetail(ctx context.Context, id uint) (*DNSProviderDetailResponse, error) {
	provider, err := s.repo.GetByID(ctx, id)
	if err != nil {
		return nil, err
	}

	var config map[string]interface{}
	if err := json.Unmarshal([]byte(provider.Config), &config); err != nil {
		return nil, fmt.Errorf("unmarshal config failed: %w", err)
	}

	maskDNSConfig(config)
	return &DNSProviderDetailResponse{
		ID:         provider.ID,
		Name:       provider.Name,
		Provider:   provider.Provider,
		Config:     config,
		Email:      provider.Email,
		Phone:      provider.Phone,
		Enabled:    provider.Enabled,
		LastTestAt: provider.LastTestAt,
		LastTestOK: provider.LastTestOK,
	}, nil
}

const maskedDNSConfig = "******"

func publicDNSConfigField(key string) bool {
	switch key {
	case "region", "region_id", "email":
		return true
	default:
		return false
	}
}

func maskDNSConfig(config map[string]interface{}) {
	for key, value := range config {
		if !publicDNSConfigField(key) && value != nil && value != "" {
			config[key] = maskedDNSConfig
		}
	}
}
