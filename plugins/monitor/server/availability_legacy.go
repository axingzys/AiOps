package server

import (
	"errors"
	"net/http"
	"strconv"

	"github.com/gin-gonic/gin"
	"github.com/ydcloud-dy/opshub/plugins/monitor/model"
	"github.com/ydcloud-dy/opshub/plugins/monitor/service"
	"gorm.io/gorm"
)

// Keep old clients on the new engine too. Mutations of both representations are
// committed together; the old scheduler never runs a mapped monitor.
func (h *Handler) legacyAvailabilityList(c *gin.Context) {
	ah := NewAvailabilityHandler(h.db, newMonitorMenuPermissionChecker(h.db))
	actor, ok := ah.actor(c)
	if !ok {
		return
	}
	var mapped []model.AvailabilityMonitor
	q := h.db.WithContext(c.Request.Context()).Where("legacy_domain_id IS NOT NULL")
	if !actor.Admin {
		q = q.Where("owner_id IN ?", []uint{0, actor.UserID})
	}
	if err := q.Find(&mapped).Error; err != nil {
		availabilityReply(c, nil, err)
		return
	}
	ids := []uint{}
	for _, m := range mapped {
		if ah.hostAllowed(c.Request.Context(), actor, m.HostID) {
			ids = append(ids, *m.LegacyDomainID)
		}
	}
	rows := []model.DomainMonitor{}
	if len(ids) > 0 {
		if err := h.db.Where("id IN ?", ids).Order("created_at DESC").Find(&rows).Error; err != nil {
			availabilityReply(c, nil, err)
			return
		}
	}
	availabilityReply(c, rows, nil)
}
func (h *Handler) legacyAvailabilityAccess(c *gin.Context, write bool) (*AvailabilityHandler, service.AvailabilityActor, *model.AvailabilityMonitor, bool) {
	ah := NewAvailabilityHandler(h.db, newMonitorMenuPermissionChecker(h.db))
	actor, ok := ah.actor(c)
	if !ok {
		return ah, actor, nil, false
	}
	id := availabilityID(c)
	var m model.AvailabilityMonitor
	if id == 0 || h.db.WithContext(c.Request.Context()).Where("legacy_domain_id = ?", id).First(&m).Error != nil {
		availabilityReply(c, nil, gorm.ErrRecordNotFound)
		return ah, actor, nil, false
	}
	_, ok = ah.ensureMonitor(c, actor, m.ID, write)
	return ah, actor, &m, ok
}
func (h *Handler) legacyAvailabilityCreate(c *gin.Context) {
	ah := NewAvailabilityHandler(h.db, newMonitorMenuPermissionChecker(h.db))
	actor, ok := ah.actor(c)
	if !ok {
		return
	}
	var in model.DomainMonitor
	if c.ShouldBindJSON(&in) != nil {
		availabilityReply(c, nil, errors.New("域名监控配置不正确"))
		return
	}
	in.ID = 0
	in.Status = "unknown"
	in.LastCheck = nil
	in.NextCheck = nil
	err := h.db.WithContext(c.Request.Context()).Transaction(func(tx *gorm.DB) error {
		if err := tx.Create(&in).Error; err != nil {
			return err
		}
		if err := service.NewAvailabilityService(tx).SyncLegacyDomain(c.Request.Context(), in.ID); err != nil {
			return err
		}
		return tx.Model(&model.AvailabilityMonitor{}).Where("legacy_domain_id = ?", in.ID).Update("owner_id", actor.UserID).Error
	})
	availabilityReply(c, in, err)
}
func (h *Handler) legacyAvailabilityUpdate(c *gin.Context) {
	_, _, mapped, ok := h.legacyAvailabilityAccess(c, true)
	if !ok {
		return
	}
	var in model.DomainMonitor
	if c.ShouldBindJSON(&in) != nil {
		availabilityReply(c, nil, errors.New("域名监控配置不正确"))
		return
	}
	var old model.DomainMonitor
	err := h.db.WithContext(c.Request.Context()).Transaction(func(tx *gorm.DB) error {
		if err := tx.First(&old, *mapped.LegacyDomainID).Error; err != nil {
			return err
		}
		old.Domain = in.Domain
		old.CheckInterval = in.CheckInterval
		old.EnableSSL = in.EnableSSL
		old.EnableAlert = in.EnableAlert
		old.ResponseThreshold = in.ResponseThreshold
		old.SSLExpiryDays = in.SSLExpiryDays
		if in.Status == "paused" || in.Status == "normal" || in.Status == "abnormal" {
			old.Status = in.Status
		}
		if err := tx.Save(&old).Error; err != nil {
			return err
		}
		return service.NewAvailabilityService(tx).SyncLegacyDomain(c.Request.Context(), old.ID)
	})
	availabilityReply(c, old, err)
}
func (h *Handler) legacyAvailabilityDelete(c *gin.Context) {
	ah, actor, m, ok := h.legacyAvailabilityAccess(c, true)
	if !ok {
		return
	}
	availabilityReply(c, nil, ah.svc.Delete(c.Request.Context(), actor, m.ID))
}
func (h *Handler) legacyAvailabilityCheck(c *gin.Context) {
	ah, actor, m, ok := h.legacyAvailabilityAccess(c, true)
	if !ok {
		return
	}
	if err := ah.svc.Schedule(c.Request.Context(), actor, m.ID); err != nil {
		availabilityReply(c, nil, err)
		return
	}
	legacy, err := h.repo.GetByID(*m.LegacyDomainID)
	availabilityReply(c, legacy, err)
}
func (h *Handler) legacyAvailabilityGet(c *gin.Context) {
	_, _, m, ok := h.legacyAvailabilityAccess(c, false)
	if !ok {
		return
	}
	row, err := h.repo.GetByID(*m.LegacyDomainID)
	availabilityReply(c, row, err)
}
func (h *Handler) legacyAvailabilityHistory(c *gin.Context) {
	_, _, m, ok := h.legacyAvailabilityAccess(c, false)
	if !ok {
		return
	}
	page, _ := strconv.Atoi(c.DefaultQuery("page", "1"))
	size, _ := strconv.Atoi(c.DefaultQuery("pageSize", "20"))
	page = max(1, min(page, 10000))
	size = max(1, min(size, 100))
	var total int64
	q := h.db.WithContext(c.Request.Context()).Model(&model.AvailabilityCheck{}).Where("monitor_id = ?", m.ID)
	if err := q.Count(&total).Error; err != nil {
		availabilityReply(c, nil, err)
		return
	}
	checks := []model.AvailabilityCheck{}
	if err := q.Order("checked_at DESC,id DESC").Offset((page - 1) * size).Limit(size).Find(&checks).Error; err != nil {
		availabilityReply(c, nil, err)
		return
	}
	legacy, err := h.repo.GetByID(*m.LegacyDomainID)
	if err != nil {
		availabilityReply(c, nil, err)
		return
	}
	rows := make([]model.DomainCheckHistory, 0, len(checks))
	for _, check := range checks {
		ms := 0
		if check.ResponseTime != nil {
			ms = int(*check.ResponseTime)
		}
		rows = append(rows, model.DomainCheckHistory{ID: check.ID, DomainID: *m.LegacyDomainID, Domain: legacy.Domain, Status: check.Status, ResponseTime: ms, StatusCode: check.StatusCode, SSLExpiry: check.SSLExpiry, ErrorMessage: check.Message, CheckedAt: check.CheckedAt, CreatedAt: check.CheckedAt})
	}
	availabilityReply(c, gin.H{"list": rows, "total": total, "page": page, "pageSize": size}, nil)
}
func (h *Handler) legacyAvailabilityStats(c *gin.Context) {
	ah := NewAvailabilityHandler(h.db, newMonitorMenuPermissionChecker(h.db))
	actor, ok := ah.actor(c)
	if !ok {
		return
	}
	items, err := ah.svc.List(c.Request.Context(), actor)
	if err != nil {
		availabilityReply(c, nil, err)
		return
	}
	stats := map[string]int{"total": 0, "normal": 0, "abnormal": 0, "paused": 0, "unknown": 0}
	for _, m := range items {
		if m.LegacyDomainID == nil || !ah.hostAllowed(c.Request.Context(), actor, m.HostID) {
			continue
		}
		stats["total"]++
		status := m.Status
		if status != "normal" && status != "abnormal" && status != "paused" {
			status = "unknown"
		}
		stats[status]++
	}
	c.JSON(http.StatusOK, gin.H{"code": 0, "data": stats})
}
