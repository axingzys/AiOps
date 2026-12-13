package server

import (
	"errors"
	"fmt"
	"strings"

	"github.com/gin-gonic/gin"
	"github.com/ydcloud-dy/opshub/plugins/monitor/model"
	"github.com/ydcloud-dy/opshub/plugins/monitor/service"
	"gorm.io/gorm"
)

// The client normalizes a Kuma export; credentials and notification definitions
// from the source are not imported. This endpoint never connects to a supplied
// source URL or opens a source database.
func (h *AvailabilityHandler) Import(c *gin.Context) {
	actor, ok := h.actor(c)
	if !ok {
		return
	}
	type entry struct {
		SourceKey string                    `json:"sourceKey"`
		GroupName string                    `json:"groupName"`
		Config    service.AvailabilityInput `json:"config"`
	}
	var in struct {
		DryRun bool    `json:"dryRun"`
		Items  []entry `json:"items"`
	}
	if c.ShouldBindJSON(&in) != nil || len(in.Items) < 1 || len(in.Items) > 500 {
		availabilityReply(c, nil, errors.New("一次导入 1～500 条监控配置"))
		return
	}
	seen := map[string]bool{}
	preview := []map[string]any{}
	for i := range in.Items {
		item := &in.Items[i]
		item.SourceKey = strings.TrimSpace(item.SourceKey)
		item.GroupName = strings.TrimSpace(item.GroupName)
		if item.SourceKey == "" || len(item.SourceKey) > 130 || seen[item.SourceKey] || len(item.GroupName) > 100 {
			availabilityReply(c, nil, errors.New("来源标识重复或分组名称过长"))
			return
		}
		seen[item.SourceKey] = true
		// Explicitly select channels after import; no duplicate external alerts.
		item.Config.Notify = false
		item.Config.ChannelIDs = nil
		if item.Config.CredentialID != 0 || item.Config.Options.ProxyCredentialID != 0 {
			item.Config.Enabled = false
		}
		item.Config.CredentialID = 0
		item.Config.Options.ProxyCredentialID = 0
		item.Config.Options.ProxyCredentialID = 0
		item.Config.ProbeNodeID = 0
		item.Config.Dependencies = nil
		item.Config.GroupID = 0
		item.Config.HostID = 0
		if item.Config.Type == "group" {
			item.Config.Options.MemberIDs = nil
			item.Config.Enabled = false
		}
		if !h.hostAllowed(c.Request.Context(), actor, item.Config.HostID) {
			c.JSON(403, gin.H{"code": 403, "message": "导入项包含未授权主机"})
			return
		}
		if err := h.svc.Validate(c.Request.Context(), actor, &item.Config); err != nil {
			availabilityReply(c, nil, fmt.Errorf("第 %d 项：%w", i+1, err))
			return
		}
		key := fmt.Sprintf("import:%d:%s", actor.UserID, item.SourceKey)
		var n int64
		if err := h.db.WithContext(c.Request.Context()).Unscoped().Model(&model.AvailabilityMonitor{}).Where("source_key = ?", key).Count(&n).Error; err != nil {
			availabilityReply(c, nil, err)
			return
		}
		preview = append(preview, map[string]any{"name": item.Config.Name, "type": item.Config.Type, "target": item.Config.Target, "groupName": item.GroupName, "exists": n > 0, "enabled": item.Config.Enabled})
	}
	if in.DryRun {
		availabilityReply(c, gin.H{"preview": preview}, nil)
		return
	}
	created, skipped := 0, 0
	err := h.db.WithContext(c.Request.Context()).Transaction(func(tx *gorm.DB) error {
		svc := service.NewAvailabilityService(tx)
		for _, item := range in.Items {
			key := fmt.Sprintf("import:%d:%s", actor.UserID, item.SourceKey)
			var n int64
			if err := tx.Unscoped().Model(&model.AvailabilityMonitor{}).Where("source_key = ?", key).Count(&n).Error; err != nil {
				return err
			}
			if n > 0 {
				skipped++
				continue
			}
			if item.GroupName != "" {
				g, err := svc.CreateGroup(c.Request.Context(), actor, item.GroupName)
				if err != nil {
					return err
				}
				item.Config.GroupID = g.ID
			}
			m, err := svc.Save(c.Request.Context(), actor, 0, item.Config)
			if err != nil {
				return err
			}
			if err := tx.Model(m).Update("source_key", key).Error; err != nil {
				return err
			}
			created++
		}
		return nil
	})
	availabilityReply(c, gin.H{"created": created, "skipped": skipped}, err)
}
