package service

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"math"
	"net/http"
	"net/url"
	"slices"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	assetbiz "github.com/ydcloud-dy/opshub/internal/biz/asset"
	"github.com/ydcloud-dy/opshub/internal/conf"
	"github.com/ydcloud-dy/opshub/pkg/agentgateway"
	"github.com/ydcloud-dy/opshub/pkg/collector"
	"github.com/ydcloud-dy/opshub/plugins/monitor/model"
	"gorm.io/gorm"
)

const (
	OverviewScopeAll    = "all"
	OverviewScopeDirect = "direct"
	OverviewScopeSite   = "site"
	OverviewScopeGroup  = "group"

	OverviewRange1H  = "1h"
	OverviewRange6H  = "6h"
	OverviewRange24H = "24h"

	overviewCacheTTL        = 10 * time.Second
	overviewMaxCacheEntries = 128
	overviewSubQueryTimeout = 4 * time.Second
	overviewSparklinePoints  = 15
	overviewHotspotLimit     = 8
	overviewOfflineHostLimit = 12
	overviewIncidentLimit    = 60
)

type OverviewActor struct {
	UserID            uint
	IsPlatformAdmin   bool
	CanManageAllHosts bool
	AllowedHostIDs    []uint
	EditableHostIDs   []uint

	CanOverview       bool
	CanHosts          bool
	CanHostAlerts     bool
	CanAvailability   bool
	CanNetworkDevices bool
	CanDatabases      bool
	CanAppLogs        bool
	CanFileBackups    bool
	CanHostInspection bool
	CanSiteGateways   bool
	CanHostManage     bool
	CanKubernetes     bool
}

type OverviewQuery struct {
	ScopeType string
	ScopeID   uint
	Range     string
	Refresh   bool
}

type OverviewPulseResult struct {
	GeneratedAt          string   `json:"generatedAt"`
	Posture              string   `json:"posture"`
	PostureText          string   `json:"postureText"`
	HealthScore          int      `json:"healthScore"`
	DataIncomplete       bool     `json:"dataIncomplete"`
	FailedDomains        []string `json:"failedDomains,omitempty"`
	CanViewOverview      bool     `json:"canViewOverview"`
	TotalAssetHosts      int64    `json:"totalAssetHosts"`
	OnlineAssetHosts     int64    `json:"onlineAssetHosts"`
	OfflineAssetHosts    int64    `json:"offlineAssetHosts"`
	MonitoredHosts       int64    `json:"monitoredHosts"`
	OnlineMonitoredHosts int64    `json:"onlineMonitoredHosts"`
	OfflineMonitored     int64    `json:"offlineMonitoredHosts"`
	TotalSiteGateways    int      `json:"totalSiteGateways"`
	OnlineSiteGateways   int      `json:"onlineSiteGateways"`
	OfflineSiteGateways  int      `json:"offlineSiteGateways"`
	ActiveAlertTotal     int      `json:"activeAlertTotal"`
	CriticalAlertCount   int      `json:"criticalAlertCount"`
	WarningAlertCount    int      `json:"warningAlertCount"`
	ExpiringCertCount    int      `json:"expiringCertCount"`
}

type OverviewResult struct {
	GeneratedAt      string                    `json:"generatedAt"`
	Scope            OverviewAppliedScope      `json:"scope"`
	Range            string                    `json:"range"`
	PrometheusStatus OverviewDatasourceStatus  `json:"prometheusStatus"`
	Capabilities     OverviewCapabilities      `json:"capabilities"`
	Scopes           OverviewScopeCatalog      `json:"scopes"`
	Pulse            OverviewPulseCards        `json:"pulse"`
	ActiveIncidents  []OverviewIncidentItem    `json:"activeIncidents"`
	IncidentCounts   OverviewIncidentBreakdown `json:"incidentCounts"`
	SiteMatrix       []OverviewSiteCard        `json:"siteMatrix"`
	ClusterTrend     OverviewClusterTrend      `json:"clusterTrend"`
	Hotspots         OverviewHotspots          `json:"hotspots"`
	Domains          OverviewDomainGrid        `json:"domains"`
}

type OverviewAppliedScope struct {
	Type  string `json:"type"`
	ID    uint   `json:"id"`
	Label string `json:"label"`
}

type OverviewDatasourceStatus struct {
	Configured bool   `json:"configured"`
	Available  bool   `json:"available"`
	Degraded   bool   `json:"degraded"`
	Message    string `json:"message,omitempty"`
}

type OverviewCapabilities struct {
	Hosts          bool `json:"hosts"`
	HostAlerts     bool `json:"hostAlerts"`
	Availability   bool `json:"availability"`
	NetworkDevices bool `json:"networkDevices"`
	Databases      bool `json:"databases"`
	AppLogs        bool `json:"appLogs"`
	FileBackups    bool `json:"fileBackups"`
	HostInspection bool `json:"hostInspection"`
	SiteGateways   bool `json:"siteGateways"`
	HostManage     bool `json:"hostManage"`
	Kubernetes     bool `json:"kubernetes"`
}

type OverviewScopeCatalog struct {
	TotalHosts      int                       `json:"totalHosts"`
	DirectHostCount int                       `json:"directHostCount"`
	SiteGateways    []OverviewSiteScopeOption `json:"siteGateways"`
	AssetGroups     []OverviewGroupOption     `json:"assetGroups"`
}

type OverviewSiteScopeOption struct {
	ID        uint   `json:"id"`
	Name      string `json:"name"`
	Online    bool   `json:"online"`
	Enabled   bool   `json:"enabled"`
	HostCount int    `json:"hostCount"`
}

type OverviewGroupOption struct {
	ID        uint   `json:"id"`
	ParentID  uint   `json:"parentId"`
	Name      string `json:"name"`
	PathName  string `json:"pathName"`
	Category  string `json:"category"`
	Depth     int    `json:"depth"`
	HostCount int    `json:"hostCount"`
}

type OverviewPulseCards struct {
	HealthScore         int      `json:"healthScore"`
	Posture             string   `json:"posture"`
	PostureText         string   `json:"postureText"`
	DataIncomplete      bool     `json:"dataIncomplete"`
	FailedDomains       []string `json:"failedDomains,omitempty"`
	Deductions          []string `json:"deductions"`
	ActiveAlertTotal    int      `json:"activeAlertTotal"`
	CriticalAlerts      int      `json:"criticalAlerts"`
	WarningAlerts       int      `json:"warningAlerts"`
	UnackedAlerts       int      `json:"unackedAlerts"`
	TotalAssetHosts     int      `json:"totalAssetHosts"`
	MonitoredHosts      int      `json:"monitoredHosts"`
	HealthyHosts        int      `json:"healthyHosts"`
	WarningHosts        int      `json:"warningHosts"`
	CriticalHosts       int      `json:"criticalHosts"`
	OfflineHosts        int      `json:"offlineHosts"`
	LinuxHosts          int      `json:"linuxHosts"`
	WindowsHosts        int      `json:"windowsHosts"`
	AgentOnlineRate     float64  `json:"agentOnlineRate"`
	EnabledSiteGateways int      `json:"enabledSiteGateways"`
	OnlineSiteGateways  int      `json:"onlineSiteGateways"`
	OfflineSiteGateways int      `json:"offlineSiteGateways"`
	AvailabilityEnabled int      `json:"availabilityEnabled"`
	AvailabilityUp      int      `json:"availabilityUp"`
	AvailabilityDown    int      `json:"availabilityDown"`
	AvailabilityRate    *float64 `json:"availabilityRate"`
	AvailabilityAvgMs   *float64 `json:"availabilityAvgMs"`
	ExpiringCertCount   int      `json:"expiringCertCount"`
}

type OverviewIncidentBreakdown struct {
	Total          int `json:"total"`
	Critical       int `json:"critical"`
	Warning        int `json:"warning"`
	HostAlert      int `json:"hostAlert"`
	SiteGateway    int `json:"siteGateway"`
	Availability   int `json:"availability"`
	NetworkDevice  int `json:"networkDevice"`
	ApplicationLog int `json:"applicationLog"`
	FileBackup     int `json:"fileBackup"`
	Kubernetes     int `json:"kubernetes"`
}

type OverviewIncidentItem struct {
	Key             string            `json:"key"`
	Source          string            `json:"source"`
	SourceLabel     string            `json:"sourceLabel"`
	Severity        string            `json:"severity"`
	SeverityText    string            `json:"severityText"`
	Title           string            `json:"title"`
	Target          string            `json:"target"`
	Summary         string            `json:"summary"`
	Metric          string            `json:"metric,omitempty"`
	CurrentText     string            `json:"currentText,omitempty"`
	ThresholdText   string            `json:"thresholdText,omitempty"`
	StartedAt       string            `json:"startedAt"`
	DurationSeconds int64             `json:"durationSeconds"`
	DurationText    string            `json:"durationText"`
	HostID          uint              `json:"hostId,omitempty"`
	SiteGatewayID   uint              `json:"siteGatewayId,omitempty"`
	IncidentID      uint              `json:"incidentId,omitempty"`
	Acknowledged    bool              `json:"acknowledged"`
	AcknowledgedBy  string            `json:"acknowledgedBy,omitempty"`
	CanAck          bool              `json:"canAck"`
	JumpPath        string            `json:"jumpPath"`
	JumpQuery       map[string]string `json:"jumpQuery,omitempty"`
}

type OverviewSiteCard struct {
	Kind             string   `json:"kind"` // "gateway" | "direct"
	ID               uint     `json:"id"`
	Name             string   `json:"name"`
	URL              string   `json:"url,omitempty"`
	Version          string   `json:"version,omitempty"`
	Enabled          bool     `json:"enabled"`
	Online           bool     `json:"online"`
	StatusText       string   `json:"statusText"`
	HeartbeatAgeSec  *int64   `json:"heartbeatAgeSec,omitempty"`
	HeartbeatText    string   `json:"heartbeatText"`
	MetricsStatus    string   `json:"metricsStatus"` // "up" | "down" | "missing" | "unknown" | "direct"
	TotalHosts       int      `json:"totalHosts"`
	OnlineHosts      int      `json:"onlineHosts"`
	OfflineHosts     int      `json:"offlineHosts"`
	WarningHosts     int      `json:"warningHosts"`
	FiringAlerts     int      `json:"firingAlerts"`
	SelfHostID       uint     `json:"selfHostId,omitempty"`
	SelfHostName     string   `json:"selfHostName,omitempty"`
	SelfHostIP       string   `json:"selfHostIp,omitempty"`
	SelfCPUUsage     *float64 `json:"selfCpuUsage,omitempty"`
	SelfMemoryUsage  *float64 `json:"selfMemoryUsage,omitempty"`
	DefaultGroupID   uint     `json:"defaultGroupId,omitempty"`
	DefaultGroupName string   `json:"defaultGroupName,omitempty"`
}

type OverviewClusterTrend struct {
	Range       string                     `json:"range"`
	StepSeconds int64                      `json:"stepSeconds"`
	Source      string                     `json:"source"`
	Points      []OverviewClusterTrendItem `json:"points"`
}

type OverviewClusterTrendItem struct {
	Timestamp int64    `json:"timestamp"`
	Time      string   `json:"time"`
	CPUAvg    *float64 `json:"cpuAvg"`
	CPUMax    *float64 `json:"cpuMax"`
	MemoryAvg *float64 `json:"memoryAvg"`
	MemoryMax *float64 `json:"memoryMax"`
}

type OverviewHotspots struct {
	CPU     []OverviewHotspotHost `json:"cpu"`
	Memory  []OverviewHotspotHost `json:"memory"`
	Disk    []OverviewHotspotHost `json:"disk"`
	DiskIO  []OverviewHotspotHost `json:"diskIo"`
	Network []OverviewHotspotHost `json:"network"`
	Offline []OverviewOfflineHost `json:"offline"`
}

type OverviewHotspotHost struct {
	HostID          uint      `json:"hostId"`
	Name            string    `json:"name"`
	IP              string    `json:"ip"`
	OSType          string    `json:"osType"`
	RoleTag         string    `json:"roleTag,omitempty"`
	ParentHostName  string    `json:"parentHostName,omitempty"`
	HealthStatus    string    `json:"healthStatus"`
	ZoneLabel       string    `json:"zoneLabel"`
	GroupName       string    `json:"groupName,omitempty"`
	SiteGatewayID   uint      `json:"siteGatewayId,omitempty"`
	Value           float64   `json:"value"`
	DisplayValue    string    `json:"displayValue"`
	SecondaryLabel  string    `json:"secondaryLabel,omitempty"`
	SecondaryValue  string    `json:"secondaryValue,omitempty"`
	TopMountPoint   string    `json:"topMountPoint,omitempty"`
	TopMountUsage   float64   `json:"topMountUsage,omitempty"`
	ReadOnlyMount   bool      `json:"readOnlyMount,omitempty"`
	Unit            string    `json:"unit"`
	Percent         float64   `json:"percent"`
	Severity        string    `json:"severity"`
	Sparkline       []float64 `json:"sparkline"`
	ActiveAlerts    int       `json:"activeAlerts"`
	CanOpenTerminal bool      `json:"canOpenTerminal"`
	CanOpenDesktop  bool      `json:"canOpenDesktop"`
}

type OverviewOfflineHost struct {
	HostID             uint   `json:"hostId"`
	Name               string `json:"name"`
	IP                 string `json:"ip"`
	OSType             string `json:"osType"`
	RoleTag            string `json:"roleTag,omitempty"`
	ParentHostName     string `json:"parentHostName,omitempty"`
	ZoneLabel          string `json:"zoneLabel"`
	GroupName          string `json:"groupName,omitempty"`
	SiteGatewayID      uint   `json:"siteGatewayId,omitempty"`
	OfflineDurationSec int64  `json:"offlineDurationSec"`
	OfflineText        string `json:"offlineText"`
	LastError          string `json:"lastError,omitempty"`
	ActiveAlerts       int    `json:"activeAlerts"`
	CanOpenTerminal    bool   `json:"canOpenTerminal"`
	CanOpenDesktop     bool   `json:"canOpenDesktop"`
}

type OverviewDomainGrid struct {
	Availability   OverviewAvailabilityDomain   `json:"availability"`
	NetworkDevices OverviewNetworkDomain        `json:"networkDevices"`
	Databases      OverviewDatabaseDomain       `json:"databases"`
	LogsAndBackups OverviewLogsAndBackupsDomain `json:"logsAndBackups"`
	Kubernetes     OverviewKubernetesDomain     `json:"kubernetes"`
}

type OverviewKubernetesDomain struct {
	Authorized       bool                      `json:"authorized"`
	Configured       bool                      `json:"configured"`
	TotalClusters    int                       `json:"totalClusters"`
	HealthyClusters  int                       `json:"healthyClusters"`
	AbnormalClusters int                       `json:"abnormalClusters"`
	TotalNodes       int                       `json:"totalNodes"`
	TotalPods        int                       `json:"totalPods"`
	FiringAlerts     int                       `json:"firingAlerts"`
	Clusters         []OverviewK8sClusterBrief `json:"clusters"`
}

type OverviewK8sClusterBrief struct {
	ID         uint   `json:"id"`
	Name       string `json:"name"`
	Version    string `json:"version,omitempty"`
	Status     string `json:"status"`
	StatusText string `json:"statusText"`
	NodeCount  int    `json:"nodeCount"`
	PodCount   int    `json:"podCount"`
	AlertCount int    `json:"alertCount"`
}

type OverviewAvailabilityDomain struct {
	Authorized        bool                      `json:"authorized"`
	Configured        bool                      `json:"configured"`
	Total             int                       `json:"total"`
	Enabled           int                       `json:"enabled"`
	Up                int                       `json:"up"`
	Down              int                       `json:"down"`
	Maintenance       int                       `json:"maintenance"`
	Unknown           int                       `json:"unknown"`
	AvailabilityRate  *float64                  `json:"availabilityRate"`
	AvgResponseMs     *float64                  `json:"avgResponseMs"`
	ExpiringCertTotal int                       `json:"expiringCertTotal"`
	AbnormalProbes    []OverviewProbeItem       `json:"abnormalProbes"`
	SlowestProbes     []OverviewProbeItem       `json:"slowestProbes"`
	ExpiringCerts     []OverviewCertificateItem `json:"expiringCerts"`
}

type OverviewProbeItem struct {
	ID           uint     `json:"id"`
	Name         string   `json:"name"`
	Type         string   `json:"type"`
	Target       string   `json:"target"`
	Status       string   `json:"status"`
	ResponseTime *float64 `json:"responseTime,omitempty"`
	Message      string   `json:"message,omitempty"`
}

type OverviewCertificateItem struct {
	MonitorID uint   `json:"monitorId"`
	Name      string `json:"name"`
	Target    string `json:"target"`
	ExpiresAt string `json:"expiresAt"`
	DaysLeft  int    `json:"daysLeft"`
	Severity  string `json:"severity"`
}

type OverviewNetworkDomain struct {
	Authorized     bool                       `json:"authorized"`
	Configured     bool                       `json:"configured"`
	TotalDevices   int                        `json:"totalDevices"`
	EnabledMonitor int                        `json:"enabledMonitors"`
	HealthyDevices int                        `json:"healthyDevices"`
	Abnormal       int                        `json:"abnormalDevices"`
	ActiveAlerts   int                        `json:"activeAlerts"`
	TopInterfaces  []OverviewNetworkInterface `json:"topInterfaces"`
}

type OverviewNetworkInterface struct {
	DeviceID           uint     `json:"deviceId"`
	DeviceName         string   `json:"deviceName"`
	DeviceType         string   `json:"deviceType"`
	InterfaceIndex     uint32   `json:"interfaceIndex"`
	InterfaceName      string   `json:"interfaceName"`
	Status             string   `json:"status"`
	InBps              float64  `json:"inBps"`
	OutBps             float64  `json:"outBps"`
	TrafficText        string   `json:"trafficText"`
	UtilizationPercent *float64 `json:"utilizationPercent,omitempty"`
}

type OverviewDatabaseDomain struct {
	Authorized bool `json:"authorized"`
}

type OverviewLogsAndBackupsDomain struct {
	LogsAuthorized    bool  `json:"logsAuthorized"`
	LogsConfigured    bool  `json:"logsConfigured"`
	LogSourcesTotal   int   `json:"logSourcesTotal"`
	LogSourcesHealthy int   `json:"logSourcesHealthy"`
	LogRulesEnabled   int   `json:"logRulesEnabled"`
	LogFiringAlerts   int   `json:"logFiringAlerts"`
	BackupAuthorized  bool  `json:"backupAuthorized"`
	BackupConfigured  bool  `json:"backupConfigured"`
	BackupPolicies    int64 `json:"backupPolicies"`
	BackupEnabled     int64 `json:"backupEnabled"`
	BackupSuccess24h  int64 `json:"backupSuccess24h"`
	BackupFailed24h   int64 `json:"backupFailed24h"`
	BackupFiring      int64 `json:"backupFiring"`
}

type overviewCacheEntry struct {
	expiresAt time.Time
	value     *OverviewResult
}

type overviewFlightCall struct {
	done chan struct{}
	val  *OverviewResult
	err  error
}

type MonitorOverviewService struct {
	db         *gorm.DB
	promCfg    conf.PrometheusConfig
	httpClient *http.Client
	nowFunc    func() time.Time

	cacheMu sync.Mutex
	cache   map[string]overviewCacheEntry

	flightMu sync.Mutex
	flights  map[string]*overviewFlightCall
}

var (
	sharedOverviewMu       sync.Mutex
	sharedOverviewServices = make(map[*gorm.DB]*MonitorOverviewService)
)

func SharedMonitorOverviewService(db *gorm.DB) *MonitorOverviewService {
	if db == nil {
		return NewMonitorOverviewService(nil)
	}
	sharedOverviewMu.Lock()
	defer sharedOverviewMu.Unlock()
	if svc, ok := sharedOverviewServices[db]; ok {
		return svc
	}
	svc := NewMonitorOverviewService(db)
	sharedOverviewServices[db] = svc
	return svc
}

func NewMonitorOverviewService(db *gorm.DB) *MonitorOverviewService {
	var promCfg conf.PrometheusConfig
	if cfg := conf.Get(); cfg != nil {
		promCfg = cfg.Monitoring.Prometheus
	}
	return NewMonitorOverviewServiceWithPrometheus(db, promCfg)
}

func NewMonitorOverviewServiceWithPrometheus(db *gorm.DB, promCfg conf.PrometheusConfig) *MonitorOverviewService {
	timeout := time.Duration(promCfg.GetQueryTimeoutSeconds()) * time.Second
	if timeout <= 0 || timeout > 8*time.Second {
		timeout = overviewSubQueryTimeout
	}
	return &MonitorOverviewService{
		db:         db,
		promCfg:    promCfg,
		httpClient: &http.Client{Timeout: timeout},
		nowFunc:    time.Now,
		cache:      make(map[string]overviewCacheEntry),
		flights:    make(map[string]*overviewFlightCall),
	}
}

func (s *MonitorOverviewService) InvalidateCache() {
	s.cacheMu.Lock()
	clear(s.cache)
	s.cacheMu.Unlock()
}

func normalizeOverviewScopeType(raw string) string {
	switch strings.ToLower(strings.TrimSpace(raw)) {
	case OverviewScopeDirect:
		return OverviewScopeDirect
	case OverviewScopeSite:
		return OverviewScopeSite
	case OverviewScopeGroup:
		return OverviewScopeGroup
	default:
		return OverviewScopeAll
	}
}

type overviewRangeSpec struct {
	Key      string
	Duration time.Duration
	Step     time.Duration
}

func resolveOverviewRange(raw string) overviewRangeSpec {
	switch strings.ToLower(strings.TrimSpace(raw)) {
	case OverviewRange6H:
		return overviewRangeSpec{Key: OverviewRange6H, Duration: 6 * time.Hour, Step: 10 * time.Minute}
	case OverviewRange24H:
		return overviewRangeSpec{Key: OverviewRange24H, Duration: 24 * time.Hour, Step: 30 * time.Minute}
	default:
		return overviewRangeSpec{Key: OverviewRange1H, Duration: time.Hour, Step: 2 * time.Minute}
	}
}

func (s *MonitorOverviewService) cacheKey(actor OverviewActor, q OverviewQuery) string {
	var b strings.Builder
	fmt.Fprintf(&b, "u:%d|adm:%t:%t|cap:%t:%t:%t:%t:%t:%t:%t:%t:%t:%t:%t:%t|st:%s|sid:%d|r:%s",
		actor.UserID, actor.IsPlatformAdmin, actor.CanManageAllHosts,
		actor.CanOverview, actor.CanHosts, actor.CanHostAlerts, actor.CanAvailability,
		actor.CanNetworkDevices, actor.CanDatabases, actor.CanAppLogs, actor.CanFileBackups,
		actor.CanHostInspection, actor.CanSiteGateways, actor.CanHostManage, actor.CanKubernetes,
		q.ScopeType, q.ScopeID, q.Range,
	)
	if actor.AllowedHostIDs != nil {
		b.WriteString("|h:")
		for i, id := range actor.AllowedHostIDs {
			if i > 0 {
				b.WriteByte(',')
			}
			b.WriteString(strconv.FormatUint(uint64(id), 10))
		}
	}
	if actor.EditableHostIDs != nil {
		b.WriteString("|e:")
		for i, id := range actor.EditableHostIDs {
			if i > 0 {
				b.WriteByte(',')
			}
			b.WriteString(strconv.FormatUint(uint64(id), 10))
		}
	}
	return b.String()
}

func (s *MonitorOverviewService) GetOverview(ctx context.Context, actor OverviewActor, query OverviewQuery) (*OverviewResult, error) {
	query.ScopeType = normalizeOverviewScopeType(query.ScopeType)
	rangeSpec := resolveOverviewRange(query.Range)
	query.Range = rangeSpec.Key
	if query.ScopeType == OverviewScopeAll || query.ScopeType == OverviewScopeDirect {
		query.ScopeID = 0
	}

	key := s.cacheKey(actor, query)
	now := s.nowFunc()
	if !query.Refresh {
		s.cacheMu.Lock()
		if hit, ok := s.cache[key]; ok && now.Before(hit.expiresAt) && hit.value != nil {
			val := hit.value
			s.cacheMu.Unlock()
			return val, nil
		}
		s.cacheMu.Unlock()
	}

	s.flightMu.Lock()
	if call, ok := s.flights[key]; ok {
		s.flightMu.Unlock()
		select {
		case <-ctx.Done():
			return nil, ctx.Err()
		case <-call.done:
			return call.val, call.err
		}
	}
	call := &overviewFlightCall{done: make(chan struct{})}
	s.flights[key] = call
	s.flightMu.Unlock()

	val, err := s.computeOverview(ctx, actor, query, rangeSpec)

	if err == nil && val != nil {
		s.cacheMu.Lock()
		if len(s.cache) >= overviewMaxCacheEntries {
			expiredNow := s.nowFunc()
			for k, v := range s.cache {
				if !expiredNow.Before(v.expiresAt) {
					delete(s.cache, k)
				}
			}
			if len(s.cache) >= overviewMaxCacheEntries {
				clear(s.cache)
			}
		}
		s.cache[key] = overviewCacheEntry{
			expiresAt: s.nowFunc().Add(overviewCacheTTL),
			value:     val,
		}
		s.cacheMu.Unlock()
	}

	call.val = val
	call.err = err
	close(call.done)

	s.flightMu.Lock()
	delete(s.flights, key)
	s.flightMu.Unlock()

	return val, err
}

// GetPulse returns lightweight, accurate real-time posture counts for the workspace homepage (/dashboard).
func (s *MonitorOverviewService) GetPulse(ctx context.Context, actor OverviewActor) (*OverviewPulseResult, error) {
	now := s.nowFunc()
	out := &OverviewPulseResult{
		GeneratedAt:     now.Format("2006-01-02 15:04:05"),
		Posture:         "healthy",
		PostureText:     "全网运行平稳",
		HealthScore:     100,
		CanViewOverview: actor.CanOverview,
	}

	var hosts []assetbiz.Host
	hostQuery := s.db.WithContext(ctx).Model(&assetbiz.Host{})
	if actor.AllowedHostIDs != nil {
		if len(actor.AllowedHostIDs) == 0 {
			hosts = nil
		} else {
			if err := hostQuery.Where("id IN ?", actor.AllowedHostIDs).Find(&hosts).Error; err != nil {
				return nil, err
			}
		}
	} else {
		if err := hostQuery.Find(&hosts).Error; err != nil {
			return nil, err
		}
	}

	var failedDomains []string
	recordDomainFailure := func(label string) {
		if !slices.Contains(failedDomains, label) {
			failedDomains = append(failedDomains, label)
		}
	}

	var gateways []assetbiz.AgentSiteGateway
	selfGatewayByHost := make(map[uint]*assetbiz.AgentSiteGateway)
	if err := s.db.WithContext(ctx).Order("id ASC").Find(&gateways).Error; err == nil {
		for i := range gateways {
			gw := &gateways[i]
			if gw.SelfHostID != nil && *gw.SelfHostID != 0 {
				selfGatewayByHost[*gw.SelfHostID] = gw
			}
		}
	} else {
		recordDomainFailure("站点网关")
	}

	monitoredIDs := make([]uint, 0, len(hosts))
	for i := range hosts {
		h := &hosts[i]
		out.TotalAssetHosts++
		isMonitored := strings.TrimSpace(h.AgentID) != "" || h.ManagementMode == assetbiz.ManagementModeAgent || selfGatewayByHost[h.ID] != nil
		if isMonitored {
			out.MonitoredHosts++
			monitoredIDs = append(monitoredIDs, h.ID)
			health, _ := evaluateOverviewHostHealth(h, selfGatewayByHost[h.ID], now)
			if health == "offline" {
				out.OfflineMonitored++
				out.OfflineAssetHosts++
			} else {
				out.OnlineMonitoredHosts++
				out.OnlineAssetHosts++
			}
		} else {
			if h.Status == 1 {
				out.OnlineAssetHosts++
			} else {
				out.OfflineAssetHosts++
			}
		}
	}

	if len(gateways) > 0 {
		visibleHostSet := makeUintSet(monitoredIDs)
		for i := range gateways {
			gw := &gateways[i]
			if !gw.Enabled {
				continue
			}
			if actor.AllowedHostIDs != nil && !actor.CanSiteGateways {
				hasBound := false
				if gw.SelfHostID != nil && visibleHostSet[*gw.SelfHostID] {
					hasBound = true
				}
				if !hasBound {
					for j := range hosts {
						if hosts[j].AgentSiteGatewayID == gw.ID {
							hasBound = true
							break
						}
					}
				}
				if !hasBound {
					continue
				}
			}
			out.TotalSiteGateways++
			if gw.Online(now) {
				out.OnlineSiteGateways++
			} else {
				out.OfflineSiteGateways++
				out.CriticalAlertCount++
			}
		}
	}

	if (actor.CanHosts || actor.CanHostAlerts || actor.CanOverview) && (actor.AllowedHostIDs == nil || len(monitoredIDs) > 0) {
		var incidents []struct {
			Severity string
			Count    int
		}
		q := applyActiveFiringHostAlertFilter(
			s.db.WithContext(ctx).Model(&model.AlertIncident{}).
				Select("severity, COUNT(*) AS count").
				Where("status = ?", model.AlertIncidentStatusFiring),
		)
		if actor.AllowedHostIDs != nil {
			q = q.Where("host_id IN ?", actor.AllowedHostIDs)
		}
		if err := q.Group("severity").Scan(&incidents).Error; err == nil {
			for _, row := range incidents {
				if strings.EqualFold(row.Severity, "critical") {
					out.CriticalAlertCount += row.Count
				} else {
					out.WarningAlertCount += row.Count
				}
			}
		} else {
			recordDomainFailure("主机告警")
		}
	}

	var pulseAvailRate *float64
	if actor.CanAvailability {
		availActor := AvailabilityActor{UserID: actor.UserID, Admin: actor.IsPlatformAdmin}
		var monitors []model.AvailabilityMonitor
		if err := availabilityScope(s.db.WithContext(ctx), availActor).Order("id ASC").Find(&monitors).Error; err == nil {
			monitorIDs := make([]uint, 0, len(monitors))
			availUp, availDown := 0, 0
			for i := range monitors {
				m := &monitors[i]
				if m.HostID != 0 && actor.AllowedHostIDs != nil && !slices.Contains(actor.AllowedHostIDs, m.HostID) {
					continue
				}
				monitorIDs = append(monitorIDs, m.ID)
				if !m.Enabled {
					continue
				}
				switch AvailabilityDisplayStatus(m, now) {
				case "normal":
					availUp++
				case "abnormal":
					availDown++
				}
				if m.SSLExpiry != nil && !m.SSLExpiry.IsZero() {
					days := int(math.Floor(m.SSLExpiry.Sub(now).Hours() / 24))
					warnDays := m.SSLWarningDays
					if warnDays <= 0 {
						warnDays = 30
					}
					if days <= warnDays {
						out.ExpiringCertCount++
					}
				}
			}
			if evalTotal := availUp + availDown; evalTotal > 0 {
				rate := roundMetricValue(float64(availUp) / float64(evalTotal) * 100)
				pulseAvailRate = &rate
			}
			if len(monitorIDs) > 0 {
				var availFiring int64
				if err := s.db.WithContext(ctx).Model(&model.AvailabilityIncident{}).
					Where("status = ? AND ended_at IS NULL AND monitor_id IN ?", "firing", monitorIDs).
					Count(&availFiring).Error; err == nil {
					out.CriticalAlertCount += int(availFiring)
				} else {
					recordDomainFailure("可用性拨测")
				}
			}
		} else {
			recordDomainFailure("可用性拨测")
		}
	}

	if actor.CanNetworkDevices {
		var netMonitors []assetbiz.NetworkDeviceMonitor
		if err := s.db.WithContext(ctx).Where("enabled = ?", true).Find(&netMonitors).Error; err == nil {
			for i := range netMonitors {
				nm := &netMonitors[i]
				if nm.Status(now) == "failed" {
					out.CriticalAlertCount++
					continue
				}
				for _, st := range nm.LinkStates {
					if st.Firing {
						out.CriticalAlertCount++
					}
				}
				for _, st := range nm.AlertStates {
					if st.Firing {
						out.WarningAlertCount++
					}
				}
			}
		} else {
			recordDomainFailure("网络设备")
		}
	}

	if actor.CanAppLogs {
		var logIncidents []model.ApplicationLogIncident
		q := s.db.WithContext(ctx).Where("status = ? AND ended_at IS NULL", "firing")
		if actor.AllowedHostIDs != nil {
			if len(actor.AllowedHostIDs) == 0 {
				q = q.Where("1 = 0")
			} else {
				q = q.Where("host_id IN ?", actor.AllowedHostIDs)
			}
		}
		if err := q.Find(&logIncidents).Error; err == nil {
			for i := range logIncidents {
				if strings.EqualFold(logIncidents[i].Severity, "critical") {
					out.CriticalAlertCount++
				} else {
					out.WarningAlertCount++
				}
			}
		} else {
			recordDomainFailure("应用日志")
		}
	}

	if actor.CanFileBackups {
		fbScope := FileBackupReadScope{Admin: actor.IsPlatformAdmin || actor.CanManageAllHosts, HostIDs: actor.AllowedHostIDs}
		var fbAlerts []model.FileBackupAlertState
		q := fbScope.history(
			s.db.WithContext(ctx).Model(&model.FileBackupAlertState{}).Where("status = ?", "firing"),
			s.db.WithContext(ctx).Model(&model.FileBackupPolicy{}),
		)
		if err := q.Find(&fbAlerts).Error; err == nil {
			for i := range fbAlerts {
				if strings.EqualFold(fbAlerts[i].Severity, "critical") {
					out.CriticalAlertCount++
				} else {
					out.WarningAlertCount++
				}
			}
		} else {
			recordDomainFailure("文件备份")
		}
	}

	if actor.CanKubernetes {
		_, k8sIncidents := s.collectKubernetesTelemetry(ctx, now, actor, OverviewScopeAll)
		for i := range k8sIncidents {
			if k8sIncidents[i].Severity == "critical" {
				out.CriticalAlertCount++
			} else {
				out.WarningAlertCount++
			}
		}
	}

	out.ActiveAlertTotal = out.CriticalAlertCount + out.WarningAlertCount
	score, posture, postureText, _ := computePostureScore(
		out.CriticalAlertCount,
		out.WarningAlertCount,
		out.OfflineSiteGateways,
		int(out.MonitoredHosts),
		int(out.OfflineMonitored),
		pulseAvailRate,
		out.ExpiringCertCount,
	)
	out.HealthScore = score
	out.Posture = posture
	out.PostureText = postureText
	if len(failedDomains) > 0 {
		out.DataIncomplete = true
		out.FailedDomains = failedDomains
		out.HealthScore = 0
		if out.Posture == "healthy" {
			out.Posture = "degraded"
		}
		out.PostureText = fmt.Sprintf("数据不完整（%s读取失败）", strings.Join(failedDomains, "、"))
	}
	return out, nil
}

func (s *MonitorOverviewService) computeOverview(ctx context.Context, actor OverviewActor, query OverviewQuery, rangeSpec overviewRangeSpec) (*OverviewResult, error) {
	now := s.nowFunc()

	// 1. Load all accessible hosts, asset groups, and site gateways.
	var allHosts []assetbiz.Host
	if actor.AllowedHostIDs == nil {
		if err := s.db.WithContext(ctx).Order("id ASC").Find(&allHosts).Error; err != nil {
			return nil, err
		}
	} else if len(actor.AllowedHostIDs) > 0 {
		if err := s.db.WithContext(ctx).Where("id IN ?", actor.AllowedHostIDs).Order("id ASC").Find(&allHosts).Error; err != nil {
			return nil, err
		}
	}

	var allGroups []assetbiz.AssetGroup
	_ = s.db.WithContext(ctx).Where("status = 1").Order("sort ASC, id ASC").Find(&allGroups).Error
	groupByID := make(map[uint]*assetbiz.AssetGroup, len(allGroups))
	childrenByGroup := make(map[uint][]uint, len(allGroups))
	for i := range allGroups {
		g := &allGroups[i]
		groupByID[g.ID] = g
		childrenByGroup[g.ParentID] = append(childrenByGroup[g.ParentID], g.ID)
	}

	var allGateways []assetbiz.AgentSiteGateway
	_ = s.db.WithContext(ctx).Order("id ASC").Find(&allGateways).Error
	gatewayByID := make(map[uint]*assetbiz.AgentSiteGateway, len(allGateways))
	selfHostToGateway := make(map[uint]uint, len(allGateways))
	for i := range allGateways {
		gw := &allGateways[i]
		gatewayByID[gw.ID] = gw
		if gw.SelfHostID != nil && *gw.SelfHostID != 0 {
			selfHostToGateway[*gw.SelfHostID] = gw.ID
		}
	}

	hostByID := make(map[uint]*assetbiz.Host, len(allHosts))
	monitoredHosts := make([]*assetbiz.Host, 0, len(allHosts))
	for i := range allHosts {
		h := &allHosts[i]
		hostByID[h.ID] = h
		_, isSelfHost := selfHostToGateway[h.ID]
		if strings.TrimSpace(h.AgentID) != "" || h.ManagementMode == assetbiz.ManagementModeAgent || isSelfHost {
			monitoredHosts = append(monitoredHosts, h)
		}
	}

	selfGatewayForHost := func(h *assetbiz.Host) *assetbiz.AgentSiteGateway {
		if h == nil {
			return nil
		}
		if gwID, ok := selfHostToGateway[h.ID]; ok {
			return gatewayByID[gwID]
		}
		return nil
	}

	hostEffectiveGatewayID := func(h *assetbiz.Host) uint {
		if h == nil {
			return 0
		}
		if h.AgentSiteGatewayID != 0 {
			return h.AgentSiteGatewayID
		}
		if gwID, ok := selfHostToGateway[h.ID]; ok {
			return gwID
		}
		return 0
	}

	// Build scope catalog (site gateways & recursive asset group tree options).
	directMonitoredCount := 0
	gatewayHostCounts := make(map[uint]int, len(allGateways))
	directGroupCounts := make(map[uint]int, len(allGroups))
	for _, h := range monitoredHosts {
		gwID := hostEffectiveGatewayID(h)
		if gwID == 0 {
			directMonitoredCount++
		} else {
			gatewayHostCounts[gwID]++
		}
		if h.GroupID != 0 {
			directGroupCounts[h.GroupID]++
		}
	}

	visibleGateways := make([]*assetbiz.AgentSiteGateway, 0, len(allGateways))
	siteOptions := make([]OverviewSiteScopeOption, 0, len(allGateways))
	for i := range allGateways {
		gw := &allGateways[i]
		cnt := gatewayHostCounts[gw.ID]
		if actor.AllowedHostIDs != nil && !actor.CanSiteGateways && cnt == 0 {
			continue
		}
		visibleGateways = append(visibleGateways, gw)
		siteOptions = append(siteOptions, OverviewSiteScopeOption{
			ID:        gw.ID,
			Name:      gw.Name,
			Online:    gw.Online(now),
			Enabled:   gw.Enabled,
			HostCount: cnt,
		})
	}

	groupOptions := buildOverviewGroupOptions(allGroups, groupByID, childrenByGroup, directGroupCounts, actor.AllowedHostIDs != nil)

	// 2. Resolve applied scope filter.
	appliedScope := OverviewAppliedScope{
		Type:  query.ScopeType,
		ID:    query.ScopeID,
		Label: "全网总览",
	}
	var allowedGroupSet map[uint]bool
	switch query.ScopeType {
	case OverviewScopeDirect:
		appliedScope.Label = "中心直连区"
	case OverviewScopeSite:
		if gw, ok := gatewayByID[query.ScopeID]; ok && (actor.AllowedHostIDs == nil || actor.CanSiteGateways || gatewayHostCounts[gw.ID] > 0) {
			appliedScope.Label = "站点网关：" + gw.Name
		} else {
			appliedScope.Type = OverviewScopeAll
			appliedScope.ID = 0
		}
	case OverviewScopeGroup:
		if grp, ok := groupByID[query.ScopeID]; ok {
			allowedGroupSet = collectDescendantGroupIDs(grp.ID, childrenByGroup)
			appliedScope.Label = "资产分组：" + buildGroupPathName(grp.ID, groupByID)
		} else {
			appliedScope.Type = OverviewScopeAll
			appliedScope.ID = 0
		}
	}

	matchesHostScope := func(h *assetbiz.Host) bool {
		if h == nil {
			return false
		}
		switch appliedScope.Type {
		case OverviewScopeDirect:
			return hostEffectiveGatewayID(h) == 0
		case OverviewScopeSite:
			return hostEffectiveGatewayID(h) == appliedScope.ID
		case OverviewScopeGroup:
			return h.GroupID != 0 && allowedGroupSet[h.GroupID]
		default:
			return true
		}
	}

	scopedAssetHosts := make([]*assetbiz.Host, 0, len(allHosts))
	for i := range allHosts {
		if matchesHostScope(&allHosts[i]) {
			scopedAssetHosts = append(scopedAssetHosts, &allHosts[i])
		}
	}
	scopedHosts := make([]*assetbiz.Host, 0, len(monitoredHosts))
	scopedHostSet := make(map[uint]bool, len(monitoredHosts))
	scopedHostIDs := make([]uint, 0, len(monitoredHosts))
	for _, h := range monitoredHosts {
		if matchesHostScope(h) {
			scopedHosts = append(scopedHosts, h)
			scopedHostSet[h.ID] = true
			scopedHostIDs = append(scopedHostIDs, h.ID)
		}
	}

	// 3. Concurrently collect Prometheus metrics, active firing alerts, and cross-domain summaries.
	var (
		wg sync.WaitGroup

		promTelemetry      overviewPromTelemetry
		firingHostAlerts   []model.AlertIncident
		availDomain        OverviewAvailabilityDomain
		availIncidents     []OverviewIncidentItem
		netDomain          OverviewNetworkDomain
		netIncidents       []OverviewIncidentItem
		logsBackupsDomain  OverviewLogsAndBackupsDomain
		logIncidents       []OverviewIncidentItem
		backupIncidents    []OverviewIncidentItem
		k8sDomain          OverviewKubernetesDomain
		k8sIncidents       []OverviewIncidentItem
	)

	wg.Add(1)
	go func() {
		defer wg.Done()
		promTelemetry = s.collectPrometheusTelemetry(ctx, now, rangeSpec, scopedHosts, actor.AllowedHostIDs == nil && appliedScope.Type == OverviewScopeAll)
	}()

	var failedMu sync.Mutex
	var failedDomains []string
	recordOverviewFailure := func(label string) {
		failedMu.Lock()
		defer failedMu.Unlock()
		if !slices.Contains(failedDomains, label) {
			failedDomains = append(failedDomains, label)
		}
	}

	wg.Add(1)
	go func() {
		defer wg.Done()
		if !actor.CanHosts && !actor.CanHostAlerts && !actor.CanOverview {
			return
		}
		if appliedScope.Type != OverviewScopeAll && len(scopedHostIDs) == 0 {
			return
		}
		if actor.AllowedHostIDs != nil && len(scopedHostIDs) == 0 {
			return
		}
		subCtx, cancel := context.WithTimeout(ctx, overviewSubQueryTimeout)
		defer cancel()
		q := applyActiveFiringHostAlertFilter(
			s.db.WithContext(subCtx).Where("status = ?", model.AlertIncidentStatusFiring),
		)
		if appliedScope.Type != OverviewScopeAll || actor.AllowedHostIDs != nil {
			q = q.Where("host_id IN ?", scopedHostIDs)
		}
		if err := q.Order("starts_at ASC, id DESC").Find(&firingHostAlerts).Error; err != nil {
			recordOverviewFailure("主机告警")
		}
	}()

	wg.Add(1)
	go func() {
		defer wg.Done()
		availDomain, availIncidents = s.collectAvailabilityTelemetry(ctx, now, actor, appliedScope.Type, scopedHostSet)
	}()

	wg.Add(1)
	go func() {
		defer wg.Done()
		netDomain, netIncidents = s.collectNetworkTelemetry(ctx, now, actor, appliedScope.Type)
	}()

	wg.Add(1)
	go func() {
		defer wg.Done()
		logsBackupsDomain, logIncidents, backupIncidents = s.collectLogsAndBackupsTelemetry(ctx, now, actor, appliedScope.Type, scopedHostIDs, scopedHostSet, hostByID)
	}()

	wg.Add(1)
	go func() {
		defer wg.Done()
		k8sDomain, k8sIncidents = s.collectKubernetesTelemetry(ctx, now, actor, appliedScope.Type)
	}()

	wg.Wait()

	// 4. Correlate host alerts, site matrix, pulse KPIs, and unified Active Incidents War-Room.
	hostAlertCounts := make(map[uint]int, len(scopedHosts))
	gatewayAlertCounts := make(map[uint]int, len(visibleGateways))
	directZoneAlerts := 0
	editableSet := makeUintSet(actor.EditableHostIDs)

	allIncidents := make([]OverviewIncidentItem, 0, len(firingHostAlerts)+len(availIncidents)+len(netIncidents)+len(logIncidents)+len(backupIncidents)+4)

	// Site gateways matrix & gateway-offline critical incidents.
	siteMatrix := make([]OverviewSiteCard, 0, len(visibleGateways)+1)
	enabledGatewayCount := 0
	onlineGatewayCount := 0
	offlineGatewayCount := 0

	// Map all monitored hosts by effective gateway for accurate site cards.
	hostsByGateway := make(map[uint][]*assetbiz.Host, len(visibleGateways)+1)
	for _, h := range monitoredHosts {
		gwID := hostEffectiveGatewayID(h)
		hostsByGateway[gwID] = append(hostsByGateway[gwID], h)
	}

	// Count all visible firing alerts per gateway for site cards (even before scope narrowing, or within scope).
	allVisibleAlertByHost := make(map[uint]int)
	if appliedScope.Type == OverviewScopeAll {
		for i := range firingHostAlerts {
			allVisibleAlertByHost[firingHostAlerts[i].HostID]++
		}
	} else if len(monitoredHosts) > 0 {
		var globalAlerts []struct {
			HostID uint
			Count  int
		}
		subQ := applyActiveFiringHostAlertFilter(
			s.db.WithContext(ctx).Model(&model.AlertIncident{}).
				Select("host_id, COUNT(*) AS count").
				Where("status = ?", model.AlertIncidentStatusFiring),
		)
		if actor.AllowedHostIDs != nil {
			subQ = subQ.Where("host_id IN ?", actor.AllowedHostIDs)
		}
		if err := subQ.Group("host_id").Scan(&globalAlerts).Error; err == nil {
			for _, row := range globalAlerts {
				allVisibleAlertByHost[row.HostID] = row.Count
			}
		}
	}

	for _, h := range monitoredHosts {
		cnt := allVisibleAlertByHost[h.ID]
		if cnt == 0 {
			continue
		}
		gwID := hostEffectiveGatewayID(h)
		if gwID == 0 {
			directZoneAlerts += cnt
		} else {
			gatewayAlertCounts[gwID] += cnt
		}
	}

	for _, gw := range visibleGateways {
		if appliedScope.Type == OverviewScopeDirect {
			continue
		}
		if appliedScope.Type == OverviewScopeSite && gw.ID != appliedScope.ID {
			continue
		}
		gwHosts := hostsByGateway[gw.ID]
		if appliedScope.Type == OverviewScopeGroup {
			filtered := make([]*assetbiz.Host, 0, len(gwHosts))
			for _, h := range gwHosts {
				if matchesHostScope(h) {
					filtered = append(filtered, h)
				}
			}
			if len(filtered) == 0 && !(gw.DefaultGroupID != 0 && allowedGroupSet[gw.DefaultGroupID]) {
				continue
			}
			gwHosts = filtered
		}

		online := gw.Online(now)
		if gw.Enabled {
			enabledGatewayCount++
			if online {
				onlineGatewayCount++
			} else {
				offlineGatewayCount++
			}
		}

		var ageSec *int64
		heartbeatText := "未登记心跳"
		if gw.LastSeenAt != nil && !gw.LastSeenAt.IsZero() {
			sec := int64(math.Max(0, now.Sub(*gw.LastSeenAt).Seconds()))
			ageSec = &sec
			heartbeatText = formatRelativeAge(sec) + "前"
		}

		statusText := "已停用"
		if gw.Enabled {
			if online {
				statusText = "在线"
			} else {
				statusText = "心跳超时"
			}
		}

		onlineCnt, offlineCnt, warnCnt := 0, 0, 0
		metricsUpCount := 0
		metricsKnownCount := 0
		for _, h := range gwHosts {
			health, _ := evaluateOverviewHostHealth(h, selfGatewayForHost(h), now)
			switch health {
			case "offline":
				offlineCnt++
			case "warning", "critical":
				onlineCnt++
				warnCnt++
			default:
				onlineCnt++
			}
			if mh, ok := promTelemetry.siteMetrics[h.ID]; ok && mh.GatewayID == gw.ID {
				metricsKnownCount++
				if mh.Up {
					metricsUpCount++
				}
			}
		}

		metricsStatus := "missing"
		switch {
		case !promTelemetry.status.Available:
			metricsStatus = "unknown"
		case metricsUpCount > 0:
			metricsStatus = "up"
		case metricsKnownCount > 0:
			metricsStatus = "down"
		}

		card := OverviewSiteCard{
			Kind:            "gateway",
			ID:              gw.ID,
			Name:            gw.Name,
			URL:             gw.URL,
			Version:         gw.Version,
			Enabled:         gw.Enabled,
			Online:          online,
			StatusText:      statusText,
			HeartbeatAgeSec: ageSec,
			HeartbeatText:   heartbeatText,
			MetricsStatus:   metricsStatus,
			TotalHosts:      len(gwHosts),
			OnlineHosts:     onlineCnt,
			OfflineHosts:    offlineCnt,
			WarningHosts:    warnCnt,
			FiringAlerts:    gatewayAlertCounts[gw.ID],
			DefaultGroupID:  gw.DefaultGroupID,
		}
		if gw.DefaultGroupID != 0 {
			if grp, ok := groupByID[gw.DefaultGroupID]; ok {
				card.DefaultGroupName = grp.Name
			}
		}
		if gw.SelfHostID != nil && *gw.SelfHostID != 0 {
			card.SelfHostID = *gw.SelfHostID
			if sh, ok := hostByID[*gw.SelfHostID]; ok {
				card.SelfHostName = sh.Name
				card.SelfHostIP = preferHostIP(sh)
				cpu := roundMetricValue(sh.CPUUsage)
				mem := roundMetricValue(sh.MemoryUsage)
				card.SelfCPUUsage = &cpu
				card.SelfMemoryUsage = &mem
			}
		}
		siteMatrix = append(siteMatrix, card)

		if gw.Enabled && !online {
			startedAt := gw.CreatedAt
			if gw.LastSeenAt != nil && !gw.LastSeenAt.IsZero() {
				startedAt = *gw.LastSeenAt
			}
			durSec := int64(math.Max(0, now.Sub(startedAt).Seconds()))
			summary := fmt.Sprintf("站点网关 %s 心跳超过 30 秒未更新（下辖 %d 台主机，当前离线 %d 台）", gw.Name, len(gwHosts), offlineCnt)
			allIncidents = append(allIncidents, OverviewIncidentItem{
				Key:             fmt.Sprintf("site_gateway:%d", gw.ID),
				Source:          "site_gateway",
				SourceLabel:     "站点网关",
				Severity:        "critical",
				SeverityText:    "紧急",
				Title:           "站点网关离线 · " + gw.Name,
				Target:          gw.URL,
				Summary:         summary,
				CurrentText:     "离线",
				ThresholdText:   "心跳 < 30s",
				StartedAt:       startedAt.Local().Format("2006-01-02 15:04:05"),
				DurationSeconds: durSec,
				DurationText:    formatDurationHuman(durSec),
				HostID:          card.SelfHostID,
				SiteGatewayID:   gw.ID,
				JumpPath:        "/asset/hosts",
				JumpQuery:       map[string]string{"navTab": "sites"},
			})
		}
	}

	// Add Direct Zone card when applicable.
	if appliedScope.Type != OverviewScopeSite {
		directHosts := hostsByGateway[0]
		if appliedScope.Type == OverviewScopeGroup {
			filtered := make([]*assetbiz.Host, 0, len(directHosts))
			for _, h := range directHosts {
				if matchesHostScope(h) {
					filtered = append(filtered, h)
				}
			}
			directHosts = filtered
		}
		if len(directHosts) > 0 || appliedScope.Type == OverviewScopeDirect || (appliedScope.Type == OverviewScopeAll && len(visibleGateways) == 0) {
			dOnline, dOffline, dWarn := 0, 0, 0
			for _, h := range directHosts {
				health, _ := evaluateOverviewHostHealth(h, selfGatewayForHost(h), now)
				switch health {
				case "offline":
					dOffline++
				case "warning", "critical":
					dOnline++
					dWarn++
				default:
					dOnline++
				}
			}
			siteMatrix = append(siteMatrix, OverviewSiteCard{
				Kind:          "direct",
				ID:            0,
				Name:          "中心直连区",
				Enabled:       true,
				Online:        true,
				StatusText:    "直连通道",
				HeartbeatText: "平台内网直连",
				MetricsStatus: "direct",
				TotalHosts:    len(directHosts),
				OnlineHosts:   dOnline,
				OfflineHosts:  dOffline,
				WarningHosts:  dWarn,
				FiringAlerts:  directZoneAlerts,
			})
		}
	}

	// Host firing alert incidents.
	for i := range firingHostAlerts {
		inc := &firingHostAlerts[i]
		hostAlertCounts[inc.HostID]++
		sev := "warning"
		sevText := "警告"
		if strings.EqualFold(inc.Severity, "critical") {
			sev = "critical"
			sevText = "紧急"
		}
		started := inc.CreatedAt
		if inc.StartsAt != nil && !inc.StartsAt.IsZero() {
			started = *inc.StartsAt
		} else if inc.FirstTriggeredAt != nil && !inc.FirstTriggeredAt.IsZero() {
			started = *inc.FirstTriggeredAt
		}
		durSec := int64(math.Max(0, now.Sub(started).Seconds()))
		hostName := strings.TrimSpace(inc.ResourceName)
		targetIP := strings.TrimSpace(inc.ResourceTarget)
		if h, ok := hostByID[inc.HostID]; ok {
			if hostName == "" {
				hostName = h.Name
			}
			if targetIP == "" {
				targetIP = preferHostIP(h)
			}
		}
		metricLabel := overviewHostMetricLabel(inc.Metric)
		title := metricLabel
		if inc.DimensionKey != "" && inc.DimensionValue != "" {
			title = fmt.Sprintf("%s (%s=%s)", metricLabel, inc.DimensionKey, inc.DimensionValue)
		}
		if hostName != "" {
			title = hostName + " · " + title
		}
		canAck := actor.CanHostAlerts && (actor.IsPlatformAdmin || actor.CanManageAllHosts || editableSet[inc.HostID])
		allIncidents = append(allIncidents, OverviewIncidentItem{
			Key:             fmt.Sprintf("host_alert:%d", inc.ID),
			Source:          "host_alert",
			SourceLabel:     "主机告警",
			Severity:        sev,
			SeverityText:    sevText,
			Title:           title,
			Target:          targetIP,
			Summary:         overviewFirstNonEmpty(inc.Summary, title),
			Metric:          inc.Metric,
			CurrentText:     formatOverviewMetricValue(inc.Metric, inc.CurrentValue),
			ThresholdText:   formatOverviewMetricValue(inc.Metric, inc.ThresholdValue),
			StartedAt:       started.Local().Format("2006-01-02 15:04:05"),
			DurationSeconds: durSec,
			DurationText:    formatDurationHuman(durSec),
			HostID:          inc.HostID,
			IncidentID:      inc.ID,
			Acknowledged:    inc.AcknowledgedAt != nil,
			AcknowledgedBy:  inc.AcknowledgedBy,
			CanAck:          canAck,
			JumpPath:        "/monitor/host-alert-rules",
		})
	}

	allIncidents = append(allIncidents, availIncidents...)
	allIncidents = append(allIncidents, netIncidents...)
	allIncidents = append(allIncidents, logIncidents...)
	allIncidents = append(allIncidents, backupIncidents...)
	allIncidents = append(allIncidents, k8sIncidents...)

	sortOverviewIncidents(allIncidents)

	breakdown := OverviewIncidentBreakdown{Total: len(allIncidents)}
	unackedCount := 0
	for i := range allIncidents {
		it := &allIncidents[i]
		if it.Severity == "critical" {
			breakdown.Critical++
		} else {
			breakdown.Warning++
		}
		if !it.Acknowledged {
			unackedCount++
		}
		switch it.Source {
		case "host_alert":
			breakdown.HostAlert++
		case "site_gateway":
			breakdown.SiteGateway++
		case "availability":
			breakdown.Availability++
		case "network_device":
			breakdown.NetworkDevice++
		case "application_log":
			breakdown.ApplicationLog++
		case "file_backup":
			breakdown.FileBackup++
		case "kubernetes":
			breakdown.Kubernetes++
		}
	}
	if len(allIncidents) > overviewIncidentLimit {
		allIncidents = allIncidents[:overviewIncidentLimit]
	}

	// 5. Scoped host stats & Top-N Hotspots.
	healthyHosts, warningHosts, criticalHosts, offlineHosts := 0, 0, 0, 0
	linuxHosts, windowsHosts := 0, 0
	for _, h := range scopedHosts {
		if strings.EqualFold(h.OSType, assetbiz.OSTypeWindows) {
			windowsHosts++
		} else {
			linuxHosts++
		}
		health, _ := evaluateOverviewHostHealth(h, selfGatewayForHost(h), now)
		switch health {
		case "healthy":
			healthyHosts++
		case "warning":
			warningHosts++
		case "critical":
			criticalHosts++
		case "offline":
			offlineHosts++
		}
	}

	onlineRate := 0.0
	if len(scopedHosts) > 0 {
		onlineRate = roundMetricValue(float64(len(scopedHosts)-offlineHosts) / float64(len(scopedHosts)) * 100)
	}

	hotspots := buildOverviewHotspots(
		scopedHosts,
		now,
		promTelemetry,
		hostAlertCounts,
		gatewayByID,
		groupByID,
		hostByID,
		hostEffectiveGatewayID,
		selfGatewayForHost,
		actor,
	)
	s.enrichDiskHotspotMounts(ctx, hotspots.Disk)

	clusterTrend := buildOverviewClusterTrend(rangeSpec, scopedHosts, promTelemetry)

	score, posture, postureText, deductions := computePostureScore(
		breakdown.Critical,
		breakdown.Warning,
		offlineGatewayCount,
		len(scopedHosts),
		offlineHosts,
		availDomain.AvailabilityRate,
		availDomain.ExpiringCertCount(),
	)

	pulse := OverviewPulseCards{
		HealthScore:         score,
		Posture:             posture,
		PostureText:         postureText,
		Deductions:          deductions,
		ActiveAlertTotal:    breakdown.Total,
		CriticalAlerts:      breakdown.Critical,
		WarningAlerts:       breakdown.Warning,
		UnackedAlerts:       unackedCount,
		TotalAssetHosts:     len(scopedAssetHosts),
		MonitoredHosts:      len(scopedHosts),
		HealthyHosts:        healthyHosts,
		WarningHosts:        warningHosts,
		CriticalHosts:       criticalHosts,
		OfflineHosts:        offlineHosts,
		LinuxHosts:          linuxHosts,
		WindowsHosts:        windowsHosts,
		AgentOnlineRate:     onlineRate,
		EnabledSiteGateways: enabledGatewayCount,
		OnlineSiteGateways:  onlineGatewayCount,
		OfflineSiteGateways: offlineGatewayCount,
		AvailabilityEnabled: availDomain.Enabled,
		AvailabilityUp:      availDomain.Up,
		AvailabilityDown:    availDomain.Down,
		AvailabilityRate:    availDomain.AvailabilityRate,
		AvailabilityAvgMs:   availDomain.AvgResponseMs,
		ExpiringCertCount:   availDomain.ExpiringCertCount(),
	}
	if len(failedDomains) > 0 {
		pulse.DataIncomplete = true
		pulse.FailedDomains = failedDomains
		pulse.HealthScore = 0
		if pulse.Posture == "healthy" {
			pulse.Posture = "degraded"
		}
		pulse.PostureText = fmt.Sprintf("数据不完整（%s读取失败）", strings.Join(failedDomains, "、"))
		pulse.Deductions = append([]string{pulse.PostureText}, pulse.Deductions...)
	}

	return &OverviewResult{
		GeneratedAt:      now.Format("2006-01-02 15:04:05"),
		Scope:            appliedScope,
		Range:            rangeSpec.Key,
		PrometheusStatus: promTelemetry.status,
		Capabilities: OverviewCapabilities{
			Hosts:          actor.CanHosts || actor.CanOverview,
			HostAlerts:     actor.CanHostAlerts,
			Availability:   actor.CanAvailability,
			NetworkDevices: actor.CanNetworkDevices,
			Databases:      actor.CanDatabases,
			AppLogs:        actor.CanAppLogs,
			FileBackups:    actor.CanFileBackups,
			HostInspection: actor.CanHostInspection,
			SiteGateways:   actor.CanSiteGateways,
			HostManage:     actor.CanHostManage,
			Kubernetes:     actor.CanKubernetes,
		},
		Scopes: OverviewScopeCatalog{
			TotalHosts:      len(monitoredHosts),
			DirectHostCount: directMonitoredCount,
			SiteGateways:    siteOptions,
			AssetGroups:     groupOptions,
		},
		Pulse:           pulse,
		ActiveIncidents: allIncidents,
		IncidentCounts:  breakdown,
		SiteMatrix:      siteMatrix,
		ClusterTrend:    clusterTrend,
		Hotspots:        hotspots,
		Domains: OverviewDomainGrid{
			Availability:   availDomain,
			NetworkDevices: netDomain,
			Databases:      OverviewDatabaseDomain{Authorized: actor.CanDatabases},
			LogsAndBackups: logsBackupsDomain,
			Kubernetes:     k8sDomain,
		},
	}, nil
}

func (d OverviewAvailabilityDomain) ExpiringCertCount() int {
	if d.ExpiringCertTotal > 0 {
		return d.ExpiringCertTotal
	}
	return len(d.ExpiringCerts)
}

type overviewSiteMetricState struct {
	GatewayID uint
	Up        bool
}

type overviewPromTelemetry struct {
	status          OverviewDatasourceStatus
	cpuInstant      map[uint]float64
	memInstant      map[uint]float64
	load1Instant    map[uint]float64
	diskBusyPct     map[uint]float64
	diskAwaitMs     map[uint]float64
	netRxBytesPerS  map[uint]float64
	netTxBytesPerS  map[uint]float64
	cpuSeries       map[uint][]prometheusSample
	memSeries       map[uint][]prometheusSample
	diskBusySeries  map[uint][]prometheusSample
	netTotalSeries  map[uint][]prometheusSample
	siteMetrics     map[uint]overviewSiteMetricState
}

func (s *MonitorOverviewService) collectPrometheusTelemetry(
	ctx context.Context,
	now time.Time,
	rangeSpec overviewRangeSpec,
	scopedHosts []*assetbiz.Host,
	unrestrictedAll bool,
) overviewPromTelemetry {
	out := overviewPromTelemetry{
		cpuInstant:     make(map[uint]float64),
		memInstant:     make(map[uint]float64),
		load1Instant:   make(map[uint]float64),
		diskBusyPct:    make(map[uint]float64),
		diskAwaitMs:    make(map[uint]float64),
		netRxBytesPerS: make(map[uint]float64),
		netTxBytesPerS: make(map[uint]float64),
		cpuSeries:      make(map[uint][]prometheusSample),
		memSeries:      make(map[uint][]prometheusSample),
		diskBusySeries: make(map[uint][]prometheusSample),
		netTotalSeries: make(map[uint][]prometheusSample),
		siteMetrics:    make(map[uint]overviewSiteMetricState),
	}

	baseURL := strings.TrimSpace(s.promCfg.GetBaseURL())
	if !s.promCfg.Enabled || baseURL == "" {
		out.status = OverviewDatasourceStatus{
			Configured: false,
			Available:  false,
			Degraded:   false,
			Message:    "未启用 Prometheus 时序引擎，当前展示 Agent 实时上报快照",
		}
		return out
	}
	out.status.Configured = true
	if len(scopedHosts) == 0 {
		out.status.Available = true
		return out
	}

	hostFilter := ""
	if !unrestrictedAll && len(scopedHosts) <= 400 {
		parts := make([]string, 0, len(scopedHosts))
		for _, h := range scopedHosts {
			parts = append(parts, strconv.FormatUint(uint64(h.ID), 10))
		}
		hostFilter = fmt.Sprintf(`host_id=~"^(%s)$"`, strings.Join(parts, "|"))
	}
	withFilter := func(extra string) string {
		switch {
		case hostFilter != "" && extra != "":
			return "{" + hostFilter + "," + extra + "}"
		case hostFilter != "":
			return "{" + hostFilter + "}"
		case extra != "":
			return "{" + extra + "}"
		default:
			return ""
		}
	}

	diskFilter := `device!~"^(loop|ram|fd|sr|dm-|overlay|tmpfs|shm).*"`
	nicFilter := `interface!~"^(lo|docker0|veth|br-|cali|flannel|cni).*"`

	start := now.Add(-rangeSpec.Duration)
	var (
		mu       sync.Mutex
		wg       sync.WaitGroup
		anyOK    bool
		firstErr error
	)

	recordResult := func(err error) {
		mu.Lock()
		defer mu.Unlock()
		if err == nil {
			anyOK = true
		} else if firstErr == nil {
			firstErr = err
		}
	}

	runInstant := func(expr string, dest map[uint]float64) {
		wg.Add(1)
		go func() {
			defer wg.Done()
			res, err := s.queryPromInstantByHost(ctx, expr, now)
			recordResult(err)
			if err != nil {
				return
			}
			mu.Lock()
			for k, v := range res {
				dest[k] = v
			}
			mu.Unlock()
		}()
	}

	runRange := func(expr string, dest map[uint][]prometheusSample) {
		wg.Add(1)
		go func() {
			defer wg.Done()
			res, err := s.queryPromRangeByHost(ctx, expr, start, now, rangeSpec.Step)
			recordResult(err)
			if err != nil {
				return
			}
			mu.Lock()
			for k, v := range res {
				dest[k] = v
			}
			mu.Unlock()
		}()
	}

	runInstant(`max by (host_id) (opshub_agent_cpu_usage_percent`+withFilter("")+`)`, out.cpuInstant)
	runInstant(`max by (host_id) (opshub_agent_memory_usage_percent`+withFilter("")+`)`, out.memInstant)
	runInstant(`max by (host_id) (opshub_agent_load1`+withFilter("")+`)`, out.load1Instant)
	runInstant(`max by (host_id) (clamp_max(rate(opshub_agent_disk_io_time_seconds_total`+withFilter(diskFilter)+`[5m]) * 100, 100))`, out.diskBusyPct)
	runInstant(
		`max by (host_id) (((rate(opshub_agent_disk_read_time_seconds_total`+withFilter(diskFilter)+`[5m]) + rate(opshub_agent_disk_write_time_seconds_total`+withFilter(diskFilter)+`[5m])) / clamp_min(rate(opshub_agent_disk_reads_completed_total`+withFilter(diskFilter)+`[5m]) + rate(opshub_agent_disk_writes_completed_total`+withFilter(diskFilter)+`[5m]), 0.1)) * 1000)`,
		out.diskAwaitMs,
	)
	runInstant(`sum by (host_id) (rate(opshub_agent_network_receive_bytes_total`+withFilter(nicFilter)+`[5m]))`, out.netRxBytesPerS)
	runInstant(`sum by (host_id) (rate(opshub_agent_network_transmit_bytes_total`+withFilter(nicFilter)+`[5m]))`, out.netTxBytesPerS)

	runRange(`max by (host_id) (opshub_agent_cpu_usage_percent`+withFilter("")+`)`, out.cpuSeries)
	runRange(`max by (host_id) (opshub_agent_memory_usage_percent`+withFilter("")+`)`, out.memSeries)
	runRange(`max by (host_id) (clamp_max(rate(opshub_agent_disk_io_time_seconds_total`+withFilter(diskFilter)+`[5m]) * 100, 100))`, out.diskBusySeries)
	runRange(
		`sum by (host_id) (rate(opshub_agent_network_receive_bytes_total`+withFilter(nicFilter)+`[5m])) + sum by (host_id) (rate(opshub_agent_network_transmit_bytes_total`+withFilter(nicFilter)+`[5m]))`,
		out.netTotalSeries,
	)

	wg.Add(1)
	go func() {
		defer wg.Done()
		selector := `up{job="opshub_agent",opshub_gateway_id!=""}`
		expr := fmt.Sprintf("%s and (time() - timestamp(%s) < 180)", selector, selector)
		rows, err := s.queryPromSiteMetrics(ctx, expr, now)
		recordResult(err)
		if err != nil {
			return
		}
		mu.Lock()
		for k, v := range rows {
			out.siteMetrics[k] = v
		}
		mu.Unlock()
	}()

	wg.Wait()

	if anyOK {
		out.status.Available = true
		out.status.Degraded = false
	} else {
		out.status.Available = false
		out.status.Degraded = true
		out.status.Message = "时序引擎暂不可达，已自动回退至 Agent 最新上报快照"
	}
	return out
}

type promVectorResponse struct {
	Status string `json:"status"`
	Error  string `json:"error"`
	Data   struct {
		ResultType string `json:"resultType"`
		Result     []struct {
			Metric map[string]string `json:"metric"`
			Value  []interface{}     `json:"value"`
		} `json:"result"`
	} `json:"data"`
}

func (s *MonitorOverviewService) queryPromInstantByHost(ctx context.Context, expr string, at time.Time) (map[uint]float64, error) {
	baseURL := strings.TrimSpace(s.promCfg.GetBaseURL())
	if baseURL == "" {
		return nil, nil
	}
	values := url.Values{}
	values.Set("query", expr)
	values.Set("time", strconv.FormatInt(at.Unix(), 10))

	subCtx, cancel := context.WithTimeout(ctx, overviewSubQueryTimeout)
	defer cancel()

	req, err := http.NewRequestWithContext(subCtx, http.MethodGet, baseURL+"/api/v1/query?"+values.Encode(), nil)
	if err != nil {
		return nil, err
	}
	resp, err := s.httpClient.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	body, err := io.ReadAll(io.LimitReader(resp.Body, 4<<20))
	if err != nil {
		return nil, err
	}
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("prometheus status %d", resp.StatusCode)
	}
	var parsed promVectorResponse
	if err := json.Unmarshal(body, &parsed); err != nil || parsed.Status != "success" {
		return nil, fmt.Errorf("prometheus query failed")
	}
	result := make(map[uint]float64, len(parsed.Data.Result))
	for _, item := range parsed.Data.Result {
		hostID, err := strconv.ParseUint(strings.TrimSpace(item.Metric["host_id"]), 10, 32)
		if err != nil || hostID == 0 || len(item.Value) != 2 {
			continue
		}
		rawStr, ok := asString(item.Value[1])
		if !ok {
			continue
		}
		val, err := strconv.ParseFloat(rawStr, 64)
		if err != nil || math.IsNaN(val) || math.IsInf(val, 0) {
			continue
		}
		result[uint(hostID)] = val
	}
	return result, nil
}

func (s *MonitorOverviewService) queryPromSiteMetrics(ctx context.Context, expr string, at time.Time) (map[uint]overviewSiteMetricState, error) {
	baseURL := strings.TrimSpace(s.promCfg.GetBaseURL())
	if baseURL == "" {
		return nil, nil
	}
	values := url.Values{}
	values.Set("query", expr)
	values.Set("time", strconv.FormatInt(at.Unix(), 10))

	subCtx, cancel := context.WithTimeout(ctx, overviewSubQueryTimeout)
	defer cancel()

	req, err := http.NewRequestWithContext(subCtx, http.MethodGet, baseURL+"/api/v1/query?"+values.Encode(), nil)
	if err != nil {
		return nil, err
	}
	resp, err := s.httpClient.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	body, err := io.ReadAll(io.LimitReader(resp.Body, 2<<20))
	if err != nil {
		return nil, err
	}
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("prometheus status %d", resp.StatusCode)
	}
	var parsed promVectorResponse
	if err := json.Unmarshal(body, &parsed); err != nil || parsed.Status != "success" {
		return nil, fmt.Errorf("prometheus site query failed")
	}
	out := make(map[uint]overviewSiteMetricState, len(parsed.Data.Result))
	for _, item := range parsed.Data.Result {
		hostID, err1 := strconv.ParseUint(strings.TrimSpace(item.Metric["host_id"]), 10, 32)
		gwID, err2 := strconv.ParseUint(strings.TrimSpace(item.Metric[agentgateway.MetricGatewayLabel]), 10, 32)
		if err1 != nil || err2 != nil || hostID == 0 || gwID == 0 || len(item.Value) != 2 {
			continue
		}
		rawStr, _ := asString(item.Value[1])
		out[uint(hostID)] = overviewSiteMetricState{
			GatewayID: uint(gwID),
			Up:        rawStr == "1",
		}
	}
	return out, nil
}

func (s *MonitorOverviewService) queryPromRangeByHost(ctx context.Context, expr string, start, end time.Time, step time.Duration) (map[uint][]prometheusSample, error) {
	baseURL := strings.TrimSpace(s.promCfg.GetBaseURL())
	if baseURL == "" {
		return nil, nil
	}
	values := url.Values{}
	values.Set("query", expr)
	values.Set("start", strconv.FormatInt(start.Unix(), 10))
	values.Set("end", strconv.FormatInt(end.Unix(), 10))
	values.Set("step", strconv.FormatInt(int64(step/time.Second), 10))

	subCtx, cancel := context.WithTimeout(ctx, overviewSubQueryTimeout)
	defer cancel()

	req, err := http.NewRequestWithContext(subCtx, http.MethodGet, baseURL+"/api/v1/query_range?"+values.Encode(), nil)
	if err != nil {
		return nil, err
	}
	resp, err := s.httpClient.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	body, err := io.ReadAll(io.LimitReader(resp.Body, 8<<20))
	if err != nil {
		return nil, err
	}
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("prometheus range status %d", resp.StatusCode)
	}
	var parsed prometheusQueryRangeResponse
	if err := json.Unmarshal(body, &parsed); err != nil || parsed.Status != "success" {
		return nil, fmt.Errorf("prometheus range query failed")
	}
	out := make(map[uint][]prometheusSample, len(parsed.Data.Result))
	for _, series := range parsed.Data.Result {
		hostID, err := strconv.ParseUint(strings.TrimSpace(series.Metric["host_id"]), 10, 32)
		if err != nil || hostID == 0 {
			continue
		}
		samples := parsePrometheusSamples(series.Values)
		if len(samples) > 0 {
			out[uint(hostID)] = samples
		}
	}
	return out, nil
}

func (s *MonitorOverviewService) collectAvailabilityTelemetry(
	ctx context.Context,
	now time.Time,
	actor OverviewActor,
	scopeType string,
	scopedHostSet map[uint]bool,
) (OverviewAvailabilityDomain, []OverviewIncidentItem) {
	domain := OverviewAvailabilityDomain{
		Authorized:     actor.CanAvailability,
		AbnormalProbes: make([]OverviewProbeItem, 0),
		SlowestProbes:  make([]OverviewProbeItem, 0),
		ExpiringCerts:  make([]OverviewCertificateItem, 0),
	}
	if !actor.CanAvailability {
		return domain, nil
	}

	subCtx, cancel := context.WithTimeout(ctx, overviewSubQueryTimeout)
	defer cancel()

	availActor := AvailabilityActor{UserID: actor.UserID, Admin: actor.IsPlatformAdmin}
	var monitors []model.AvailabilityMonitor
	if err := availabilityScope(s.db.WithContext(subCtx), availActor).Order("id ASC").Find(&monitors).Error; err != nil {
		return domain, nil
	}

	visibleMonitors := make(map[uint]*model.AvailabilityMonitor, len(monitors))
	var latencySum float64
	var latencyCnt int
	slowCandidates := make([]OverviewProbeItem, 0, len(monitors))

	for i := range monitors {
		m := &monitors[i]
		if m.HostID != 0 && actor.AllowedHostIDs != nil && !slices.Contains(actor.AllowedHostIDs, m.HostID) {
			continue
		}
		if scopeType != OverviewScopeAll {
			if m.HostID == 0 || !scopedHostSet[m.HostID] {
				continue
			}
		}
		visibleMonitors[m.ID] = m
		domain.Total++
		if !m.Enabled {
			continue
		}
		domain.Enabled++
		st := AvailabilityDisplayStatus(m, now)
		switch st {
		case "normal":
			domain.Up++
		case "abnormal":
			domain.Down++
			domain.AbnormalProbes = append(domain.AbnormalProbes, OverviewProbeItem{
				ID:           m.ID,
				Name:         m.Name,
				Type:         strings.ToUpper(m.Type),
				Target:       availabilitySafeTarget(m.Target),
				Status:       st,
				ResponseTime: m.ResponseTime,
				Message:      m.Message,
			})
		case "maintenance":
			domain.Maintenance++
		default:
			domain.Unknown++
		}

		if m.ResponseTime != nil && *m.ResponseTime >= 0 && st != "paused" {
			ms := roundMetricValue(*m.ResponseTime)
			latencySum += ms
			latencyCnt++
			slowCandidates = append(slowCandidates, OverviewProbeItem{
				ID:           m.ID,
				Name:         m.Name,
				Type:         strings.ToUpper(m.Type),
				Target:       availabilitySafeTarget(m.Target),
				Status:       st,
				ResponseTime: &ms,
				Message:      m.Message,
			})
		}

		if m.SSLExpiry != nil && !m.SSLExpiry.IsZero() {
			daysLeft := int(math.Floor(m.SSLExpiry.Sub(now).Hours() / 24))
			warnDays := m.SSLWarningDays
			if warnDays <= 0 {
				warnDays = 30
			}
			if daysLeft <= warnDays {
				sev := "warning"
				if daysLeft <= 7 {
					sev = "critical"
				}
				domain.ExpiringCerts = append(domain.ExpiringCerts, OverviewCertificateItem{
					MonitorID: m.ID,
					Name:      m.Name,
					Target:    availabilitySafeTarget(m.Target),
					ExpiresAt: m.SSLExpiry.Local().Format("2006-01-02"),
					DaysLeft:  daysLeft,
					Severity:  sev,
				})
			}
		}
	}

	domain.Configured = domain.Total > 0
	evalTotal := domain.Up + domain.Down
	if evalTotal > 0 {
		rate := roundMetricValue(float64(domain.Up) / float64(evalTotal) * 100)
		domain.AvailabilityRate = &rate
	}
	if latencyCnt > 0 {
		avg := roundMetricValue(latencySum / float64(latencyCnt))
		domain.AvgResponseMs = &avg
	}

	sort.Slice(slowCandidates, func(i, j int) bool {
		return monitorPointerFloatValue(slowCandidates[i].ResponseTime) > monitorPointerFloatValue(slowCandidates[j].ResponseTime)
	})
	if len(slowCandidates) > 3 {
		slowCandidates = slowCandidates[:3]
	}
	domain.SlowestProbes = slowCandidates

	if len(domain.AbnormalProbes) > 4 {
		domain.AbnormalProbes = domain.AbnormalProbes[:4]
	}

	sort.Slice(domain.ExpiringCerts, func(i, j int) bool {
		return domain.ExpiringCerts[i].DaysLeft < domain.ExpiringCerts[j].DaysLeft
	})
	domain.ExpiringCertTotal = len(domain.ExpiringCerts)
	if len(domain.ExpiringCerts) > 5 {
		domain.ExpiringCerts = domain.ExpiringCerts[:5]
	}

	if len(visibleMonitors) == 0 {
		return domain, nil
	}
	monitorIDs := make([]uint, 0, len(visibleMonitors))
	for id := range visibleMonitors {
		monitorIDs = append(monitorIDs, id)
	}

	var openIncidents []model.AvailabilityIncident
	if err := s.db.WithContext(subCtx).
		Where("status = ? AND ended_at IS NULL AND monitor_id IN ?", "firing", monitorIDs).
		Order("started_at ASC").
		Find(&openIncidents).Error; err != nil {
		return domain, nil
	}

	incidents := make([]OverviewIncidentItem, 0, len(openIncidents))
	for i := range openIncidents {
		inc := &openIncidents[i]
		durSec := int64(math.Max(0, now.Sub(inc.StartedAt).Seconds()))
		mType := "服务拨测"
		if m, ok := visibleMonitors[inc.MonitorID]; ok && m.Type != "" {
			mType = strings.ToUpper(m.Type) + " 拨测"
		}
		incidents = append(incidents, OverviewIncidentItem{
			Key:             fmt.Sprintf("availability:%d", inc.ID),
			Source:          "availability",
			SourceLabel:     "可用性监控",
			Severity:        "critical",
			SeverityText:    "紧急",
			Title:           fmt.Sprintf("%s中断 · %s", mType, inc.MonitorName),
			Target:          availabilitySafeTarget(inc.Target),
			Summary:         overviewFirstNonEmpty(inc.Reason, "探测目标不可达或响应校验未通过"),
			CurrentText:     "探测异常",
			ThresholdText:   "连续失败超阈值",
			StartedAt:       inc.StartedAt.Local().Format("2006-01-02 15:04:05"),
			DurationSeconds: durSec,
			DurationText:    formatDurationHuman(durSec),
			HostID:          inc.HostID,
			IncidentID:      inc.ID,
			JumpPath:        "/monitor/domain",
			JumpQuery:       map[string]string{"monitorId": strconv.FormatUint(uint64(inc.MonitorID), 10)},
		})
	}
	return domain, incidents
}

func (s *MonitorOverviewService) collectNetworkTelemetry(
	ctx context.Context,
	now time.Time,
	actor OverviewActor,
	scopeType string,
) (OverviewNetworkDomain, []OverviewIncidentItem) {
	domain := OverviewNetworkDomain{
		Authorized:    actor.CanNetworkDevices,
		TopInterfaces: make([]OverviewNetworkInterface, 0),
	}
	if !actor.CanNetworkDevices || scopeType != OverviewScopeAll {
		return domain, nil
	}

	subCtx, cancel := context.WithTimeout(ctx, overviewSubQueryTimeout)
	defer cancel()

	var devices []assetbiz.NetworkDevice
	if err := s.db.WithContext(subCtx).Order("id ASC").Find(&devices).Error; err != nil {
		return domain, nil
	}
	domain.TotalDevices = len(devices)
	if len(devices) == 0 {
		return domain, nil
	}

	deviceMap := make(map[uint]*assetbiz.NetworkDevice, len(devices))
	for i := range devices {
		deviceMap[devices[i].ID] = &devices[i]
	}

	var monitors []assetbiz.NetworkDeviceMonitor
	if err := s.db.WithContext(subCtx).Find(&monitors).Error; err != nil {
		return domain, nil
	}

	incidents := make([]OverviewIncidentItem, 0)
	ifCandidates := make([]OverviewNetworkInterface, 0)

	for i := range monitors {
		m := &monitors[i]
		dev := deviceMap[m.DeviceID]
		if dev == nil || !m.Enabled {
			continue
		}
		domain.EnabledMonitor++
		st := m.Status(now)
		if st == "ok" {
			domain.HealthyDevices++
		} else if st == "failed" || st == "stale" {
			domain.Abnormal++
		}

		if st == "failed" {
			domain.ActiveAlerts++
			started := now
			if m.LastAttemptAt != nil && !m.LastAttemptAt.IsZero() {
				started = *m.LastAttemptAt
			}
			durSec := int64(math.Max(0, now.Sub(started).Seconds()))
			incidents = append(incidents, OverviewIncidentItem{
				Key:             fmt.Sprintf("network_device:%d:poll", dev.ID),
				Source:          "network_device",
				SourceLabel:     "网络设备",
				Severity:        "critical",
				SeverityText:    "紧急",
				Title:           "SNMP 采集异常 · " + dev.Name,
				Target:          dev.Address,
				Summary:         overviewFirstNonEmpty(m.LastError, "网络设备 SNMP 轮询失败"),
				CurrentText:     "不可达",
				StartedAt:       started.Local().Format("2006-01-02 15:04:05"),
				DurationSeconds: durSec,
				DurationText:    formatDurationHuman(durSec),
				JumpPath:        "/monitor/network-devices",
				JumpQuery:       map[string]string{"deviceId": strconv.FormatUint(uint64(dev.ID), 10)},
			})
		}

		for _, ls := range m.LinkStates {
			if !ls.Firing {
				continue
			}
			domain.ActiveAlerts++
			started := now
			if m.Snapshot != nil && !m.Snapshot.At.IsZero() {
				started = m.Snapshot.At
			}
			durSec := int64(math.Max(0, now.Sub(started).Seconds()))
			incidents = append(incidents, OverviewIncidentItem{
				Key:             fmt.Sprintf("network_link:%d:%d", dev.ID, ls.Index),
				Source:          "network_device",
				SourceLabel:     "网络链路",
				Severity:        "critical",
				SeverityText:    "紧急",
				Title:           fmt.Sprintf("关键接口中断 · %s / %s", dev.Name, ls.Name),
				Target:          dev.Address,
				Summary:         fmt.Sprintf("设备 %s 关键链路接口 %s 状态为 Down", dev.Name, ls.Name),
				CurrentText:     "DOWN",
				ThresholdText:   "UP",
				StartedAt:       started.Local().Format("2006-01-02 15:04:05"),
				DurationSeconds: durSec,
				DurationText:    formatDurationHuman(durSec),
				JumpPath:        "/monitor/network-devices",
				JumpQuery: map[string]string{
					"deviceId":  strconv.FormatUint(uint64(dev.ID), 10),
					"interface": strconv.FormatUint(uint64(ls.Index), 10),
				},
			})
		}

		for _, as := range m.AlertStates {
			if !as.Firing {
				continue
			}
			domain.ActiveAlerts++
			started := now
			if m.Snapshot != nil && !m.Snapshot.At.IsZero() {
				started = m.Snapshot.At
			}
			durSec := int64(math.Max(0, now.Sub(started).Seconds()))
			incidents = append(incidents, OverviewIncidentItem{
				Key:             fmt.Sprintf("network_alert:%d:%s", dev.ID, as.Key),
				Source:          "network_device",
				SourceLabel:     "网络设备",
				Severity:        "warning",
				SeverityText:    "警告",
				Title:           fmt.Sprintf("设备指标告警 · %s (%s)", dev.Name, overviewFirstNonEmpty(as.Target, as.AlertType, as.Key)),
				Target:          dev.Address,
				Summary:         fmt.Sprintf("网络设备 %s 触发 %s 监控告警", dev.Name, overviewFirstNonEmpty(as.AlertType, as.Key)),
				StartedAt:       started.Local().Format("2006-01-02 15:04:05"),
				DurationSeconds: durSec,
				DurationText:    formatDurationHuman(durSec),
				JumpPath:        "/monitor/network-devices",
				JumpQuery:       map[string]string{"deviceId": strconv.FormatUint(uint64(dev.ID), 10)},
			})
		}

		if m.Snapshot != nil && len(m.Snapshot.Ports) > 0 {
			keySet := make(map[uint32]bool, len(m.KeyInterfaces))
			for _, k := range m.KeyInterfaces {
				keySet[k.Index] = true
			}
			for _, port := range m.Snapshot.Ports {
				if len(keySet) > 0 && !keySet[port.Index] {
					continue
				}
				if port.InBPS == nil && port.OutBPS == nil && len(keySet) == 0 {
					continue
				}
				inBps := 0.0
				if port.InBPS != nil {
					inBps = *port.InBPS
				}
				outBps := 0.0
				if port.OutBPS != nil {
					outBps = *port.OutBPS
				}
				var utilPct *float64
				if port.Speed > 0 && (port.InBPS != nil || port.OutBPS != nil) {
					u := roundMetricValue(math.Min(100, math.Max(inBps, outBps)/float64(port.Speed)*100))
					utilPct = &u
				}
				ifCandidates = append(ifCandidates, OverviewNetworkInterface{
					DeviceID:           dev.ID,
					DeviceName:         dev.Name,
					DeviceType:         dev.DeviceType,
					InterfaceIndex:     port.Index,
					InterfaceName:      overviewFirstNonEmpty(port.Name, port.Alias, fmt.Sprintf("if-%d", port.Index)),
					Status:             assetbiz.NetworkLinkStatus(port.SNMPInterface),
					InBps:              roundMetricValue(inBps),
					OutBps:             roundMetricValue(outBps),
					TrafficText:        fmt.Sprintf("入 %s / 出 %s", formatBitsPerSec(inBps), formatBitsPerSec(outBps)),
					UtilizationPercent: utilPct,
				})
			}
		}
	}

	domain.Configured = domain.TotalDevices > 0 || domain.EnabledMonitor > 0
	sort.Slice(ifCandidates, func(i, j int) bool {
		ui := monitorPointerFloatValue(ifCandidates[i].UtilizationPercent)
		uj := monitorPointerFloatValue(ifCandidates[j].UtilizationPercent)
		if ui != uj {
			return ui > uj
		}
		return (ifCandidates[i].InBps + ifCandidates[i].OutBps) > (ifCandidates[j].InBps + ifCandidates[j].OutBps)
	})
	if len(ifCandidates) > 4 {
		ifCandidates = ifCandidates[:4]
	}
	domain.TopInterfaces = ifCandidates

	return domain, incidents
}

func (s *MonitorOverviewService) collectLogsAndBackupsTelemetry(
	ctx context.Context,
	now time.Time,
	actor OverviewActor,
	scopeType string,
	scopedHostIDs []uint,
	scopedHostSet map[uint]bool,
	hostByID map[uint]*assetbiz.Host,
) (OverviewLogsAndBackupsDomain, []OverviewIncidentItem, []OverviewIncidentItem) {
	domain := OverviewLogsAndBackupsDomain{
		LogsAuthorized:   actor.CanAppLogs,
		BackupAuthorized: actor.CanFileBackups,
	}
	logIncidents := make([]OverviewIncidentItem, 0)
	backupIncidents := make([]OverviewIncidentItem, 0)

	subCtx, cancel := context.WithTimeout(ctx, overviewSubQueryTimeout)
	defer cancel()

	if actor.CanAppLogs {
		var sources []model.ApplicationLogSource
		sq := s.db.WithContext(subCtx).Where("deleted_at IS NULL")
		if actor.AllowedHostIDs != nil || scopeType != OverviewScopeAll {
			if len(scopedHostIDs) == 0 {
				sq = sq.Where("1 = 0")
			} else {
				sq = sq.Where("host_id IN ?", scopedHostIDs)
			}
		}
		if err := sq.Find(&sources).Error; err == nil {
			sourceIDs := make([]uint, 0, len(sources))
			for i := range sources {
				src := sources[i]
				domain.LogSourcesTotal++
				if ApplicationLogHealth(src, now) == "healthy" {
					domain.LogSourcesHealthy++
				}
				sourceIDs = append(sourceIDs, src.ID)
			}
			domain.LogsConfigured = domain.LogSourcesTotal > 0
			if len(sourceIDs) > 0 {
				var rulesCount int64
				if err := s.db.WithContext(subCtx).Model(&model.ApplicationLogRule{}).
					Where("deleted_at IS NULL AND enabled = ? AND source_id IN ?", true, sourceIDs).
					Count(&rulesCount).Error; err == nil {
					domain.LogRulesEnabled = int(rulesCount)
				}
				var firing []model.ApplicationLogIncident
				if err := s.db.WithContext(subCtx).
					Where("status = ? AND ended_at IS NULL AND source_id IN ?", "firing", sourceIDs).
					Order("started_at ASC").
					Find(&firing).Error; err == nil {
					domain.LogFiringAlerts = len(firing)
					for i := range firing {
						inc := &firing[i]
						sev := "warning"
						sevText := "警告"
						if strings.EqualFold(inc.Severity, "critical") {
							sev = "critical"
							sevText = "紧急"
						}
						durSec := int64(math.Max(0, now.Sub(inc.StartedAt).Seconds()))
						target := inc.Application
						if h, ok := hostByID[inc.HostID]; ok {
							target = fmt.Sprintf("%s (%s)", h.Name, preferHostIP(h))
						}
						logIncidents = append(logIncidents, OverviewIncidentItem{
							Key:             fmt.Sprintf("application_log:%d", inc.ID),
							Source:          "application_log",
							SourceLabel:     "日志监控",
							Severity:        sev,
							SeverityText:    sevText,
							Title:           fmt.Sprintf("%s · %s", inc.Application, inc.RuleName),
							Target:          target,
							Summary:         overviewFirstNonEmpty(inc.Condition, inc.RuleName),
							CurrentText:     fmt.Sprintf("命中 %d 次", inc.TriggerCount),
							StartedAt:       inc.StartedAt.Local().Format("2006-01-02 15:04:05"),
							DurationSeconds: durSec,
							DurationText:    formatDurationHuman(durSec),
							HostID:          inc.HostID,
							IncidentID:      inc.ID,
							JumpPath:        "/monitor/application-logs",
							JumpQuery:       map[string]string{"sourceId": strconv.FormatUint(uint64(inc.SourceID), 10)},
						})
					}
				}
			}
		}
	}

	if actor.CanFileBackups {
		isAdminScope := (actor.IsPlatformAdmin || actor.CanManageAllHosts) && scopeType == OverviewScopeAll
		fbScope := FileBackupReadScope{
			Admin:   isAdminScope,
			HostIDs: scopedHostIDs,
		}
		var totalPol, enabledPol int64
		_ = fbScope.policies(s.db.WithContext(subCtx).Model(&model.FileBackupPolicy{})).Count(&totalPol).Error
		_ = fbScope.policies(s.db.WithContext(subCtx).Model(&model.FileBackupPolicy{}).Where("enabled = ?", true)).Count(&enabledPol).Error
		domain.BackupPolicies = totalPol
		domain.BackupEnabled = enabledPol
		domain.BackupConfigured = totalPol > 0

		since24h := now.Add(-24 * time.Hour)
		_ = fbScope.history(
			s.db.WithContext(subCtx).Model(&model.FileBackupRun{}).Where("started_at >= ? AND status = ?", since24h, model.FileBackupRunStatusSuccess),
			s.db.WithContext(subCtx).Model(&model.FileBackupPolicy{}),
		).Count(&domain.BackupSuccess24h).Error
		_ = fbScope.history(
			s.db.WithContext(subCtx).Model(&model.FileBackupRun{}).Where("started_at >= ? AND status = ?", since24h, model.FileBackupRunStatusFailed),
			s.db.WithContext(subCtx).Model(&model.FileBackupPolicy{}),
		).Count(&domain.BackupFailed24h).Error

		var fbAlerts []model.FileBackupAlertState
		if err := fbScope.history(
			s.db.WithContext(subCtx).Model(&model.FileBackupAlertState{}).Where("status = ?", "firing").Order("first_fired_at ASC"),
			s.db.WithContext(subCtx).Model(&model.FileBackupPolicy{}),
		).Find(&fbAlerts).Error; err == nil {
			domain.BackupFiring = int64(len(fbAlerts))
			for i := range fbAlerts {
				al := &fbAlerts[i]
				sev := "warning"
				sevText := "警告"
				if strings.EqualFold(al.Severity, "critical") {
					sev = "critical"
					sevText = "紧急"
				}
				started := al.CreatedAt
				if al.FirstFiredAt != nil && !al.FirstFiredAt.IsZero() {
					started = *al.FirstFiredAt
				}
				durSec := int64(math.Max(0, now.Sub(started).Seconds()))
				backupIncidents = append(backupIncidents, OverviewIncidentItem{
					Key:             fmt.Sprintf("file_backup:%d", al.ID),
					Source:          "file_backup",
					SourceLabel:     "文件备份",
					Severity:        sev,
					SeverityText:    sevText,
					Title:           "备份监控告警 · " + overviewFirstNonEmpty(al.PolicyName, fmt.Sprintf("策略#%d", al.PolicyID)),
					Target:          al.IssueType,
					Summary:         overviewFirstNonEmpty(al.Message, "备份任务执行失败或超过周期未产出新备份"),
					StartedAt:       started.Local().Format("2006-01-02 15:04:05"),
					DurationSeconds: durSec,
					DurationText:    formatDurationHuman(durSec),
					IncidentID:      al.ID,
					JumpPath:        "/monitor/file-backups",
				})
			}
		}
		_ = scopedHostSet
	}

	return domain, logIncidents, backupIncidents
}

type overviewK8sClusterRow struct {
	ID        uint   `gorm:"column:id"`
	Name      string `gorm:"column:name"`
	Alias     string `gorm:"column:alias"`
	Version   string `gorm:"column:version"`
	Status    int    `gorm:"column:status"`
	NodeCount int    `gorm:"column:node_count"`
	PodCount  int    `gorm:"column:pod_count"`
}

type overviewK8sAlertRow struct {
	ID               uint       `gorm:"column:id"`
	RuleID           uint       `gorm:"column:rule_id"`
	ClusterID        uint       `gorm:"column:cluster_id"`
	ResourceType     string     `gorm:"column:resource_type"`
	Namespace        string     `gorm:"column:namespace"`
	Kind             string     `gorm:"column:kind"`
	ResourceName     string     `gorm:"column:resource_name"`
	Metric           string     `gorm:"column:metric"`
	LastValue        *float64   `gorm:"column:last_value"`
	ThresholdValue   *float64   `gorm:"column:threshold_value"`
	FirstTriggeredAt *time.Time `gorm:"column:first_triggered_at"`
	LastTriggeredAt  *time.Time `gorm:"column:last_triggered_at"`
	Message          string     `gorm:"column:message"`
	CreatedAt        time.Time  `gorm:"column:created_at"`
	RuleName         string     `gorm:"column:rule_name"`
	RuleSeverity     string     `gorm:"column:rule_severity"`
}

func (s *MonitorOverviewService) collectKubernetesTelemetry(
	ctx context.Context,
	now time.Time,
	actor OverviewActor,
	scopeType string,
) (OverviewKubernetesDomain, []OverviewIncidentItem) {
	domain := OverviewKubernetesDomain{
		Authorized: actor.CanKubernetes,
		Clusters:   make([]OverviewK8sClusterBrief, 0),
	}
	if !actor.CanKubernetes || scopeType != OverviewScopeAll || s.db == nil {
		return domain, nil
	}

	subCtx, cancel := context.WithTimeout(ctx, overviewSubQueryTimeout)
	defer cancel()

	var rows []overviewK8sClusterRow
	q := s.db.WithContext(subCtx).Table("k8s_clusters").
		Select("id, name, alias, version, status, node_count, pod_count").
		Where("is_deleted = 0")
	if !actor.IsPlatformAdmin {
		q = q.Where(
			"(EXISTS (SELECT 1 FROM k8s_user_role_bindings b WHERE b.cluster_id = k8s_clusters.id AND b.user_id = ?) OR EXISTS (SELECT 1 FROM k8s_user_kube_configs kc WHERE kc.cluster_id = k8s_clusters.id AND kc.user_id = ? AND kc.is_active = 1 AND kc.revoked_at IS NULL))",
			actor.UserID, actor.UserID,
		)
	}
	if err := q.Order("id ASC").Scan(&rows).Error; err != nil {
		return domain, nil
	}
	if len(rows) == 0 {
		return domain, nil
	}

	domain.Configured = true
	domain.TotalClusters = len(rows)
	clusterIDs := make([]uint, 0, len(rows))
	clusterNameByID := make(map[uint]string, len(rows))
	incidents := make([]OverviewIncidentItem, 0)

	for i := range rows {
		c := &rows[i]
		clusterIDs = append(clusterIDs, c.ID)
		displayName := overviewFirstNonEmpty(c.Alias, c.Name, fmt.Sprintf("集群#%d", c.ID))
		clusterNameByID[c.ID] = displayName
		domain.TotalNodes += max(0, c.NodeCount)
		domain.TotalPods += max(0, c.PodCount)

		switch c.Status {
		case 1:
			domain.HealthyClusters++
		case 2:
			domain.AbnormalClusters++
			incidents = append(incidents, OverviewIncidentItem{
				Key:             fmt.Sprintf("k8s_cluster:%d:unreachable", c.ID),
				Source:          "kubernetes",
				SourceLabel:     "容器集群",
				Severity:        "critical",
				SeverityText:    "紧急",
				Title:           "K8s 集群连接异常 · " + displayName,
				Target:          overviewFirstNonEmpty(c.Version, "API Server"),
				Summary:         fmt.Sprintf("Kubernetes 集群 %s 当前状态为连接失败，请核查 API Server 与访问凭据", displayName),
				CurrentText:     "连接失败",
				ThresholdText:   "API 可达",
				StartedAt:       now.Local().Format("2006-01-02 15:04:05"),
				DurationSeconds: 0,
				DurationText:    "当前异常",
				JumpPath:        "/kubernetes/clusters",
				JumpQuery:       map[string]string{"clusterId": strconv.FormatUint(uint64(c.ID), 10)},
			})
		}
	}

	alertCountByCluster := make(map[uint]int, len(rows))
	var alertRows []overviewK8sAlertRow
	alertQuery := s.db.WithContext(subCtx).
		Table("k8s_alert_states AS s").
		Select("s.id, s.rule_id, s.cluster_id, s.resource_type, s.namespace, s.kind, s.resource_name, s.metric, s.last_value, s.threshold_value, s.first_triggered_at, s.last_triggered_at, s.message, s.created_at, r.name AS rule_name, r.severity AS rule_severity").
		Joins("INNER JOIN k8s_alert_rules r ON r.id = s.rule_id AND r.enabled = 1").
		Where("s.status = ? AND s.cluster_id IN ?", "firing", clusterIDs).
		Order("s.first_triggered_at ASC, s.id DESC")
	if err := alertQuery.Scan(&alertRows).Error; err == nil {
		for i := range alertRows {
			ar := &alertRows[i]
			domain.FiringAlerts++
			alertCountByCluster[ar.ClusterID]++

			sev := "warning"
			sevText := "警告"
			if strings.EqualFold(ar.RuleSeverity, "critical") {
				sev = "critical"
				sevText = "紧急"
			}
			started := ar.CreatedAt
			if ar.FirstTriggeredAt != nil && !ar.FirstTriggeredAt.IsZero() {
				started = *ar.FirstTriggeredAt
			} else if ar.LastTriggeredAt != nil && !ar.LastTriggeredAt.IsZero() {
				started = *ar.LastTriggeredAt
			}
			if started.IsZero() {
				started = now
			}
			durSec := int64(math.Max(0, now.Sub(started).Seconds()))
			clusterName := clusterNameByID[ar.ClusterID]
			targetParts := []string{clusterName}
			if ns := strings.TrimSpace(ar.Namespace); ns != "" {
				targetParts = append(targetParts, ns)
			}
			if res := strings.TrimSpace(ar.ResourceName); res != "" {
				if k := strings.TrimSpace(ar.Kind); k != "" {
					targetParts = append(targetParts, k+"/"+res)
				} else {
					targetParts = append(targetParts, res)
				}
			}

			jumpPath := "/kubernetes/applications"
			jumpQuery := map[string]string{
				"clusterId": strconv.FormatUint(uint64(ar.ClusterID), 10),
			}
			if strings.EqualFold(ar.ResourceType, "kubernetes_node") {
				jumpPath = "/kubernetes/nodes"
			} else if strings.EqualFold(ar.ResourceType, "kubernetes_cluster") {
				jumpPath = "/kubernetes/clusters"
			} else if ns := strings.TrimSpace(ar.Namespace); ns != "" {
				jumpQuery["namespace"] = ns
			}

			incidents = append(incidents, OverviewIncidentItem{
				Key:             fmt.Sprintf("k8s_alert:%d", ar.ID),
				Source:          "kubernetes",
				SourceLabel:     "容器告警",
				Severity:        sev,
				SeverityText:    sevText,
				Title:           fmt.Sprintf("%s · %s", clusterName, overviewFirstNonEmpty(ar.RuleName, ar.Metric, "K8s 资源告警")),
				Target:          strings.Join(targetParts, " / "),
				Summary:         overviewFirstNonEmpty(ar.Message, ar.RuleName, "Kubernetes 资源指标超过阈值"),
				Metric:          ar.Metric,
				CurrentText:     formatK8sOverviewMetricValue(ar.Metric, ar.LastValue),
				ThresholdText:   formatK8sOverviewMetricValue(ar.Metric, ar.ThresholdValue),
				StartedAt:       started.Local().Format("2006-01-02 15:04:05"),
				DurationSeconds: durSec,
				DurationText:    formatDurationHuman(durSec),
				IncidentID:      ar.ID,
				JumpPath:        jumpPath,
				JumpQuery:       jumpQuery,
			})
		}
	}

	briefs := make([]OverviewK8sClusterBrief, 0, len(rows))
	for i := range rows {
		c := &rows[i]
		st := "healthy"
		stText := "运行正常"
		switch c.Status {
		case 2:
			st = "abnormal"
			stText = "连接异常"
		case 3:
			st = "disabled"
			stText = "已停用"
		}
		briefs = append(briefs, OverviewK8sClusterBrief{
			ID:         c.ID,
			Name:       clusterNameByID[c.ID],
			Version:    strings.TrimSpace(c.Version),
			Status:     st,
			StatusText: stText,
			NodeCount:  max(0, c.NodeCount),
			PodCount:   max(0, c.PodCount),
			AlertCount: alertCountByCluster[c.ID],
		})
	}
	sort.Slice(briefs, func(i, j int) bool {
		if (briefs[i].Status == "abnormal") != (briefs[j].Status == "abnormal") {
			return briefs[i].Status == "abnormal"
		}
		if briefs[i].AlertCount != briefs[j].AlertCount {
			return briefs[i].AlertCount > briefs[j].AlertCount
		}
		return briefs[i].PodCount > briefs[j].PodCount
	})
	if len(briefs) > 4 {
		briefs = briefs[:4]
	}
	domain.Clusters = briefs
	return domain, incidents
}

func formatK8sOverviewMetricValue(metric string, val *float64) string {
	if val == nil {
		return "-"
	}
	v := *val
	switch strings.ToLower(strings.TrimSpace(metric)) {
	case "cpu_usage", "memory_usage":
		return fmt.Sprintf("%.1f%%", v)
	case "restart_count", "unavailable_replicas":
		return fmt.Sprintf("%.0f", v)
	case "node_ready", "target_up":
		if v >= 1 {
			return "就绪"
		}
		return "异常"
	default:
		return fmt.Sprintf("%.2f", v)
	}
}

func resolveOverviewHostRole(h *assetbiz.Host, isSelfGateway bool, hostByID map[uint]*assetbiz.Host) (string, string) {
	if h == nil {
		return "", ""
	}
	if isSelfGateway {
		return "网关本机", ""
	}
	if strings.EqualFold(strings.TrimSpace(h.HostRole), assetbiz.HostRoleHypervisor) {
		hv := strings.ToUpper(strings.TrimSpace(h.HypervisorType))
		if hv != "" && hv != "OTHER" {
			return hv + " 宿主机", ""
		}
		return "宿主机", ""
	}
	parentName := ""
	if h.ParentHostID != 0 && hostByID != nil {
		if p, ok := hostByID[h.ParentHostID]; ok && p != nil {
			parentName = p.Name
		}
	}
	if strings.EqualFold(strings.TrimSpace(h.MachineType), assetbiz.HostMachineTypeVirtual) || h.ParentHostID != 0 {
		return "VM", parentName
	}
	return "", parentName
}

func buildOverviewHotspots(
	hosts []*assetbiz.Host,
	now time.Time,
	prom overviewPromTelemetry,
	alertCounts map[uint]int,
	gatewayByID map[uint]*assetbiz.AgentSiteGateway,
	groupByID map[uint]*assetbiz.AssetGroup,
	hostByID map[uint]*assetbiz.Host,
	effectiveGateway func(*assetbiz.Host) uint,
	selfGatewayForHost func(*assetbiz.Host) *assetbiz.AgentSiteGateway,
	actor OverviewActor,
) OverviewHotspots {
	result := OverviewHotspots{
		CPU:     make([]OverviewHotspotHost, 0),
		Memory:  make([]OverviewHotspotHost, 0),
		Disk:    make([]OverviewHotspotHost, 0),
		DiskIO:  make([]OverviewHotspotHost, 0),
		Network: make([]OverviewHotspotHost, 0),
		Offline: make([]OverviewOfflineHost, 0),
	}
	if len(hosts) == 0 {
		return result
	}

	makeBase := func(h *assetbiz.Host) OverviewHotspotHost {
		selfGw := selfGatewayForHost(h)
		health, _ := evaluateOverviewHostHealth(h, selfGw, now)
		gwID := effectiveGateway(h)
		zone := "中心直连"
		if gwID != 0 {
			if gw, ok := gatewayByID[gwID]; ok && gw.Name != "" {
				zone = gw.Name
			} else {
				zone = fmt.Sprintf("站点#%d", gwID)
			}
		}
		grpName := ""
		if h.GroupID != 0 {
			if grp, ok := groupByID[h.GroupID]; ok {
				grpName = grp.Name
			}
		}
		roleTag, parentName := resolveOverviewHostRole(h, selfGw != nil, hostByID)
		isWindows := strings.EqualFold(h.OSType, assetbiz.OSTypeWindows)
		sshAllowed := !isWindows && (h.SSHAccessEnabled == nil || *h.SSHAccessEnabled)
		rdpAllowed := isWindows && h.DesktopEnabled
		return OverviewHotspotHost{
			HostID:          h.ID,
			Name:            h.Name,
			IP:              preferHostIP(h),
			OSType:          strings.ToLower(overviewFirstNonEmpty(h.OSType, "linux")),
			RoleTag:         roleTag,
			ParentHostName:  parentName,
			HealthStatus:    health,
			ZoneLabel:       zone,
			GroupName:       grpName,
			SiteGatewayID:   gwID,
			ActiveAlerts:    alertCounts[h.ID],
			CanOpenTerminal: actor.CanHostManage && sshAllowed,
			CanOpenDesktop:  actor.CanHostManage && rdpAllowed,
		}
	}

	onlineHosts := make([]*assetbiz.Host, 0, len(hosts))
	offlineItems := make([]OverviewOfflineHost, 0)
	for _, h := range hosts {
		selfGw := selfGatewayForHost(h)
		health, _ := evaluateOverviewHostHealth(h, selfGw, now)
		if health != "offline" {
			onlineHosts = append(onlineHosts, h)
			continue
		}
		base := makeBase(h)
		var latestAt *time.Time
		pickLatest := func(t *time.Time) {
			if t != nil && !t.IsZero() && (latestAt == nil || t.After(*latestAt)) {
				latestAt = t
			}
		}
		pickLatest(h.AgentLastHeartbeatAt)
		pickLatest(h.AgentLastReportAt)
		pickLatest(h.LastCollectAt)
		pickLatest(h.LastSeen)
		if selfGw != nil {
			pickLatest(selfGw.LastSeenAt)
			pickLatest(selfGw.SelfReportAt)
		}
		durSec := int64(math.MaxInt32)
		offText := "尚未上报心跳"
		if latestAt != nil {
			durSec = int64(math.Max(0, now.Sub(*latestAt).Seconds()))
			offText = "失联 " + formatDurationHuman(durSec)
		}
		offlineItems = append(offlineItems, OverviewOfflineHost{
			HostID:             base.HostID,
			Name:               base.Name,
			IP:                 base.IP,
			OSType:             base.OSType,
			RoleTag:            base.RoleTag,
			ParentHostName:     base.ParentHostName,
			ZoneLabel:          base.ZoneLabel,
			GroupName:          base.GroupName,
			SiteGatewayID:      base.SiteGatewayID,
			OfflineDurationSec: durSec,
			OfflineText:        offText,
			LastError:          overviewFirstNonEmpty(h.AgentLastError, h.CollectError),
			ActiveAlerts:       base.ActiveAlerts,
			CanOpenTerminal:    base.CanOpenTerminal,
			CanOpenDesktop:     base.CanOpenDesktop,
		})
	}
	sort.Slice(offlineItems, func(i, j int) bool {
		if offlineItems[i].OfflineDurationSec != offlineItems[j].OfflineDurationSec {
			return offlineItems[i].OfflineDurationSec < offlineItems[j].OfflineDurationSec
		}
		return offlineItems[i].ActiveAlerts > offlineItems[j].ActiveAlerts
	})
	if len(offlineItems) > overviewOfflineHostLimit {
		offlineItems = offlineItems[:overviewOfflineHostLimit]
	}
	result.Offline = offlineItems
	// Fall back to all scoped hosts if none are currently online so the board never looks blank when snapshots exist.
	candidates := onlineHosts
	if len(candidates) == 0 {
		candidates = hosts
	}

	// 1. CPU Top-N
	for _, h := range candidates {
		val := h.CPUUsage
		if pv, ok := prom.cpuInstant[h.ID]; ok && pv >= 0 {
			val = pv
		}
		val = clampPercent(roundMetricValue(val))
		item := makeBase(h)
		item.Value = val
		item.DisplayValue = fmt.Sprintf("%.1f%%", val)
		item.Unit = "%"
		item.Percent = val
		item.Severity = usageSeverity(val, 75, 90)
		if l1, ok := prom.load1Instant[h.ID]; ok {
			item.SecondaryLabel = "Load1"
			item.SecondaryValue = fmt.Sprintf("%.2f", l1)
		} else if h.CPUCores > 0 {
			item.SecondaryLabel = "核心"
			item.SecondaryValue = fmt.Sprintf("%d 核", h.CPUCores)
		}
		item.Sparkline = downsampleSamples(prom.cpuSeries[h.ID], overviewSparklinePoints, val)
		result.CPU = append(result.CPU, item)
	}
	sortHotspotsDesc(result.CPU)
	if len(result.CPU) > overviewHotspotLimit {
		result.CPU = result.CPU[:overviewHotspotLimit]
	}

	// 2. Memory Top-N
	for _, h := range candidates {
		val := h.MemoryUsage
		if pv, ok := prom.memInstant[h.ID]; ok && pv >= 0 {
			val = pv
		}
		val = clampPercent(roundMetricValue(val))
		item := makeBase(h)
		item.Value = val
		item.DisplayValue = fmt.Sprintf("%.1f%%", val)
		item.Unit = "%"
		item.Percent = val
		item.Severity = usageSeverity(val, 80, 90)
		if h.MemoryTotal > 0 {
			item.SecondaryLabel = "已用"
			item.SecondaryValue = fmt.Sprintf("%s / %s", formatBytesShort(h.MemoryUsed), formatBytesShort(h.MemoryTotal))
		}
		item.Sparkline = downsampleSamples(prom.memSeries[h.ID], overviewSparklinePoints, val)
		result.Memory = append(result.Memory, item)
	}
	sortHotspotsDesc(result.Memory)
	if len(result.Memory) > overviewHotspotLimit {
		result.Memory = result.Memory[:overviewHotspotLimit]
	}

	// 3. Disk Capacity Top-N
	for _, h := range candidates {
		val := clampPercent(roundMetricValue(h.DiskUsage))
		item := makeBase(h)
		item.Value = val
		item.DisplayValue = fmt.Sprintf("%.1f%%", val)
		item.Unit = "%"
		item.Percent = val
		item.Severity = usageSeverity(val, 80, 90)
		if h.DiskTotal > 0 {
			freeBytes := uint64(0)
			if h.DiskTotal > h.DiskUsed {
				freeBytes = h.DiskTotal - h.DiskUsed
			}
			item.SecondaryLabel = "剩余"
			item.SecondaryValue = formatBytesShort(freeBytes)
		}
		item.Sparkline = []float64{val, val}
		result.Disk = append(result.Disk, item)
	}
	sortHotspotsDesc(result.Disk)
	if len(result.Disk) > overviewHotspotLimit {
		result.Disk = result.Disk[:overviewHotspotLimit]
	}

	// 4. Disk IO Pressure Top-N (Busy% + Await ms)
	for _, h := range candidates {
		busy, hasBusy := prom.diskBusyPct[h.ID]
		awaitMs, hasAwait := prom.diskAwaitMs[h.ID]
		series := prom.diskBusySeries[h.ID]
		if !hasBusy && len(series) > 0 {
			busy = series[len(series)-1].Value
			hasBusy = true
		}
		if !hasBusy && !hasAwait {
			continue
		}
		busy = clampPercent(roundMetricValue(busy))
		item := makeBase(h)
		item.Value = busy
		item.DisplayValue = fmt.Sprintf("%.1f%%", busy)
		item.Unit = "%"
		item.Percent = busy
		sev := usageSeverity(busy, 65, 85)
		if hasAwait {
			awaitMs = roundMetricValue(math.Max(0, awaitMs))
			item.SecondaryLabel = "Await"
			item.SecondaryValue = fmt.Sprintf("%.1f ms", awaitMs)
			if awaitMs >= 50 && sev != "critical" {
				sev = "critical"
			} else if awaitMs >= 20 && sev == "normal" {
				sev = "warning"
			}
		}
		item.Severity = sev
		item.Sparkline = downsampleSamples(series, overviewSparklinePoints, busy)
		result.DiskIO = append(result.DiskIO, item)
	}
	sortHotspotsDesc(result.DiskIO)
	if len(result.DiskIO) > overviewHotspotLimit {
		result.DiskIO = result.DiskIO[:overviewHotspotLimit]
	}

	// 5. Network Throughput Top-N (Rx + Tx bytes/s)
	maxNetRate := 0.0
	netItems := make([]OverviewHotspotHost, 0, len(candidates))
	for _, h := range candidates {
		rx, hasRx := prom.netRxBytesPerS[h.ID]
		tx, hasTx := prom.netTxBytesPerS[h.ID]
		series := prom.netTotalSeries[h.ID]
		total := math.Max(0, rx) + math.Max(0, tx)
		if !hasRx && !hasTx && len(series) > 0 {
			total = math.Max(0, series[len(series)-1].Value)
			hasRx = true
		}
		if !hasRx && !hasTx {
			continue
		}
		if total > maxNetRate {
			maxNetRate = total
		}
		item := makeBase(h)
		item.Value = roundMetricValue(total)
		item.DisplayValue = formatBytesRate(total)
		item.Unit = "B/s"
		item.SecondaryLabel = "收/发"
		item.SecondaryValue = fmt.Sprintf("↓%s ↑%s", formatBytesRate(math.Max(0, rx)), formatBytesRate(math.Max(0, tx)))
		item.Severity = "normal"
		if total >= 80*1024*1024 {
			item.Severity = "critical"
		} else if total >= 25*1024*1024 {
			item.Severity = "warning"
		}
		item.Sparkline = downsampleSamples(series, overviewSparklinePoints, total)
		netItems = append(netItems, item)
	}
	sortHotspotsDesc(netItems)
	if len(netItems) > overviewHotspotLimit {
		netItems = netItems[:overviewHotspotLimit]
	}
	for i := range netItems {
		if maxNetRate > 0 {
			netItems[i].Percent = clampPercent(roundMetricValue(netItems[i].Value / maxNetRate * 100))
		}
	}
	result.Network = netItems

	return result
}

func (s *MonitorOverviewService) enrichDiskHotspotMounts(ctx context.Context, diskHotspots []OverviewHotspotHost) {
	if s.db == nil || len(diskHotspots) == 0 {
		return
	}
	hostIDs := make([]uint, 0, len(diskHotspots))
	for i := range diskHotspots {
		hostIDs = append(hostIDs, diskHotspots[i].HostID)
	}
	subCtx, cancel := context.WithTimeout(ctx, 2*time.Second)
	defer cancel()

	var rows []struct {
		HostID    uint   `gorm:"column:host_id"`
		DisksJSON string `gorm:"column:disks_json"`
	}
	if err := s.db.WithContext(subCtx).
		Table("asset_host_inventory").
		Select("host_id, disks_json").
		Where("host_id IN ?", hostIDs).
		Scan(&rows).Error; err != nil {
		return
	}
	byHost := make(map[uint]string, len(rows))
	for _, r := range rows {
		if strings.TrimSpace(r.DisksJSON) != "" {
			byHost[r.HostID] = r.DisksJSON
		}
	}
	for i := range diskHotspots {
		raw, ok := byHost[diskHotspots[i].HostID]
		if !ok {
			continue
		}
		if mp, usage, ro, freeBytes, hasFree := extractCriticalDiskMount(raw); mp != "" {
			diskHotspots[i].TopMountPoint = mp
			diskHotspots[i].TopMountUsage = usage
			diskHotspots[i].ReadOnlyMount = ro
			if ro && diskHotspots[i].Severity == "normal" {
				diskHotspots[i].Severity = "critical"
			}
			if hasFree {
				diskHotspots[i].SecondaryLabel = "剩余"
				diskHotspots[i].SecondaryValue = formatBytesShort(freeBytes)
			}
		}
	}
}

func extractCriticalDiskMount(disksJSON string) (mountPoint string, usage float64, readOnly bool, freeBytes uint64, hasFree bool) {
	raw := strings.TrimSpace(disksJSON)
	if raw == "" {
		return "", 0, false, 0, false
	}
	var disks []collector.DiskInfo
	if err := json.Unmarshal([]byte(raw), &disks); err != nil || len(disks) == 0 {
		return "", 0, false, 0, false
	}
	var best *collector.DiskInfo
	for i := range disks {
		d := &disks[i]
		mp := strings.TrimSpace(overviewFirstNonEmpty(d.MountPoint, d.SummaryMountPoint, d.Device))
		if mp == "" {
			continue
		}
		lowerMP := strings.ToLower(mp)
		if strings.HasPrefix(lowerMP, "/proc") ||
			strings.HasPrefix(lowerMP, "/sys") ||
			strings.HasPrefix(lowerMP, "/dev") ||
			strings.HasPrefix(lowerMP, "/run") ||
			strings.HasPrefix(lowerMP, "/snap/") ||
			strings.HasPrefix(lowerMP, "/var/lib/docker/") ||
			strings.HasPrefix(lowerMP, "/var/lib/kubelet/pods/") {
			continue
		}
		fs := strings.ToLower(strings.TrimSpace(d.Fstype))
		switch fs {
		case "tmpfs", "devtmpfs", "overlay", "squashfs", "iso9660", "proc", "sysfs", "cgroup", "cgroup2":
			continue
		}
		if d.Total == 0 && d.Usage <= 0 && !d.ReadOnly {
			continue
		}
		if best == nil {
			best = d
			continue
		}
		if d.ReadOnly != best.ReadOnly {
			if d.ReadOnly {
				best = d
			}
			continue
		}
		if d.Usage > best.Usage {
			best = d
		}
	}
	if best == nil {
		return "", 0, false, 0, false
	}
	mp := strings.TrimSpace(overviewFirstNonEmpty(best.MountPoint, best.SummaryMountPoint, best.Device))
	return mp, clampPercent(roundMetricValue(best.Usage)), best.ReadOnly, best.Free, best.Total > 0
}

func buildOverviewClusterTrend(rangeSpec overviewRangeSpec, hosts []*assetbiz.Host, prom overviewPromTelemetry) OverviewClusterTrend {
	trend := OverviewClusterTrend{
		Range:       rangeSpec.Key,
		StepSeconds: int64(rangeSpec.Step / time.Second),
		Source:      "prometheus",
		Points:      make([]OverviewClusterTrendItem, 0),
	}
	if len(hosts) == 0 {
		return trend
	}

	tsSet := make(map[int64]struct{})
	cpuByTs := make(map[int64][]float64)
	memByTs := make(map[int64][]float64)

	for _, h := range hosts {
		for _, s := range prom.cpuSeries[h.ID] {
			tsSet[s.Timestamp] = struct{}{}
			cpuByTs[s.Timestamp] = append(cpuByTs[s.Timestamp], s.Value)
		}
		for _, s := range prom.memSeries[h.ID] {
			tsSet[s.Timestamp] = struct{}{}
			memByTs[s.Timestamp] = append(memByTs[s.Timestamp], s.Value)
		}
	}

	if len(tsSet) == 0 {
		trend.Source = "snapshot"
		return trend
	}

	timestamps := make([]int64, 0, len(tsSet))
	for ts := range tsSet {
		timestamps = append(timestamps, ts)
	}
	slices.Sort(timestamps)

	timeFmt := "15:04"
	if rangeSpec.Duration >= 24*time.Hour {
		timeFmt = "01-02 15:04"
	}

	for _, ts := range timestamps {
		pt := OverviewClusterTrendItem{
			Timestamp: ts,
			Time:      time.Unix(ts, 0).Local().Format(timeFmt),
		}
		if vals := cpuByTs[ts]; len(vals) > 0 {
			avg, mx := avgAndMax(vals)
			pt.CPUAvg = &avg
			pt.CPUMax = &mx
		}
		if vals := memByTs[ts]; len(vals) > 0 {
			avg, mx := avgAndMax(vals)
			pt.MemoryAvg = &avg
			pt.MemoryMax = &mx
		}
		trend.Points = append(trend.Points, pt)
	}
	return trend
}

func computePostureScore(
	criticalAlerts int,
	warningAlerts int,
	offlineGateways int,
	monitoredHosts int,
	offlineHosts int,
	availabilityRate *float64,
	expiringCerts int,
) (int, string, string, []string) {
	score := 100
	deductions := make([]string, 0, 5)

	if offlineGateways > 0 {
		d := min(30, offlineGateways*18)
		score -= d
		deductions = append(deductions, fmt.Sprintf("%d 个站点网关离线 (-%d)", offlineGateways, d))
	}
	// Avoid double-subtracting offlineGateways from criticalAlerts count.
	nonGatewayCrit := max(0, criticalAlerts-offlineGateways)
	if nonGatewayCrit > 0 {
		d := min(35, nonGatewayCrit*12)
		score -= d
		deductions = append(deductions, fmt.Sprintf("%d 条紧急告警未恢复 (-%d)", nonGatewayCrit, d))
	}
	if warningAlerts > 0 {
		d := min(18, warningAlerts*4)
		score -= d
		deductions = append(deductions, fmt.Sprintf("%d 条警告事件待处理 (-%d)", warningAlerts, d))
	}
	if monitoredHosts > 0 && offlineHosts > 0 {
		ratio := float64(offlineHosts) / float64(monitoredHosts)
		d := min(22, max(2, int(math.Round(ratio*25))))
		score -= d
		deductions = append(deductions, fmt.Sprintf("%d/%d 台监控主机离线 (-%d)", offlineHosts, monitoredHosts, d))
	}
	if availabilityRate != nil && *availabilityRate < 99.0 {
		d := min(15, max(3, int(math.Round((100-*availabilityRate)*0.4))))
		score -= d
		deductions = append(deductions, fmt.Sprintf("业务拨测可用率 %.1f%% (-%d)", *availabilityRate, d))
	}
	if expiringCerts > 0 {
		d := min(8, expiringCerts*2)
		score -= d
		deductions = append(deductions, fmt.Sprintf("%d 张 SSL 证书临期或过期 (-%d)", expiringCerts, d))
	}

	if score < 15 {
		score = 15
	}

	posture := "healthy"
	postureText := "全网运行平稳"
	switch {
	case criticalAlerts > 0 || offlineGateways > 0 || score < 70:
		posture = "critical"
		postureText = "存在紧急故障需处置"
	case warningAlerts > 0 || offlineHosts > 0 || expiringCerts > 0 || score < 90:
		posture = "warning"
		postureText = "存在风险与告警待关注"
	}
	if len(deductions) == 0 {
		deductions = append(deductions, "各项核心监控指标与采集链路均正常")
	}
	return score, posture, postureText, deductions
}

func buildOverviewGroupOptions(
	groups []assetbiz.AssetGroup,
	groupByID map[uint]*assetbiz.AssetGroup,
	children map[uint][]uint,
	directCounts map[uint]int,
	restricted bool,
) []OverviewGroupOption {
	memo := make(map[uint]int, len(groups))
	visiting := make(map[uint]bool, len(groups))
	var countTotal func(uint) int
	countTotal = func(id uint) int {
		if v, ok := memo[id]; ok {
			return v
		}
		if visiting[id] {
			return directCounts[id]
		}
		visiting[id] = true
		total := directCounts[id]
		for _, childID := range children[id] {
			total += countTotal(childID)
		}
		visiting[id] = false
		memo[id] = total
		return total
	}

	out := make([]OverviewGroupOption, 0, len(groups))
	visited := make(map[uint]bool, len(groups))
	var walk func(parentID uint, depth int)
	walk = func(parentID uint, depth int) {
		for _, id := range children[parentID] {
			if visited[id] {
				continue
			}
			visited[id] = true
			grp := groupByID[id]
			if grp == nil {
				continue
			}
			cnt := countTotal(id)
			if !restricted || cnt > 0 {
				out = append(out, OverviewGroupOption{
					ID:        grp.ID,
					ParentID:  grp.ParentID,
					Name:      grp.Name,
					PathName:  buildGroupPathName(grp.ID, groupByID),
					Category:  grp.Category,
					Depth:     depth,
					HostCount: cnt,
				})
			}
			walk(id, depth+1)
		}
	}
	walk(0, 0)
	// Include any orphan-parent groups safely.
	for i := range groups {
		g := &groups[i]
		if visited[g.ID] {
			continue
		}
		cnt := countTotal(g.ID)
		if !restricted || cnt > 0 {
			out = append(out, OverviewGroupOption{
				ID:        g.ID,
				ParentID:  g.ParentID,
				Name:      g.Name,
				PathName:  buildGroupPathName(g.ID, groupByID),
				Category:  g.Category,
				Depth:     0,
				HostCount: cnt,
			})
		}
	}
	return out
}

func collectDescendantGroupIDs(rootID uint, children map[uint][]uint) map[uint]bool {
	set := map[uint]bool{rootID: true}
	queue := []uint{rootID}
	for len(queue) > 0 {
		curr := queue[0]
		queue = queue[1:]
		for _, cid := range children[curr] {
			if !set[cid] {
				set[cid] = true
				queue = append(queue, cid)
			}
		}
	}
	return set
}

func buildGroupPathName(id uint, groupByID map[uint]*assetbiz.AssetGroup) string {
	names := make([]string, 0, 4)
	seen := make(map[uint]bool, 4)
	curr := id
	for curr != 0 && !seen[curr] {
		seen[curr] = true
		g := groupByID[curr]
		if g == nil {
			break
		}
		names = append(names, g.Name)
		curr = g.ParentID
	}
	slices.Reverse(names)
	return strings.Join(names, " / ")
}

func sortOverviewIncidents(items []OverviewIncidentItem) {
	sourceRank := func(src string) int {
		switch src {
		case "site_gateway":
			return 0
		case "host_alert":
			return 1
		case "kubernetes":
			return 2
		case "availability":
			return 3
		case "network_device":
			return 4
		case "application_log":
			return 5
		default:
			return 6
		}
	}
	sort.SliceStable(items, func(i, j int) bool {
		a, b := &items[i], &items[j]
		if a.Severity != b.Severity {
			return a.Severity == "critical"
		}
		if a.Acknowledged != b.Acknowledged {
			return !a.Acknowledged
		}
		if (a.Source == "site_gateway") != (b.Source == "site_gateway") {
			return a.Source == "site_gateway"
		}
		if a.DurationSeconds != b.DurationSeconds {
			return a.DurationSeconds > b.DurationSeconds
		}
		return sourceRank(a.Source) < sourceRank(b.Source)
	})
}

func sortHotspotsDesc(items []OverviewHotspotHost) {
	sort.Slice(items, func(i, j int) bool {
		if items[i].Value != items[j].Value {
			return items[i].Value > items[j].Value
		}
		return items[i].ActiveAlerts > items[j].ActiveAlerts
	})
}

func downsampleSamples(samples []prometheusSample, target int, fallback float64) []float64 {
	if len(samples) == 0 {
		v := roundMetricValue(math.Max(0, fallback))
		return []float64{v, v}
	}
	if len(samples) <= target || target <= 2 {
		out := make([]float64, 0, len(samples))
		for _, s := range samples {
			out = append(out, roundMetricValue(math.Max(0, s.Value)))
		}
		if len(out) == 1 {
			out = append(out, out[0])
		}
		return out
	}
	out := make([]float64, 0, target)
	step := float64(len(samples)-1) / float64(target-1)
	for i := 0; i < target; i++ {
		idx := int(math.Round(float64(i) * step))
		if idx >= len(samples) {
			idx = len(samples) - 1
		}
		out = append(out, roundMetricValue(math.Max(0, samples[idx].Value)))
	}
	return out
}

func avgAndMax(values []float64) (float64, float64) {
	var sum float64
	mx := -math.MaxFloat64
	for _, v := range values {
		sum += v
		if v > mx {
			mx = v
		}
	}
	return roundMetricValue(sum / float64(len(values))), roundMetricValue(mx)
}

func clampPercent(v float64) float64 {
	if math.IsNaN(v) || math.IsInf(v, 0) || v < 0 {
		return 0
	}
	if v > 100 {
		return 100
	}
	return v
}

func usageSeverity(val, warnAt, critAt float64) string {
	switch {
	case val >= critAt:
		return "critical"
	case val >= warnAt:
		return "warning"
	default:
		return "normal"
	}
}

func evaluateOverviewHostHealth(host *assetbiz.Host, selfGateway *assetbiz.AgentSiteGateway, now time.Time) (string, string) {
	if host == nil {
		return "unknown", "未知"
	}
	if selfGateway != nil && strings.TrimSpace(host.AgentID) == "" {
		if !selfGateway.Online(now) {
			return "offline", "离线"
		}
		if selfGateway.SelfReportAt == nil && host.LastCollectAt == nil {
			return "offline", "离线"
		}
		maxUsage := math.Max(host.CPUUsage, math.Max(host.MemoryUsage, host.DiskUsage))
		switch {
		case maxUsage >= 90:
			return "critical", "严重"
		case maxUsage >= 75:
			return "warning", "告警"
		default:
			return "healthy", "健康"
		}
	}
	return evaluateHostHealth(host)
}

func preferHostIP(h *assetbiz.Host) string {
	if h == nil {
		return ""
	}
	return overviewFirstNonEmpty(h.PrimaryPrivateIP, h.IP, h.PrimaryPublicIP)
}

func overviewFirstNonEmpty(values ...string) string {
	for _, v := range values {
		if t := strings.TrimSpace(v); t != "" {
			return t
		}
	}
	return ""
}

func makeUintSet(ids []uint) map[uint]bool {
	set := make(map[uint]bool, len(ids))
	for _, id := range ids {
		set[id] = true
	}
	return set
}

func formatRelativeAge(seconds int64) string {
	switch {
	case seconds < 60:
		return fmt.Sprintf("%ds", seconds)
	case seconds < 3600:
		return fmt.Sprintf("%dm%ds", seconds/60, seconds%60)
	case seconds < 86400:
		return fmt.Sprintf("%dh%dm", seconds/3600, (seconds%3600)/60)
	default:
		return fmt.Sprintf("%dd%dh", seconds/86400, (seconds%86400)/3600)
	}
}

func formatDurationHuman(seconds int64) string {
	if seconds <= 0 {
		return "刚刚"
	}
	switch {
	case seconds < 60:
		return fmt.Sprintf("%d秒", seconds)
	case seconds < 3600:
		return fmt.Sprintf("%d分%d秒", seconds/60, seconds%60)
	case seconds < 86400:
		return fmt.Sprintf("%d小时%d分", seconds/3600, (seconds%3600)/60)
	default:
		return fmt.Sprintf("%d天%d小时", seconds/86400, (seconds%86400)/3600)
	}
}

func formatBytesShort(b uint64) string {
	if b == 0 {
		return "0 B"
	}
	units := []string{"B", "KB", "MB", "GB", "TB", "PB"}
	val := float64(b)
	idx := 0
	for val >= 1024 && idx < len(units)-1 {
		val /= 1024
		idx++
	}
	if val >= 10 || idx == 0 {
		return fmt.Sprintf("%.0f %s", val, units[idx])
	}
	return fmt.Sprintf("%.1f %s", val, units[idx])
}

func formatBytesRate(bytesPerSec float64) string {
	if bytesPerSec <= 0 {
		return "0 B/s"
	}
	units := []string{"B/s", "KB/s", "MB/s", "GB/s"}
	val := bytesPerSec
	idx := 0
	for val >= 1024 && idx < len(units)-1 {
		val /= 1024
		idx++
	}
	if val >= 10 || idx == 0 {
		return fmt.Sprintf("%.0f %s", val, units[idx])
	}
	return fmt.Sprintf("%.1f %s", val, units[idx])
}

func formatBitsPerSec(bps float64) string {
	if bps <= 0 {
		return "0 bps"
	}
	units := []string{"bps", "Kbps", "Mbps", "Gbps"}
	val := bps
	idx := 0
	for val >= 1000 && idx < len(units)-1 {
		val /= 1000
		idx++
	}
	if val >= 10 || idx == 0 {
		return fmt.Sprintf("%.0f %s", val, units[idx])
	}
	return fmt.Sprintf("%.1f %s", val, units[idx])
}

func overviewHostMetricLabel(metric string) string {
	labels := map[string]string{
		"cpu_usage":                "CPU 使用率",
		"memory_usage":             "内存使用率",
		"memory_available_percent": "内存可用率",
		"disk_usage":               "磁盘使用率",
		"disk_io_await":            "磁盘 IO Await",
		"disk_io_pressure":         "磁盘 IO 压力",
		"inode_usage":              "Inode 使用率",
		"filesystem_readonly":      "只读文件系统",
		"cpu_iowait":               "CPU IOWait",
		"load_per_core":            "单核平均负载",
		"network_errors_rate":      "网卡错包速率",
		"network_drops_rate":       "网卡丢包速率",
		"agent_offline":            "Agent 离线",
		"agent_report_stale":       "Agent 上报超时",
		"prometheus_target_down":   "Prometheus 抓取异常",
		"agent_metrics_stale":      "监控指标过期",
		"process_missing":          "关键进程存活",
		"process_cpu_usage":        "关键进程 CPU",
		"process_memory_usage":     "关键进程内存",
		"process_restarted":        "关键进程重启",
		"port_listen":              "关键端口监听",
		"http_health":              "本机 HTTP 探活",
		"smart_health":             "磁盘 SMART 健康",
		"disk_temperature":         "磁盘温度",
		"jvm_heap_usage":           "JVM 堆内存使用率",
		"jvm_thread_count":         "JVM 线程数",
		"jvm_gc_time_rate":         "JVM GC 耗时占比",
	}
	if text, ok := labels[metric]; ok {
		return text
	}
	return metric
}

func formatOverviewMetricValue(metric string, val *float64) string {
	if val == nil {
		return "-"
	}
	v := *val
	switch metric {
	case "agent_offline", "agent_report_stale", "agent_metrics_stale":
		return fmt.Sprintf("%.0fs", v)
	case "disk_io_await":
		return fmt.Sprintf("%.1fms", v)
	case "load_per_core", "prometheus_target_down":
		return fmt.Sprintf("%.2f", v)
	case "process_missing", "jvm_thread_count", "filesystem_readonly":
		return fmt.Sprintf("%.0f", v)
	case "port_listen", "http_health", "smart_health":
		if v >= 1 {
			return "正常"
		}
		return "异常"
	case "disk_temperature":
		return fmt.Sprintf("%.0f℃", v)
	default:
		return fmt.Sprintf("%.1f%%", v)
	}
}
