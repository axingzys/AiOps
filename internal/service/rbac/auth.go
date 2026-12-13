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

package rbac

import (
	"context"
	"errors"
	"time"

	"github.com/golang-jwt/jwt/v5"
	"github.com/ydcloud-dy/opshub/internal/biz/rbac"
)

const (
	authTokenType         = "auth"
	mfaTokenType          = "mfa"
	mfaSetupTokenType     = "mfa_setup"
	defaultSessionTimeout = time.Hour
	mfaTokenTimeout       = 5 * time.Minute
)

var ErrInvalidSession = errors.New("登录会话无效或已过期")

type JwtClaims struct {
	UserID       uint   `json:"user_id"`
	Username     string `json:"username"`
	TokenType    string `json:"token_type"`
	TokenVersion uint64 `json:"token_version"`
	jwt.RegisteredClaims
}

type MFAJwtClaims = JwtClaims

type AuthService struct {
	secretKey     string
	roleUseCase   *rbac.RoleUseCase
	sessionPolicy func(context.Context) (time.Duration, bool, error)
	mfaEnrolled   func(context.Context, uint) (bool, error)
	sessionUser   func(context.Context, uint) (bool, uint64, error)
}

func NewAuthService(secretKey string, roleUseCase *rbac.RoleUseCase) *AuthService {
	return &AuthService{secretKey: secretKey, roleUseCase: roleUseCase}
}

func (s *AuthService) SetSessionUserLookup(lookup func(context.Context, uint) (bool, uint64, error)) {
	s.sessionUser = lookup
}

func (s *AuthService) GenerateToken(userID uint, username string) (string, error) {
	token, _, err := s.IssueSession(context.Background(), userID, username, 0)
	return token, err
}

func (s *AuthService) IssueSession(ctx context.Context, userID uint, username string, version uint64) (string, time.Duration, error) {
	ttl, requireMFA, err := s.currentSessionPolicy(ctx)
	if err != nil {
		return "", 0, err
	}
	if err := s.checkSessionUser(ctx, userID, version); err != nil {
		return "", 0, err
	}
	if err := s.requireEnrollment(ctx, userID, requireMFA); err != nil {
		return "", 0, err
	}
	token, err := s.signToken(userID, username, version, authTokenType, ttl)
	return token, ttl, err
}

func (s *AuthService) currentSessionPolicy(ctx context.Context) (time.Duration, bool, error) {
	if s.sessionPolicy == nil {
		return defaultSessionTimeout, false, nil
	}
	return s.sessionPolicy(ctx)
}

func (s *AuthService) requireEnrollment(ctx context.Context, id uint, required bool) error {
	if !required {
		return nil
	}
	if s.mfaEnrolled == nil {
		return errors.New("MFA服务未初始化")
	}
	enrolled, err := s.mfaEnrolled(ctx, id)
	if err != nil {
		return err
	}
	if !enrolled {
		return ErrInvalidSession
	}
	return nil
}

func (s *AuthService) ValidateSession(ctx context.Context, claims *JwtClaims) error {
	if claims == nil || claims.TokenType != authTokenType || claims.IssuedAt == nil || claims.ExpiresAt == nil {
		return ErrInvalidSession
	}
	ttl, requireMFA, err := s.currentSessionPolicy(ctx)
	if err != nil {
		return err
	}
	now := time.Now()
	if claims.IssuedAt.After(now) || !now.Before(claims.ExpiresAt.Time) || !now.Before(claims.IssuedAt.Add(ttl)) {
		return ErrInvalidSession
	}
	if err := s.checkSessionUser(ctx, claims.UserID, claims.TokenVersion); err != nil {
		return err
	}
	return s.requireEnrollment(ctx, claims.UserID, requireMFA)
}

func (s *AuthService) CheckPendingMFAUser(ctx context.Context, claims *MFAJwtClaims) error {
	if claims == nil || claims.ExpiresAt == nil || !time.Now().Before(claims.ExpiresAt.Time) {
		return ErrInvalidSession
	}
	return s.checkSessionUser(ctx, claims.UserID, claims.TokenVersion)
}

func (s *AuthService) checkSessionUser(ctx context.Context, id uint, version uint64) error {
	if id == 0 {
		return ErrInvalidSession
	}
	if s.sessionUser == nil {
		return nil
	}
	active, currentVersion, err := s.sessionUser(ctx, id)
	if err != nil {
		return err
	}
	if !active || currentVersion != version {
		return ErrInvalidSession
	}
	return nil
}

func (s *AuthService) signToken(userID uint, username string, version uint64, kind string, ttl time.Duration) (string, error) {
	now := time.Now()
	claims := JwtClaims{
		UserID: userID, Username: username, TokenType: kind, TokenVersion: version,
		RegisteredClaims: jwt.RegisteredClaims{
			ExpiresAt: jwt.NewNumericDate(now.Add(ttl)),
			IssuedAt:  jwt.NewNumericDate(now),
			NotBefore: jwt.NewNumericDate(now),
		},
	}
	return jwt.NewWithClaims(jwt.SigningMethodHS256, claims).SignedString([]byte(s.secretKey))
}

func (s *AuthService) parseToken(tokenString, kind string) (*JwtClaims, error) {
	claims := &JwtClaims{}
	token, err := jwt.ParseWithClaims(tokenString, claims, func(*jwt.Token) (any, error) {
		return []byte(s.secretKey), nil
	}, jwt.WithValidMethods([]string{jwt.SigningMethodHS256.Alg()}), jwt.WithExpirationRequired(), jwt.WithIssuedAt())
	if err != nil || !token.Valid || claims.UserID == 0 || claims.TokenType != kind || claims.IssuedAt == nil {
		return nil, ErrInvalidSession
	}
	return claims, nil
}

func (s *AuthService) ParseToken(tokenString string) (*JwtClaims, error) {
	return s.parseToken(tokenString, authTokenType)
}

func (s *AuthService) GenerateMFAToken(userID uint, username string, versions ...uint64) (string, error) {
	var version uint64
	if len(versions) != 0 {
		version = versions[0]
	}
	return s.signToken(userID, username, version, mfaTokenType, mfaTokenTimeout)
}

func (s *AuthService) ParseMFAToken(tokenString string) (*MFAJwtClaims, error) {
	return s.parseToken(tokenString, mfaTokenType)
}

func (s *AuthService) GenerateMFASetupToken(userID uint, username string, version uint64) (string, error) {
	return s.signToken(userID, username, version, mfaSetupTokenType, mfaTokenTimeout)
}

func (s *AuthService) ParseMFASetupToken(tokenString string) (*MFAJwtClaims, error) {
	return s.parseToken(tokenString, mfaSetupTokenType)
}
