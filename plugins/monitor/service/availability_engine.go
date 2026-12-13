package service

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"time"

	assetdata "github.com/ydcloud-dy/opshub/internal/data/asset"
	"github.com/ydcloud-dy/opshub/plugins/monitor/model"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

// Each replica claims work in the database. Probes and notification I/O never
// hold a row lock; result commits compare both lease and configuration revision.
func (s *AvailabilityService) Run(ctx context.Context) {
	go s.rollups(ctx)
	probes := make(chan struct{}, 12)
	notifications := make(chan struct{}, 4)
	ticker := time.NewTicker(time.Second)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			now := availabilityNow()
			var monitors []model.AvailabilityMonitor
			if s.db.WithContext(ctx).Where("enabled = ? AND (next_check IS NULL OR next_check <= ?) AND (lease_until IS NULL OR lease_until < ?)", true, now, now).Order("next_check,id").Limit(24).Find(&monitors).Error == nil {
				for _, m := range monitors {
					select {
					case probes <- struct{}{}:
						go func(m model.AvailabilityMonitor) {
							defer func() { <-probes }()
							_ = s.runMonitor(ctx, m.ID, m.Revision)
						}(m)
					default:
					}
				}
			}
			var tasks []model.AvailabilityNotification
			if s.db.WithContext(ctx).Where("((status = ? AND next_attempt <= ?) OR (status = ? AND lease_until < ?))", "pending", now, "sending", now).Order("next_attempt,id").Limit(8).Find(&tasks).Error == nil {
				for _, task := range tasks {
					select {
					case notifications <- struct{}{}:
						go func(t model.AvailabilityNotification) { defer func() { <-notifications }(); s.deliver(ctx, t.ID) }(task)
					default:
					}
				}
			}
		}
	}
}
func (s *AvailabilityService) runMonitor(ctx context.Context, id, revision uint) (runErr error) {
	now, token := availabilityNow(), availabilityToken()
	var m model.AvailabilityMonitor
	if err := s.db.WithContext(ctx).First(&m, id).Error; err != nil {
		return err
	}
	if m.Revision != revision || !m.Enabled {
		return nil
	}
	until := now.Add(time.Duration(m.Timeout+15) * time.Second)
	claim := s.db.WithContext(ctx).Model(&model.AvailabilityMonitor{}).Where("id = ? AND revision = ? AND enabled = ? AND (lease_until IS NULL OR lease_until < ?)", id, revision, true, now).Updates(map[string]any{"lease_token": token, "lease_until": until})
	if claim.Error != nil {
		return claim.Error
	}
	if claim.RowsAffected != 1 {
		return ErrAvailabilityBusy
	}
	defer func() {
		if runErr != nil {
			// A rolled-back sample must release its lease and retry soon rather
			// than waiting for the original request timeout plus lease grace.
			_ = s.db.Model(&model.AvailabilityMonitor{}).Where("id = ? AND lease_token = ?", id, token).Updates(map[string]any{"lease_token": "", "lease_until": nil, "next_check": availabilityNow().Add(5 * time.Second)}).Error
		}
	}()
	if availabilityInMaintenance(&m, now) {
		return s.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
			var current model.AvailabilityMonitor
			if err := tx.Clauses(clause.Locking{Strength: "UPDATE"}).Where("id = ? AND lease_token = ? AND revision = ?", id, token, revision).First(&current).Error; err != nil {
				return err
			}
			if current.Status != "maintenance" {
				if err := availabilityCloseIncidents(tx, id, now, "进入维护窗口"); err != nil {
					return err
				}
				if err := availabilityClipCheck(tx, id, now); err != nil {
					return err
				}
				if err := tx.Create(&model.AvailabilityEvent{MonitorID: id, HostID: current.HostID, Enabled: current.Enabled, Action: "maintenance", Revision: revision, Summary: "进入维护窗口", OccurredAt: now}).Error; err != nil {
					return err
				}
			}
			next := now.Add(time.Duration(m.Interval) * time.Second)
			if end := availabilityMaintenanceEnd(&m, now); end != nil && end.Before(next) {
				next = *end
			}
			return tx.Model(&current).Updates(map[string]any{"status": "maintenance", "next_check": next, "failure_count": 0, "recovery_count": 0, "first_failure_at": nil, "lease_token": "", "lease_until": nil}).Error
		})
	}
	result := s.probe(ctx, &m)
	if ctx.Err() != nil {
		_ = s.db.Model(&model.AvailabilityMonitor{}).Where("id = ? AND lease_token = ?", id, token).Updates(map[string]any{"lease_token": "", "lease_until": nil}).Error
		return ctx.Err()
	}
	now = availabilityNow()
	return s.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		var current model.AvailabilityMonitor
		if err := tx.Clauses(clause.Locking{Strength: "UPDATE"}).Where("id = ? AND lease_token = ? AND revision = ? AND enabled = ?", id, token, revision, true).First(&current).Error; err != nil {
			return err
		}
		if availabilityInMaintenance(&current, now) {
			return errors.New("监控已进入维护窗口")
		}
		if current.Type == "push" {
			result = s.pushProbe(&current)
		}
		if current.LastCheck != nil && now.Sub(*current.LastCheck) > availabilityFreshness(&current) {
			current.FailureCount, current.RecoveryCount = 0, 0
			current.FirstFailureAt = nil
		}
		check := model.AvailabilityCheck{Observed: result.observed, ProbeNodeID: current.ProbeNodeID, Location: result.location, Value: result.value, MonitorID: id, HostID: current.HostID, Revision: revision, RunKey: token, Status: result.status, ResponseTime: result.latency, StatusCode: result.code, Message: result.message, SSLExpiry: result.expiry, CheckedAt: now, ValidUntil: now.Add(availabilityFreshness(&current))}
		if start := availabilityNextMaintenanceStart(&current, now); start != nil && start.Before(check.ValidUntil) {
			check.ValidUntil = *start
		}
		if err := availabilityClipCheck(tx, id, now); err != nil {
			return err
		}
		if err := tx.Create(&check).Error; err != nil {
			return err
		}
		var incident model.AvailabilityIncident
		err := tx.Where("monitor_id = ? AND status = ?", id, "firing").Order("id DESC").Limit(1).Find(&incident).Error
		if err != nil && !errors.Is(err, gorm.ErrRecordNotFound) {
			return err
		}
		kind := ""
		switch result.status {
		case "unknown":
			current.Status = "unknown"
			current.FailureCount, current.RecoveryCount = 0, 0
			current.FirstFailureAt = nil
		case "abnormal":
			current.FailureCount++
			current.RecoveryCount = 0
			if current.FirstFailureAt == nil {
				current.FirstFailureAt = &now
			}
			current.Status = "pending"
			if incident.ID != 0 || current.FailureCount >= current.FailureThreshold {
				current.Status = "abnormal"
				if incident.ID == 0 {
					incident = model.AvailabilityIncident{MonitorID: id, HostID: current.HostID, Target: availabilitySafeTarget(current.Target), MonitorName: current.Name, Status: "firing", Reason: result.message, StartedAt: *current.FirstFailureAt, ConfirmedAt: now}
					if err := tx.Create(&incident).Error; err != nil {
						return err
					}
					kind = "availability_down"
				} else if current.RepeatInterval > 0 && (current.LastNotifiedAt == nil || now.Sub(*current.LastNotifiedAt) >= time.Duration(current.RepeatInterval)*time.Second) {
					kind = "availability_repeat"
				}
			}
		case "normal":
			current.FailureCount = 0
			current.FirstFailureAt = nil
			if incident.ID == 0 {
				current.Status = "normal"
				current.RecoveryCount = 0
			} else {
				current.RecoveryCount++
				current.Status = "abnormal"
				if current.RecoveryCount >= current.RecoveryThreshold {
					incident.Status = "resolved"
					incident.RecoveredAt = &now
					incident.EndedAt = &now
					if err := tx.Save(&incident).Error; err != nil {
						return err
					}
					current.Status = "normal"
					current.RecoveryCount = 0
					kind = "availability_recovered"
				}
			}
		}
		if err := tx.Model(&check).Update("engine_status", current.Status).Error; err != nil {
			return err
		}
		current.Value = result.value
		current.Observed = result.observed
		current.ResponseTime, current.StatusCode, current.Message, current.SSLExpiry = result.latency, result.code, result.message, result.expiry
		current.LastCheck = &now
		next := now.Add(time.Duration(current.Interval) * time.Second)
		if result.status == "abnormal" && current.Options.RetryInterval > 0 {
			next = now.Add(time.Duration(current.Options.RetryInterval) * time.Second)
		}
		if start := availabilityNextMaintenanceStart(&current, now); start != nil && start.Before(next) {
			next = *start
		}
		current.NextCheck = &next
		current.LeaseToken = ""
		current.LeaseUntil = nil
		blocked, err := s.suppressed(ctx, tx, &current, now)
		if err != nil {
			return err
		}
		if len(blocked) > 0 {
			if kind != "" && incident.ID != 0 {
				current.NotificationSuppressed = true
			}
			kind = ""
		} else if current.NotificationSuppressed {
			if incident.ID != 0 && incident.Status == "firing" {
				kind = "availability_down"
			} else {
				kind = ""
			}
			current.NotificationSuppressed = false
		}
		if kind != "" && current.Notify && (kind != "availability_recovered" || current.NotifyRecovery) {
			if err := s.enqueue(ctx, tx, &current, &incident, kind, now); err != nil {
				return err
			}
			current.LastNotifiedAt = &now
		}
		if len(blocked) == 0 && current.Notify && current.SSLWarningDays > 0 && result.expiry != nil && result.expiry.Sub(now) <= time.Duration(current.SSLWarningDays)*24*time.Hour && (current.LastCertificateNotice == nil || now.Sub(*current.LastCertificateNotice) >= 24*time.Hour) {
			if err := s.enqueue(ctx, tx, &current, nil, "availability_certificate", now); err != nil {
				return err
			}
			current.LastCertificateNotice = &now
		}
		if err := tx.Save(&current).Error; err != nil {
			return err
		}
		return availabilitySyncToLegacy(tx, &current)
	})
}
func (s *AvailabilityService) enqueue(ctx context.Context, tx *gorm.DB, m *model.AvailabilityMonitor, incident *model.AvailabilityIncident, kind string, at time.Time) error {
	blocked, err := s.suppressed(ctx, tx, m, at)
	if err != nil {
		return err
	}
	if len(blocked) > 0 {
		return nil
	}
	incidentID := uint(0)
	if incident != nil {
		incidentID = incident.ID
	}
	message := AlertMessage{AlertType: kind, ResourceType: "availability", ResourceID: m.ID, ResourceName: m.Name, ResourceTarget: availabilitySafeTarget(m.Target), Metric: "availability", Severity: "warning", Status: m.Status, Message: m.Message, Timestamp: at.In(time.Local).Format("2006-01-02 15:04:05"), SubjectText: "可用性监控 · " + m.Name}
	if incident != nil {
		message.Message = fmt.Sprintf("%s\n目标：%s\n发现时间：%s", m.Message, message.ResourceTarget, incident.StartedAt.In(time.Local).Format("2006-01-02 15:04:05"))
		if incident.RecoveredAt != nil {
			message.Message += fmt.Sprintf("\n恢复时间：%s\n持续时间：%s", incident.RecoveredAt.In(time.Local).Format("2006-01-02 15:04:05"), incident.RecoveredAt.Sub(incident.StartedAt).Round(time.Second))
		}
	}
	if kind == "availability_certificate" {
		message.Message = "证书即将到期：" + m.SSLExpiry.In(time.Local).Format("2006-01-02 15:04:05")
		message.Metric = "ssl"
	}
	raw, err := json.Marshal(message)
	if err != nil {
		return err
	}
	// Resolve each selected channel independently: a broken or disabled channel
	// must not stop the incident transaction or other channel deliveries.
	for _, channelID := range m.ChannelIDs {
		key := fmt.Sprintf("%d:%d:%s:%d:%d", m.ID, incidentID, kind, at.UnixMilli(), channelID)
		task := model.AvailabilityNotification{MonitorID: m.ID, IncidentID: incidentID, ChannelID: channelID, EventKey: key, Kind: kind, MessageJSON: string(raw), Status: "pending", NextAttempt: at, CreatedAt: at}
		if err := tx.Create(&task).Error; err != nil {
			return err
		}
		snapshots, e := NewAlertDispatcher(tx).Snapshot(channelID)
		if e != nil || len(snapshots) != 1 {
			task.Status = "failed"
			task.LastError = "告警通道不可用"
		} else {
			encrypted, e := assetdata.EncryptResourceSecret(ctx, tx, "availability_notification", task.ID, snapshots[0].Payload)
			if e != nil {
				task.Status = "failed"
				task.LastError = "无法加密通知配置"
			} else {
				task.SnapshotCiphertext = encrypted
			}
		}
		if err := tx.Save(&task).Error; err != nil {
			return err
		}
	}
	return nil
}
func (s *AvailabilityService) deliver(ctx context.Context, id uint) {
	now, token := availabilityNow(), availabilityToken()
	until := now.Add(2 * time.Minute)
	claim := s.db.WithContext(ctx).Model(&model.AvailabilityNotification{}).Where("id = ? AND ((status = ? AND next_attempt <= ?) OR (status = ? AND lease_until < ?))", id, "pending", now, "sending", now).Updates(map[string]any{"status": "sending", "lease_token": token, "lease_until": until})
	if claim.Error != nil || claim.RowsAffected != 1 {
		return
	}
	var t model.AvailabilityNotification
	if s.db.WithContext(ctx).First(&t, id).Error != nil {
		return
	}
	var m model.AvailabilityMonitor
	if s.db.WithContext(ctx).First(&m, t.MonitorID).Error != nil || !m.Enabled || !m.Notify || availabilityInMaintenance(&m, now) {
		s.db.Model(&t).Where("lease_token = ?", token).Update("status", "cancelled")
		return
	}
	if blocked, err := s.suppressed(ctx, s.db, &m, now); err != nil || len(blocked) > 0 {
		s.db.Model(&t).Where("lease_token = ?", token).Updates(map[string]any{"status": "cancelled", "last_error": "上游故障或维护抑制通知"})
		if t.Kind == "availability_down" || t.Kind == "availability_repeat" {
			s.db.Model(&m).Update("notification_suppressed", true)
		}
		return
	}
	if t.IncidentID != 0 {
		var incident model.AvailabilityIncident
		if s.db.WithContext(ctx).First(&incident, t.IncidentID).Error != nil || (t.Kind != "availability_recovered" && incident.Status != "firing") || (t.Kind == "availability_recovered" && incident.Status != "resolved") {
			s.db.Model(&t).Where("lease_token = ?", token).Update("status", "cancelled")
			return
		}
	}
	var message AlertMessage
	err := json.Unmarshal([]byte(t.MessageJSON), &message)
	summary := ""
	if err == nil {
		var payload string
		payload, err = assetdata.DecryptResourceSecret(ctx, s.db, "availability_notification", t.ID, t.SnapshotCiphertext)
		if err == nil {
			summary, err = NewAlertDispatcher(s.db).DispatchSnapshot(message, payload, "availability:"+t.EventKey)
		}
	}
	t.Attempts++
	t.LeaseUntil = nil
	t.LeaseToken = ""
	logStatus := "success"
	if err == nil {
		t.Status = "sent"
		t.SentAt = &now
		t.LastError = ""
	} else {
		logStatus = "failed"
		t.LastError = "通知投递失败"
		t.Status = "pending"
		if t.Attempts >= 4 {
			t.Status = "failed"
		}
		t.NextAttempt = now.Add(time.Duration(1<<min(t.Attempts, 6)) * 30 * time.Second)
	}
	_ = s.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		updated := tx.Model(&model.AvailabilityNotification{}).Where("id = ? AND lease_token = ? AND status = ?", id, token, "sending").Updates(map[string]any{"status": t.Status, "attempts": t.Attempts, "lease_until": nil, "lease_token": "", "next_attempt": t.NextAttempt, "last_error": t.LastError, "sent_at": t.SentAt})
		if updated.Error != nil {
			return updated.Error
		}
		if updated.RowsAffected != 1 {
			return nil
		}
		return tx.Create(&model.AlertLog{AlertType: t.Kind, ResourceType: "availability", ResourceID: m.ID, ResourceName: m.Name, ResourceTarget: availabilitySafeTarget(m.Target), Metric: message.Metric, Severity: "warning", Status: logStatus, Message: message.Message, ChannelType: summary, ErrorMsg: t.LastError, SentAt: now}).Error
	})
}
