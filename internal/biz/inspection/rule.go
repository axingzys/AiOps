package inspection

import (
	"encoding/json"
	"fmt"
	"sort"
	"strconv"
	"time"
)

// Resource identifies a host, middleware instance, topic or consumer group.
type Resource struct {
	Type string `json:"type"`
	ID   string `json:"id"`
	Name string `json:"name,omitempty"`
}

type RuleSnapshot struct {
	ID         uint            `json:"id"`
	Source     string          `json:"source,omitempty"`
	Name       string          `json:"name"`
	Metric     string          `json:"metric"`
	Target     string          `json:"target"`
	Threshold  string          `json:"threshold"`
	Condition  string          `json:"condition"`
	Severity   string          `json:"severity"`
	Datasource string          `json:"datasource"`
	Enabled    bool            `json:"enabled"`
	EnabledAt  *time.Time      `json:"enabledAt,omitempty"`
	Revision   uint            `json:"revision"`
	HostIDs    []uint          `json:"hostIds"`
	Resources  []Resource      `json:"resources,omitempty"`
	Config     json.RawMessage `json:"config,omitempty"`
}

func (r RuleSnapshot) AppliesTo(resource Resource) bool {
	if len(r.Resources) > 0 {
		for _, ref := range r.Resources {
			if ref.Type == resource.Type && ref.ID == resource.ID {
				return true
			}
		}
		return false
	}
	if resource.Type != "host" {
		return false
	}
	if len(r.HostIDs) == 0 {
		return true
	}
	for _, id := range r.HostIDs {
		if strconv.FormatUint(uint64(id), 10) == resource.ID {
			return true
		}
	}
	return false
}

// Before/After are evaluation-only snapshots and are never exposed in reports.
type RuleEvent struct {
	ID         uint          `json:"id"`
	RuleID     uint          `json:"ruleId"`
	Source     string        `json:"source,omitempty"`
	Action     string        `json:"action"`
	OccurredAt time.Time     `json:"occurredAt"`
	Enabled    bool          `json:"enabled"`
	EnabledAt  *time.Time    `json:"enabledAt,omitempty"`
	Revision   uint          `json:"revision"`
	Name       string        `json:"name"`
	Target     string        `json:"target"`
	Condition  string        `json:"condition"`
	Before     *RuleSnapshot `json:"-"`
	After      *RuleSnapshot `json:"-"`
}

type ActivePeriod struct {
	Start     time.Time `json:"start"`
	End       time.Time `json:"end"`
	Confirmed bool      `json:"confirmed"`
}

func DecodeRuleEvent(id, ruleID uint, action string, at time.Time, beforeRaw, afterRaw string) (RuleEvent, error) {
	event := RuleEvent{ID: id, RuleID: ruleID, Action: action, OccurredAt: at}
	var after RuleSnapshot
	if err := json.Unmarshal([]byte(afterRaw), &after); err != nil {
		return event, err
	}
	if after.ID == 0 || after.ID != ruleID {
		return event, fmt.Errorf("规则历史快照无效")
	}
	event.After, event.Source = &after, after.Source
	event.Enabled, event.EnabledAt, event.Revision = after.Enabled, after.EnabledAt, after.Revision
	event.Name, event.Target, event.Condition = after.Name, after.Target, after.Condition
	if beforeRaw != "" && beforeRaw != "null" {
		var before RuleSnapshot
		if err := json.Unmarshal([]byte(beforeRaw), &before); err != nil {
			return event, err
		}
		if before.ID != ruleID {
			return event, fmt.Errorf("规则历史快照无效")
		}
		event.Before = &before
	}
	return event, nil
}

// Unknown history remains in scope. Only recorded disabled/unassigned intervals
// and the time before a recorded creation are excluded from monitoring totals.
func EffectivePeriods(resource Resource, events []RuleEvent, start, end time.Time) []ActivePeriod {
	events = append([]RuleEvent(nil), events...)
	sort.SliceStable(events, func(i, j int) bool {
		if events[i].OccurredAt.Equal(events[j].OccurredAt) {
			return events[i].ID < events[j].ID
		}
		return events[i].OccurredAt.Before(events[j].OccurredAt)
	})
	active, confirmed := true, false
	if len(events) > 0 && events[0].Action == "created" {
		active, confirmed = false, true
	}
	cursor := start
	result := []ActivePeriod{}
	appendPeriod := func(until time.Time) {
		if active && until.After(cursor) {
			if n := len(result); n > 0 && result[n-1].End.Equal(cursor) && result[n-1].Confirmed == confirmed {
				result[n-1].End = until
			} else {
				result = append(result, ActivePeriod{Start: cursor, End: until, Confirmed: confirmed})
			}
		}
		cursor = until
	}
	for _, event := range events {
		if event.OccurredAt.After(end) {
			break
		}
		if event.OccurredAt.After(start) {
			appendPeriod(event.OccurredAt)
		}
		if event.After != nil {
			active = event.Action != "deleted" && event.After.Enabled && event.After.AppliesTo(resource)
			confirmed = true
		}
	}
	appendPeriod(end)
	return result
}
