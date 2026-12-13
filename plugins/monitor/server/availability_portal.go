package server

import (
	"context"

	"github.com/gin-gonic/gin"
	"github.com/ydcloud-dy/opshub/plugins/monitor/service"
	"gorm.io/gorm"
)

func (h *AvailabilityHandler) LookupHTTPSPortal(ctx context.Context, userID, monitorID uint) (*service.AvailabilityPortalView, error) {
	allowed, err := h.menuChecker(ctx, userID, AvailabilityMenuPermission)
	if err != nil {
		return nil, err
	}
	if !allowed {
		return nil, gorm.ErrRecordNotFound
	}
	actor, err := h.actorForUser(ctx, userID)
	if err != nil {
		return nil, err
	}
	monitor, err := h.svc.Get(ctx, actor, monitorID)
	if err != nil {
		return nil, err
	}
	if !service.IsHTTPSAvailabilityMonitor(monitor) || !h.hostAllowed(ctx, actor, monitor.HostID) {
		return nil, gorm.ErrRecordNotFound
	}
	view := h.svc.PortalView(ctx, *monitor)
	return &view, nil
}

func (h *AvailabilityHandler) HTTPSPortalOptions(c *gin.Context) {
	actor, ok := h.actor(c)
	if !ok {
		return
	}
	ctx := c.Request.Context()
	monitors, err := h.svc.HTTPSMonitors(ctx, actor)
	if err != nil {
		availabilityReply(c, nil, err)
		return
	}
	visible := make([]service.AvailabilityPortalOption, 0, len(monitors))
	for _, monitor := range monitors {
		if service.IsHTTPSAvailabilityMonitor(&monitor) && h.hostAllowed(ctx, actor, monitor.HostID) {
			visible = append(visible, service.PortalOption(monitor))
		}
	}
	availabilityReply(c, visible, nil)
}
