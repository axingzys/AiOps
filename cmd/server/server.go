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

package server

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"os"
	"os/signal"
	"syscall"

	"github.com/spf13/cobra"
	"github.com/spf13/viper"
	"github.com/ydcloud-dy/opshub/cmd/root"
	"github.com/ydcloud-dy/opshub/internal/biz"
	assetmodel "github.com/ydcloud-dy/opshub/internal/biz/asset"
	auditmodel "github.com/ydcloud-dy/opshub/internal/biz/audit"
	databasemodel "github.com/ydcloud-dy/opshub/internal/biz/database"
	mfamodel "github.com/ydcloud-dy/opshub/internal/biz/mfa"
	rbacmodel "github.com/ydcloud-dy/opshub/internal/biz/rbac"
	systemmodel "github.com/ydcloud-dy/opshub/internal/biz/system"
	"github.com/ydcloud-dy/opshub/internal/conf"
	dataPkg "github.com/ydcloud-dy/opshub/internal/data"
	assetdata "github.com/ydcloud-dy/opshub/internal/data/asset"
	databasedata "github.com/ydcloud-dy/opshub/internal/data/database"
	systemdata "github.com/ydcloud-dy/opshub/internal/data/system"
	"github.com/ydcloud-dy/opshub/internal/server"
	"github.com/ydcloud-dy/opshub/internal/service"
	rbacservice "github.com/ydcloud-dy/opshub/internal/service/rbac"
	appLogger "github.com/ydcloud-dy/opshub/pkg/logger"
	"github.com/ydcloud-dy/opshub/plugins/kubernetes/data/models"
	k8smodel "github.com/ydcloud-dy/opshub/plugins/kubernetes/model"
	"go.uber.org/zap"
	"golang.org/x/crypto/bcrypt"
	"gorm.io/gorm"
)

// 全局变量，用于在服务器生命周期内保持连接
var (
	globalData       *dataPkg.Data
	globalRedis      *dataPkg.Redis
	globalHTTPServer *server.HTTPServer
)

var Cmd = &cobra.Command{
	Use:   "server",
	Short: "启动服务",
	Long:  `启动 OpsHub HTTP 服务器`,
	PreRun: func(cmd *cobra.Command, args []string) {
		// 从命令行参数覆盖配置
		if mode := viper.GetString("mode"); mode != "" {
			viper.Set("server.mode", mode)
		}
		if logLevel := viper.GetString("log-level"); logLevel != "" {
			viper.Set("log.level", logLevel)
		}
	},
	Run: func(cmd *cobra.Command, args []string) {
		// 加载配置
		cfg, err := runServer()
		if err != nil {
			fmt.Printf("启动服务失败: %v\n", err)
			os.Exit(1)
		}

		// 等待中断信号
		quit := make(chan os.Signal, 1)
		signal.Notify(quit, syscall.SIGINT, syscall.SIGTERM)
		<-quit

		fmt.Println("\n正在关闭服务...")
		ctx := context.Background()
		if err := stopServer(ctx, cfg); err != nil {
			fmt.Printf("关闭服务失败: %v\n", err)
			os.Exit(1)
		}
		fmt.Println("服务已关闭")
	},
}

func init() {
	root.Cmd.AddCommand(Cmd)
}

func runServer() (*conf.Config, error) {
	// 加载配置
	cfg, err := conf.Load(root.GetConfigFile())
	if err != nil {
		return nil, fmt.Errorf("加载配置失败: %w", err)
	}

	// 初始化日志
	logCfg := &appLogger.Config{
		Level:      cfg.Log.Level,
		Filename:   cfg.Log.Filename,
		MaxSize:    cfg.Log.MaxSize,
		MaxBackups: cfg.Log.MaxBackups,
		MaxAge:     cfg.Log.MaxAge,
		Compress:   cfg.Log.Compress,
		Console:    cfg.Log.Console,
	}
	if err := appLogger.Init(logCfg); err != nil {
		return nil, fmt.Errorf("初始化日志失败: %w", err)
	}
	defer appLogger.Sync()

	appLogger.Info("服务启动中...",
		zap.String("version", "1.0.0"),
		zap.String("mode", cfg.Server.Mode),
	)

	// 初始化数据层
	data, err := dataPkg.NewData(cfg)
	if err != nil {
		return nil, fmt.Errorf("初始化数据层失败: %w", err)
	}
	globalData = data // 保存到全局变量，防止被垃圾回收

	// 初始化Redis
	redis, err := dataPkg.NewRedis(cfg)
	if err != nil {
		return nil, fmt.Errorf("初始化Redis失败: %w", err)
	}
	globalRedis = redis // 保存到全局变量

	// 初始化验证码存储（使用 Redis）
	rbacservice.InitCaptchaStore(redis.Get())

	// 初始化业务层
	biz := biz.NewBiz(data, redis)

	// 初始化服务层
	svc := service.NewService(biz)

	// 自动迁移数据库表
	if err := autoMigrate(data.DB()); err != nil {
		return nil, fmt.Errorf("数据库迁移失败: %w", err)
	}

	// 初始化默认数据
	if err := initDefaultData(data.DB()); err != nil {
		return nil, fmt.Errorf("初始化默认数据失败: %w", err)
	}

	// 初始化HTTP服务器
	httpServer := server.NewHTTPServer(cfg, svc, data.DB(), redis.Get())
	globalHTTPServer = httpServer // 保存到全局变量

	// 启动服务器
	go func() {
		if err := httpServer.Start(); err != nil && err != http.ErrServerClosed {
			appLogger.Fatal("HTTP服务器启动失败", zap.Error(err))
		}
	}()

	// 打印启动信息
	printStartupInfo(cfg)

	return cfg, nil
}

// autoMigrate 自动迁移数据库表
func autoMigrate(db *gorm.DB) error {
	// 自动迁移表结构
	if err := db.AutoMigrate(
		&rbacmodel.SysUser{},
		&rbacmodel.SysRole{},
		&rbacmodel.SysDepartment{},
		&rbacmodel.SysMenu{},
		&rbacmodel.SysUserRole{},
		&rbacmodel.SysRoleMenu{},
		&rbacmodel.SysPosition{},
		&rbacmodel.SysUserPosition{},
		&rbacmodel.SysRoleAssetPermission{},
		&rbacmodel.SysUserAssetPermission{},
		&rbacmodel.SysUserMenu{},
		// 系统配置相关表
		&systemmodel.SysConfig{},
		&systemmodel.SysUserLoginAttempt{},
		// 资产管理相关表
		&assetmodel.Host{},
		&assetmodel.NetworkDevice{},
		&assetmodel.NetworkDeviceMonitor{},
		&assetmodel.NetworkLinkEvent{},
		&assetmodel.NetworkDeviceAlertEvent{},
		&assetmodel.NetworkDeviceVPN{},
		&assetmodel.AssetAgent{},
		&assetmodel.AgentSiteGateway{},
		&assetmodel.AgentSiteGatewayUpgrade{},
		&assetmodel.AgentSiteGatewayUpgradeHistory{},
		&assetmodel.AgentSiteTask{},
		&assetmodel.AgentSitePreflight{},
		&assetmodel.AssetAgentJob{},
		&assetmodel.AgentUpgradeBatch{},
		&assetmodel.AgentUpgradeItem{},
		&assetmodel.AgentOperationLock{},
		&assetmodel.AssetHostInventory{},
		&assetmodel.AssetHostPublicIPHistory{},
		&assetmodel.HostMachineIdentityEvent{},
		&assetmodel.HostInspectionReport{},
		&assetmodel.HostInspectionFinding{},
		&assetmodel.HostInspectionBatch{},
		&assetmodel.HostInspectionBatchItem{},
		&assetmodel.HostInspectionSchedule{},
		&assetmodel.HostInspectionEmailLog{},
		&assetmodel.HostInspectionTemplate{},
		&assetmodel.HostInspectionIssue{},
		&assetmodel.HostInspectionIssueEvent{},
		&assetmodel.HostInspectionIssueOccurrence{},
		&assetmodel.HostInspectionIssueHostState{},
		&assetmodel.HostInspectionRetryLink{},
		&assetmodel.HostInspectionDelivery{},
		&assetmodel.Credential{},
		&assetmodel.CredentialBindingRecord{},
		&assetmodel.CredentialSecretVersion{},
		&assetmodel.CredentialAuditEvent{},
		&assetmodel.AssetGroup{},
		&assetmodel.CloudAccount{},
		&assetmodel.CloudBillRecord{},
		&assetmodel.AmapBillingSource{},
		&assetmodel.AmapBillingSyncLock{},
		&assetmodel.AmapServiceUsageSnapshot{},
		&assetmodel.AliyunBillDetailStage{},
		&assetmodel.AliyunBillOSSSource{},
		&assetmodel.AliyunBillOSSImport{},
		&assetmodel.CloudBillSyncJob{},
		&assetmodel.CloudBillSyncTask{},
		&assetmodel.CloudBillSyncLock{},
		&assetmodel.TerminalSession{},
		&assetmodel.TerminalHostKey{},
		&assetmodel.TerminalCommandEvent{},
		&assetmodel.DesktopSession{},
		&assetmodel.VirtualizationPlatform{},
		&assetmodel.VirtualizationCluster{},
		&assetmodel.VirtualizationHost{},
		&assetmodel.VirtualizationGuest{},
		&assetmodel.VirtualizationGuestBinding{},
		&assetmodel.VirtualizationSyncJob{},
		&assetmodel.VirtualizationPlatformMetric{},
		&assetmodel.VirtualizationClusterMetric{},
		&assetmodel.VirtualizationActionLog{},
		// 数据库管理相关表
		&databasemodel.DatabaseInstance{},
		&databasemodel.DatabaseCatalog{},
		&databasemodel.DatabaseMetadataTask{},
		&databasemodel.DatabaseMetadataLease{},
		&databasemodel.DatabaseInstancePermission{},
		&databasemodel.DatabaseInstanceReplica{},
		&databasemodel.DatabaseReplicationCheck{},
		&databasemodel.DatabaseReplicaIncidentGuide{},
		&databasemodel.DatabaseReplicaAction{},
		&databasemodel.DatabaseSchema{},
		&databasemodel.DatabaseTable{},
		&databasemodel.DatabaseColumn{},
		&databasemodel.DatabaseIndex{},
		&databasemodel.DatabaseTableRelation{},
		&databasemodel.DatabaseRedisKeyspace{},
		&databasemodel.DatabaseRedisKeySample{},
		&databasemodel.DatabaseSyncJob{},
		&databasemodel.DatabaseQueryAudit{},
		&databasemodel.DatabaseBackupTask{},
		&databasemodel.DatabaseBackupRecord{},
		&databasemodel.DatabaseBackupPolicyConfig{},
		&databasemodel.DatabaseBackupChainState{},
		&databasemodel.DatabaseBackupAlertRule{},
		&databasemodel.DatabaseBackupAlertState{},
		&databasemodel.DatabaseBarmanServer{},
		&databasemodel.DatabaseLogArchiveStream{},
		&databasemodel.DatabaseLogArchive{},
		&databasemodel.DatabaseLogArchiveEvent{},
		&databasemodel.DatabaseLogArchiveEventRollup{},
		&databasemodel.DatabaseRestorePlan{},
		&databasemodel.DatabaseStorageProfile{},
		&databasemodel.DatabaseSecretProfile{},
		&databasemodel.DatabaseRestoreRuntimeProfile{},
		&databasemodel.DatabaseInstanceRuntimeManifest{},
		&databasemodel.DatabaseRunnerHost{},
		&databasemodel.DatabaseRunnerToolProfile{},
		&databasemodel.DatabaseRunnerToolOfflinePackage{},
		&databasemodel.DatabaseRunnerJob{},
		&databasemodel.DatabaseOperationLock{},
		&databasemodel.DatabaseProtectionBootstrapJob{},
		&databasemodel.DatabaseRestoreJob{},
		&databasemodel.DatabaseCapacitySnapshot{},
		&databasemodel.InstancePerformanceConfig{},
		&databasemodel.InstancePerformanceSample{},
		&databasemodel.InstancePerformanceMinute{},
		&databasemodel.DatabaseInspectionReport{},
		// Kubernetes 集群相关表
		&models.Cluster{},
		&k8smodel.UserKubeConfig{},
		&k8smodel.K8sUserRoleBinding{},
		// 审计日志相关表
		&auditmodel.SysOperationLog{},
		&auditmodel.SysLoginLog{},
		&auditmodel.SysDataLog{},
		// MFA相关表
		&mfamodel.UserMFA{},
		&mfamodel.MFALog{},
		&mfamodel.TrustedDevice{},
	); err != nil {
		return err
	}
	if err := databasedata.MigrateDatabaseCatalogKeys(db); err != nil {
		return err
	}
	if err := backfillHostMachineTypes(db); err != nil {
		return fmt.Errorf("回填主机资源形态失败: %w", err)
	}
	if err := backfillCredentialMetadata(db); err != nil {
		return fmt.Errorf("回填凭据中心元数据失败: %w", err)
	}
	if err := migratePluginResourceSecretColumns(db); err != nil {
		return fmt.Errorf("迁移插件资源密文字段失败: %w", err)
	}

	if migrated, err := assetdata.RewrapCredentialSecrets(context.Background(), db); err != nil {
		return fmt.Errorf("迁移凭据密文失败: %w", err)
	} else if migrated > 0 {
		appLogger.Info("凭据密文已迁移到活动 keyring", zap.Int("updated_fields", migrated))
	}

	// 为用户表创建虚拟列和唯一索引
	// 问题：MySQL 唯一索引中多个 NULL 值被认为是不同的，无法正确约束
	// 解决：使用虚拟列 is_deleted (0=未删除, 1=已删除) 来创建唯一索引

	// 1. 检查并添加虚拟列 is_deleted
	var columnExists bool
	db.Raw("SELECT COUNT(*) FROM information_schema.COLUMNS WHERE TABLE_SCHEMA = DATABASE() AND TABLE_NAME = 'sys_user' AND COLUMN_NAME = 'is_deleted'").Scan(&columnExists)

	if !columnExists {
		// 虚拟列不存在，添加它
		if err := db.Exec("ALTER TABLE sys_user ADD COLUMN is_deleted TINYINT(1) GENERATED ALWAYS AS (CASE WHEN deleted_at IS NULL THEN 0 ELSE 1 END) STORED").Error; err != nil {
			appLogger.Warn("添加虚拟列失败", zap.Error(err))
		} else {
			appLogger.Info("成功添加虚拟列 is_deleted")
		}
	}

	// 2. 删除旧的索引
	db.Exec("DROP INDEX idx_username_deleted_at ON sys_user")
	db.Exec("DROP INDEX idx_email_deleted_at ON sys_user")
	db.Exec("DROP INDEX idx_username_email_deleted_at ON sys_user")

	// 3. 创建新的唯一索引：用户名 + 邮箱 + is_deleted
	// 这样未删除的记录 (is_deleted=0) 中，username + email 的组合必须唯一
	// 已删除的记录 (is_deleted=1) 不会阻止新记录创建
	if err := db.Exec("CREATE UNIQUE INDEX idx_username_email_is_deleted ON sys_user(username, email, is_deleted)").Error; err != nil {
		appLogger.Warn("创建用户名邮箱唯一索引失败", zap.Error(err))
	} else {
		appLogger.Info("成功创建用户名邮箱联合唯一索引")
	}

	return nil
}

// backfillHostMachineTypes is intentionally idempotent. AutoMigrate adds the
// columns for existing installations, while this fills identities that can be
// determined safely from cloud metadata and active virtualization bindings.
func backfillHostMachineTypes(db *gorm.DB) error {
	if err := db.Model(&assetmodel.Host{}).
		Where("machine_type_source = ? AND machine_type IN ?", assetmodel.HostMachineTypeSourceManual, []string{assetmodel.HostMachineTypePhysical, assetmodel.HostMachineTypeVirtual}).
		Updates(map[string]any{
			"machine_type_locked":      true,
			"machine_type_confidence":  100,
			"machine_type_detected_at": gorm.Expr("COALESCE(machine_type_detected_at, updated_at, NOW())"),
		}).Error; err != nil {
		return err
	}
	if err := db.Model(&assetmodel.Host{}).
		Where("machine_type = ? AND machine_type_source = ?", assetmodel.HostMachineTypeUnknown, assetmodel.HostMachineTypeSourceManual).
		Updates(map[string]any{
			"machine_type_source":     assetmodel.HostMachineTypeSourceUnknown,
			"machine_type_locked":     false,
			"machine_type_confidence": 0,
		}).Error; err != nil {
		return err
	}
	if err := db.Model(&assetmodel.Host{}).
		Where(
			"type = ? AND (machine_type = ? OR machine_type = '' OR machine_type IS NULL) AND (machine_type_source = ? OR machine_type_source = '' OR machine_type_source IS NULL)",
			assetmodel.HostSourceTypeCloud,
			assetmodel.HostMachineTypeUnknown,
			assetmodel.HostMachineTypeSourceUnknown,
		).
		Updates(map[string]any{
			"machine_type":             assetmodel.HostMachineTypeVirtual,
			"machine_type_source":      assetmodel.HostMachineTypeSourceCloud,
			"machine_type_confidence":  80,
			"machine_type_detected_at": gorm.Expr("COALESCE(machine_type_detected_at, updated_at, NOW())"),
		}).Error; err != nil {
		return err
	}

	activeGuestHosts := db.Model(&assetmodel.VirtualizationGuestBinding{}).
		Select("asset_host_id").
		Where("status = ?", "active")
	if err := db.Model(&assetmodel.Host{}).
		Where("id IN (?) AND machine_type_locked = ? AND machine_type <> ?", activeGuestHosts, true, assetmodel.HostMachineTypeVirtual).
		Updates(map[string]any{
			"machine_type_conflict":         true,
			"machine_type_conflict_message": "虚拟化平台识别为虚拟机，但当前人工判定已锁定",
		}).Error; err != nil {
		return err
	}
	return db.Model(&assetmodel.Host{}).
		Where("id IN (?) AND machine_type_locked = ?", activeGuestHosts, false).
		Updates(map[string]any{
			"machine_type":             assetmodel.HostMachineTypeVirtual,
			"machine_type_source":      assetmodel.HostMachineTypeSourceVirtualization,
			"machine_type_confidence":  98,
			"machine_type_detected_at": gorm.Expr("COALESCE(machine_type_detected_at, updated_at, NOW())"),
		}).Error
}

// backfillCredentialMetadata 只根据真实资源引用回填能唯一判断的旧凭据。
// 同时被多个领域或多种目标使用的凭据继续保持 legacy，避免错误自动归类。
func backfillCredentialMetadata(db *gorm.DB) error {
	if !db.Migrator().HasTable(&assetmodel.Credential{}) {
		return nil
	}
	var credentials []*assetmodel.Credential
	if err := db.Where("category = ? OR category = '' OR category IS NULL", assetmodel.CredentialCategoryLegacy).Find(&credentials).Error; err != nil {
		return err
	}
	if len(credentials) == 0 {
		return nil
	}

	hostRefs := make(map[uint]struct{})
	databaseRefs := make(map[uint]map[string]struct{})
	kubernetesRefs := make(map[uint]struct{})
	if db.Migrator().HasTable("hosts") {
		var rows []struct {
			CredentialID           uint
			ManagementCredentialID uint
			DesktopEnabled         bool
			DesktopCredentialID    uint
		}
		if err := db.Table("hosts").Select("credential_id, management_credential_id, desktop_enabled, desktop_credential_id").Where("deleted_at IS NULL").Find(&rows).Error; err != nil {
			return err
		}
		for _, row := range rows {
			ids := []uint{row.CredentialID, row.ManagementCredentialID}
			if row.DesktopEnabled {
				ids = append(ids, row.DesktopCredentialID)
			}
			for _, id := range ids {
				if id > 0 {
					hostRefs[id] = struct{}{}
				}
			}
		}
	}
	if db.Migrator().HasTable("database_runner_hosts") {
		var ids []uint
		if err := db.Table("database_runner_hosts").Where("deleted_at IS NULL AND credential_id <> 0").Pluck("credential_id", &ids).Error; err != nil {
			return err
		}
		for _, id := range ids {
			hostRefs[id] = struct{}{}
		}
	}
	if db.Migrator().HasTable("file_backup_policies") &&
		db.Migrator().HasColumn("file_backup_policies", "source_config_json") {
		var configs []string
		if err := db.Table("file_backup_policies").
			Where("source_config_json IS NOT NULL AND source_config_json <> ''").
			Pluck("source_config_json", &configs).Error; err != nil {
			return err
		}
		for _, raw := range configs {
			var source struct {
				CredentialID uint `json:"credentialId"`
			}
			if json.Unmarshal([]byte(raw), &source) == nil && source.CredentialID > 0 {
				hostRefs[source.CredentialID] = struct{}{}
			}
		}
	}
	if db.Migrator().HasTable("database_instances") {
		var rows []struct {
			CredentialID uint
			DBType       string
		}
		if err := db.Table("database_instances").Select("credential_id, db_type").Where("deleted_at IS NULL AND credential_id <> 0").Find(&rows).Error; err != nil {
			return err
		}
		for _, row := range rows {
			if databaseRefs[row.CredentialID] == nil {
				databaseRefs[row.CredentialID] = make(map[string]struct{})
			}
			databaseRefs[row.CredentialID][row.DBType] = struct{}{}
		}
	}
	if db.Migrator().HasTable("k8s_entry_governance_scans") &&
		db.Migrator().HasColumn("k8s_entry_governance_scans", "credential_id") {
		var ids []uint
		if err := db.Table("k8s_entry_governance_scans").
			Where("credential_id <> 0").
			Distinct("credential_id").
			Pluck("credential_id", &ids).Error; err != nil {
			return err
		}
		for _, id := range ids {
			kubernetesRefs[id] = struct{}{}
		}
	}

	singleTarget := func(values map[string]struct{}) string {
		if len(values) != 1 {
			return "generic"
		}
		for value := range values {
			return value
		}
		return "generic"
	}
	for _, credential := range credentials {
		_, hostUsed := hostRefs[credential.ID]
		databaseTargets := databaseRefs[credential.ID]
		_, kubernetesUsed := kubernetesRefs[credential.ID]
		domainCount := 0
		if hostUsed {
			domainCount++
		}
		if len(databaseTargets) > 0 {
			domainCount++
		}
		if kubernetesUsed {
			domainCount++
		}
		updates := make(map[string]any)
		switch {
		case domainCount == 1 && hostUsed:
			updates["category"] = assetmodel.CredentialCategoryHost
			if credential.Protocol == "winrm" || credential.Protocol == "rdp" {
				updates["target_type"] = "windows"
				updates["auth_method"] = assetmodel.CredentialAuthWindowsPassword
			} else {
				updates["target_type"] = "linux"
				if credential.Type == "key" {
					updates["auth_method"] = assetmodel.CredentialAuthSSHKey
				} else {
					updates["auth_method"] = assetmodel.CredentialAuthPassword
				}
			}
		case domainCount == 1 && len(databaseTargets) > 0:
			target := singleTarget(databaseTargets)
			updates["category"] = assetmodel.CredentialCategoryDatabase
			updates["target_type"] = target
			if target == "redis" {
				updates["auth_method"] = assetmodel.CredentialAuthRedisPassword
			} else {
				updates["auth_method"] = assetmodel.CredentialAuthDBPassword
			}
		case domainCount == 1 && kubernetesUsed:
			updates["category"] = assetmodel.CredentialCategoryPlatform
			updates["target_type"] = "kubernetes"
			// 治理扫描目前通过用户名/密码或令牌接入；保留旧 type 推断，
			// 不在迁移阶段猜测更细的 Kubernetes 认证机制。
			if credential.Type == "key" {
				updates["auth_method"] = assetmodel.CredentialAuthSSHKey
			} else {
				updates["auth_method"] = assetmodel.CredentialAuthPassword
			}
		case domainCount == 0 && (credential.Protocol == "winrm" || credential.Protocol == "rdp"):
			updates["category"] = assetmodel.CredentialCategoryHost
			updates["target_type"] = "windows"
			updates["auth_method"] = assetmodel.CredentialAuthWindowsPassword
		default:
			// 不能唯一判断的凭据保持 legacy。
		}
		if err := db.Model(&assetmodel.Credential{}).Where("id = ?", credential.ID).Updates(updates).Error; err != nil {
			return err
		}
	}
	return nil
}

// initDefaultData 初始化默认数据
func initDefaultData(db *gorm.DB) error {
	if err := removeRetiredFeatureMenus(db); err != nil {
		return fmt.Errorf("清理已移除功能菜单失败: %w", err)
	}
	if err := db.Model(&rbacmodel.SysMenu{}).Where("code = ? AND name = ?", "business-group", "业务分组").
		Update("name", "资产分组管理").Error; err != nil {
		appLogger.Warn("更新资产分组菜单名称失败", zap.Error(err))
	}
	if err := db.Model(&rbacmodel.SysMenu{}).Where("code = ? AND visible <> 0", "asset_permission").
		Update("visible", 0).Error; err != nil {
		appLogger.Warn("隐藏已收口的资产权限配置菜单失败", zap.Error(err))
	}
	// 检查是否已有管理员用户
	var count int64
	db.Model(&rbacmodel.SysUser{}).Where("username = ?", "admin").Count(&count)
	if count > 0 {
		if err := ensureAgentManagementMenu(db); err != nil {
			return fmt.Errorf("迁移 Agent 管理菜单失败: %w", err)
		}
		if err := ensureNetworkDeviceMenu(db); err != nil {
			appLogger.Warn("确保网络设备菜单权限失败", zap.Error(err))
		}
		if err := ensureCredentialManagementMenu(db); err != nil {
			appLogger.Warn("确保凭据中心权限失败", zap.Error(err))
		}
		if err := ensureDatabaseManagementMenu(db); err != nil {
			appLogger.Warn("确保数据库管理菜单失败", zap.Error(err))
		}
		if err := ensureHostInspectionMenu(db); err != nil {
			appLogger.Warn("确保主机巡检菜单失败", zap.Error(err))
		}
		if err := ensureCloudBillingMenu(db); err != nil {
			appLogger.Warn("确保云费用管理失败", zap.Error(err))
		}
		if err := ensureHostGroupManagementPermission(db); err != nil {
			appLogger.Warn("收口资产分组管理权限失败", zap.Error(err))
		}
		return nil // 已存在管理员，无需初始化
	}

	appLogger.Info("开始初始化默认数据...")

	// 创建默认部门
	dept := &rbacmodel.SysDepartment{
		Name:     "总公司",
		Code:     "HQ",
		ParentID: 0,
		Sort:     0,
		Status:   1,
	}
	if err := db.Create(dept).Error; err != nil {
		return fmt.Errorf("创建默认部门失败: %w", err)
	}

	// 创建管理员角色
	adminRole := &rbacmodel.SysRole{
		Name:        "超级管理员",
		Code:        "admin",
		Description: "系统超级管理员，拥有所有权限",
		Sort:        0,
		Status:      1,
	}
	if err := db.Create(adminRole).Error; err != nil {
		return fmt.Errorf("创建管理员角色失败: %w", err)
	}

	// 首次初始化可由部署环境提供管理员密码；已有用户的密码不在启动时修改。
	bootstrapPassword := os.Getenv("OPSHUB_BOOTSTRAP_ADMIN_PASSWORD")
	if bootstrapPassword == "" {
		bootstrapPassword = "123456"
	}
	hashedPassword, err := bcrypt.GenerateFromPassword([]byte(bootstrapPassword), bcrypt.DefaultCost)
	if err != nil {
		return fmt.Errorf("加密密码失败: %w", err)
	}

	adminUser := &rbacmodel.SysUser{
		Username:     "admin",
		Password:     string(hashedPassword),
		RealName:     "系统管理员",
		Email:        "admin@opshub.com",
		Status:       1,
		DepartmentID: dept.ID,
	}
	if err := db.Create(adminUser).Error; err != nil {
		return fmt.Errorf("创建管理员用户失败: %w", err)
	}

	// 为管理员分配角色
	if err := db.Exec("INSERT INTO sys_user_role (user_id, role_id) VALUES (?, ?)",
		adminUser.ID, adminRole.ID).Error; err != nil {
		return fmt.Errorf("分配管理员角色失败: %w", err)
	}

	// 辅助函数：创建菜单并分配权限
	createMenuWithPermission := func(menu *rbacmodel.SysMenu) error {
		if err := db.Create(menu).Error; err != nil {
			return err
		}
		db.Exec("INSERT INTO sys_role_menu (role_id, menu_id) VALUES (?, ?)", adminRole.ID, menu.ID)
		return nil
	}

	// ========== 1. 仪表盘 ==========
	dashboardMenu := &rbacmodel.SysMenu{Name: "仪表盘", Code: "dashboard", Type: 1, ParentID: 0, Path: "/dashboard", Icon: "HomeFilled", Sort: 0, Visible: 1, Status: 1}
	if err := createMenuWithPermission(dashboardMenu); err != nil {
		return fmt.Errorf("创建仪表盘菜单失败: %w", err)
	}

	// ========== 2. 资产管理 ==========
	assetMenu := &rbacmodel.SysMenu{Name: "资产管理", Code: "asset-management", Type: 1, ParentID: 0, Path: "/asset", Icon: "Coin", Sort: 1, Visible: 1, Status: 1}
	if err := createMenuWithPermission(assetMenu); err != nil {
		return fmt.Errorf("创建资产管理菜单失败: %w", err)
	}

	assetSubMenus := []*rbacmodel.SysMenu{
		{Name: "主机管理", Code: "host-management", Type: 2, ParentID: assetMenu.ID, Path: "/asset/hosts", Component: "asset/Hosts", Icon: "Monitor", Sort: 1, Visible: 1, Status: 1},
		{Name: "Agent管理", Code: "asset-agents", Type: 2, ParentID: assetMenu.ID, Path: "/asset/agents", Component: "asset/Agents", Icon: "Connection", Sort: 2, Visible: 1, Status: 1},
		{Name: "凭据中心", Code: "asset:credentials", Type: 2, ParentID: assetMenu.ID, Path: "/asset/credentials", Component: "asset/Credentials", Icon: "Lock", Sort: 3, Visible: 1, Status: 1},
		{Name: "资产分组管理", Code: "business-group", Type: 3, ParentID: assetMenu.ID, Path: "", Component: "", Icon: "Collection", Sort: 4, Visible: 0, Status: 1},
		{Name: "云账号管理", Code: "cloud-accounts", Type: 2, ParentID: assetMenu.ID, Path: "/asset/cloud-accounts", Component: "asset/CloudAccounts", Icon: "Cloudy", Sort: 5, Visible: 1, Status: 1},
		{Name: "费用管理", Code: "asset_cloud_billing", Type: 2, ParentID: assetMenu.ID, Path: "/asset/cloud-billing", Component: "asset/CloudBilling", Icon: "Money", Sort: 10, Visible: 1, Status: 1},
		{Name: "虚拟化平台", Code: "asset_virtualization", Type: 2, ParentID: assetMenu.ID, Path: "/asset/virtualization", Component: "asset/VirtualizationPlatforms", Icon: "DataBoard", Sort: 6, Visible: 1, Status: 1},
		{Name: "数据库管理", Code: "asset_databases", Type: 2, ParentID: assetMenu.ID, Path: "/asset/databases", Component: "asset/DatabaseManagement", Icon: "DataLine", Sort: 7, Visible: 1, Status: 1},
		{Name: "会话审计", Code: "asset_terminal_audit", Type: 2, ParentID: assetMenu.ID, Path: "/asset/terminal-audit", Icon: "View", Sort: 8, Visible: 1, Status: 1},
		{Name: "权限配置", Code: "asset_permission", Type: 2, ParentID: assetMenu.ID, Path: "/asset/permissions", Component: "views/asset/AssetPermission.vue", Icon: "Lock", Sort: 9, Visible: 0, Status: 1},
	}
	for _, menu := range assetSubMenus {
		if err := createMenuWithPermission(menu); err != nil {
			return fmt.Errorf("创建资产管理子菜单失败: %w", err)
		}
	}
	if err := ensureNetworkDeviceMenu(db); err != nil {
		return fmt.Errorf("初始化网络设备菜单失败: %w", err)
	}
	if err := ensureDatabaseManagementMenu(db); err != nil {
		return fmt.Errorf("初始化数据库管理权限失败: %w", err)
	}
	if err := ensureCredentialManagementMenu(db); err != nil {
		return fmt.Errorf("初始化凭据中心权限失败: %w", err)
	}
	if err := ensureHostInspectionMenu(db); err != nil {
		return fmt.Errorf("初始化主机巡检菜单失败: %w", err)
	}
	if err := ensureCloudBillingMenu(db); err != nil {
		return fmt.Errorf("初始化云费用管理菜单失败: %w", err)
	}
	if err := ensureHostGroupManagementPermission(db); err != nil {
		return fmt.Errorf("初始化主机分组管理权限失败: %w", err)
	}

	// ========== 3. 身份认证（暂不开放，如需启用请取消注释） ==========
	// identityMenu := &rbacmodel.SysMenu{Name: "身份认证", Code: "identity", Type: 1, ParentID: 0, Path: "/identity", Icon: "Key", Sort: 2, Visible: 1, Status: 1}
	// if err := createMenuWithPermission(identityMenu); err != nil {
	// 	return fmt.Errorf("创建身份认证菜单失败: %w", err)
	// }
	// identitySubMenus := []*rbacmodel.SysMenu{
	// 	{Name: "身份源管理", Code: "identity_sources", Type: 2, ParentID: identityMenu.ID, Path: "/identity/sources", Component: "identity/IdentitySources", Icon: "User", Sort: 1, Visible: 1, Status: 1},
	// 	{Name: "应用管理", Code: "identity_apps", Type: 2, ParentID: identityMenu.ID, Path: "/identity/apps", Component: "identity/SSOApplications", Icon: "Grid", Sort: 2, Visible: 1, Status: 1},
	// 	{Name: "凭证管理", Code: "identity_credentials", Type: 2, ParentID: identityMenu.ID, Path: "/identity/credentials", Component: "identity/Credentials", Icon: "Lock", Sort: 3, Visible: 1, Status: 1},
	// 	{Name: "访问策略", Code: "identity_permissions", Type: 2, ParentID: identityMenu.ID, Path: "/identity/permissions", Component: "identity/Permissions", Icon: "Key", Sort: 4, Visible: 1, Status: 1},
	// 	{Name: "认证日志", Code: "identity_logs", Type: 2, ParentID: identityMenu.ID, Path: "/identity/logs", Component: "identity/AuthLogs", Icon: "Document", Sort: 5, Visible: 1, Status: 1},
	// 	{Name: "应用门户", Code: "identity_portal", Type: 2, ParentID: identityMenu.ID, Path: "/identity/portal", Component: "identity/Portal", Icon: "Menu", Sort: 6, Visible: 1, Status: 1},
	// }
	// for _, menu := range identitySubMenus {
	// 	if err := createMenuWithPermission(menu); err != nil {
	// 		return fmt.Errorf("创建身份认证子菜单失败: %w", err)
	// 	}
	// }

	// ========== 4. 操作审计 ==========
	auditMenu := &rbacmodel.SysMenu{Name: "操作审计", Code: "audit", Type: 1, ParentID: 0, Path: "/audit", Icon: "Document", Sort: 50, Visible: 1, Status: 1}
	if err := createMenuWithPermission(auditMenu); err != nil {
		return fmt.Errorf("创建操作审计菜单失败: %w", err)
	}

	auditSubMenus := []*rbacmodel.SysMenu{
		{Name: "操作日志", Code: "operation-logs", Type: 2, ParentID: auditMenu.ID, Path: "/audit/operation-logs", Component: "audit/OperationLogs", Icon: "Document", Sort: 1, Visible: 1, Status: 1},
		{Name: "登录日志", Code: "login-logs", Type: 2, ParentID: auditMenu.ID, Path: "/audit/login-logs", Component: "audit/LoginLogs", Icon: "CircleCheck", Sort: 2, Visible: 1, Status: 1},
	}
	for _, menu := range auditSubMenus {
		if err := createMenuWithPermission(menu); err != nil {
			return fmt.Errorf("创建操作审计子菜单失败: %w", err)
		}
	}

	// ========== 5. 插件管理 ==========
	pluginMenu := &rbacmodel.SysMenu{Name: "插件管理", Code: "plugin", Type: 1, ParentID: 0, Path: "/plugin", Icon: "Grid", Sort: 80, Visible: 1, Status: 1}
	if err := createMenuWithPermission(pluginMenu); err != nil {
		return fmt.Errorf("创建插件管理菜单失败: %w", err)
	}

	pluginSubMenus := []*rbacmodel.SysMenu{
		{Name: "插件列表", Code: "plugin-list", Type: 2, ParentID: pluginMenu.ID, Path: "/plugin/list", Component: "plugin/PluginList", Icon: "Grid", Sort: 1, Visible: 1, Status: 1},
		{Name: "插件安装", Code: "plugin-install", Type: 2, ParentID: pluginMenu.ID, Path: "/plugin/install", Component: "plugin/PluginInstall", Icon: "Upload", Sort: 2, Visible: 1, Status: 1},
	}
	for _, menu := range pluginSubMenus {
		if err := createMenuWithPermission(menu); err != nil {
			return fmt.Errorf("创建插件管理子菜单失败: %w", err)
		}
	}

	// ========== 6. 系统管理 ==========
	systemMenu := &rbacmodel.SysMenu{Name: "系统管理", Code: "system", Type: 1, ParentID: 0, Path: "/system", Icon: "Setting", Sort: 100, Visible: 1, Status: 1}
	if err := createMenuWithPermission(systemMenu); err != nil {
		return fmt.Errorf("创建系统管理菜单失败: %w", err)
	}

	systemSubMenus := []*rbacmodel.SysMenu{
		{Name: "用户管理", Code: "users", Type: 2, ParentID: systemMenu.ID, Path: "/users", Component: "system/Users", Icon: "User", Sort: 1, Visible: 1, Status: 1},
		{Name: "角色管理", Code: "roles", Type: 2, ParentID: systemMenu.ID, Path: "/roles", Component: "system/Roles", Icon: "UserFilled", Sort: 2, Visible: 1, Status: 1},
		{Name: "菜单管理", Code: "menus", Type: 2, ParentID: systemMenu.ID, Path: "/menus", Component: "system/Menus", Icon: "Menu", Sort: 3, Visible: 1, Status: 1},
		{Name: "部门信息", Code: "dept-info", Type: 2, ParentID: systemMenu.ID, Path: "/dept-info", Component: "system/DeptInfo", Icon: "OfficeBuilding", Sort: 4, Visible: 1, Status: 1},
		{Name: "岗位信息", Code: "position-info", Type: 2, ParentID: systemMenu.ID, Path: "/position-info", Component: "system/PositionInfo", Icon: "Avatar", Sort: 5, Visible: 1, Status: 1},
		{Name: "系统配置", Code: "system-config", Type: 2, ParentID: systemMenu.ID, Path: "/system-config", Component: "system/SystemConfig", Icon: "Setting", Sort: 6, Visible: 1, Status: 1},
	}
	for _, menu := range systemSubMenus {
		if err := createMenuWithPermission(menu); err != nil {
			return fmt.Errorf("创建系统管理子菜单失败: %w", err)
		}
	}

	appLogger.Info("默认数据初始化完成")
	appLogger.Info("默认管理员账号: admin")

	// 初始化系统默认配置
	configRepo := systemdata.NewConfigRepo(db)
	if err := configRepo.InitDefaultConfigs(context.Background()); err != nil {
		appLogger.Warn("初始化系统配置失败", zap.Error(err))
	} else {
		appLogger.Info("系统默认配置初始化完成")
	}

	return nil
}

func ensureHostGroupManagementPermission(db *gorm.DB) error {
	var hostMenu rbacmodel.SysMenu
	if err := db.Where("code = ?", "host-management").First(&hostMenu).Error; err != nil {
		return nil
	}

	var menu rbacmodel.SysMenu
	err := db.Where("code = ?", "business-group").First(&menu).Error
	if err != nil {
		if err != gorm.ErrRecordNotFound {
			return err
		}
		menu = rbacmodel.SysMenu{
			Name:     "资产分组管理",
			Code:     "business-group",
			Type:     3,
			ParentID: hostMenu.ID,
			Sort:     101,
			Visible:  0,
			Status:   1,
		}
		if err := db.Create(&menu).Error; err != nil {
			return err
		}
	} else if err := db.Model(&menu).Updates(map[string]any{
		"name":      "资产分组管理",
		"type":      3,
		"parent_id": hostMenu.ID,
		"path":      "",
		"component": "",
		"visible":   0,
		"status":    1,
	}).Error; err != nil {
		return err
	}

	var adminRole rbacmodel.SysRole
	if err := db.Where("code = ?", "admin").First(&adminRole).Error; err == nil {
		_ = db.Exec("INSERT INTO sys_role_menu (role_id, menu_id) VALUES (?, ?) ON DUPLICATE KEY UPDATE role_id = role_id", adminRole.ID, menu.ID).Error
	}
	return nil
}

func ensureCredentialManagementMenu(db *gorm.DB) error {
	var assetMenu rbacmodel.SysMenu
	if err := db.Where("code = ?", "asset-management").First(&assetMenu).Error; err != nil {
		return nil
	}

	var menu rbacmodel.SysMenu
	err := db.Where("code = ?", "asset:credentials").First(&menu).Error
	if err != nil {
		if err != gorm.ErrRecordNotFound {
			return err
		}
		menu = rbacmodel.SysMenu{Name: "凭据中心", Code: "asset:credentials", Type: 2, ParentID: assetMenu.ID, Path: "/asset/credentials", Component: "asset/Credentials", Icon: "Lock", Sort: 3, Visible: 1, Status: 1}
		if err := db.Create(&menu).Error; err != nil {
			return err
		}
	} else if err := db.Model(&menu).Updates(map[string]any{
		"name": "凭据中心", "type": 2, "parent_id": assetMenu.ID, "path": "/asset/credentials",
		"component": "asset/Credentials", "icon": "Lock", "sort": 3, "visible": 1, "status": 1,
	}).Error; err != nil {
		return err
	}

	var adminRole rbacmodel.SysRole
	if err := db.Where("code = ?", "admin").First(&adminRole).Error; err != nil {
		return nil
	}
	grantAdmin := func(menuID uint) error {
		return db.Exec("INSERT INTO sys_role_menu (role_id, menu_id) VALUES (?, ?) ON DUPLICATE KEY UPDATE role_id = role_id", adminRole.ID, menuID).Error
	}
	if err := grantAdmin(menu.ID); err != nil {
		return err
	}

	buttons := []rbacmodel.SysMenu{
		{Name: "查看凭据元数据", Code: "credential:view", Type: 3, ParentID: menu.ID, Sort: 301, Visible: 0, Status: 1},
		{Name: "新建凭据", Code: "credential:create", Type: 3, ParentID: menu.ID, Sort: 302, Visible: 0, Status: 1},
		{Name: "编辑凭据元数据", Code: "credential:update", Type: 3, ParentID: menu.ID, Sort: 303, Visible: 0, Status: 1},
		{Name: "轮换凭据秘密", Code: "credential:rotate", Type: 3, ParentID: menu.ID, Sort: 304, Visible: 0, Status: 1},
		{Name: "绑定凭据", Code: "credential:bind", Type: 3, ParentID: menu.ID, Sort: 305, Visible: 0, Status: 1},
		{Name: "验证凭据", Code: "credential:test", Type: 3, ParentID: menu.ID, Sort: 306, Visible: 0, Status: 1},
		{Name: "删除凭据", Code: "credential:delete", Type: 3, ParentID: menu.ID, Sort: 307, Visible: 0, Status: 1},
	}
	for _, definition := range buttons {
		var button rbacmodel.SysMenu
		err := db.Where("code = ?", definition.Code).First(&button).Error
		if err != nil {
			if err != gorm.ErrRecordNotFound {
				return err
			}
			button = definition
			if err := db.Create(&button).Error; err != nil {
				return err
			}
		} else if err := db.Model(&button).Updates(map[string]any{
			"name": definition.Name, "type": definition.Type, "parent_id": menu.ID, "sort": definition.Sort,
			"visible": definition.Visible, "status": definition.Status,
		}).Error; err != nil {
			return err
		}
		if err := grantAdmin(button.ID); err != nil {
			return err
		}
		// 旧版已被授予凭据页访问权的角色仅平滑获得查看和绑定权，
		// 新建、轮换和删除仍需管理员显式授权。
		if definition.Code == "credential:view" || definition.Code == "credential:bind" {
			if err := db.Exec("INSERT INTO sys_role_menu (role_id, menu_id) SELECT role_id, ? FROM sys_role_menu WHERE menu_id = ? ON DUPLICATE KEY UPDATE menu_id = ?", button.ID, menu.ID, button.ID).Error; err != nil {
				return err
			}
		}
	}
	return nil
}

func ensureDatabaseManagementMenu(db *gorm.DB) error {
	var assetMenu rbacmodel.SysMenu
	if err := db.Where("code = ?", "asset-management").First(&assetMenu).Error; err != nil {
		return nil
	}

	var menu rbacmodel.SysMenu
	err := db.Where("code = ?", "asset_databases").First(&menu).Error
	if err != nil {
		if err != gorm.ErrRecordNotFound {
			return err
		}
		menu = rbacmodel.SysMenu{
			Name:      "数据库管理",
			Code:      "asset_databases",
			Type:      2,
			ParentID:  assetMenu.ID,
			Path:      "/asset/databases",
			Component: "asset/DatabaseManagement",
			Icon:      "DataLine",
			Sort:      7,
			Visible:   1,
			Status:    1,
		}
		if err := db.Create(&menu).Error; err != nil {
			return err
		}
	}

	var adminRole rbacmodel.SysRole
	if err := db.Where("code = ?", "admin").First(&adminRole).Error; err != nil {
		return nil
	}
	if err := db.Exec("INSERT INTO sys_role_menu (role_id, menu_id) VALUES (?, ?) ON DUPLICATE KEY UPDATE role_id = role_id", adminRole.ID, menu.ID).Error; err != nil {
		return err
	}

	buttons := []rbacmodel.SysMenu{
		{Name: "查看实例", Code: "database:instance:view", Type: 3, ParentID: menu.ID, Sort: 101, Visible: 0, Status: 1},
		{Name: "新增实例", Code: "database:instance:create", Type: 3, ParentID: menu.ID, Sort: 102, Visible: 0, Status: 1},
		{Name: "编辑实例", Code: "database:instance:update", Type: 3, ParentID: menu.ID, Sort: 103, Visible: 0, Status: 1},
		{Name: "删除实例", Code: "database:instance:delete", Type: 3, ParentID: menu.ID, Sort: 104, Visible: 0, Status: 1},
		{Name: "启停实例", Code: "database:instance:status", Type: 3, ParentID: menu.ID, Sort: 105, Visible: 0, Status: 1},
		{Name: "连接测试", Code: "database:connection:test", Type: 3, ParentID: menu.ID, Sort: 106, Visible: 0, Status: 1},
		{Name: "查看元数据", Code: "database:metadata:view", Type: 3, ParentID: menu.ID, Sort: 107, Visible: 0, Status: 1},
		{Name: "同步元数据", Code: "database:metadata:sync", Type: 3, ParentID: menu.ID, Sort: 108, Visible: 0, Status: 1},
		{Name: "导出元数据", Code: "database:metadata:export", Type: 3, ParentID: menu.ID, Sort: 109, Visible: 0, Status: 1},
		{Name: "执行只读查询", Code: "database:query:execute", Type: 3, ParentID: menu.ID, Sort: 110, Visible: 0, Status: 1},
		{Name: "查看 SQL 历史", Code: "database:query:history:view", Type: 3, ParentID: menu.ID, Sort: 111, Visible: 0, Status: 1},
		{Name: "查看执行计划", Code: "database:query:explain", Type: 3, ParentID: menu.ID, Sort: 112, Visible: 0, Status: 1},
		{Name: "查看写 SQL 执行计划", Code: "database:query:write-explain", Type: 3, ParentID: menu.ID, Sort: 113, Visible: 0, Status: 1},
		{Name: "执行 DDL 结构变更", Code: "database:query:ddl", Type: 3, ParentID: menu.ID, Sort: 114, Visible: 0, Status: 1},
		{Name: "导出查询结果", Code: "database:query:export", Type: 3, ParentID: menu.ID, Sort: 115, Visible: 0, Status: 1},
		{Name: "写操作预检查", Code: "database:query:write", Type: 3, ParentID: menu.ID, Sort: 116, Visible: 0, Status: 1},
		{Name: "查看数据库诊断", Code: "database:diagnosis:view", Type: 3, ParentID: menu.ID, Sort: 117, Visible: 0, Status: 1},
		{Name: "查看数据库拓扑", Code: "database:topology:view", Type: 3, ParentID: menu.ID, Sort: 118, Visible: 0, Status: 1},
		{Name: "查看操作审计", Code: "database:audit:view", Type: 3, ParentID: menu.ID, Sort: 119, Visible: 0, Status: 1},
		{Name: "导出操作审计", Code: "database:audit:export", Type: 3, ParentID: menu.ID, Sort: 120, Visible: 0, Status: 1},
		{Name: "查看容量趋势", Code: "database:capacity:view", Type: 3, ParentID: menu.ID, Sort: 127, Visible: 0, Status: 1},
		{Name: "采集容量快照", Code: "database:capacity:collect", Type: 3, ParentID: menu.ID, Sort: 128, Visible: 0, Status: 1},
		{Name: "查看复制状态", Code: "database:replica:view", Type: 3, ParentID: menu.ID, Sort: 131, Visible: 0, Status: 1},
		{Name: "采集复制状态", Code: "database:replica:check", Type: 3, ParentID: menu.ID, Sort: 132, Visible: 0, Status: 1},
		{Name: "解除复制关系", Code: "database:replica:delete-record", Type: 3, ParentID: menu.ID, Sort: 134, Visible: 0, Status: 1},
	}
	if err := db.Model(&rbacmodel.SysMenu{}).
		Where("code LIKE ? OR code LIKE ? OR code LIKE ? OR code LIKE ?",
			"database:backup:%", "database:restore:%", "database:inspection:%", "database:runner-tool:%").
		Updates(map[string]any{"visible": 0, "status": 0}).Error; err != nil {
		return err
	}
	buttons = append(buttons, retiredDatabaseReplicaPermissions(menu.ID)...)
	for _, item := range buttons {
		var button rbacmodel.SysMenu
		err := db.Where("code = ?", item.Code).First(&button).Error
		if err != nil {
			if err != gorm.ErrRecordNotFound {
				return err
			}
			button = item
			if err := db.Create(&button).Error; err != nil {
				return err
			}
			// SysMenu has database defaults for these fields, so explicitly persist
			// zero values as well (retired permissions must stay disabled).
			if err := db.Model(&button).Updates(map[string]interface{}{
				"visible": item.Visible,
				"status":  item.Status,
			}).Error; err != nil {
				return err
			}
		} else {
			if err := db.Model(&button).Updates(map[string]interface{}{
				"name":      item.Name,
				"type":      item.Type,
				"parent_id": item.ParentID,
				"sort":      item.Sort,
				"visible":   item.Visible,
				"status":    item.Status,
			}).Error; err != nil {
				return err
			}
		}
		if err := db.Exec("INSERT INTO sys_role_menu (role_id, menu_id) VALUES (?, ?) ON DUPLICATE KEY UPDATE role_id = role_id", adminRole.ID, button.ID).Error; err != nil {
			return err
		}
	}
	return nil
}

func retiredDatabaseReplicaPermissions(parentID uint) []rbacmodel.SysMenu {
	return []rbacmodel.SysMenu{
		{Name: "已退役：副本事故指引", Code: "database:replica:incident-guide", Type: 3, ParentID: parentID, Sort: 133, Visible: 0, Status: 0},
		{Name: "已退役：暂停副本 Apply", Code: "database:replica:pause-apply", Type: 3, ParentID: parentID, Sort: 135, Visible: 0, Status: 0},
		{Name: "已退役：恢复副本 Apply", Code: "database:replica:resume-apply", Type: 3, ParentID: parentID, Sort: 136, Visible: 0, Status: 0},
	}
}

func ensureCloudBillingMenu(db *gorm.DB) error {
	var assetMenu rbacmodel.SysMenu
	if err := db.Where("code = ?", "asset-management").First(&assetMenu).Error; err != nil {
		return nil
	}

	menuDefinition := rbacmodel.SysMenu{
		Name:      "费用管理",
		Code:      "asset_cloud_billing",
		Type:      2,
		ParentID:  assetMenu.ID,
		Path:      "/asset/cloud-billing",
		Component: "asset/CloudBilling",
		Icon:      "Money",
		Sort:      10,
		Visible:   1,
		Status:    1,
	}
	var menu rbacmodel.SysMenu
	err := db.Where("code = ?", menuDefinition.Code).First(&menu).Error
	if err != nil {
		if err != gorm.ErrRecordNotFound {
			return err
		}
		menu = menuDefinition
		if err := db.Create(&menu).Error; err != nil {
			return err
		}
	} else {
		if err := db.Model(&menu).Updates(map[string]interface{}{
			"name":      menuDefinition.Name,
			"type":      menuDefinition.Type,
			"parent_id": menuDefinition.ParentID,
			"path":      menuDefinition.Path,
			"component": menuDefinition.Component,
			"icon":      menuDefinition.Icon,
			"sort":      menuDefinition.Sort,
			"visible":   menuDefinition.Visible,
			"status":    menuDefinition.Status,
		}).Error; err != nil {
			return err
		}
	}

	var adminRole rbacmodel.SysRole
	if err := db.Where("code = ?", "admin").First(&adminRole).Error; err != nil {
		return nil
	}
	grantAdmin := func(menuID uint) error {
		return db.Exec("INSERT INTO sys_role_menu (role_id, menu_id) VALUES (?, ?) ON DUPLICATE KEY UPDATE role_id = role_id", adminRole.ID, menuID).Error
	}
	if err := grantAdmin(menu.ID); err != nil {
		return err
	}

	buttons := []rbacmodel.SysMenu{
		{Name: "查看费用", Code: "asset:billing:view", Type: 3, ParentID: menu.ID, Sort: 1001, Visible: 0, Status: 1},
		{Name: "同步费用", Code: "asset:billing:sync", Type: 3, ParentID: menu.ID, Sort: 1002, Visible: 0, Status: 1},
		{Name: "导出费用", Code: "asset:billing:export", Type: 3, ParentID: menu.ID, Sort: 1003, Visible: 0, Status: 1},
		{Name: "管理费用数据源", Code: "asset:billing:source", Type: 3, ParentID: menu.ID, Sort: 1005, Visible: 0, Status: 1},
	}
	for _, definition := range buttons {
		var button rbacmodel.SysMenu
		err := db.Where("code = ?", definition.Code).First(&button).Error
		if err != nil {
			if err != gorm.ErrRecordNotFound {
				return err
			}
			button = definition
			if err := db.Create(&button).Error; err != nil {
				return err
			}
		} else {
			if err := db.Model(&button).Updates(map[string]interface{}{
				"name":      definition.Name,
				"type":      definition.Type,
				"parent_id": definition.ParentID,
				"sort":      definition.Sort,
				"visible":   definition.Visible,
				"status":    definition.Status,
			}).Error; err != nil {
				return err
			}
		}
		if err := grantAdmin(button.ID); err != nil {
			return err
		}
	}
	return nil
}

func ensureHostInspectionMenu(db *gorm.DB) error {
	var assetMenu rbacmodel.SysMenu
	if err := db.Where("code = ?", "asset-management").First(&assetMenu).Error; err != nil {
		return nil
	}

	var menu rbacmodel.SysMenu
	err := db.Where("code = ?", "asset_host_inspections").First(&menu).Error
	if err != nil {
		if err != gorm.ErrRecordNotFound {
			return err
		}
		menu = rbacmodel.SysMenu{
			Name:      "主机巡检",
			Code:      "asset_host_inspections",
			Type:      2,
			ParentID:  assetMenu.ID,
			Path:      "/asset/host-inspections",
			Component: "asset/host-inspection/ReportList",
			Icon:      "DocumentChecked",
			Sort:      2,
			Visible:   1,
			Status:    1,
		}
		if err := db.Create(&menu).Error; err != nil {
			return err
		}
	} else {
		if err := db.Model(&menu).Updates(map[string]interface{}{
			"name":      "主机巡检",
			"type":      2,
			"parent_id": assetMenu.ID,
			"path":      "/asset/host-inspections",
			"component": "asset/host-inspection/ReportList",
			"icon":      "DocumentChecked",
			"sort":      2,
			"visible":   1,
			"status":    1,
		}).Error; err != nil {
			return err
		}
	}

	var adminRole rbacmodel.SysRole
	if err := db.Where("code = ?", "admin").First(&adminRole).Error; err != nil {
		return nil
	}
	return db.Exec("INSERT INTO sys_role_menu (role_id, menu_id) VALUES (?, ?) ON DUPLICATE KEY UPDATE role_id = role_id", adminRole.ID, menu.ID).Error
}

func stopServer(ctx context.Context, cfg *conf.Config) error {
	appLogger.Info("服务正在关闭...")

	// 停止HTTP服务器
	if globalHTTPServer != nil {
		if err := globalHTTPServer.Stop(ctx); err != nil {
			appLogger.Error("停止HTTP服务器失败", zap.Error(err))
		}
	}

	// 关闭数据库连接
	if globalData != nil {
		if err := globalData.Close(); err != nil {
			appLogger.Error("关闭数据库连接失败", zap.Error(err))
		}
	}

	// 关闭Redis连接
	if globalRedis != nil {
		if err := globalRedis.Close(); err != nil {
			appLogger.Error("关闭Redis连接失败", zap.Error(err))
		}
	}

	return nil
}

func printStartupInfo(cfg *conf.Config) {
	addr := fmt.Sprintf("%s:%d", "0.0.0.0", cfg.Server.HttpPort)

	fmt.Println()
	fmt.Println("========================================")
	fmt.Println("       OpsHub 运维管理平台启动成功")
	fmt.Println("========================================")
	fmt.Printf("版本:     1.0.0\n")
	fmt.Printf("模式:     %s\n", cfg.Server.Mode)
	fmt.Printf("监听地址: http://%s\n", addr)
	fmt.Printf("健康检查: http://%s/health\n", addr)
	fmt.Printf("API文档:  http://%s/swagger/index.html\n", addr)
	fmt.Println("========================================")
	fmt.Println()
}
