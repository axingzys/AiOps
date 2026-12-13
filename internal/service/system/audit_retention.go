package system

import (
	"context"
	"github.com/gin-gonic/gin"
	"github.com/ydcloud-dy/opshub/pkg/logpolicy"
	"github.com/ydcloud-dy/opshub/pkg/response"
	"gorm.io/gorm"
	"time"
)

func NewAuditRetentionPreviewHandler(db *gorm.DB, service *ConfigService) gin.HandlerFunc {
	return func(c *gin.Context) {
		ctx, cancel := context.WithTimeout(c.Request.Context(), 30*time.Second)
		defer cancel()
		config, err := service.configUseCase.GetAuditLogConfig(ctx)
		if err != nil {
			response.ErrorCode(c, 503, "读取审计留存策略失败")
			return
		}
		buckets, err := logpolicy.PreviewAudit(db.WithContext(ctx), logpolicy.AuditRetention{StandardDays: config.RetentionDays, CriticalDays: config.CriticalRetentionDays, TransportDays: config.TransportRetentionDays}, time.Now())
		if err != nil {
			response.ErrorCode(c, 503, "审计清理预览暂不可用，请稍后重试")
			return
		}
		var total int64
		for _, bucket := range buckets {
			total += bucket.Rows
		}
		response.Success(c, gin.H{"dryRun": true, "deletionExecutionEnabled": logpolicy.DeletionEnabled(db), "buckets": buckets, "totalRows": total, "generatedAt": time.Now()})
	}
}
