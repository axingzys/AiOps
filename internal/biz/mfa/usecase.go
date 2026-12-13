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
	"crypto/aes"
	"crypto/cipher"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"time"

	appLogger "github.com/ydcloud-dy/opshub/pkg/logger"
	"go.uber.org/zap"
)

// UseCase MFA用例
type UseCase struct {
	repo       Repository
	issuer     string // TOTP发行者名称
	encryptKey []byte // AES加密密钥（32字节）
}

// NewUseCase 创建MFA用例
func NewUseCase(repo Repository, issuer string, encryptKey []byte) *UseCase {
	// 确保密钥长度为32字节
	if len(encryptKey) > 32 {
		encryptKey = encryptKey[:32]
	} else if len(encryptKey) < 32 {
		padded := make([]byte, 32)
		copy(padded, encryptKey)
		encryptKey = padded
	}
	return &UseCase{
		repo:       repo,
		issuer:     issuer,
		encryptKey: encryptKey,
	}
}

var (
	ErrSessionChanged   = errors.New("登录会话已变化，请重新登录")
	ErrVerificationCode = errors.New("验证码错误")
)

const enrollmentTimeout = 5 * time.Minute

// SetupMFA stages a new factor. An existing factor remains active until the
// new code is confirmed. A setup-only login cannot replace an existing factor.
func (uc *UseCase) SetupMFA(ctx context.Context, userID uint, username string, version uint64, currentCode string, initialOnly bool) (*MFASetupResponse, error) {
	secret, err := GenerateSecret()
	if err != nil {
		return nil, err
	}
	qr, err := GenerateQRCodeImage(secret, uc.issuer, username)
	if err != nil {
		return nil, err
	}
	encrypted, err := uc.encrypt(secret)
	if err != nil {
		return nil, err
	}
	id, err := uc.GenerateDeviceToken()
	if err != nil {
		return nil, err
	}

	err = uc.repo.WithUserSession(ctx, userID, version, func(repo Repository) error {
		setting, err := repo.GetUserMFA(ctx, userID)
		if err != nil {
			return err
		}
		if setting != nil && setting.IsEnabled() {
			if initialOnly {
				return errors.New("已启用两步验证，请重新登录")
			}
			valid, err := uc.validateCode(ctx, repo, setting, currentCode)
			if err != nil {
				return err
			}
			if !valid {
				return ErrVerificationCode
			}
		}
		create := setting == nil
		if create {
			setting = &UserMFA{UserID: userID}
		}
		expires := time.Now().Add(enrollmentTimeout)
		setting.PendingSecret = encrypted
		setting.EnrollmentID = id
		setting.EnrollmentExpiresAt = &expires
		setting.EnrollmentVersion = version
		if create {
			return repo.CreateMFA(ctx, setting)
		}
		return repo.UpdateMFA(ctx, setting)
	})
	if err != nil {
		return nil, err
	}
	return &MFASetupResponse{Secret: secret, QRCodeURL: qr, ManualCode: secret, EnrollmentID: id}, nil
}

func (uc *UseCase) VerifyAndEnableMFA(ctx context.Context, userID uint, version uint64, enrollmentID, code, ipAddress, userAgent string, initialOnly bool) ([]string, error) {
	var backup []string
	err := uc.repo.WithUserSession(ctx, userID, version, func(repo Repository) error {
		setting, err := repo.GetUserMFA(ctx, userID)
		if err != nil {
			return err
		}
		if setting == nil || enrollmentID == "" || setting.EnrollmentID != enrollmentID ||
			setting.EnrollmentVersion != version || setting.EnrollmentExpiresAt == nil ||
			!time.Now().Before(*setting.EnrollmentExpiresAt) || (initialOnly && setting.IsEnabled()) {
			return errors.New("两步验证设置已失效，请重新开始")
		}
		secret, err := uc.decrypt(setting.PendingSecret)
		if err != nil {
			return err
		}
		if !ValidateTOTP(secret, code) {
			return ErrVerificationCode
		}
		backup, err = uc.replaceBackupCodes(setting)
		if err != nil {
			return err
		}
		setting.TOTPSecret = setting.PendingSecret
		setting.TOTPEnabled = true
		setting.TOTPVerified = true
		clearEnrollment(setting)
		if err := repo.UpdateMFA(ctx, setting); err != nil {
			return err
		}
		return repo.DeleteUserTrustedDevices(ctx, userID)
	})
	uc.recordMFALog(ctx, userID, "enable", ipAddress, userAgent, err == nil)
	if err != nil {
		return nil, err
	}
	return backup, nil
}

func clearEnrollment(setting *UserMFA) {
	setting.PendingSecret = ""
	setting.EnrollmentID = ""
	setting.EnrollmentExpiresAt = nil
	setting.EnrollmentVersion = 0
}

func (uc *UseCase) VerifyLoginMFA(ctx context.Context, userID uint, version uint64, code, ipAddress, userAgent string, rememberSeconds int) (bool, string, error) {
	valid := false
	deviceToken := ""
	err := uc.repo.WithUserSession(ctx, userID, version, func(repo Repository) error {
		setting, err := repo.GetUserMFA(ctx, userID)
		if err != nil {
			return err
		}
		valid, err = uc.validateCode(ctx, repo, setting, code)
		if err != nil {
			return err
		}
		if valid && rememberSeconds > 0 {
			deviceToken, err = uc.saveTrustedDevice(ctx, repo, userID, version, userAgent, ipAddress, rememberSeconds)
			if err != nil {
				appLogger.Warn("MFA信任设备保存失败", zap.Uint("userID", userID))
			}
		}
		return nil
	})
	uc.recordMFALog(ctx, userID, "verify", ipAddress, userAgent, err == nil && valid)
	if err != nil {
		return false, "", err
	}
	if deviceToken != "" {
		go func() { _ = uc.repo.DeleteExpiredTrustedDevices(context.Background()) }()
	}
	return valid, deviceToken, nil
}

func (uc *UseCase) validateCode(ctx context.Context, repo Repository, setting *UserMFA, code string) (bool, error) {
	if setting == nil || !setting.IsEnabled() {
		return false, errors.New("MFA未启用")
	}
	secret, err := uc.decrypt(setting.TOTPSecret)
	if err != nil {
		return false, err
	}
	if ValidateTOTP(secret, code) {
		return true, nil
	}
	if setting.BackupCodes == "" {
		return false, nil
	}
	raw, err := uc.decrypt(setting.BackupCodes)
	if err != nil {
		return false, err
	}
	var codes []BackupCode
	if err := json.Unmarshal([]byte(raw), &codes); err != nil {
		// Older records stored a simple array before usage state was written.
		var legacy []string
		if err := json.Unmarshal([]byte(raw), &legacy); err != nil {
			return false, err
		}
		codes = backupCodeRecords(legacy)
	}
	for i, backup := range codes {
		if backup.Code == code && !backup.Used {
			now := time.Now()
			codes[i].Used = true
			codes[i].UsedAt = &now
			if err := uc.storeBackupCodes(setting, codes); err != nil {
				return false, err
			}
			err := repo.UpdateMFA(ctx, setting)
			return err == nil, err
		}
	}
	return false, nil
}

func backupCodeRecords(codes []string) []BackupCode {
	records := make([]BackupCode, 0, len(codes))
	for _, code := range codes {
		records = append(records, BackupCode{Code: code})
	}
	return records
}

func (uc *UseCase) storeBackupCodes(setting *UserMFA, codes []BackupCode) error {
	data, err := json.Marshal(codes)
	if err != nil {
		return err
	}
	setting.BackupCodes, err = uc.encrypt(string(data))
	return err
}

func (uc *UseCase) replaceBackupCodes(setting *UserMFA) ([]string, error) {
	codes, err := GenerateBackupCodes(10)
	if err != nil {
		return nil, err
	}
	return codes, uc.storeBackupCodes(setting, backupCodeRecords(codes))
}

func (uc *UseCase) GetMFAStatus(ctx context.Context, userID uint) (*UserMFA, error) {
	return uc.repo.GetUserMFA(ctx, userID)
}

func (uc *UseCase) DisableMFA(ctx context.Context, userID uint, version uint64, code, ipAddress, userAgent string) error {
	err := uc.repo.WithUserSession(ctx, userID, version, func(repo Repository) error {
		setting, err := repo.GetUserMFA(ctx, userID)
		if err != nil {
			return err
		}
		valid, err := uc.validateCode(ctx, repo, setting, code)
		if err != nil {
			return err
		}
		if !valid {
			return ErrVerificationCode
		}
		if err := repo.DeleteMFA(ctx, userID); err != nil {
			return err
		}
		return repo.DeleteUserTrustedDevices(ctx, userID)
	})
	uc.recordMFALog(ctx, userID, "disable", ipAddress, userAgent, err == nil)
	return err
}

func (uc *UseCase) RegenerateBackupCodes(ctx context.Context, userID uint, version uint64, code, ipAddress, userAgent string) ([]string, error) {
	var backup []string
	err := uc.repo.WithUserSession(ctx, userID, version, func(repo Repository) error {
		setting, err := repo.GetUserMFA(ctx, userID)
		if err != nil {
			return err
		}
		valid, err := uc.validateCode(ctx, repo, setting, code)
		if err != nil {
			return err
		}
		if !valid {
			return ErrVerificationCode
		}
		backup, err = uc.replaceBackupCodes(setting)
		if err != nil {
			return err
		}
		return repo.UpdateMFA(ctx, setting)
	})
	uc.recordMFALog(ctx, userID, "regenerate", ipAddress, userAgent, err == nil)
	if err != nil {
		return nil, err
	}
	return backup, nil
}

func (uc *UseCase) ResetUserMFA(ctx context.Context, userID uint) error {
	return uc.repo.ResetForUser(ctx, userID)
}

func (uc *UseCase) recordMFALog(ctx context.Context, userID uint, action, ipAddress, userAgent string, success bool) {
	_ = uc.repo.CreateLog(ctx, &MFALog{
		UserID: userID, MFAType: MFATypeTOTP, Action: action,
		IPAddress: ipAddress, UserAgent: userAgent, Success: success,
	})
}

// encrypt AES-GCM加密
func (uc *UseCase) encrypt(plaintext string) (string, error) {
	block, err := aes.NewCipher(uc.encryptKey)
	if err != nil {
		return "", err
	}

	gcm, err := cipher.NewGCM(block)
	if err != nil {
		return "", err
	}

	nonce := make([]byte, gcm.NonceSize())
	if _, err := rand.Read(nonce); err != nil {
		return "", err
	}

	ciphertext := gcm.Seal(nonce, nonce, []byte(plaintext), nil)
	return fmt.Sprintf("%x", ciphertext), nil
}

// decrypt AES-GCM解密
func (uc *UseCase) decrypt(ciphertext string) (string, error) {
	block, err := aes.NewCipher(uc.encryptKey)
	if err != nil {
		return "", err
	}

	gcm, err := cipher.NewGCM(block)
	if err != nil {
		return "", err
	}

	nonceSize := gcm.NonceSize()
	data := []byte(ciphertext)
	if len(data) < nonceSize*2 {
		return "", fmt.Errorf("密文太短")
	}

	// 解析十六进制
	nonce := make([]byte, nonceSize)
	ciphertextBytes := make([]byte, (len(data)-nonceSize*2)/2)

	for i := 0; i < nonceSize; i++ {
		_, err := fmt.Sscanf(string(data[i*2:(i+1)*2]), "%02x", &nonce[i])
		if err != nil {
			return "", err
		}
	}

	for i := 0; i < len(ciphertextBytes); i++ {
		_, err := fmt.Sscanf(string(data[(nonceSize+i)*2:(nonceSize+i+1)*2]), "%02x", &ciphertextBytes[i])
		if err != nil {
			return "", err
		}
	}

	plaintext, err := gcm.Open(nil, nonce, ciphertextBytes, nil)
	if err != nil {
		return "", err
	}

	return string(plaintext), nil
}

// IsMFAEnabled 检查用户是否启用了MFA
func (uc *UseCase) IsMFAEnabled(ctx context.Context, userID uint) bool {
	mfa, err := uc.repo.GetUserMFA(ctx, userID)
	if err != nil || mfa == nil {
		return false
	}
	return mfa.IsEnabled()
}

// GenerateDeviceToken 生成设备信任令牌
func (uc *UseCase) GenerateDeviceToken() (string, error) {
	b := make([]byte, 32)
	if _, err := rand.Read(b); err != nil {
		return "", err
	}
	return hex.EncodeToString(b), nil
}

// SaveTrustedDevice 保存信任设备
func (uc *UseCase) saveTrustedDevice(ctx context.Context, repo Repository, userID uint, version uint64, deviceName, ipAddress string, durationSeconds int) (string, error) {
	token, err := uc.GenerateDeviceToken()
	if err != nil {
		return "", fmt.Errorf("生成设备令牌失败: %w", err)
	}

	// 对token做hash存储，避免明文存储
	hashedToken := hashDeviceToken(token)

	device := &TrustedDevice{
		UserID:         userID,
		TokenVersion:   version,
		DeviceToken:    hashedToken,
		DeviceName:     deviceName,
		IPAddress:      ipAddress,
		LastVerifiedAt: time.Now(),
		ExpiresAt:      time.Now().Add(time.Duration(durationSeconds) * time.Second),
	}

	if err := repo.SaveTrustedDevice(ctx, device); err != nil {
		return "", fmt.Errorf("保存信任设备失败: %w", err)
	}

	return token, nil
}

// IsTrustedDevice 检查是否为信任设备
func (uc *UseCase) IsTrustedDevice(ctx context.Context, userID uint, version uint64, deviceToken string) bool {
	if deviceToken == "" {
		return false
	}

	hashedToken := hashDeviceToken(deviceToken)
	device, err := uc.repo.GetTrustedDevice(ctx, hashedToken)
	if err != nil || device == nil {
		return false
	}

	// 检查是否属于该用户且未过期
	if device.UserID != userID || device.TokenVersion != version || !device.IsValid() {
		return false
	}

	return true
}

// DeleteUserTrustedDevices 删除用户所有信任设备（禁用MFA时调用）
func (uc *UseCase) DeleteUserTrustedDevices(ctx context.Context, userID uint) error {
	return uc.repo.DeleteUserTrustedDevices(ctx, userID)
}

// hashDeviceToken 对设备令牌做SHA256哈希
func hashDeviceToken(token string) string {
	h := sha256.Sum256([]byte(token))
	return hex.EncodeToString(h[:])
}
