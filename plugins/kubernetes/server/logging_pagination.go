package server

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"strconv"
	"time"
)

// Loki has no stable offset for entries sharing a timestamp. Re-read that
// timestamp and subtract occurrence counts, preserving duplicates and streams.
type loggingPageCursor struct {
	Version  int            `json:"v"`
	Query    string         `json:"q"`
	Boundary string         `json:"b"`
	Seen     map[string]int `json:"s"`
}

func loggingPageFingerprint(clusterID, userID uint, cfg loggingAddonConfig, plan loggingQueryPlan, start, end time.Time, direction string) string {
	return loggingHash(mustJSON([]any{clusterID, userID, cfg.ConnectionGeneration, cfg.Endpoint, cfg.Tenant, plan.LogQL, start.UnixNano(), end.UnixNano(), direction}))
}

func decodeLoggingPageCursor(raw, fingerprint string, start, end time.Time, maxLines int) (loggingPageCursor, error) {
	cursor := loggingPageCursor{Version: 1, Query: fingerprint, Seen: map[string]int{}}
	if raw == "" {
		return cursor, nil
	}
	if len(raw) > 256*1024 {
		return cursor, fmt.Errorf("分页游标过大，请重新查询")
	}
	payload, err := base64.RawURLEncoding.DecodeString(raw)
	if err != nil {
		return cursor, fmt.Errorf("分页游标无效，请重新查询")
	}
	if err = json.Unmarshal(payload, &cursor); err != nil || cursor.Version != 1 || cursor.Query != fingerprint || len(cursor.Seen) == 0 || len(cursor.Seen) > maxLines {
		return cursor, fmt.Errorf("查询条件已改变或分页游标无效，请重新查询")
	}
	boundary, err := strconv.ParseInt(cursor.Boundary, 10, 64)
	if err != nil || boundary < start.UnixNano() || boundary >= end.UnixNano() {
		return cursor, fmt.Errorf("分页时间超出查询范围，请重新查询")
	}
	total := 0
	for key, count := range cursor.Seen {
		if len(key) != 64 || count < 1 || count > maxLines {
			return cursor, fmt.Errorf("分页游标计数无效")
		}
		total += count
	}
	if total > maxLines {
		return cursor, fmt.Errorf("分页游标超过扫描上限，请缩小范围")
	}
	return cursor, nil
}

func (h *AddonHandler) executeLoggingContextPage(ctx context.Context, clusterID, userID uint, cfg loggingAddonConfig, plan loggingQueryPlan, start, end time.Time, limit int, direction, rawCursor string) (loggingQueryResponse, error) {
	maxLines := minInt(normalizeLoggingQueryLimits(cfg.QueryLimits).MaxLines, loggingHardMaxLines)
	fingerprint := loggingPageFingerprint(clusterID, userID, cfg, plan, start, end, direction)
	cursor, err := decodeLoggingPageCursor(rawCursor, fingerprint, start, end, maxLines)
	if err != nil {
		return loggingQueryResponse{}, err
	}
	queryStart, queryEnd := start, end
	seenCount := 0
	for _, n := range cursor.Seen {
		seenCount += n
	}
	if cursor.Boundary != "" {
		ns, _ := strconv.ParseInt(cursor.Boundary, 10, 64)
		if direction == "forward" {
			queryStart = time.Unix(0, ns)
		} else {
			queryEnd = time.Unix(0, ns).Add(time.Nanosecond)
		}
	}
	scanLimit := minInt(limit+seenCount, maxLines)
	resp, err := h.executeLoggingRangeQuery(ctx, clusterID, h.loggingAccessUserID(cfg, userID), cfg, plan.LogQL, queryStart, queryEnd, scanLimit, direction, false, plan.Warnings)
	if err != nil {
		return resp, err
	}
	return paginateLoggingLines(resp, cursor, limit, maxLines), nil
}

func paginateLoggingLines(resp loggingQueryResponse, cursor loggingPageCursor, limit, maxLines int) loggingQueryResponse {
	skip := map[string]int{}
	for key, count := range cursor.Seen {
		skip[key] = count
	}
	lines := make([]loggingLogLine, 0, len(resp.Lines))
	for _, line := range resp.Lines {
		key := loggingLineKey(line)
		if line.UnixNano == cursor.Boundary && skip[key] > 0 {
			skip[key]--
			continue
		}
		lines = append(lines, line)
	}
	hasMore := resp.Truncated || len(lines) > limit
	if len(lines) > limit {
		lines = lines[:limit]
	}
	resp.Lines, resp.Stats.TotalLines, resp.Truncated = lines, len(lines), hasMore
	if !hasMore {
		return resp
	}
	if len(lines) == 0 {
		resp.Warnings = append(resp.Warnings, "同一纳秒的日志超过扫描上限，无法安全继续加载；请增加 Pod、容器或字段筛选后重新查询")
		return resp
	}
	boundary := lines[len(lines)-1].UnixNano
	seen := map[string]int{}
	if boundary == cursor.Boundary {
		for key, count := range cursor.Seen {
			seen[key] = count
		}
	}
	for _, line := range lines {
		if line.UnixNano == boundary {
			seen[loggingLineKey(line)]++
		}
	}
	count := 0
	for _, n := range seen {
		count += n
	}
	if count >= maxLines && resp.Truncated {
		resp.Warnings = append(resp.Warnings, "同一纳秒的日志达到扫描上限，已停止分页以避免遗漏；请增加筛选后重新查询")
		return resp
	}
	cursor.Boundary, cursor.Seen = boundary, seen
	raw, _ := json.Marshal(cursor)
	resp.NextCursor = base64.RawURLEncoding.EncodeToString(raw)
	return resp
}
