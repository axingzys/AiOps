package server

import (
	"context"
	"fmt"
	"net/http"
	"strings"
	"time"

	"github.com/gin-gonic/gin"
	"k8s.io/client-go/kubernetes"
)

func (h *AddonHandler) loadBoundPrometheusCandidate(ctx context.Context, clusterID uint) (*prometheusBindingConfig, prometheusServiceCandidate, bool, error) {
	binding, err := h.loadPrometheusBinding(ctx, clusterID)
	if err != nil {
		return nil, prometheusServiceCandidate{}, false, err
	}
	if binding == nil || !binding.Bound {
		return nil, prometheusServiceCandidate{}, false, nil
	}
	return binding, binding.prometheusServiceCandidate(), true, nil
}

func validateMonitorRange(c *gin.Context) (monitorRangeSpec, bool) {
	rangeSpec, ok := prometheusRangeSpec(strings.TrimSpace(c.DefaultQuery("range", "1h")))
	if !ok {
		writePrometheusRangeInvalid(c)
		return monitorRangeSpec{}, false
	}
	return rangeSpec, true
}

func writePrometheusRangeInvalid(c *gin.Context) {
	c.JSON(http.StatusBadRequest, gin.H{
		"code":      http.StatusBadRequest,
		"errorCode": errorCodePrometheusRangeInvalid,
		"message":   "不支持的时间范围，仅支持 1h / 24h / 7d / 15d",
	})
}

func monitorQueryWindow(rangeSpec monitorRangeSpec) (time.Time, time.Time) {
	end := time.Now()
	return end.Add(-rangeSpec.Duration), end
}

func queryRangeTemplate(ctx context.Context, clientset *kubernetes.Clientset, candidate prometheusServiceCandidate, start, end time.Time, stepSeconds int, queryTemplate string, args ...any) (map[int64]float64, error) {
	return prometheusRangeQuery(ctx, clientset, candidate, fmt.Sprintf(queryTemplate, args...), start, end, stepSeconds)
}
