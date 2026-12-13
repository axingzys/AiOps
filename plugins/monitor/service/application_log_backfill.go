package service

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"path"
	"regexp"
	"slices"
	"sort"
	"strconv"
	"time"

	assetbiz "github.com/ydcloud-dy/opshub/internal/biz/asset"
	"github.com/ydcloud-dy/opshub/pkg/agentlogs"
	"github.com/ydcloud-dy/opshub/plugins/monitor/model"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

const backfillMinPatch = 24

var backfillActive = []string{"queued", "running", "paused"}
var backfillSnapshot = regexp.MustCompile(`^[a-f0-9]{64}$`)
var ErrApplicationLogBackfillStorage = errors.New("历史日志存储暂时不可用")

type ApplicationLogBackfillRequest struct {
	File    string    `json:"file"`
	StartAt time.Time `json:"startAt"`
	EndAt   time.Time `json:"endAt"`
}

func ApplicationLogBackfillCapable(version string) bool {
	return applicationLogAgentAtLeast(version, backfillMinPatch)
}

func BackfillMinimumTime(now time.Time) time.Time {
	return now.Add(-14*24*time.Hour + time.Minute)
}

func (s *ApplicationLogService) Backfills(ctx context.Context, sourceID uint) ([]model.ApplicationLogBackfill, error) {
	rows := []model.ApplicationLogBackfill{}
	err := s.db.WithContext(ctx).Where("source_id = ?", sourceID).Order("id DESC").Limit(30).Find(&rows).Error
	return rows, err
}

func (s *ApplicationLogService) StartBackfill(ctx context.Context, src model.ApplicationLogSource, req ApplicationLogBackfillRequest) (model.ApplicationLogBackfill, error) {
	job := model.ApplicationLogBackfill{}
	now := applicationLogNow()
	req.StartAt = req.StartAt.UTC().Truncate(time.Millisecond)
	req.EndAt = req.EndAt.UTC().Truncate(time.Millisecond)
	if !req.StartAt.Before(req.EndAt) || req.StartAt.Before(BackfillMinimumTime(now)) || req.EndAt.After(now) || req.EndAt.After(src.CreatedAt) {
		return job, errors.New("请选择最近 14 天内、日志源创建前的有效时间范围")
	}
	err := s.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		var host assetbiz.Host
		if err := tx.Clauses(clause.Locking{Strength: "UPDATE"}).Select("id", "agent_version").First(&host, src.HostID).Error; err != nil {
			return err
		}
		if !ApplicationLogBackfillCapable(host.AgentVersion) {
			return errors.New("历史补采需要 Agent 0.2.24 或更高版本")
		}
		if err := tx.Clauses(clause.Locking{Strength: "UPDATE"}).Where("deleted_at IS NULL").First(&src, src.ID).Error; err != nil {
			return err
		}
		if !src.Enabled || src.CollectorMode != "agent" || !appLogFile.MatchString(req.File) || !slices.Contains(src.Files, req.File) {
			return errors.New("请选择已启用日志源中的采集文件")
		}
		var count int64
		if err := tx.Model(&job).Where("host_id = ? AND status IN ?", src.HostID, backfillActive).Count(&count).Error; err != nil {
			return err
		}
		if count > 0 {
			return errors.New("此主机已有历史补采任务，请等待完成或取消原任务")
		}
		// A completed range already exists in the history tenant. Keep jobs over
		// the same file and time disjoint, including partially imported jobs.
		if err := tx.Model(&job).
			Where("source_id = ? AND file = ? AND imported > 0 AND start_at < ? AND end_at > ?", src.ID, req.File, req.EndAt, req.StartAt).
			Count(&count).Error; err != nil {
			return err
		}
		if count > 0 {
			return errors.New("所选文件在此时间范围已有补采记录，请选择未补采的时间范围")
		}
		job = model.ApplicationLogBackfill{
			HostID: src.HostID, SourceID: src.ID, SourceRevision: ApplicationLogAgentSource(src).Revision,
			ControlRevision: src.ControlRevision, File: req.File, StartAt: req.StartAt, EndAt: req.EndAt, Status: "queued",
		}
		return tx.Create(&job).Error
	})
	return job, err
}

func (s *ApplicationLogService) SetBackfillState(ctx context.Context, sourceID, id uint, action string) (model.ApplicationLogBackfill, error) {
	var job model.ApplicationLogBackfill
	err := s.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		if err := tx.Clauses(clause.Locking{Strength: "UPDATE"}).Where("source_id = ?", sourceID).First(&job, id).Error; err != nil {
			return err
		}
		if !slices.Contains(backfillActive, job.Status) {
			return errors.New("补采任务已结束")
		}
		switch action {
		case "pause":
			job.Status = "paused"
		case "resume":
			if job.Status != "paused" {
				return errors.New("请选择已暂停的补采任务")
			}
			job.Status = "queued"
		case "cancel":
			job.Status = "cancelled"
		default:
			return errors.New("补采操作无效")
		}
		return tx.Model(&job).Update("status", job.Status).Error
	})
	return job, err
}

func (s *ApplicationLogService) backfillReady(ctx context.Context, src model.ApplicationLogSource, now time.Time) (bool, error) {
	if !ApplicationLogHealthy(src, now) || src.PendingBatches > 0 || src.UnreadBytes > 0 {
		return false, nil
	}
	var host assetbiz.Host
	if err := s.db.WithContext(ctx).Select("id", "agent_version", "agent_last_report_at", "agent_last_heartbeat_at").First(&host, src.HostID).Error; err != nil {
		return false, err
	}
	fresh := func(t *time.Time) bool {
		return t != nil && !t.After(now.Add(10*time.Second)) && now.Sub(*t) <= 2*time.Minute
	}
	return ApplicationLogBackfillCapable(host.AgentVersion) && fresh(host.AgentLastReportAt) && fresh(host.AgentLastHeartbeatAt), nil
}

func (s *ApplicationLogService) AgentBackfill(ctx context.Context, hostID uint) (*agentlogs.BackfillTask, error) {
	var job model.ApplicationLogBackfill
	if err := s.db.WithContext(ctx).Where("host_id = ? AND status IN ?", hostID, []string{"queued", "running"}).Order("id").First(&job).Error; err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return nil, nil
		}
		return nil, err
	}
	src, err := s.GetSource(ctx, job.SourceID)
	now := applicationLogNow()
	if err != nil && !errors.Is(err, gorm.ErrRecordNotFound) {
		return nil, err
	}
	source := ApplicationLogAgentSource(src)
	if src.HostID != hostID || source.Revision != job.SourceRevision || src.ControlRevision != job.ControlRevision || !job.EndAt.After(BackfillMinimumTime(now)) {
		err := s.db.WithContext(ctx).Model(&job).Where("status IN ?", []string{"queued", "running"}).
			Updates(map[string]any{"status": "failed", "last_error": "日志源配置已变化，或补采范围已超出留存窗口"}).Error
		return nil, err
	}
	ready, err := s.backfillReady(ctx, src, now)
	if err != nil || !ready {
		return nil, err
	}
	return &agentlogs.BackfillTask{
		ID: job.ID, Source: source, ControlRevision: job.ControlRevision, File: job.File, StartAt: job.StartAt, EndAt: job.EndAt,
		Snapshot: job.Snapshot, SnapshotBytes: job.SnapshotBytes, Offset: job.Offset,
	}, nil
}

func (s *ApplicationLogService) AcceptBackfill(ctx context.Context, src model.ApplicationLogSource, id uint, batch agentlogs.BackfillBatch) error {
	now := applicationLogNow()
	ready, err := s.backfillReady(ctx, src, now)
	if err != nil {
		return err
	}
	if !ready {
		return errors.New("等待 Agent 上报和实时采集恢复正常")
	}
	return s.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		var job model.ApplicationLogBackfill
		if err := tx.Clauses(clause.Locking{Strength: "UPDATE"}).
			Where("host_id = ? AND source_id = ?", src.HostID, src.ID).First(&job, id).Error; err != nil {
			return err
		}
		if job.SourceRevision != ApplicationLogAgentSource(src).Revision || job.ControlRevision != src.ControlRevision {
			return errors.New("历史补采任务的日志源配置已变化")
		}
		if job.Snapshot != "" && batch.Snapshot == job.Snapshot && batch.SnapshotBytes == job.SnapshotBytes && batch.NextOffset <= job.Offset && batch.Error == "" {
			return nil
		}
		if job.Status != "queued" && job.Status != "running" {
			return errors.New("历史补采任务已暂停或结束")
		}
		if batch.Error != "" {
			message := []rune(RedactApplicationLog(batch.Error))
			return tx.Model(&job).Updates(map[string]any{"status": "failed", "last_error": string(message[:min(len(message), 256)])}).Error
		}
		expected := job.Offset
		if job.Snapshot == "" {
			expected = max(0, batch.SnapshotBytes-agentlogs.BackfillReadLimit)
		}
		if !backfillSnapshot.MatchString(batch.Snapshot) || batch.SnapshotBytes < 0 ||
			(job.Snapshot != "" && (job.Snapshot != batch.Snapshot || job.SnapshotBytes != batch.SnapshotBytes)) ||
			batch.Offset != expected || batch.NextOffset < expected || batch.NextOffset > batch.SnapshotBytes ||
			batch.Done != (batch.NextOffset == batch.SnapshotBytes) || (!batch.Done && batch.NextOffset == expected) ||
			batch.Skipped < 0 || len(batch.Entries) > 1024 {
			return errors.New("历史补采文件快照或读取位置不一致")
		}
		body, accepted, err := backfillLokiBody(src, job, batch.Entries, now)
		if err != nil {
			return err
		}
		if accepted > 0 {
			if err := s.Loki.Historical().Push(ctx, src.ID, bytes.NewReader(body), "application/json"); err != nil {
				return ErrApplicationLogBackfillStorage
			}
		}
		status := "running"
		if batch.Done {
			status = "completed"
		}
		return tx.Model(&job).Updates(map[string]any{"snapshot": batch.Snapshot, "snapshot_bytes": batch.SnapshotBytes,
			"offset": batch.NextOffset, "status": status, "imported": job.Imported + int64(accepted),
			"skipped": job.Skipped + int64(batch.Skipped) + int64(len(batch.Entries)-accepted)}).Error
	})
}

func backfillLokiBody(src model.ApplicationLogSource, job model.ApplicationLogBackfill, rows []agentlogs.BackfillEntry, now time.Time) ([]byte, int, error) {
	type stream struct {
		Stream map[string]string `json:"stream"`
		Values [][2]string       `json:"values"`
	}
	levels := map[string]int{}
	streams := []stream{}
	accepted := 0
	sort.SliceStable(rows, func(i, j int) bool { return rows[i].Timestamp < rows[j].Timestamp })
	for _, row := range rows {
		if row.Timestamp < job.StartAt.UnixNano() || row.Timestamp >= job.EndAt.UnixNano() ||
			row.Message == "" || len(row.Message) > 128<<10 || !slices.Contains([]string{"TRACE", "DEBUG", "INFO", "WARN", "ERROR", "FATAL"}, row.Level) {
			return nil, 0, errors.New("历史补采记录不符合任务的时间范围或格式")
		}
		if row.Timestamp < BackfillMinimumTime(now).UnixNano() {
			continue
		}
		index, ok := levels[row.Level]
		if !ok {
			index = len(streams)
			levels[row.Level] = index
			streams = append(streams, stream{Stream: map[string]string{
				"job": "opshub_application", "application": src.Application, "filename": path.Join(src.Directory, job.File), "level": row.Level,
			}})
		}
		streams[index].Values = append(streams[index].Values, [2]string{strconv.FormatInt(row.Timestamp, 10), RedactApplicationLog(row.Message)})
		accepted++
	}
	body, err := json.Marshal(struct {
		Streams []stream `json:"streams"`
	}{Streams: streams})
	return body, accepted, err
}
