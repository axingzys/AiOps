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

package asset

import (
	"context"
	"errors"
	"net/http"
	"strconv"

	"github.com/gin-gonic/gin"
	"github.com/ydcloud-dy/opshub/internal/biz/asset"
	"github.com/ydcloud-dy/opshub/internal/biz/rbac"
	rbacService "github.com/ydcloud-dy/opshub/internal/service/rbac"
	"github.com/ydcloud-dy/opshub/pkg/response"
)

type AssetGroupService struct {
	groupUseCase *asset.AssetGroupUseCase
	hostUseCase  *asset.HostUseCase
	permissions  *rbac.AssetPermissionUseCase
	hostRepo     asset.HostRepo
	canManage    func(context.Context, uint) (bool, error)
}

func NewAssetGroupService(groupUseCase *asset.AssetGroupUseCase, permissions *rbac.AssetPermissionUseCase) *AssetGroupService {
	return &AssetGroupService{
		groupUseCase: groupUseCase,
		permissions:  permissions,
	}
}

func (s *AssetGroupService) SetHostRepo(hostRepo asset.HostRepo) {
	s.hostRepo = hostRepo
}

func (s *AssetGroupService) SetHostUseCase(hostUseCase *asset.HostUseCase) {
	s.hostUseCase = hostUseCase
}

func isBadAssetGroupError(err error) bool {
	return errors.Is(err, asset.ErrInvalidAssetGroupParent) ||
		errors.Is(err, asset.ErrAssetGroupCycle) ||
		errors.Is(err, asset.ErrAssetGroupNameEmpty) ||
		errors.Is(err, asset.ErrAssetGroupDuplicateName) ||
		errors.Is(err, asset.ErrAssetGroupDuplicateCode) ||
		errors.Is(err, asset.ErrAssetGroupHasChildren) ||
		errors.Is(err, asset.ErrAssetGroupHasHosts) ||
		errors.Is(err, asset.ErrInvalidTargetAssetGroup)
}

func (s *AssetGroupService) SetManagementPermissionChecker(check func(context.Context, uint) (bool, error)) {
	s.canManage = check
}

// CreateGroup 创建分组
// @Summary 创建资产分组
// @Description 创建新的资产分组
// @Tags 资产分组管理
// @Accept json
// @Produce json
// @Security Bearer
// @Param body body asset.AssetGroupRequest true "分组信息"
// @Success 200 {object} response.Response "创建成功"
// @Failure 400 {object} response.Response "参数错误"
// @Router /api/v1/asset-groups [post]
func (s *AssetGroupService) CreateGroup(c *gin.Context) {
	var req asset.AssetGroupRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		response.ErrorCode(c, http.StatusBadRequest, "参数错误: "+err.Error())
		return
	}

	ctx := c.Request.Context()
	group := req.ToModel()
	if group.ParentID != 0 && s.permissions != nil {
		allowed, err := s.permissions.CanChangeGroupParent(ctx, rbacService.GetUserID(c), 0, group.ParentID)
		if err != nil {
			response.ErrorCode(c, http.StatusInternalServerError, "检查分组继承授权失败")
			return
		}
		if !allowed {
			response.ErrorCode(c, http.StatusForbidden, "在包含子分组继承授权的分组下新建子分组仅限管理员")
			return
		}
	}
	if err := s.groupUseCase.Create(ctx, group); err != nil {
		if isBadAssetGroupError(err) {
			response.ErrorCode(c, http.StatusBadRequest, err.Error())
			return
		}
		response.ErrorCode(c, http.StatusInternalServerError, "创建失败: "+err.Error())
		return
	}

	response.Success(c, group)
}

// UpdateGroup 更新分组
// @Summary 更新资产分组
// @Description 更新指定的资产分组信息
// @Tags 资产分组管理
// @Accept json
// @Produce json
// @Security Bearer
// @Param id path int true "分组ID"
// @Param body body asset.AssetGroupRequest true "分组信息"
// @Success 200 {object} response.Response "更新成功"
// @Failure 400 {object} response.Response "参数错误"
// @Router /api/v1/asset-groups/{id} [put]
func (s *AssetGroupService) UpdateGroup(c *gin.Context) {
	idStr := c.Param("id")
	id, err := strconv.ParseUint(idStr, 10, 32)
	if err != nil {
		response.ErrorCode(c, http.StatusBadRequest, "无效的分组ID")
		return
	}

	var req asset.AssetGroupRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		response.ErrorCode(c, http.StatusBadRequest, "参数错误: "+err.Error())
		return
	}

	ctx := c.Request.Context()
	existing, err := s.groupUseCase.GetByID(ctx, uint(id))
	if err != nil {
		response.ErrorCode(c, http.StatusNotFound, "分组不存在")
		return
	}
	group := req.ToModel()
	group.ID = uint(id)
	if req.ParentID == nil {
		group.ParentID = existing.ParentID
	}
	if group.ParentID != existing.ParentID && s.permissions != nil {
		allowed, err := s.permissions.CanChangeGroupParent(ctx, rbacService.GetUserID(c), group.ID, group.ParentID)
		if err != nil {
			response.ErrorCode(c, http.StatusInternalServerError, "检查分组继承授权失败")
			return
		}
		if !allowed {
			response.ErrorCode(c, http.StatusForbidden, "涉及子分组继承授权的分组移动仅限管理员")
			return
		}
	}
	if err := s.groupUseCase.Update(ctx, group); err != nil {
		if isBadAssetGroupError(err) {
			response.ErrorCode(c, http.StatusBadRequest, err.Error())
			return
		}
		response.ErrorCode(c, http.StatusInternalServerError, "更新失败: "+err.Error())
		return
	}

	response.Success(c, group)
}

// ReorderGroup 调整资产分组顺序与上级分组
func (s *AssetGroupService) ReorderGroup(c *gin.Context) {
	var req asset.AssetGroupReorderRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		response.ErrorCode(c, http.StatusBadRequest, "参数错误: "+err.Error())
		return
	}
	ctx := c.Request.Context()
	existing, err := s.groupUseCase.GetByID(ctx, req.ID)
	if err != nil {
		response.ErrorCode(c, http.StatusNotFound, "分组不存在")
		return
	}
	if req.ParentID != existing.ParentID && s.permissions != nil {
		allowed, err := s.permissions.CanChangeGroupParent(ctx, rbacService.GetUserID(c), req.ID, req.ParentID)
		if err != nil {
			response.ErrorCode(c, http.StatusInternalServerError, "检查分组继承授权失败")
			return
		}
		if !allowed {
			response.ErrorCode(c, http.StatusForbidden, "涉及子分组继承授权的分组移动仅限管理员")
			return
		}
	}
	if err := s.groupUseCase.Reorder(ctx, req); err != nil {
		if isBadAssetGroupError(err) {
			response.ErrorCode(c, http.StatusBadRequest, err.Error())
			return
		}
		response.ErrorCode(c, http.StatusInternalServerError, "调整分组顺序失败: "+err.Error())
		return
	}
	response.SuccessWithMessage(c, "分组顺序已更新", nil)
}

// DeleteGroup 删除分组
// @Summary 删除资产分组
// @Description 删除指定的资产分组
// @Tags 资产分组管理
// @Accept json
// @Produce json
// @Security Bearer
// @Param id path int true "分组ID"
// @Success 200 {object} response.Response "删除成功"
// @Failure 400 {object} response.Response "参数错误"
// @Router /api/v1/asset-groups/{id} [delete]
func (s *AssetGroupService) DeleteGroup(c *gin.Context) {
	idStr := c.Param("id")
	id, err := strconv.ParseUint(idStr, 10, 32)
	if err != nil {
		response.ErrorCode(c, http.StatusBadRequest, "无效的分组ID")
		return
	}

	ctx := c.Request.Context()
	userID := rbacService.GetUserID(c)
	opts := asset.AssetGroupDeleteOptions{
		RelocateHosts: c.Query("relocateHosts") == "true" || c.Query("relocateHosts") == "1",
	}
	if targetStr := c.Query("targetGroupId"); targetStr != "" {
		parsedTarget, parseErr := strconv.ParseUint(targetStr, 10, 32)
		if parseErr != nil {
			response.ErrorCode(c, http.StatusBadRequest, "无效的目标分组ID")
			return
		}
		opts.TargetGroupID = uint(parsedTarget)
	}

	if s.permissions != nil {
		grants, err := s.permissions.GetByAssetGroupID(ctx, uint(id))
		if err != nil {
			response.ErrorCode(c, http.StatusInternalServerError, "检查分组授权失败")
			return
		}
		allowed, err := s.permissions.CanChangeGroupParent(ctx, userID, uint(id), 0)
		if err != nil {
			response.ErrorCode(c, http.StatusInternalServerError, "检查分组继承授权失败")
			return
		}
		if len(grants) > 0 {
			admin, adminErr := s.permissions.IsAdmin(ctx, userID)
			if adminErr != nil {
				response.ErrorCode(c, http.StatusInternalServerError, "检查管理员权限失败")
				return
			}
			allowed = allowed && admin
		}
		if !allowed {
			response.ErrorCode(c, http.StatusForbidden, "已配置角色授权或涉及子分组继承的分组仅限管理员删除")
			return
		}
		if opts.RelocateHosts && s.hostRepo != nil {
			hosts, err := s.hostRepo.GetByGroupID(ctx, uint(id))
			if err != nil {
				response.ErrorCode(c, http.StatusInternalServerError, "检查组内主机失败")
				return
			}
			for _, host := range hosts {
				if host == nil {
					continue
				}
				canEdit, err := s.permissions.CheckHostOperationPermission(ctx, userID, host.ID, rbac.PermissionEdit)
				if err != nil {
					response.ErrorCode(c, http.StatusInternalServerError, "检查主机编辑权限失败")
					return
				}
				canMove, err := s.permissions.CanMoveHostToGroup(ctx, userID, host.ID, opts.TargetGroupID)
				if err != nil {
					response.ErrorCode(c, http.StatusInternalServerError, "检查主机迁移权限失败")
					return
				}
				if !canEdit || !canMove {
					response.ErrorCode(c, http.StatusForbidden, "权限不足：无法将组内主机迁移至目标分组")
					return
				}
			}
		}
	}
	if err := s.groupUseCase.DeleteWithOptions(ctx, uint(id), opts); err != nil {
		response.ErrorCode(c, http.StatusBadRequest, err.Error())
		return
	}

	response.SuccessWithMessage(c, "删除成功", nil)
}

// GetGroup 获取分组详情
// @Summary 获取资产分组详情
// @Description 获取指定资产分组的详细信息
// @Tags 资产分组管理
// @Accept json
// @Produce json
// @Security Bearer
// @Param id path int true "分组ID"
// @Success 200 {object} response.Response "获取成功"
// @Failure 404 {object} response.Response "分组不存在"
// @Router /api/v1/asset-groups/{id} [get]
func (s *AssetGroupService) GetGroup(c *gin.Context) {
	idStr := c.Param("id")
	id, err := strconv.ParseUint(idStr, 10, 32)
	if err != nil {
		response.ErrorCode(c, http.StatusBadRequest, "无效的分组ID")
		return
	}

	group, err := s.groupUseCase.GetByID(c.Request.Context(), uint(id))
	if err != nil {
		response.ErrorCode(c, http.StatusNotFound, "分组不存在")
		return
	}

	response.Success(c, group)
}

// GetGroupTree 获取分组树
// @Summary 获取资产分组树
// @Description 获取资产分组的树形结构数据
// @Tags 资产分组管理
// @Accept json
// @Produce json
// @Security Bearer
// @Success 200 {object} response.Response "获取成功"
// @Router /api/v1/asset-groups/tree [get]
func (s *AssetGroupService) GetGroupTree(c *gin.Context) {
	if navigation := s.groupNavigation(c); navigation != nil {
		response.Success(c, navigation.Groups)
	}
}

func (s *AssetGroupService) GetGroupNavigation(c *gin.Context) {
	if navigation := s.groupNavigation(c); navigation != nil {
		response.Success(c, navigation)
	}
}

func (s *AssetGroupService) groupNavigation(c *gin.Context) *asset.AssetGroupNavigationVO {
	ids, ok := listVisibleHostIDs(c, s.permissions)
	if !ok {
		return nil
	}
	ctx := c.Request.Context()
	canManage := false
	if s.canManage != nil {
		allowed, err := s.canManage(ctx, rbacService.GetUserID(c))
		if err != nil {
			response.ErrorCode(c, http.StatusInternalServerError, "查询分组管理权限失败")
			return nil
		}
		canManage = allowed
	}
	navigation, err := s.groupUseCase.GetNavigation(ctx, ids, canManage)
	if err != nil {
		response.ErrorCode(c, http.StatusInternalServerError, "查询分组失败")
		return nil
	}
	return navigation
}

// GetParentOptions 获取父级分组选项
// @Summary 获取父级分组选项
// @Description 获取可选的父级资产分组列表
// @Tags 资产分组管理
// @Accept json
// @Produce json
// @Security Bearer
// @Success 200 {object} response.Response "获取成功"
// @Router /api/v1/asset-groups/parent-options [get]
func (s *AssetGroupService) GetParentOptions(c *gin.Context) {
	options, err := s.groupUseCase.GetParentOptions(c.Request.Context())
	if err != nil {
		response.ErrorCode(c, http.StatusInternalServerError, "查询失败: "+err.Error())
		return
	}

	response.Success(c, options)
}

// ConvertGroupToHypervisor 将传统宿主机子分组升级为宿主机拓扑关系
func (s *AssetGroupService) ConvertGroupToHypervisor(c *gin.Context) {
	if s.hostUseCase == nil {
		response.ErrorCode(c, http.StatusInternalServerError, "主机服务未初始化")
		return
	}
	id, err := strconv.ParseUint(c.Param("id"), 10, 32)
	if err != nil || id == 0 {
		response.ErrorCode(c, http.StatusBadRequest, "无效的分组ID")
		return
	}
	var req asset.ConvertGroupToHypervisorRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		response.ErrorCode(c, http.StatusBadRequest, "参数错误: "+err.Error())
		return
	}

	ctx := c.Request.Context()
	userID := rbacService.GetUserID(c)
	group, err := s.groupUseCase.GetByID(ctx, uint(id))
	if err != nil || group == nil {
		response.ErrorCode(c, http.StatusNotFound, "分组不存在")
		return
	}

	targetGroupID := group.ParentID
	if req.TargetGroupID != nil {
		targetGroupID = *req.TargetGroupID
	}
	if targetGroupID == uint(id) && req.DeleteSourceGroup {
		targetGroupID = group.ParentID
	}

	if s.permissions != nil {
		if req.HypervisorHostID > 0 {
			canEditHV, pErr := s.permissions.CheckHostOperationPermission(ctx, userID, req.HypervisorHostID, rbac.PermissionEdit)
			if pErr != nil || !canEditHV {
				response.ErrorCode(c, http.StatusForbidden, "权限不足：缺少对所选宿主机的编辑权限")
				return
			}
		} else if targetGroupID == 0 {
			admin, aErr := s.permissions.IsAdmin(ctx, userID)
			if aErr != nil || !admin {
				response.ErrorCode(c, http.StatusForbidden, "在未分组下直接创建宿主机仅限管理员，请先指定归属机柜/上级分组")
				return
			}
		}
		if req.DeleteSourceGroup {
			grants, gErr := s.permissions.GetByAssetGroupID(ctx, uint(id))
			if gErr != nil {
				response.ErrorCode(c, http.StatusInternalServerError, "检查分组授权失败")
				return
			}
			allowed, cErr := s.permissions.CanChangeGroupParent(ctx, userID, uint(id), 0)
			if cErr != nil {
				response.ErrorCode(c, http.StatusInternalServerError, "检查分组继承授权失败")
				return
			}
			if len(grants) > 0 {
				admin, aErr := s.permissions.IsAdmin(ctx, userID)
				if aErr != nil {
					response.ErrorCode(c, http.StatusInternalServerError, "检查管理员权限失败")
					return
				}
				allowed = allowed && admin
			}
			if !allowed {
				response.ErrorCode(c, http.StatusForbidden, "已配置角色授权或涉及子分组继承的分组仅限管理员删除")
				return
			}
		}
		if s.hostRepo != nil {
			members, mErr := s.hostRepo.GetByGroupID(ctx, uint(id))
			if mErr != nil {
				response.ErrorCode(c, http.StatusInternalServerError, "检查组内主机失败")
				return
			}
			for _, host := range members {
				if host == nil {
					continue
				}
				canEdit, eErr := s.permissions.CheckHostOperationPermission(ctx, userID, host.ID, rbac.PermissionEdit)
				if eErr != nil || !canEdit {
					response.ErrorCode(c, http.StatusForbidden, "权限不足：缺少组内主机编辑权限")
					return
				}
				if req.MoveHostsToParentGroup || req.DeleteSourceGroup {
					canMove, mvErr := s.permissions.CanMoveHostToGroup(ctx, userID, host.ID, targetGroupID)
					if mvErr != nil || !canMove {
						response.ErrorCode(c, http.StatusForbidden, "权限不足：无法将组内主机移至目标分组")
						return
					}
				}
			}
		}
	}

	res, err := s.hostUseCase.ConvertGroupToHypervisor(ctx, uint(id), &req)
	if err != nil {
		response.ErrorCode(c, http.StatusBadRequest, err.Error())
		return
	}
	response.Success(c, res)
}
