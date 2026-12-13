package service

import (
	"context"
	"errors"
	"strconv"
	"strings"
	"time"
	_ "time/tzdata"

	assetbiz "github.com/ydcloud-dy/opshub/internal/biz/asset"
	"github.com/ydcloud-dy/opshub/plugins/monitor/model"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

func availabilityCredentialCompatible(t string, c *assetbiz.Credential) bool {
	switch t {
	case "http", "http_keyword", "http_json", "websocket", "grpc":
		return c.AuthMethod == "basic" || c.AuthMethod == "bearer" || c.AuthMethod == "oauth2" || c.AuthMethod == "x509"
	case "rabbitmq", "rabbitmq_queue":
		return c.AuthMethod == "basic" && c.Category == "middleware" && c.TargetType == "rabbitmq"
	case "mysql", "postgres", "sqlserver", "mongodb", "oracle":
		target := t
		if target == "postgres" {
			target = "postgresql"
		}
		return c.Category == "database" && c.TargetType == target && c.AuthMethod == "db_password"
	case "redis":
		return c.Category == "database" && c.TargetType == "redis" && (c.AuthMethod == "redis_password" || c.AuthMethod == "redis_acl")
	case "kafka", "kafka_lag", "kafka_producer":
		return c.Category == "middleware" && c.TargetType == "kafka" && c.AuthMethod == "sasl_plain"
	case "sftp":
		return c.Category == "host" && (c.AuthMethod == "password" || c.AuthMethod == "ssh_key") && c.Protocol == "ssh"
	case "smtp", "mqtt":
		return c.TargetType == t && c.AuthMethod == "basic"
	case "snmp":
		return c.TargetType == "snmp" && (c.AuthMethod == "snmp_community" || c.AuthMethod == "snmp_v3")
	}
	return false
}
func availabilityLockConfiguration(tx *gorm.DB) error {
	// Serializes graph writes so concurrent saves cannot introduce a cycle.
	if e := tx.Clauses(clause.OnConflict{DoNothing: true}).Create(&model.AvailabilityRetention{ID: 1, RawDays: 31, RollupDays: 366}).Error; e != nil {
		return e
	}
	var lock model.AvailabilityRetention
	return tx.Clauses(clause.Locking{Strength: "UPDATE"}).First(&lock, 1).Error
}
func validateAvailabilityDependencies(ctx context.Context, tx *gorm.DB, actor AvailabilityActor, id uint, deps []uint) error {
	if len(deps) == 0 {
		return nil
	}
	rows := []model.AvailabilityMonitor{}
	if e := tx.WithContext(ctx).Find(&rows).Error; e != nil {
		return e
	}
	byID := map[uint]model.AvailabilityMonitor{}
	for _, m := range rows {
		if m.Type == "group" {
			m.Dependencies = append(m.Dependencies, m.Options.MemberIDs...)
		}
		byID[m.ID] = m
	}
	for _, d := range deps {
		m, ok := byID[d]
		if !ok || d == id || (!actor.Admin && m.OwnerID != 0 && m.OwnerID != actor.UserID) {
			return errors.New("上游依赖不存在、无权使用或指向自身")
		}
	}
	visiting, visited := map[uint]bool{}, map[uint]bool{}
	var visit func(uint) bool
	visit = func(n uint) bool {
		if n == id && id != 0 {
			return false
		}
		if visiting[n] {
			return false
		}
		if visited[n] {
			return true
		}
		visiting[n] = true
		for _, child := range byID[n].Dependencies {
			if !visit(child) {
				return false
			}
		}
		delete(visiting, n)
		visited[n] = true
		return true
	}
	for _, d := range deps {
		if !visit(d) {
			return errors.New("服务依赖不能形成循环")
		}
	}
	return nil
}
func validateAvailabilitySchedule(s model.AvailabilitySchedule) error {
	if !s.Enabled {
		return nil
	}
	if _, e := time.LoadLocation(s.Timezone); e != nil {
		return errors.New("维护时区无效")
	}
	p := strings.Split(s.Start, ":")
	if len(p) != 2 {
		return errors.New("维护开始时间格式为 HH:mm")
	}
	h, e := strconv.Atoi(p[0])
	m, err := strconv.Atoi(p[1])
	if e != nil || err != nil || len(p[0]) != 2 || len(p[1]) != 2 || h < 0 || h > 23 || m < 0 || m > 59 || s.DurationMinutes < 1 || s.DurationMinutes > 1440 || len(s.Weekdays) == 0 || len(s.Weekdays) > 7 {
		return errors.New("周期维护时间无效")
	}
	for _, d := range s.Weekdays {
		if d < 0 || d > 6 {
			return errors.New("维护星期无效")
		}
	}
	return nil
}
func availabilityMaintenanceEnd(m *model.AvailabilityMonitor, at time.Time) *time.Time {
	var until *time.Time
	if m.MaintenanceStart != nil && m.MaintenanceEnd != nil && !at.Before(*m.MaintenanceStart) && at.Before(*m.MaintenanceEnd) {
		e := *m.MaintenanceEnd
		until = &e
	}
	s := m.MaintenanceSchedule
	if !s.Enabled {
		return until
	}
	loc, e := time.LoadLocation(s.Timezone)
	if e != nil {
		return until
	}
	p := strings.Split(s.Start, ":")
	if len(p) != 2 {
		return until
	}
	h, _ := strconv.Atoi(p[0])
	minute, _ := strconv.Atoi(p[1])
	local := at.In(loc)
	for _, day := range []time.Time{local, local.AddDate(0, 0, -1)} {
		match := false
		for _, d := range s.Weekdays {
			if d == int(day.Weekday()) {
				match = true
			}
		}
		if !match {
			continue
		}
		start := time.Date(day.Year(), day.Month(), day.Day(), h, minute, 0, 0, loc)
		end := start.Add(time.Duration(s.DurationMinutes) * time.Minute)
		if !at.Before(start) && at.Before(end) && (until == nil || end.After(*until)) {
			u := end.UTC()
			until = &u
		}
	}
	return until
}
func (s *AvailabilityService) suppressed(ctx context.Context, db *gorm.DB, m *model.AvailabilityMonitor, now time.Time) ([]string, error) {
	out := []string{}
	seen := map[uint]bool{}
	todo := append([]uint(nil), m.Dependencies...)
	for len(todo) > 0 && len(seen) < 500 {
		id := todo[0]
		todo = todo[1:]
		if seen[id] {
			continue
		}
		seen[id] = true
		var parent model.AvailabilityMonitor
		e := db.WithContext(ctx).First(&parent, id).Error
		if errors.Is(e, gorm.ErrRecordNotFound) {
			continue
		}
		if e != nil {
			return nil, e
		}
		status := AvailabilityDisplayStatus(&parent, now)
		if status == "abnormal" || status == "maintenance" {
			out = append(out, parent.Name)
		}
		todo = append(todo, parent.Dependencies...)
	}
	return out, nil
}

func availabilityNextMaintenanceStart(m *model.AvailabilityMonitor, at time.Time) *time.Time {
	var next *time.Time
	if m.MaintenanceStart != nil && m.MaintenanceStart.After(at) {
		t := *m.MaintenanceStart
		next = &t
	}
	schedule := m.MaintenanceSchedule
	if !schedule.Enabled {
		return next
	}
	loc, e := time.LoadLocation(schedule.Timezone)
	if e != nil {
		return next
	}
	parts := strings.Split(schedule.Start, ":")
	if len(parts) != 2 {
		return next
	}
	h, _ := strconv.Atoi(parts[0])
	minute, _ := strconv.Atoi(parts[1])
	local := at.In(loc)
	for i := 0; i <= 7; i++ {
		day := local.AddDate(0, 0, i)
		ok := false
		for _, d := range schedule.Weekdays {
			if int(day.Weekday()) == d {
				ok = true
			}
		}
		if !ok {
			continue
		}
		start := time.Date(day.Year(), day.Month(), day.Day(), h, minute, 0, 0, loc)
		if start.After(at) && (next == nil || start.Before(*next)) {
			v := start.UTC()
			next = &v
		}
	}
	return next
}
