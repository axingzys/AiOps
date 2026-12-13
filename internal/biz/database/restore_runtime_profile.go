package database

import (
	"context"
	"encoding/json"
	"fmt"
	"sort"
	"strings"
	"time"
)

type DatabaseRestoreRuntimeProfileRequest struct {
	Name                string                                `json:"name" binding:"required,max=120"`
	Engine              string                                `json:"engine" binding:"required,max=30"`
	VersionConstraint   string                                `json:"versionConstraint" binding:"omitempty,max=120"`
	ContainerImage      string                                `json:"containerImage" binding:"required,max=255"`
	DataDirMountPath    string                                `json:"dataDirMountPath" binding:"omitempty,max=500"`
	ListenContainerPort int                                   `json:"listenContainerPort" binding:"omitempty,min=0,max=65535"`
	Env                 map[string]string                     `json:"env"`
	CommandArgs         []string                              `json:"commandArgs"`
	VolumeMounts        []DatabaseRestoreRuntimeVolumeMount   `json:"volumeMounts"`
	ReadinessProbe      *DatabaseRestoreRuntimeReadinessProbe `json:"readinessProbe"`
	ScopeInstanceID     uint                                  `json:"scopeInstanceId"`
	RunnerHostID        uint                                  `json:"runnerHostId"`
	Enabled             bool                                  `json:"enabled"`
	Status              string                                `json:"status" binding:"omitempty,max=30"`
}

type DatabaseRestoreRuntimeProfileListRequest struct {
	Page            int    `form:"page" json:"page"`
	PageSize        int    `form:"pageSize" json:"pageSize"`
	Keyword         string `form:"keyword" json:"keyword"`
	Engine          string `form:"engine" json:"engine"`
	ScopeInstanceID uint   `form:"scopeInstanceId" json:"scopeInstanceId"`
	RunnerHostID    uint   `form:"runnerHostId" json:"runnerHostId"`
	Enabled         string `form:"enabled" json:"enabled"`
}

type DatabaseInstanceRuntimeManifestListRequest struct {
	Page       int    `form:"page" json:"page"`
	PageSize   int    `form:"pageSize" json:"pageSize"`
	InstanceID uint   `form:"instanceId" json:"instanceId"`
	Engine     string `form:"engine" json:"engine"`
	Status     string `form:"status" json:"status"`
}

type DatabaseRestoreRuntimeProfileVO struct {
	ID                  uint                                  `json:"id"`
	Name                string                                `json:"name"`
	Engine              string                                `json:"engine"`
	VersionConstraint   string                                `json:"versionConstraint"`
	ContainerImage      string                                `json:"containerImage"`
	DataDirMountPath    string                                `json:"dataDirMountPath"`
	ListenContainerPort int                                   `json:"listenContainerPort"`
	Env                 map[string]string                     `json:"env"`
	CommandArgs         []string                              `json:"commandArgs"`
	VolumeMounts        []DatabaseRestoreRuntimeVolumeMount   `json:"volumeMounts"`
	ReadinessProbe      *DatabaseRestoreRuntimeReadinessProbe `json:"readinessProbe,omitempty"`
	ScopeInstanceID     uint                                  `json:"scopeInstanceId"`
	RunnerHostID        uint                                  `json:"runnerHostId"`
	Capability          DatabaseRestoreRuntimeCapability      `json:"capability"`
	Enabled             bool                                  `json:"enabled"`
	Status              string                                `json:"status"`
	LastProbeAt         string                                `json:"lastProbeAt"`
	LastError           string                                `json:"lastError"`
	CreatedAt           string                                `json:"createdAt"`
	UpdatedAt           string                                `json:"updatedAt"`
}

type DatabaseInstanceRuntimeManifestVO struct {
	ID           uint                           `json:"id"`
	InstanceID   uint                           `json:"instanceId"`
	Engine       string                         `json:"engine"`
	Version      string                         `json:"version"`
	VersionMajor int                            `json:"versionMajor"`
	Manifest     DatabaseRuntimeManifestPayload `json:"manifest"`
	Status       string                         `json:"status"`
	LastProbeAt  string                         `json:"lastProbeAt"`
	LastError    string                         `json:"lastError"`
	CreatedAt    string                         `json:"createdAt"`
	UpdatedAt    string                         `json:"updatedAt"`
}

type DatabaseRestoreRuntimeMatchPreviewRequest struct {
	InstanceID       uint                          `json:"instanceId" binding:"required"`
	RunnerHostID     uint                          `json:"runnerHostId"`
	RuntimeProfileID uint                          `json:"runtimeProfileId"`
	RuntimeConfig    *DatabaseRestoreRuntimeConfig `json:"runtimeConfig"`
	ContainerImage   string                        `json:"containerImage"`
}

type DatabaseRestoreRuntimeMatchPreviewVO struct {
	Manifest      *DatabaseInstanceRuntimeManifestVO `json:"manifest,omitempty"`
	RuntimeConfig DatabaseRestoreRuntimeConfig       `json:"runtimeConfig"`
	Capability    DatabaseRestoreRuntimeCapability   `json:"capability"`
	Match         DatabaseRestoreRuntimeMatchResult  `json:"match"`
}

func (uc *UseCase) CreateRestoreRuntimeProfile(ctx context.Context, req *DatabaseRestoreRuntimeProfileRequest) (*DatabaseRestoreRuntimeProfileVO, error) {
	if uc.restoreRuntimeProfileRepo == nil {
		return nil, fmt.Errorf("恢复运行时 Profile 仓库未配置")
	}
	item, err := uc.buildRestoreRuntimeProfileFromRequest(ctx, nil, req)
	if err != nil {
		return nil, err
	}
	if err := uc.restoreRuntimeProfileRepo.Create(ctx, item); err != nil {
		return nil, err
	}
	return toRestoreRuntimeProfileVO(item), nil
}

func (uc *UseCase) UpdateRestoreRuntimeProfile(ctx context.Context, id uint, req *DatabaseRestoreRuntimeProfileRequest) (*DatabaseRestoreRuntimeProfileVO, error) {
	if uc.restoreRuntimeProfileRepo == nil {
		return nil, fmt.Errorf("恢复运行时 Profile 仓库未配置")
	}
	item, err := uc.restoreRuntimeProfileRepo.GetByID(ctx, id)
	if err != nil || item == nil {
		return nil, fmt.Errorf("恢复运行时 Profile 不存在")
	}
	item, err = uc.buildRestoreRuntimeProfileFromRequest(ctx, item, req)
	if err != nil {
		return nil, err
	}
	if err := uc.restoreRuntimeProfileRepo.Update(ctx, item); err != nil {
		return nil, err
	}
	return toRestoreRuntimeProfileVO(item), nil
}

func (uc *UseCase) DeleteRestoreRuntimeProfile(ctx context.Context, id uint) error {
	if uc.restoreRuntimeProfileRepo == nil {
		return fmt.Errorf("恢复运行时 Profile 仓库未配置")
	}
	if id == 0 {
		return fmt.Errorf("恢复运行时 Profile ID 不能为空")
	}
	return uc.restoreRuntimeProfileRepo.Delete(ctx, id)
}

func (uc *UseCase) ListRestoreRuntimeProfiles(ctx context.Context, req *DatabaseRestoreRuntimeProfileListRequest) ([]*DatabaseRestoreRuntimeProfileVO, int64, error) {
	if uc.restoreRuntimeProfileRepo == nil {
		return nil, 0, fmt.Errorf("恢复运行时 Profile 仓库未配置")
	}
	items, total, err := uc.restoreRuntimeProfileRepo.List(ctx, req)
	if err != nil {
		return nil, 0, err
	}
	list := make([]*DatabaseRestoreRuntimeProfileVO, 0, len(items))
	for _, item := range items {
		list = append(list, toRestoreRuntimeProfileVO(item))
	}
	return list, total, nil
}

func (uc *UseCase) ProbeInstanceRuntimeManifest(ctx context.Context, instanceID uint, operator QueryOperator) (*DatabaseInstanceRuntimeManifestVO, error) {
	if uc.instanceRepo == nil {
		return nil, fmt.Errorf("数据库实例仓库未配置")
	}
	if uc.instanceRuntimeManifestRepo == nil {
		return nil, fmt.Errorf("源库运行时指纹仓库未配置")
	}
	instance, err := uc.instanceRepo.GetByID(ctx, instanceID)
	if err != nil || instance == nil {
		return nil, fmt.Errorf("数据库实例不存在")
	}
	credential, err := uc.credentialResolver(ctx, instance.CredentialID)
	if err != nil {
		return nil, fmt.Errorf("源库凭据不存在")
	}
	manifest, err := uc.collectRuntimeManifest(ctx, instance, credential)
	if err != nil {
		return nil, err
	}
	raw, _ := json.Marshal(manifest)
	now := time.Now()
	item := &DatabaseInstanceRuntimeManifest{
		InstanceID:   instance.ID,
		Engine:       manifest.Engine,
		Version:      manifest.Version,
		VersionMajor: runtimeVersionMajor(manifest.Version, manifest.ServerVersionNum, manifest.VersionMajor),
		ManifestJSON: string(raw),
		Status:       DatabaseBackupStatusSuccess,
		LastProbeAt:  &now,
		LastError:    "",
	}
	if err := uc.instanceRuntimeManifestRepo.UpsertByInstanceID(ctx, item); err != nil {
		return nil, err
	}
	stored, err := uc.instanceRuntimeManifestRepo.GetByInstanceID(ctx, instance.ID)
	if err != nil {
		return nil, err
	}
	_ = operator
	return toInstanceRuntimeManifestVO(stored), nil
}

func (uc *UseCase) PreviewRestoreRuntimeMatch(ctx context.Context, req *DatabaseRestoreRuntimeMatchPreviewRequest) (*DatabaseRestoreRuntimeMatchPreviewVO, error) {
	if req == nil || req.InstanceID == 0 {
		return nil, fmt.Errorf("数据库实例不能为空")
	}
	instance, err := uc.instanceRepo.GetByID(ctx, req.InstanceID)
	if err != nil || instance == nil {
		return nil, fmt.Errorf("数据库实例不存在")
	}
	manifestItem, manifest := uc.cachedOrSyntheticRuntimeManifest(ctx, instance)
	cfg, profileID, err := uc.resolveRestoreRuntimeConfig(ctx, instance, req.RuntimeProfileID, req.ContainerImage, req.RuntimeConfig)
	if err != nil {
		return nil, err
	}
	_ = profileID
	capability := restoreRuntimeCapabilityFromConfig(instance.DBType, cfg)
	if profileID > 0 && uc.restoreRuntimeProfileRepo != nil {
		if profile, err := uc.restoreRuntimeProfileRepo.GetByID(ctx, profileID); err == nil && profile != nil {
			if strings.TrimSpace(profile.CapabilityJSON) != "" {
				capability = parseRuntimeJSON[DatabaseRestoreRuntimeCapability](profile.CapabilityJSON)
			}
		}
	}
	if capability.Engine == "" {
		capability.Engine = normalizeDBType(instance.DBType)
	}
	if capability.ContainerImage == "" {
		capability.ContainerImage = cfg.ContainerImage
	}
	match := matchRestoreRuntime(manifest, capability)
	return &DatabaseRestoreRuntimeMatchPreviewVO{
		Manifest:      toInstanceRuntimeManifestVO(manifestItem),
		RuntimeConfig: cfg,
		Capability:    capability,
		Match:         match,
	}, nil
}

func (uc *UseCase) ProbeRestoreRuntimeProfile(ctx context.Context, id uint, runnerHostID uint, operator QueryOperator) (*DatabaseRestoreRuntimeProfileVO, error) {
	if uc.restoreRuntimeProfileRepo == nil {
		return nil, fmt.Errorf("恢复运行时 Profile 仓库未配置")
	}
	profile, err := uc.restoreRuntimeProfileRepo.GetByID(ctx, id)
	if err != nil || profile == nil {
		return nil, fmt.Errorf("恢复运行时 Profile 不存在")
	}
	cfg := restoreRuntimeConfigFromProfile(profile)
	capability := restoreRuntimeCapabilityFromConfig(profile.Engine, cfg)
	if runnerHostID == 0 {
		runnerHostID = profile.RunnerHostID
	}
	if runnerHostID > 0 {
		probed, probeErr := uc.probeRestoreRuntimeCapabilityOnRunner(ctx, runnerHostID, cfg, profile.Engine, operator)
		if probeErr != nil {
			now := time.Now()
			profile.LastProbeAt = &now
			profile.Status = DatabaseBackupStatusFailed
			profile.LastError = trimText(probeErr.Error(), 1000)
			_ = uc.restoreRuntimeProfileRepo.Update(ctx, profile)
			return toRestoreRuntimeProfileVO(profile), probeErr
		}
		capability = probed
	}
	raw, _ := json.Marshal(capability)
	now := time.Now()
	profile.CapabilityJSON = string(raw)
	profile.LastProbeAt = &now
	profile.Status = DatabaseBackupStatusSuccess
	profile.LastError = ""
	if err := uc.restoreRuntimeProfileRepo.Update(ctx, profile); err != nil {
		return nil, err
	}
	return toRestoreRuntimeProfileVO(profile), nil
}

func (uc *UseCase) buildRestoreRuntimeProfileFromRequest(ctx context.Context, item *DatabaseRestoreRuntimeProfile, req *DatabaseRestoreRuntimeProfileRequest) (*DatabaseRestoreRuntimeProfile, error) {
	if req == nil {
		return nil, fmt.Errorf("恢复运行时 Profile 请求不能为空")
	}
	engine := normalizeDBType(req.Engine)
	switch engine {
	case DBTypeMySQL, DBTypeMariaDB, DBTypePostgreSQL:
	default:
		return nil, fmt.Errorf("恢复运行时暂不支持 %s", DBTypeText(req.Engine))
	}
	cfg, err := normalizeRestoreRuntimeConfig(engine, &DatabaseRestoreRuntimeConfig{
		ContainerImage:      req.ContainerImage,
		DataDirMountPath:    req.DataDirMountPath,
		ListenContainerPort: req.ListenContainerPort,
		Env:                 req.Env,
		CommandArgs:         req.CommandArgs,
		VolumeMounts:        req.VolumeMounts,
		ReadinessProbe:      req.ReadinessProbe,
	})
	if err != nil {
		return nil, err
	}
	if strings.TrimSpace(req.Name) == "" {
		return nil, fmt.Errorf("恢复运行时 Profile 名称不能为空")
	}
	if req.ScopeInstanceID > 0 && uc.instanceRepo != nil {
		if _, err := uc.instanceRepo.GetByID(ctx, req.ScopeInstanceID); err != nil {
			return nil, fmt.Errorf("绑定数据库实例不存在")
		}
	}
	if req.RunnerHostID > 0 && uc.runnerHostRepo != nil {
		if _, err := uc.runnerHostRepo.GetByID(ctx, req.RunnerHostID); err != nil {
			return nil, fmt.Errorf("绑定 Runner 主机不存在")
		}
	}
	if item == nil {
		item = &DatabaseRestoreRuntimeProfile{}
	}
	item.Name = trimText(strings.TrimSpace(req.Name), 120)
	item.Engine = engine
	item.VersionConstraint = trimText(strings.TrimSpace(req.VersionConstraint), 120)
	item.ContainerImage = cfg.ContainerImage
	item.DataDirMountPath = cfg.DataDirMountPath
	item.ListenContainerPort = cfg.ListenContainerPort
	item.EnvJSON = marshalBackupPlanJSON(cfg.Env)
	item.CommandArgsJSON = marshalBackupPlanJSON(cfg.CommandArgs)
	item.VolumeMountsJSON = marshalBackupPlanJSON(cfg.VolumeMounts)
	item.ReadinessProbeJSON = marshalBackupPlanJSON(cfg.ReadinessProbe)
	item.ScopeInstanceID = req.ScopeInstanceID
	item.RunnerHostID = req.RunnerHostID
	item.Enabled = req.Enabled
	item.Status = normalizeProfileStatus(req.Status)
	if item.Status == "" {
		item.Status = DatabaseBackupStatusPending
	}
	return item, nil
}

func restoreRuntimeConfigFromProfile(profile *DatabaseRestoreRuntimeProfile) DatabaseRestoreRuntimeConfig {
	if profile == nil {
		return DatabaseRestoreRuntimeConfig{}
	}
	return DatabaseRestoreRuntimeConfig{
		ContainerImage:      profile.ContainerImage,
		DataDirMountPath:    profile.DataDirMountPath,
		ListenContainerPort: profile.ListenContainerPort,
		Env:                 parseRuntimeJSON[map[string]string](profile.EnvJSON),
		CommandArgs:         parseRuntimeJSON[[]string](profile.CommandArgsJSON),
		VolumeMounts:        parseRuntimeJSON[[]DatabaseRestoreRuntimeVolumeMount](profile.VolumeMountsJSON),
		ReadinessProbe:      parseRuntimeJSON[*DatabaseRestoreRuntimeReadinessProbe](profile.ReadinessProbeJSON),
	}
}

func toRestoreRuntimeProfileVO(item *DatabaseRestoreRuntimeProfile) *DatabaseRestoreRuntimeProfileVO {
	if item == nil {
		return nil
	}
	return &DatabaseRestoreRuntimeProfileVO{
		ID:                  item.ID,
		Name:                item.Name,
		Engine:              item.Engine,
		VersionConstraint:   item.VersionConstraint,
		ContainerImage:      item.ContainerImage,
		DataDirMountPath:    item.DataDirMountPath,
		ListenContainerPort: item.ListenContainerPort,
		Env:                 parseRuntimeJSON[map[string]string](item.EnvJSON),
		CommandArgs:         parseRuntimeJSON[[]string](item.CommandArgsJSON),
		VolumeMounts:        parseRuntimeJSON[[]DatabaseRestoreRuntimeVolumeMount](item.VolumeMountsJSON),
		ReadinessProbe:      parseRuntimeJSON[*DatabaseRestoreRuntimeReadinessProbe](item.ReadinessProbeJSON),
		ScopeInstanceID:     item.ScopeInstanceID,
		RunnerHostID:        item.RunnerHostID,
		Capability:          parseRuntimeJSON[DatabaseRestoreRuntimeCapability](item.CapabilityJSON),
		Enabled:             item.Enabled,
		Status:              item.Status,
		LastProbeAt:         formatTime(item.LastProbeAt),
		LastError:           item.LastError,
		CreatedAt:           item.CreatedAt.Format("2006-01-02 15:04:05"),
		UpdatedAt:           item.UpdatedAt.Format("2006-01-02 15:04:05"),
	}
}

func toInstanceRuntimeManifestVO(item *DatabaseInstanceRuntimeManifest) *DatabaseInstanceRuntimeManifestVO {
	if item == nil {
		return nil
	}
	return &DatabaseInstanceRuntimeManifestVO{
		ID:           item.ID,
		InstanceID:   item.InstanceID,
		Engine:       item.Engine,
		Version:      item.Version,
		VersionMajor: item.VersionMajor,
		Manifest:     parseRuntimeJSON[DatabaseRuntimeManifestPayload](item.ManifestJSON),
		Status:       item.Status,
		LastProbeAt:  formatTime(item.LastProbeAt),
		LastError:    item.LastError,
		CreatedAt:    item.CreatedAt.Format("2006-01-02 15:04:05"),
		UpdatedAt:    item.UpdatedAt.Format("2006-01-02 15:04:05"),
	}
}

func (uc *UseCase) cachedOrSyntheticRuntimeManifest(ctx context.Context, instance *DatabaseInstance) (*DatabaseInstanceRuntimeManifest, DatabaseRuntimeManifestPayload) {
	if instance == nil {
		return nil, DatabaseRuntimeManifestPayload{}
	}
	if uc.instanceRuntimeManifestRepo != nil {
		if item, err := uc.instanceRuntimeManifestRepo.GetByInstanceID(ctx, instance.ID); err == nil && item != nil && strings.TrimSpace(item.ManifestJSON) != "" {
			return item, parseRuntimeJSON[DatabaseRuntimeManifestPayload](item.ManifestJSON)
		}
	}
	major, _ := parseMajorMinorVersion(instance.Version)
	manifest := DatabaseRuntimeManifestPayload{
		Engine:       normalizeDBType(instance.DBType),
		Version:      instance.Version,
		VersionMajor: major,
	}
	item := &DatabaseInstanceRuntimeManifest{InstanceID: instance.ID, Engine: manifest.Engine, Version: manifest.Version, VersionMajor: manifest.VersionMajor, ManifestJSON: marshalBackupPlanJSON(manifest), Status: DatabaseBackupStatusPending}
	return item, manifest
}

func (uc *UseCase) resolveRestoreRuntimeConfig(ctx context.Context, instance *DatabaseInstance, profileID uint, containerImage string, override *DatabaseRestoreRuntimeConfig) (DatabaseRestoreRuntimeConfig, uint, error) {
	engine := DBTypeMySQL
	if instance != nil {
		engine = instance.DBType
	}
	cfg := defaultRestoreRuntimeConfig(engine, instance, strings.TrimSpace(containerImage))
	if strings.TrimSpace(containerImage) == "" && profileID == 0 && (override == nil || strings.TrimSpace(override.ContainerImage) == "") {
		_, manifest := uc.cachedOrSyntheticRuntimeManifest(ctx, instance)
		if recommended := recommendRestoreRuntimeConfigFromManifest(manifest); strings.TrimSpace(recommended.ContainerImage) != "" {
			cfg = mergeRestoreRuntimeConfig(cfg, &DatabaseRestoreRuntimeConfig{
				ContainerImage: recommended.ContainerImage,
				CommandArgs:    recommended.CommandArgs,
			})
		}
	}
	if profileID > 0 {
		if uc.restoreRuntimeProfileRepo == nil {
			return cfg, 0, fmt.Errorf("恢复运行时 Profile 仓库未配置")
		}
		profile, err := uc.restoreRuntimeProfileRepo.GetByID(ctx, profileID)
		if err != nil || profile == nil {
			return cfg, 0, fmt.Errorf("恢复运行时 Profile 不存在")
		}
		if !profile.Enabled {
			return cfg, 0, fmt.Errorf("恢复运行时 Profile 已禁用")
		}
		if profile.ScopeInstanceID > 0 && instance != nil && profile.ScopeInstanceID != instance.ID {
			return cfg, 0, fmt.Errorf("恢复运行时 Profile 不适用于当前实例")
		}
		cfg = restoreRuntimeConfigFromProfile(profile)
		profileID = profile.ID
	}
	cfg = mergeRestoreRuntimeConfig(cfg, override)
	normalized, err := normalizeRestoreRuntimeConfig(engine, &cfg)
	if err != nil {
		return normalized, profileID, err
	}
	return normalized, profileID, nil
}

func (uc *UseCase) resolveRestoreRuntimeForRun(ctx context.Context, instance *DatabaseInstance, req *DatabaseRestorePlanRunRequest) (DatabaseRestoreRuntimeConfig, uint, DatabaseRestoreRuntimeMatchResult, error) {
	profileID := uint(0)
	containerImage := ""
	var override *DatabaseRestoreRuntimeConfig
	if req != nil {
		profileID = req.RuntimeProfileID
		containerImage = req.ContainerImage
		override = req.RuntimeConfig
	}
	cfg, resolvedProfileID, err := uc.resolveRestoreRuntimeConfig(ctx, instance, profileID, containerImage, override)
	if err != nil {
		return cfg, resolvedProfileID, DatabaseRestoreRuntimeMatchResult{}, err
	}
	_, manifest := uc.cachedOrSyntheticRuntimeManifest(ctx, instance)
	capability := restoreRuntimeCapabilityFromConfig(instance.DBType, cfg)
	if resolvedProfileID > 0 && uc.restoreRuntimeProfileRepo != nil {
		if profile, profileErr := uc.restoreRuntimeProfileRepo.GetByID(ctx, resolvedProfileID); profileErr == nil && profile != nil && strings.TrimSpace(profile.CapabilityJSON) != "" {
			capability = parseRuntimeJSON[DatabaseRestoreRuntimeCapability](profile.CapabilityJSON)
			if capability.ContainerImage == "" {
				capability.ContainerImage = cfg.ContainerImage
			}
			if capability.Engine == "" {
				capability.Engine = normalizeDBType(instance.DBType)
			}
		}
	}
	match := matchRestoreRuntime(manifest, capability)
	if match.Status == DatabaseRestoreRuntimeMatchFailed {
		return cfg, resolvedProfileID, match, fmt.Errorf("恢复运行时不兼容: %s", runtimeMatchBlockingMessage(match))
	}
	return cfg, resolvedProfileID, match, nil
}

func runtimeMatchBlockingMessage(match DatabaseRestoreRuntimeMatchResult) string {
	messages := make([]string, 0)
	for _, check := range match.Checks {
		if check.Blocking {
			messages = append(messages, check.Message)
		}
	}
	if len(messages) == 0 {
		return "存在阻断项"
	}
	return strings.Join(messages, "；")
}

func (uc *UseCase) collectRuntimeManifest(ctx context.Context, instance *DatabaseInstance, credential *ConnectionCredential) (DatabaseRuntimeManifestPayload, error) {
	switch normalizeDBType(instance.DBType) {
	case DBTypePostgreSQL:
		return uc.collectPostgreSQLRuntimeManifest(ctx, instance, credential)
	case DBTypeMySQL, DBTypeMariaDB:
		return uc.collectMySQLRuntimeManifest(ctx, instance, credential)
	default:
		return DatabaseRuntimeManifestPayload{}, fmt.Errorf("%s 运行时指纹暂不支持", DBTypeText(instance.DBType))
	}
}

func (uc *UseCase) collectPostgreSQLRuntimeManifest(ctx context.Context, instance *DatabaseInstance, credential *ConnectionCredential) (DatabaseRuntimeManifestPayload, error) {
	db, err := openPostgreSQLDB(instance, credential)
	if err != nil {
		return DatabaseRuntimeManifestPayload{}, err
	}
	defer db.Close()
	var version, dataDir, configFile, hbaFile, preload, tz, encoding, locale string
	var serverVersionNum int
	_ = db.QueryRowContext(ctx, `SHOW server_version`).Scan(&version)
	_ = db.QueryRowContext(ctx, `SHOW server_version_num`).Scan(&serverVersionNum)
	_ = db.QueryRowContext(ctx, `SHOW data_directory`).Scan(&dataDir)
	_ = db.QueryRowContext(ctx, `SHOW config_file`).Scan(&configFile)
	_ = db.QueryRowContext(ctx, `SHOW hba_file`).Scan(&hbaFile)
	_ = db.QueryRowContext(ctx, `SHOW shared_preload_libraries`).Scan(&preload)
	_ = db.QueryRowContext(ctx, `SHOW TimeZone`).Scan(&tz)
	_ = db.QueryRowContext(ctx, `SHOW server_encoding`).Scan(&encoding)
	_ = db.QueryRowContext(ctx, `SHOW lc_collate`).Scan(&locale)
	walSegmentSize := int64(0)
	_ = db.QueryRowContext(ctx, `SELECT setting::bigint FROM pg_settings WHERE name='wal_segment_size'`).Scan(&walSegmentSize)
	settings := map[string]string{}
	rows, err := db.QueryContext(ctx, `SELECT name, setting FROM pg_settings WHERE name IN ('server_version','server_version_num','data_directory','config_file','hba_file','shared_preload_libraries','wal_level','archive_mode','max_wal_senders','max_replication_slots','hot_standby','port','listen_addresses','max_connections','timezone','server_encoding','lc_collate','lc_ctype') ORDER BY name`)
	if err == nil {
		defer rows.Close()
		for rows.Next() {
			var name, value string
			if scanErr := rows.Scan(&name, &value); scanErr == nil {
				settings[name] = value
			}
		}
	}
	installed := []DatabaseRuntimeExtension{}
	rows, err = db.QueryContext(ctx, `SELECT extname, extversion, COALESCE(nspname,'') FROM pg_extension e LEFT JOIN pg_namespace n ON n.oid=e.extnamespace ORDER BY extname`)
	if err == nil {
		defer rows.Close()
		for rows.Next() {
			var item DatabaseRuntimeExtension
			if scanErr := rows.Scan(&item.Name, &item.Version, &item.Schema); scanErr == nil {
				installed = append(installed, item)
			}
		}
	}
	available := []string{}
	rows, err = db.QueryContext(ctx, `SELECT name FROM pg_available_extensions ORDER BY name`)
	if err == nil {
		defer rows.Close()
		for rows.Next() {
			var name string
			if scanErr := rows.Scan(&name); scanErr == nil {
				available = append(available, name)
			}
		}
	}
	major := runtimeVersionMajor(version, serverVersionNum, 0)
	manifest := DatabaseRuntimeManifestPayload{
		Engine:                 DBTypePostgreSQL,
		Version:                firstNonEmpty(version, instance.Version),
		VersionMajor:           major,
		ServerVersionNum:       serverVersionNum,
		SourceContainerImage:   runtimeContainerImageFromInstance(instance),
		DataDirectory:          dataDir,
		ConfigFile:             configFile,
		HBAFile:                hbaFile,
		SharedPreloadLibraries: splitRuntimeCSV(preload),
		TimeZone:               tz,
		Encoding:               encoding,
		Locale:                 locale,
		WALSegmentSize:         walSegmentSize,
		PostgreSQLSettings:     settings,
		InstalledExtensions:    installed,
		AvailableExtensions:    available,
	}
	recommended := recommendRestoreRuntimeConfigFromManifest(manifest)
	manifest.RecommendedImage = recommended.ContainerImage
	manifest.RecommendedCommandArgs = recommended.CommandArgs
	manifest.RuntimeNotes = runtimeNotesForManifest(manifest)
	return manifest, nil
}

func (uc *UseCase) collectMySQLRuntimeManifest(ctx context.Context, instance *DatabaseInstance, credential *ConnectionCredential) (DatabaseRuntimeManifestPayload, error) {
	db, err := openMySQLDB(instance, credential)
	if err != nil {
		return DatabaseRuntimeManifestPayload{}, err
	}
	defer db.Close()
	var version string
	_ = db.QueryRowContext(ctx, `SELECT VERSION()`).Scan(&version)
	variables := map[string]string{}
	rows, err := db.QueryContext(ctx, `SHOW VARIABLES WHERE Variable_name IN ('datadir','lower_case_table_names','innodb_page_size','character_set_server','collation_server','default_authentication_plugin','log_bin','binlog_format','binlog_row_image')`)
	if err == nil {
		defer rows.Close()
		for rows.Next() {
			var name, value string
			if scanErr := rows.Scan(&name, &value); scanErr == nil {
				variables[name] = value
			}
		}
	}
	plugins := []string{}
	rows, err = db.QueryContext(ctx, `SHOW PLUGINS`)
	if err == nil {
		defer rows.Close()
		for rows.Next() {
			var values []any
			cols, _ := rows.Columns()
			raw := make([]string, len(cols))
			values = make([]any, len(cols))
			for i := range raw {
				values[i] = &raw[i]
			}
			if scanErr := rows.Scan(values...); scanErr == nil && len(raw) > 0 {
				plugins = append(plugins, raw[0])
			}
		}
	}
	major, _ := parseMajorMinorVersion(firstNonEmpty(version, instance.Version))
	manifest := DatabaseRuntimeManifestPayload{
		Engine:               normalizeDBType(instance.DBType),
		Version:              firstNonEmpty(version, instance.Version),
		VersionMajor:         major,
		SourceContainerImage: runtimeContainerImageFromInstance(instance),
		DataDirectory:        variables["datadir"],
		MySQLVariables:       variables,
		MySQLPlugins:         plugins,
	}
	recommended := recommendRestoreRuntimeConfigFromManifest(manifest)
	manifest.RecommendedImage = recommended.ContainerImage
	manifest.RecommendedCommandArgs = recommended.CommandArgs
	manifest.RuntimeNotes = runtimeNotesForManifest(manifest)
	return manifest, nil
}

func runtimeContainerImageFromInstance(instance *DatabaseInstance) string {
	if instance == nil {
		return ""
	}
	if params, err := parseConnectionParams(instance); err == nil {
		if value := runtimeContainerImageFromMap(params); value != "" {
			return value
		}
	}
	for _, source := range []string{instance.Tags, instance.Remark} {
		if value := runtimeContainerImageFromText(source); value != "" {
			return value
		}
	}
	return ""
}

func runtimeContainerImageFromMap(values map[string]any) string {
	if len(values) == 0 {
		return ""
	}
	for _, key := range []string{"containerImage", "container_image", "runtimeImage", "runtime_image", "restoreImage", "restore_image", "image", "dockerImage", "docker_image"} {
		if value := runtimeContainerImageValue(values[key]); value != "" {
			return value
		}
	}
	for _, key := range []string{"runtime", "restoreRuntime", "docker", "container"} {
		if nested, ok := values[key].(map[string]any); ok {
			if value := runtimeContainerImageFromMap(nested); value != "" {
				return value
			}
		}
	}
	return ""
}

func runtimeContainerImageValue(value any) string {
	text, ok := value.(string)
	if !ok {
		return ""
	}
	text = strings.TrimSpace(text)
	if text == "" || !isSafeRestoreContainerImage(text) {
		return ""
	}
	return text
}

func runtimeContainerImageFromText(value string) string {
	for _, token := range strings.FieldsFunc(value, func(r rune) bool {
		return r == ',' || r == ';' || r == '\n' || r == '\t' || r == ' '
	}) {
		token = strings.TrimSpace(token)
		if token == "" {
			continue
		}
		key, image, ok := strings.Cut(token, "=")
		if !ok {
			key, image, ok = strings.Cut(token, ":")
		}
		if !ok {
			continue
		}
		switch strings.ToLower(strings.TrimSpace(key)) {
		case "container_image", "containerimage", "runtime_image", "runtimeimage", "restore_image", "restoreimage", "docker_image", "dockerimage":
			image = strings.TrimSpace(image)
			if image != "" && isSafeRestoreContainerImage(image) {
				return image
			}
		}
	}
	return ""
}

func runtimeNotesForManifest(manifest DatabaseRuntimeManifestPayload) []string {
	notes := []string{}
	switch normalizeDBType(manifest.Engine) {
	case DBTypePostgreSQL:
		if manifest.SourceContainerImage != "" {
			notes = append(notes, "已从实例元数据识别源库容器镜像: "+manifest.SourceContainerImage)
		}
		hasPostGIS := runtimeManifestHasExtension(manifest, "postgis")
		hasTimescale := runtimeManifestHasExtension(manifest, "timescaledb") || runtimeStringListContains(manifest.SharedPreloadLibraries, "timescaledb")
		if hasPostGIS && hasTimescale && manifest.SourceContainerImage == "" {
			notes = append(notes, "源库同时使用 PostGIS 与 TimescaleDB，通常需要自定义组合镜像或绑定已检测 Runtime Profile")
		}
		if len(manifest.SharedPreloadLibraries) > 0 {
			notes = append(notes, "源库要求 shared_preload_libraries="+strings.Join(uniqueSortedStrings(manifest.SharedPreloadLibraries), ","))
		}
		if isPostgreSQLConfigExternalToDataDir(manifest) {
			notes = append(notes, "源库 postgresql.conf 不在 data_directory 内，恢复时必须显式补齐关键启动参数")
		}
	case DBTypeMySQL, DBTypeMariaDB:
		if manifest.SourceContainerImage != "" {
			notes = append(notes, "已从实例元数据识别源库容器镜像: "+manifest.SourceContainerImage)
		}
		if value := strings.TrimSpace(manifest.MySQLVariables["lower_case_table_names"]); value != "" && value != "0" {
			notes = append(notes, "源库 lower_case_table_names="+value+"，恢复容器建议显式设置一致")
		}
		if value := strings.TrimSpace(manifest.MySQLVariables["innodb_page_size"]); value != "" && value != "16384" && value != "16K" && value != "16k" {
			notes = append(notes, "源库 innodb_page_size="+value+"，恢复容器必须使用兼容 page size")
		}
	}
	return uniqueStrings(notes)
}

func splitRuntimeCSV(value string) []string {
	parts := strings.Split(value, ",")
	out := make([]string, 0, len(parts))
	for _, part := range parts {
		part = strings.TrimSpace(part)
		if part != "" {
			out = append(out, part)
		}
	}
	sort.Strings(out)
	return out
}

func (uc *UseCase) probeRestoreRuntimeCapabilityOnRunner(ctx context.Context, runnerHostID uint, cfg DatabaseRestoreRuntimeConfig, engine string, operator QueryOperator) (DatabaseRestoreRuntimeCapability, error) {
	capability := restoreRuntimeCapabilityFromConfig(engine, cfg)
	if uc.runnerHostRepo == nil {
		return capability, fmt.Errorf("Runner 主机仓库未配置")
	}
	if uc.credentialResolver == nil {
		return capability, fmt.Errorf("连接凭据解析器未配置")
	}
	host, err := uc.runnerHostRepo.GetByID(ctx, runnerHostID)
	if err != nil || host == nil {
		return capability, fmt.Errorf("Runner 主机不存在")
	}
	if normalizeRunnerType(host.RunnerType) != DatabaseRunnerTypeSSH {
		return capability, fmt.Errorf("恢复运行时镜像探测当前仅支持 SSH Runner")
	}
	credential, err := uc.credentialResolver(ctx, host.CredentialID)
	if err != nil {
		return capability, fmt.Errorf("解析 Runner 凭据失败: %w", err)
	}
	script := buildRestoreRuntimeCapabilityProbeScript(engine, cfg)
	stdout, stderr, _, runErr := executeSSHRunnerScript(ctx, host.Host, host.Port, credential, script, time.Duration(normalizeRunnerTimeoutMinutes(host.TimeoutMinutes))*time.Minute)
	if runErr != nil {
		return capability, fmt.Errorf("Runner 镜像 dry-run 失败: %s", trimText(firstNonEmpty(stderr, stdout, runErr.Error()), 1000))
	}
	parsed := parseRestoreRuntimeCapabilityProbeOutput(engine, cfg, stdout)
	if parsed.ContainerImage == "" {
		parsed.ContainerImage = cfg.ContainerImage
	}
	if parsed.Engine == "" {
		parsed.Engine = normalizeDBType(engine)
	}
	if parsed.DataDirMountPath == "" {
		parsed.DataDirMountPath = cfg.DataDirMountPath
	}
	if parsed.ListenContainerPort == 0 {
		parsed.ListenContainerPort = cfg.ListenContainerPort
	}
	_ = operator
	return parsed, nil
}

func buildRestoreRuntimeCapabilityProbeScript(engine string, cfg DatabaseRestoreRuntimeConfig) string {
	engine = normalizeDBType(engine)
	lines := []string{
		"set -eu",
		"IMAGE=" + shellSingleQuote(cfg.ContainerImage),
		"ENGINE=" + shellSingleQuote(engine),
		`DOCKER_BIN="$(command -v docker || true)"`,
		`if [ -z "$DOCKER_BIN" ]; then echo "docker not found" >&2; exit 11; fi`,
		`if ! "$DOCKER_BIN" image inspect "$IMAGE" >/dev/null 2>&1; then echo "image not found on Runner: $IMAGE" >&2; exit 12; fi`,
		`printf 'OPSHUB_RUNTIME_ENGINE=%s\n' "$ENGINE"`,
		`printf 'OPSHUB_RUNTIME_IMAGE=%s\n' "$IMAGE"`,
	}
	if engine == DBTypePostgreSQL {
		lines = append(lines,
			`"$DOCKER_BIN" run --rm --entrypoint sh "$IMAGE" -c 'set -eu; postgres --version 2>/dev/null | sed "s/^/OPSHUB_RUNTIME_VERSION=/"; printf "OPSHUB_RUNTIME_DATADIR=%s\n" "${PGDATA:-/var/lib/postgresql/data}"; sharedir="$(pg_config --sharedir 2>/dev/null || true)"; if [ -n "$sharedir" ] && [ -d "$sharedir/extension" ]; then for f in "$sharedir"/extension/*.control; do [ -f "$f" ] || continue; basename "$f" .control; done | sort -u | sed "s/^/OPSHUB_RUNTIME_EXTENSION=/"; fi; pkglibdir="$(pg_config --pkglibdir 2>/dev/null || true)"; if [ -n "$pkglibdir" ] && [ -d "$pkglibdir" ]; then for f in "$pkglibdir"/*.so; do [ -f "$f" ] || continue; basename "$f" .so; done | sort -u | sed "s/^/OPSHUB_RUNTIME_PRELOAD_LIBRARY=/"; fi'`,
		)
	} else {
		lines = append(lines,
			`"$DOCKER_BIN" run --rm --entrypoint sh "$IMAGE" -c 'set -eu; server="$(command -v mysqld || command -v mariadbd || true)"; if [ -z "$server" ]; then echo "mysql server binary not found" >&2; exit 21; fi; "$server" --version 2>/dev/null | sed "s/^/OPSHUB_RUNTIME_VERSION=/"; datadir="$("$server" --no-defaults --verbose --help 2>/dev/null | awk '"'"'$1=="datadir" {print $2; exit}'"'"' || true)"; printf "OPSHUB_RUNTIME_DATADIR=%s\n" "${datadir:-/var/lib/mysql}"'`,
		)
	}
	return strings.Join(lines, "\n")
}

func parseRestoreRuntimeCapabilityProbeOutput(engine string, cfg DatabaseRestoreRuntimeConfig, stdout string) DatabaseRestoreRuntimeCapability {
	capability := restoreRuntimeCapabilityFromConfig(engine, cfg)
	extensions := []string{}
	preloads := []string{}
	mysqlPlugins := []string{}
	for _, line := range strings.Split(stdout, "\n") {
		line = strings.TrimSpace(line)
		if value, ok := strings.CutPrefix(line, "OPSHUB_RUNTIME_ENGINE="); ok {
			capability.Engine = normalizeDBType(value)
			continue
		}
		if value, ok := strings.CutPrefix(line, "OPSHUB_RUNTIME_IMAGE="); ok {
			capability.ContainerImage = strings.TrimSpace(value)
			continue
		}
		if value, ok := strings.CutPrefix(line, "OPSHUB_RUNTIME_VERSION="); ok {
			capability.Version = strings.TrimSpace(value)
			capability.VersionMajor = runtimeVersionMajor(capability.Version, 0, 0)
			continue
		}
		if value, ok := strings.CutPrefix(line, "OPSHUB_RUNTIME_DATADIR="); ok {
			capability.DataDirMountPath = normalizeRestoreRuntimeDataDir(engine, value)
			continue
		}
		if value, ok := strings.CutPrefix(line, "OPSHUB_RUNTIME_EXTENSION="); ok {
			value = strings.TrimSpace(value)
			if value != "" {
				extensions = append(extensions, value)
				if strings.EqualFold(value, "timescaledb") {
					preloads = append(preloads, value)
				}
			}
			continue
		}
		if value, ok := strings.CutPrefix(line, "OPSHUB_RUNTIME_PRELOAD_LIBRARY="); ok {
			value = strings.TrimSpace(value)
			if value != "" {
				preloads = append(preloads, value)
			}
			continue
		}
		if value, ok := strings.CutPrefix(line, "OPSHUB_RUNTIME_MYSQL_PLUGIN="); ok {
			value = strings.TrimSpace(value)
			if value != "" {
				mysqlPlugins = append(mysqlPlugins, value)
			}
		}
	}
	capability.AvailableExtensions = uniqueSortedStrings(extensions)
	capability.SharedPreloadLibraries = uniqueSortedStrings(preloads)
	capability.MySQLPlugins = uniqueSortedStrings(mysqlPlugins)
	return capability
}

func uniqueSortedStrings(values []string) []string {
	set := map[string]string{}
	for _, value := range values {
		value = strings.TrimSpace(value)
		if value == "" {
			continue
		}
		set[strings.ToLower(value)] = value
	}
	out := make([]string, 0, len(set))
	for _, value := range set {
		out = append(out, value)
	}
	sort.Strings(out)
	return out
}
