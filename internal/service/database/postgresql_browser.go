package database

import (
	"github.com/gin-gonic/gin"
	dbbiz "github.com/ydcloud-dy/opshub/internal/biz/database"
	"github.com/ydcloud-dy/opshub/pkg/response"
	"net/http"
)

func (s *Service) BrowsePostgreSQL(c *gin.Context)       { s.postgreSQLBrowser(c, false) }
func (s *Service) PostgreSQLObjectDetail(c *gin.Context) { s.postgreSQLBrowser(c, true) }
func (s *Service) postgreSQLBrowser(c *gin.Context, detail bool) {
	id, ok := parseUintParam(c, "id", "实例ID")
	if !ok {
		return
	}
	if !s.ensureDatabasePermission(c, id, c.Query("databaseName"), dbbiz.DatabasePermissionView) {
		return
	}
	var req dbbiz.PostgreSQLBrowseRequest
	if err := c.ShouldBindQuery(&req); err != nil {
		response.ErrorCode(c, http.StatusBadRequest, "对象浏览参数错误")
		return
	}
	var result any
	var err error
	if detail {
		result, err = s.useCase.PostgreSQLObjectDetail(c.Request.Context(), id, req)
	} else {
		result, err = s.useCase.BrowsePostgreSQL(c.Request.Context(), id, req)
	}
	if err != nil {
		writeDatabaseError(c, "读取失败: ", err)
		return
	}
	response.Success(c, result)
}
