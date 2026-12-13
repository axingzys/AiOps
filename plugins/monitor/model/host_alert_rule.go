package model

import "time"

// HostAlertRule 主机阈值告警规则。
type HostAlertRule struct {
	ID                     uint                         `gorm:"primarykey" json:"id"`
	Name                   string                       `gorm:"type:varchar(100);not null" json:"name"`
	HostID                 *uint                        `gorm:"index" json:"hostId"`
	HostIDsJSON            string                       `gorm:"column:host_ids_json;type:json;comment:指定主机ID列表" json:"-"`
	HostIDs                []uint                       `gorm:"-" json:"hostIds"`
	Metric                 string                       `gorm:"type:varchar(50);not null;index" json:"metric"`
	Threshold              float64                      `gorm:"type:double;not null" json:"threshold"`
	AlertInterval          int                          `gorm:"type:int;default:600" json:"alertInterval"`
	WindowSeconds          int                          `gorm:"type:int;default:300" json:"windowSeconds"`
	Aggregation            string                       `gorm:"type:varchar(16);default:'avg'" json:"aggregation"`
	TriggerCount           int                          `gorm:"type:int;default:1" json:"triggerCount"`
	TriggerTotal           int                          `gorm:"type:int;default:1" json:"triggerTotal"`
	RecoverThreshold       *float64                     `gorm:"type:double" json:"recoverThreshold"`
	RecoverCount           int                          `gorm:"type:int;default:1" json:"recoverCount"`
	RepeatInterval         int                          `gorm:"type:int;default:600" json:"repeatInterval"`
	Datasource             string                       `gorm:"type:varchar(32);default:'db_snapshot'" json:"datasource"`
	DimensionKey           string                       `gorm:"type:varchar(64)" json:"dimensionKey"`
	DimensionValue         string                       `gorm:"type:varchar(255)" json:"dimensionValue"`
	NoDataPolicy           string                       `gorm:"type:varchar(32);default:'ignore'" json:"noDataPolicy"`
	Severity               string                       `gorm:"type:varchar(20);default:'warning'" json:"severity"`
	Enabled                bool                         `gorm:"type:tinyint(1);default:1" json:"enabled"`
	EnabledAt              *time.Time                   `gorm:"type:datetime(3)" json:"enabledAt"`
	Revision               uint                         `gorm:"not null;default:0" json:"revision"`
	Description            string                       `gorm:"type:varchar(255)" json:"description"`
	ChannelIDsJSON         string                       `gorm:"column:channel_ids_json;type:json;comment:告警通道ID列表" json:"-"`
	ChannelIDs             []uint                       `gorm:"-" json:"channelIds"`
	WatchConfigJSON        string                       `gorm:"column:watch_config_json;type:json;comment:进程或端口监控配置" json:"-"`
	WatchConfig            *HostAlertWatchConfig        `gorm:"-" json:"watchConfig,omitempty"`
	MaintenanceWindowsJSON string                       `gorm:"column:maintenance_windows_json;type:json;comment:维护窗口配置" json:"-"`
	MaintenanceWindows     []HostAlertMaintenanceWindow `gorm:"-" json:"maintenanceWindows"`
	SuppressForMinutes     int                          `gorm:"type:int;default:0;comment:触发后抑制重复通知分钟数" json:"suppressForMinutes"`
	GroupKey               string                       `gorm:"type:varchar(128);comment:告警分组键模板" json:"groupKey"`
	NotificationTemplate   string                       `gorm:"type:text;comment:通知消息模板" json:"notificationTemplate"`
	CreatedAt              time.Time                    `json:"createdAt"`
	UpdatedAt              time.Time                    `json:"updatedAt"`
}

func (HostAlertRule) TableName() string {
	return "host_alert_rules"
}

// HostAlertWatchConfig 描述关键进程或端口的低基数监控配置。
type HostAlertWatchConfig struct {
	WatchID               string  `json:"watchId"`
	Type                  string  `json:"type"`
	NameRegex             string  `json:"nameRegex,omitempty"`
	CmdlineRegex          string  `json:"cmdlineRegex,omitempty"`
	MinCount              int     `json:"minCount,omitempty"`
	Protocol              string  `json:"protocol,omitempty"`
	Scheme                string  `json:"scheme,omitempty"`
	Address               string  `json:"address,omitempty"`
	Port                  int     `json:"port,omitempty"`
	Path                  string  `json:"path,omitempty"`
	Method                string  `json:"method,omitempty"`
	Expected              string  `json:"expected,omitempty"`
	ExpectedStatus        int     `json:"expectedStatus,omitempty"`
	TimeoutSeconds        int     `json:"timeoutSeconds,omitempty"`
	BodyRegex             string  `json:"bodyRegex,omitempty"`
	DiskType              string  `json:"diskType,omitempty"`
	AwaitThresholdSeconds float64 `json:"awaitThresholdSeconds,omitempty"`
}

// HostAlertMaintenanceWindow 描述每周重复的维护窗口。
type HostAlertMaintenanceWindow struct {
	Name     string `json:"name,omitempty"`
	Enabled  bool   `json:"enabled"`
	Weekdays []int  `json:"weekdays,omitempty"`
	Start    string `json:"start"`
	End      string `json:"end"`
}
