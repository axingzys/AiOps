package system

import (
	"context"
	"encoding/json"
	"net/http"
	"time"

	"github.com/gin-gonic/gin"
	systembiz "github.com/ydcloud-dy/opshub/internal/biz/system"
	"github.com/ydcloud-dy/opshub/pkg/logpolicy"
	"github.com/ydcloud-dy/opshub/pkg/response"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

func NewDatabaseHistoryPolicyHandler(db *gorm.DB) gin.HandlerFunc {
	return func(c *gin.Context) {
		conn := db.WithContext(c.Request.Context())
		if c.Request.Method == http.MethodPut {
			p := logpolicy.DefaultDatabaseHistoryPolicy()
			if err := c.ShouldBindJSON(&p); err != nil {
				response.ErrorCode(c, 400, "数据库历史策略格式错误")
				return
			}
			if err := p.Validate(); err != nil {
				response.ErrorCode(c, 400, err.Error())
				return
			}
			value, _ := json.Marshal(p)
			config := systembiz.SysConfig{Key: logpolicy.DatabaseHistoryPolicyKey, Value: string(value), Type: "json", Group: "database", Remark: "数据库历史分层留存；执行受对应类别的删除授权约束"}
			if err := conn.Clauses(clause.OnConflict{Columns: []clause.Column{{Name: "key"}}, DoUpdates: clause.Assignments(map[string]any{"value": string(value), "updated_at": time.Now(), "deleted_at": nil})}).Create(&config).Error; err != nil {
				response.ErrorCode(c, 503, "保存数据库历史策略失败")
				return
			}
		}
		p, err := logpolicy.LoadDatabaseHistoryPolicy(conn)
		if err != nil {
			response.ErrorCode(c, 503, "读取数据库历史策略失败")
			return
		}
		response.Success(c, gin.H{"policy": p, "deletionExecutionEnabled": logpolicy.CapacityDeletionEnabled(conn) || logpolicy.DeletionEnabled(conn), "capacityDeletionEnabled": logpolicy.CapacityDeletionEnabled(conn), "replicaDeletionEnabled": logpolicy.DeletionEnabled(conn), "tableDetailLimit": 100})
	}
}

func NewDatabaseHistoryPreviewHandler(db *gorm.DB) gin.HandlerFunc {
	return func(c *gin.Context) {
		ctx, cancel := context.WithTimeout(c.Request.Context(), 25*time.Second)
		defer cancel()
		conn := db.WithContext(ctx)
		p, err := logpolicy.LoadDatabaseHistoryPolicy(conn)
		if err != nil {
			response.ErrorCode(c, 503, "读取数据库历史策略失败")
			return
		}
		r, err := logpolicy.PreviewDatabaseHistory(conn, p, time.Now())
		if err != nil {
			response.ErrorCode(c, 503, "数据库历史预览未完成，请稍后重试；没有执行删除")
			return
		}
		response.Success(c, r)
	}
}

func NewHistoricalLogPreviewHandler(db *gorm.DB) gin.HandlerFunc {
	return func(c *gin.Context) {
		conn := db.WithContext(c.Request.Context())
		response.Success(c, gin.H{"dryRun": true, "buckets": logpolicy.HistoricalLogPreview(conn), "generatedAt": time.Now()})
	}
}
