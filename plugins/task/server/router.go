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

package server

import (
	"context"
	"net/http"

	"github.com/gin-gonic/gin"
	rbacservice "github.com/ydcloud-dy/opshub/internal/service/rbac"
	"github.com/ydcloud-dy/opshub/pkg/response"
	"github.com/ydcloud-dy/opshub/plugins/task/model"
	"gorm.io/gorm"
)

const (
	ExecutePermission        = "task:execute"
	TemplateManagePermission = "task:template:manage"
	HistoryViewPermission    = "task:history:view"
	HistoryExportPermission  = "task:history:export"
	JobsManagePermission     = "task:job:manage"

	templateMenuCode     = "_task_task_templates"
	distributionMenuCode = "_task_task_file_distribution"
)

func RegisterRoutes(router *gin.RouterGroup, db *gorm.DB) {
	handler := NewHandler(db)
	registerTaskRoutes(router, handler, handler.checkMenu)
}

func registerTaskRoutes(router *gin.RouterGroup, handler *Handler, checkPermission func(context.Context, uint, string) (bool, error)) {
	require := func(code string) gin.HandlerFunc {
		return requireTaskPermission(checkPermission, code)
	}
	taskGroup := router.Group("/task")

	taskGroup.POST("/execute", require(ExecutePermission), handler.ExecuteTask)
	taskGroup.POST("/distribute", require(distributionMenuCode), handler.DistributeFiles)

	jobs := taskGroup.Group("/jobs")
	jobs.GET("", require(HistoryViewPermission), handler.ListJobTasks)
	jobs.GET("/:id", require(HistoryViewPermission), handler.GetJobTask)
	jobs.POST("", require(JobsManagePermission), handler.CreateJobTask)
	jobs.PUT("/:id", require(JobsManagePermission), handler.UpdateJobTask)

	templates := taskGroup.Group("/templates")
	templates.GET("", require(templateMenuCode), handler.ListJobTemplates)
	templates.GET("/all", requireTaskPermission(checkPermission, templateMenuCode, ExecutePermission), handler.GetAllJobTemplates)
	templates.GET("/:id", require(templateMenuCode), handler.GetJobTemplate)
	templates.POST("", require(TemplateManagePermission), handler.CreateJobTemplate)
	templates.PUT("/:id", require(TemplateManagePermission), handler.UpdateJobTemplate)
	templates.DELETE("/:id", require(TemplateManagePermission), handler.DeleteJobTemplate)

	ansible := taskGroup.Group("/ansible", require(JobsManagePermission))
	ansible.GET("", handler.ListAnsibleTasks)
	ansible.GET("/:id", handler.GetAnsibleTask)
	ansible.POST("", handler.CreateAnsibleTask)
	ansible.PUT("/:id", handler.UpdateAnsibleTask)
	ansible.DELETE("/:id", handler.DeleteAnsibleTask)

	executionHistory := taskGroup.Group("/execution-history", require(HistoryViewPermission))
	executionHistory.GET("", handler.ListExecutionHistory)
	executionHistory.GET("/:id", handler.GetExecutionHistory)
	executionHistory.POST("/export", require(HistoryExportPermission), handler.ExportExecutionHistory)
}

func requireTaskPermission(check func(context.Context, uint, string) (bool, error), codes ...string) gin.HandlerFunc {
	return func(c *gin.Context) {
		userID := rbacservice.GetUserID(c)
		if userID == 0 {
			response.ErrorCode(c, http.StatusUnauthorized, "未登录")
			c.Abort()
			return
		}
		for _, code := range codes {
			allowed, err := check(c.Request.Context(), userID, code)
			if err != nil {
				response.ErrorCode(c, http.StatusInternalServerError, "权限检查失败")
				c.Abort()
				return
			}
			if allowed {
				c.Next()
				return
			}
		}
		response.ErrorCode(c, http.StatusForbidden, "权限不足")
		c.Abort()
	}
}

// 自动注册表模型
func AutoMigrate(db *gorm.DB) error {
	return db.AutoMigrate(
		&model.JobTask{},
		&model.JobTemplate{},
		&model.AnsibleTask{},
	)
}
