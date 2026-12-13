package model

import "time"

// A schedule is evaluated in its IANA timezone, including overnight windows.
type AvailabilitySchedule struct {
	Enabled         bool   `json:"enabled"`
	Timezone        string `json:"timezone"`
	Weekdays        []int  `json:"weekdays"`
	Start           string `json:"start"`
	DurationMinutes int    `json:"durationMinutes"`
}
type AvailabilityProbeNode struct {
	ID        uint      `gorm:"primaryKey" json:"id"`
	OwnerID   uint      `gorm:"index" json:"-"`
	HostID    uint      `gorm:"uniqueIndex;not null" json:"hostId"`
	Name      string    `gorm:"size:100" json:"name"`
	Location  string    `gorm:"size:100" json:"location"`
	Enabled   bool      `json:"enabled"`
	CreatedAt time.Time `json:"createdAt"`
	UpdatedAt time.Time `json:"updatedAt"`
}

func (AvailabilityProbeNode) TableName() string { return "availability_probe_nodes" }

type AvailabilityStatusEntry struct {
	MonitorID uint   `json:"monitorId"`
	Name      string `json:"name"`
	Group     string `json:"group,omitempty"`
}
type AvailabilityAnnouncement struct {
	ID         string     `json:"id"`
	Title      string     `json:"title"`
	Content    string     `json:"content"`
	Status     string     `json:"status"`
	CreatedAt  time.Time  `json:"createdAt"`
	ResolvedAt *time.Time `json:"resolvedAt,omitempty"`
}
type AvailabilityStatusPage struct {
	ID            uint                       `gorm:"primaryKey" json:"id"`
	OwnerID       uint                       `json:"-"`
	Slug          string                     `gorm:"size:80;uniqueIndex" json:"slug"`
	Title         string                     `gorm:"size:100" json:"title"`
	Published     bool                       `json:"published"`
	Entries       []AvailabilityStatusEntry  `gorm:"serializer:json;type:json" json:"entries"`
	Domains       []string                   `gorm:"serializer:json;type:json" json:"domains"`
	LogoURL       string                     `gorm:"size:2048" json:"logoUrl"`
	Description   string                     `gorm:"size:1000" json:"description"`
	Announcements []AvailabilityAnnouncement `gorm:"serializer:json;type:json" json:"announcements"`
	CreatedAt     time.Time                  `json:"createdAt"`
	UpdatedAt     time.Time                  `json:"updatedAt"`
}

func (AvailabilityStatusPage) TableName() string { return "availability_status_pages" }

type AvailabilityRetention struct {
	ID                    uint       `gorm:"primaryKey" json:"-"`
	RawDays               int        `json:"rawDays"`
	RollupDays            int        `json:"rollupDays"`
	MetricsTokenHash      *string    `gorm:"size:64" json:"-"`
	MetricsTokenExpiresAt *time.Time `json:"metricsTokenExpiresAt,omitempty"`
	UpdatedAt             time.Time  `json:"updatedAt"`
}

func (AvailabilityRetention) TableName() string { return "availability_retention" }
