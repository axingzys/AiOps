package service

import (
	"context"
	"encoding/json"
	"errors"
	"time"

	"github.com/google/uuid"
	assetbiz "github.com/ydcloud-dy/opshub/internal/biz/asset"
	"github.com/ydcloud-dy/opshub/pkg/agentprocess"
	"github.com/ydcloud-dy/opshub/plugins/monitor/model"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

const processPreviewCacheTTL = 30 * time.Second

type processPreviewData struct {
	Sample          *assetbiz.AgentWatchResult
	CollectedAt     time.Time
	Source, Summary string
	Waiting         bool
}

func mustEncodeProcessPreviewResult(result assetbiz.AgentWatchResult) string {
	encoded, _ := json.Marshal([]assetbiz.AgentWatchResult{result})
	return string(encoded)
}

func processPreviewValue(result agentprocess.Result, watchID, source string) processPreviewData {
	sample := &assetbiz.AgentWatchResult{WatchID: watchID, Type: "process", Count: result.Count}
	if result.CPUPercent != nil {
		sample.CPUPercent = *result.CPUPercent
	}
	if result.MemoryPercent != nil {
		sample.MemoryPercent = *result.MemoryPercent
	}
	return processPreviewData{Sample: sample, CollectedAt: result.CollectedAt, Source: source}
}

func (s *HostAlertService) ensureProcessPreview(ctx context.Context, hostID uint, watch *model.HostAlertWatchConfig, now time.Time) (*model.HostAlertPreviewWatch, error) {
	if err := s.db.WithContext(ctx).Where("expires_at <= ?", now).Delete(&model.HostAlertPreviewWatch{}).Error; err != nil {
		return nil, err
	}
	request := model.HostAlertPreviewWatch{WatchID: watch.WatchID, HostID: hostID, WatchConfigJSON: encodeHostAlertRuleWatchConfig(watch), CreatedAt: now, ExpiresAt: now.Add(max(10*time.Minute, 2*s.processPreviewTimeout()))}
	if err := s.db.WithContext(ctx).Clauses(clause.OnConflict{Columns: []clause.Column{{Name: "watch_id"}}, DoUpdates: clause.AssignmentColumns([]string{"expires_at"})}).Create(&request).Error; err != nil {
		return nil, err
	}
	if err := s.db.WithContext(ctx).Where("watch_id = ?", watch.WatchID).First(&request).Error; err != nil {
		return nil, err
	}
	return &request, nil
}

func (s *HostAlertService) processPreview(ctx, instantCtx context.Context, host *assetbiz.Host, rule *model.HostAlertRule, force bool, now time.Time) (processPreviewData, error) {
	watch, err := processPreviewWatch(host.ID, rule)
	if err != nil {
		return processPreviewData{}, err
	}
	request := agentprocess.Request{NameRegex: watch.NameRegex, CmdlineRegex: watch.CmdlineRegex, IncludeCPU: rule.Metric == hostAlertMetricProcessCPUUsage, IncludeMemory: rule.Metric == hostAlertMetricProcessMemoryUsage}
	if _, _, err := request.Compile(); err != nil {
		return processPreviewData{}, err
	}
	stored, err := s.ensureProcessPreview(ctx, host.ID, watch, now)
	if err != nil {
		return processPreviewData{}, err
	}
	var inventory assetbiz.AssetHostInventory
	err = s.db.WithContext(ctx).Where("host_id = ?", host.ID).First(&inventory).Error
	if err != nil && !errors.Is(err, gorm.ErrRecordNotFound) {
		return processPreviewData{}, err
	}
	if !force {
		if stored.ResultJSON != nil && rule.Metric != hostAlertMetricProcessRestarted {
			var cached agentprocess.Result
			if json.Unmarshal([]byte(*stored.ResultJSON), &cached) == nil && cached.ValidFor(request, now, processPreviewCacheTTL) {
				return processPreviewValue(cached, watch.WatchID, "cache"), nil
			}
		}
		if reused, ok, err := s.reuseProcessWatch(ctx, host.ID, rule, watch, stored, &inventory, now); err != nil {
			return processPreviewData{}, err
		} else if ok {
			return reused, nil
		}
	}
	if rule.Metric != hostAlertMetricProcessRestarted && s.processPreviewCollector != nil {
		if stored.CollectionError == "" || stored.LastAttemptAt == nil || force || now.Sub(*stored.LastAttemptAt) >= 15*time.Second {
			if instantCtx.Err() != nil {
				return processPreviewData{Waiting: true, Summary: "正在排队检查，将自动更新。"}, nil
			}
			owner := uuid.NewString()
			claim := s.db.WithContext(ctx).Model(&model.HostAlertPreviewWatch{}).Where("watch_id = ? AND (collecting_until IS NULL OR collecting_until <= ?)", watch.WatchID, now).Updates(map[string]any{"collecting_until": now.Add(10 * time.Second), "collection_owner": owner, "last_attempt_at": now})
			if claim.Error != nil {
				return processPreviewData{}, claim.Error
			}
			if claim.RowsAffected == 0 {
				return processPreviewData{Waiting: true, Summary: "正在采集全量进程数据，将自动更新。"}, nil
			}
			result, collectErr := s.processPreviewCollector(instantCtx, host, request)
			updates := map[string]any{"collecting_until": nil, "collection_owner": ""}
			if collectErr == nil && result.ValidFor(request, time.Now(), processPreviewCacheTTL) {
				encoded, _ := json.Marshal(result)
				updates["result_json"], updates["collected_at"], updates["collection_error"], updates["collect_via_report"] = string(encoded), result.CollectedAt, "", false
				write := s.db.WithContext(ctx).Model(&model.HostAlertPreviewWatch{}).Where("watch_id = ? AND collection_owner = ?", watch.WatchID, owner).Updates(updates)
				if write.Error != nil {
					return processPreviewData{}, write.Error
				}
				if write.RowsAffected == 0 {
					return processPreviewData{Waiting: true, Summary: "正在更新采集结果，将自动刷新。"}, nil
				}
				return processPreviewValue(result, watch.WatchID, "live"), nil
			}
			switch {
			case collectErr == nil || errors.Is(collectErr, assetbiz.ErrAgentProcessPreviewIncomplete):
				stored.CollectionError = "incomplete"
			case errors.Is(collectErr, assetbiz.ErrAgentProcessPreviewUnsupported):
				stored.CollectionError = "unsupported"
			default:
				stored.CollectionError = "unavailable"
			}
			updates["collection_error"] = stored.CollectionError
			if err := s.db.WithContext(ctx).Model(&model.HostAlertPreviewWatch{}).Where("watch_id = ? AND collection_owner = ?", watch.WatchID, owner).Updates(updates).Error; err != nil {
				return processPreviewData{}, err
			}
		} else if stored.CollectingUntil != nil && stored.CollectingUntil.After(now) {
			return processPreviewData{Waiting: true, Summary: "正在采集全量进程数据，将自动更新。"}, nil
		}
	}
	if stored.CollectionError == "incomplete" {
		return processPreviewData{Summary: "进程采集不完整，请检查 Agent 采集权限后重新测试。"}, nil
	}
	if err := s.db.WithContext(ctx).Model(&model.HostAlertPreviewWatch{}).Where("watch_id = ?", watch.WatchID).Update("collect_via_report", true).Error; err != nil {
		return processPreviewData{}, err
	}
	if inventory.CollectedAt != nil && !inventory.CollectedAt.Before(stored.CreatedAt) && !inventory.CollectedAt.After(now.Add(5*time.Second)) && now.Sub(*inventory.CollectedAt) <= processPreviewCacheTTL {
		if result, ok := selectHostAlertWatchResult(inventory.WatchResultsJSON, watch.WatchID); ok && result.Type == "process" && result.Message == "" && result.Count >= 0 {
			return processPreviewData{Sample: &result, CollectedAt: *inventory.CollectedAt, Source: "watch"}, nil
		}
	}
	summary := "等待 Agent 采集全量进程数据，将自动更新；无需保存规则。"
	if stored.CollectionError == "unsupported" {
		summary = "当前 Agent 需升级才能即时检查，已转为定时采集，预计等待 1～2 分钟。"
	}
	if stored.CollectionError == "unavailable" {
		summary = "即时检查暂不可用，已转为定时采集，预计等待 1～2 分钟。"
	}
	if rule.Metric == hostAlertMetricProcessRestarted {
		summary = "进程重启检查需要连续采集，正在等待 Agent 上报。"
	}
	return processPreviewData{Waiting: true, Summary: summary}, nil
}

func (s *HostAlertService) reuseProcessWatch(ctx context.Context, hostID uint, rule *model.HostAlertRule, watch *model.HostAlertWatchConfig, stored *model.HostAlertPreviewWatch, inventory *assetbiz.AssetHostInventory, now time.Time) (processPreviewData, bool, error) {
	if inventory.CollectedAt == nil || now.Sub(*inventory.CollectedAt) > processPreviewCacheTTL || inventory.CollectedAt.After(now.Add(5*time.Second)) {
		return processPreviewData{}, false, nil
	}
	accept := func(id string) (processPreviewData, bool) {
		result, ok := selectHostAlertWatchResult(inventory.WatchResultsJSON, id)
		if !ok || result.Type != "process" || result.Message != "" || result.Count < 0 {
			return processPreviewData{}, false
		}
		return processPreviewData{Sample: &result, CollectedAt: *inventory.CollectedAt, Source: "watch"}, true
	}
	if !inventory.CollectedAt.Before(stored.CreatedAt) {
		if value, ok := accept(watch.WatchID); ok {
			return value, true, nil
		}
	}
	var rules []model.HostAlertRule
	if err := s.db.WithContext(ctx).Where("enabled = ?", true).Find(&rules).Error; err != nil {
		return processPreviewData{}, false, err
	}
	for i := range rules {
		candidate := &rules[i]
		decodeHostAlertRuleRuntimeFields(candidate)
		if !isHostAlertProcessMetric(candidate.Metric) || !hostAlertRuleAppliesToHost(candidate, hostID) {
			continue
		}
		config := normalizedHostAlertWatchConfig(candidate)
		if config == nil || agentprocess.PatternKey(config.NameRegex, config.CmdlineRegex) != agentprocess.PatternKey(watch.NameRegex, watch.CmdlineRegex) {
			continue
		}
		if rule.Metric == hostAlertMetricProcessRestarted && config.MinCount != watch.MinCount {
			continue
		}
		value, ok := accept(config.WatchID)
		// New Agents identify the actual matching config used for collection.
		// An edited saved rule must never reuse a result for its old regex.
		if ok && value.Sample.ProcessConfigHash == agentprocess.PatternKey(watch.NameRegex, watch.CmdlineRegex) {
			return value, true, nil
		}
	}
	return processPreviewData{}, false, nil
}
