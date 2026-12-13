package rbac

import (
	"errors"
	"net/http"
	"strconv"
	"strings"

	"github.com/gin-gonic/gin"
	"github.com/ydcloud-dy/opshub/internal/biz/rbac"
	rbacdata "github.com/ydcloud-dy/opshub/internal/data/rbac"
	"github.com/ydcloud-dy/opshub/pkg/response"
	"gorm.io/gorm"
)

func (s *UserService) SetPersonalPermissionRepo(repo rbac.PersonalPermissionRepo) {
	s.personalPermRepo = repo
}

func (s *UserService) SetHostCandidateLookup(db *gorm.DB) {
	s.hostLookupDB = db
}

func writePersonalGrantError(c *gin.Context, fallback string, err error) {
	switch {
	case errors.Is(err, gorm.ErrRecordNotFound):
		response.ErrorCode(c, http.StatusNotFound, "用户或授权记录不存在")
	case errors.Is(err, rbacdata.ErrInvalidPersonalScope),
		errors.Is(err, rbacdata.ErrPersonalGroupRequired),
		errors.Is(err, rbacdata.ErrPersonalHostsRequired),
		errors.Is(err, rbacdata.ErrPersonalPermissionRequired):
		response.ErrorCode(c, http.StatusBadRequest, err.Error())
	default:
		msg := err.Error()
		if strings.Contains(msg, "不存在") || strings.Contains(msg, "不可通过个人菜单") {
			response.ErrorCode(c, http.StatusBadRequest, msg)
			return
		}
		response.ErrorCode(c, http.StatusInternalServerError, fallback+": "+msg)
	}
}

// GetUserPersonalPermissions 获取指定用户的个人专属主机授权与附加功能权限
func (s *UserService) GetUserPersonalPermissions(c *gin.Context) {
	if s.personalPermRepo == nil {
		response.Success(c, rbac.PersonalPermissionsOverview{
			HostGrants: []rbac.PersonalHostGrantVO{},
			MenuGrants: rbac.PersonalMenuGrantsVO{
				MenuIDs:     []uint{},
				RoleMenuMap: map[uint][]string{},
			},
		})
		return
	}
	userID, err := strconv.ParseUint(c.Param("id"), 10, 32)
	if err != nil || userID == 0 {
		response.ErrorCode(c, http.StatusBadRequest, "无效的用户ID")
		return
	}
	overview, err := s.personalPermRepo.GetOverview(c.Request.Context(), uint(userID))
	if err != nil {
		writePersonalGrantError(c, "读取个人专属授权失败", err)
		return
	}
	response.Success(c, overview)
}

// CreateUserPersonalHostGrant 新增用户个人主机/资产分组授权
func (s *UserService) CreateUserPersonalHostGrant(c *gin.Context) {
	if s.personalPermRepo == nil {
		response.ErrorCode(c, http.StatusInternalServerError, "个人授权服务未初始化")
		return
	}
	userID, err := strconv.ParseUint(c.Param("id"), 10, 32)
	if err != nil || userID == 0 {
		response.ErrorCode(c, http.StatusBadRequest, "无效的用户ID")
		return
	}
	var req rbac.PersonalHostGrantUpsert
	if err := c.ShouldBindJSON(&req); err != nil {
		response.ErrorCode(c, http.StatusBadRequest, "参数错误: "+err.Error())
		return
	}
	created, err := s.personalPermRepo.CreateHostGrant(c.Request.Context(), uint(userID), req)
	if err != nil {
		writePersonalGrantError(c, "新增个人主机授权失败", err)
		return
	}
	response.Success(c, created)
}

// UpdateUserPersonalHostGrant 更新用户个人主机/资产分组授权
func (s *UserService) UpdateUserPersonalHostGrant(c *gin.Context) {
	if s.personalPermRepo == nil {
		response.ErrorCode(c, http.StatusInternalServerError, "个人授权服务未初始化")
		return
	}
	userID, err := strconv.ParseUint(c.Param("id"), 10, 32)
	if err != nil || userID == 0 {
		response.ErrorCode(c, http.StatusBadRequest, "无效的用户ID")
		return
	}
	grantID, err := strconv.ParseUint(c.Param("grantId"), 10, 32)
	if err != nil || grantID == 0 {
		response.ErrorCode(c, http.StatusBadRequest, "无效的授权记录ID")
		return
	}
	var req rbac.PersonalHostGrantUpsert
	if err := c.ShouldBindJSON(&req); err != nil {
		response.ErrorCode(c, http.StatusBadRequest, "参数错误: "+err.Error())
		return
	}
	updated, err := s.personalPermRepo.UpdateHostGrant(c.Request.Context(), uint(userID), uint(grantID), req)
	if err != nil {
		writePersonalGrantError(c, "更新个人主机授权失败", err)
		return
	}
	response.Success(c, updated)
}

// DeleteUserPersonalHostGrant 删除用户个人主机/资产分组授权
func (s *UserService) DeleteUserPersonalHostGrant(c *gin.Context) {
	if s.personalPermRepo == nil {
		response.ErrorCode(c, http.StatusInternalServerError, "个人授权服务未初始化")
		return
	}
	userID, err := strconv.ParseUint(c.Param("id"), 10, 32)
	if err != nil || userID == 0 {
		response.ErrorCode(c, http.StatusBadRequest, "无效的用户ID")
		return
	}
	grantID, err := strconv.ParseUint(c.Param("grantId"), 10, 32)
	if err != nil || grantID == 0 {
		response.ErrorCode(c, http.StatusBadRequest, "无效的授权记录ID")
		return
	}
	if err := s.personalPermRepo.DeleteHostGrant(c.Request.Context(), uint(userID), uint(grantID)); err != nil {
		writePersonalGrantError(c, "删除个人主机授权失败", err)
		return
	}
	response.SuccessWithMessage(c, "已移除该条个人主机授权", nil)
}

// SaveUserPersonalMenuGrants 保存用户个人附加菜单与按钮权限
func (s *UserService) SaveUserPersonalMenuGrants(c *gin.Context) {
	if s.personalPermRepo == nil {
		response.ErrorCode(c, http.StatusInternalServerError, "个人授权服务未初始化")
		return
	}
	userID, err := strconv.ParseUint(c.Param("id"), 10, 32)
	if err != nil || userID == 0 {
		response.ErrorCode(c, http.StatusBadRequest, "无效的用户ID")
		return
	}
	var req rbac.PersonalMenuGrantSave
	if err := c.ShouldBindJSON(&req); err != nil {
		response.ErrorCode(c, http.StatusBadRequest, "参数错误: "+err.Error())
		return
	}
	if err := s.personalPermRepo.SaveMenuGrants(c.Request.Context(), uint(userID), req); err != nil {
		writePersonalGrantError(c, "保存附加功能权限失败", err)
		return
	}
	response.SuccessWithMessage(c, "个人附加功能权限已保存", nil)
}

// ListPersonalGrantHostCandidates 轻量查询全平台可选主机（支持跨分组按 IP / 主机名 / 分组检索，供个人主机授权弹窗使用）
func (s *UserService) ListPersonalGrantHostCandidates(c *gin.Context) {
	if s.hostLookupDB == nil {
		response.Success(c, gin.H{"list": []rbac.PersonalGrantHostSummary{}, "total": 0})
		return
	}
	keyword := strings.TrimSpace(c.Query("keyword"))
	groupID, _ := strconv.ParseUint(c.Query("groupId"), 10, 32)
	page, _ := strconv.Atoi(c.DefaultQuery("page", "1"))
	pageSize, _ := strconv.Atoi(c.DefaultQuery("pageSize", "200"))
	if page <= 0 {
		page = 1
	}
	if pageSize <= 0 {
		pageSize = 100
	}
	if pageSize > 500 {
		pageSize = 500
	}

	query := s.hostLookupDB.WithContext(c.Request.Context()).
		Table("hosts AS h").
		Joins("LEFT JOIN asset_group AS g ON g.id = h.group_id AND g.deleted_at IS NULL").
		Where("h.deleted_at IS NULL")
	if groupID > 0 {
		query = query.Where("h.group_id = ?", uint(groupID))
	}
	if keyword != "" {
		like := "%" + keyword + "%"
		query = query.Where("(h.name LIKE ? OR h.ip LIKE ? OR COALESCE(g.name, '') LIKE ?)", like, like, like)
	}

	var total int64
	if err := query.Count(&total).Error; err != nil {
		response.ErrorCode(c, http.StatusInternalServerError, "查询主机候选列表失败: "+err.Error())
		return
	}
	list := make([]rbac.PersonalGrantHostSummary, 0)
	if err := query.
		Select("h.id, h.name, h.ip, h.group_id, COALESCE(g.name, '未分组') AS group_name").
		Order("h.group_id ASC, h.id ASC").
		Offset((page - 1) * pageSize).
		Limit(pageSize).
		Scan(&list).Error; err != nil {
		response.ErrorCode(c, http.StatusInternalServerError, "查询主机候选列表失败: "+err.Error())
		return
	}
	response.Success(c, gin.H{"list": list, "total": total})
}
