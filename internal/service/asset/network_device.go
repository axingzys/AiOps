package asset

import (
	"context"
	"errors"
	"net/http"
	"strconv"

	"github.com/gin-gonic/gin"
	"github.com/ydcloud-dy/opshub/internal/biz/asset"
	rbacservice "github.com/ydcloud-dy/opshub/internal/service/rbac"
	"github.com/ydcloud-dy/opshub/pkg/response"
	"gorm.io/gorm"
)

type NetworkDeviceService struct {
	repo asset.NetworkDeviceRepo
	auth *rbacservice.AuthMiddleware
}

func NewNetworkDeviceService(repo asset.NetworkDeviceRepo, auth *rbacservice.AuthMiddleware) *NetworkDeviceService {
	return &NetworkDeviceService{repo: repo, auth: auth}
}

func (s *NetworkDeviceService) resolveCapabilities(ctx context.Context, userID uint) (canManage, canBind, canMonitor bool, err error) {
	if s.auth == nil {
		return false, false, false, nil
	}
	canManage, err = s.auth.HasMenuPermission(ctx, userID, asset.NetworkDeviceManagePermission)
	if err != nil {
		return false, false, false, err
	}
	if canManage {
		canBind, err = s.auth.HasMenuPermission(ctx, userID, "credential:bind")
		if err != nil {
			return false, false, false, err
		}
	}
	canMonitor, err = s.auth.HasMenuPermission(ctx, userID, asset.NetworkDeviceMonitorMenuCode)
	if err != nil {
		return false, false, false, err
	}
	return canManage, canBind, canMonitor, nil
}

func (s *NetworkDeviceService) List(c *gin.Context) {
	query := asset.NetworkDeviceQuery{Page: 1, PageSize: 20}
	if err := c.ShouldBindQuery(&query); err != nil || query.Page < 1 || query.PageSize < 1 {
		response.ErrorCode(c, http.StatusBadRequest, "筛选或分页参数无效")
		return
	}
	ctx := c.Request.Context()
	userID := rbacservice.GetUserID(c)
	canManage, canBind, canMonitor, err := s.resolveCapabilities(ctx, userID)
	if err != nil {
		response.ErrorCode(c, http.StatusInternalServerError, "权限检查失败")
		return
	}
	devices, total, err := s.repo.List(ctx, query)
	if err != nil {
		response.ErrorCode(c, http.StatusInternalServerError, "加载网络设备失败")
		return
	}
	response.Success(c, gin.H{"list": devices, "total": total, "canManage": canManage, "canBind": canBind, "canMonitor": canMonitor})
}

func (s *NetworkDeviceService) Get(c *gin.Context) {
	id, ok := networkDeviceID(c)
	if !ok {
		return
	}
	ctx := c.Request.Context()
	userID := rbacservice.GetUserID(c)
	canManage, canBind, canMonitor, err := s.resolveCapabilities(ctx, userID)
	if err != nil {
		response.ErrorCode(c, http.StatusInternalServerError, "权限检查失败")
		return
	}
	device, err := s.repo.Get(ctx, id)
	if errors.Is(err, gorm.ErrRecordNotFound) {
		response.ErrorCode(c, http.StatusNotFound, "网络设备不存在")
		return
	}
	if err != nil {
		response.ErrorCode(c, http.StatusInternalServerError, "加载网络设备失败")
		return
	}
	response.Success(c, gin.H{"device": device, "canManage": canManage, "canBind": canBind, "canMonitor": canMonitor})
}

func (s *NetworkDeviceService) Create(c *gin.Context) {
	s.save(c, 0)
}

func (s *NetworkDeviceService) Update(c *gin.Context) {
	id, ok := networkDeviceID(c)
	if ok {
		s.save(c, id)
	}
}

func (s *NetworkDeviceService) save(c *gin.Context, id uint) {
	var input asset.NetworkDeviceInput
	if err := c.ShouldBindJSON(&input); err != nil {
		response.ErrorCode(c, http.StatusBadRequest, "请填写有效的设备名称、类型和管理地址，并选择凭据")
		return
	}
	device, err := input.Device(id)
	if err != nil {
		response.ErrorCode(c, http.StatusBadRequest, err.Error())
		return
	}
	switch err := s.repo.Save(c.Request.Context(), device); {
	case err == nil:
		response.Success(c, device)
	case errors.Is(err, gorm.ErrRecordNotFound):
		response.ErrorCode(c, http.StatusNotFound, "网络设备不存在")
	case errors.Is(err, asset.ErrNetworkDeviceCredential):
		response.ErrorCode(c, http.StatusBadRequest, err.Error())
	default:
		response.ErrorCode(c, http.StatusInternalServerError, "保存网络设备失败")
	}
}

func (s *NetworkDeviceService) Delete(c *gin.Context) {
	id, ok := networkDeviceID(c)
	if !ok {
		return
	}
	switch err := s.repo.Delete(c.Request.Context(), id); {
	case err == nil:
		response.SuccessWithMessage(c, "设备已删除", nil)
	case errors.Is(err, gorm.ErrRecordNotFound):
		response.ErrorCode(c, http.StatusNotFound, "网络设备不存在")
	default:
		response.ErrorCode(c, http.StatusInternalServerError, "删除网络设备失败")
	}
}

func networkDeviceID(c *gin.Context) (uint, bool) {
	id, err := strconv.ParseUint(c.Param("id"), 10, strconv.IntSize)
	if err != nil || id == 0 {
		response.ErrorCode(c, http.StatusBadRequest, "无效的设备 ID")
		return 0, false
	}
	return uint(id), true
}
