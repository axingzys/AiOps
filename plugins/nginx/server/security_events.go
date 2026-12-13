package server

import (
	"strings"
	"time"

	"github.com/ydcloud-dy/opshub/plugins/nginx/model"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

func (h *Handler) recordSecurityEvents(tx *gorm.DB, facts []model.NginxFactAccessLog, logsByRawHash map[string]model.NginxAccessLog) error {
	if len(facts) == 0 {
		return nil
	}
	if !h.repo.TableExists("nginx_security_events") {
		if err := tx.AutoMigrate(&model.NginxSecurityEvent{}); err != nil && !strings.Contains(strings.ToLower(err.Error()), "already exists") {
			return err
		}
	}
	if err := hydrateFactIDs(tx, facts); err != nil {
		return err
	}
	events := make([]model.NginxSecurityEvent, 0, len(facts))
	for _, fact := range facts {
		eventType := strings.TrimSpace(fact.SecurityEventType)
		log := logsByRawHash[fact.RawHash]
		if eventType == "" {
			eventType = securityEventTypeForAccessLog(log)
		}
		if eventType == "" {
			continue
		}
		if fact.ID == 0 {
			continue
		}
		events = append(events, model.NginxSecurityEvent{
			SourceID:       fact.SourceID,
			FactID:         fact.ID,
			CollectBatchID: fact.CollectBatchID,
			EventType:      truncateString(eventType, 50),
			Severity:       securityEventSeverity(eventType, fact.Status),
			ClientIP:       truncateString(log.RemoteAddr, 50),
			Method:         truncateString(fact.Method, 20),
			URI:            truncateString(log.URI, 1000),
			Status:         fact.Status,
			UserAgent:      truncateString(log.HTTPUserAgent, 500),
			Reason:         truncateString(securityEventReason(eventType), 500),
			DetectedAt:     fact.Timestamp,
			CreatedAt:      time.Now(),
		})
	}
	if len(events) == 0 {
		return nil
	}
	return tx.Clauses(clause.OnConflict{DoNothing: true}).CreateInBatches(events, 1000).Error
}

func hydrateFactIDs(tx *gorm.DB, facts []model.NginxFactAccessLog) error {
	missing := make(map[uint][]string)
	for _, fact := range facts {
		if fact.ID == 0 && fact.RawHash != "" {
			missing[fact.SourceID] = append(missing[fact.SourceID], fact.RawHash)
		}
	}
	if len(missing) == 0 {
		return nil
	}
	type sourceHash struct {
		sourceID uint
		rawHash  string
	}
	ids := make(map[sourceHash]uint64)
	for sourceID, hashes := range missing {
		for start := 0; start < len(hashes); start += 1000 {
			var rows []struct {
				ID      uint64
				RawHash string
			}
			if err := tx.Model(&model.NginxFactAccessLog{}).
				Select("id, raw_hash").
				Where("source_id = ? AND raw_hash IN ?", sourceID, hashes[start:min(start+1000, len(hashes))]).
				Order("id").Find(&rows).Error; err != nil {
				return err
			}
			for _, row := range rows {
				key := sourceHash{sourceID, row.RawHash}
				if ids[key] == 0 {
					ids[key] = row.ID
				}
			}
		}
	}
	for idx := range facts {
		if facts[idx].ID == 0 {
			facts[idx].ID = ids[sourceHash{facts[idx].SourceID, facts[idx].RawHash}]
		}
	}
	return nil
}

func securityEventSeverity(eventType string, status int) string {
	switch {
	case status >= 500:
		return "critical"
	case eventType == "path_traversal" || eventType == "sensitive_path_probe" || eventType == "scanner_user_agent":
		return "high"
	case status == 429 || status == 444:
		return "medium"
	default:
		return "warning"
	}
}

func securityEventReason(eventType string) string {
	switch eventType {
	case "empty_request":
		return "请求行为空，通常来自畸形请求或扫描流量"
	case "bad_request":
		return "Nginx 返回 400，可能是畸形请求或协议探测"
	case "connect_tunnel_probe":
		return "CONNECT 隧道探测请求"
	case "absolute_uri_proxy_scan":
		return "绝对 URI 代理扫描请求"
	case "sensitive_path_probe":
		return "敏感路径探测"
	case "path_traversal":
		return "路径穿越特征"
	case "scanner_user_agent":
		return "已知扫描器 User-Agent"
	case "not_found_probe":
		return "404 探测请求"
	case "rate_limited":
		return "限流或拦截请求"
	case "nginx_closed_connection":
		return "Nginx 主动关闭连接"
	case "client_closed_request":
		return "客户端提前关闭连接"
	case "server_error":
		return "服务端错误请求"
	default:
		return "安全相关访问事件"
	}
}
