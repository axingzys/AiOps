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

package conf

import (
	"fmt"
	"strings"

	"github.com/spf13/viper"
)

// Config 全局配置
type Config struct {
	Server         ServerConfig         `mapstructure:"server"`
	Database       DatabaseConfig       `mapstructure:"database"`
	Redis          RedisConfig          `mapstructure:"redis"`
	Desktop        DesktopConfig        `mapstructure:"desktop"`
	Terminal       TerminalConfig       `mapstructure:"terminal"`
	Agent          AgentConfig          `mapstructure:"agent"`
	HostInspection HostInspectionConfig `mapstructure:"host_inspection"`
	CloudBilling   CloudBillingConfig   `mapstructure:"cloud_billing"`
	Virtualization VirtualizationConfig `mapstructure:"virtualization"`
	Monitoring     MonitoringConfig     `mapstructure:"monitoring"`
	Log            LogConfig            `mapstructure:"log"`
}

// ServerConfig 服务器配置
type ServerConfig struct {
	Mode         string `mapstructure:"mode"` // debug, release, test
	HttpPort     int    `mapstructure:"http_port"`
	RPCPort      int    `mapstructure:"rpc_port"`
	ReadTimeout  int    `mapstructure:"read_timeout"`  // 毫秒
	WriteTimeout int    `mapstructure:"write_timeout"` // 毫秒
	JWTSecret    string `mapstructure:"jwt_secret"`    // JWT密钥
	ExternalURL  string `mapstructure:"external_url"`  // 外部访问URL，用于OAuth2 issuer
	FrontendURL  string `mapstructure:"frontend_url"`  // 前端URL，用于OAuth2登录重定向
}

// GetOAuth2Issuer 获取OAuth2 issuer URL
// 本地开发时使用后端端口，因为 Jenkins 服务器端需要直接调用 token endpoint
func (c *ServerConfig) GetOAuth2Issuer() string {
	if c.ExternalURL != "" {
		return c.ExternalURL
	}
	// 本地开发默认使用后端端口
	return fmt.Sprintf("http://localhost:%d", c.HttpPort)
}

// GetFrontendURL 获取前端URL
func (c *ServerConfig) GetFrontendURL() string {
	if c.FrontendURL != "" {
		return c.FrontendURL
	}
	if c.ExternalURL != "" {
		return c.ExternalURL
	}
	// 本地开发默认使用 Vite 端口
	return "http://localhost:5173"
}

// DatabaseConfig 数据库配置
type DatabaseConfig struct {
	Driver          string `mapstructure:"driver"`
	Host            string `mapstructure:"host"`
	Port            int    `mapstructure:"port"`
	Database        string `mapstructure:"database"`
	Username        string `mapstructure:"username"`
	Password        string `mapstructure:"password"`
	MaxIdleConns    int    `mapstructure:"max_idle_conns"`
	MaxOpenConns    int    `mapstructure:"max_open_conns"`
	ConnMaxLifetime int    `mapstructure:"conn_max_lifetime"` // 秒
}

// RedisConfig Redis配置
type RedisConfig struct {
	Host        string `mapstructure:"host"`
	Port        int    `mapstructure:"port"`
	Password    string `mapstructure:"password"`
	DB          int    `mapstructure:"db"`
	PoolSize    int    `mapstructure:"pool_size"`
	MinIdleConn int    `mapstructure:"min_idle_conn"`
}

// DesktopConfig 远程桌面配置
type DesktopConfig struct {
	Enabled                          bool   `mapstructure:"enabled"`
	Provider                         string `mapstructure:"provider"`
	GatewayURL                       string `mapstructure:"gateway_url"`
	GatewayProvisionerPrivateKeyFile string `mapstructure:"gateway_provisioner_private_key_file"`
	GatewayTLSCAFile                 string `mapstructure:"gateway_tls_ca_file"`
	SiteRelayHost                    string `mapstructure:"site_relay_host"`
	TokenTTLSeconds                  int    `mapstructure:"token_ttl_seconds"`
	RecordingPath                    string `mapstructure:"recording_path"`
	DisableUpload                    bool   `mapstructure:"disable_upload"`
	DisableDownload                  bool   `mapstructure:"disable_download"`
}

type TerminalConfig struct {
	RecordingPath string `mapstructure:"recording_path"`
}

func (c *TerminalConfig) GetRecordingPath() string {
	if strings.TrimSpace(c.RecordingPath) == "" {
		return "./data/terminal-recordings"
	}
	return c.RecordingPath
}

type AgentConfig struct {
	Enabled                                bool   `mapstructure:"enabled"`
	BundleDir                              string `mapstructure:"bundle_dir"`
	DefaultInstallPath                     string `mapstructure:"default_install_path"`
	DefaultListenPort                      int    `mapstructure:"default_listen_port"`
	BinaryName                             string `mapstructure:"binary_name"`
	ServicePrefix                          string `mapstructure:"service_prefix"`
	ReportIntervalSeconds                  int    `mapstructure:"report_interval_seconds"`
	SiteGatewayWindowsOnlineUpgradeEnabled bool   `mapstructure:"site_gateway_windows_online_upgrade_enabled"`
}

func (c *AgentConfig) GetBundleDir() string {
	if strings.TrimSpace(c.BundleDir) == "" {
		return "./agent-bundles"
	}
	return c.BundleDir
}

func (c *AgentConfig) GetDefaultInstallPath() string {
	if strings.TrimSpace(c.DefaultInstallPath) == "" {
		return "/opt/opshub-agent"
	}
	return c.DefaultInstallPath
}

func (c *AgentConfig) GetDefaultListenPort() int {
	if c.DefaultListenPort <= 0 {
		return 19100
	}
	return c.DefaultListenPort
}

func (c *AgentConfig) GetBinaryName() string {
	if strings.TrimSpace(c.BinaryName) == "" {
		return "opshub-agent"
	}
	return c.BinaryName
}

func (c *AgentConfig) GetServicePrefix() string {
	if strings.TrimSpace(c.ServicePrefix) == "" {
		return "opshub-agent"
	}
	return c.ServicePrefix
}

func (c *AgentConfig) GetReportIntervalSeconds() int {
	if c.ReportIntervalSeconds <= 0 {
		return 60
	}
	return c.ReportIntervalSeconds
}

type HostInspectionConfig struct {
	WorkerEnabled                       bool `mapstructure:"worker_enabled"`
	WorkerIntervalSeconds               int  `mapstructure:"worker_interval_seconds"`
	ScheduleEnabled                     bool `mapstructure:"schedule_enabled"`
	ScheduleScanIntervalSeconds         int  `mapstructure:"schedule_scan_interval_seconds"`
	ScheduleNotificationIntervalSeconds int  `mapstructure:"schedule_notification_interval_seconds"`
	MaxBatchHosts                       int  `mapstructure:"max_batch_hosts"`
	DefaultBatchConcurrency             int  `mapstructure:"default_batch_concurrency"`
	MaxBatchConcurrency                 int  `mapstructure:"max_batch_concurrency"`
	PrometheusQueryConcurrency          int  `mapstructure:"prometheus_query_concurrency"`
	ReportTimeoutSeconds                int  `mapstructure:"report_timeout_seconds"`
	AgentStaleMultiplier                int  `mapstructure:"agent_stale_multiplier"`
	AgentHeartbeatStaleSeconds          int  `mapstructure:"agent_heartbeat_stale_seconds"`
	AgentInventoryStaleSeconds          int  `mapstructure:"agent_inventory_stale_seconds"`
	HostCollectStaleHours               int  `mapstructure:"host_collect_stale_hours"`
	RetentionDays                       int  `mapstructure:"retention_days"`
	MaxReportsPerHost                   int  `mapstructure:"max_reports_per_host"`
	BatchRetentionDays                  int  `mapstructure:"batch_retention_days"`
}

func (c HostInspectionConfig) IsWorkerEnabled() bool {
	return c.WorkerEnabled
}

func (c HostInspectionConfig) GetWorkerIntervalSeconds() int {
	if c.WorkerIntervalSeconds <= 0 {
		return 5
	}
	return c.WorkerIntervalSeconds
}

func (c HostInspectionConfig) IsScheduleEnabled() bool {
	return c.ScheduleEnabled
}

func (c HostInspectionConfig) GetScheduleScanIntervalSeconds() int {
	if c.ScheduleScanIntervalSeconds <= 0 {
		return 30
	}
	return c.ScheduleScanIntervalSeconds
}

func (c HostInspectionConfig) GetScheduleNotificationIntervalSeconds() int {
	if c.ScheduleNotificationIntervalSeconds <= 0 {
		return 30
	}
	return c.ScheduleNotificationIntervalSeconds
}

func (c HostInspectionConfig) GetMaxBatchHosts() int {
	if c.MaxBatchHosts <= 0 {
		return 200
	}
	return c.MaxBatchHosts
}

func (c HostInspectionConfig) GetDefaultBatchConcurrency() int {
	if c.DefaultBatchConcurrency <= 0 {
		return 5
	}
	return c.DefaultBatchConcurrency
}

func (c HostInspectionConfig) GetMaxBatchConcurrency() int {
	if c.MaxBatchConcurrency <= 0 {
		return 20
	}
	return c.MaxBatchConcurrency
}

func (c HostInspectionConfig) GetPrometheusQueryConcurrency() int {
	if c.PrometheusQueryConcurrency <= 0 {
		return 2
	}
	if c.PrometheusQueryConcurrency > 3 {
		return 3
	}
	return c.PrometheusQueryConcurrency
}

func (c HostInspectionConfig) GetReportTimeoutSeconds() int {
	if c.ReportTimeoutSeconds <= 0 {
		return 120
	}
	return c.ReportTimeoutSeconds
}

func (c HostInspectionConfig) GetAgentStaleMultiplier() int {
	if c.AgentStaleMultiplier <= 0 {
		return 3
	}
	return c.AgentStaleMultiplier
}

func (c HostInspectionConfig) GetAgentHeartbeatStaleSeconds() int {
	return c.AgentHeartbeatStaleSeconds
}

func (c HostInspectionConfig) GetAgentInventoryStaleSeconds() int {
	return c.AgentInventoryStaleSeconds
}

func (c HostInspectionConfig) GetHostCollectStaleHours() int {
	if c.HostCollectStaleHours <= 0 {
		return 24
	}
	return c.HostCollectStaleHours
}

// CloudBillingConfig controls scheduled cloud bill collection. It is disabled
// by default so adding this feature never triggers a provider API call until an
// operator explicitly enables it.
type CloudBillingConfig struct {
	Enabled                  bool   `mapstructure:"enabled"`
	Timezone                 string `mapstructure:"timezone"`
	DailySyncAt              string `mapstructure:"daily_sync_at"`
	MonthlyReconcileAt       string `mapstructure:"monthly_reconcile_at"`
	MonthlyReconcileDays     int    `mapstructure:"monthly_reconcile_days"`
	WorkerScanSeconds        int    `mapstructure:"worker_scan_seconds"`
	WorkerConcurrency        int    `mapstructure:"worker_concurrency"`
	TaskTimeoutSeconds       int    `mapstructure:"task_timeout_seconds"`
	RetryMaxAttempts         int    `mapstructure:"retry_max_attempts"`
	RetryInitialDelayMinutes int    `mapstructure:"retry_initial_delay_minutes"`
	RetryMaxDelayMinutes     int    `mapstructure:"retry_max_delay_minutes"`
	MaxRecordsPerSync        int    `mapstructure:"max_records_per_sync"`

	// Deprecated: retained for compatibility with prior interval-based auto-sync
	// deployments. New schedulers should use the calendar and worker settings
	// above instead.
	SyncIntervalMinutes int `mapstructure:"sync_interval_minutes"`
	InitialDelaySeconds int `mapstructure:"initial_delay_seconds"`
}

func (c CloudBillingConfig) GetTimezone() string {
	if timezone := strings.TrimSpace(c.Timezone); timezone != "" {
		return timezone
	}
	return "Asia/Shanghai"
}

func (c CloudBillingConfig) GetDailySyncAt() string {
	if syncAt := strings.TrimSpace(c.DailySyncAt); syncAt != "" {
		return syncAt
	}
	return "02:20"
}

func (c CloudBillingConfig) GetMonthlyReconcileAt() string {
	if reconcileAt := strings.TrimSpace(c.MonthlyReconcileAt); reconcileAt != "" {
		return reconcileAt
	}
	return "03:10"
}

func (c CloudBillingConfig) GetMonthlyReconcileDays() int {
	if c.MonthlyReconcileDays <= 0 {
		return 7
	}
	return c.MonthlyReconcileDays
}

func (c CloudBillingConfig) GetWorkerScanSeconds() int {
	if c.WorkerScanSeconds <= 0 {
		return 30
	}
	return c.WorkerScanSeconds
}

func (c CloudBillingConfig) GetWorkerConcurrency() int {
	if c.WorkerConcurrency <= 0 {
		return 3
	}
	return c.WorkerConcurrency
}

func (c CloudBillingConfig) GetTaskTimeoutSeconds() int {
	if c.TaskTimeoutSeconds <= 0 {
		return 600
	}
	return c.TaskTimeoutSeconds
}

func (c CloudBillingConfig) GetRetryMaxAttempts() int {
	if c.RetryMaxAttempts <= 0 {
		return 4
	}
	return c.RetryMaxAttempts
}

func (c CloudBillingConfig) GetRetryInitialDelayMinutes() int {
	if c.RetryInitialDelayMinutes <= 0 {
		return 15
	}
	return c.RetryInitialDelayMinutes
}

func (c CloudBillingConfig) GetRetryMaxDelayMinutes() int {
	if c.RetryMaxDelayMinutes <= 0 {
		return 240
	}
	return c.RetryMaxDelayMinutes
}

func (c CloudBillingConfig) GetSyncIntervalMinutes() int {
	if c.SyncIntervalMinutes <= 0 {
		return 360
	}
	return c.SyncIntervalMinutes
}

func (c CloudBillingConfig) GetInitialDelaySeconds() int {
	if c.InitialDelaySeconds < 0 {
		return 30
	}
	return c.InitialDelaySeconds
}

func (c CloudBillingConfig) GetMaxRecordsPerSync() int {
	if c.MaxRecordsPerSync <= 0 {
		return 200000
	}
	return c.MaxRecordsPerSync
}

type VirtualizationConfig struct {
	Sync VirtualizationSyncConfig `mapstructure:"sync"`
}

type VirtualizationSyncConfig struct {
	Enabled                bool `mapstructure:"enabled"`
	IntervalSeconds        int  `mapstructure:"interval_seconds"`
	InitialDelaySeconds    int  `mapstructure:"initial_delay_seconds"`
	PlatformTimeoutSeconds int  `mapstructure:"platform_timeout_seconds"`
	Concurrency            int  `mapstructure:"concurrency"`
}

func (c *VirtualizationSyncConfig) GetIntervalSeconds() int {
	if c.IntervalSeconds <= 0 {
		return 60
	}
	return c.IntervalSeconds
}

func (c *VirtualizationSyncConfig) GetInitialDelaySeconds() int {
	if c.InitialDelaySeconds < 0 {
		return 15
	}
	return c.InitialDelaySeconds
}

func (c *VirtualizationSyncConfig) GetPlatformTimeoutSeconds() int {
	if c.PlatformTimeoutSeconds <= 0 {
		return 300
	}
	return c.PlatformTimeoutSeconds
}

func (c *VirtualizationSyncConfig) GetConcurrency() int {
	if c.Concurrency <= 0 {
		return 4
	}
	return c.Concurrency
}

type MonitoringConfig struct {
	Prometheus PrometheusConfig `mapstructure:"prometheus"`
}

type PrometheusConfig struct {
	Enabled             bool   `mapstructure:"enabled"`
	BaseURL             string `mapstructure:"base_url"`
	FileSDDir           string `mapstructure:"file_sd_dir"`
	QueryTimeoutSeconds int    `mapstructure:"query_timeout_seconds"`

	SiteGatewayReceiverURL    string `mapstructure:"site_gateway_receiver_url"`
	SiteAgentReportListenAddr string `mapstructure:"site_agent_report_listen_addr"`
}

func (c *PrometheusConfig) GetBaseURL() string {
	if strings.TrimSpace(c.BaseURL) == "" {
		return "http://127.0.0.1:19090"
	}
	return strings.TrimRight(c.BaseURL, "/")
}

func (c *PrometheusConfig) GetFileSDDir() string {
	if strings.TrimSpace(c.FileSDDir) == "" {
		return "./data/prometheus/file_sd"
	}
	return c.FileSDDir
}

func (c *PrometheusConfig) GetQueryTimeoutSeconds() int {
	if c.QueryTimeoutSeconds <= 0 {
		return 10
	}
	return c.QueryTimeoutSeconds
}

// LogConfig 日志配置
type LogConfig struct {
	Level      string `mapstructure:"level"`
	Filename   string `mapstructure:"filename"`
	MaxSize    int    `mapstructure:"max_size"` // MB
	MaxBackups int    `mapstructure:"max_backups"`
	MaxAge     int    `mapstructure:"max_age"` // days
	Compress   bool   `mapstructure:"compress"`
	Console    bool   `mapstructure:"console"`
}

var globalConfig *Config

// Load 加载配置
func Load(configPath string) (*Config, error) {
	v := viper.New()

	// 设置配置文件
	v.SetConfigFile(configPath)
	v.SetConfigType("yaml")
	v.SetDefault("desktop.enabled", false)
	v.SetDefault("desktop.provider", "ironrdp")
	v.SetDefault("desktop.token_ttl_seconds", 60)
	v.SetDefault("desktop.gateway_url", "http://desktop-gateway:7171")
	v.SetDefault("desktop.gateway_provisioner_private_key_file", "/run/secrets/opshub/desktop-gateway/provisioner.key")
	v.SetDefault("desktop.gateway_tls_ca_file", "")
	v.SetDefault("desktop.site_relay_host", "")
	v.SetDefault("desktop.recording_path", "./data/desktop-recordings")
	v.SetDefault("desktop.disable_upload", false)
	v.SetDefault("desktop.disable_download", false)

	v.SetDefault("virtualization.sync.enabled", true)
	v.SetDefault("virtualization.sync.interval_seconds", 60)
	v.SetDefault("virtualization.sync.initial_delay_seconds", 15)
	v.SetDefault("virtualization.sync.platform_timeout_seconds", 300)
	v.SetDefault("virtualization.sync.concurrency", 4)
	v.SetDefault("cloud_billing.enabled", false)
	v.SetDefault("cloud_billing.timezone", "Asia/Shanghai")
	v.SetDefault("cloud_billing.daily_sync_at", "02:20")
	v.SetDefault("cloud_billing.monthly_reconcile_at", "03:10")
	v.SetDefault("cloud_billing.monthly_reconcile_days", 7)
	v.SetDefault("cloud_billing.worker_scan_seconds", 30)
	v.SetDefault("cloud_billing.worker_concurrency", 3)
	v.SetDefault("cloud_billing.task_timeout_seconds", 600)
	v.SetDefault("cloud_billing.retry_max_attempts", 4)
	v.SetDefault("cloud_billing.retry_initial_delay_minutes", 15)
	v.SetDefault("cloud_billing.retry_max_delay_minutes", 240)
	// Legacy interval settings remain available for older deployments.
	v.SetDefault("cloud_billing.sync_interval_minutes", 360)
	v.SetDefault("cloud_billing.initial_delay_seconds", 30)
	v.SetDefault("cloud_billing.max_records_per_sync", 200000)
	v.SetDefault("host_inspection.worker_enabled", true)
	v.SetDefault("host_inspection.worker_interval_seconds", 5)
	v.SetDefault("host_inspection.schedule_enabled", true)
	v.SetDefault("host_inspection.schedule_scan_interval_seconds", 30)
	v.SetDefault("host_inspection.schedule_notification_interval_seconds", 30)
	v.SetDefault("host_inspection.max_batch_hosts", 200)
	v.SetDefault("host_inspection.default_batch_concurrency", 5)
	v.SetDefault("host_inspection.max_batch_concurrency", 20)
	v.SetDefault("host_inspection.prometheus_query_concurrency", 2)
	v.SetDefault("host_inspection.report_timeout_seconds", 120)
	v.SetDefault("host_inspection.agent_stale_multiplier", 3)
	v.SetDefault("host_inspection.host_collect_stale_hours", 24)
	v.SetDefault("host_inspection.retention_days", 180)
	v.SetDefault("host_inspection.max_reports_per_host", 50)
	v.SetDefault("host_inspection.batch_retention_days", 90)
	v.SetDefault("monitoring.prometheus.site_agent_report_listen_addr", "")
	v.SetDefault("agent.site_gateway_windows_online_upgrade_enabled", false)

	// 环境变量前缀
	v.SetEnvPrefix("OPSHUB")
	v.SetEnvKeyReplacer(strings.NewReplacer(".", "_"))
	v.AutomaticEnv()

	// 读取配置文件
	if err := v.ReadInConfig(); err != nil {
		return nil, fmt.Errorf("读取配置文件失败: %w", err)
	}

	// 解析配置
	config := &Config{}
	if err := v.Unmarshal(config); err != nil {
		return nil, fmt.Errorf("解析配置文件失败: %w", err)
	}

	globalConfig = config
	return config, nil
}

// Get 获取全局配置
func Get() *Config {
	return globalConfig
}

// GetDSN 获取数据库连接字符串
func (c *DatabaseConfig) GetDSN() string {
	return fmt.Sprintf("%s:%s@tcp(%s:%d)/%s?charset=utf8mb4&parseTime=true&loc=Local",
		c.Username,
		c.Password,
		c.Host,
		c.Port,
		c.Database,
	)
}

// GetRedisAddr 获取Redis地址
func (c *RedisConfig) GetRedisAddr() string {
	return fmt.Sprintf("%s:%d", c.Host, c.Port)
}
