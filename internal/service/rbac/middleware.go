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
	"net/http"
	"strconv"
	"strings"

	"github.com/gin-gonic/gin"
	"github.com/ydcloud-dy/opshub/internal/biz/rbac"
	"github.com/ydcloud-dy/opshub/pkg/response"
)

const (
	UserIdKey   = "user_id"
	UsernameKey = "username"
)

// GetUserID 从上下文获取用户ID
func GetUserID(c *gin.Context) uint {
	if userID, exists := c.Get(UserIdKey); exists {
		if id, ok := userID.(uint); ok {
			return id
		}
	}
	return 0
}

// GetUsername 从上下文获取用户名
func GetUsername(c *gin.Context) string {
	if username, exists := c.Get(UsernameKey); exists {
		if name, ok := username.(string); ok {
			return name
		}
	}
	return ""
}

// AuthMiddleware JWT认证中间件
type AuthMiddleware struct {
	authService         *AuthService
	activeUserCheck     func(context.Context, uint) (bool, error)
	assetPermissionRepo rbac.AssetPermissionRepo
	menuUseCase         *rbac.MenuUseCase
}

func (m *AuthMiddleware) SetActiveUserCheck(check func(context.Context, uint) (bool, error)) {
	m.activeUserCheck = check
}

func NewAuthMiddleware(authService *AuthService) *AuthMiddleware {
	return &AuthMiddleware{
		authService: authService,
	}
}

// SetAssetPermissionRepo 设置资产权限仓储
func (m *AuthMiddleware) SetAssetPermissionRepo(repo rbac.AssetPermissionRepo) {
	m.assetPermissionRepo = repo
}

// SetMenuUseCase 设置菜单权限用例
func (m *AuthMiddleware) SetMenuUseCase(menuUseCase *rbac.MenuUseCase) {
	m.menuUseCase = menuUseCase
}

const sessionClaimsKey = "rbac_session_claims"

func GetSessionClaims(c *gin.Context) *JwtClaims {
	value, _ := c.Get(sessionClaimsKey)
	claims, _ := value.(*JwtClaims)
	return claims
}

func (m *AuthMiddleware) ValidateSession(ctx context.Context, claims *JwtClaims) error {
	if m.authService.sessionUser == nil && m.activeUserCheck == nil {
		return errors.New("账号状态检查未初始化")
	}
	if err := m.authService.ValidateSession(ctx, claims); err != nil {
		return err
	}
	if m.authService.sessionUser == nil {
		active, err := m.activeUserCheck(ctx, claims.UserID)
		if err != nil {
			return err
		}
		if !active {
			return ErrInvalidSession
		}
	}
	return nil
}

func assignSession(c *gin.Context, claims *JwtClaims) {
	c.Set(sessionClaimsKey, claims)
	c.Set(UserIdKey, claims.UserID)
	c.Set(UsernameKey, claims.Username)
	c.Set("userID", claims.UserID)
}

func bearerToken(c *gin.Context) string {
	scheme, value, _ := strings.Cut(c.GetHeader("Authorization"), " ")
	if strings.EqualFold(scheme, "Bearer") {
		return strings.TrimSpace(value)
	}
	return ""
}

// AuthRequired authenticates a current platform login session.
func (m *AuthMiddleware) AuthRequired() gin.HandlerFunc {
	return func(c *gin.Context) {
		token := bearerToken(c)
		if token == "" {
			token = kubernetesTerminalProtocolToken(c.Request)
		}
		if token == "" {
			token = c.Query("token")
		}
		if token == "" && desktopPlaybackCookiePath(c) {
			token, _ = c.Cookie(sessionCookieName)
		}

		claims, err := m.authService.ParseToken(token)
		if err == nil {
			err = m.ValidateSession(c.Request.Context(), claims)
		}
		if err != nil {
			if errors.Is(err, ErrInvalidSession) {
				response.ErrorCode(c, http.StatusUnauthorized, "未登录或会话已过期，请重新登录")
			} else {
				response.ErrorCode(c, http.StatusInternalServerError, "登录会话检查失败")
			}
			c.Abort()
			return
		}
		assignSession(c, claims)
		c.Next()
	}
}

// OptionalAuth authenticates a browser redirect when a current login is available.
func (m *AuthMiddleware) OptionalAuth() gin.HandlerFunc {
	return func(c *gin.Context) {
		token := bearerToken(c)
		if token == "" {
			token = c.Query("token")
		}
		if token == "" && c.Request.URL.Path == oauthSessionCookiePath {
			token, _ = c.Cookie(sessionCookieName)
		}
		if claims, err := m.authService.ParseToken(token); err == nil && m.ValidateSession(c.Request.Context(), claims) == nil {
			assignSession(c, claims)
		}
		c.Next()
	}
}

// RequireAdmin 检查是否为管理员
func (m *AuthMiddleware) RequireAdmin() gin.HandlerFunc {
	return m.RequirePlatformAction(rbac.ActionPlatformAdminister)
}

func (m *AuthMiddleware) RequirePlatformAction(action string) gin.HandlerFunc {
	return func(c *gin.Context) {
		userID := GetUserID(c)
		if userID == 0 {
			response.ErrorCode(c, http.StatusUnauthorized, "未登录")
			c.Abort()
			return
		}

		// 获取用户角色
		roles, err := m.authService.roleUseCase.GetByUserID(c.Request.Context(), userID)
		if err != nil {
			response.ErrorCode(c, http.StatusInternalServerError, "获取用户角色失败")
			c.Abort()
			return
		}

		// 检查是否有admin角色
		if !rbac.HasPlatformAction(roles, action) {
			response.ErrorCode(c, http.StatusForbidden, "权限不足：此操作仅限管理员执行")
			c.Abort()
			return
		}

		c.Next()
	}
}

// RequireMenuPermission 检查菜单或按钮权限编码，admin 角色自动放行
func (m *AuthMiddleware) RequireMenuPermission(code string) gin.HandlerFunc {
	return m.RequireAnyMenuPermission(code)
}

// RequireAnyMenuPermission also supports shared read-only selectors which
// serve more than one authorized management page.
func (m *AuthMiddleware) RequireAnyMenuPermission(codes ...string) gin.HandlerFunc {
	return func(c *gin.Context) {
		userID := GetUserID(c)
		if userID == 0 {
			response.ErrorCode(c, http.StatusUnauthorized, "未登录")
			c.Abort()
			return
		}
		for _, code := range codes {
			if strings.TrimSpace(code) == "" {
				continue
			}
			ok, err := m.HasMenuPermission(c.Request.Context(), userID, code)
			if err != nil {
				response.ErrorCode(c, http.StatusInternalServerError, "权限检查失败")
				c.Abort()
				return
			}
			if ok {
				c.Next()
				return
			}
		}
		response.ErrorCode(c, http.StatusForbidden, "权限不足")
		c.Abort()
	}
}

// HasMenuPermission 检查用户是否拥有指定菜单或按钮权限编码，admin 角色自动放行。
func (m *AuthMiddleware) HasMenuPermission(ctx context.Context, userID uint, code string) (bool, error) {
	if m == nil || m.authService == nil || m.authService.roleUseCase == nil {
		return false, errors.New("权限检查未初始化")
	}
	code = strings.TrimSpace(code)
	if userID == 0 || code == "" {
		return false, nil
	}
	if m.activeUserCheck != nil {
		active, err := m.activeUserCheck(ctx, userID)
		if err != nil || !active {
			return false, err
		}
	} else if m.authService.sessionUser != nil {
		active, _, err := m.authService.sessionUser(ctx, userID)
		if err != nil || !active {
			return false, err
		}
	}
	roles, err := m.authService.roleUseCase.GetByUserID(ctx, userID)
	if err != nil {
		return false, err
	}
	if rbac.HasPlatformAction(roles, rbac.ActionPlatformAdminister) {
		return true, nil
	}
	if rbac.IsPlatformAction(code) {
		return false, nil
	}
	if m.menuUseCase == nil {
		return false, errors.New("权限检查未初始化")
	}
	return m.menuUseCase.HasUserMenuCode(ctx, userID, code)
}

// RequireHostPermission 检查主机操作权限的中间件
func (m *AuthMiddleware) RequireHostPermission(operation uint) gin.HandlerFunc {
	return func(c *gin.Context) {
		if m.assetPermissionRepo == nil {
			response.ErrorCode(c, http.StatusInternalServerError, "权限检查未初始化")
			c.Abort()
			return
		}

		// 获取用户ID
		userID := GetUserID(c)
		if userID == 0 {
			response.ErrorCode(c, http.StatusUnauthorized, "未登录")
			c.Abort()
			return
		}

		// 获取主机ID
		hostIDStr := c.Param("id")
		if hostIDStr == "" {
			response.ErrorCode(c, http.StatusBadRequest, "缺少主机ID")
			c.Abort()
			return
		}

		hostID, err := strconv.ParseUint(hostIDStr, 10, 32)
		if err != nil {
			response.ErrorCode(c, http.StatusBadRequest, "无效的主机ID")
			c.Abort()
			return
		}

		// 检查权限
		hasPermission, err := m.assetPermissionRepo.CheckHostOperationPermission(
			c.Request.Context(),
			userID,
			uint(hostID),
			operation,
		)

		if err != nil {
			response.ErrorCode(c, http.StatusInternalServerError, "权限检查失败")
			c.Abort()
			return
		}

		if !hasPermission {
			response.ErrorCode(c, http.StatusForbidden, "权限不足")
			c.Abort()
			return
		}

		c.Next()
	}
}
