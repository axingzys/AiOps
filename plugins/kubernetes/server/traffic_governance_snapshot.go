package server

import (
	"context"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"regexp"
	"strconv"
	"strings"
	"time"

	"github.com/gin-gonic/gin"
	"gorm.io/gorm"

	"github.com/ydcloud-dy/opshub/plugins/kubernetes/capability"
	k8smodel "github.com/ydcloud-dy/opshub/plugins/kubernetes/model"
)

var (
	errTrafficGovernanceSnapshotNotFound = errors.New("traffic governance snapshot not found")
	errTrafficGovernanceSnapshotInvalid  = errors.New("traffic governance snapshot is invalid")
	errTrafficGovernanceQueryInvalid     = errors.New("traffic governance query is invalid")
	trafficGovernanceScanIDPattern       = regexp.MustCompile(`^tg-[0-9A-HJKMNP-TV-Z]{26}$`)
)

// loadTrafficGovernanceSnapshot is intentionally the only data source used by
// canonical Traffic Governance GET handlers. In particular, this function has
// no Kubernetes client and cannot turn a page refresh into a live scan.
func (h *AddonHandler) loadTrafficGovernanceSnapshot(
	ctx context.Context,
	clusterID uint,
	scanID string,
) (*trafficGatewayState, error) {
	if h == nil || h.db == nil {
		return nil, errors.New("traffic governance snapshot store is unavailable")
	}
	scanID = strings.TrimSpace(scanID)
	if scanID != "" && !trafficGovernanceScanIDPattern.MatchString(scanID) {
		return nil, fmt.Errorf("%w: malformed scanId", errTrafficGovernanceQueryInvalid)
	}

	query := h.db.WithContext(ctx).
		Where("cluster_id = ?", clusterID)
	if scanID != "" {
		query = query.Where("scan_id = ?", scanID)
	} else {
		query = query.Order("observed_at DESC").Order("id DESC")
	}

	var record k8smodel.TrafficGovernanceSnapshot
	if err := query.First(&record).Error; err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return nil, errTrafficGovernanceSnapshotNotFound
		}
		return nil, fmt.Errorf("read traffic governance snapshot: %w", err)
	}
	return decodeTrafficGovernanceSnapshot(record, clusterID)
}

func (h *AddonHandler) loadTrafficGovernanceSnapshotByIdempotency(
	ctx context.Context,
	clusterID uint,
	idempotencyKey string,
) (*trafficGatewayState, error) {
	if h == nil || h.db == nil {
		return nil, errors.New("traffic governance snapshot store is unavailable")
	}
	var record k8smodel.TrafficGovernanceSnapshot
	err := h.db.WithContext(ctx).
		Where("cluster_id = ? AND idempotency_key = ?", clusterID, idempotencyKey).
		First(&record).Error
	if err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return nil, errTrafficGovernanceSnapshotNotFound
		}
		return nil, fmt.Errorf("read traffic governance idempotency record: %w", err)
	}
	return decodeTrafficGovernanceSnapshot(record, clusterID)
}

func decodeTrafficGovernanceSnapshot(
	record k8smodel.TrafficGovernanceSnapshot,
	clusterID uint,
) (*trafficGatewayState, error) {
	digest := sha256.Sum256([]byte(record.PayloadJSON))
	wantDigest := hex.EncodeToString(digest[:])
	if len(record.PayloadSHA256) != len(wantDigest) ||
		subtle.ConstantTimeCompare([]byte(strings.ToLower(record.PayloadSHA256)), []byte(wantDigest)) != 1 {
		return nil, fmt.Errorf("%w: payload digest mismatch", errTrafficGovernanceSnapshotInvalid)
	}

	var state trafficGatewayState
	if err := json.Unmarshal([]byte(record.PayloadJSON), &state); err != nil {
		return nil, fmt.Errorf("%w: decode payload: %v", errTrafficGovernanceSnapshotInvalid, err)
	}
	if record.ClusterID != uint64(clusterID) || state.ClusterID != uint64(clusterID) ||
		record.ScanID == "" || state.ScanID != record.ScanID || state.LastScan.ScanID != record.ScanID ||
		state.Mode != trafficGatewayModeReadonly || state.SchemaVersion != capability.SchemaVersion {
		return nil, fmt.Errorf("%w: identity binding mismatch", errTrafficGovernanceSnapshotInvalid)
	}
	return &state, nil
}

func (h *AddonHandler) persistTrafficGovernanceSnapshot(
	ctx context.Context,
	clusterID uint,
	idempotencyKey string,
	state *trafficGatewayState,
) (*trafficGatewayState, bool, error) {
	if h == nil || h.db == nil {
		return nil, false, errors.New("traffic governance snapshot store is unavailable")
	}
	if state == nil || state.ClusterID != uint64(clusterID) ||
		!trafficGovernanceScanIDPattern.MatchString(state.ScanID) || state.LastScan.ScanID != state.ScanID ||
		state.Mode != trafficGatewayModeReadonly {
		return nil, false, fmt.Errorf("%w: cannot persist unbound state", errTrafficGovernanceSnapshotInvalid)
	}

	payload, err := json.Marshal(state)
	if err != nil {
		return nil, false, fmt.Errorf("encode traffic governance snapshot: %w", err)
	}
	digest := sha256.Sum256(payload)
	uid, err := capability.NewUID()
	if err != nil {
		return nil, false, err
	}
	observedAt, err := time.Parse(time.RFC3339, state.SnapshotTime)
	if err != nil {
		return nil, false, fmt.Errorf("%w: snapshotTime: %v", errTrafficGovernanceSnapshotInvalid, err)
	}
	record := k8smodel.TrafficGovernanceSnapshot{
		UID:            uid,
		ClusterID:      uint64(clusterID),
		ScanID:         state.ScanID,
		IdempotencyKey: idempotencyKey,
		PayloadJSON:    string(payload),
		PayloadSHA256:  hex.EncodeToString(digest[:]),
		ObservedAt:     observedAt.UTC(),
		CreatedAt:      time.Now().UTC(),
	}
	if err := h.db.WithContext(ctx).Create(&record).Error; err != nil {
		// A concurrent request with the same key may have won. Only return its
		// content after digest and cluster binding validation; every other write
		// failure remains visible to the caller.
		existing, readErr := h.loadTrafficGovernanceSnapshotByIdempotency(ctx, clusterID, idempotencyKey)
		if readErr == nil {
			return existing, false, nil
		}
		return nil, false, fmt.Errorf("persist traffic governance snapshot: %w", err)
	}
	return state, true, nil
}

func (h *AddonHandler) writeTrafficGovernanceSnapshot(c *gin.Context, state *trafficGatewayState) {
	c.JSON(http.StatusOK, gin.H{"code": 0, "message": "success", "data": state})
}

func writeTrafficGovernanceSnapshotError(c *gin.Context, err error) {
	switch {
	case errors.Is(err, errTrafficGovernanceSnapshotNotFound):
		c.JSON(http.StatusNotFound, gin.H{
			"code": http.StatusNotFound, "errorCode": "TRAFFIC_SNAPSHOT_NOT_FOUND",
			"message": "尚无可读取的流量治理快照",
		})
	case errors.Is(err, errTrafficGovernanceQueryInvalid):
		c.JSON(http.StatusBadRequest, gin.H{
			"code": http.StatusBadRequest, "errorCode": "INVALID_QUERY_FILTER",
			"message": "流量治理快照参数无效",
		})
	default:
		c.JSON(http.StatusServiceUnavailable, gin.H{
			"code": http.StatusServiceUnavailable, "errorCode": "TRAFFIC_SNAPSHOT_UNAVAILABLE",
			"message": "流量治理快照暂时不可用",
		})
	}
}

func (h *AddonHandler) GetTrafficGatewayWorkbenchSnapshot(c *gin.Context) {
	clusterID, ok := parseClusterIDParam(c, "id")
	if !ok {
		return
	}
	state, err := h.loadTrafficGovernanceSnapshot(c.Request.Context(), clusterID, c.Param("scanId"))
	if err != nil {
		writeTrafficGovernanceSnapshotError(c, err)
		return
	}
	h.writeTrafficGovernanceSnapshot(c, state)
}

func (h *AddonHandler) CreateTrafficGatewayWorkbenchScan(c *gin.Context) {
	clusterID, ok := parseClusterIDParam(c, "id")
	if !ok {
		return
	}
	userID, ok := GetCurrentUserID(c)
	if !ok {
		c.JSON(http.StatusUnauthorized, gin.H{"code": http.StatusUnauthorized, "errorCode": "UNAUTHORIZED", "message": "用户身份无效"})
		return
	}
	if h == nil || h.trafficGovernanceScanAccess == nil {
		c.JSON(http.StatusForbidden, gin.H{"code": http.StatusForbidden, "errorCode": "MANAGED_WRITES_DISABLED", "message": "当前环境未开放流量治理扫描"})
		return
	}
	if err := h.trafficGovernanceScanAccess(c.Request.Context(), clusterID, userID); err != nil {
		c.JSON(http.StatusForbidden, gin.H{"code": http.StatusForbidden, "errorCode": "SCAN_NOT_ALLOWED", "message": "当前集群未获准执行流量治理扫描"})
		return
	}
	idempotencyKey := strings.TrimSpace(c.GetHeader("Idempotency-Key"))
	if err := capability.ValidateIdempotencyKey(idempotencyKey); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"code": http.StatusBadRequest, "errorCode": "INVALID_IDEMPOTENCY_KEY", "message": "Idempotency-Key 必须为 8–128 个安全字符"})
		return
	}
	if existing, err := h.loadTrafficGovernanceSnapshotByIdempotency(c.Request.Context(), clusterID, idempotencyKey); err == nil {
		c.JSON(http.StatusOK, gin.H{"code": 0, "message": "success", "data": existing})
		return
	} else if !errors.Is(err, errTrafficGovernanceSnapshotNotFound) {
		writeTrafficGovernanceSnapshotError(c, err)
		return
	}

	state, ok := h.collectTrafficGatewayStateForCapabilityWorkbench(c)
	if !ok {
		return
	}
	stored, created, err := h.persistTrafficGovernanceSnapshot(c.Request.Context(), clusterID, idempotencyKey, state)
	if err != nil {
		writeTrafficGovernanceSnapshotError(c, err)
		return
	}
	status := http.StatusOK
	if created {
		status = http.StatusCreated
	}
	c.JSON(status, gin.H{"code": 0, "message": "success", "data": stored})
}

func (h *AddonHandler) GetTrafficGatewayWorkbenchDiagnostics(c *gin.Context) {
	clusterID, ok := parseClusterIDParam(c, "id")
	if !ok {
		return
	}
	query, err := parseTrafficGovernanceDiagnosticQuery(c)
	if err != nil {
		writeTrafficGovernanceSnapshotError(c, err)
		return
	}
	state, err := h.loadTrafficGovernanceSnapshot(c.Request.Context(), clusterID, c.Query("scanId"))
	if err != nil {
		writeTrafficGovernanceSnapshotError(c, err)
		return
	}
	items := filterTrafficDiagnostics(state.Diagnostics, query)
	total, pageItems := paginateTrafficItems(items, query)
	c.JSON(http.StatusOK, gin.H{"code": 0, "message": "success", "data": gin.H{
		"schemaVersion": capability.SchemaVersion,
		"scanId":        state.ScanID, "snapshotTime": state.SnapshotTime,
		"total": total, "page": query.Page, "pageSize": query.PageSize, "items": pageItems,
	}})
}

func parseTrafficGovernanceDiagnosticQuery(c *gin.Context) (trafficGatewayListQuery, error) {
	query := parseTrafficGatewayListQuery(c)
	for name, maximum := range map[string]int{
		"namespace": 253,
		"severity":  32,
		"ruleId":    120,
		"category":  64,
	} {
		if len(strings.TrimSpace(c.Query(name))) > maximum {
			return trafficGatewayListQuery{}, fmt.Errorf("%w: %s is too long", errTrafficGovernanceQueryInvalid, name)
		}
	}
	for name, maximum := range map[string]int{"page": 0, "pageSize": 200} {
		raw, supplied := c.GetQuery(name)
		if !supplied {
			continue
		}
		value, err := strconv.Atoi(strings.TrimSpace(raw))
		if err != nil || value < 1 || (maximum > 0 && value > maximum) {
			return trafficGatewayListQuery{}, fmt.Errorf("%w: %s must be a positive integer", errTrafficGovernanceQueryInvalid, name)
		}
		if name == "page" {
			query.Page = value
		} else {
			query.PageSize = value
		}
	}
	if raw := strings.TrimSpace(query.Severity); raw != "" {
		canonical := map[string]string{
			"critical": "Critical",
			"high":     "High",
			"medium":   "Medium",
			"warning":  "Warning",
			"low":      "Low",
			"info":     "Info",
		}[strings.ToLower(raw)]
		if canonical == "" {
			return trafficGatewayListQuery{}, fmt.Errorf("%w: unknown severity", errTrafficGovernanceQueryInvalid)
		}
		query.Severity = canonical
	}
	return query, nil
}
