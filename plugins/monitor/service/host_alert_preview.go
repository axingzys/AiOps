package service

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"regexp"
	"strings"
	"time"

	assetbiz "github.com/ydcloud-dy/opshub/internal/biz/asset"
	"github.com/ydcloud-dy/opshub/plugins/monitor/model"
)

func isHostAlertProcessMetric(metric string) bool {
	switch strings.TrimSpace(metric) {
	case hostAlertMetricProcessMissing, hostAlertMetricProcessCPUUsage, hostAlertMetricProcessMemoryUsage, hostAlertMetricProcessRestarted:
		return true
	default:
		return false
	}
}

func (s *HostAlertService) processPreviewTimeout() time.Duration {
	return max(3*time.Minute, 3*s.agentReportInterval+30*time.Second)
}

func processPreviewWatch(hostID uint, rule *model.HostAlertRule) (*model.HostAlertWatchConfig, error) {
	watch := normalizedHostAlertWatchConfig(rule)
	if watch == nil || watch.Type != "process" {
		return nil, fmt.Errorf("请填写进程监控配置")
	}
	watch.NameRegex = strings.TrimSpace(watch.NameRegex)
	watch.CmdlineRegex = strings.TrimSpace(watch.CmdlineRegex)
	if watch.NameRegex == "" && watch.CmdlineRegex == "" {
		return nil, fmt.Errorf("请填写进程名或命令行匹配条件")
	}
	for _, pattern := range []string{watch.NameRegex, watch.CmdlineRegex} {
		if _, err := regexp.Compile(pattern); err != nil {
			return nil, fmt.Errorf("进程匹配正则无效: %w", err)
		}
	}
	// The identity includes the host and both patterns, so editing an existing
	// rule cannot accidentally reuse a result collected for its previous config.
	parts := []any{hostID, watch.NameRegex, watch.CmdlineRegex}
	if rule.Metric == hostAlertMetricProcessRestarted {
		parts = append(parts, "restarted", watch.MinCount)
	} else {
		watch.MinCount = 1
	}
	identity, _ := json.Marshal(parts)
	sum := sha256.Sum256(identity)
	watch.WatchID = "preview_process_" + hex.EncodeToString(sum[:16])
	return watch, nil
}

func (s *HostAlertService) listProcessPreviewWatches(ctx context.Context, hostID uint, now time.Time) ([]assetbiz.AgentWatchConfig, error) {
	var requests []model.HostAlertPreviewWatch
	if err := s.db.WithContext(ctx).Where("host_id = ? AND expires_at > ? AND collect_via_report = ?", hostID, now, true).Order("watch_id").Find(&requests).Error; err != nil {
		return nil, err
	}
	watches := make([]assetbiz.AgentWatchConfig, 0, len(requests))
	for _, request := range requests {
		var watch assetbiz.AgentWatchConfig
		if err := json.Unmarshal([]byte(request.WatchConfigJSON), &watch); err != nil {
			return nil, err
		}
		watches = append(watches, watch)
	}
	return watches, nil
}
