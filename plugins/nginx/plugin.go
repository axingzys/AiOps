// Copyright (c) 2026 DYCloud J.
//
// Permission is hereby granted, free of charge, to any person obtaining a copy of
// this software and associated documentation files (the "Software"), to deal in
// the Software without restriction, including without limitation the rights to
// use, copy, modify, merge, publish, distribute, sublicense, and/or sell copies of
// the Software, and to permit persons to whom the Software is furnished to do so,
// subject to the following conditions:
//
// The above copyright notice and this permission notice shall be included in all
// copies or substantial portions of the Software.
//
// THE SOFTWARE IS PROVIDED "AS IS", WITHOUT WARRANTY OF ANY KIND, EXPRESS OR
// IMPLIED, INCLUDING BUT NOT LIMITED TO THE WARRANTIES OF MERCHANTABILITY, FITNESS
// FOR A PARTICULAR PURPOSE AND NONINFRINGEMENT. IN NO EVENT SHALL THE AUTHORS OR
// COPYRIGHT HOLDERS BE LIABLE FOR ANY CLAIM, DAMAGES OR OTHER LIABILITY, WHETHER
// IN AN ACTION OF CONTRACT, TORT OR OTHERWISE, ARISING FROM, OUT OF OR IN
// CONNECTION WITH THE SOFTWARE OR THE USE OR OTHER DEALINGS IN THE SOFTWARE.

package nginx

import (
	"context"
	"fmt"
	"time"

	"github.com/gin-gonic/gin"
	"gorm.io/gorm"

	"github.com/ydcloud-dy/opshub/internal/plugin"
	"github.com/ydcloud-dy/opshub/plugins/nginx/model"
	"github.com/ydcloud-dy/opshub/plugins/nginx/repository"
	"github.com/ydcloud-dy/opshub/plugins/nginx/server"
)

// Plugin Nginx统计插件实现
type Plugin struct {
	db        *gorm.DB
	name      string
	ctx       context.Context
	cancelCtx context.CancelFunc
}

// New 创建插件实例
func New() *Plugin {
	return &Plugin{
		name: "nginx",
	}
}

// Name 返回插件名称
func (p *Plugin) Name() string {
	return "nginx"
}

// Description 返回插件描述
func (p *Plugin) Description() string {
	return "Nginx统计插件 - 支持主机Nginx和K8s Ingress-Nginx的访问日志分析和统计"
}

// Version 返回插件版本
func (p *Plugin) Version() string {
	return "1.0.0"
}

// Author 返回插件作者
func (p *Plugin) Author() string {
	return "J"
}

// Enable 启用插件
func (p *Plugin) Enable(db *gorm.DB) error {
	p.db = db

	// 自动迁移所有插件相关的表
	models := model.SchemaModels()

	for _, m := range models {
		if err := db.AutoMigrate(m); err != nil {
			return err
		}
	}
	if err := migrateStatusCodeColumns(db); err != nil {
		return err
	}

	if err := repository.EnsureHistoryViews(db); err != nil {
		return err
	}

	// 启动上下文
	p.ctx, p.cancelCtx = context.WithCancel(context.Background())

	// 启动日志采集调度器
	go p.startLogCollectorScheduler()
	go p.startNginxAlertScheduler()
	go p.startNginxReportScheduler()
	go p.startNginxRetentionScheduler()

	return nil
}

func migrateStatusCodeColumns(db *gorm.DB) error {
	tables := []string{
		"nginx_agg_hourly",
		"nginx_agg_daily",
	}
	for _, table := range tables {
		for _, suffix := range []string{"2xx", "3xx", "4xx", "5xx"} {
			oldColumn := "status" + suffix
			newColumn := "status_" + suffix
			if !db.Migrator().HasColumn(table, oldColumn) || !db.Migrator().HasColumn(table, newColumn) {
				continue
			}
			if err := db.Exec(
				fmt.Sprintf("UPDATE `%s` SET `%s` = `%s` WHERE (`%s` IS NULL OR `%s` = 0) AND `%s` <> 0", table, newColumn, oldColumn, newColumn, newColumn, oldColumn),
			).Error; err != nil {
				return err
			}
		}
	}
	return nil
}

func (p *Plugin) startNginxAlertScheduler() {
	ticker := time.NewTicker(1 * time.Minute)
	defer ticker.Stop()

	handler := server.NewHandler(p.db)
	for {
		select {
		case <-p.ctx.Done():
			return
		case <-ticker.C:
			if err := handler.EvaluateEnabledAlertRules(p.ctx); err != nil {
				fmt.Printf("[Nginx插件] 告警规则扫描失败: %v\n", err)
			}
		}
	}
}

func (p *Plugin) startNginxReportScheduler() {
	ticker := time.NewTicker(1 * time.Minute)
	defer ticker.Stop()

	handler := server.NewHandler(p.db)
	for {
		select {
		case <-p.ctx.Done():
			return
		case <-ticker.C:
			if err := handler.RunDueReportSubscriptions(p.ctx); err != nil {
				fmt.Printf("[Nginx插件] 报表推送扫描失败: %v\n", err)
			}
		}
	}
}

func (p *Plugin) startNginxRetentionScheduler() {
	ticker := time.NewTicker(10 * time.Minute)
	defer ticker.Stop()

	handler := server.NewHandler(p.db)
	if err := handler.RunDueRetentionCleanups(p.ctx); err != nil {
		fmt.Printf("[Nginx插件] 启动时数据保留清理失败: %v\n", err)
	}
	for {
		select {
		case <-p.ctx.Done():
			return
		case <-ticker.C:
			if err := handler.RunDueRetentionCleanups(p.ctx); err != nil {
				fmt.Printf("[Nginx插件] 数据保留清理扫描失败: %v\n", err)
			}
		}
	}
}

// Disable 禁用插件
func (p *Plugin) Disable(db *gorm.DB) error {
	// 停止定时任务
	if p.cancelCtx != nil {
		p.cancelCtx()
	}
	return nil
}

// startLogCollectorScheduler 启动日志采集调度器
func (p *Plugin) startLogCollectorScheduler() {
	// 高频扫描到期数据源，每个数据源仍按自己的 collectInterval 执行。
	ticker := time.NewTicker(30 * time.Second)
	defer ticker.Stop()

	handler := server.NewHandler(p.db)

	// 首次启动立即执行一次（可选）
	// p.collectActiveSources(handler)

	for {
		select {
		case <-p.ctx.Done():
			return
		case <-ticker.C:
			p.collectActiveSources(handler)
		}
	}
}

// collectActiveSources 采集所有活跃数据源的日志
func (p *Plugin) collectActiveSources(handler *server.Handler) {
	// 获取所有活跃的数据源
	var sources []model.NginxSource
	if err := p.db.Where("status = ? AND deleted_at IS NULL", 1).Find(&sources).Error; err != nil {
		fmt.Printf("获取活跃数据源失败: %v\n", err)
		return
	}

	if len(sources) == 0 {
		return
	}

	ingressIDs := make([]uint, 0, len(sources))
	for _, source := range sources {
		if source.Type == model.SourceTypeK8sIngress {
			ingressIDs = append(ingressIDs, source.ID)
		}
	}
	ingressHealth := make(map[uint]model.NginxSourceHealth, len(ingressIDs))
	if len(ingressIDs) > 0 {
		var health []model.NginxSourceHealth
		if err := p.db.Select("source_id", "last_failure_at", "consecutive_failures").
			Where("source_id IN ? AND consecutive_failures > 0", ingressIDs).Find(&health).Error; err != nil {
			fmt.Printf("获取 Ingress 采集重试时间失败: %v\n", err)
			return
		}
		for _, row := range health {
			ingressHealth[row.SourceID] = row
		}
	}

	dueSources := make([]model.NginxSource, 0, len(sources))
	now := time.Now()
	for _, source := range sources {
		if nginxSourceCollectDue(source, ingressHealth[source.ID], now) {
			dueSources = append(dueSources, source)
		}
	}
	if len(dueSources) == 0 {
		return
	}

	fmt.Printf("[Nginx插件] 开始定时采集日志，到期 %d/%d 个数据源\n", len(dueSources), len(sources))

	// 并发采集各个数据源的日志
	for _, source := range dueSources {
		// 在后台执行采集，避免阻塞
		go func(s model.NginxSource) {
			if err := handler.CollectSourceLogs(&s); err != nil {
				fmt.Printf("[Nginx插件] 采集数据源 %s (ID:%d) 失败: %v\n", s.Name, s.ID, err)
			} else {
				fmt.Printf("[Nginx插件] 采集数据源 %s (ID:%d) 成功\n", s.Name, s.ID)
			}
		}(source)
	}
}

func nginxSourceCollectDue(source model.NginxSource, health model.NginxSourceHealth, now time.Time) bool {
	interval := time.Duration(source.CollectInterval) * time.Second
	if interval <= 0 {
		interval = time.Minute
	}
	if health.LastFailureAt != nil && health.ConsecutiveFailures > 0 {
		backoff := interval * (1 << min(health.ConsecutiveFailures, 5))
		if now.Before(health.LastFailureAt.Add(max(interval, min(backoff, 15*time.Minute)))) {
			return false
		}
	}
	return source.LastCollectAt == nil || !now.Before(source.LastCollectAt.Add(interval))
}

// RegisterRoutes 注册路由
func (p *Plugin) RegisterRoutes(router *gin.RouterGroup, db *gorm.DB) {
	server.RegisterRoutes(router, db)
}

// GetMenus 获取插件菜单配置
func (p *Plugin) GetMenus() []plugin.MenuConfig {
	parentPath := "/nginx"

	return append([]plugin.MenuConfig{
		{
			Name:       "Nginx统计",
			Path:       parentPath,
			Icon:       "DataLine",
			Sort:       50,
			Hidden:     false,
			ParentPath: "",
		},
		{
			Name:       "概况",
			Path:       "/nginx/overview",
			Icon:       "PieChart",
			Sort:       1,
			Hidden:     false,
			ParentPath: parentPath,
		},
		{
			Name:       "Top分析",
			Path:       "/nginx/top-analysis",
			Icon:       "Histogram",
			Sort:       2,
			Hidden:     false,
			ParentPath: parentPath,
		},
		{
			Name:       "数据日报",
			Path:       "/nginx/daily-report",
			Icon:       "Calendar",
			Sort:       3,
			Hidden:     false,
			ParentPath: parentPath,
		},
		{
			Name:       "访问明细",
			Path:       "/nginx/access-logs",
			Icon:       "List",
			Sort:       4,
			Hidden:     false,
			ParentPath: parentPath,
		},
		{
			Name:       "数据源配置",
			Path:       "/nginx/config",
			Icon:       "Setting",
			Sort:       5,
			Hidden:     false,
			ParentPath: parentPath,
		},
	}, server.ActionMenus()...)
}
