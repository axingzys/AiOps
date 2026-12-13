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
	"crypto/aes"
	"crypto/cipher"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"strings"
	"time"

	"gorm.io/gorm"
)

const (
	CloudBillingProviderAmap = "amap"

	amapBillingSourceSecretPrefix = "amap-cookie:v1:"
	amapBillingRolesEndpoint      = "https://console.amap.com/api/dev/user/get-roles"
)

// AmapBillingSource is a provider-specific, read-only billing data source.
// It deliberately lives outside CloudAccount: cloud accounts are used for
// resource discovery and host import, while this source only supplies API/SaaS
// cost data. EncryptedSessionCookie is never serialized to clients.
type AmapBillingSource struct {
	gorm.Model
	Name                   string     `gorm:"type:varchar(100);not null" json:"name"`
	AuthorizationReference string     `gorm:"column:authorization_reference;type:varchar(255);not null" json:"authorizationReference"`
	EncryptedSessionCookie string     `gorm:"column:encrypted_session_cookie;type:text;not null" json:"-"`
	CookieUpdatedAt        *time.Time `gorm:"column:cookie_updated_at" json:"cookieUpdatedAt,omitempty"`
	CookieExpiresAt        *time.Time `gorm:"column:cookie_expires_at" json:"cookieExpiresAt,omitempty"`
	DefaultProjectName     string     `gorm:"column:default_project_name;type:varchar(255)" json:"defaultProjectName,omitempty"`
	DefaultCostCenter      string     `gorm:"column:default_cost_center;type:varchar(255)" json:"defaultCostCenter,omitempty"`
	Enabled                bool       `gorm:"not null;default:true;index" json:"enabled"`
	AutoSyncEnabled        bool       `gorm:"column:auto_sync_enabled;not null;default:true;index" json:"autoSyncEnabled"`
	LastVerifiedAt         *time.Time `gorm:"column:last_verified_at" json:"lastVerifiedAt,omitempty"`
	LastSyncAt             *time.Time `gorm:"column:last_sync_at" json:"lastSyncAt,omitempty"`
	// LastProbedAt/Summary retain only safe field-shape information from the
	// fixed read-only billing endpoint. Neither response values nor Cookie
	// material are stored here.
	LastProbedAt     *time.Time `gorm:"column:last_probed_at" json:"lastProbedAt,omitempty"`
	LastProbeSummary string     `gorm:"column:last_probe_summary;type:varchar(1000)" json:"lastProbeSummary,omitempty"`
	LastError        string     `gorm:"column:last_error;type:varchar(1000)" json:"lastError,omitempty"`
}

func (AmapBillingSource) TableName() string {
	return "amap_billing_sources"
}

// AmapBillingSourceRequest never returns its sessionCookie to callers. It is
// accepted only when an administrator creates a source or deliberately rotates
// the authorized browser session.
type AmapBillingSourceRequest struct {
	Name                   string `json:"name"`
	AuthorizationReference string `json:"authorizationReference"`
	SessionCookie          string `json:"sessionCookie"`
	CookieExpiresAt        string `json:"cookieExpiresAt"`
	DefaultProjectName     string `json:"defaultProjectName"`
	DefaultCostCenter      string `json:"defaultCostCenter"`
	Enabled                bool   `json:"enabled"`
	AutoSyncEnabled        bool   `json:"autoSyncEnabled"`
}

// AmapBillingSourceVO is intentionally the only source shape exposed from the
// HTTP API. CookieConfigured provides operational feedback without leaking any
// portion of an active session credential.
type AmapBillingSourceVO struct {
	ID                      uint   `json:"id"`
	Name                    string `json:"name"`
	Provider                string `json:"provider"`
	AuthorizationReference  string `json:"authorizationReference"`
	CookieConfigured        bool   `json:"cookieConfigured"`
	CookieUpdatedAt         string `json:"cookieUpdatedAt,omitempty"`
	CookieExpiresAt         string `json:"cookieExpiresAt,omitempty"`
	DefaultProjectName      string `json:"defaultProjectName,omitempty"`
	DefaultCostCenter       string `json:"defaultCostCenter,omitempty"`
	Enabled                 bool   `json:"enabled"`
	AutoSyncEnabled         bool   `json:"autoSyncEnabled"`
	LastVerifiedAt          string `json:"lastVerifiedAt,omitempty"`
	LastSyncAt              string `json:"lastSyncAt,omitempty"`
	LastProbedAt            string `json:"lastProbedAt,omitempty"`
	LastProbeSummary        string `json:"lastProbeSummary,omitempty"`
	LastError               string `json:"lastError,omitempty"`
	AuthorizationStatus     string `json:"authorizationStatus"`
	AuthorizationStatusText string `json:"authorizationStatusText"`
	CreatedAt               string `json:"createdAt,omitempty"`
	UpdatedAt               string `json:"updatedAt,omitempty"`
}

// AmapBillingSessionVerifier verifies an already-authorized browser session
// through one small read-only console endpoint. It deliberately returns no
// response body and never logs the session Cookie.
type AmapBillingSessionVerifier interface {
	Verify(ctx context.Context, sessionCookie string) error
}

// AmapBillingSyncLock serializes a source/month collection without treating a
// SaaS source as a CloudAccount. It contains no browser-session material.
type AmapBillingSyncLock struct {
	gorm.Model
	AmapBillingSourceID uint       `gorm:"column:amap_billing_source_id;not null;uniqueIndex:uk_amap_bill_sync_lock_source_month" json:"amapBillingSourceId"`
	BillingMonth        string     `gorm:"column:billing_month;type:char(7);not null;uniqueIndex:uk_amap_bill_sync_lock_source_month" json:"billingMonth"`
	LeaseToken          string     `gorm:"column:lease_token;type:varchar(128);not null;default:'';index" json:"-"`
	LeaseUntil          *time.Time `gorm:"column:lease_until;index" json:"leaseUntil,omitempty"`
}

func (AmapBillingSyncLock) TableName() string {
	return "amap_billing_sync_locks"
}

type amapBillingSessionVerifier struct {
	endpoint string
	client   *http.Client
}

func NewAmapBillingSessionVerifier() AmapBillingSessionVerifier {
	return newAmapBillingSessionVerifier(amapBillingRolesEndpoint, nil)
}

func newAmapBillingSessionVerifier(endpoint string, client *http.Client) *amapBillingSessionVerifier {
	if client == nil {
		client = &http.Client{
			Timeout: 15 * time.Second,
			// The session credential is intended only for the explicitly
			// configured Amap endpoint. Do not follow a redirect to a login page
			// or another host with a request that originally contained Cookie.
			CheckRedirect: func(*http.Request, []*http.Request) error {
				return http.ErrUseLastResponse
			},
		}
	}
	return &amapBillingSessionVerifier{endpoint: endpoint, client: client}
}

func (v *amapBillingSessionVerifier) Verify(ctx context.Context, sessionCookie string) error {
	sessionCookie, err := normalizeAmapSessionCookie(sessionCookie)
	if err != nil {
		return err
	}
	if v == nil || strings.TrimSpace(v.endpoint) == "" || v.client == nil {
		return fmt.Errorf("高德会话验证器未初始化")
	}

	req, err := http.NewRequestWithContext(ctx, http.MethodGet, v.endpoint, nil)
	if err != nil {
		return fmt.Errorf("创建高德会话验证请求失败")
	}
	req.Header.Set("Accept", "application/json")
	req.Header.Set("Cookie", sessionCookie)

	resp, err := v.client.Do(req)
	if err != nil {
		return fmt.Errorf("请求高德会话验证接口失败")
	}
	defer resp.Body.Close()
	if resp.StatusCode < http.StatusOK || resp.StatusCode >= http.StatusMultipleChoices {
		return fmt.Errorf("高德会话未授权或已过期（HTTP %d）", resp.StatusCode)
	}

	const maxResponseBytes = 1024 * 1024
	var payload struct {
		Code *int `json:"code"`
	}
	decoder := json.NewDecoder(io.LimitReader(resp.Body, maxResponseBytes))
	if err := decoder.Decode(&payload); err != nil || payload.Code == nil || *payload.Code != 0 {
		return fmt.Errorf("高德会话未授权或已过期")
	}
	return nil
}

type amapBillingSecretSealer struct {
	key []byte
}

func newAmapBillingSecretSealer(serverSecret []byte) (*amapBillingSecretSealer, error) {
	if len(serverSecret) == 0 {
		return nil, fmt.Errorf("高德账单会话加密密钥未配置")
	}
	keyMaterial := make([]byte, 0, len("opshub/amap-billing-source/v1\n")+len(serverSecret))
	keyMaterial = append(keyMaterial, "opshub/amap-billing-source/v1\n"...)
	keyMaterial = append(keyMaterial, serverSecret...)
	sum := sha256.Sum256(keyMaterial)
	return &amapBillingSecretSealer{key: sum[:]}, nil
}

func (s *amapBillingSecretSealer) Seal(plaintext string) (string, error) {
	if s == nil || len(s.key) == 0 {
		return "", fmt.Errorf("高德账单会话加密器未初始化")
	}
	block, err := aes.NewCipher(s.key)
	if err != nil {
		return "", err
	}
	gcm, err := cipher.NewGCM(block)
	if err != nil {
		return "", err
	}
	nonce := make([]byte, gcm.NonceSize())
	if _, err := io.ReadFull(rand.Reader, nonce); err != nil {
		return "", err
	}
	ciphertext := gcm.Seal(nonce, nonce, []byte(plaintext), []byte("opshub:amap-billing-session:v1"))
	return amapBillingSourceSecretPrefix + base64.RawURLEncoding.EncodeToString(ciphertext), nil
}

func (s *amapBillingSecretSealer) Open(encoded string) (string, error) {
	if s == nil || len(s.key) == 0 {
		return "", fmt.Errorf("高德账单会话加密器未初始化")
	}
	if !strings.HasPrefix(strings.TrimSpace(encoded), amapBillingSourceSecretPrefix) {
		return "", fmt.Errorf("高德账单会话密文格式无效")
	}
	raw, err := base64.RawURLEncoding.DecodeString(strings.TrimPrefix(strings.TrimSpace(encoded), amapBillingSourceSecretPrefix))
	if err != nil {
		return "", fmt.Errorf("高德账单会话密文无效")
	}
	block, err := aes.NewCipher(s.key)
	if err != nil {
		return "", err
	}
	gcm, err := cipher.NewGCM(block)
	if err != nil {
		return "", err
	}
	if len(raw) < gcm.NonceSize() {
		return "", fmt.Errorf("高德账单会话密文无效")
	}
	plaintext, err := gcm.Open(nil, raw[:gcm.NonceSize()], raw[gcm.NonceSize():], []byte("opshub:amap-billing-session:v1"))
	if err != nil {
		return "", fmt.Errorf("无法解密高德账单会话")
	}
	return string(plaintext), nil
}

func normalizeAmapSessionCookie(value string) (string, error) {
	value = strings.TrimSpace(value)
	if strings.HasPrefix(strings.ToLower(value), "cookie:") {
		value = strings.TrimSpace(value[len("cookie:"):])
	}
	if value == "" {
		return "", fmt.Errorf("请填写高德授权 Cookie")
	}
	if strings.ContainsAny(value, "\r\n") {
		return "", fmt.Errorf("高德授权 Cookie 格式无效")
	}
	if len(value) > 16384 || !strings.Contains(value, "=") {
		return "", fmt.Errorf("高德授权 Cookie 格式无效")
	}
	return value, nil
}

func parseAmapCookieExpiry(value string) (*time.Time, error) {
	value = strings.TrimSpace(value)
	if value == "" {
		return nil, nil
	}
	formats := []string{time.RFC3339, "2006-01-02 15:04:05"}
	for _, format := range formats {
		parsed, err := time.ParseInLocation(format, value, time.Local)
		if err == nil {
			return &parsed, nil
		}
	}
	return nil, fmt.Errorf("Cookie 预计失效时间格式应为 YYYY-MM-DD HH:mm:ss 或 RFC3339")
}

func toAmapBillingSourceVO(source *AmapBillingSource) *AmapBillingSourceVO {
	if source == nil {
		return nil
	}
	formatTime := func(value *time.Time) string {
		if value == nil || value.IsZero() {
			return ""
		}
		return value.Format("2006-01-02 15:04:05")
	}
	status, statusText := amapBillingAuthorizationStatus(source, time.Now())
	return &AmapBillingSourceVO{
		ID:                      source.ID,
		Name:                    source.Name,
		Provider:                CloudBillingProviderAmap,
		AuthorizationReference:  source.AuthorizationReference,
		CookieConfigured:        strings.TrimSpace(source.EncryptedSessionCookie) != "",
		CookieUpdatedAt:         formatTime(source.CookieUpdatedAt),
		CookieExpiresAt:         formatTime(source.CookieExpiresAt),
		DefaultProjectName:      source.DefaultProjectName,
		DefaultCostCenter:       source.DefaultCostCenter,
		Enabled:                 source.Enabled,
		AutoSyncEnabled:         source.AutoSyncEnabled,
		LastVerifiedAt:          formatTime(source.LastVerifiedAt),
		LastSyncAt:              formatTime(source.LastSyncAt),
		LastProbedAt:            formatTime(source.LastProbedAt),
		LastProbeSummary:        source.LastProbeSummary,
		LastError:               source.LastError,
		AuthorizationStatus:     status,
		AuthorizationStatusText: statusText,
		CreatedAt:               source.CreatedAt.Format("2006-01-02 15:04:05"),
		UpdatedAt:               source.UpdatedAt.Format("2006-01-02 15:04:05"),
	}
}

func amapBillingAuthorizationStatus(source *AmapBillingSource, now time.Time) (string, string) {
	if source == nil || !source.Enabled {
		return "disabled", "已停用"
	}
	if strings.TrimSpace(source.EncryptedSessionCookie) == "" {
		return "missing", "未配置 Cookie"
	}
	if source.CookieExpiresAt != nil && !source.CookieExpiresAt.IsZero() {
		if !source.CookieExpiresAt.After(now) {
			return "expired", "Cookie 已到预计失效时间"
		}
		if source.CookieExpiresAt.Before(now.Add(72 * time.Hour)) {
			return "expiring", "Cookie 即将失效"
		}
	}
	if strings.TrimSpace(source.LastError) != "" {
		return "attention", "需要检查授权或账单读取状态"
	}
	if source.LastVerifiedAt == nil || source.LastVerifiedAt.IsZero() {
		return "unverified", "待验证授权"
	}
	return "active", "授权可用"
}
