package asset

import (
	"errors"
	"github.com/gin-gonic/gin"
	assetbiz "github.com/ydcloud-dy/opshub/internal/biz/asset"
	rbacbiz "github.com/ydcloud-dy/opshub/internal/biz/rbac"
	"github.com/ydcloud-dy/opshub/pkg/response"
	"gorm.io/gorm"
	"net/http"
)

func (s *HostInspectionService) ListInspectionTemplates(c *gin.Context) {
	user, ok := requireInspectionUser(c)
	if !ok {
		return
	}
	list, err := s.useCase.ListInspectionTemplates(c.Request.Context(), user)
	if err != nil {
		writeInspectionTemplateError(c, err)
		return
	}
	response.Success(c, gin.H{"list": list})
}
func (s *HostInspectionService) GetInspectionTemplate(c *gin.Context) {
	user, ok := requireInspectionUser(c)
	if !ok {
		return
	}
	id, ok := parseInspectionUintParam(c, "id")
	if !ok {
		return
	}
	item, err := s.useCase.GetInspectionTemplate(c.Request.Context(), id, user)
	if err != nil {
		writeInspectionTemplateError(c, err)
		return
	}
	response.Success(c, item)
}
func (s *HostInspectionService) CreateInspectionTemplate(c *gin.Context) {
	s.saveInspectionTemplate(c, 0)
}
func (s *HostInspectionService) UpdateInspectionTemplate(c *gin.Context) {
	id, ok := parseInspectionUintParam(c, "id")
	if !ok {
		return
	}
	s.saveInspectionTemplate(c, id)
}
func (s *HostInspectionService) saveInspectionTemplate(c *gin.Context, id uint) {
	user, ok := requireInspectionUser(c)
	if !ok {
		return
	}
	var req assetbiz.HostInspectionTemplateRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		response.ErrorCode(c, http.StatusBadRequest, "模板参数无效")
		return
	}
	if len(req.MonitorRuleIDs) > 0 {
		rules, err := s.inspectionMonitorRulesForUser(c, user)
		if err != nil {
			writeInspectionTemplateError(c, err)
			return
		}
		allowed := map[uint]bool{}
		for _, rule := range rules {
			allowed[rule.ID] = true
		}
		for _, id := range req.MonitorRuleIDs {
			if !allowed[id] {
				writeInspectionTemplateError(c, assetbiz.ErrInspectionTemplateForbidden)
				return
			}
		}
	}
	item, err := s.useCase.SaveInspectionTemplate(c.Request.Context(), id, req, user)
	if err != nil {
		writeInspectionTemplateError(c, err)
		return
	}
	response.Success(c, item)
}

func (s *HostInspectionService) inspectionMonitorRulesForUser(c *gin.Context, user uint) ([]assetbiz.HostInspectionMonitorRule, error) {
	if s.assetPermissionUseCase == nil {
		return nil, assetbiz.ErrInspectionTemplateForbidden
	}
	ids, err := s.assetPermissionUseCase.GetUserAccessibleHostIDsWithPermission(c.Request.Context(), user, rbacbiz.PermissionCollect)
	if err != nil {
		return nil, err
	}
	if ids == nil {
		ids = []uint{}
	}
	return s.useCase.ListInspectionMonitorRules(c.Request.Context(), ids)
}

func (s *HostInspectionService) ListInspectionMonitorRules(c *gin.Context) {
	user, ok := requireInspectionUser(c)
	if !ok {
		return
	}
	rules, err := s.inspectionMonitorRulesForUser(c, user)
	if err != nil {
		writeInspectionTemplateError(c, err)
		return
	}
	response.Success(c, gin.H{"list": rules})
}
func (s *HostInspectionService) DeleteInspectionTemplate(c *gin.Context) {
	user, ok := requireInspectionUser(c)
	if !ok {
		return
	}
	id, ok := parseInspectionUintParam(c, "id")
	if !ok {
		return
	}
	if err := s.useCase.DeleteInspectionTemplate(c.Request.Context(), id, user); err != nil {
		writeInspectionTemplateError(c, err)
		return
	}
	response.Success(c, nil)
}
func writeInspectionTemplateError(c *gin.Context, err error) {
	code := http.StatusBadRequest
	switch {
	case errors.Is(err, gorm.ErrRecordNotFound):
		code = http.StatusNotFound
	case errors.Is(err, assetbiz.ErrInspectionTemplateForbidden):
		code = http.StatusForbidden
	case errors.Is(err, assetbiz.ErrInspectionTemplateConflict), errors.Is(err, assetbiz.ErrInspectionTemplateInUse):
		code = http.StatusConflict
	}
	response.ErrorCode(c, code, err.Error())
}
