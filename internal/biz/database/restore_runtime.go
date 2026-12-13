package database

import (
	"encoding/json"
	"fmt"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
)

const (
	DatabaseRestoreRuntimeMatchPassed  = "passed"
	DatabaseRestoreRuntimeMatchWarning = "warning"
	DatabaseRestoreRuntimeMatchFailed  = "failed"

	defaultPostgreSQLRestoreDataDir = "/var/lib/postgresql/data"
	defaultMySQLRestoreDataDir      = "/var/lib/mysql"
)

type DatabaseRestoreRuntimeConfig struct {
	ContainerImage      string                                `json:"containerImage,omitempty" binding:"omitempty,max=255"`
	DataDirMountPath    string                                `json:"dataDirMountPath,omitempty" binding:"omitempty,max=500"`
	ListenContainerPort int                                   `json:"listenContainerPort,omitempty" binding:"omitempty,min=0,max=65535"`
	Env                 map[string]string                     `json:"env,omitempty"`
	CommandArgs         []string                              `json:"commandArgs,omitempty"`
	VolumeMounts        []DatabaseRestoreRuntimeVolumeMount   `json:"volumeMounts,omitempty"`
	ReadinessProbe      *DatabaseRestoreRuntimeReadinessProbe `json:"readinessProbe,omitempty"`
}

type DatabaseRestoreRuntimeVolumeMount struct {
	SourcePath     string `json:"sourcePath" binding:"required,max=1000"`
	ContainerPath  string `json:"containerPath" binding:"required,max=1000"`
	ReadOnly       bool   `json:"readOnly"`
	RequiredOnHost bool   `json:"requiredOnHost"`
}

type DatabaseRestoreRuntimeReadinessProbe struct {
	Type           string `json:"type,omitempty"`
	Database       string `json:"database,omitempty"`
	Username       string `json:"username,omitempty"`
	TimeoutSeconds int    `json:"timeoutSeconds,omitempty"`
}

type DatabaseRuntimeExtension struct {
	Name    string `json:"name"`
	Version string `json:"version,omitempty"`
	Schema  string `json:"schema,omitempty"`
}

type DatabaseRuntimeManifestPayload struct {
	Engine                 string                     `json:"engine"`
	Version                string                     `json:"version"`
	VersionMajor           int                        `json:"versionMajor,omitempty"`
	ServerVersionNum       int                        `json:"serverVersionNum,omitempty"`
	SourceContainerImage   string                     `json:"sourceContainerImage,omitempty"`
	RecommendedImage       string                     `json:"recommendedImage,omitempty"`
	RecommendedCommandArgs []string                   `json:"recommendedCommandArgs,omitempty"`
	DataDirectory          string                     `json:"dataDirectory,omitempty"`
	ConfigFile             string                     `json:"configFile,omitempty"`
	HBAFile                string                     `json:"hbaFile,omitempty"`
	SharedPreloadLibraries []string                   `json:"sharedPreloadLibraries,omitempty"`
	TimeZone               string                     `json:"timeZone,omitempty"`
	Encoding               string                     `json:"encoding,omitempty"`
	Locale                 string                     `json:"locale,omitempty"`
	WALSegmentSize         int64                      `json:"walSegmentSize,omitempty"`
	PostgreSQLSettings     map[string]string          `json:"postgresqlSettings,omitempty"`
	InstalledExtensions    []DatabaseRuntimeExtension `json:"installedExtensions,omitempty"`
	AvailableExtensions    []string                   `json:"availableExtensions,omitempty"`
	MySQLVariables         map[string]string          `json:"mysqlVariables,omitempty"`
	MySQLPlugins           []string                   `json:"mysqlPlugins,omitempty"`
	RuntimeNotes           []string                   `json:"runtimeNotes,omitempty"`
}

type DatabaseRestoreRuntimeCapability struct {
	Engine                 string   `json:"engine"`
	ContainerImage         string   `json:"containerImage"`
	Version                string   `json:"version,omitempty"`
	VersionMajor           int      `json:"versionMajor,omitempty"`
	ServerVersionNum       int      `json:"serverVersionNum,omitempty"`
	DataDirMountPath       string   `json:"dataDirMountPath,omitempty"`
	ListenContainerPort    int      `json:"listenContainerPort,omitempty"`
	CommandArgs            []string `json:"commandArgs,omitempty"`
	AvailableExtensions    []string `json:"availableExtensions,omitempty"`
	SharedPreloadLibraries []string `json:"sharedPreloadLibraries,omitempty"`
	MySQLPlugins           []string `json:"mysqlPlugins,omitempty"`
}

type DatabaseRestoreRuntimeMatchCheck struct {
	ID       string `json:"id"`
	Label    string `json:"label"`
	Status   string `json:"status"`
	Message  string `json:"message"`
	Blocking bool   `json:"blocking"`
}

type DatabaseRestoreRuntimeMatchResult struct {
	Status                 string                             `json:"status"`
	Engine                 string                             `json:"engine"`
	ContainerImage         string                             `json:"containerImage"`
	RecommendedImage       string                             `json:"recommendedImage,omitempty"`
	RecommendedCommandArgs []string                           `json:"recommendedCommandArgs,omitempty"`
	Checks                 []DatabaseRestoreRuntimeMatchCheck `json:"checks"`
}

func normalizeRestoreRuntimeConfig(engine string, input *DatabaseRestoreRuntimeConfig) (DatabaseRestoreRuntimeConfig, error) {
	engine = normalizeDBType(engine)
	cfg := DatabaseRestoreRuntimeConfig{}
	if input != nil {
		cfg = *input
	}
	cfg.ContainerImage = strings.TrimSpace(cfg.ContainerImage)
	if cfg.ContainerImage != "" && !isSafeRestoreContainerImage(cfg.ContainerImage) {
		return cfg, fmt.Errorf("恢复运行时容器镜像不合法")
	}
	cfg.DataDirMountPath = normalizeRestoreRuntimeDataDir(engine, cfg.DataDirMountPath)
	if cfg.ListenContainerPort <= 0 {
		cfg.ListenContainerPort = defaultRestoreRuntimeContainerPort(engine)
	}
	if cfg.ListenContainerPort <= 0 || cfg.ListenContainerPort > 65535 {
		return cfg, fmt.Errorf("恢复运行时容器监听端口不合法")
	}
	if cfg.Env == nil {
		cfg.Env = map[string]string{}
	}
	normalizedEnv := make(map[string]string, len(cfg.Env))
	for key, value := range cfg.Env {
		key = strings.TrimSpace(key)
		if !isSafeRestoreRuntimeEnvKey(key) {
			return cfg, fmt.Errorf("恢复运行时 env key 不合法: %s", key)
		}
		if isSecretLikeRuntimeEnvKey(key) {
			return cfg, fmt.Errorf("恢复运行时 env 禁止保存敏感字段: %s", key)
		}
		if strings.ContainsAny(value, "\x00\r\n") {
			return cfg, fmt.Errorf("恢复运行时 env value 不合法: %s", key)
		}
		normalizedEnv[key] = value
	}
	cfg.Env = normalizedEnv
	for _, arg := range cfg.CommandArgs {
		if !isSafeRestoreRuntimeArg(arg) {
			return cfg, fmt.Errorf("恢复运行时启动参数不合法: %s", trimText(arg, 80))
		}
	}
	for idx := range cfg.VolumeMounts {
		mount := &cfg.VolumeMounts[idx]
		mount.SourcePath = filepath.Clean(strings.TrimSpace(mount.SourcePath))
		mount.ContainerPath = filepath.Clean(strings.TrimSpace(mount.ContainerPath))
		if !isSafeRestoreRuntimePath(mount.SourcePath) || !isSafeRestoreRuntimePath(mount.ContainerPath) {
			return cfg, fmt.Errorf("恢复运行时 volume 路径不合法")
		}
		if isDangerousRestoreRuntimeMount(mount.SourcePath, mount.ContainerPath) {
			return cfg, fmt.Errorf("恢复运行时禁止挂载危险路径: %s", mount.SourcePath)
		}
		if !mount.ReadOnly {
			return cfg, fmt.Errorf("恢复运行时额外 volume 仅允许只读挂载")
		}
	}
	return cfg, nil
}

func defaultRestoreRuntimeConfig(engine string, source *DatabaseInstance, containerImage string) DatabaseRestoreRuntimeConfig {
	engine = normalizeDBType(engine)
	if containerImage == "" {
		if engine == DBTypePostgreSQL {
			containerImage = defaultPostgreSQLRestoreContainerImage(source, "")
		} else {
			containerImage = defaultRestoreContainerImage(source, "")
		}
	}
	cfg, _ := normalizeRestoreRuntimeConfig(engine, &DatabaseRestoreRuntimeConfig{
		ContainerImage:      containerImage,
		DataDirMountPath:    normalizeRestoreRuntimeDataDir(engine, ""),
		ListenContainerPort: defaultRestoreRuntimeContainerPort(engine),
	})
	return cfg
}

func mergeRestoreRuntimeConfig(base DatabaseRestoreRuntimeConfig, override *DatabaseRestoreRuntimeConfig) DatabaseRestoreRuntimeConfig {
	if override == nil {
		return base
	}
	out := base
	if strings.TrimSpace(override.ContainerImage) != "" {
		out.ContainerImage = strings.TrimSpace(override.ContainerImage)
	}
	if strings.TrimSpace(override.DataDirMountPath) != "" {
		out.DataDirMountPath = strings.TrimSpace(override.DataDirMountPath)
	}
	if override.ListenContainerPort > 0 {
		out.ListenContainerPort = override.ListenContainerPort
	}
	if override.Env != nil {
		out.Env = override.Env
	}
	if override.CommandArgs != nil {
		out.CommandArgs = override.CommandArgs
	}
	if override.VolumeMounts != nil {
		out.VolumeMounts = override.VolumeMounts
	}
	if override.ReadinessProbe != nil {
		out.ReadinessProbe = override.ReadinessProbe
	}
	return out
}

func normalizeRestoreRuntimeDataDir(engine, value string) string {
	value = filepath.Clean(strings.TrimSpace(value))
	if value == "." || value == "" {
		if normalizeDBType(engine) == DBTypePostgreSQL {
			return defaultPostgreSQLRestoreDataDir
		}
		return defaultMySQLRestoreDataDir
	}
	return value
}

func defaultRestoreRuntimeContainerPort(engine string) int {
	switch normalizeDBType(engine) {
	case DBTypePostgreSQL:
		return 5432
	default:
		return 3306
	}
}

func isSafeRestoreRuntimeEnvKey(value string) bool {
	if value == "" || len(value) > 120 {
		return false
	}
	matched, _ := regexp.MatchString(`^[A-Za-z_][A-Za-z0-9_]*$`, value)
	return matched
}

func isSecretLikeRuntimeEnvKey(value string) bool {
	lower := strings.ToLower(value)
	for _, token := range []string{"password", "passwd", "secret", "token", "private_key", "apikey", "api_key"} {
		if strings.Contains(lower, token) {
			return true
		}
	}
	return false
}

func isSafeRestoreRuntimeArg(value string) bool {
	value = strings.TrimSpace(value)
	if value == "" || len(value) > 500 || strings.ContainsAny(value, " \t\r\n\x00;$`|&<>") {
		return false
	}
	for _, r := range value {
		if r >= 'a' && r <= 'z' || r >= 'A' && r <= 'Z' || r >= '0' && r <= '9' || strings.ContainsRune("._/:@=,+-*", r) {
			continue
		}
		return false
	}
	return true
}

func isSafeRestoreRuntimePath(value string) bool {
	if value == "" || value == "." || !strings.HasPrefix(value, "/") || strings.ContainsAny(value, "\x00\r\n") {
		return false
	}
	return !strings.Contains(value, "..")
}

func isDangerousRestoreRuntimeMount(source, target string) bool {
	for _, path := range []string{source, target} {
		cleaned := filepath.Clean(path)
		if cleaned == "/" || cleaned == "/var/run/docker.sock" || cleaned == "/run/docker.sock" || strings.HasPrefix(cleaned, "/proc") || strings.HasPrefix(cleaned, "/sys") {
			return true
		}
	}
	return false
}

func restoreRuntimeDockerEnvArgs(cfg DatabaseRestoreRuntimeConfig) string {
	if len(cfg.Env) == 0 {
		return ""
	}
	keys := make([]string, 0, len(cfg.Env))
	for key := range cfg.Env {
		keys = append(keys, key)
	}
	sort.Strings(keys)
	parts := make([]string, 0, len(keys)*2)
	for _, key := range keys {
		parts = append(parts, "-e", key+"="+cfg.Env[key])
	}
	return shellArgs(parts)
}

func restoreRuntimeDockerVolumeArgs(cfg DatabaseRestoreRuntimeConfig) string {
	if len(cfg.VolumeMounts) == 0 {
		return ""
	}
	parts := make([]string, 0, len(cfg.VolumeMounts)*2)
	for _, mount := range cfg.VolumeMounts {
		mode := "ro"
		if !mount.ReadOnly {
			mode = "rw"
		}
		parts = append(parts, "-v", mount.SourcePath+":"+mount.ContainerPath+":"+mode)
	}
	return shellArgs(parts)
}

func restoreRuntimeCommandArgs(cfg DatabaseRestoreRuntimeConfig) string {
	if len(cfg.CommandArgs) == 0 {
		return ""
	}
	return " " + strings.Join(cfg.CommandArgs, " ")
}

func shellArgs(values []string) string {
	if len(values) == 0 {
		return ""
	}
	parts := make([]string, 0, len(values))
	for _, value := range values {
		parts = append(parts, shellSingleQuote(value))
	}
	return " " + strings.Join(parts, " ")
}

func matchRestoreRuntime(manifest DatabaseRuntimeManifestPayload, capability DatabaseRestoreRuntimeCapability) DatabaseRestoreRuntimeMatchResult {
	engine := normalizeDBType(firstNonEmpty(capability.Engine, manifest.Engine))
	recommended := recommendRestoreRuntimeConfigFromManifest(manifest)
	result := DatabaseRestoreRuntimeMatchResult{
		Status:                 DatabaseRestoreRuntimeMatchPassed,
		Engine:                 engine,
		ContainerImage:         capability.ContainerImage,
		RecommendedImage:       recommended.ContainerImage,
		RecommendedCommandArgs: recommended.CommandArgs,
	}
	add := func(id, label, status, message string, blocking bool) {
		result.Checks = append(result.Checks, DatabaseRestoreRuntimeMatchCheck{ID: id, Label: label, Status: status, Message: message, Blocking: blocking})
		if blocking {
			result.Status = DatabaseRestoreRuntimeMatchFailed
			return
		}
		if status == DatabaseRestoreRuntimeMatchWarning && result.Status == DatabaseRestoreRuntimeMatchPassed {
			result.Status = DatabaseRestoreRuntimeMatchWarning
		}
	}
	sourceMajor := runtimeVersionMajor(manifest.Version, manifest.ServerVersionNum, manifest.VersionMajor)
	imageMajor := runtimeVersionMajor(capability.Version, capability.ServerVersionNum, capability.VersionMajor)
	if strings.TrimSpace(manifest.Version) == "" && sourceMajor == 0 {
		add("manifest_missing", "源库画像", DatabaseRestoreRuntimeMatchWarning, "尚未采集源库恢复运行时画像，建议先执行源库 Runtime 采集", false)
	}
	if sourceMajor > 0 && imageMajor > 0 && sourceMajor != imageMajor {
		add("version_major_mismatch", "主版本", DatabaseRestoreRuntimeMatchFailed, fmt.Sprintf("源库主版本 %d 与恢复镜像主版本 %d 不一致", sourceMajor, imageMajor), true)
	} else {
		add("version_major", "主版本", DatabaseRestoreRuntimeMatchPassed, "主版本匹配或无需强校验", false)
	}
	if engine == DBTypePostgreSQL {
		available := stringSet(capability.AvailableExtensions)
		preloadAvailable := stringSet(capability.SharedPreloadLibraries)
		hasExtensionCatalog := len(available) > 0 || len(preloadAvailable) > 0
		if !hasExtensionCatalog && (len(manifest.InstalledExtensions) > 0 || len(manifest.SharedPreloadLibraries) > 0) {
			add("capability_unknown", "镜像能力", DatabaseRestoreRuntimeMatchWarning, "恢复镜像尚未登记扩展能力，建议先执行 Profile 检测", false)
		}
		if recommended.ContainerImage != "" && capability.ContainerImage != "" && !runtimeImageLooksCompatibleWithRecommendation(capability.ContainerImage, recommended.ContainerImage) {
			add("recommended_image", "推荐镜像", DatabaseRestoreRuntimeMatchWarning, fmt.Sprintf("建议使用 %s 或等价自定义镜像，以匹配源库插件/运行时", recommended.ContainerImage), false)
		}
		requiredPreloads := []string{}
		missingPreloads := []string{}
		commandPreloads := postgresRuntimeCommandPreloadLibraries(capability.CommandArgs)
		configExternal := isPostgreSQLConfigExternalToDataDir(manifest)
		for _, lib := range manifest.SharedPreloadLibraries {
			lib = strings.TrimSpace(lib)
			if lib == "" {
				continue
			}
			requiredPreloads = append(requiredPreloads, lib)
			if hasExtensionCatalog && !available[strings.ToLower(lib)] && !preloadAvailable[strings.ToLower(lib)] {
				missingPreloads = append(missingPreloads, lib)
				add("missing_preload_library", "shared_preload_libraries", DatabaseRestoreRuntimeMatchFailed, "恢复镜像缺少 preload library: "+lib, true)
			}
			if !commandPreloads[strings.ToLower(lib)] {
				status := DatabaseRestoreRuntimeMatchWarning
				blocking := false
				message := "恢复启动参数未显式设置 shared_preload_libraries=" + lib + "；若源库配置不随 PGDATA 恢复，启动可能失败"
				if configExternal {
					status = DatabaseRestoreRuntimeMatchFailed
					blocking = true
					message = "源库 postgresql.conf 不在 data_directory 内，恢复启动参数必须显式设置 shared_preload_libraries=" + lib
				}
				add("missing_preload_start_arg", "启动参数", status, message, blocking)
			}
		}
		if hasExtensionCatalog && len(requiredPreloads) > 0 && len(missingPreloads) == 0 {
			add("preload_libraries", "shared_preload_libraries", DatabaseRestoreRuntimeMatchPassed, "恢复镜像支持 preload library: "+strings.Join(requiredPreloads, ", "), false)
		}
		requiredExtensions := []string{}
		missingExtensions := []string{}
		for _, ext := range manifest.InstalledExtensions {
			name := strings.TrimSpace(ext.Name)
			if name == "" || strings.EqualFold(name, "plpgsql") {
				continue
			}
			requiredExtensions = append(requiredExtensions, name)
			if hasExtensionCatalog && !available[strings.ToLower(name)] {
				missingExtensions = append(missingExtensions, name)
				add("missing_extension", "PostgreSQL extension", DatabaseRestoreRuntimeMatchFailed, "恢复镜像缺少 extension: "+name, true)
			}
			if !hasExtensionCatalog && postgreSQLKnownExternalExtension(name) && !runtimeImageLikelyContainsPostgreSQLExtension(capability.ContainerImage, name) {
				add("missing_known_extension", "PostgreSQL extension", DatabaseRestoreRuntimeMatchFailed, fmt.Sprintf("源库使用 %s，但当前镜像 %s 疑似不包含该扩展；请绑定已检测的 Runtime Profile 或使用匹配镜像", name, firstNonEmpty(capability.ContainerImage, "-")), true)
			}
		}
		if hasExtensionCatalog && len(requiredExtensions) > 0 && len(missingExtensions) == 0 {
			add("postgresql_extensions", "PostgreSQL extension", DatabaseRestoreRuntimeMatchPassed, "恢复镜像支持 extension: "+strings.Join(requiredExtensions, ", "), false)
		}
		if len(requiredExtensions) == 0 && len(requiredPreloads) == 0 {
			add("postgresql_runtime_simple", "PostgreSQL runtime", DatabaseRestoreRuntimeMatchPassed, "源库未发现需要特殊镜像的扩展或 preload library", false)
		}
	}
	if engine == DBTypeMySQL || engine == DBTypeMariaDB {
		vars := manifest.MySQLVariables
		if vars == nil {
			vars = map[string]string{}
		}
		args := mysqlRuntimeCommandArgMap(capability.CommandArgs)
		if value := strings.TrimSpace(vars["lower_case_table_names"]); value != "" && value != "0" {
			if args["lower_case_table_names"] != value {
				add("mysql_lower_case_table_names", "lower_case_table_names", DatabaseRestoreRuntimeMatchWarning, "源库 lower_case_table_names="+value+"，恢复容器建议显式追加 --lower_case_table_names="+value, false)
			}
		}
		if value := strings.TrimSpace(vars["innodb_page_size"]); value != "" && value != "16384" && value != "16K" && value != "16k" {
			if args["innodb_page_size"] != value {
				add("mysql_innodb_page_size", "innodb_page_size", DatabaseRestoreRuntimeMatchFailed, "源库 innodb_page_size="+value+"，恢复容器必须使用兼容 page size 启动参数", true)
			}
		}
	}
	if result.Status == "" {
		result.Status = DatabaseRestoreRuntimeMatchPassed
	}
	return result
}

func runtimeVersionMajor(version string, serverVersionNum, configured int) int {
	if configured > 0 {
		return configured
	}
	if serverVersionNum > 0 {
		return serverVersionNum / 10000
	}
	major, _ := parseMajorMinorVersion(version)
	return major
}

func stringSet(values []string) map[string]bool {
	result := make(map[string]bool, len(values))
	for _, value := range values {
		value = strings.TrimSpace(strings.ToLower(value))
		if value != "" {
			result[value] = true
		}
	}
	return result
}

func recommendRestoreRuntimeConfigFromManifest(manifest DatabaseRuntimeManifestPayload) DatabaseRestoreRuntimeConfig {
	engine := normalizeDBType(manifest.Engine)
	major := runtimeVersionMajor(manifest.Version, manifest.ServerVersionNum, manifest.VersionMajor)
	cfg := DatabaseRestoreRuntimeConfig{}
	switch engine {
	case DBTypePostgreSQL:
		cfg.ContainerImage = strings.TrimSpace(manifest.SourceContainerImage)
		if cfg.ContainerImage == "" {
			hasPostGIS := runtimeManifestHasExtension(manifest, "postgis")
			hasTimescale := runtimeManifestHasExtension(manifest, "timescaledb") || runtimeStringListContains(manifest.SharedPreloadLibraries, "timescaledb")
			hasCitus := runtimeManifestHasExtension(manifest, "citus") || runtimeStringListContains(manifest.SharedPreloadLibraries, "citus")
			switch {
			case hasPostGIS && hasTimescale:
				if major > 0 {
					cfg.ContainerImage = fmt.Sprintf("postgres:%d", major)
				} else {
					cfg.ContainerImage = "postgres:latest"
				}
			case hasPostGIS:
				if major > 0 {
					cfg.ContainerImage = fmt.Sprintf("postgis/postgis:%d-3.5", major)
				} else {
					cfg.ContainerImage = "postgis/postgis:latest"
				}
			case hasTimescale:
				if major > 0 {
					cfg.ContainerImage = fmt.Sprintf("timescale/timescaledb:latest-pg%d", major)
				} else {
					cfg.ContainerImage = "timescale/timescaledb:latest-pg"
				}
			case hasCitus:
				if major > 0 {
					cfg.ContainerImage = fmt.Sprintf("citusdata/citus:%d", major)
				} else {
					cfg.ContainerImage = "citusdata/citus:latest"
				}
			default:
				if major > 0 {
					cfg.ContainerImage = fmt.Sprintf("postgres:%d", major)
				} else {
					cfg.ContainerImage = "postgres:latest"
				}
			}
		}
		if len(manifest.SharedPreloadLibraries) > 0 {
			cfg.CommandArgs = []string{"-c", "shared_preload_libraries=" + strings.Join(uniqueSortedStrings(manifest.SharedPreloadLibraries), ",")}
		}
	case DBTypeMySQL, DBTypeMariaDB:
		cfg.ContainerImage = strings.TrimSpace(manifest.SourceContainerImage)
		if cfg.ContainerImage == "" {
			version := manifest.Version
			if engine == DBTypeMariaDB {
				if major > 0 {
					_, minor := parseMajorMinorVersion(version)
					cfg.ContainerImage = fmt.Sprintf("mariadb:%d.%d", major, minor)
				} else {
					cfg.ContainerImage = "mariadb:latest"
				}
			} else if major == 8 {
				_, minor := parseMajorMinorVersion(version)
				if minor >= 4 {
					cfg.ContainerImage = "mysql:8.4"
				} else {
					cfg.ContainerImage = "mysql:8.0"
				}
			} else if major == 5 {
				cfg.ContainerImage = "mysql:5.7"
			} else {
				cfg.ContainerImage = "mysql:8.0"
			}
		}
		vars := manifest.MySQLVariables
		args := []string{}
		if value := strings.TrimSpace(vars["lower_case_table_names"]); value != "" && value != "0" {
			args = append(args, "--lower_case_table_names="+value)
		}
		if value := strings.TrimSpace(vars["innodb_page_size"]); value != "" && value != "16384" && value != "16K" && value != "16k" {
			args = append(args, "--innodb_page_size="+value)
		}
		cfg.CommandArgs = args
	}
	return cfg
}

func runtimeManifestHasExtension(manifest DatabaseRuntimeManifestPayload, name string) bool {
	name = strings.ToLower(strings.TrimSpace(name))
	for _, ext := range manifest.InstalledExtensions {
		if strings.ToLower(strings.TrimSpace(ext.Name)) == name {
			return true
		}
	}
	return false
}

func runtimeStringListContains(values []string, expected string) bool {
	expected = strings.ToLower(strings.TrimSpace(expected))
	if expected == "" {
		return false
	}
	for _, value := range values {
		if strings.ToLower(strings.TrimSpace(value)) == expected {
			return true
		}
	}
	return false
}

func runtimeImageLooksCompatibleWithRecommendation(image, recommended string) bool {
	image = strings.ToLower(strings.TrimSpace(image))
	recommended = strings.ToLower(strings.TrimSpace(recommended))
	if image == "" || recommended == "" {
		return true
	}
	if image == recommended {
		return true
	}
	for _, token := range []string{"postgis", "timescale", "timescaledb", "citus"} {
		if strings.Contains(recommended, token) && !strings.Contains(image, token) {
			return false
		}
	}
	return true
}

func postgreSQLKnownExternalExtension(name string) bool {
	switch strings.ToLower(strings.TrimSpace(name)) {
	case "postgis", "postgis_raster", "postgis_topology", "timescaledb", "timescaledb_toolkit", "citus", "pg_partman", "pg_cron", "pgvector", "vector", "pgrouting":
		return true
	default:
		return false
	}
}

func runtimeImageLikelyContainsPostgreSQLExtension(image, extension string) bool {
	image = strings.ToLower(strings.TrimSpace(image))
	extension = strings.ToLower(strings.TrimSpace(extension))
	if image == "" || extension == "" {
		return false
	}
	switch extension {
	case "postgis", "postgis_raster", "postgis_topology", "pgrouting":
		return strings.Contains(image, "postgis")
	case "timescaledb", "timescaledb_toolkit":
		return strings.Contains(image, "timescale") || strings.Contains(image, "timescaledb")
	case "citus":
		return strings.Contains(image, "citus")
	case "pgvector", "vector":
		return strings.Contains(image, "vector")
	case "pg_cron":
		return strings.Contains(image, "cron")
	case "pg_partman":
		return strings.Contains(image, "partman")
	default:
		return false
	}
}

func postgresRuntimeCommandPreloadLibraries(args []string) map[string]bool {
	result := map[string]bool{}
	for idx, arg := range args {
		arg = strings.TrimSpace(arg)
		if arg == "" {
			continue
		}
		value := ""
		if strings.HasPrefix(arg, "shared_preload_libraries=") {
			value = strings.TrimPrefix(arg, "shared_preload_libraries=")
		} else if strings.HasPrefix(arg, "-cshared_preload_libraries=") {
			value = strings.TrimPrefix(arg, "-cshared_preload_libraries=")
		} else if arg == "-c" && idx+1 < len(args) && strings.HasPrefix(strings.TrimSpace(args[idx+1]), "shared_preload_libraries=") {
			value = strings.TrimPrefix(strings.TrimSpace(args[idx+1]), "shared_preload_libraries=")
		}
		for _, item := range splitRuntimeCSV(value) {
			result[strings.ToLower(item)] = true
		}
	}
	return result
}

func isPostgreSQLConfigExternalToDataDir(manifest DatabaseRuntimeManifestPayload) bool {
	configFile := filepath.Clean(strings.TrimSpace(manifest.ConfigFile))
	dataDir := filepath.Clean(strings.TrimSpace(manifest.DataDirectory))
	if configFile == "." || dataDir == "." || configFile == "" || dataDir == "" {
		return false
	}
	return configFile != dataDir && !strings.HasPrefix(configFile, strings.TrimRight(dataDir, "/")+"/")
}

func mysqlRuntimeCommandArgMap(args []string) map[string]string {
	result := map[string]string{}
	for _, arg := range args {
		arg = strings.TrimSpace(strings.TrimLeft(arg, "-"))
		if arg == "" {
			continue
		}
		key, value, ok := strings.Cut(arg, "=")
		if !ok {
			continue
		}
		key = strings.ReplaceAll(strings.ToLower(strings.TrimSpace(key)), "-", "_")
		result[key] = strings.TrimSpace(value)
	}
	return result
}

func restoreRuntimeConfigJSON(cfg DatabaseRestoreRuntimeConfig) string {
	data, _ := json.Marshal(cfg)
	return string(data)
}

func restoreRuntimeMatchJSON(result DatabaseRestoreRuntimeMatchResult) string {
	data, _ := json.Marshal(result)
	return string(data)
}

func restoreRuntimeCapabilityFromConfig(engine string, cfg DatabaseRestoreRuntimeConfig) DatabaseRestoreRuntimeCapability {
	major, _ := parseMajorMinorVersion(cfg.ContainerImage)
	return DatabaseRestoreRuntimeCapability{
		Engine:              normalizeDBType(engine),
		ContainerImage:      cfg.ContainerImage,
		VersionMajor:        major,
		DataDirMountPath:    cfg.DataDirMountPath,
		ListenContainerPort: cfg.ListenContainerPort,
		CommandArgs:         append([]string{}, cfg.CommandArgs...),
	}
}

func parseRuntimeJSON[T any](value string) T {
	var out T
	_ = json.Unmarshal([]byte(value), &out)
	return out
}
