// Copyright (c) 2026 DYCloud J.
//
// Permission is hereby granted, free of charge, to any person obtaining a copy of
// this software and associated documentation files (the "Software"), to deal in
// the Software without restriction, including without limitation the rights to
// use, copy, modify, merge, publish, distribute, sublicense, and/or sell copies of
// the Software, and to permit persons to whom the Software is furnished to do so,
// subject to the following conditions:
//
// The above copyright notice and this permission notice shall be included in all
// copies or substantial portions of the Software.
//
// THE SOFTWARE IS PROVIDED "AS IS", WITHOUT WARRANTY OF ANY KIND, EXPRESS OR
// IMPLIED, INCLUDING BUT NOT LIMITED TO THE WARRANTIES OF MERCHANTABILITY, FITNESS
// FOR A PARTICULAR PURPOSE AND NONINFRINGEMENT. IN NO EVENT SHALL THE AUTHORS OR
// COPYRIGHT HOLDERS BE LIABLE FOR ANY CLAIM, DAMAGES OR OTHER LIABILITY, WHETHER
// IN AN ACTION OF CONTRACT, TORT OR OTHERWISE, ARISING FROM, OUT OF OR IN
// CONNECTION WITH THE SOFTWARE OR THE USE OR OTHER DEALINGS IN THE SOFTWARE.

package mfa

import (
	"context"
	"fmt"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/ydcloud-dy/opshub/internal/biz/mfa"
	"github.com/ydcloud-dy/opshub/internal/biz/rbac"
	rbacservice "github.com/ydcloud-dy/opshub/internal/service/rbac"
)

// Service MFA服务
type Service struct {
	useCase     *mfa.UseCase
	authService *rbacservice.AuthService
	userUseCase *rbac.UserUseCase
}

// NewService 创建MFA服务
func NewService(useCase *mfa.UseCase, authService *rbacservice.AuthService, userUseCase *rbac.UserUseCase) *Service {
	return &Service{
		useCase:     useCase,
		authService: authService,
		userUseCase: userUseCase,
	}
}

type SetupRequest struct {
	CurrentCode string `json:"currentCode" binding:"omitempty,min=6,max=8"`
}

// MFALoginRequest MFA登录请求
type MFALoginRequest struct {
	MFAToken       string `json:"mfaToken" binding:"required"`
	Code           string `json:"code" binding:"required"`
	RememberDevice bool   `json:"rememberDevice"`
}

// EnableRequest 启用MFA请求
type EnableRequest struct {
	EnrollmentID string `json:"enrollmentId" binding:"required,len=64"`
	Code         string `json:"code" binding:"required,len=6"`
}

// DisableRequest 禁用MFA请求
type DisableRequest struct {
	Code string `json:"code" binding:"required,min=6,max=8"`
}

// ValidateRequest 验证码验证请求
type ValidateRequest struct {
	Code string `json:"code" binding:"required"`
}

// RegenerateBackupRequest 重新生成备用码请求
type RegenerateBackupRequest struct {
	Code string `json:"code" binding:"required,min=6,max=8"`
}

// getClientIP 获取客户端IP
func getClientIP(c *gin.Context) string {
	ip := c.ClientIP()
	if ip == "" {
		ip = c.GetHeader("X-Real-IP")
	}
	if ip == "" {
		ip = c.GetHeader("X-Forwarded-For")
		if ip != "" {
			// 取第一个IP
			for i, r := range ip {
				if r == ',' {
					ip = ip[:i]
					break
				}
			}
		}
	}
	return ip
}

// GetClientIP 导出获取客户端IP函数
func GetClientIP(c *gin.Context) string {
	return getClientIP(c)
}

// MFAStatusResponse MFA状态响应
type MFAStatusResponse struct {
	IsEnabled  bool   `json:"isEnabled"`
	MFAType    string `json:"mfaType"`
	HasBackup  bool   `json:"hasBackup"`
	VerifiedAt string `json:"verifiedAt,omitempty"`
}

// GetStatus 获取MFA状态
func (s *Service) GetStatus(ctx context.Context, userID uint) (*MFAStatusResponse, error) {
	mfa, err := s.useCase.GetMFAStatus(ctx, userID)
	if err != nil {
		return nil, err
	}

	if mfa == nil {
		return &MFAStatusResponse{IsEnabled: false}, nil
	}

	return &MFAStatusResponse{
		IsEnabled:  mfa.IsEnabled(),
		MFAType:    "totp",
		HasBackup:  mfa.BackupCodes != "",
		VerifiedAt: "",
	}, nil
}

func (s *Service) EnableMFA(ctx context.Context, userID uint, version uint64, enrollmentID, code, ipAddress, userAgent string) ([]string, error) {
	return s.useCase.VerifyAndEnableMFA(ctx, userID, version, enrollmentID, code, ipAddress, userAgent, false)
}

func (s *Service) DisableMFA(ctx context.Context, userID uint, version uint64, code, ipAddress, userAgent string) error {
	return s.useCase.DisableMFA(ctx, userID, version, code, ipAddress, userAgent)
}

func (s *Service) RegenerateBackupCodes(ctx context.Context, userID uint, version uint64, code, ipAddress, userAgent string) ([]string, error) {
	return s.useCase.RegenerateBackupCodes(ctx, userID, version, code, ipAddress, userAgent)
}

type MFALoginResponse struct {
	Token       string        `json:"token"`
	User        *rbac.SysUser `json:"user"`
	DeviceToken string        `json:"-"`
	SessionTTL  time.Duration `json:"-"`
}

func (s *Service) MFALogin(ctx context.Context, mfaToken, code, ipAddress, userAgent string, rememberDevice bool, skipDuration int) (*MFALoginResponse, error) {
	claims, err := s.authService.ParseMFAToken(mfaToken)
	if err != nil || s.authService.CheckPendingMFAUser(ctx, claims) != nil {
		return nil, fmt.Errorf("验证已失效，请重新登录")
	}
	if !rememberDevice {
		skipDuration = 0
	}
	valid, deviceToken, err := s.useCase.VerifyLoginMFA(ctx, claims.UserID, claims.TokenVersion, code, ipAddress, userAgent, skipDuration)
	if !valid || err != nil {
		return nil, mfa.ErrVerificationCode
	}
	user, err := s.userUseCase.GetByID(ctx, claims.UserID)
	if err != nil || user.Status != 1 || user.TokenVersion != claims.TokenVersion {
		return nil, fmt.Errorf("验证已失效，请重新登录")
	}
	token, ttl, err := s.authService.IssueSession(ctx, user.ID, user.Username, user.TokenVersion)
	if err != nil {
		return nil, err
	}
	publicUser := *user
	publicUser.Password = ""
	return &MFALoginResponse{Token: token, User: &publicUser, DeviceToken: deviceToken, SessionTTL: ttl}, nil
}

func (s *Service) SetupMFA(ctx context.Context, userID uint, username string, version uint64, currentCode string) (*mfa.MFASetupResponse, error) {
	return s.useCase.SetupMFA(ctx, userID, username, version, currentCode, false)
}
