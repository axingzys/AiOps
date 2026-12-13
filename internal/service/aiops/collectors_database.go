package aiops

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	biz "github.com/ydcloud-dy/opshub/internal/biz/aiops"
	assetbiz "github.com/ydcloud-dy/opshub/internal/biz/asset"
	dbbiz "github.com/ydcloud-dy/opshub/internal/biz/database"
	"gorm.io/gorm"
)

type DatabaseAIOpsProvider struct {
	db      *gorm.DB
	useCase *dbbiz.UseCase
}

func NewDatabaseAIOpsProvider(db *gorm.DB, useCase *dbbiz.UseCase) *DatabaseAIOpsProvider {
	return &DatabaseAIOpsProvider{db: db, useCase: useCase}
}

func (p *DatabaseAIOpsProvider) CollectLiveDatabaseEvidence(ctx context.Context, actor biz.ActorContext, instanceID uint) (biz.DatabaseLiveEvidence, error) {
	var ev biz.DatabaseLiveEvidence
	if p.useCase == nil {
		return ev, errors.New("数据库诊断服务未就绪")
	}

	mCtx, cancelM := context.WithTimeout(ctx, 3*time.Second)
	metricsVO, mErr := p.useCase.GetDiagnosisMetrics(mCtx, instanceID)
	cancelM()
	if mErr == nil && metricsVO != nil {
		for _, c := range metricsVO.Cards {
			if c == nil {
				continue
			}
			ev.MetricsCards = append(ev.MetricsCards, biz.FormattedMetric{
				Label:     c.Label,
				ValueText: c.Value,
				State:     "normal",
			})
		}
	}

	op := dbbiz.QueryOperator{
		ID:       actor.UserID,
		Username: actor.Username,
		ClientIP: actor.ClientIP,
	}
	req := &dbbiz.DatabaseDiagnosisListRequest{Limit: 12}

	sCtx, cancelS := context.WithTimeout(ctx, 3*time.Second)
	slowVO, sErr := p.useCase.ListSlowQueries(sCtx, instanceID, req, op)
	cancelS()
	if sErr == nil && slowVO != nil {
		for idx, row := range slowVO.Items {
			if row == nil {
				continue
			}
			rawSQL := row.SQLText
			if rawSQL == "" {
				rawSQL = row.SQLSummary
			}
			paramSQL := biz.ParameterizeSQL(rawSQL)
			schemaPrefix := ""
			if row.SchemaName != "" {
				schemaPrefix = "[" + row.SchemaName + "] "
			}
			ev.SlowQueries = append(ev.SlowQueries, fmt.Sprintf(
				"#%d %s平均耗时=%.1fms 最大耗时=%.1fms 执行次数=%d 扫描/返回行指标=%d\n   SQL: %s",
				idx+1, schemaPrefix, row.AvgDurationMs, row.MaxDurationMs, row.ExecCount, row.RowsMetric, paramSQL,
			))
			if len(ev.SlowQueries) >= 8 {
				break
			}
		}
	}

	sessCtx, cancelSess := context.WithTimeout(ctx, 3*time.Second)
	sessVO, sessErr := p.useCase.ListDiagnosisSessions(sessCtx, instanceID, &dbbiz.DatabaseDiagnosisListRequest{Limit: 30}, op)
	cancelSess()
	if sessErr == nil && sessVO != nil {
		ev.ActiveConns = len(sessVO.Items)
		for _, s := range sessVO.Items {
			if s == nil {
				continue
			}
			low := strings.ToLower(s.State + " " + s.WaitEvent)
			if strings.Contains(low, "lock") || strings.Contains(low, "wait") || s.DurationSeconds >= 10 {
				ev.LockWaits = append(ev.LockWaits, fmt.Sprintf(
					"Session=%s DB=%s State=%s Wait=%s 持续=%ds 来源=%s SQL=%s",
					s.SessionID, s.DatabaseName, s.State, s.WaitEvent, s.DurationSeconds, s.ClientAddr, biz.ParameterizeSQL(s.SQLText),
				))
				if len(ev.LockWaits) >= 8 {
					break
				}
			}
		}
	}
	return ev, nil
}

func collectDatabaseContext(
	ctx context.Context,
	db *gorm.DB,
	actor biz.ActorContext,
	target biz.DiagnosisTarget,
	windowStart, windowEnd time.Time,
) (*biz.ContextBundle, error) {
	if !actor.IsPlatformAdmin && !actor.CanDatabaseDiag {
		return nil, errors.New("当前账号无数据库性能诊断权限")
	}
	if target.DatabaseID == 0 {
		return nil, errors.New("缺少数据库实例 ID")
	}

	var inst dbbiz.DatabaseInstance
	if err := db.WithContext(ctx).Where("id = ? AND deleted_at IS NULL", target.DatabaseID).Limit(1).Find(&inst).Error; err != nil || inst.ID == 0 {
		return nil, errors.New("数据库实例不存在")
	}

	b := &biz.ContextBundle{
		Scenario:      biz.ScenarioDatabaseDiagnosis,
		ScenarioLabel: biz.ScenarioLabel(biz.ScenarioDatabaseDiagnosis),
		TargetKey:     biz.TargetKey(target),
		TargetScope:   biz.TargetScopeKey(target),
		SubjectTitle:  fmt.Sprintf("%s 实例 · %s (%s:%d)", strings.ToUpper(inst.DBType), inst.Name, inst.Host, inst.Port),
		SubjectStatus: "healthy",
		SubjectMeta: map[string]string{
			"实例名称": inst.Name,
			"数据库类型": strings.ToUpper(inst.DBType),
			"版本":    inst.Version,
			"连接地址": fmt.Sprintf("%s:%d", inst.Host, inst.Port),
			"环境":    inst.Environment,
		},
		QuickActions: []biz.ActionLink{
			{
				Type:      "database_workbench",
				Label:     "打开数据库诊断台",
				RoutePath: fmt.Sprintf("/asset/databases?instanceId=%d&tab=diagnosis", inst.ID),
			},
		},
		WindowStart: windowStart,
		WindowEnd:   windowEnd,
	}

	tL1 := time.Now()
	l1 := biz.LayerSummary{Key: biz.LayerL1Instance, Title: "L1 数据库实例运行指标与连接态势", Status: biz.LayerStatusHealthy}
	l2 := biz.LayerSummary{Key: biz.LayerL2Change, Title: "L2 近期 DDL/数据变更与备份任务对账", Status: biz.LayerStatusHealthy}
	l3 := biz.LayerSummary{Key: biz.LayerL3LogTrace, Title: "L3 参数化慢 SQL 结构与锁阻塞等待链", Status: biz.LayerStatusHealthy}

	var liveEv biz.DatabaseLiveEvidence
	if prov := biz.GetDatabaseProvider(); prov != nil {
		liveEv, _ = prov.CollectLiveDatabaseEvidence(ctx, actor, inst.ID)
	}

	if len(liveEv.MetricsCards) > 0 {
		l1.Facts = append(l1.Facts, biz.EvidenceFact{
			Layer:    biz.LayerL1Instance,
			Category: "实时性能指标卡",
			Severity: "info",
			Title:    fmt.Sprintf("实例 [%s] 实时采集到 %d 项核心引擎指标（当前采样活跃会话 %d 个）", inst.Name, len(liveEv.MetricsCards), liveEv.ActiveConns),
			Metrics:  liveEv.MetricsCards,
		})
	} else {
		l1.Status = biz.LayerStatusPartial
		l1.Facts = append(l1.Facts, biz.EvidenceFact{
			Layer:    biz.LayerL1Instance,
			Category: "实例登记状态",
			Severity: "info",
			Title:    fmt.Sprintf("实例登记状态=%s（暂未拉取到实时指标卡）", inst.Status),
		})
	}
	l1.Headline = l1.Facts[0].Title
	l1.DurationMs = time.Since(tL1).Milliseconds()

	// L2: Recent DDL / Write / Backup Audits on this DB instance
	tL2 := time.Now()
	var audits []dbbiz.DatabaseQueryAudit
	_ = db.WithContext(ctx).
		Where("instance_id = ? AND audit_action IN ? AND created_at >= ?",
			inst.ID,
			[]string{dbbiz.DatabaseAuditActionDDLExecute, dbbiz.DatabaseAuditActionChangeExecute, dbbiz.DatabaseAuditActionBackupRun},
			windowStart.Add(-2*time.Hour),
		).Order("id DESC").Limit(8).Find(&audits).Error
	for _, au := range audits {
		l2.Status = biz.LayerStatusAnomaly
		l2.Facts = append(l2.Facts, biz.EvidenceFact{
			Layer:       biz.LayerL2Change,
			Timestamp:   au.CreatedAt.Local().Format("15:04:05"),
			Category:    "数据库变更/备份审计",
			Severity:    "warning",
			Title:       fmt.Sprintf("操作人 %s 执行 [%s] (库=%s, 状态=%s, 耗时=%dms)", au.OperatorName, au.AuditAction, au.DatabaseName, au.Status, au.DurationMs),
			DetailBlock: biz.ParameterizeSQL(au.SQLText),
			BlockLang:   "sql",
		})
	}
	if len(l2.Facts) == 0 {
		l2.Headline = "近期未检测到平台内执行的 DDL 变更、写操作或备份任务"
		l2.Facts = append(l2.Facts, biz.EvidenceFact{Layer: biz.LayerL2Change, Category: "DDL与备份核查", Severity: "normal", Title: l2.Headline})
	} else {
		l2.Headline = l2.Facts[0].Title
	}
	l2.DurationMs = time.Since(tL2).Milliseconds()

	// L3: Parameterized Slow Queries (preserving real schema/table/columns!) & Lock Waits
	tL3 := time.Now()
	if len(liveEv.LockWaits) > 0 {
		l3.Status = biz.LayerStatusAnomaly
		b.SubjectStatus = "critical"
		l3.Facts = append(l3.Facts, biz.EvidenceFact{
			Layer:       biz.LayerL3LogTrace,
			Category:    "活跃锁阻塞与长事务",
			Severity:    "critical",
			Title:       fmt.Sprintf("检测到 %d 个处于锁等待或长耗时状态的活跃数据库会话", len(liveEv.LockWaits)),
			DetailBlock: strings.Join(liveEv.LockWaits, "\n\n"),
			BlockLang:   "sql",
		})
	}
	if len(liveEv.SlowQueries) > 0 {
		l3.Status = biz.LayerStatusAnomaly
		if b.SubjectStatus == "healthy" {
			b.SubjectStatus = "warning"
		}
		l3.Facts = append(l3.Facts, biz.EvidenceFact{
			Layer:       biz.LayerL3LogTrace,
			Category:    "参数化Top慢SQL(已保留真实表/列名)",
			Severity:    "warning",
			Title:       fmt.Sprintf("捕获 Top %d 慢查询指纹（字面量常量已脱敏为 ?，保留完整表结构与条件列供索引分析）", len(liveEv.SlowQueries)),
			DetailBlock: strings.Join(liveEv.SlowQueries, "\n\n"),
			BlockLang:   "sql",
		})
	}
	if len(l3.Facts) == 0 {
		l3.Headline = "当前未捕获活跃锁等待或显著慢查询统计"
		l3.Facts = append(l3.Facts, biz.EvidenceFact{Layer: biz.LayerL3LogTrace, Category: "慢查询与锁核查", Severity: "normal", Title: l3.Headline})
	} else {
		l3.Headline = l3.Facts[0].Title
	}
	l3.DurationMs = time.Since(tL3).Milliseconds()

	// L4 & L5: Penetrate DatabaseInstance.Host -> asset.Host & Reverse K8s APM Callers Blast Radius!
	revFacts, revNodes, revActions := buildReverseAPMBlastRadiusFacts(ctx, actor, biz.ReverseAPMQuery{
		DatabaseID: inst.ID,
		DBHost:     inst.Host,
		DBPort:     inst.Port,
	}, windowStart, windowEnd)

	var dbHost *assetbiz.Host
	var matchedHost assetbiz.Host
	if db.WithContext(ctx).Where("(ip = ? OR primary_private_ip = ?) AND deleted_at IS NULL", inst.Host, inst.Host).Limit(1).Find(&matchedHost).Error == nil && matchedHost.ID != 0 {
		dbHost = &matchedHost
	}
	l4, l5, topo, hostActions := penetrateHostAndDependencies(ctx, db, actor, nil, dbHost, revFacts, windowStart, windowEnd)
	b.QuickActions = append(b.QuickActions, revActions...)
	b.QuickActions = append(b.QuickActions, hostActions...)
	chain := append([]biz.TopologyNode{}, revNodes...)
	chain = append(chain, biz.TopologyNode{
		Role:     "downstream_db",
		ID:       fmt.Sprintf("db:%d", inst.ID),
		Name:     inst.Name,
		Subtitle: fmt.Sprintf("%s · %s:%d", strings.ToUpper(inst.DBType), inst.Host, inst.Port),
		Status:   b.SubjectStatus,
		Layer:    biz.LayerL1Instance,
	})
	b.TopologyChain = append(chain, topo...)
	b.Layers = []biz.LayerSummary{l1, l2, l3, l4, l5}
	return b, nil
}
