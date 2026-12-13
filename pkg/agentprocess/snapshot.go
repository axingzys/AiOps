package agentprocess

import (
	"math"
	"strings"
	"time"
)

const SnapshotPath = "/api/v1/processes/snapshot"
const SnapshotVersion = 2

type Process struct {
	PID           int      `json:"pid"`
	StartTime     int64    `json:"startTime,omitempty"`
	Name          string   `json:"name"`
	DisplayName   string   `json:"displayName,omitempty"`
	Command       string   `json:"command,omitempty"`
	CPUPercent    *float64 `json:"cpuPercent"`
	MemoryPercent *float64 `json:"memoryPercent"`
}

// A PID alone is not a measurement. Version 2 publishes only complete values
// belonging to one process identity; exits are excluded from the inventory.
func (p Process) Measured() bool {
	if p.PID <= 0 || strings.TrimSpace(p.Name) == "" || p.CPUPercent == nil || p.MemoryPercent == nil {
		return false
	}
	for _, value := range []float64{*p.CPUPercent, *p.MemoryPercent} {
		if math.IsNaN(value) || math.IsInf(value, 0) || value < 0 {
			return false
		}
	}
	return true
}

type Failure struct {
	PID    int    `json:"pid"`
	Name   string `json:"name,omitempty"`
	Reason string `json:"reason"`
}

// Snapshot is an on-demand process inventory, independent of periodic Top-N.
// Failed reads are kept outside Items and never replaced by zero values.
type Snapshot struct {
	Version         int       `json:"version"`
	LogicalCPUCount int       `json:"logicalCpuCount,omitempty"`
	CPUCountSource  string    `json:"cpuCountSource,omitempty"`
	StartedAt       time.Time `json:"startedAt,omitempty"`
	CollectedAt     time.Time `json:"collectedAt"`
	Total           int       `json:"total"`
	Complete        bool      `json:"complete"`
	Items           []Process `json:"items"`
	Error           string    `json:"error,omitempty"`
	Failures        []Failure `json:"failures,omitempty"`
	ExitedCount     int       `json:"exitedCount,omitempty"`
}

func (s Snapshot) Valid(now time.Time) bool {
	if s.LogicalCPUCount < 0 {
		return false
	}
	if (s.Version != 1 && s.Version != SnapshotVersion) || s.CollectedAt.IsZero() || s.CollectedAt.After(now.Add(5*time.Second)) || now.Sub(s.CollectedAt) > 2*time.Minute || s.Total < len(s.Items) {
		return false
	}
	if s.Complete && s.Total != len(s.Items) {
		return false
	}
	if s.Complete && (s.Error != "" || len(s.Failures) > 0 || len(s.Items) == 0) {
		return false
	}
	if s.Version == SnapshotVersion && (s.StartedAt.IsZero() || s.StartedAt.After(s.CollectedAt) || s.Total != len(s.Items)+len(s.Failures) || s.ExitedCount < 0) {
		return false
	}
	seen := make(map[int]bool, len(s.Items))
	for _, item := range s.Items {
		if item.PID <= 0 || seen[item.PID] {
			return false
		}
		seen[item.PID] = true
		if (s.Version == SnapshotVersion || s.Complete) && !item.Measured() {
			return false
		}
		if s.Version == SnapshotVersion && item.StartTime <= 0 {
			return false
		}
		for _, value := range []*float64{item.CPUPercent, item.MemoryPercent} {
			if value != nil && (math.IsNaN(*value) || math.IsInf(*value, 0) || *value < 0) {
				return false
			}
		}
	}
	for _, failure := range s.Failures {
		if failure.PID <= 0 || seen[failure.PID] || strings.TrimSpace(failure.Reason) == "" {
			return false
		}
		seen[failure.PID] = true
	}
	return true
}
