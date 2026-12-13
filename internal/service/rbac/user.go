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
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/ydcloud-dy/opshub/internal/biz/audit"
	mfabiz "github.com/ydcloud-dy/opshub/internal/biz/mfa"
	"github.com/ydcloud-dy/opshub/internal/biz/rbac"
	"github.com/ydcloud-dy/opshub/internal/biz/system"
	appLogger "github.com/ydcloud-dy/opshub/pkg/logger"
	"github.com/ydcloud-dy/opshub/pkg/response"
	"go.uber.org/zap"
	"gorm.io/gorm"
)

type UserService struct {
	userUseCase      *rbac.UserUseCase
	authService      *AuthService
	captchaService   *CaptchaService
	loginLogUseCase  *audit.LoginLogUseCase
	configUseCase    *system.ConfigUseCase
	ldapAuthService  *LDAPAuthService
	mfaUseCase       *mfabiz.UseCase
	personalPermRepo rbac.PersonalPermissionRepo
	hostLookupDB     *gorm.DB
}

func NewUserService(userUseCase *rbac.UserUseCase, authService *AuthService) *UserService {
	return &UserService{
		userUseCase: userUseCase,
		authService: authService,
	}
}

// SetCaptchaService 设置验证码服务（通过依赖注入）
func (s *UserService) SetCaptchaService(captchaService *CaptchaService) {
	s.captchaService = captchaService
}

// SetLoginLogUseCase 设置登录日志用例（通过依赖注入）
func (s *UserService) SetLoginLogUseCase(loginLogUseCase *audit.LoginLogUseCase) {
	s.loginLogUseCase = loginLogUseCase
}

// SetConfigUseCase 设置配置用例（通过依赖注入）
func (s *UserService) SetConfigUseCase(configUseCase *system.ConfigUseCase) {
	s.configUseCase = configUseCase
	if configUseCase != nil {
		s.authService.sessionPolicy = func(ctx context.Context) (time.Duration, bool, error) {
			cfg, err := configUseCase.GetSecurityConfig(ctx)
			if err != nil {
				return 0, false, err
			}
			requireMFA := cfg.MFAEnabled && cfg.MFAEnforced
			if cfg.SessionTimeout <= 0 || int64(cfg.SessionTimeout) > int64((1<<63-1)/time.Second) {
				return defaultSessionTimeout, requireMFA, nil
			}
			return time.Duration(cfg.SessionTimeout) * time.Second, requireMFA, nil
		}
	}
}

// SetLDAPAuthService 设置LDAP认证服务（通过依赖注入）
func (s *UserService) SetLDAPAuthService(ldapAuthService *LDAPAuthService) {
	s.ldapAuthService = ldapAuthService
}

// SetMFAUseCase 设置MFA用例（通过依赖注入）
func (s *UserService) SetMFAUseCase(mfaUseCase *mfabiz.UseCase) {
	s.mfaUseCase = mfaUseCase
	if mfaUseCase != nil {
		s.authService.mfaEnrolled = func(ctx context.Context, id uint) (bool, error) {
			status, err := mfaUseCase.GetMFAStatus(ctx, id)
			return status != nil && status.IsEnabled(), err
		}
	}
}

// GetUserUseCase 获取用户用例（供外部依赖注入使用）
func (s *UserService) GetUserUseCase() *rbac.UserUseCase {
	return s.userUseCase
}

// GetAuthService 获取认证服务（供OAuth等模块使用）
func (s *UserService) GetAuthService() *AuthService {
	return s.authService
}

// LoginRequest 登录请求
type LoginRequest struct {
	Username    string `json:"username" binding:"required"`
	Password    string `json:"password" binding:"required"`
	CaptchaId   string `json:"captchaId"`
	CaptchaId2  string `json:"captchaId2"` // 兼容前端可能的字段名
	CaptchaCode string `json:"captchaCode"`
}

// LoginResponse 登录响应
type LoginResponse struct {
	Token         string        `json:"token,omitempty"`
	User          *rbac.SysUser `json:"user,omitempty"`
	RequireMFA    bool          `json:"requireMfa"`         // 是否需要MFA验证
	MFAToken      string        `json:"mfaToken,omitempty"` // MFA临时token
	RequireSetup  bool          `json:"requireSetup"`
	MFASetupToken string        `json:"mfaSetupToken,omitempty"`
	BackupCodes   []string      `json:"backupCodes,omitempty"`
}

// RegisterRequest 注册请求
type RegisterRequest struct {
	Username string `json:"username" binding:"required"`
	Password string `json:"password" binding:"required,min=6"`
	RealName string `json:"realName"`
	Email    string `json:"email" binding:"required,email"`
	Phone    string `json:"phone"`
}

// Login 用户登录
// @Summary 用户登录
// @Description 用户使用用户名、密码和验证码登录系统
// @Tags 认证管理
// @Accept json
// @Produce json
// @Param body body LoginRequest true "登录信息"
// @Success 200 {object} response.Response "登录成功"
// @Failure 400 {object} response.Response "参数错误"
// @Router /api/v1/public/login [post]
func (s *UserService) Login(c *gin.Context) {
	var req LoginRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		response.ErrorCode(c, http.StatusBadRequest, "参数错误: "+err.Error())
		return
	}

	// 添加调试日志
	appLogger.Info("用户登录尝试", zap.String("username", req.Username))

	// 获取客户端信息
	clientIP := c.ClientIP()
	userAgent := c.Request.UserAgent()

	// 检查账户是否被锁定
	if s.configUseCase != nil {
		locked, remainingSeconds, err := s.configUseCase.CheckLoginAttempt(c.Request.Context(), req.Username)
		if err != nil {
			appLogger.Error("检查登录锁定失败", zap.Error(err))
		}
		appLogger.Info("检查账户锁定状态", zap.String("username", req.Username), zap.Bool("locked", locked), zap.Int("remainingSeconds", remainingSeconds))
		if locked {
			s.recordLoginLog(req.Username, "web", "failed", clientIP, userAgent, "账户已锁定", 0)
			response.ErrorCode(c, http.StatusOK, fmt.Sprintf("账户已锁定，请在 %d 秒后重试", remainingSeconds))
			return
		}
	} else {
		appLogger.Warn("configUseCase未设置，跳过账户锁定检查")
	}

	// 检查是否需要验证码
	captchaEnabled := true
	if s.configUseCase != nil {
		captchaEnabled = s.configUseCase.IsCaptchaEnabled(c.Request.Context())
	}

	if captchaEnabled {
		// 验证验证码
		captchaId := req.CaptchaId
		if captchaId == "" {
			captchaId = req.CaptchaId2
		}

		if captchaId == "" || req.CaptchaCode == "" {
			// 记录登录日志 - 验证码为空
			s.recordLoginLog(req.Username, "web", "failed", clientIP, userAgent, "验证码为空", 0)
			response.ErrorCode(c, http.StatusOK, "请输入验证码")
			return
		}

		// 使用验证码服务验证
		if s.captchaService == nil {
			s.recordLoginLog(req.Username, "web", "failed", clientIP, userAgent, "验证码服务未初始化", 0)
			response.ErrorCode(c, http.StatusOK, "验证码服务未初始化")
			return
		}

		if !s.captchaService.VerifyCaptchaDirect(captchaId, req.CaptchaCode) {
			appLogger.Info("验证码验证失败", zap.String("username", req.Username), zap.String("captchaId", captchaId))
			// 记录登录日志 - 验证码错误
			s.recordLoginLog(req.Username, "web", "failed", clientIP, userAgent, "验证码错误", 0)
			response.ErrorCode(c, http.StatusOK, "验证码错误，请重新输入")
			return
		}
	}

	loginKind := "web"
	user, err := s.userUseCase.ValidatePassword(c.Request.Context(), req.Username, req.Password)
	if err != nil {
		// 本地认证失败，尝试LDAP认证
		if s.ldapAuthService != nil && s.ldapAuthService.IsEnabled(c.Request.Context()) {
			appLogger.Info("本地认证失败，尝试LDAP认证", zap.String("username", req.Username))
			ldapUser, ldapErr := s.ldapAuthService.Authenticate(c.Request.Context(), req.Username, req.Password)
			if ldapErr == nil && ldapUser != nil {
				// LDAP因子校验通过，最终登录成功审计统一在会话正式签发时记录
				appLogger.Info("LDAP认证成功", zap.String("username", req.Username))
				user = ldapUser
				loginKind = "ldap"
				err = nil
			} else {
				appLogger.Info("LDAP认证也失败", zap.String("username", req.Username), zap.Error(ldapErr))
			}
		}

		// 本地和LDAP都认证失败
		if err != nil {
			appLogger.Error("登录失败", zap.String("username", req.Username), zap.Error(err))
			// 记录登录日志 - 用户名或密码错误
			s.recordLoginLog(req.Username, loginKind, "failed", clientIP, userAgent, err.Error(), 0)
			// 记录登录失败次数
			if s.configUseCase != nil {
				appLogger.Info("记录登录失败次数", zap.String("username", req.Username))
				if recordErr := s.configUseCase.RecordLoginFailure(c.Request.Context(), req.Username); recordErr != nil {
					appLogger.Error("记录登录失败次数失败", zap.Error(recordErr))
				} else {
					appLogger.Info("登录失败次数记录成功", zap.String("username", req.Username))
				}
			} else {
				appLogger.Warn("configUseCase未设置，无法记录登录失败次数")
			}
			response.ErrorCode(c, http.StatusOK, err.Error())
			return
		}
	}

	if user.Status != 1 {
		// 记录登录日志 - 用户被禁用
		s.recordLoginLog(req.Username, loginKind, "failed", clientIP, userAgent, "用户已被禁用", user.ID)
		response.ErrorCode(c, http.StatusOK, "用户已被禁用")
		return
	}

	if s.configUseCase != nil {
		security, err := s.configUseCase.GetSecurityConfig(c.Request.Context())
		if err != nil {
			response.ErrorCode(c, http.StatusInternalServerError, "读取两步验证策略失败")
			return
		}
		if security.MFAEnabled {
			if s.mfaUseCase == nil {
				response.ErrorCode(c, http.StatusInternalServerError, "MFA服务未初始化")
				return
			}
			factor, err := s.mfaUseCase.GetMFAStatus(c.Request.Context(), user.ID)
			if err != nil {
				response.ErrorCode(c, http.StatusInternalServerError, "读取两步验证状态失败")
				return
			}
			enrolled := factor != nil && factor.IsEnabled()
			if enrolled {
				deviceToken, _ := c.Cookie("mfa_trusted_device")
				if !s.mfaUseCase.IsTrustedDevice(c.Request.Context(), user.ID, user.TokenVersion, deviceToken) {
					mfaToken, err := s.authService.GenerateMFAToken(user.ID, user.Username, user.TokenVersion)
					if err != nil {
						response.ErrorCode(c, http.StatusInternalServerError, "生成验证令牌失败")
						return
					}
					response.Success(c, LoginResponse{RequireMFA: true, MFAToken: mfaToken})
					return
				}
			} else if security.MFAEnforced {
				setupToken, err := s.authService.GenerateMFASetupToken(user.ID, user.Username, user.TokenVersion)
				if err != nil {
					response.ErrorCode(c, http.StatusInternalServerError, "生成绑定令牌失败")
					return
				}
				response.Success(c, LoginResponse{RequireSetup: true, MFASetupToken: setupToken})
				return
			}
		}
	}
	s.completeLogin(c, user, loginKind, nil, "", 0)
}

func (s *UserService) completeLogin(c *gin.Context, user *rbac.SysUser, kind string, backupCodes []string, deviceToken string, rememberSeconds int) {
	ctx := c.Request.Context()
	token, ttl, err := s.authService.IssueSession(ctx, user.ID, user.Username, user.TokenVersion)
	if err != nil {
		if errors.Is(err, ErrInvalidSession) {
			response.ErrorCode(c, http.StatusUnauthorized, "请重新登录")
		} else {
			response.ErrorCode(c, http.StatusInternalServerError, "创建登录会话失败")
		}
		return
	}
	if s.configUseCase != nil {
		if err := s.configUseCase.ResetLoginAttempt(ctx, user.Username); err != nil {
			appLogger.Error("重置登录失败次数失败", zap.Error(err))
		}
	}
	if err := s.userUseCase.UpdateLastLogin(ctx, user.ID); err != nil {
		appLogger.Warn("记录最后登录时间失败", zap.Uint("userID", user.ID), zap.Error(err))
	}
	publicUser := *user
	publicUser.Password = ""
	s.recordLoginLog(user.Username, kind, "success", c.ClientIP(), c.Request.UserAgent(), "", user.ID)
	WriteSessionCookies(c, token, ttl)
	if deviceToken != "" && rememberSeconds > 0 {
		WriteTrustedDeviceCookie(c, deviceToken, rememberSeconds)
	}
	response.Success(c, LoginResponse{Token: token, User: &publicUser, BackupCodes: backupCodes})
}

// Logout removes the narrowly scoped browser credentials for this login.
func (s *UserService) Logout(c *gin.Context) {
	ClearSessionCookies(c)
	response.Success(c, nil)
}

// recordLoginLog 记录登录日志
func (s *UserService) recordLoginLog(username, loginType, loginStatus, ip, userAgent, failReason string, userID uint) {
	if s.loginLogUseCase == nil {
		return
	}

	realName := ""
	if userID != 0 {
		// 获取用户真实姓名
		if user, err := s.userUseCase.GetByID(context.Background(), userID); err == nil {
			realName = user.RealName
		}
	}

	log := &audit.SysLoginLog{
		UserID:      userID,
		Username:    username,
		RealName:    realName,
		LoginType:   loginType,
		LoginStatus: loginStatus,
		LoginTime:   time.Now(),
		IP:          ip,
		Location:    "", // 可以根据IP解析地理位置
		UserAgent:   userAgent,
		FailReason:  failReason,
	}

	// 异步保存登录日志
	go func() {
		if err := s.loginLogUseCase.Create(context.Background(), log); err != nil {
			appLogger.Error("保存登录日志失败",
				zap.Error(err),
				zap.String("username", username),
			)
		}
	}()
}

// Register 用户注册
// @Summary 用户注册
// @Description 新用户使用用户名、密码等信息注册账号
// @Tags 认证管理
// @Accept json
// @Produce json
// @Param body body RegisterRequest true "注册信息"
// @Success 200 {object} response.Response{} "注册成功"
// @Failure 400 {object} response.Response "参数错误"
// @Router /api/v1/public/register [post]
func (s *UserService) Register(c *gin.Context) {
	var req RegisterRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		response.ErrorCode(c, http.StatusBadRequest, "参数错误: "+err.Error())
		return
	}

	user := &rbac.SysUser{
		Username: req.Username,
		Password: req.Password,
		RealName: req.RealName,
		Email:    req.Email,
		Phone:    req.Phone,
		Status:   1,
	}

	if err := s.userUseCase.Create(c.Request.Context(), user); err != nil {
		response.ErrorCode(c, http.StatusInternalServerError, "注册失败: "+err.Error())
		return
	}

	response.Success(c, user)
}

// GetProfile 获取当前用户信息
// @Summary 获取当前用户信息
// @Description 获取登录用户的个人信息（需要Bearer Token认证）
// @Tags 用户管理
// @Accept json
// @Produce json
// @Security Bearer
// @Success 200 {object} response.Response{} "获取成功"
// @Failure 401 {object} response.Response "未登录"
// @Router /api/v1/profile [get]
func (s *UserService) GetProfile(c *gin.Context) {
	userID := GetUserID(c)
	if userID == 0 {
		response.ErrorCode(c, http.StatusUnauthorized, "未登录")
		return
	}

	user, err := s.userUseCase.GetByID(c.Request.Context(), userID)
	if err != nil {
		response.ErrorCode(c, http.StatusNotFound, "用户不存在")
		return
	}

	// 清空密码字段，防止返回给前端
	user.Password = ""

	response.Success(c, user)
}

// UpdateProfile 更新当前用户的个人资料
// @Summary 更新当前用户的个人资料
// @Tags 用户管理
// @Accept json
// @Produce json
// @Security Bearer
// @Param body body rbac.UserProfileUpdate true "个人资料"
// @Success 200 {object} response.Response "更新成功"
// @Router /api/v1/profile [put]
func (s *UserService) UpdateProfile(c *gin.Context) {
	userID := GetUserID(c)
	if userID == 0 {
		response.ErrorCode(c, http.StatusUnauthorized, "未登录")
		return
	}
	var profile rbac.UserProfileUpdate
	if err := c.ShouldBindJSON(&profile); err != nil {
		response.ErrorCode(c, http.StatusBadRequest, "参数错误: "+err.Error())
		return
	}
	changes := rbac.UserUpdate{UserProfileUpdate: profile}
	if err := s.userUseCase.Update(c.Request.Context(), userID, changes); err != nil {
		writeRBACMutationError(c, "保存资料失败", err)
		return
	}
	s.GetProfile(c)
}

// ChangePasswordRequest 修改密码请求
type ChangePasswordRequest struct {
	OldPassword string `json:"oldPassword" binding:"required"`
	NewPassword string `json:"newPassword" binding:"required,min=6"`
}

// ChangePassword 修改自己的密码
// @Summary 修改用户密码
// @Description 用户修改自己的登录密码
// @Tags 用户管理
// @Accept json
// @Produce json
// @Security Bearer
// @Param body body ChangePasswordRequest true "密码信息"
// @Success 200 {object} response.Response "修改成功"
// @Failure 400 {object} response.Response "参数错误"
// @Router /api/v1/profile/password [put]
func (s *UserService) ChangePassword(c *gin.Context) {
	userID := GetUserID(c)
	if userID == 0 {
		response.ErrorCode(c, http.StatusUnauthorized, "未登录")
		return
	}

	var req ChangePasswordRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		response.ErrorCode(c, http.StatusBadRequest, "参数错误: "+err.Error())
		return
	}

	// 验证密码长度
	minLength := 6
	if s.configUseCase != nil {
		minLength = s.configUseCase.GetPasswordMinLength(c.Request.Context())
	}
	if len(req.NewPassword) < minLength {
		response.ErrorCode(c, http.StatusBadRequest, fmt.Sprintf("密码长度不能少于 %d 位", minLength))
		return
	}

	if err := s.userUseCase.UpdatePassword(c.Request.Context(), userID, req.OldPassword, req.NewPassword); err != nil {
		response.ErrorCode(c, http.StatusInternalServerError, err.Error())
		return
	}

	ClearSessionCookies(c)
	response.SuccessWithMessage(c, "密码修改成功，请重新登录", nil)
}

type createUserRequest struct {
	rbac.SysUser
	RoleIDs                           []uint `json:"roleIds"`
	PositionIDs                       []uint `json:"positionIds"`
	CopyPersonalPermissionsFromUserID uint   `json:"copyPersonalPermissionsFromUserId"`
}

// CreateUser 创建用户
// @Summary 创建用户
// @Description 管理员创建新用户
// @Tags 用户管理
// @Accept json
// @Produce json
// @Security Bearer
// @Param body body rbac.SysUser true "用户信息"
// @Success 200 {object} response.Response{} "创建成功"
// @Router /api/v1/users [post]
func (s *UserService) CreateUser(c *gin.Context) {
	var req createUserRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		response.ErrorCode(c, http.StatusBadRequest, "参数错误: "+err.Error())
		return
	}

	req.Username = strings.TrimSpace(req.Username)
	if req.Username == "" {
		response.ErrorCode(c, http.StatusBadRequest, "用户名不能为空")
		return
	}

	// 验证密码长度
	minLength := 6
	if s.configUseCase != nil {
		minLength = s.configUseCase.GetPasswordMinLength(c.Request.Context())
	}
	if len(req.Password) < minLength {
		response.ErrorCode(c, http.StatusBadRequest, fmt.Sprintf("密码长度不能少于 %d 位", minLength))
		return
	}

	userModel := req.SysUser
	if err := s.userUseCase.Create(c.Request.Context(), &userModel); err != nil {
		response.ErrorCode(c, http.StatusInternalServerError, "创建失败: "+err.Error())
		return
	}

	if len(req.RoleIDs) > 0 {
		if err := s.userUseCase.AssignRoles(c.Request.Context(), userModel.ID, req.RoleIDs); err != nil {
			writeRBACMutationError(c, "创建用户成功，但分配角色失败", err)
			return
		}
	}
	if len(req.PositionIDs) > 0 {
		if err := s.userUseCase.AssignPositions(c.Request.Context(), userModel.ID, req.PositionIDs); err != nil {
			response.ErrorCode(c, http.StatusInternalServerError, "创建用户成功，但分配岗位失败: "+err.Error())
			return
		}
	}
	if req.CopyPersonalPermissionsFromUserID > 0 && s.personalPermRepo != nil {
		if err := s.personalPermRepo.CopyActiveGrants(c.Request.Context(), req.CopyPersonalPermissionsFromUserID, userModel.ID); err != nil {
			response.ErrorCode(c, http.StatusInternalServerError, "创建用户成功，但复制个人专属授权失败: "+err.Error())
			return
		}
	}

	created, err := s.userUseCase.GetByID(c.Request.Context(), userModel.ID)
	if err == nil && created != nil {
		created.Password = ""
		response.Success(c, created)
		return
	}

	// 清空密码字段，防止返回给前端
	userModel.Password = ""

	response.Success(c, userModel)
}

type updateUserRequest struct {
	rbac.UserUpdate
	Department json.RawMessage `json:"departmentId"`
}

// UpdateUser 更新用户
// @Summary 更新用户信息
// @Description 管理员更新用户信息
// @Tags 用户管理
// @Accept json
// @Produce json
// @Security Bearer
// @Param id path int true "用户ID"
// @Param body body rbac.UserUpdate true "用户信息"
// @Success 200 {object} response.Response{} "更新成功"
// @Router /api/v1/users/{id} [put]
func (s *UserService) UpdateUser(c *gin.Context) {
	idStr := c.Param("id")
	id, err := strconv.ParseUint(idStr, 10, 32)
	if err != nil {
		response.ErrorCode(c, http.StatusBadRequest, "无效的用户ID")
		return
	}

	var req updateUserRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		response.ErrorCode(c, http.StatusBadRequest, "参数错误: "+err.Error())
		return
	}

	if req.Username != nil && strings.TrimSpace(*req.Username) == "" {
		response.ErrorCode(c, http.StatusBadRequest, "用户名不能为空")
		return
	}
	if req.Department != nil {
		// Existing clients send null when the department is cleared.
		var departmentID uint
		if err := json.Unmarshal(req.Department, &departmentID); err != nil {
			response.ErrorCode(c, http.StatusBadRequest, "无效的部门ID")
			return
		}
		req.DepartmentID = &departmentID
	}
	if req.Status != nil && *req.Status == 0 {
		if currentID := GetUserID(c); currentID != 0 && currentID == uint(id) {
			response.ErrorCode(c, http.StatusBadRequest, "不能停用当前正在登录的账号")
			return
		}
	}
	if err := s.userUseCase.Update(c.Request.Context(), uint(id), req.UserUpdate); err != nil {
		writeRBACMutationError(c, "更新失败", err)
		return
	}

	// 重新获取完整的用户数据，包含Roles和Positions
	user, err := s.userUseCase.GetByID(c.Request.Context(), uint(id))
	if err != nil {
		response.ErrorCode(c, http.StatusInternalServerError, "获取用户信息失败")
		return
	}

	// 清空密码字段，防止返回给前端
	user.Password = ""

	response.Success(c, user)
}

// DeleteUser 删除用户
// @Summary 删除用户
// @Description 管理员删除用户
// @Tags 用户管理
// @Accept json
// @Produce json
// @Security Bearer
// @Param id path int true "用户ID"
// @Success 200 {object} response.Response "删除成功"
// @Router /api/v1/users/{id} [delete]
func (s *UserService) DeleteUser(c *gin.Context) {
	idStr := c.Param("id")
	id, err := strconv.ParseUint(idStr, 10, 32)
	if err != nil {
		response.ErrorCode(c, http.StatusBadRequest, "无效的用户ID")
		return
	}

	if currentID := GetUserID(c); currentID != 0 && currentID == uint(id) {
		response.ErrorCode(c, http.StatusBadRequest, "不能删除当前正在登录的账号")
		return
	}

	if err := s.userUseCase.Delete(c.Request.Context(), uint(id)); err != nil {
		writeRBACMutationError(c, "删除失败", err)
		return
	}

	response.SuccessWithMessage(c, "删除成功", nil)
}

// GetUser 获取用户详情
// @Summary 获取用户详情
// @Description 获取单个用户的详细信息
// @Tags 用户管理
// @Accept json
// @Produce json
// @Security Bearer
// @Param id path int true "用户ID"
// @Success 200 {object} response.Response{} "获取成功"
// @Router /api/v1/users/{id} [get]
func (s *UserService) GetUser(c *gin.Context) {
	idStr := c.Param("id")
	id, err := strconv.ParseUint(idStr, 10, 32)
	if err != nil {
		response.ErrorCode(c, http.StatusBadRequest, "无效的用户ID")
		return
	}

	user, err := s.userUseCase.GetByID(c.Request.Context(), uint(id))
	if err != nil {
		response.ErrorCode(c, http.StatusNotFound, "用户不存在")
		return
	}

	// 清空密码字段，防止返回给前端
	user.Password = ""

	var personalCounts rbac.PersonalGrantCounts
	if s.personalPermRepo != nil {
		if countMap, countErr := s.personalPermRepo.GetActiveGrantCountsMap(c.Request.Context(), []uint{user.ID}); countErr == nil {
			personalCounts = countMap[user.ID]
		}
	}

	response.Success(c, s.buildUserGovernanceItem(c.Request.Context(), user, s.userUseCase.GetMFAEnabled(c.Request.Context(), user.ID), personalCounts))
}

type UserGovernanceItem struct {
	*rbac.SysUser
	IsLocked               bool   `json:"isLocked"`
	LockedUntil            string `json:"lockedUntil,omitempty"`
	RemainingSeconds       int    `json:"remainingSeconds,omitempty"`
	MFAEnabled             bool   `json:"mfaEnabled"`
	IsPlatformAdmin        bool   `json:"isPlatformAdmin"`
	PersonalHostGrantCount int    `json:"personalHostGrantCount"`
	PersonalMenuGrantCount int    `json:"personalMenuGrantCount"`
}

func hasActivePlatformAdminRole(roles []rbac.SysRole) bool {
	for _, r := range roles {
		if r.Code == rbac.PlatformAdminRoleCode && r.Status == 1 {
			return true
		}
	}
	return false
}

func (s *UserService) buildUserGovernanceItem(ctx context.Context, user *rbac.SysUser, mfaEnabled bool, personalCounts rbac.PersonalGrantCounts) UserGovernanceItem {
	user.Password = ""
	item := UserGovernanceItem{
		SysUser:                user,
		MFAEnabled:             mfaEnabled,
		IsPlatformAdmin:        hasActivePlatformAdminRole(user.Roles),
		PersonalHostGrantCount: personalCounts.HostGrants,
		PersonalMenuGrantCount: personalCounts.MenuGrants,
	}
	if s.configUseCase != nil {
		if locked, remainingSeconds, _ := s.configUseCase.CheckLoginAttempt(ctx, user.Username); locked {
			item.IsLocked = true
			item.RemainingSeconds = remainingSeconds
		}
	}
	return item
}

// ListUsers 用户列表
// @Summary 获取用户列表
// @Description 分页获取用户列表，支持按关键字、部门、角色、状态、来源、MFA与不活跃周期筛选
// @Tags 用户管理
// @Accept json
// @Produce json
// @Security Bearer
// @Param page query int false "页码" default(1)
// @Param pageSize query int false "每页数量" default(10)
// @Param keyword query string false "搜索关键字"
// @Param departmentId query int false "部门ID"
// @Success 200 {object} response.Response{} "获取成功"
// @Router /api/v1/users [get]
func (s *UserService) ListUsers(c *gin.Context) {
	page, _ := strconv.Atoi(c.DefaultQuery("page", "1"))
	pageSize, _ := strconv.Atoi(c.DefaultQuery("pageSize", "10"))
	keyword := c.Query("keyword")
	departmentID, _ := strconv.ParseUint(c.Query("departmentId"), 10, 32)
	roleID, _ := strconv.ParseUint(c.Query("roleId"), 10, 32)
	withoutRole := c.Query("withoutRole") == "true" || c.Query("withoutRole") == "1"

	filter := rbac.UserListFilter{
		Page:         page,
		PageSize:     pageSize,
		Keyword:      keyword,
		DepartmentID: uint(departmentID),
		DeptScope:    c.Query("deptScope"),
		RoleID:       uint(roleID),
		WithoutRole:  withoutRole,
		Status:       c.Query("status"),
		Source:       c.Query("source"),
		MFA:          c.Query("mfa"),
		Inactive:     c.Query("inactive"),
	}

	users, total, facets, mfaMap, err := s.userUseCase.ListGovernance(c.Request.Context(), filter)
	if err != nil {
		response.ErrorCode(c, http.StatusInternalServerError, "查询失败: "+err.Error())
		return
	}

	if facets == nil {
		facets = &rbac.UserGovernanceFacets{Total: total}
	}
	facets.PasswordMinLength = 6
	if s.configUseCase != nil {
		if secCfg, cfgErr := s.configUseCase.GetSecurityConfig(c.Request.Context()); cfgErr == nil && secCfg != nil {
			facets.MFAPolicyEnabled = secCfg.MFAEnabled
			facets.MFAPolicyEnforced = secCfg.MFAEnabled && secCfg.MFAEnforced
			if secCfg.PasswordMinLength > 0 {
				facets.PasswordMinLength = secCfg.PasswordMinLength
			}
		}
	}

	var personalCountsMap map[uint]rbac.PersonalGrantCounts
	if s.personalPermRepo != nil && len(users) > 0 {
		ids := make([]uint, 0, len(users))
		for _, u := range users {
			ids = append(ids, u.ID)
		}
		personalCountsMap, _ = s.personalPermRepo.GetActiveGrantCountsMap(c.Request.Context(), ids)
	}

	result := make([]UserGovernanceItem, 0, len(users))
	for _, user := range users {
		var pc rbac.PersonalGrantCounts
		if personalCountsMap != nil {
			pc = personalCountsMap[user.ID]
		}
		result = append(result, s.buildUserGovernanceItem(c.Request.Context(), user, mfaMap[user.ID], pc))
	}

	response.Success(c, gin.H{
		"list":     result,
		"total":    total,
		"page":     page,
		"pageSize": pageSize,
		"facets":   facets,
	})
}

type BatchAssignDepartmentRequest struct {
	UserIDs      []uint `json:"userIds" binding:"required"`
	DepartmentID uint   `json:"departmentId"`
}

func (s *UserService) BatchAssignDepartment(c *gin.Context) {
	var req BatchAssignDepartmentRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		response.ErrorCode(c, http.StatusBadRequest, "参数错误: "+err.Error())
		return
	}
	if len(req.UserIDs) == 0 {
		response.ErrorCode(c, http.StatusBadRequest, "请选择要调整部门的用户")
		return
	}
	if err := s.userUseCase.BatchAssignDepartment(c.Request.Context(), req.UserIDs, req.DepartmentID); err != nil {
		writeRBACMutationError(c, "批量划归部门失败", err)
		return
	}
	response.SuccessWithMessage(c, "已批量更新部门归属", nil)
}

type BatchAssignRolesRequest struct {
	UserIDs []uint `json:"userIds" binding:"required"`
	RoleIDs []uint `json:"roleIds" binding:"required"`
	Mode    string `json:"mode"` // "append" | "replace"
}

func (s *UserService) BatchAssignRoles(c *gin.Context) {
	var req BatchAssignRolesRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		response.ErrorCode(c, http.StatusBadRequest, "参数错误: "+err.Error())
		return
	}
	if len(req.UserIDs) == 0 {
		response.ErrorCode(c, http.StatusBadRequest, "请选择要分配角色的用户")
		return
	}
	mode := req.Mode
	if mode != "replace" {
		mode = "append"
	}
	if mode == "append" && len(req.RoleIDs) == 0 {
		response.ErrorCode(c, http.StatusBadRequest, "请至少选择一个要追加的角色")
		return
	}
	if err := s.userUseCase.BatchAssignRoles(c.Request.Context(), req.UserIDs, req.RoleIDs, mode); err != nil {
		writeRBACMutationError(c, "批量分配角色失败", err)
		return
	}
	response.SuccessWithMessage(c, "已批量更新用户角色", nil)
}

type BatchUpdateStatusRequest struct {
	UserIDs []uint `json:"userIds" binding:"required"`
	Status  int    `json:"status"`
}

func (s *UserService) BatchUpdateStatus(c *gin.Context) {
	var req BatchUpdateStatusRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		response.ErrorCode(c, http.StatusBadRequest, "参数错误: "+err.Error())
		return
	}
	if req.Status != 0 && req.Status != 1 {
		response.ErrorCode(c, http.StatusBadRequest, "无效的状态值")
		return
	}
	if len(req.UserIDs) == 0 {
		response.ErrorCode(c, http.StatusBadRequest, "请选择要变更状态的用户")
		return
	}
	if req.Status == 0 {
		currentID := GetUserID(c)
		for _, uid := range req.UserIDs {
			if currentID != 0 && uid == currentID {
				response.ErrorCode(c, http.StatusBadRequest, "批量停用列表中包含当前登录账号，请先取消勾选自己")
				return
			}
		}
	}
	if err := s.userUseCase.BatchUpdateStatus(c.Request.Context(), req.UserIDs, req.Status); err != nil {
		writeRBACMutationError(c, "批量更新账号状态失败", err)
		return
	}
	response.SuccessWithMessage(c, "已批量更新账号状态", nil)
}

// AssignUserRoles 分配用户角色
type AssignUserRolesRequest struct {
	RoleIDs []uint `json:"roleIds" binding:"required"`
}

// AssignUserRoles 分配用户角色
// @Summary 分配用户角色
// @Description 为用户分配角色
// @Tags 用户管理
// @Accept json
// @Produce json
// @Security Bearer
// @Param id path int true "用户ID"
// @Param body body AssignUserRolesRequest true "角色IDs"
// @Success 200 {object} response.Response "分配成功"
// @Router /api/v1/users/{id}/roles [post]
func (s *UserService) AssignUserRoles(c *gin.Context) {
	idStr := c.Param("id")
	id, err := strconv.ParseUint(idStr, 10, 32)
	if err != nil {
		response.ErrorCode(c, http.StatusBadRequest, "无效的用户ID")
		return
	}

	var req AssignUserRolesRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		response.ErrorCode(c, http.StatusBadRequest, "参数错误: "+err.Error())
		return
	}

	if err := s.userUseCase.AssignRoles(c.Request.Context(), uint(id), req.RoleIDs); err != nil {
		writeRBACMutationError(c, "分配失败", err)
		return
	}

	response.Success(c, nil)
}

func writeRBACMutationError(c *gin.Context, message string, err error) {
	switch {
	case errors.Is(err, gorm.ErrRecordNotFound):
		response.ErrorCode(c, http.StatusNotFound, "资源不存在")
	case errors.Is(err, rbac.ErrLastPlatformAdmin),
		errors.Is(err, rbac.ErrProtectedPlatformAdminRole),
		errors.Is(err, rbac.ErrReservedPlatformAdminCode):
		response.ErrorCode(c, http.StatusConflict, err.Error())
	default:
		response.ErrorCode(c, http.StatusInternalServerError, message+": "+err.Error())
	}
}

// AssignUserPositions 分配用户岗位
type AssignUserPositionsRequest struct {
	PositionIDs []uint `json:"positionIds"`
}

// AssignUserPositions 分配用户岗位
// @Summary 分配用户岗位
// @Description 为用户分配岗位
// @Tags 用户管理
// @Accept json
// @Produce json
// @Security Bearer
// @Param id path int true "用户ID"
// @Param body body AssignUserPositionsRequest true "岗位IDs"
// @Success 200 {object} response.Response "分配成功"
// @Router /api/v1/users/{id}/positions [post]
func (s *UserService) AssignUserPositions(c *gin.Context) {
	idStr := c.Param("id")
	id, err := strconv.ParseUint(idStr, 10, 32)
	if err != nil {
		response.ErrorCode(c, http.StatusBadRequest, "无效的用户ID")
		return
	}

	var req AssignUserPositionsRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		response.ErrorCode(c, http.StatusBadRequest, "参数错误: "+err.Error())
		return
	}

	if err := s.userUseCase.AssignPositions(c.Request.Context(), uint(id), req.PositionIDs); err != nil {
		response.ErrorCode(c, http.StatusInternalServerError, "分配失败: "+err.Error())
		return
	}

	response.Success(c, nil)
}

// ResetPasswordRequest 重置密码请求
type ResetPasswordRequest struct {
	Password string `json:"password" binding:"required,min=6"`
}

// ResetPassword 重置用户密码
// @Summary 重置用户密码
// @Description 管理员重置用户密码
// @Tags 用户管理
// @Accept json
// @Produce json
// @Security Bearer
// @Param id path int true "用户ID"
// @Param body body ResetPasswordRequest true "新密码"
// @Success 200 {object} response.Response "重置成功"
// @Router /api/v1/users/{id}/password/reset [post]
func (s *UserService) ResetPassword(c *gin.Context) {
	idStr := c.Param("id")
	id, err := strconv.ParseUint(idStr, 10, 32)
	if err != nil {
		response.ErrorCode(c, http.StatusBadRequest, "无效的用户ID")
		return
	}

	var req ResetPasswordRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		response.ErrorCode(c, http.StatusBadRequest, "参数错误: "+err.Error())
		return
	}

	// 验证密码长度
	minLength := 6
	if s.configUseCase != nil {
		minLength = s.configUseCase.GetPasswordMinLength(c.Request.Context())
	}
	if len(req.Password) < minLength {
		response.ErrorCode(c, http.StatusBadRequest, fmt.Sprintf("密码长度不能少于 %d 位", minLength))
		return
	}

	if err := s.userUseCase.ResetPassword(c.Request.Context(), uint(id), req.Password); err != nil {
		response.ErrorCode(c, http.StatusInternalServerError, "重置密码失败: "+err.Error())
		return
	}

	response.SuccessWithMessage(c, "密码重置成功", nil)
}

// UnlockUser 解锁用户
// @Summary 解锁用户
// @Description 解锁因登录失败次数过多而被锁定的用户
// @Tags 用户管理
// @Accept json
// @Produce json
// @Security Bearer
// @Param id path int true "用户ID"
// @Success 200 {object} response.Response "解锁成功"
// @Router /api/v1/users/{id}/unlock [post]
func (s *UserService) UnlockUser(c *gin.Context) {
	idStr := c.Param("id")
	id, err := strconv.ParseUint(idStr, 10, 32)
	if err != nil {
		response.ErrorCode(c, http.StatusBadRequest, "无效的用户ID")
		return
	}

	// 获取用户信息
	user, err := s.userUseCase.GetByID(c.Request.Context(), uint(id))
	if err != nil {
		response.ErrorCode(c, http.StatusNotFound, "用户不存在")
		return
	}

	// 重置登录失败次数
	if s.configUseCase != nil {
		if err := s.configUseCase.ResetLoginAttempt(c.Request.Context(), user.Username); err != nil {
			response.ErrorCode(c, http.StatusInternalServerError, "解锁失败: "+err.Error())
			return
		}
	}

	response.SuccessWithMessage(c, "用户已解锁", nil)
}

// MFALoginRequest MFA登录请求
type MFALoginRequest struct {
	MFAToken       string `json:"mfaToken" binding:"required"`
	Code           string `json:"code" binding:"required,max=12"`
	RememberDevice bool   `json:"rememberDevice"`
}

// MFALogin MFA登录验证
// @Summary MFA登录验证
// @Description 使用MFA验证码完成登录
// @Tags 认证管理
// @Accept json
// @Produce json
// @Param body body MFALoginRequest true "MFA登录信息"
// @Success 200 {object} response.Response{data=LoginResponse} "登录成功"
// @Failure 400 {object} response.Response "参数错误"
// @Router /api/v1/public/auth/mfa/login [post]
func (s *UserService) MFALogin(c *gin.Context) {
	var req MFALoginRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		response.ErrorCode(c, http.StatusBadRequest, "参数错误")
		return
	}
	if s.mfaUseCase == nil {
		response.ErrorCode(c, http.StatusInternalServerError, "MFA服务未初始化")
		return
	}
	ctx := c.Request.Context()
	claims, err := s.authService.ParseMFAToken(req.MFAToken)
	if err != nil || s.authService.CheckPendingMFAUser(ctx, claims) != nil {
		response.ErrorCode(c, http.StatusUnauthorized, "验证已失效，请重新登录")
		return
	}
	seconds := 0
	if s.configUseCase != nil {
		locked, _, err := s.configUseCase.CheckLoginAttempt(ctx, claims.Username)
		if err != nil || locked {
			response.ErrorCode(c, http.StatusTooManyRequests, "登录已受限，请稍后重试")
			return
		}
		if req.RememberDevice {
			cfg, err := s.configUseCase.GetSecurityConfig(ctx)
			if err == nil {
				seconds = cfg.MFASkipDuration
			}
		}
	}
	valid, device, err := s.mfaUseCase.VerifyLoginMFA(ctx, claims.UserID, claims.TokenVersion, req.Code, c.ClientIP(), c.Request.UserAgent(), seconds)
	if errors.Is(err, mfabiz.ErrSessionChanged) {
		response.ErrorCode(c, http.StatusUnauthorized, "验证已失效，请重新登录")
		return
	}
	if err != nil || !valid {
		if s.configUseCase != nil {
			_ = s.configUseCase.RecordLoginFailure(ctx, claims.Username)
		}
		s.recordLoginLog(claims.Username, "mfa", "failed", c.ClientIP(), c.Request.UserAgent(), "MFA验证码错误", claims.UserID)
		response.ErrorCode(c, http.StatusBadRequest, "验证码错误")
		return
	}
	user, err := s.userUseCase.GetByID(ctx, claims.UserID)
	if err != nil || user.Status != 1 || user.TokenVersion != claims.TokenVersion {
		response.ErrorCode(c, http.StatusUnauthorized, "验证已失效，请重新登录")
		return
	}
	s.completeLogin(c, user, "mfa", nil, device, seconds)
}

type forcedMFASetupRequest struct {
	Token        string `json:"mfaSetupToken" binding:"required"`
	EnrollmentID string `json:"enrollmentId"`
	Code         string `json:"code"`
}

func (s *UserService) forcedMFASetupClaims(c *gin.Context, token string) (*MFAJwtClaims, bool) {
	ctx := c.Request.Context()
	claims, err := s.authService.ParseMFASetupToken(token)
	if err != nil || s.authService.CheckPendingMFAUser(ctx, claims) != nil {
		response.ErrorCode(c, http.StatusUnauthorized, "绑定已失效，请重新登录")
		return nil, false
	}
	if s.configUseCase == nil || s.mfaUseCase == nil {
		response.ErrorCode(c, http.StatusInternalServerError, "MFA服务未初始化")
		return nil, false
	}
	cfg, err := s.configUseCase.GetSecurityConfig(ctx)
	if err != nil {
		response.ErrorCode(c, http.StatusInternalServerError, "读取两步验证策略失败")
		return nil, false
	}
	if !cfg.MFAEnabled || !cfg.MFAEnforced {
		response.ErrorCode(c, http.StatusUnauthorized, "绑定策略已变化，请重新登录")
		return nil, false
	}
	return claims, true
}

func (s *UserService) StartForcedMFASetup(c *gin.Context) {
	var req forcedMFASetupRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		response.ErrorCode(c, http.StatusBadRequest, "参数错误")
		return
	}
	claims, ok := s.forcedMFASetupClaims(c, req.Token)
	if !ok {
		return
	}
	setup, err := s.mfaUseCase.SetupMFA(c.Request.Context(), claims.UserID, claims.Username, claims.TokenVersion, "", true)
	if err != nil {
		response.ErrorCode(c, http.StatusBadRequest, "无法开始绑定，请重新登录")
		return
	}
	response.Success(c, setup)
}

func (s *UserService) CompleteForcedMFASetup(c *gin.Context) {
	var req forcedMFASetupRequest
	if err := c.ShouldBindJSON(&req); err != nil || len(req.Code) != 6 || req.EnrollmentID == "" {
		response.ErrorCode(c, http.StatusBadRequest, "请输入绑定验证码")
		return
	}
	claims, ok := s.forcedMFASetupClaims(c, req.Token)
	if !ok {
		return
	}
	ctx := c.Request.Context()
	codes, err := s.mfaUseCase.VerifyAndEnableMFA(ctx, claims.UserID, claims.TokenVersion, req.EnrollmentID, req.Code, c.ClientIP(), c.Request.UserAgent(), true)
	if err != nil {
		if errors.Is(err, mfabiz.ErrVerificationCode) {
			response.ErrorCode(c, http.StatusBadRequest, "验证码错误")
		} else {
			response.ErrorCode(c, http.StatusBadRequest, "绑定已失效，请重新开始")
		}
		return
	}
	user, err := s.userUseCase.GetByID(ctx, claims.UserID)
	if err != nil || user.Status != 1 || user.TokenVersion != claims.TokenVersion {
		response.ErrorCode(c, http.StatusUnauthorized, "绑定已完成，请重新登录")
		return
	}
	s.completeLogin(c, user, "mfa", codes, "", 0)
}

func (s *UserService) RevokeUserSessions(c *gin.Context) {
	id, err := strconv.ParseUint(c.Param("id"), 10, 32)
	if err != nil || id == 0 {
		response.ErrorCode(c, http.StatusBadRequest, "无效的用户ID")
		return
	}
	if err := s.userUseCase.RevokeSessions(c.Request.Context(), uint(id)); err != nil {
		response.ErrorCode(c, http.StatusInternalServerError, "结束用户会话失败")
		return
	}
	response.SuccessWithMessage(c, "已结束用户会话", nil)
}

func (s *UserService) ResetUserMFA(c *gin.Context) {
	id, err := strconv.ParseUint(c.Param("id"), 10, 32)
	if err != nil || id == 0 {
		response.ErrorCode(c, http.StatusBadRequest, "无效的用户ID")
		return
	}
	if s.mfaUseCase == nil {
		response.ErrorCode(c, http.StatusInternalServerError, "MFA服务未初始化")
		return
	}
	if err := s.mfaUseCase.ResetUserMFA(c.Request.Context(), uint(id)); err != nil {
		response.ErrorCode(c, http.StatusInternalServerError, "重置两步验证失败")
		return
	}
	response.SuccessWithMessage(c, "已重置两步验证并结束该用户会话", nil)
}
