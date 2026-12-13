package service

import (
	"context"
	"net/url"
	"strings"
	"time"

	"github.com/ydcloud-dy/opshub/plugins/monitor/model"
)

type AvailabilityPortalOption struct {
	ID     uint   `json:"id"`
	Name   string `json:"name"`
	Target string `json:"target"`
}

type AvailabilityPortalView struct {
	AvailabilityPortalOption
	Status       string     `json:"status"`
	Location     string     `json:"location"`
	LastCheck    *time.Time `json:"lastCheck"`
	ResponseTime *float64   `json:"responseTime"`
}

func IsHTTPSAvailabilityMonitor(m *model.AvailabilityMonitor) bool {
	switch m.Type {
	case "http", "http_keyword", "http_json":
		target, err := url.Parse(m.Target)
		return err == nil && strings.EqualFold(target.Scheme, "https") && target.Hostname() != ""
	default:
		return false
	}
}

func (s *AvailabilityService) HTTPSMonitors(ctx context.Context, actor AvailabilityActor) ([]model.AvailabilityMonitor, error) {
	var rows []model.AvailabilityMonitor
	err := availabilityScope(s.db.WithContext(ctx), actor).
		Select("id", "name", "target", "host_id", "type").
		Where("type IN ? AND LOWER(target) LIKE ?", []string{"http", "http_keyword", "http_json"}, "https://%").
		Order("name, id").Limit(500).Find(&rows).Error
	return rows, err
}

func PortalOption(m model.AvailabilityMonitor) AvailabilityPortalOption {
	return AvailabilityPortalOption{ID: m.ID, Name: m.Name, Target: availabilitySafeTarget(m.Target)}
}

func (s *AvailabilityService) PortalView(ctx context.Context, m model.AvailabilityMonitor) AvailabilityPortalView {
	status := AvailabilityDisplayStatus(&m, availabilityNow())
	return AvailabilityPortalView{AvailabilityPortalOption: PortalOption(m), Status: status,
		Location: s.availabilityLocation(ctx, m), LastCheck: m.LastCheck, ResponseTime: m.ResponseTime}
}
