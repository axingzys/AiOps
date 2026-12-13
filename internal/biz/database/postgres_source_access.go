package database

import (
	"context"
	"encoding/json"
	"fmt"
	"net"
	"strings"
	"time"
)

const (
	DatabasePostgresSourceAccessModeSemiAuto = "semi_auto"
	DatabasePostgresSourceAccessModeFullAuto = "full_auto"

	defaultPostgresSourceAccessAuthMethod = "scram-sha-256"
)

type DatabasePostgresSourceAccessRequest struct {
	InstanceID         uint   `json:"instanceId" binding:"required"`
	RunnerHostID       uint   `json:"runnerHostId" binding:"required"`
	SourceRunnerHostID uint   `json:"sourceRunnerHostId"`
	Mode               string `json:"mode" binding:"omitempty,max=30"`
	BackupUsername     string `json:"backupUsername" binding:"omitempty,max=120"`
	RunnerCIDR         string `json:"runnerCidr" binding:"omitempty,max=120"`
	AuthMethod         string `json:"authMethod" binding:"omitempty,max=60"`
	Confirmed          bool   `json:"confirmed"`
}

type DatabasePostgresSourceAccessResult struct {
	Mode                 string                               `json:"mode"`
	InstanceID           uint                                 `json:"instanceId"`
	InstanceName         string                               `json:"instanceName"`
	RunnerHostID         uint                                 `json:"runnerHostId"`
	RunnerHostName       string                               `json:"runnerHostName"`
	SourceRunnerHostID   uint                                 `json:"sourceRunnerHostId"`
	SourceRunnerHostName string                               `json:"sourceRunnerHostName"`
	BackupUsername       string                               `json:"backupUsername"`
	RunnerCIDR           string                               `json:"runnerCidr"`
	AuthMethod           string                               `json:"authMethod"`
	HBAFile              string                               `json:"hbaFile"`
	ConfigFile           string                               `json:"configFile"`
	DataDirectory        string                               `json:"dataDirectory"`
	PasswordEncryption   string                               `json:"passwordEncryption"`
	SSL                  string                               `json:"ssl"`
	ManagedBlock         string                               `json:"managedBlock"`
	SQL                  string                               `json:"sql"`
	ApplyScript          string                               `json:"applyScript"`
	RollbackScript       string                               `json:"rollbackScript"`
	CanApply             bool                                 `json:"canApply"`
	BlockingReasons      []string                             `json:"blockingReasons"`
	Warnings             []string                             `json:"warnings"`
	ReadinessChecks      []DatabaseProtectionReadinessCheckVO `json:"readinessChecks"`
	RunnerJob            *DatabaseRunnerJobVO                 `json:"runnerJob,omitempty"`
}

type postgresSourceAccessPlanInput struct {
	InstanceID         uint
	RunnerHostID       uint
	SourceRunnerHostID uint
	BackupUsername     string
	RunnerCIDR         string
	AuthMethod         string
	HBAFile            string
	ConfigFile         string
	DataDirectory      string
	PasswordEncryption string
	SSL                string
	SourcePort         int
	ManagedBlockKey    string
}

type postgresSourceAccessPlan struct {
	InstanceID         uint
	RunnerHostID       uint
	SourceRunnerHostID uint
	BackupUsername     string
	RunnerCIDR         string
	AuthMethod         string
	HBAFile            string
	ConfigFile         string
	DataDirectory      string
	PasswordEncryption string
	SSL                string
	SourcePort         int
	ManagedBlockKey    string
	ManagedBlock       string
	SQL                string
	ApplyScript        string
	RollbackScript     string
}

type postgresSourceAccessResolved struct {
	Req             *DatabasePostgresSourceAccessRequest
	Instance        *DatabaseInstance
	Runner          *DatabaseRunnerHost
	SourceRunner    *DatabaseRunnerHost
	Plan            postgresSourceAccessPlan
	BlockingReasons []string
	Warnings        []string
	ReadinessChecks []DatabaseProtectionReadinessCheckVO
}

type postgresSourceAccessRunnerResult struct {
	RunnerHostID   uint   `json:"runnerHostId"`
	RunnerID       string `json:"runnerId"`
	InstanceID     uint   `json:"instanceId"`
	Stdout         string `json:"stdout"`
	Stderr         string `json:"stderr"`
	ExitCode       int    `json:"exitCode"`
	StartedAt      string `json:"startedAt"`
	FinishedAt     string `json:"finishedAt"`
	DurationMs     int64  `json:"durationMs"`
	HBAFile        string `json:"hbaFile"`
	DataDirectory  string `json:"dataDirectory"`
	RunnerCIDR     string `json:"runnerCidr"`
	BackupUsername string `json:"backupUsername"`
}

func (uc *UseCase) PreviewPostgresSourceAccess(ctx context.Context, req *DatabasePostgresSourceAccessRequest) (*DatabasePostgresSourceAccessResult, error) {
	resolved, err := uc.resolvePostgresSourceAccess(ctx, req)
	if err != nil {
		return nil, err
	}
	return uc.postgresSourceAccessResult(ctx, resolved, nil), nil
}

func (uc *UseCase) ApplyPostgresSourceAccess(ctx context.Context, req *DatabasePostgresSourceAccessRequest, operator QueryOperator) (*DatabasePostgresSourceAccessResult, error) {
	resolved, err := uc.resolvePostgresSourceAccess(ctx, req)
	if err != nil {
		return nil, err
	}
	if resolved.Req.Mode != DatabasePostgresSourceAccessModeFullAuto {
		return nil, fmt.Errorf("半自动模式只生成脚本，请复制脚本在源库主机执行；全自动执行请选择 full_auto")
	}
	if !resolved.Req.Confirmed {
		return nil, fmt.Errorf("全自动修改 pg_hba.conf 前必须勾选确认")
	}
	if len(resolved.BlockingReasons) > 0 {
		return nil, fmt.Errorf("PostgreSQL 源库访问配置预校验未通过: %s", strings.Join(resolved.BlockingReasons, "；"))
	}
	if resolved.SourceRunner == nil {
		return nil, fmt.Errorf("请选择源库所在主机的 SSH Runner")
	}
	if uc.runnerJobRepo == nil {
		return nil, fmt.Errorf("Runner Job 仓库未配置")
	}
	job := &DatabaseRunnerJob{
		JobType:          DatabaseRunnerJobTypePostgresSourceAccess,
		RunnerHostID:     resolved.SourceRunner.ID,
		RunnerID:         runnerIDForHost(resolved.SourceRunner),
		SourceInstanceID: resolved.Instance.ID,
		Status:           DatabaseRunnerJobStatusQueued,
		AllowedCommand:   DatabaseRunnerAllowedCommandPostgresSourceAccess,
		CommandSummary:   fmt.Sprintf("PostgreSQL pg_hba source access %s", resolved.Instance.Name),
		WorkDir:          resolved.SourceRunner.WorkDir,
		OperatorID:       operator.ID,
		OperatorName:     trimText(operator.Username, 120),
		RequestJSON:      postgresSourceAccessRunnerRequestJSON(resolved, operator),
	}
	if err := uc.runnerJobRepo.Create(ctx, job); err != nil {
		return nil, err
	}
	go uc.executePostgresSourceAccessJob(context.Background(), resolved.Instance.ID, resolved.SourceRunner.ID, job.ID, resolved.Plan)
	return uc.postgresSourceAccessResult(ctx, resolved, uc.toRunnerJobVO(ctx, job)), nil
}

func (uc *UseCase) resolvePostgresSourceAccess(ctx context.Context, req *DatabasePostgresSourceAccessRequest) (*postgresSourceAccessResolved, error) {
	if req == nil || req.InstanceID == 0 {
		return nil, fmt.Errorf("请选择 PostgreSQL 实例")
	}
	if req.RunnerHostID == 0 {
		return nil, fmt.Errorf("请选择 Barman/Runner 主机")
	}
	if uc.instanceRepo == nil || uc.runnerHostRepo == nil {
		return nil, fmt.Errorf("PostgreSQL 源库访问配置依赖仓库未配置")
	}
	instance, err := uc.instanceRepo.GetByID(ctx, req.InstanceID)
	if err != nil || instance == nil {
		return nil, fmt.Errorf("PostgreSQL 实例不存在")
	}
	if normalizeDBType(instance.DBType) != DBTypePostgreSQL {
		return nil, fmt.Errorf("源库访问配置只支持 PostgreSQL 实例")
	}
	runner, err := uc.runnerHostRepo.GetByID(ctx, req.RunnerHostID)
	if err != nil || runner == nil {
		return nil, fmt.Errorf("Runner 主机不存在")
	}
	resolved := &postgresSourceAccessResolved{
		Req:             normalizePostgresSourceAccessRequest(req),
		Instance:        instance,
		Runner:          runner,
		BlockingReasons: []string{},
		Warnings:        []string{},
		ReadinessChecks: []DatabaseProtectionReadinessCheckVO{},
	}
	sourceRunner, sourceRunnerErr := uc.resolvePostgresSourceAccessRunner(ctx, resolved.Req.SourceRunnerHostID, instance, runner)
	if sourceRunnerErr != nil {
		resolved.addCheck("source_runner", "源库 SSH Runner", DatabaseProtectionReadinessWarning, sourceRunnerErr.Error(), "select_source_runner", false)
		resolved.Warnings = append(resolved.Warnings, sourceRunnerErr.Error())
	} else {
		resolved.SourceRunner = sourceRunner
		resolved.Req.SourceRunnerHostID = sourceRunner.ID
	}
	if resolved.SourceRunner != nil {
		if err := validateBarmanRunnerHost(resolved.SourceRunner); err != nil {
			resolved.addCheck("source_runner", "源库 SSH Runner", DatabaseProtectionReadinessFailed, err.Error(), "repair_source_runner", true)
		} else {
			resolved.addCheck("source_runner", "源库 SSH Runner", DatabaseProtectionReadinessPassed, "源库主机 Runner 可执行受控脚本", "apply_source_access", false)
		}
	}
	credential, credentialErr := uc.resolvePostgresSourceAccessCredential(ctx, instance)
	if credentialErr != nil {
		resolved.addCheck("source_credential", "源库凭据", DatabaseProtectionReadinessFailed, credentialErr.Error(), "configure_credential", true)
	} else {
		resolved.addCheck("source_credential", "源库凭据", DatabaseProtectionReadinessPassed, "源库凭据可解析，用于发现 hba_file/config_file/data_directory", "inspect_source", false)
	}
	discovery := postgresSourceAccessPlanInput{
		InstanceID:         instance.ID,
		RunnerHostID:       runner.ID,
		SourceRunnerHostID: resolved.Req.SourceRunnerHostID,
		BackupUsername:     strings.TrimSpace(resolved.Req.BackupUsername),
		RunnerCIDR:         strings.TrimSpace(resolved.Req.RunnerCIDR),
		AuthMethod:         strings.TrimSpace(resolved.Req.AuthMethod),
		SourcePort:         instance.Port,
		ManagedBlockKey:    postgresSourceAccessManagedBlockKey(instance.ID, runner.ID),
	}
	if discovery.BackupUsername == "" && credential != nil {
		discovery.BackupUsername = strings.TrimSpace(credential.Username)
	}
	if discovery.RunnerCIDR == "" {
		discovery.RunnerCIDR = postgresSourceAccessDefaultCIDR(runner.Host)
	}
	if credentialErr == nil {
		uc.populatePostgresSourceAccessDiscovery(ctx, resolved, credential, &discovery)
	}
	if discovery.AuthMethod == "" {
		discovery.AuthMethod = postgresSourceAccessDefaultAuthMethod(discovery.PasswordEncryption)
	}
	if strings.TrimSpace(discovery.BackupUsername) == "" {
		resolved.addCheck("backup_user", "备份账号", DatabaseProtectionReadinessFailed, "无法确定 Barman 访问 PostgreSQL 使用的账号", "configure_backup_user", true)
	} else {
		resolved.addCheck("backup_user", "备份账号", DatabaseProtectionReadinessPassed, "将为账号 "+discovery.BackupUsername+" 放通普通连接和 replication 连接", "grant_replication_or_pg_hba", false)
	}
	if strings.TrimSpace(discovery.RunnerCIDR) == "" {
		resolved.addCheck("runner_cidr", "Runner 网段", DatabaseProtectionReadinessFailed, "无法确定 Runner 到源库的来源地址/CIDR", "configure_runner_cidr", true)
	} else {
		resolved.addCheck("runner_cidr", "Runner 网段", DatabaseProtectionReadinessPassed, "pg_hba 将放通 "+discovery.RunnerCIDR, "apply_source_access", false)
	}
	if strings.TrimSpace(discovery.HBAFile) == "" {
		resolved.addCheck("hba_file", "pg_hba.conf", DatabaseProtectionReadinessFailed, "无法通过源库发现 hba_file，请确认账号可以 SHOW hba_file 或手动填写后执行脚本", "inspect_source", true)
	} else {
		resolved.addCheck("hba_file", "pg_hba.conf", DatabaseProtectionReadinessPassed, "源库 hba_file="+discovery.HBAFile, "apply_source_access", false)
	}
	if resolved.Req.Mode == DatabasePostgresSourceAccessModeFullAuto && resolved.SourceRunner == nil {
		resolved.addCheck("full_auto_runner", "全自动执行", DatabaseProtectionReadinessFailed, "全自动需要选择源库所在主机的 SSH Runner；半自动可直接复制脚本执行", "select_source_runner", true)
	}
	resolved.Plan = buildPostgresSourceAccessPlan(discovery)
	return resolved, nil
}

func normalizePostgresSourceAccessRequest(req *DatabasePostgresSourceAccessRequest) *DatabasePostgresSourceAccessRequest {
	cp := *req
	cp.Mode = strings.ToLower(strings.TrimSpace(cp.Mode))
	if cp.Mode == "" {
		cp.Mode = DatabasePostgresSourceAccessModeSemiAuto
	}
	if cp.Mode != DatabasePostgresSourceAccessModeFullAuto {
		cp.Mode = DatabasePostgresSourceAccessModeSemiAuto
	}
	cp.BackupUsername = trimText(strings.TrimSpace(cp.BackupUsername), 120)
	cp.RunnerCIDR = trimText(strings.TrimSpace(cp.RunnerCIDR), 120)
	cp.AuthMethod = postgresSourceAccessNormalizeAuthMethod(cp.AuthMethod)
	return &cp
}

func (uc *UseCase) resolvePostgresSourceAccessCredential(ctx context.Context, instance *DatabaseInstance) (*ConnectionCredential, error) {
	if uc.credentialResolver == nil {
		return nil, fmt.Errorf("连接凭据解析器未配置")
	}
	credential, err := uc.credentialResolver(ctx, instance.CredentialID)
	if err != nil || credential == nil {
		return nil, fmt.Errorf("源库凭据不存在或已删除（credential_id=%d）", instance.CredentialID)
	}
	return credential, nil
}

func (uc *UseCase) resolvePostgresSourceAccessRunner(ctx context.Context, requestedID uint, instance *DatabaseInstance, barmanRunner *DatabaseRunnerHost) (*DatabaseRunnerHost, error) {
	if requestedID > 0 {
		host, err := uc.runnerHostRepo.GetByID(ctx, requestedID)
		if err != nil || host == nil {
			return nil, fmt.Errorf("源库 SSH Runner 不存在")
		}
		return host, nil
	}
	if barmanRunner != nil && sameHostAddress(barmanRunner.Host, instance.Host) {
		return barmanRunner, nil
	}
	items, _, err := uc.runnerHostRepo.List(ctx, &DatabaseRunnerHostListRequest{Page: 1, PageSize: 200, RunnerType: DatabaseRunnerTypeSSH})
	if err == nil {
		for _, item := range items {
			if item != nil && item.Enabled && sameHostAddress(item.Host, instance.Host) {
				return item, nil
			}
		}
	}
	return nil, fmt.Errorf("未找到与源库地址 %s 匹配的 SSH Runner；全自动需要选择源库所在主机，半自动可先生成脚本", instance.Host)
}

func (uc *UseCase) populatePostgresSourceAccessDiscovery(ctx context.Context, resolved *postgresSourceAccessResolved, credential *ConnectionCredential, plan *postgresSourceAccessPlanInput) {
	db, err := openPostgreSQLDB(resolved.Instance, credential)
	if err != nil {
		resolved.addCheck("source_connection", "源库连接", DatabaseProtectionReadinessFailed, "连接 PostgreSQL 源库失败: "+err.Error(), "test_instance_connection", true)
		return
	}
	defer db.Close()
	queryCtx, cancel := context.WithTimeout(ctx, 8*time.Second)
	defer cancel()
	if err := db.PingContext(queryCtx); err != nil {
		resolved.addCheck("source_connection", "源库连接", DatabaseProtectionReadinessFailed, "连接 PostgreSQL 源库失败: "+err.Error(), "test_instance_connection", true)
		return
	}
	resolved.addCheck("source_connection", "源库连接", DatabaseProtectionReadinessPassed, "源库连接可用，开始发现 pg_hba.conf 路径", "inspect_source", false)
	plan.HBAFile = strings.TrimSpace(firstNonEmptyQueryValue(queryCtx, db, "SHOW hba_file"))
	plan.ConfigFile = strings.TrimSpace(firstNonEmptyQueryValue(queryCtx, db, "SHOW config_file"))
	plan.DataDirectory = strings.TrimSpace(firstNonEmptyQueryValue(queryCtx, db, "SHOW data_directory"))
	plan.PasswordEncryption = strings.ToLower(strings.TrimSpace(firstNonEmptyQueryValue(queryCtx, db, "SHOW password_encryption")))
	plan.SSL = strings.ToLower(strings.TrimSpace(firstNonEmptyQueryValue(queryCtx, db, "SHOW ssl")))
	if plan.ConfigFile != "" {
		resolved.addCheck("config_file", "postgresql.conf", DatabaseProtectionReadinessPassed, "源库 config_file="+plan.ConfigFile, "inspect_source", false)
	}
	if plan.DataDirectory != "" {
		resolved.addCheck("data_directory", "data_directory", DatabaseProtectionReadinessPassed, "源库 data_directory="+plan.DataDirectory, "inspect_source", false)
	}
}

func buildPostgresSourceAccessPlan(input postgresSourceAccessPlanInput) postgresSourceAccessPlan {
	input.BackupUsername = strings.TrimSpace(input.BackupUsername)
	input.RunnerCIDR = strings.TrimSpace(input.RunnerCIDR)
	input.AuthMethod = postgresSourceAccessNormalizeAuthMethod(input.AuthMethod)
	if input.AuthMethod == "" {
		input.AuthMethod = postgresSourceAccessDefaultAuthMethod(input.PasswordEncryption)
	}
	if input.ManagedBlockKey == "" {
		input.ManagedBlockKey = postgresSourceAccessManagedBlockKey(input.InstanceID, input.RunnerHostID)
	}
	plan := postgresSourceAccessPlan{
		InstanceID:         input.InstanceID,
		RunnerHostID:       input.RunnerHostID,
		SourceRunnerHostID: input.SourceRunnerHostID,
		BackupUsername:     input.BackupUsername,
		RunnerCIDR:         input.RunnerCIDR,
		AuthMethod:         input.AuthMethod,
		HBAFile:            strings.TrimSpace(input.HBAFile),
		ConfigFile:         strings.TrimSpace(input.ConfigFile),
		DataDirectory:      strings.TrimSpace(input.DataDirectory),
		PasswordEncryption: strings.TrimSpace(input.PasswordEncryption),
		SSL:                strings.TrimSpace(input.SSL),
		SourcePort:         input.SourcePort,
		ManagedBlockKey:    input.ManagedBlockKey,
	}
	plan.ManagedBlock = buildPostgresSourceAccessManagedBlock(input)
	plan.SQL = buildPostgresSourceAccessSQL(plan)
	plan.ApplyScript = buildPostgresSourceAccessApplyScript(plan)
	plan.RollbackScript = buildPostgresSourceAccessRollbackScript(plan)
	return plan
}

func buildPostgresSourceAccessManagedBlock(input postgresSourceAccessPlanInput) string {
	key := strings.TrimSpace(input.ManagedBlockKey)
	if key == "" {
		key = postgresSourceAccessManagedBlockKey(input.InstanceID, input.RunnerHostID)
	}
	user := strings.TrimSpace(input.BackupUsername)
	cidr := strings.TrimSpace(input.RunnerCIDR)
	auth := postgresSourceAccessNormalizeAuthMethod(input.AuthMethod)
	if auth == "" {
		auth = defaultPostgresSourceAccessAuthMethod
	}
	return strings.Join([]string{
		"# BEGIN OPSHUB MANAGED POSTGRES BARMAN " + key,
		fmt.Sprintf("host    all             %s    %s    %s", user, cidr, auth),
		fmt.Sprintf("host    replication     %s    %s    %s", user, cidr, auth),
		"# END OPSHUB MANAGED POSTGRES BARMAN " + key,
	}, "\n")
}

func buildPostgresSourceAccessSQL(plan postgresSourceAccessPlan) string {
	user := strings.TrimSpace(plan.BackupUsername)
	if user == "" {
		user = "opshub_barman"
	}
	quotedUser := postgresQuoteIdent(user)
	return strings.Join([]string{
		"-- 可选：如果当前 Barman 使用账号还没有 replication 权限，请用 PostgreSQL 超级用户执行。",
		"-- 不在 OpsHub 脚本中保存密码；如需新建专用账号，请把下面 PASSWORD 替换成你保管的强密码后执行。",
		fmt.Sprintf("ALTER ROLE %s WITH LOGIN REPLICATION;", quotedUser),
		fmt.Sprintf("GRANT pg_read_all_settings TO %s;", quotedUser),
		fmt.Sprintf("GRANT pg_read_all_stats TO %s;", quotedUser),
		"-- 如账号不存在，可改用：CREATE ROLE " + quotedUser + " WITH LOGIN REPLICATION PASSWORD '<replace-with-strong-password>';",
	}, "\n")
}

func buildPostgresSourceAccessApplyScript(plan postgresSourceAccessPlan) string {
	return buildPostgresSourceAccessScript(plan, false)
}

func buildPostgresSourceAccessRollbackScript(plan postgresSourceAccessPlan) string {
	return buildPostgresSourceAccessScript(plan, true)
}

func buildPostgresSourceAccessScript(plan postgresSourceAccessPlan, rollback bool) string {
	actionLine := "replace_opshub_block \"$OPSHUB_PG_HBA_FILE\""
	successLine := "echo \"OPSHUB_PG_SOURCE_ACCESS_APPLIED=1\""
	if rollback {
		actionLine = "remove_opshub_block \"$OPSHUB_PG_HBA_FILE\""
		successLine = "echo \"OPSHUB_PG_SOURCE_ACCESS_ROLLED_BACK=1\""
	}
	common := postgresSourceAccessShellCommon(plan)
	dockerCommon := postgresSourceAccessDockerShellCommon(plan, rollback)
	lines := []string{
		"#!/usr/bin/env sh",
		"set -eu",
		"OPSHUB_PG_HBA_FILE=" + strings.TrimSpace(plan.HBAFile),
		"OPSHUB_PG_DATA_DIR=" + strings.TrimSpace(plan.DataDirectory),
		fmt.Sprintf("OPSHUB_PG_SOURCE_PORT=%d", plan.SourcePort),
		"OPSHUB_BEGIN_MARKER=" + shellSingleQuote("# BEGIN OPSHUB MANAGED POSTGRES BARMAN "+plan.ManagedBlockKey),
		"OPSHUB_END_MARKER=" + shellSingleQuote("# END OPSHUB MANAGED POSTGRES BARMAN "+plan.ManagedBlockKey),
		"OPSHUB_BLOCK=$(cat <<'OPSHUB_BLOCK_EOF'",
		plan.ManagedBlock,
		"OPSHUB_BLOCK_EOF",
		")",
		common,
		"apply_on_host() {",
		"  target=\"$OPSHUB_PG_HBA_FILE\"",
		"  if [ -z \"$target\" ] || [ ! -f \"$target\" ]; then return 1; fi",
		"  " + actionLine,
		"  reload_postgres_host || true",
		"  " + successLine,
		"  return 0",
		"}",
		"apply_in_docker() {",
		"  command -v docker >/dev/null 2>&1 || return 1",
		"  for cid in $(docker ps -q); do",
		"    if ! docker exec \"$cid\" test -f \"$OPSHUB_PG_HBA_FILE\" >/dev/null 2>&1; then continue; fi",
		"    ports=\"$(docker port \"$cid\" 2>/dev/null || true)\"",
		"    if [ -n \"$ports\" ] && [ \"$OPSHUB_PG_SOURCE_PORT\" -gt 0 ] && ! printf '%s\\n' \"$ports\" | grep -q \":$OPSHUB_PG_SOURCE_PORT\"; then continue; fi",
		"    docker exec -i \"$cid\" sh -s <<'OPSHUB_DOCKER_SCRIPT'",
		dockerCommon,
		"OPSHUB_DOCKER_SCRIPT",
		"    echo \"OPSHUB_PG_DOCKER_CONTAINER=$cid\"",
		"    return 0",
		"  done",
		"  return 1",
		"}",
		"apply_on_host || apply_in_docker || {",
		"  echo \"OPSHUB_PG_SOURCE_ACCESS_ERROR=pg_hba.conf not found on host or Docker containers\" >&2",
		"  exit 1",
		"}",
	}
	return strings.Join(lines, "\n") + "\n"
}

func postgresSourceAccessShellCommon(plan postgresSourceAccessPlan) string {
	return strings.Join([]string{
		"opshub_hba_backup_dir() {",
		"  target=\"$1\"",
		"  if [ -n \"$OPSHUB_PG_DATA_DIR\" ]; then",
		"    case \"$target\" in",
		"      \"$OPSHUB_PG_DATA_DIR\"/*) printf '%s\\n' \"$(dirname \"$OPSHUB_PG_DATA_DIR\")/opshub-pg-hba-backups\"; return 0 ;;",
		"    esac",
		"  fi",
		"  printf '%s\\n' \"$(dirname \"$target\")/.opshub-pg-hba-backups\"",
		"}",
		"ensure_opshub_hba_backup_dir() {",
		"  target=\"$1\"",
		"  backup_dir=\"$(opshub_hba_backup_dir \"$target\")\"",
		"  if ! mkdir -p \"$backup_dir\" 2>/dev/null; then",
		"    backup_dir=\"${TMPDIR:-/tmp}/opshub-pg-hba-backups\"",
		"    mkdir -p \"$backup_dir\" 2>/dev/null || { printf '\\n'; return 0; }",
		"  fi",
		"  printf '%s\\n' \"$backup_dir\"",
		"}",
		"backup_opshub_hba() {",
		"  target=\"$1\"",
		"  suffix=\"$2\"",
		"  backup_dir=\"$(ensure_opshub_hba_backup_dir \"$target\")\"",
		"  [ -n \"$backup_dir\" ] || return 0",
		"  cp \"$target\" \"$backup_dir/$(basename \"$target\").opshub-$suffix-$(date +%Y%m%d%H%M%S).bak\" 2>/dev/null || true",
		"}",
		"cleanup_legacy_opshub_hba_backups() {",
		"  target=\"$1\"",
		"  [ -n \"$OPSHUB_PG_DATA_DIR\" ] || return 0",
		"  case \"$target\" in \"$OPSHUB_PG_DATA_DIR\"/*) ;; *) return 0 ;; esac",
		"  target_dir=\"$(dirname \"$target\")\"",
		"  base=\"$(basename \"$target\")\"",
		"  backup_dir=\"$(ensure_opshub_hba_backup_dir \"$target\")\"",
		"  for legacy in \"$target_dir/$base\".opshub-*.bak \"$target_dir/$base\".opshub-rollback-*.bak; do",
		"    [ -e \"$legacy\" ] || continue",
		"    if [ -n \"$backup_dir\" ]; then mv \"$legacy\" \"$backup_dir/$(basename \"$legacy\")\" 2>/dev/null && continue; fi",
		"    chmod 0644 \"$legacy\" 2>/dev/null || true",
		"  done",
		"}",
		"replace_opshub_block() {",
		"  target=\"$1\"",
		"  tmp=\"$target.opshub.$$\"",
		"  cleanup_legacy_opshub_hba_backups \"$target\"",
		"  backup_opshub_hba \"$target\" apply",
		"  awk -v begin=\"$OPSHUB_BEGIN_MARKER\" -v end=\"$OPSHUB_END_MARKER\" -v block=\"$OPSHUB_BLOCK\" '",
		"    $0 == begin { if (!printed) { print block; printed=1 }; skipping=1; next }",
		"    $0 == end { skipping=0; next }",
		"    skipping { next }",
		"    { print }",
		"    END { if (!printed) { print \"\"; print block } }",
		"  ' \"$target\" > \"$tmp\"",
		"  cat \"$tmp\" > \"$target\"",
		"  rm -f \"$tmp\"",
		"}",
		"remove_opshub_block() {",
		"  target=\"$1\"",
		"  tmp=\"$target.opshub.$$\"",
		"  cleanup_legacy_opshub_hba_backups \"$target\"",
		"  backup_opshub_hba \"$target\" rollback",
		"  awk -v begin=\"$OPSHUB_BEGIN_MARKER\" -v end=\"$OPSHUB_END_MARKER\" '",
		"    $0 == begin { skipping=1; next }",
		"    $0 == end { skipping=0; next }",
		"    !skipping { print }",
		"  ' \"$target\" > \"$tmp\"",
		"  cat \"$tmp\" > \"$target\"",
		"  rm -f \"$tmp\"",
		"}",
		"reload_postgres_host() {",
		"  if [ -n \"$OPSHUB_PG_DATA_DIR\" ] && command -v pg_ctl >/dev/null 2>&1; then pg_ctl -D \"$OPSHUB_PG_DATA_DIR\" reload && return 0; fi",
		"  if command -v systemctl >/dev/null 2>&1; then systemctl reload postgresql && return 0; fi",
		"  return 1",
		"}",
	}, "\n")
}

func postgresSourceAccessDockerShellCommon(plan postgresSourceAccessPlan, rollback bool) string {
	actionLine := "replace_opshub_block \"$OPSHUB_PG_HBA_FILE\""
	successLine := "echo \"OPSHUB_PG_SOURCE_ACCESS_APPLIED=1\""
	if rollback {
		actionLine = "remove_opshub_block \"$OPSHUB_PG_HBA_FILE\""
		successLine = "echo \"OPSHUB_PG_SOURCE_ACCESS_ROLLED_BACK=1\""
	}
	lines := []string{
		"set -eu",
		"OPSHUB_PG_HBA_FILE=" + strings.TrimSpace(plan.HBAFile),
		"OPSHUB_PG_DATA_DIR=" + strings.TrimSpace(plan.DataDirectory),
		"OPSHUB_BEGIN_MARKER=" + shellSingleQuote("# BEGIN OPSHUB MANAGED POSTGRES BARMAN "+plan.ManagedBlockKey),
		"OPSHUB_END_MARKER=" + shellSingleQuote("# END OPSHUB MANAGED POSTGRES BARMAN "+plan.ManagedBlockKey),
		"OPSHUB_BLOCK=$(cat <<'OPSHUB_BLOCK_EOF'",
		plan.ManagedBlock,
		"OPSHUB_BLOCK_EOF",
		")",
		postgresSourceAccessShellCommon(plan),
		actionLine,
		"if [ -n \"$OPSHUB_PG_DATA_DIR\" ] && [ \"$(id -u)\" != \"0\" ] && command -v pg_ctl >/dev/null 2>&1; then pg_ctl -D \"$OPSHUB_PG_DATA_DIR\" reload || true; fi",
		"if [ -n \"$OPSHUB_PG_DATA_DIR\" ] && [ \"$(id -u)\" = \"0\" ] && command -v su >/dev/null 2>&1; then su - postgres -c \"pg_ctl -D '$OPSHUB_PG_DATA_DIR' reload\" >/dev/null 2>&1 || true; fi",
		"kill -HUP 1 || true",
		successLine,
	}
	return strings.Join(lines, "\n")
}

func (uc *UseCase) executePostgresSourceAccessJob(ctx context.Context, instanceID, sourceRunnerHostID, jobID uint, plan postgresSourceAccessPlan) {
	if uc.runnerHostRepo == nil || uc.runnerJobRepo == nil {
		return
	}
	host, hostErr := uc.runnerHostRepo.GetByID(ctx, sourceRunnerHostID)
	job, jobErr := uc.runnerJobRepo.GetByID(ctx, jobID)
	if hostErr != nil || jobErr != nil || host == nil || job == nil {
		return
	}
	started := time.Now()
	job.Status = DatabaseRunnerJobStatusRunning
	job.StartedAt = &started
	job.HeartbeatAt = &started
	_ = uc.runnerJobRepo.Update(ctx, job)

	stdout, stderr, exitCode, runErr := uc.runPostgresSourceAccessCommand(ctx, host, plan)
	finished := time.Now()
	result := postgresSourceAccessRunnerResult{
		RunnerHostID:   host.ID,
		RunnerID:       runnerIDForHost(host),
		InstanceID:     instanceID,
		Stdout:         trimText(stdout, maxRunnerOutputLength),
		Stderr:         trimText(stderr, maxRunnerOutputLength),
		ExitCode:       exitCode,
		StartedAt:      started.Format("2006-01-02 15:04:05"),
		FinishedAt:     finished.Format("2006-01-02 15:04:05"),
		DurationMs:     finished.Sub(started).Milliseconds(),
		HBAFile:        plan.HBAFile,
		DataDirectory:  plan.DataDirectory,
		RunnerCIDR:     plan.RunnerCIDR,
		BackupUsername: plan.BackupUsername,
	}
	resultJSON, _ := json.Marshal(result)
	job.ResultJSON = string(resultJSON)
	job.ExitCode = exitCode
	job.FinishedAt = &finished
	job.DurationMs = result.DurationMs
	job.HeartbeatAt = &finished
	if runErr != nil {
		job.Status = DatabaseRunnerJobStatusFailed
		job.ErrorMessage = trimText(runErr.Error(), 1000)
	} else {
		job.Status = DatabaseRunnerJobStatusSuccess
		job.ErrorMessage = ""
	}
	_ = uc.runnerJobRepo.Update(ctx, job)
}

func (uc *UseCase) runPostgresSourceAccessCommand(ctx context.Context, host *DatabaseRunnerHost, plan postgresSourceAccessPlan) (string, string, int, error) {
	if uc.credentialResolver == nil {
		return "", "", 1, fmt.Errorf("连接凭据解析器未配置")
	}
	if err := validateBarmanRunnerHost(host); err != nil {
		return "", "", 1, err
	}
	credential, err := uc.credentialResolver(ctx, host.CredentialID)
	if err != nil {
		return "", "", 1, fmt.Errorf("解析 Runner 凭据失败: %w", err)
	}
	return executeSSHRunnerScript(ctx, host.Host, host.Port, credential, plan.ApplyScript, time.Duration(normalizeRunnerTimeoutMinutes(host.TimeoutMinutes))*time.Minute)
}

func (uc *UseCase) postgresSourceAccessResult(ctx context.Context, resolved *postgresSourceAccessResolved, job *DatabaseRunnerJobVO) *DatabasePostgresSourceAccessResult {
	sourceRunnerID := uint(0)
	sourceRunnerName := ""
	if resolved.SourceRunner != nil {
		sourceRunnerID = resolved.SourceRunner.ID
		sourceRunnerName = resolved.SourceRunner.Name
	}
	return &DatabasePostgresSourceAccessResult{
		Mode:                 resolved.Req.Mode,
		InstanceID:           resolved.Instance.ID,
		InstanceName:         resolved.Instance.Name,
		RunnerHostID:         resolved.Runner.ID,
		RunnerHostName:       resolved.Runner.Name,
		SourceRunnerHostID:   sourceRunnerID,
		SourceRunnerHostName: sourceRunnerName,
		BackupUsername:       resolved.Plan.BackupUsername,
		RunnerCIDR:           resolved.Plan.RunnerCIDR,
		AuthMethod:           resolved.Plan.AuthMethod,
		HBAFile:              resolved.Plan.HBAFile,
		ConfigFile:           resolved.Plan.ConfigFile,
		DataDirectory:        resolved.Plan.DataDirectory,
		PasswordEncryption:   resolved.Plan.PasswordEncryption,
		SSL:                  resolved.Plan.SSL,
		ManagedBlock:         resolved.Plan.ManagedBlock,
		SQL:                  resolved.Plan.SQL,
		ApplyScript:          resolved.Plan.ApplyScript,
		RollbackScript:       resolved.Plan.RollbackScript,
		CanApply:             len(resolved.BlockingReasons) == 0,
		BlockingReasons:      uniqueStrings(resolved.BlockingReasons),
		Warnings:             uniqueStrings(resolved.Warnings),
		ReadinessChecks:      resolved.ReadinessChecks,
		RunnerJob:            job,
	}
}

func (resolved *postgresSourceAccessResolved) addCheck(id, label, status, message, action string, blocking bool) {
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

func postgresSourceAccessRunnerRequestJSON(resolved *postgresSourceAccessResolved, operator QueryOperator) string {
	payload := map[string]any{
		"instanceId":         resolved.Instance.ID,
		"runnerHostId":       resolved.Runner.ID,
		"sourceRunnerHostId": resolved.Plan.SourceRunnerHostID,
		"allowedCommand":     DatabaseRunnerAllowedCommandPostgresSourceAccess,
		"hbaFile":            resolved.Plan.HBAFile,
		"dataDirectory":      resolved.Plan.DataDirectory,
		"runnerCidr":         resolved.Plan.RunnerCIDR,
		"backupUsername":     resolved.Plan.BackupUsername,
		"authMethod":         resolved.Plan.AuthMethod,
		"operatorId":         operator.ID,
		"operatorName":       operator.Username,
	}
	data, _ := json.Marshal(payload)
	return trimText(string(data), maxRunnerJSONLength)
}

func postgresSourceAccessManagedBlockKey(instanceID, runnerHostID uint) string {
	return fmt.Sprintf("instance-%d-runner-%d", instanceID, runnerHostID)
}

func postgresSourceAccessNormalizeAuthMethod(value string) string {
	switch strings.ToLower(strings.TrimSpace(value)) {
	case "scram-sha-256", "md5", "trust", "password", "cert", "gss", "sspi", "ident", "peer", "ldap", "radius", "pam":
		return strings.ToLower(strings.TrimSpace(value))
	default:
		return ""
	}
}

func postgresSourceAccessDefaultAuthMethod(passwordEncryption string) string {
	if postgresSourceAccessNormalizeAuthMethod(passwordEncryption) == "md5" {
		return "md5"
	}
	return defaultPostgresSourceAccessAuthMethod
}

func postgresSourceAccessDefaultCIDR(host string) string {
	host = strings.TrimSpace(host)
	if host == "" {
		return ""
	}
	ip := net.ParseIP(host)
	if ip == nil {
		return host
	}
	if ip.To4() != nil {
		return ip.String() + "/32"
	}
	return ip.String() + "/128"
}

func sameHostAddress(a, b string) bool {
	a = strings.TrimSpace(strings.ToLower(a))
	b = strings.TrimSpace(strings.ToLower(b))
	if a == "" || b == "" {
		return false
	}
	if a == b {
		return true
	}
	aIP := net.ParseIP(a)
	bIP := net.ParseIP(b)
	if aIP != nil && bIP != nil {
		return aIP.Equal(bIP)
	}
	return false
}

func postgresQuoteIdent(value string) string {
	return `"` + strings.ReplaceAll(value, `"`, `""`) + `"`
}
