package database

import (
	"context"
	"database/sql"
	"fmt"
	"sort"
	"strings"
	"time"
)

type DatabaseCapacityTrendRequest struct {
	Range    string `form:"range"`
	TopLimit int    `form:"topLimit"`
}

type DatabaseCapacityPointVO struct {
	CollectedAt    string `json:"collectedAt"`
	SchemaCount    int    `json:"schemaCount"`
	TableCount     int    `json:"tableCount"`
	RowCount       int64  `json:"rowCount"`
	DataSizeBytes  int64  `json:"dataSizeBytes"`
	IndexSizeBytes int64  `json:"indexSizeBytes"`
	TotalSizeBytes int64  `json:"totalSizeBytes"`
	TotalSizeText  string `json:"totalSizeText"`
}

type DatabaseCapacityObjectVO struct {
	DatabaseName   string `json:"databaseName"`
	ObjectType     string `json:"objectType"`
	SchemaName     string `json:"schemaName"`
	TableName      string `json:"tableName"`
	TableCount     int    `json:"tableCount"`
	RowCount       int64  `json:"rowCount"`
	DataSizeBytes  int64  `json:"dataSizeBytes"`
	IndexSizeBytes int64  `json:"indexSizeBytes"`
	TotalSizeBytes int64  `json:"totalSizeBytes"`
	TotalSizeText  string `json:"totalSizeText"`
	CollectedAt    string `json:"collectedAt"`
}

type DatabaseCapacityTrendVO struct {
	DatabaseName    string                      `json:"databaseName"`
	InstanceID      uint                        `json:"instanceId"`
	InstanceName    string                      `json:"instanceName"`
	DBType          string                      `json:"dbType"`
	DBTypeText      string                      `json:"dbTypeText"`
	Range           string                      `json:"range"`
	RangeText       string                      `json:"rangeText"`
	CollectedAt     string                      `json:"collectedAt"`
	LatestSizeBytes int64                       `json:"latestSizeBytes"`
	LatestSizeText  string                      `json:"latestSizeText"`
	GrowthBytes     int64                       `json:"growthBytes"`
	GrowthText      string                      `json:"growthText"`
	GrowthPercent   float64                     `json:"growthPercent"`
	Points          []*DatabaseCapacityPointVO  `json:"points"`
	TopSchemas      []*DatabaseCapacityObjectVO `json:"topSchemas"`
	TopTables       []*DatabaseCapacityObjectVO `json:"topTables"`
	Message         string                      `json:"message"`
}

type DatabaseCapacityCollectVO struct {
	DatabaseName   string `json:"databaseName"`
	InstanceID     uint   `json:"instanceId"`
	InstanceName   string `json:"instanceName"`
	SnapshotsCount int    `json:"snapshotsCount"`
	StatisticsNote string `json:"statisticsNote,omitempty"`
	SchemaCount    int    `json:"schemaCount"`
	TableCount     int    `json:"tableCount"`
	TotalSizeBytes int64  `json:"totalSizeBytes"`
	TotalSizeText  string `json:"totalSizeText"`
	CollectedAt    string `json:"collectedAt"`
	Message        string `json:"message"`
}

func (uc *UseCase) CollectCapacitySnapshot(ctx context.Context, instanceID uint) (*DatabaseCapacityCollectVO, error) {
	return uc.collectCapacitySnapshot(ctx, instanceID, false)
}

func (uc *UseCase) collectCapacitySnapshot(ctx context.Context, instanceID uint, manual bool) (*DatabaseCapacityCollectVO, error) {
	if uc.capacitySnapshotRepo == nil {
		return nil, fmt.Errorf("容量快照仓库未配置")
	}
	instance, err := uc.instanceRepo.GetByID(ctx, instanceID)
	if err != nil {
		return nil, fmt.Errorf("数据库实例不存在")
	}
	viaAgent, err := uc.agentCapacityEnabled(ctx, instance)
	if err != nil {
		return nil, err
	}
	if viaAgent {
		job, err := uc.queueAgentCapacity(ctx, instance, manual)
		if err != nil {
			return nil, err
		}
		if manual {
			return uc.waitAgentCapacity(ctx, instance.ID, job)
		}
		return &DatabaseCapacityCollectVO{InstanceID: instance.ID, InstanceName: instance.Name, Message: "已交给 Agent 采集容量快照"}, nil
	}
	ctx, instance, err = uc.resolveDatabaseInstance(ctx, instance)
	if err != nil {
		return nil, err
	}
	if normalizeDBType(instance.DBType) == DBTypeRedis {
		return uc.collectRedisCapacitySnapshot(ctx, instance)
	}
	schemas, tables, statisticsNote, err := uc.collectSQLCapacityObjects(ctx, instance)
	if err != nil {
		return nil, err
	}

	collectedAt := time.Now()
	snapshots := buildCapacitySnapshots(instance, schemas, tables, collectedAt)
	if err := uc.capacitySnapshotRepo.CreateBatch(ctx, snapshots); err != nil {
		return nil, fmt.Errorf("写入容量快照失败: %w", err)
	}

	return capacityCollectResult(instance, snapshots, schemas, tables, collectedAt, statisticsNote), nil
}

func capacityCollectResult(instance *DatabaseInstance, snapshots []*DatabaseCapacitySnapshot, schemas []*DatabaseSchema, tables []*DatabaseTable, collectedAt time.Time, statisticsNote string) *DatabaseCapacityCollectVO {
	instanceSnapshot := findInstanceCapacitySnapshot(snapshots)
	return &DatabaseCapacityCollectVO{
		InstanceID:     instance.ID,
		DatabaseName:   instance.ConnectionDatabase,
		InstanceName:   instance.Name,
		SnapshotsCount: len(snapshots),
		SchemaCount:    len(schemas),
		TableCount:     len(tables),
		TotalSizeBytes: instanceSnapshot.TotalSizeBytes,
		TotalSizeText:  humanizeBytes(instanceSnapshot.TotalSizeBytes),
		CollectedAt:    collectedAt.Format("2006-01-02 15:04:05"),
		Message:        "容量快照采集完成",
		StatisticsNote: statisticsNote,
	}
}

func (uc *UseCase) CollectCapacitySnapshotForUser(ctx context.Context, instanceID uint, operator QueryOperator) (*DatabaseCapacityCollectVO, error) {
	instance, err := uc.instanceRepo.GetByID(ctx, instanceID)
	if err != nil {
		return nil, fmt.Errorf("数据库实例不存在")
	}
	ctx, instance, err = uc.resolveDatabaseInstance(ctx, instance)
	if err != nil {
		return nil, err
	}
	audit := uc.startCapacityAudit(ctx, instance, "COLLECT CAPACITY SNAPSHOT", operator)
	start := time.Now()
	result, err := uc.collectCapacitySnapshot(ctx, instanceID, true)
	duration := time.Since(start).Milliseconds()
	if err != nil {
		uc.finishQueryAudit(ctx, audit, DatabaseQueryStatusFailed, 0, duration, err.Error())
		return nil, err
	}
	uc.finishQueryAudit(ctx, audit, DatabaseQueryStatusSuccess, result.SnapshotsCount, duration, "")
	return result, nil
}

func (uc *UseCase) collectSQLCapacityObjects(ctx context.Context, instance *DatabaseInstance) ([]*DatabaseSchema, []*DatabaseTable, string, error) {
	if uc.credentialResolver == nil {
		return nil, nil, "", fmt.Errorf("连接凭据解析器未配置")
	}
	credential, err := uc.credentialResolver(ctx, instance.CredentialID)
	if err != nil {
		return nil, nil, "", fmt.Errorf("凭据不存在")
	}

	var release func()
	var db *sql.DB
	var collectSchemas func(context.Context, *sql.DB) ([]*DatabaseSchema, error)
	var collectTables func(context.Context, *sql.DB) ([]*DatabaseTable, error)
	var mysqlCapacity bool

	switch normalizeDBType(instance.DBType) {
	case DBTypeMySQL, DBTypeMariaDB, DBTypeTiDB, DBTypeOceanBase:
		db, err = openMySQLDB(instance, credential)
		mysqlCapacity = true
	case DBTypePostgreSQL, DBTypeOpenGauss, DBTypeKingbase:
		db, release, err = acquirePostgreSQLDB(ctx, instance, credential)
		collectSchemas = collectPostgreSQLSchemas
		collectTables = collectPostgreSQLTables
	case DBTypeSQLServer:
		db, err = openSQLServerDB(instance, credential, "")
		collectSchemas = collectSQLServerSchemas
		collectTables = collectSQLServerTables
	case DBTypeClickHouse:
		db, err = openClickHouseDB(instance, credential, "")
		collectSchemas = collectClickHouseSchemas
		collectTables = collectClickHouseTables
	case DBTypeOracle:
		db, err = openOracleDB(instance, credential)
		collectSchemas = collectOracleSchemas
		collectTables = collectOracleTables
	default:
		return nil, nil, "", fmt.Errorf("%s 容量采集将在后续批次接入", DBTypeText(instance.DBType))
	}
	if err != nil {
		return nil, nil, "", err
	}
	if release != nil {
		defer release()
	} else {
		defer db.Close()
	}

	queryCtx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	if err := db.PingContext(queryCtx); err != nil {
		return nil, nil, "", fmt.Errorf("连接数据库失败: %w", err)
	}
	if mysqlCapacity {
		return collectFreshMySQLCapacity(queryCtx, db, instance.ID)
	}
	schemas, err := collectSchemas(queryCtx, db)
	if err != nil {
		return nil, nil, "", fmt.Errorf("实时读取 Schema 容量失败: %w", err)
	}
	tables, err := collectTables(queryCtx, db)
	if err != nil {
		return nil, nil, "", fmt.Errorf("实时读取表容量失败: %w", err)
	}
	now := time.Now()
	for _, schema := range schemas {
		if schema != nil {
			schema.InstanceID = instance.ID
			schema.LastSyncAt = &now
		}
	}
	for _, table := range tables {
		if table != nil {
			table.InstanceID = instance.ID
			table.LastSyncAt = &now
		}
	}
	return schemas, tables, "容量与行数来自数据库引擎估算", nil
}

func (uc *UseCase) CollectCapacitySnapshots(ctx context.Context) (int, error) {
	return uc.collectCapacitySnapshotsSince(ctx, 6*time.Hour)
}
func (uc *UseCase) collectCapacitySnapshotsSince(ctx context.Context, interval time.Duration) (int, error) {
	if uc.instanceRepo == nil {
		return 0, fmt.Errorf("实例仓库未配置")
	}
	// One renewable control-database lease coordinates schedulers on all replicas.
	ctx, release, err := uc.acquireMetadataLease(ctx, 0, "", "容量采样")
	if err != nil {
		return 0, err
	}
	defer release()
	items, err := uc.instanceRepo.ListEnabled(ctx)
	if err != nil {
		return 0, err
	}
	collected := 0
	var firstErr error
	for _, item := range items {
		if ctx.Err() != nil {
			return collected, ctx.Err()
		}
		if item == nil {
			continue
		}
		viaAgent, err := uc.agentCapacityEnabled(ctx, item)
		if err != nil {
			if firstErr == nil {
				firstErr = err
			}
			continue
		}
		if viaAgent {
			continue
		}
		names := []string{""}
		if item.DBType == DBTypePostgreSQL && item.ShowAllDatabases {
			catalog, err := uc.ListDatabases(ctx, item.ID, true)
			if err != nil {
				if firstErr == nil {
					firstErr = err
				}
				continue
			}
			names = nil
			for _, db := range catalog {
				if !db.IsTemplate && db.AllowsConnections && db.HasConnectPrivilege {
					names = append(names, db.DatabaseName)
				}
			}
		}
		for _, name := range names {
			target, err := uc.ResolveDatabaseTarget(ctx, item.ID, name)
			if err != nil {
				if firstErr == nil {
					firstErr = err
				}
				continue
			}
			scoped := WithDatabaseTarget(ctx, target)
			if uc.capacitySnapshotRepo != nil {
				last, err := uc.capacitySnapshotRepo.LatestInstance(scoped, item.ID)
				if err != nil {
					if firstErr == nil {
						firstErr = err
					}
					continue
				}
				if last != nil && time.Since(last.CollectedAt) < interval {
					continue
				}
			}
			if _, err := uc.CollectCapacitySnapshot(scoped, item.ID); err != nil {
				if firstErr == nil {
					firstErr = fmt.Errorf("实例 %d 数据库 %q: %w", item.ID, name, err)
				}
				continue
			}
			collected++
		}
	}
	return collected, firstErr
}

func (uc *UseCase) GetCapacityTrend(ctx context.Context, instanceID uint, req *DatabaseCapacityTrendRequest) (*DatabaseCapacityTrendVO, error) {
	if uc.capacitySnapshotRepo == nil {
		return nil, fmt.Errorf("容量快照仓库未配置")
	}
	instance, err := uc.instanceRepo.GetByID(ctx, instanceID)
	if err != nil {
		return nil, fmt.Errorf("数据库实例不存在")
	}
	ctx, instance, err = uc.resolveDatabaseInstance(ctx, instance)
	if err != nil {
		return nil, err
	}
	normalizedRange, since := normalizeCapacityRange(req)
	topLimit := normalizeTopLimit(req)

	points, err := uc.capacitySnapshotRepo.ListInstanceTrend(ctx, instance.ID, since)
	if err != nil {
		return nil, err
	}

	topSchemas, _ := uc.capacitySnapshotRepo.LatestTopObjects(ctx, instance.ID, DatabaseCapacityObjectSchema, topLimit)
	topTables, _ := uc.capacitySnapshotRepo.LatestTopObjects(ctx, instance.ID, DatabaseCapacityObjectTable, topLimit)
	return buildCapacityTrendVO(instance, normalizedRange, points, topSchemas, topTables), nil
}

func buildCapacitySnapshots(instance *DatabaseInstance, schemas []*DatabaseSchema, tables []*DatabaseTable, collectedAt time.Time) []*DatabaseCapacitySnapshot {
	schemaStats := make(map[string]*DatabaseCapacitySnapshot)
	schemaFallbackSize := make(map[string]int64)
	schemaFallbackTableCount := make(map[string]int)
	for _, schema := range schemas {
		if schema == nil {
			continue
		}
		name := strings.TrimSpace(schema.SchemaName)
		schemaFallbackSize[name] = schema.SizeBytes
		schemaFallbackTableCount[name] = schema.TableCount
		schemaStats[name] = &DatabaseCapacitySnapshot{
			InstanceID:   instance.ID,
			DatabaseName: instance.ConnectionDatabase,
			ObjectType:   DatabaseCapacityObjectSchema,
			SchemaName:   name,
			CollectedAt:  collectedAt,
		}
	}

	snapshots := make([]*DatabaseCapacitySnapshot, 0, len(schemas)+len(tables)+1)
	totalDataSize := int64(0)
	totalIndexSize := int64(0)
	totalRows := int64(0)
	for _, table := range tables {
		if table == nil {
			continue
		}
		totalSize := table.DataSizeBytes + table.IndexSizeBytes
		totalDataSize += table.DataSizeBytes
		totalIndexSize += table.IndexSizeBytes
		totalRows += table.RowCount
		schemaName := strings.TrimSpace(table.SchemaName)
		stat := schemaStats[schemaName]
		if stat == nil {
			stat = &DatabaseCapacitySnapshot{
				InstanceID:   instance.ID,
				DatabaseName: instance.ConnectionDatabase,
				ObjectType:   DatabaseCapacityObjectSchema,
				SchemaName:   schemaName,
				CollectedAt:  collectedAt,
			}
			schemaStats[schemaName] = stat
		}
		stat.TableCount++
		stat.RowCount += table.RowCount
		stat.DataSizeBytes += table.DataSizeBytes
		stat.IndexSizeBytes += table.IndexSizeBytes
		stat.TotalSizeBytes = stat.DataSizeBytes + stat.IndexSizeBytes

		snapshots = append(snapshots, &DatabaseCapacitySnapshot{
			InstanceID:     instance.ID,
			DatabaseName:   instance.ConnectionDatabase,
			ObjectType:     DatabaseCapacityObjectTable,
			SchemaName:     schemaName,
			Table:          strings.TrimSpace(table.Name),
			RowCount:       table.RowCount,
			DataSizeBytes:  table.DataSizeBytes,
			IndexSizeBytes: table.IndexSizeBytes,
			TotalSizeBytes: totalSize,
			CollectedAt:    collectedAt,
		})
	}

	schemaNames := make([]string, 0, len(schemaStats))
	for name := range schemaStats {
		schemaNames = append(schemaNames, name)
	}
	sort.Strings(schemaNames)
	for _, name := range schemaNames {
		stat := schemaStats[name]
		if stat.TableCount == 0 && schemaFallbackTableCount[name] > 0 {
			stat.TableCount = schemaFallbackTableCount[name]
		}
		if stat.DataSizeBytes == 0 && stat.IndexSizeBytes == 0 && schemaFallbackSize[name] > 0 {
			stat.DataSizeBytes = schemaFallbackSize[name]
		}
		if stat.TotalSizeBytes == 0 {
			stat.TotalSizeBytes = stat.DataSizeBytes + stat.IndexSizeBytes
		}
		snapshots = append(snapshots, stat)
	}

	totalSize := totalDataSize + totalIndexSize
	if totalSize == 0 {
		for _, schema := range schemas {
			if schema != nil {
				totalSize += schema.SizeBytes
			}
		}
		totalDataSize = totalSize
	}
	instanceSnapshot := &DatabaseCapacitySnapshot{
		InstanceID:     instance.ID,
		DatabaseName:   instance.ConnectionDatabase,
		ObjectType:     DatabaseCapacityObjectInstance,
		SchemaCount:    len(schemas),
		TableCount:     len(tables),
		RowCount:       totalRows,
		DataSizeBytes:  totalDataSize,
		IndexSizeBytes: totalIndexSize,
		TotalSizeBytes: totalSize,
		CollectedAt:    collectedAt,
	}
	// Aggregate every table before retaining the bounded detail set. The stored
	// instance/schema totals must never become the sum of only the Top tables.
	instanceSnapshot.DatabaseName = instance.ConnectionDatabase
	for _, snapshot := range snapshots {
		snapshot.DatabaseName = instance.ConnectionDatabase
	}
	return compactCapacityDetails(append([]*DatabaseCapacitySnapshot{instanceSnapshot}, snapshots...), 100)
}

func compactCapacityDetails(items []*DatabaseCapacitySnapshot, limit int) []*DatabaseCapacitySnapshot {
	var tables []*DatabaseCapacitySnapshot
	result := make([]*DatabaseCapacitySnapshot, 0, len(items))
	for _, item := range items {
		if item.ObjectType == DatabaseCapacityObjectTable {
			tables = append(tables, item)
		} else {
			result = append(result, item)
		}
	}
	sort.SliceStable(tables, func(i, j int) bool {
		if tables[i].TotalSizeBytes != tables[j].TotalSizeBytes {
			return tables[i].TotalSizeBytes > tables[j].TotalSizeBytes
		}
		if tables[i].SchemaName != tables[j].SchemaName {
			return tables[i].SchemaName < tables[j].SchemaName
		}
		return tables[i].Table < tables[j].Table
	})
	if len(tables) > limit {
		tables = tables[:limit]
	}
	return append(result, tables...)
}

func buildCapacityTrendVO(instance *DatabaseInstance, capacityRange string, points []*DatabaseCapacitySnapshot, topSchemas, topTables []*DatabaseCapacitySnapshot) *DatabaseCapacityTrendVO {
	vo := &DatabaseCapacityTrendVO{
		InstanceID:   instance.ID,
		DatabaseName: instance.ConnectionDatabase,
		InstanceName: instance.Name,
		DBType:       instance.DBType,
		DBTypeText:   DBTypeText(instance.DBType),
		Range:        capacityRange,
		RangeText:    capacityRangeText(capacityRange),
		CollectedAt:  "",
		Points:       make([]*DatabaseCapacityPointVO, 0, len(points)),
		TopSchemas:   capacityObjectsToVO(topSchemas),
		TopTables:    capacityObjectsToVO(topTables),
	}
	for _, point := range points {
		if point == nil {
			continue
		}
		vo.Points = append(vo.Points, capacityPointToVO(point))
	}
	if len(vo.Points) == 0 {
		if normalizeDBType(instance.DBType) == DBTypeRedis {
			vo.Message = "暂无 Redis 内存采样数据，请先手动采集或等待后台采样"
		} else {
			vo.Message = "暂无容量采样数据，请先手动采集或等待后台采样"
		}
		return vo
	}
	first := vo.Points[0]
	last := vo.Points[len(vo.Points)-1]
	vo.CollectedAt = last.CollectedAt
	vo.LatestSizeBytes = last.TotalSizeBytes
	vo.LatestSizeText = humanizeBytes(last.TotalSizeBytes)
	vo.GrowthBytes = last.TotalSizeBytes - first.TotalSizeBytes
	vo.GrowthText = humanizeSignedBytes(vo.GrowthBytes)
	if first.TotalSizeBytes > 0 {
		vo.GrowthPercent = float64(vo.GrowthBytes) / float64(first.TotalSizeBytes) * 100
	}
	return vo
}

func capacityPointToVO(item *DatabaseCapacitySnapshot) *DatabaseCapacityPointVO {
	return &DatabaseCapacityPointVO{
		CollectedAt:    item.CollectedAt.Format("2006-01-02 15:04:05"),
		SchemaCount:    item.SchemaCount,
		TableCount:     item.TableCount,
		RowCount:       item.RowCount,
		DataSizeBytes:  item.DataSizeBytes,
		IndexSizeBytes: item.IndexSizeBytes,
		TotalSizeBytes: item.TotalSizeBytes,
		TotalSizeText:  humanizeBytes(item.TotalSizeBytes),
	}
}

func capacityObjectsToVO(items []*DatabaseCapacitySnapshot) []*DatabaseCapacityObjectVO {
	list := make([]*DatabaseCapacityObjectVO, 0, len(items))
	for _, item := range items {
		if item == nil {
			continue
		}
		list = append(list, &DatabaseCapacityObjectVO{
			ObjectType:     item.ObjectType,
			SchemaName:     item.SchemaName,
			DatabaseName:   item.DatabaseName,
			TableName:      item.Table,
			TableCount:     item.TableCount,
			RowCount:       item.RowCount,
			DataSizeBytes:  item.DataSizeBytes,
			IndexSizeBytes: item.IndexSizeBytes,
			TotalSizeBytes: item.TotalSizeBytes,
			TotalSizeText:  humanizeBytes(item.TotalSizeBytes),
			CollectedAt:    item.CollectedAt.Format("2006-01-02 15:04:05"),
		})
	}
	return list
}

func findInstanceCapacitySnapshot(items []*DatabaseCapacitySnapshot) *DatabaseCapacitySnapshot {
	for _, item := range items {
		if item != nil && item.ObjectType == DatabaseCapacityObjectInstance {
			return item
		}
	}
	return &DatabaseCapacitySnapshot{}
}

func normalizeCapacityRange(req *DatabaseCapacityTrendRequest) (string, time.Time) {
	value := "7d"
	if req != nil && strings.TrimSpace(req.Range) != "" {
		value = strings.ToLower(strings.TrimSpace(req.Range))
	}
	now := time.Now()
	switch value {
	case "24h", "1d":
		return "24h", now.Add(-24 * time.Hour)
	case "30d":
		return "30d", now.Add(-30 * 24 * time.Hour)
	default:
		return "7d", now.Add(-7 * 24 * time.Hour)
	}
}

func normalizeTopLimit(req *DatabaseCapacityTrendRequest) int {
	if req == nil || req.TopLimit <= 0 {
		return 10
	}
	if req.TopLimit > 50 {
		return 50
	}
	return req.TopLimit
}

func capacityRangeText(value string) string {
	switch value {
	case "24h":
		return "近 24 小时"
	case "30d":
		return "近 30 天"
	default:
		return "近 7 天"
	}
}

func humanizeSignedBytes(size int64) string {
	if size == 0 {
		return "0 B"
	}
	prefix := "+"
	value := size
	if size < 0 {
		prefix = "-"
		value = -size
	}
	return prefix + humanizeBytes(value)
}

func (uc *UseCase) startCapacityAudit(ctx context.Context, item *DatabaseInstance, sqlText string, operator QueryOperator) *DatabaseQueryAudit {
	if uc.auditRepo == nil || item == nil {
		return nil
	}
	audit := &DatabaseQueryAudit{
		InstanceID:     item.ID,
		DatabaseName:   item.ConnectionDatabase,
		OperatorID:     operator.ID,
		OperatorName:   trimText(operator.Username, 100),
		AuditAction:    DatabaseAuditActionCapacityView,
		SQLText:        trimText(sqlText, 20000),
		SQLFingerprint: sqlFingerprint(sqlText),
		SQLType:        "CAPACITY",
		RiskLevel:      DatabaseQueryRiskLow,
		Status:         DatabaseQueryStatusPending,
		ClientIP:       trimText(operator.ClientIP, 64),
	}
	if err := uc.auditRepo.Create(ctx, audit); err != nil {
		return nil
	}
	return audit
}
