package database

import (
	"context"
	"encoding/json"
	"fmt"
	"net"
	"net/url"
	"regexp"
	"strings"
	"time"

	"github.com/jackc/pgx/v5/pgconn"
)

var postgresBarmanWizardNameCleaner = regexp.MustCompile(`[^A-Za-z0-9_.:-]+`)

type DatabasePostgresBarmanPITRWizardRequest struct {
	InstanceID               uint   `json:"instanceId" binding:"required"`
	RunnerHostID             uint   `json:"runnerHostId" binding:"required"`
	ReuseBarmanServerID      uint   `json:"reuseBarmanServerId"`
	Name                     string `json:"name" binding:"omitempty,max=120"`
	BarmanServerName         string `json:"barmanServerName" binding:"omitempty,max=120"`
	BarmanHome               string `json:"barmanHome" binding:"omitempty,max=500"`
	ConfigPath               string `json:"configPath" binding:"omitempty,max=500"`
	RetentionPolicy          string `json:"retentionPolicy" binding:"omitempty,max=255"`
	BackupMethod             string `json:"backupMethod" binding:"omitempty,max=60"`
	StreamingArchiverEnabled *bool  `json:"streamingArchiverEnabled"`
	ArchiverEnabled          *bool  `json:"archiverEnabled"`
	SlotName                 string `json:"slotName" binding:"omitempty,max=120"`
	ConfigJSON               string `json:"configJson" binding:"omitempty,max=4000"`
	RunCheckNow              *bool  `json:"runCheckNow"`
	SyncCatalogNow           *bool  `json:"syncCatalogNow"`
	SyncWALNow               *bool  `json:"syncWalNow"`
	RunInitialBackupNow      *bool  `json:"runInitialBackupNow"`
	RepairMode               bool   `json:"repairMode"`
}

type DatabasePostgresBarmanPITRWizardResult struct {
	TemplateKey      string                               `json:"templateKey"`
	TemplateName     string                               `json:"templateName"`
	InstanceID       uint                                 `json:"instanceId"`
	InstanceName     string                               `json:"instanceName"`
	Engine           string                               `json:"engine"`
	EngineText       string                               `json:"engineText"`
	Version          string                               `json:"version"`
	RunnerHostID     uint                                 `json:"runnerHostId"`
	RunnerHostName   string                               `json:"runnerHostName"`
	BarmanServerName string                               `json:"barmanServerName"`
	CanApply         bool                                 `json:"canApply"`
	BlockingReasons  []string                             `json:"blockingReasons"`
	Warnings         []string                             `json:"warnings"`
	Messages         []string                             `json:"messages"`
	ReadinessChecks  []DatabaseProtectionReadinessCheckVO `json:"readinessChecks"`
	Actions          []DatabaseProtectionWizardActionVO   `json:"actions"`
	BarmanServer     *DatabaseBarmanServerVO              `json:"barmanServer,omitempty"`
	LogArchiveStream *DatabaseLogArchiveStreamVO          `json:"logArchiveStream,omitempty"`
	CheckJob         *DatabaseRunnerJobVO                 `json:"checkJob,omitempty"`
	CatalogSyncJob   *DatabaseRunnerJobVO                 `json:"catalogSyncJob,omitempty"`
	WALSyncJob       *DatabaseRunnerJobVO                 `json:"walSyncJob,omitempty"`
	InitialBackupJob *DatabaseRunnerJobVO                 `json:"initialBackupJob,omitempty"`
	Profile          *DatabaseProtectionProfileVO         `json:"profile,omitempty"`
}

type postgresBarmanPITRWizardResolved struct {
	Req                 *DatabasePostgresBarmanPITRWizardRequest
	Instance            *DatabaseInstance
	Runner              *DatabaseRunnerHost
	ExistingServer      *DatabaseBarmanServer
	ExistingStream      *DatabaseLogArchiveStream
	Name                string
	BarmanServerName    string
	RunCheckNow         bool
	SyncCatalogNow      bool
	SyncWALNow          bool
	RunInitialBackupNow bool
	BlockingReasons     []string
	Warnings            []string
	ReadinessChecks     []DatabaseProtectionReadinessCheckVO
	Actions             []DatabaseProtectionWizardActionVO
}

func (uc *UseCase) PreviewPostgresBarmanPITRWizard(ctx context.Context, req *DatabasePostgresBarmanPITRWizardRequest) (*DatabasePostgresBarmanPITRWizardResult, error) {
	resolved, err := uc.resolvePostgresBarmanPITRWizard(ctx, req)
	if err != nil {
		return nil, err
	}
	return uc.postgresBarmanPITRWizardResult(ctx, resolved, nil, nil, nil, nil, nil, nil), nil
}

func (uc *UseCase) ApplyPostgresBarmanPITRWizard(ctx context.Context, req *DatabasePostgresBarmanPITRWizardRequest, operator QueryOperator) (*DatabasePostgresBarmanPITRWizardResult, error) {
	resolved, err := uc.resolvePostgresBarmanPITRWizard(ctx, req)
	if err != nil {
		return nil, err
	}
	if len(resolved.BlockingReasons) > 0 {
		return nil, fmt.Errorf("PostgreSQL Barman 保护向导预校验未通过: %s", strings.Join(resolved.BlockingReasons, "；"))
	}
	serverVO, err := uc.applyPostgresBarmanWizardServer(ctx, resolved)
	if err != nil {
		return nil, err
	}
	serverID := serverVO.ID
	var checkJob, catalogJob, walJob, backupJob *DatabaseRunnerJobVO
	if resolved.RunCheckNow {
		if job, jobErr := uc.CheckBarmanServer(ctx, serverID, operator); jobErr != nil {
			resolved.Warnings = append(resolved.Warnings, "Barman check 下发失败: "+jobErr.Error())
		} else {
			checkJob = job
			resolved.Actions = append(resolved.Actions, wizardAction(DatabaseProtectionWizardActionRun, "barman_server", serverID, resolved.Name, DatabaseProtectionWizardStatusDone, "已下发 Barman check Runner Job", false))
		}
	}
	if resolved.SyncCatalogNow {
		if job, jobErr := uc.SyncBarmanCatalog(ctx, serverID, operator); jobErr != nil {
			resolved.Warnings = append(resolved.Warnings, "Barman catalog 同步下发失败: "+jobErr.Error())
		} else {
			catalogJob = job
			resolved.Actions = append(resolved.Actions, wizardAction(DatabaseProtectionWizardActionRun, "barman_catalog", serverID, resolved.Name, DatabaseProtectionWizardStatusDone, "已下发 Barman catalog sync Runner Job", false))
		}
	}
	var streamVO *DatabaseLogArchiveStreamVO
	if resolved.SyncWALNow {
		if job, jobErr := uc.SyncBarmanWAL(ctx, serverID, operator); jobErr != nil {
			resolved.Warnings = append(resolved.Warnings, "Barman WAL 同步下发失败: "+jobErr.Error())
		} else {
			walJob = job
			resolved.Actions = append(resolved.Actions, wizardAction(DatabaseProtectionWizardActionRun, "wal_archive_stream", 0, resolved.BarmanServerName, DatabaseProtectionWizardStatusDone, "已下发 Barman WAL sync Runner Job", false))
			if stream := uc.findPostgresBarmanWizardStream(ctx, resolved.Instance.ID, serverID); stream != nil {
				streamVO = uc.toLogArchiveStreamVO(ctx, stream)
			}
		}
	}
	if streamVO == nil {
		if stream := uc.findPostgresBarmanWizardStream(ctx, resolved.Instance.ID, serverID); stream != nil {
			streamVO = uc.toLogArchiveStreamVO(ctx, stream)
		}
	}
	if resolved.RunInitialBackupNow {
		if job, jobErr := uc.BackupBarmanServer(ctx, serverID, operator); jobErr != nil {
			resolved.Warnings = append(resolved.Warnings, "Barman backup 下发失败: "+jobErr.Error())
		} else {
			backupJob = job
			resolved.Actions = append(resolved.Actions, wizardAction(DatabaseProtectionWizardActionRun, "barman_backup", serverID, resolved.Name, DatabaseProtectionWizardStatusDone, "已下发 Barman cluster 级 backup Runner Job", false))
		}
	}
	result := uc.postgresBarmanPITRWizardResult(ctx, resolved, serverVO, streamVO, checkJob, catalogJob, walJob, backupJob)
	result.Profile, _ = uc.GetProtectionProfile(ctx, fmt.Sprintf("%s%d", protectionProfileIDPrefix, resolved.Instance.ID))
	return result, nil
}

func (uc *UseCase) resolvePostgresBarmanPITRWizard(ctx context.Context, req *DatabasePostgresBarmanPITRWizardRequest) (*postgresBarmanPITRWizardResolved, error) {
	if req == nil || req.InstanceID == 0 {
		return nil, fmt.Errorf("请选择 PostgreSQL 实例")
	}
	if uc.instanceRepo == nil || uc.runnerHostRepo == nil || uc.barmanServerRepo == nil {
		return nil, fmt.Errorf("PostgreSQL Barman 向导依赖仓库未配置")
	}
	instance, err := uc.instanceRepo.GetByID(ctx, req.InstanceID)
	if err != nil || instance == nil {
		return nil, fmt.Errorf("PostgreSQL 实例不存在")
	}
	if normalizeDBType(instance.DBType) != DBTypePostgreSQL {
		return nil, fmt.Errorf("PostgreSQL Barman 向导不支持 %s", DBTypeText(instance.DBType))
	}
	runner, err := uc.runnerHostRepo.GetByID(ctx, req.RunnerHostID)
	if err != nil || runner == nil {
		return nil, fmt.Errorf("Runner 主机不存在")
	}
	resolved := &postgresBarmanPITRWizardResolved{
		Req:                 req,
		Instance:            instance,
		Runner:              runner,
		Name:                postgresBarmanWizardDisplayName(req, instance),
		BarmanServerName:    postgresBarmanWizardServerName(req, instance),
		RunCheckNow:         boolDefault(req.RunCheckNow, true),
		SyncCatalogNow:      boolDefault(req.SyncCatalogNow, true),
		SyncWALNow:          boolDefault(req.SyncWALNow, req.RepairMode),
		RunInitialBackupNow: boolDefault(req.RunInitialBackupNow, false),
		BlockingReasons:     []string{},
		Warnings:            []string{},
		ReadinessChecks:     []DatabaseProtectionReadinessCheckVO{},
		Actions:             []DatabaseProtectionWizardActionVO{},
	}
	if err := validateBackupStorageConfigSafe(req.ConfigJSON); err != nil {
		resolved.BlockingReasons = append(resolved.BlockingReasons, err.Error())
	}
	if !barmanServerNamePattern.MatchString(resolved.BarmanServerName) {
		resolved.BlockingReasons = append(resolved.BlockingReasons, "Barman server name 只能包含字母、数字、下划线、点、冒号和短横线")
	}
	resolved.ExistingServer = uc.findPostgresBarmanWizardServer(ctx, req)
	if resolved.ExistingServer == nil {
		resolved.Actions = append(resolved.Actions, wizardAction(DatabaseProtectionWizardActionCreate, "barman_server", 0, resolved.Name, DatabaseProtectionWizardStatusPlanned, "登记 PostgreSQL Barman Server", false))
	} else {
		resolved.Actions = append(resolved.Actions, wizardAction(DatabaseProtectionWizardActionUpdate, "barman_server", resolved.ExistingServer.ID, resolved.ExistingServer.Name, DatabaseProtectionWizardStatusPlanned, "复用并更新 Barman Server 配置", false))
		if resolved.ExistingServer.Status == DatabaseBarmanServerStatusFailed {
			resolved.Warnings = append(resolved.Warnings, "已有 Barman Server 当前为失败状态，建议先执行 check")
		}
	}
	if resolved.RunCheckNow {
		resolved.Actions = append(resolved.Actions, wizardAction(DatabaseProtectionWizardActionRun, "barman_check", idFromBarmanServer(resolved.ExistingServer), resolved.Name, DatabaseProtectionWizardStatusPlanned, "执行 Barman check", false))
	}
	if resolved.SyncCatalogNow {
		resolved.Actions = append(resolved.Actions, wizardAction(DatabaseProtectionWizardActionRun, "barman_catalog", idFromBarmanServer(resolved.ExistingServer), resolved.Name, DatabaseProtectionWizardStatusPlanned, "同步 Barman catalog 到备份记录", false))
	}
	if resolved.SyncWALNow {
		resolved.ExistingStream = uc.findPostgresBarmanWizardStream(ctx, instance.ID, idFromBarmanServer(resolved.ExistingServer))
		action := DatabaseProtectionWizardActionCreate
		message := "创建或复用 WAL 归档流并同步 WAL 状态"
		streamID := uint(0)
		if resolved.ExistingStream != nil {
			action = DatabaseProtectionWizardActionReuse
			streamID = resolved.ExistingStream.ID
			message = "复用 WAL 归档流并同步 WAL 状态"
		}
		resolved.Actions = append(resolved.Actions, wizardAction(action, "wal_archive_stream", streamID, resolved.BarmanServerName, DatabaseProtectionWizardStatusPlanned, message, false))
	} else if !resolved.RunInitialBackupNow {
		resolved.Warnings = append(resolved.Warnings, "WAL 同步默认等首次 Barman full backup 后执行，避免无 base backup 时误报 missing_wal")
	}
	if resolved.RunInitialBackupNow {
		resolved.Actions = append(resolved.Actions, wizardAction(DatabaseProtectionWizardActionRun, "barman_backup", idFromBarmanServer(resolved.ExistingServer), resolved.Name, DatabaseProtectionWizardStatusPlanned, "立即下发一次 Barman cluster 级 full backup", false))
	}
	uc.populatePostgresBarmanReadiness(ctx, resolved)
	return resolved, nil
}

func (uc *UseCase) applyPostgresBarmanWizardServer(ctx context.Context, resolved *postgresBarmanPITRWizardResolved) (*DatabaseBarmanServerVO, error) {
	req := resolved.Req
	payload := &DatabaseBarmanServerRequest{
		SourceInstanceID:         resolved.Instance.ID,
		RunnerHostID:             resolved.Runner.ID,
		Name:                     resolved.Name,
		BarmanServerName:         resolved.BarmanServerName,
		BarmanHome:               strings.TrimSpace(req.BarmanHome),
		ConfigPath:               strings.TrimSpace(req.ConfigPath),
		RetentionPolicy:          strings.TrimSpace(req.RetentionPolicy),
		BackupMethod:             strings.TrimSpace(req.BackupMethod),
		StreamingArchiverEnabled: boolDefault(req.StreamingArchiverEnabled, true),
		ArchiverEnabled:          boolDefault(req.ArchiverEnabled, false),
		SlotName:                 strings.TrimSpace(req.SlotName),
		Status:                   DatabaseBarmanServerStatusPending,
		ConfigJSON:               strings.TrimSpace(req.ConfigJSON),
	}
	if resolved.ExistingServer == nil {
		return uc.CreateBarmanServer(ctx, payload)
	}
	payload.Status = resolved.ExistingServer.Status
	return uc.UpdateBarmanServer(ctx, resolved.ExistingServer.ID, payload)
}

func (uc *UseCase) postgresBarmanRunnerToolBlockers(ctx context.Context, runnerHostID uint) []string {
	if uc == nil || runnerHostID == 0 || uc.runnerToolProfileRepo == nil {
		return nil
	}
	profile, err := uc.runnerToolProfileRepo.GetByRunnerHostID(ctx, runnerHostID)
	if err != nil || profile == nil {
		return []string{"Runner 尚未完成工具巡检，请先执行 Runner 工具巡检并安装 PostgreSQL Barman / pg_basebackup"}
	}
	var manifest struct {
		Tools map[string]RunnerToolInfo `json:"tools"`
	}
	_ = json.Unmarshal([]byte(profile.ToolManifestJSON), &manifest)
	installed := func(name string) bool {
		tool, ok := manifest.Tools[name]
		return ok && tool.Installed
	}
	missing := make([]string, 0, 4)
	for _, tool := range []string{"barman", "psql", "pg_basebackup", "pg_receivewal"} {
		if !installed(tool) {
			missing = append(missing, tool)
		}
	}
	if len(missing) > 0 {
		return []string{fmt.Sprintf("Runner 缺少 %s，请先安装 PostgreSQL Barman / pg_basebackup 并重新巡检", strings.Join(missing, " / "))}
	}
	return nil
}

func (uc *UseCase) populatePostgresBarmanReadiness(ctx context.Context, resolved *postgresBarmanPITRWizardResolved) {
	if resolved == nil || resolved.Instance == nil || resolved.Runner == nil {
		return
	}
	instance := resolved.Instance
	runner := resolved.Runner
	if strings.TrimSpace(instance.Status) != "" && instance.Status != "enabled" {
		resolved.addReadinessCheck("instance_status", "实例状态", DatabaseProtectionReadinessFailed, fmt.Sprintf("数据库实例 %s 当前状态为 %s，不能修复 WAL 链路；请先启用实例或清理残留资产", instance.Name, instance.Status), "enable_instance", true)
	} else {
		resolved.addReadinessCheck("instance_status", "实例状态", DatabaseProtectionReadinessPassed, "数据库实例已启用", "inspect_source", false)
	}
	uc.addPostgresBarmanSourceReadiness(ctx, resolved)
	if err := validateBarmanRunnerHost(runner); err != nil {
		resolved.addReadinessCheck("runner_status", "Runner 状态", DatabaseProtectionReadinessFailed, err.Error(), "repair_runner", true)
	} else if runner.Status != DatabaseRunnerHostStatusOnline {
		resolved.addReadinessCheck("runner_status", "Runner 状态", DatabaseProtectionReadinessWarning, "Runner 主机未确认在线，修复任务下发后需要等待 Agent/SSH Runner 可执行", "repair_runner", false)
	} else {
		resolved.addReadinessCheck("runner_status", "Runner 状态", DatabaseProtectionReadinessPassed, "Runner 在线，可执行 Barman check/catalog/WAL sync", "run_barman_check", false)
	}
	if missing := uc.postgresBarmanMissingRunnerTools(ctx, runner.ID); len(missing) > 0 {
		resolved.addReadinessCheck("runner_tools", "Runner 工具", DatabaseProtectionReadinessFailed, fmt.Sprintf("Runner 缺少 %s，请先安装 PostgreSQL Barman / pg_basebackup 并重新巡检", strings.Join(missing, " / ")), "install_barman_tools", true)
	} else {
		resolved.addReadinessCheck("runner_tools", "Runner 工具", DatabaseProtectionReadinessPassed, "Runner 已具备 barman / psql / pg_basebackup / pg_receivewal", "inspect_runner_tools", false)
	}
	uc.addPostgresBarmanServerReadiness(ctx, resolved)
	uc.addPostgresBarmanWALReadiness(ctx, resolved)
}

func (uc *UseCase) addPostgresBarmanSourceReadiness(ctx context.Context, resolved *postgresBarmanPITRWizardResolved) {
	if resolved == nil || resolved.Instance == nil {
		return
	}
	if uc.credentialResolver == nil {
		resolved.addReadinessCheck("source_credential", "源库凭据", DatabaseProtectionReadinessFailed, "连接凭据解析器未配置，无法检测 PostgreSQL WAL 能力", "configure_credential", true)
		return
	}
	credential, err := uc.credentialResolver(ctx, resolved.Instance.CredentialID)
	if err != nil || credential == nil {
		resolved.addReadinessCheck("source_credential", "源库凭据", DatabaseProtectionReadinessFailed, fmt.Sprintf("源库凭据不存在或已删除（credential_id=%d）", resolved.Instance.CredentialID), "configure_credential", true)
		return
	}
	resolved.addReadinessCheck("source_credential", "源库凭据", DatabaseProtectionReadinessPassed, "源库凭据可解析", "inspect_source", false)
	db, err := openPostgreSQLDB(resolved.Instance, credential)
	if err != nil {
		resolved.addReadinessCheck("source_connection", "源库连接", DatabaseProtectionReadinessFailed, "连接 PostgreSQL 源库失败: "+err.Error(), "test_instance_connection", true)
		return
	}
	defer db.Close()
	queryCtx, cancel := context.WithTimeout(ctx, 8*time.Second)
	defer cancel()
	if err := db.PingContext(queryCtx); err != nil {
		resolved.addReadinessCheck("source_connection", "源库连接", DatabaseProtectionReadinessFailed, "连接 PostgreSQL 源库失败: "+err.Error(), "test_instance_connection", true)
		return
	}
	resolved.addReadinessCheck("source_connection", "源库连接", DatabaseProtectionReadinessPassed, "源库连接可用，开始检测 WAL 设置", "inspect_source", false)
	replicationSystemID, replicationErr := postgresBarmanProbeReplicationConnection(queryCtx, resolved.Instance, credential)
	if replicationErr != nil {
		resolved.addReadinessCheck("replication_connection", "replication 连接", DatabaseProtectionReadinessFailed, "Barman replication 连接失败: "+replicationErr.Error(), "grant_replication_or_pg_hba", true)
	} else {
		resolved.addReadinessCheck("replication_connection", "replication 连接", DatabaseProtectionReadinessPassed, "replication 连接可用，IDENTIFY_SYSTEM="+replicationSystemID, "inspect_source", false)
	}
	walLevel := strings.ToLower(strings.TrimSpace(firstNonEmptyQueryValue(queryCtx, db, "SHOW wal_level")))
	if walLevel == "" {
		resolved.addReadinessCheck("wal_level", "wal_level", DatabaseProtectionReadinessWarning, "无法读取 wal_level，请确认账号具备读取系统参数权限", "inspect_source", false)
	} else if walLevel == "minimal" {
		resolved.addReadinessCheck("wal_level", "wal_level", DatabaseProtectionReadinessFailed, "源库 wal_level=minimal，无法支撑 WAL 归档和 PITR；请调整为 replica 或 logical 后重启 PostgreSQL", "set_wal_level_replica", true)
	} else {
		resolved.addReadinessCheck("wal_level", "wal_level", DatabaseProtectionReadinessPassed, fmt.Sprintf("wal_level=%s", walLevel), "inspect_source", false)
	}
	archiveMode := strings.ToLower(strings.TrimSpace(firstNonEmptyQueryValue(queryCtx, db, "SHOW archive_mode")))
	if archiveMode == "" {
		resolved.addReadinessCheck("archive_mode", "archive_mode", DatabaseProtectionReadinessWarning, "无法读取 archive_mode；若只使用 Barman streaming archiver 可继续，但建议确认归档策略", "inspect_source", false)
	} else if archiveMode == "off" && boolDefault(resolved.Req.ArchiverEnabled, false) {
		resolved.addReadinessCheck("archive_mode", "archive_mode", DatabaseProtectionReadinessFailed, "当前 archive_mode=off，但配置启用了 file archiver；请关闭 archiver 或开启 archive_mode", "fix_archive_mode", true)
	} else if archiveMode == "off" {
		resolved.addReadinessCheck("archive_mode", "archive_mode", DatabaseProtectionReadinessWarning, "archive_mode=off；当前依赖 Barman streaming_archiver/pg_receivewal 接收 WAL", "verify_streaming_archiver", false)
	} else {
		resolved.addReadinessCheck("archive_mode", "archive_mode", DatabaseProtectionReadinessPassed, fmt.Sprintf("archive_mode=%s", archiveMode), "inspect_source", false)
	}
	recovery := strings.ToLower(strings.TrimSpace(firstNonEmptyQueryValue(queryCtx, db, "SELECT pg_is_in_recovery()::text")))
	if recovery == "true" || recovery == "t" {
		resolved.addReadinessCheck("source_role", "源库角色", DatabaseProtectionReadinessWarning, "当前连接到 standby；首版 WAL 修复建议绑定主库，避免恢复窗口证明不完整", "switch_to_primary", false)
	} else if recovery != "" {
		resolved.addReadinessCheck("source_role", "源库角色", DatabaseProtectionReadinessPassed, "当前连接到 primary", "inspect_source", false)
	}
	walName := strings.TrimSpace(firstNonEmptyQueryValue(queryCtx, db, "SELECT pg_walfile_name(pg_current_wal_lsn())"))
	if walName == "" {
		resolved.addReadinessCheck("current_wal", "当前 WAL", DatabaseProtectionReadinessWarning, "无法读取当前 WAL 文件名，可能缺少 pg_current_wal_lsn 权限或连接到受限账号", "inspect_source", false)
	} else {
		resolved.addReadinessCheck("current_wal", "当前 WAL", DatabaseProtectionReadinessPassed, "当前源库 WAL 文件 "+walName, "sync_barman_wal", false)
	}
	systemID := strings.TrimSpace(firstNonEmptyQueryValue(queryCtx, db, "SELECT system_identifier::text FROM pg_control_system()"))
	if systemID == "" {
		resolved.addReadinessCheck("system_identifier", "system_identifier", DatabaseProtectionReadinessWarning, "无法读取 pg_control_system().system_identifier；恢复证明会依赖 Barman catalog 中的系统标识", "inspect_source", false)
	} else if resolved.ExistingServer != nil && strings.TrimSpace(resolved.ExistingServer.PGSystemIdentifier) != "" && strings.TrimSpace(resolved.ExistingServer.PGSystemIdentifier) != systemID {
		resolved.addReadinessCheck("system_identifier", "system_identifier", DatabaseProtectionReadinessFailed, fmt.Sprintf("源库 system_identifier=%s 与 Barman Server 记录=%s 不一致，不能复用该 WAL 链路", systemID, resolved.ExistingServer.PGSystemIdentifier), "recreate_barman_server", true)
	} else {
		resolved.addReadinessCheck("system_identifier", "system_identifier", DatabaseProtectionReadinessPassed, "源库 system_identifier="+systemID, "inspect_source", false)
	}
}

func postgresBarmanProbeReplicationConnection(ctx context.Context, instance *DatabaseInstance, credential *ConnectionCredential) (string, error) {
	if instance == nil || credential == nil {
		return "", fmt.Errorf("源库或凭据为空")
	}
	dbName := strings.TrimSpace(instance.DefaultDatabase)
	if dbName == "" {
		dbName = strings.TrimSpace(credential.Username)
	}
	sslMode := "disable"
	if instance.TLSEnabled {
		sslMode = "require"
	}
	dsn := url.URL{
		Scheme: "postgres",
		User:   url.UserPassword(strings.TrimSpace(credential.Username), credential.Password),
		Host:   net.JoinHostPort(strings.TrimSpace(instance.Host), fmt.Sprintf("%d", instance.Port)),
		Path:   dbName,
	}
	query := dsn.Query()
	query.Set("sslmode", sslMode)
	query.Set("connect_timeout", "5")
	query.Set("replication", "database")
	dsn.RawQuery = query.Encode()
	conn, err := pgconn.Connect(ctx, dsn.String())
	if err != nil {
		return "", err
	}
	defer conn.Close(context.Background())
	results := conn.Exec(ctx, "IDENTIFY_SYSTEM")
	rows, err := results.ReadAll()
	if err != nil {
		return "", err
	}
	for _, result := range rows {
		if len(result.Rows) > 0 && len(result.Rows[0]) > 0 {
			return strings.TrimSpace(string(result.Rows[0][0])), nil
		}
	}
	return "", fmt.Errorf("IDENTIFY_SYSTEM 未返回 system identifier")
}

func (uc *UseCase) addPostgresBarmanServerReadiness(ctx context.Context, resolved *postgresBarmanPITRWizardResolved) {
	if resolved == nil {
		return
	}
	server := resolved.ExistingServer
	if server == nil {
		resolved.addReadinessCheck("barman_server", "Barman Server", DatabaseProtectionReadinessPending, "将创建 Barman Server 并写入托管配置", "create_barman_server", false)
		return
	}
	switch normalizeBarmanServerStatus(server.Status) {
	case DatabaseBarmanServerStatusFailed:
		resolved.addReadinessCheck("barman_server", "Barman Server", DatabaseProtectionReadinessWarning, firstNonEmpty(server.LastError, "已有 Barman Server 处于失败状态，修复时会重新下发 check/catalog/WAL sync"), "run_barman_check", false)
	case DatabaseBarmanServerStatusDisabled:
		resolved.addReadinessCheck("barman_server", "Barman Server", DatabaseProtectionReadinessFailed, "已有 Barman Server 已禁用，请启用后再修复 WAL 链路", "enable_barman_server", true)
	case DatabaseBarmanServerStatusDegraded:
		resolved.addReadinessCheck("barman_server", "Barman Server", DatabaseProtectionReadinessWarning, firstNonEmpty(server.LastError, "已有 Barman Server 降级，修复时会下发 check/catalog/WAL sync"), "run_barman_check", false)
	case DatabaseBarmanServerStatusHealthy:
		resolved.addReadinessCheck("barman_server", "Barman Server", DatabaseProtectionReadinessPassed, "已有 Barman Server 状态健康", "sync_barman_catalog", false)
	default:
		resolved.addReadinessCheck("barman_server", "Barman Server", DatabaseProtectionReadinessPending, "已有 Barman Server 等待 check/catalog 同步确认", "run_barman_check", false)
	}
	if server.LastCheckAt == nil {
		resolved.addReadinessCheck("barman_check", "Barman check", DatabaseProtectionReadinessPending, "尚无 Barman check 记录，修复时会下发检查任务", "check_barman_server", false)
	} else if server.LastCheckStatus == DatabaseBarmanServerStatusFailed || server.LastCheckStatus == DatabaseBarmanServerStatusDegraded {
		resolved.addReadinessCheck("barman_check", "Barman check", DatabaseProtectionReadinessWarning, firstNonEmpty(server.LastError, "最近一次 Barman check 失败"), "check_barman_server", false)
	} else {
		resolved.addReadinessCheck("barman_check", "Barman check", DatabaseProtectionReadinessPassed, "最近一次 Barman check 状态 "+firstNonEmpty(server.LastCheckStatus, normalizeBarmanServerStatus(server.Status)), "check_barman_server", false)
	}
}

func (uc *UseCase) addPostgresBarmanWALReadiness(ctx context.Context, resolved *postgresBarmanPITRWizardResolved) {
	if resolved == nil || resolved.Instance == nil {
		return
	}
	stream := resolved.ExistingStream
	if stream == nil {
		resolved.addReadinessCheck("wal_archive_stream", "WAL 归档流", DatabaseProtectionReadinessPending, "将创建或复用 Barman external WAL 归档流，并同步已完成 WAL", "sync_barman_wal", false)
	} else if !stream.Enabled || stream.Status == DatabaseLogArchiveStreamStatusDisabled {
		resolved.addReadinessCheck("wal_archive_stream", "WAL 归档流", DatabaseProtectionReadinessFailed, "WAL 归档流已禁用，请启用后再同步 WAL", "resume_wal_stream", true)
	} else if stream.Status == DatabaseLogArchiveStreamStatusFailed {
		resolved.addReadinessCheck("wal_archive_stream", "WAL 归档流", DatabaseProtectionReadinessWarning, firstNonEmpty(stream.LastError, "WAL 归档流失败，修复时会重新同步 Barman WAL"), "sync_barman_wal", false)
	} else if stream.Status == DatabaseLogArchiveStreamStatusDegraded {
		resolved.addReadinessCheck("wal_archive_stream", "WAL 归档流", DatabaseProtectionReadinessWarning, firstNonEmpty(stream.LastError, "WAL 归档流降级，修复时会重新同步 Barman WAL"), "sync_barman_wal", false)
	} else if stream.Status == DatabaseLogArchiveStreamStatusRunning {
		resolved.addReadinessCheck("wal_archive_stream", "WAL 归档流", DatabaseProtectionReadinessPassed, "已有 Barman WAL 归档流正在运行", "sync_barman_wal", false)
	} else {
		resolved.addReadinessCheck("wal_archive_stream", "WAL 归档流", DatabaseProtectionReadinessPending, "已有 WAL 归档流等待同步确认", "sync_barman_wal", false)
	}
	latestBackup := uc.latestPostgresBarmanBackup(ctx, resolved.Instance.ID)
	if latestBackup == nil {
		resolved.addReadinessCheck("barman_base_backup", "Barman base backup", DatabaseProtectionReadinessWarning, "尚未登记成功的 Barman full backup；缺 base backup 时无法证明恢复窗口，需先执行一次 full backup", "run_barman_backup", false)
	} else {
		resolved.addReadinessCheck("barman_base_backup", "Barman base backup", DatabaseProtectionReadinessPassed, fmt.Sprintf("最近 Barman backup：%s", firstNonEmpty(latestBackup.ExternalBackupID, latestBackup.FileName, fmt.Sprintf("#%d", latestBackup.ID))), "sync_barman_catalog", false)
	}
	latestWAL := uc.latestArchivedLog(ctx, resolved.Instance.ID, DatabaseArchiveTypeWAL)
	if latestWAL == nil {
		if latestBackup == nil {
			resolved.addReadinessCheck("wal_catalog", "最近 WAL", DatabaseProtectionReadinessPending, "尚未登记 WAL catalog；先完成 Barman backup，再同步 WAL", "run_barman_backup", false)
		} else {
			resolved.addReadinessCheck("wal_catalog", "最近 WAL", DatabaseProtectionReadinessWarning, "尚未登记 archived WAL；修复时会同步 Barman WAL catalog", "sync_barman_wal", false)
		}
		return
	}
	if latestWAL.Status == DatabaseLogArchiveStatusMissing {
		resolved.addReadinessCheck("wal_catalog", "最近 WAL", DatabaseProtectionReadinessFailed, fmt.Sprintf("WAL catalog 最近文件 %s 被标记缺失，当前恢复点无法证明可恢复；请重新做 full backup 后再同步 WAL", latestWAL.FileName), "run_full_backup", true)
		return
	}
	if latestWAL.Status == DatabaseLogArchiveStatusChecksumFailed {
		resolved.addReadinessCheck("wal_catalog", "最近 WAL", DatabaseProtectionReadinessFailed, fmt.Sprintf("WAL catalog 最近文件 %s checksum 异常，当前恢复点无法证明可恢复", latestWAL.FileName), "inspect_wal_archive", true)
		return
	}
	resolved.addReadinessCheck("wal_catalog", "最近 WAL", DatabaseProtectionReadinessPassed, fmt.Sprintf("最近 archived WAL：%s", latestWAL.FileName), "sync_barman_wal", false)
}

func (uc *UseCase) postgresBarmanMissingRunnerTools(ctx context.Context, runnerHostID uint) []string {
	if uc == nil || runnerHostID == 0 || uc.runnerToolProfileRepo == nil {
		return nil
	}
	profile, err := uc.runnerToolProfileRepo.GetByRunnerHostID(ctx, runnerHostID)
	if err != nil || profile == nil {
		return []string{"barman", "psql", "pg_basebackup", "pg_receivewal"}
	}
	var manifest struct {
		Tools map[string]RunnerToolInfo `json:"tools"`
	}
	_ = json.Unmarshal([]byte(profile.ToolManifestJSON), &manifest)
	installed := func(name string) bool {
		tool, ok := manifest.Tools[name]
		return ok && tool.Installed
	}
	missing := make([]string, 0, 4)
	for _, tool := range []string{"barman", "psql", "pg_basebackup", "pg_receivewal"} {
		if !installed(tool) {
			missing = append(missing, tool)
		}
	}
	return missing
}

func (uc *UseCase) latestPostgresBarmanBackup(ctx context.Context, instanceID uint) *DatabaseBackupRecord {
	if uc == nil || uc.backupRecordRepo == nil || instanceID == 0 {
		return nil
	}
	items, _, err := uc.backupRecordRepo.List(ctx, &DatabaseBackupRecordListRequest{Page: 1, PageSize: 1, InstanceID: instanceID, Status: DatabaseBackupStatusSuccess, BackupEngine: "barman"})
	if err != nil || len(items) == 0 {
		return nil
	}
	return items[0]
}

func (resolved *postgresBarmanPITRWizardResolved) addReadinessCheck(id, label, status, message, action string, blocking bool) {
	if resolved == nil {
		return
	}
	check := DatabaseProtectionReadinessCheckVO{
		ID:       trimText(strings.TrimSpace(id), 80),
		Label:    trimText(strings.TrimSpace(label), 120),
		Status:   strings.TrimSpace(status),
		Message:  trimText(strings.TrimSpace(message), 1000),
		Action:   trimText(strings.TrimSpace(action), 80),
		Blocking: blocking,
	}
	if check.Status == "" {
		check.Status = DatabaseProtectionReadinessPending
	}
	resolved.ReadinessChecks = append(resolved.ReadinessChecks, check)
	if check.Blocking || check.Status == DatabaseProtectionReadinessFailed {
		resolved.BlockingReasons = append(resolved.BlockingReasons, check.Message)
		return
	}
	if check.Status == DatabaseProtectionReadinessWarning && check.Message != "" {
		resolved.Warnings = append(resolved.Warnings, check.Message)
	}
}

func (uc *UseCase) postgresBarmanPITRWizardResult(ctx context.Context, resolved *postgresBarmanPITRWizardResolved, server *DatabaseBarmanServerVO, stream *DatabaseLogArchiveStreamVO, checkJob, catalogJob, walJob, backupJob *DatabaseRunnerJobVO) *DatabasePostgresBarmanPITRWizardResult {
	if server == nil && resolved.ExistingServer != nil {
		server = uc.toBarmanServerVO(ctx, resolved.ExistingServer)
	}
	if stream == nil && resolved.ExistingStream != nil {
		stream = uc.toLogArchiveStreamVO(ctx, resolved.ExistingStream)
	}
	messages := make([]string, 0, 4)
	if len(resolved.BlockingReasons) > 0 {
		messages = append(messages, resolved.BlockingReasons...)
	} else {
		messages = append(messages, "预检通过，可以启用 PostgreSQL Barman PITR 保护")
	}
	messages = append(messages, resolved.Warnings...)
	return &DatabasePostgresBarmanPITRWizardResult{
		TemplateKey:      "postgres_barman_pitr",
		TemplateName:     "PostgreSQL Barman PITR",
		InstanceID:       resolved.Instance.ID,
		InstanceName:     resolved.Instance.Name,
		Engine:           DBTypePostgreSQL,
		EngineText:       DBTypeText(DBTypePostgreSQL),
		Version:          resolved.Instance.Version,
		RunnerHostID:     resolved.Runner.ID,
		RunnerHostName:   resolved.Runner.Name,
		BarmanServerName: resolved.BarmanServerName,
		CanApply:         len(resolved.BlockingReasons) == 0,
		BlockingReasons:  uniqueStrings(resolved.BlockingReasons),
		Warnings:         uniqueStrings(resolved.Warnings),
		Messages:         uniqueStrings(messages),
		ReadinessChecks:  resolved.ReadinessChecks,
		Actions:          resolved.Actions,
		BarmanServer:     server,
		LogArchiveStream: stream,
		CheckJob:         checkJob,
		CatalogSyncJob:   catalogJob,
		WALSyncJob:       walJob,
		InitialBackupJob: backupJob,
	}
}

func (uc *UseCase) findPostgresBarmanWizardServer(ctx context.Context, req *DatabasePostgresBarmanPITRWizardRequest) *DatabaseBarmanServer {
	if uc == nil || uc.barmanServerRepo == nil || req == nil {
		return nil
	}
	if req.ReuseBarmanServerID > 0 {
		if server, err := uc.barmanServerRepo.GetByID(ctx, req.ReuseBarmanServerID); err == nil && server != nil && server.SourceInstanceID == req.InstanceID {
			return server
		}
	}
	items, _, err := uc.barmanServerRepo.List(ctx, &DatabaseBarmanServerListRequest{Page: 1, PageSize: 100, SourceInstanceID: req.InstanceID})
	if err != nil {
		return nil
	}
	var selected *DatabaseBarmanServer
	for _, item := range items {
		if item == nil {
			continue
		}
		if strings.TrimSpace(req.BarmanServerName) != "" && item.BarmanServerName == strings.TrimSpace(req.BarmanServerName) {
			return item
		}
		if selected == nil || barmanServerProtectionRank(item) > barmanServerProtectionRank(selected) {
			selected = item
		}
	}
	return selected
}

func (uc *UseCase) findPostgresBarmanWizardStream(ctx context.Context, instanceID, serverID uint) *DatabaseLogArchiveStream {
	if uc == nil || uc.logArchiveStreamRepo == nil || instanceID == 0 {
		return nil
	}
	items, _, err := uc.logArchiveStreamRepo.List(ctx, &DatabaseLogArchiveStreamListRequest{Page: 1, PageSize: 100, InstanceID: instanceID, ArchiveType: DatabaseArchiveTypeWAL})
	if err != nil {
		return nil
	}
	var selected *DatabaseLogArchiveStream
	for _, item := range items {
		if item == nil || strings.TrimSpace(item.ArchiveEngine) != "barman" {
			continue
		}
		if serverID > 0 && strings.Contains(item.ConfigJSON, fmt.Sprintf(`"barmanServerId":%d`, serverID)) {
			return item
		}
		if selected == nil {
			selected = item
		}
	}
	return selected
}

func postgresBarmanWizardDisplayName(req *DatabasePostgresBarmanPITRWizardRequest, instance *DatabaseInstance) string {
	if req != nil && strings.TrimSpace(req.Name) != "" {
		return trimText(strings.TrimSpace(req.Name), 120)
	}
	if instance == nil || strings.TrimSpace(instance.Name) == "" {
		return "PostgreSQL-Barman-PITR"
	}
	return trimText(fmt.Sprintf("%s-Barman-PITR保护", safeBackupName(instance.Name)), 120)
}

func postgresBarmanWizardServerName(req *DatabasePostgresBarmanPITRWizardRequest, instance *DatabaseInstance) string {
	if req != nil && strings.TrimSpace(req.BarmanServerName) != "" {
		return trimText(strings.TrimSpace(req.BarmanServerName), 120)
	}
	name := "postgres"
	if instance != nil {
		name = fmt.Sprintf("pg_%d_%s", instance.ID, strings.ToLower(instance.Name))
	}
	name = postgresBarmanWizardNameCleaner.ReplaceAllString(name, "_")
	name = strings.Trim(name, "_.:-")
	if name == "" {
		name = "postgres"
	}
	return trimText(name, 120)
}

func idFromBarmanServer(item *DatabaseBarmanServer) uint {
	if item == nil {
		return 0
	}
	return item.ID
}
