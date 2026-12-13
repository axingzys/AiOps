package service

import (
	"context"
	"errors"
	"fmt"
	"net"
	"net/url"
	"regexp"
	"strings"
	"time"

	"github.com/ydcloud-dy/opshub/plugins/monitor/model"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

func (s *AvailabilityService) Retention(ctx context.Context) model.AvailabilityRetention {
	r := model.AvailabilityRetention{}
	_ = s.db.WithContext(ctx).First(&r, 1).Error
	if r.RawDays < 31 {
		r.RawDays = 31
	}
	if r.RollupDays < 366 {
		r.RollupDays = 366
	}
	return r
}
func (s *AvailabilityService) SaveRetention(ctx context.Context, r model.AvailabilityRetention) error {
	if r.RawDays < 31 || r.RawDays > 366 || r.RollupDays < 366 || r.RollupDays > 3650 || r.RollupDays < r.RawDays {
		return errors.New("原始记录保留 31～366 天，小时聚合保留 366～3650 天")
	}
	r.ID = 1
	return s.db.WithContext(ctx).Clauses(clause.OnConflict{Columns: []clause.Column{{Name: "id"}}, DoUpdates: clause.AssignmentColumns([]string{"raw_days", "rollup_days", "updated_at"})}).Create(&r).Error
}
func (s *AvailabilityService) saveStatusPage(ctx context.Context, actor AvailabilityActor, in model.AvailabilityStatusPage) (*model.AvailabilityStatusPage, error) {
	if !actor.Admin {
		return nil, errors.New("仅管理员可以发布状态页")
	}
	in.Slug = strings.TrimSpace(in.Slug)
	in.Title = strings.TrimSpace(in.Title)
	if len(in.Domains) > 10 || len(in.Description) > 1000 || len(in.Announcements) > 50 || len(in.LogoURL) > 2048 {
		return nil, errors.New("状态页配置超出长度限制")
	}
	if in.LogoURL != "" {
		u, e := url.Parse(in.LogoURL)
		if e != nil || u.User != nil || u.Fragment != "" || (strings.HasPrefix(in.LogoURL, "//") || (!strings.HasPrefix(in.LogoURL, "/") && u.Scheme != "https")) {
			return nil, errors.New("Logo 使用站内路径或 HTTPS 地址")
		}
	}
	domains := map[string]bool{}
	for i, d := range in.Domains {
		d = strings.ToLower(strings.TrimSpace(d))
		if strings.ContainsAny(d, "/:?#@ ") || !availabilityHostname(d) || net.ParseIP(d) != nil || domains[d] {
			return nil, errors.New("请填写唯一的状态页域名")
		}
		domains[d] = true
		in.Domains[i] = d
	}
	pages := []model.AvailabilityStatusPage{}
	if e := s.db.WithContext(ctx).Where("id <> ?", in.ID).Find(&pages).Error; e != nil {
		return nil, e
	}
	for _, page := range pages {
		for _, d := range page.Domains {
			if domains[d] {
				return nil, errors.New("状态页域名已被其他页面使用")
			}
		}
	}
	if !regexp.MustCompile(`^[a-z0-9][a-z0-9-]{1,79}$`).MatchString(in.Slug) || len(in.Title) == 0 || len(in.Title) > 100 || len(in.Entries) > 100 {
		return nil, errors.New("页面标识、名称或监控项数量无效")
	}
	seen := map[uint]bool{}
	for i := range in.Entries {
		entry := &in.Entries[i]
		entry.Name = strings.TrimSpace(entry.Name)
		entry.Group = strings.TrimSpace(entry.Group)
		if len(entry.Group) > 100 {
			return nil, errors.New("公开分组名称过长")
		}
		if seen[entry.MonitorID] || len(entry.Name) == 0 || len(entry.Name) > 100 {
			return nil, errors.New("请为每个监控填写公开名称，且不能重复选择")
		}
		seen[entry.MonitorID] = true
		var m model.AvailabilityMonitor
		if e := s.db.WithContext(ctx).First(&m, entry.MonitorID).Error; e != nil {
			return nil, errors.New("发布项不存在")
		}
	}
	oldAnnouncements := map[string]model.AvailabilityAnnouncement{}
	if in.ID != 0 {
		var old model.AvailabilityStatusPage
		if e := s.db.WithContext(ctx).First(&old, in.ID).Error; e != nil {
			return nil, e
		}
		for _, a := range old.Announcements {
			oldAnnouncements[a.ID] = a
		}
	}
	seenAnnouncements := map[string]bool{}
	now := availabilityNow()
	for i := range in.Announcements {
		a := &in.Announcements[i]
		a.Title = strings.TrimSpace(a.Title)
		if a.Title == "" || len(a.Title) > 150 || len(a.Content) > 2000 || (a.Status != "active" && a.Status != "resolved") {
			return nil, errors.New("请填写公告标题、内容和状态")
		}
		if a.ID == "" {
			a.ID = availabilityToken()
			a.CreatedAt = now
		} else {
			old, ok := oldAnnouncements[a.ID]
			if !ok || seenAnnouncements[a.ID] {
				return nil, errors.New("公告记录无效")
			}
			a.CreatedAt = old.CreatedAt
			a.ResolvedAt = old.ResolvedAt
		}
		seenAnnouncements[a.ID] = true
		if a.Status == "resolved" && a.ResolvedAt == nil {
			a.ResolvedAt = &now
		}
		if a.Status == "active" {
			a.ResolvedAt = nil
		}
	}
	if in.ID == 0 {
		in.OwnerID = actor.UserID
		return &in, s.db.WithContext(ctx).Create(&in).Error
	}
	var old model.AvailabilityStatusPage
	if e := s.db.WithContext(ctx).First(&old, in.ID).Error; e != nil {
		return nil, e
	}
	old.Slug, old.Title, old.Published, old.Entries = in.Slug, in.Title, in.Published, in.Entries
	old.Domains, old.LogoURL, old.Description, old.Announcements = in.Domains, in.LogoURL, in.Description, in.Announcements
	return &old, s.db.WithContext(ctx).Save(&old).Error
}

type AvailabilityPublicIncident struct {
	Status    string     `json:"status"`
	StartedAt time.Time  `json:"startedAt"`
	EndedAt   *time.Time `json:"endedAt"`
}
type AvailabilityPublicItem struct {
	Name      string                       `json:"name"`
	Group     string                       `json:"group,omitempty"`
	Key       int                          `json:"key"`
	Status    string                       `json:"status"`
	Uptime    *float64                     `json:"uptime"`
	Bars      []AvailabilityBucket         `json:"bars"`
	Incidents []AvailabilityPublicIncident `json:"incidents"`
}
type AvailabilityPublicPage struct {
	Slug          string                           `json:"slug"`
	Description   string                           `json:"description"`
	LogoURL       string                           `json:"logoUrl"`
	Announcements []model.AvailabilityAnnouncement `json:"announcements"`
	Title         string                           `json:"title"`
	Status        string                           `json:"status"`
	UpdatedAt     time.Time                        `json:"updatedAt"`
	Items         []AvailabilityPublicItem         `json:"items"`
}

func (s *AvailabilityService) PublicPage(ctx context.Context, slug string) (*AvailabilityPublicPage, error) {
	if len(slug) > 80 {
		return nil, gorm.ErrRecordNotFound
	}
	var page model.AvailabilityStatusPage
	if e := s.db.WithContext(ctx).Where("slug = ? AND published = ?", slug, true).First(&page).Error; e != nil {
		return nil, e
	}
	end := availabilityNow()
	start := end.Add(-24 * time.Hour)
	out := &AvailabilityPublicPage{Slug: page.Slug, Description: page.Description, LogoURL: page.LogoURL, Announcements: page.Announcements, Title: page.Title, Status: "normal", UpdatedAt: end, Items: []AvailabilityPublicItem{}}
	for index, entry := range page.Entries {
		var m model.AvailabilityMonitor
		if e := s.db.WithContext(ctx).First(&m, entry.MonitorID).Error; e != nil {
			if errors.Is(e, gorm.ErrRecordNotFound) {
				continue
			}
			return nil, e
		}
		checks, e := s.checksBetween(ctx, m.ID, start, end)
		if e != nil {
			return nil, e
		}
		stats, bars := availabilitySummarize(checks, start, end, 48)
		// Public DTO intentionally excludes IDs, addresses, raw values and messages.
		for i := range bars {
			bars[i].ResponseTime = nil
		}
		item := AvailabilityPublicItem{Group: entry.Group, Key: index + 1, Name: entry.Name, Status: AvailabilityDisplayStatus(&m, end), Uptime: stats.Uptime, Bars: bars, Incidents: []AvailabilityPublicIncident{}}
		var incidents []model.AvailabilityIncident
		if e := s.db.WithContext(ctx).Where("monitor_id = ? AND started_at < ? AND (ended_at IS NULL OR ended_at > ?)", m.ID, end, start).Order("started_at DESC").Limit(20).Find(&incidents).Error; e != nil {
			return nil, e
		}
		for _, v := range incidents {
			item.Incidents = append(item.Incidents, AvailabilityPublicIncident{Status: v.Status, StartedAt: v.StartedAt, EndedAt: v.EndedAt})
		}
		if item.Status == "abnormal" {
			out.Status = "abnormal"
		} else if out.Status == "normal" && item.Status != "normal" {
			out.Status = "unknown"
		}
		out.Items = append(out.Items, item)
	}
	if len(out.Items) == 0 {
		out.Status = "unknown"
	}
	return out, nil
}

func (s *AvailabilityService) PublicPageByDomain(ctx context.Context, domain string) (*AvailabilityPublicPage, error) {
	domain = strings.ToLower(strings.TrimSpace(domain))
	if host, _, e := net.SplitHostPort(domain); e == nil {
		domain = host
	}
	if !availabilityHostname(domain) {
		return nil, gorm.ErrRecordNotFound
	}
	var rows []model.AvailabilityStatusPage
	if e := s.db.WithContext(ctx).Where("published = ?", true).Find(&rows).Error; e != nil {
		return nil, e
	}
	for _, p := range rows {
		for _, d := range p.Domains {
			if d == domain {
				return s.PublicPage(ctx, p.Slug)
			}
		}
	}
	return nil, fmt.Errorf("%w", gorm.ErrRecordNotFound)
}

func (s *AvailabilityService) SaveStatusPage(ctx context.Context, actor AvailabilityActor, in model.AvailabilityStatusPage) (*model.AvailabilityStatusPage, error) {
	var out *model.AvailabilityStatusPage
	e := s.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		if e := availabilityLockConfiguration(tx); e != nil {
			return e
		}
		var err error
		out, err = NewAvailabilityService(tx).saveStatusPage(ctx, actor, in)
		return err
	})
	return out, e
}
