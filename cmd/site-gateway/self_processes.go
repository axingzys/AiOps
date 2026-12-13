package main

import (
	"context"
	"fmt"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	gnet "github.com/shirou/gopsutil/v4/net"
	assetbiz "github.com/ydcloud-dy/opshub/internal/biz/asset"
)

const (
	selfMaxListeningPorts = 100
	selfMaxTopProcesses   = 20
	selfMaxCommandLength  = 512
)

var (
	selfSensitiveKeyValuePattern = regexp.MustCompile(`(?i)((?:^|\s)(?:--|-D)?[A-Za-z0-9_.-]*(?:password|passwd|pwd|token|secret|access[-_]?key|private[-_]?key|authorization|credential)[A-Za-z0-9_.-]*\s*=\s*)("[^"]*"|'[^']*'|[^\s]+)`)
	selfSensitiveFlagPattern     = regexp.MustCompile(`(?i)((?:^|\s)--(?:password|passwd|pwd|token|secret|access[-_]?key|private[-_]?key|authorization|credential)\s+)("[^"]*"|'[^']*'|[^\s]+)`)
)

type selfProcessIdentity struct {
	Name        string
	DisplayName string
	Command     string
}

func sanitizeSelfCommand(value string) string {
	value = strings.TrimSpace(value)
	if value == "" {
		return ""
	}
	value = selfSensitiveKeyValuePattern.ReplaceAllString(value, `${1}******`)
	value = selfSensitiveFlagPattern.ReplaceAllString(value, `${1}******`)
	if len(value) <= selfMaxCommandLength {
		return value
	}
	for size := selfMaxCommandLength - 3; size > 0; size-- {
		if utf8.RuneStart(value[size]) {
			return strings.TrimSpace(value[:size]) + "..."
		}
	}
	return value[:selfMaxCommandLength]
}

// parseWindowsCIMTime parses WMI CIM_DATETIME strings such as
// "20261210110637.123456+480" into Unix milliseconds without aborting queries
// on wildcard or malformed values.
func parseWindowsCIMTime(raw string) (int64, bool) {
	raw = strings.TrimSpace(raw)
	if len(raw) != 25 || strings.ContainsRune(raw, '*') {
		return 0, false
	}
	sign := raw[21]
	if sign != '+' && sign != '-' {
		return 0, false
	}
	mins, err := strconv.Atoi(raw[22:])
	if err != nil || mins < 0 || mins >= 24*60 {
		return 0, false
	}
	normalized := fmt.Sprintf("%s%c%02d%02d", raw[:21], sign, mins/60, mins%60)
	parsed, err := time.Parse("20060102150405.000000-0700", normalized)
	if err != nil || parsed.UnixMilli() <= 0 {
		return 0, false
	}
	return parsed.UnixMilli(), true
}

func collectSelfListeningPorts(ctx context.Context) []assetbiz.AgentPortInfo {
	conns, err := gnet.ConnectionsWithContext(ctx, "inet")
	if err != nil {
		return nil
	}

	pids := make([]int32, 0, len(conns))
	seenPID := make(map[int32]struct{})
	for _, conn := range conns {
		if conn.Status != "LISTEN" || conn.Laddr.Port == 0 || conn.Pid <= 0 {
			continue
		}
		if _, ok := seenPID[conn.Pid]; !ok {
			seenPID[conn.Pid] = struct{}{}
			pids = append(pids, conn.Pid)
		}
	}
	identities := lookupSelfProcessIdentities(ctx, pids)

	items := make([]assetbiz.AgentPortInfo, 0, len(conns))
	seen := make(map[string]struct{})
	for _, conn := range conns {
		if conn.Status != "LISTEN" || conn.Laddr.Port == 0 {
			continue
		}
		key := fmt.Sprintf("%s:%d:%d", conn.Laddr.IP, conn.Laddr.Port, conn.Pid)
		if _, ok := seen[key]; ok {
			continue
		}
		seen[key] = struct{}{}
		identity := identities[conn.Pid]
		items = append(items, assetbiz.AgentPortInfo{
			Protocol:    "tcp",
			Port:        int(conn.Laddr.Port),
			ListenAddr:  conn.Laddr.IP,
			ProcessName: identity.Name,
			DisplayName: identity.DisplayName,
			Command:     identity.Command,
			PID:         int(conn.Pid),
		})
	}

	sort.Slice(items, func(i, j int) bool {
		if items[i].Port == items[j].Port {
			return items[i].PID < items[j].PID
		}
		return items[i].Port < items[j].Port
	})
	if len(items) > selfMaxListeningPorts {
		items = items[:selfMaxListeningPorts]
	}
	return items
}
