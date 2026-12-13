package system

import (
	"context"
	"database/sql"
	"net/http"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/ydcloud-dy/opshub/pkg/mysqlstats"
	"github.com/ydcloud-dy/opshub/pkg/response"
	"gorm.io/gorm"
)

type tableStorageUsage struct {
	Table          string  `json:"table" gorm:"column:table_name"`
	ReusableBytes  uint64  `json:"reusableBytes"`
	DataIndexBytes uint64  `json:"dataIndexBytes"`
	AllocatedBytes *uint64 `json:"allocatedBytes"`
}

type binlogStorageUsage struct {
	Enabled          bool    `json:"enabled"`
	RetentionSeconds uint64  `json:"retentionSeconds"`
	SizeBytes        *uint64 `json:"sizeBytes"`
	FileCount        *int    `json:"fileCount"`
}

func NewStorageUsageHandler(db *gorm.DB) gin.HandlerFunc {
	return func(c *gin.Context) {
		if db == nil || db.Dialector.Name() != "mysql" {
			response.Success(c, gin.H{"supported": false})
			return
		}
		ctx, cancel := context.WithTimeout(c.Request.Context(), 8*time.Second)
		defer cancel()
		var tables []tableStorageUsage
		var binlog *binlogStorageUsage
		pool, err := db.DB()
		if err != nil {
			response.ErrorCode(c, http.StatusServiceUnavailable, "容量统计连接不可用")
			return
		}
		fresh, err := mysqlstats.WithFresh(ctx, pool, func(raw *sql.Conn) error {
			conn := db.Session(&gorm.Session{NewDB: true, Context: ctx})
			conn.Statement.ConnPool = raw
			if err := conn.Raw(`
			SELECT table_name AS table_name, COALESCE(data_length,0) + COALESCE(index_length,0) AS data_index_bytes, COALESCE(data_free,0) AS reusable_bytes
			FROM information_schema.tables WHERE table_schema = DATABASE() AND table_name IN ?`,
				[]string{"sys_operation_log", "nginx_fact_access_logs", "nginx_security_events", "nginx_parse_failure_samples", "nginx_collect_batches", "database_capacity_snapshots", "database_replication_checks", "application_log_checks", "database_query_audits", "database_log_archive_events", "database_mysql_performance_samples", "availability_checks"},
			).Scan(&tables).Error; err != nil {
				return err
			}
			loadAllocatedTableBytes(conn, tables)
			binlog = loadBinlogStorageUsage(conn)
			return nil
		})
		if err != nil {
			response.ErrorCode(c, http.StatusServiceUnavailable, "读取 MySQL 表容量失败")
			return
		}
		response.Success(c, gin.H{
			"supported": true, "collectedAt": time.Now(), "tables": tables, "binlog": binlog, "statisticsCacheBypassed": fresh,
		})
	}
}

func loadAllocatedTableBytes(db *gorm.DB, tables []tableStorageUsage) {
	if len(tables) == 0 {
		return
	}
	paths := make([]string, 0, len(tables))
	for _, table := range tables {
		paths = append(paths, table.Table)
	}
	var allocated []tableStorageUsage
	// ALLOCATED_SIZE is the allocated disk space of the file-per-table tablespace.
	if err := db.Raw(`
		SELECT SUBSTRING_INDEX(name, '/', -1) AS table_name, allocated_size AS allocated_bytes
		FROM information_schema.innodb_tablespaces
		WHERE SUBSTRING_INDEX(name, '/', 1) = DATABASE() AND SUBSTRING_INDEX(name, '/', -1) IN ?`, paths).
		Scan(&allocated).Error; err != nil {
		return
	}
	byTable := make(map[string]*uint64, len(allocated))
	for _, table := range allocated {
		byTable[table.Table] = table.AllocatedBytes
	}
	for i := range tables {
		tables[i].AllocatedBytes = byTable[tables[i].Table]
	}
}

func loadBinlogStorageUsage(db *gorm.DB) *binlogStorageUsage {
	var usage binlogStorageUsage
	if err := db.Raw("SELECT @@GLOBAL.log_bin AS enabled, @@GLOBAL.binlog_expire_logs_seconds AS retention_seconds").
		Scan(&usage).Error; err != nil {
		return nil
	}
	if !usage.Enabled {
		return &usage
	}
	rows, err := db.Raw("SHOW BINARY LOGS").Rows()
	if err != nil {
		return &usage
	}
	defer rows.Close()
	columns, err := rows.Columns()
	if err != nil || len(columns) < 2 {
		return &usage
	}
	var size, total uint64
	values := []interface{}{new(string), &size}
	for range columns[2:] {
		values = append(values, new(sql.RawBytes))
	}
	count := 0
	for rows.Next() {
		if err := rows.Scan(values...); err != nil {
			return &usage
		}
		total += size
		count++
	}
	if rows.Err() == nil {
		usage.SizeBytes = &total
		usage.FileCount = &count
	}
	return &usage
}
