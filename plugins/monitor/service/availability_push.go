package service

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"math"
	"time"

	"github.com/ydcloud-dy/opshub/plugins/monitor/model"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

func (s *AvailabilityService) RotatePushToken(ctx context.Context, actor AvailabilityActor, id uint) (string, error) {
	token := availabilityToken()
	sum := sha256.Sum256([]byte(token))
	hash := hex.EncodeToString(sum[:])
	err := s.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		var m model.AvailabilityMonitor
		if e := availabilityOwned(tx, actor).Clauses(clause.Locking{Strength: "UPDATE"}).First(&m, id).Error; e != nil {
			return e
		}
		if m.Type != "push" {
			return errors.New("仅主动心跳支持上报令牌")
		}
		return tx.Model(&m).Updates(map[string]any{"push_token_hash": hash, "push_token_at": availabilityNow(), "push_last_at": nil, "push_state": "", "push_latency": nil}).Error
	})
	return token, err
}
func (s *AvailabilityService) IngestPush(ctx context.Context, token, status string, latency *float64) error {
	if len(token) != 48 || (status != "up" && status != "down") || latency != nil && (math.IsNaN(*latency) || math.IsInf(*latency, 0) || *latency < 0 || *latency > 86400000) {
		return errors.New("心跳参数无效")
	}
	sum := sha256.Sum256([]byte(token))
	hash := hex.EncodeToString(sum[:])
	now := availabilityNow()
	return s.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		var m model.AvailabilityMonitor
		if e := tx.Clauses(clause.Locking{Strength: "UPDATE"}).Where("push_token_hash = ? AND type = ? AND enabled = ?", hash, "push", true).First(&m).Error; e != nil {
			return errors.New("心跳令牌无效或监控已暂停")
		}
		if m.PushLastAt != nil && now.Sub(*m.PushLastAt) < time.Second {
			return errors.New("上报过于频繁，请至少间隔 1 秒")
		}
		state := "normal"
		if status == "down" {
			state = "abnormal"
		}
		values := map[string]any{"push_last_at": now, "push_state": state, "push_latency": latency}
		if m.PushLastAt == nil || m.PushState != state || m.Status == "unknown" {
			values["next_check"] = now
		}
		return tx.Model(&m).Updates(values).Error
	})
}
func (s *AvailabilityService) pushProbe(m *model.AvailabilityMonitor) availabilityProbeResult {
	r := availabilityProbeResult{location: "主动上报"}
	if m.PushTokenHash == nil {
		r.status = "unknown"
		r.message = "尚未生成上报令牌"
		return r
	}
	at := availabilityNow()
	since := m.EnabledAt
	if m.PushTokenAt != nil && (since == nil || m.PushTokenAt.After(*since)) {
		since = m.PushTokenAt
	}
	if m.PushLastAt != nil {
		since = m.PushLastAt
	}
	if since == nil || m.PushLastAt == nil && at.Sub(*since) < time.Duration(m.Interval)*time.Second {
		r.status = "unknown"
		r.message = "等待首次心跳"
		return r
	}
	if at.Sub(*since) > availabilityFreshness(m) {
		r.status = "abnormal"
		r.message = "未在约定周期内收到心跳"
		return r
	}
	r.status = m.PushState
	r.latency = m.PushLatency
	r.message = "已收到心跳"
	if r.status == "abnormal" {
		r.message = "上报方报告异常"
	}
	if r.status == "" {
		r.status = "unknown"
	}
	return r
}
