package asset

import (
	"context"
	"io"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/redis/go-redis/v9"
	assetbiz "github.com/ydcloud-dy/opshub/internal/biz/asset"
	"github.com/ydcloud-dy/opshub/pkg/logger"
	"go.uber.org/zap"
)

const siteAgentReportMetricPrefix = "opshub:site-agent-report-metrics:"

var saveSiteAgentReportMetrics = redis.NewScript(`
local previous = redis.call('GET', KEYS[1])
if previous then
	local timestamp = tonumber(string.match(previous, '^%d+'))
	if timestamp and timestamp >= tonumber(ARGV[1]) then
		return 0
	end
end
redis.call('SET', KEYS[1], ARGV[1] .. '\n' .. ARGV[2], 'PXAT', ARGV[3])
return 1
`)

type siteAgentReportMetricSample struct {
	hostID    uint
	sampledAt time.Time
	rows      string
}

// SiteAgentReportMetrics shares one expiring sample per host across backend
// replicas. Prometheus owns the historical samples.
type SiteAgentReportMetrics struct {
	client     *redis.Client
	samples    chan siteAgentReportMetricSample
	additional func(context.Context, io.Writer)
}

func (m *SiteAgentReportMetrics) SetAdditionalMetrics(write func(context.Context, io.Writer)) {
	m.additional = write
}

func NewSiteAgentReportMetrics(client *redis.Client) *SiteAgentReportMetrics {
	return &SiteAgentReportMetrics{client: client, samples: make(chan siteAgentReportMetricSample, 256)}
}

func (m *SiteAgentReportMetrics) Record(hostID uint, sampledAt time.Time, rows string) {
	select {
	case m.samples <- siteAgentReportMetricSample{hostID: hostID, sampledAt: sampledAt, rows: rows}:
	default:
		// Agent reports continue during a temporary metrics cache backlog.
	}
}

func (m *SiteAgentReportMetrics) Run(ctx context.Context) {
	var lastWarning time.Time
	for {
		select {
		case <-ctx.Done():
			return
		case sample := <-m.samples:
			expires := sample.sampledAt.Add(assetbiz.SiteAgentReportMetricFreshness)
			if time.Now().After(expires) {
				continue
			}
			key := siteAgentReportMetricPrefix + strconv.FormatUint(uint64(sample.hostID), 10)
			err := saveSiteAgentReportMetrics.Run(ctx, m.client, []string{key},
				sample.sampledAt.UnixMilli(), sample.rows, expires.UnixMilli()).Err()
			if err != nil && ctx.Err() == nil && time.Since(lastWarning) >= time.Minute {
				logger.Warn("站点 Agent 性能样本暂存失败", zap.Error(err))
				lastWarning = time.Now()
			}
		}
	}
}

func (m *SiteAgentReportMetrics) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	ctx, cancel := context.WithTimeout(r.Context(), 2*time.Second)
	defer cancel()
	var body strings.Builder
	seen := make(map[string]bool)
	var cursor uint64
	for {
		keys, next, err := m.client.Scan(ctx, cursor, siteAgentReportMetricPrefix+"*", 128).Result()
		if err != nil {
			http.Error(w, "site Agent metrics cache unavailable", http.StatusServiceUnavailable)
			return
		}
		if len(keys) != 0 {
			values, err := m.client.MGet(ctx, keys...).Result()
			if err != nil {
				http.Error(w, "site Agent metrics cache unavailable", http.StatusServiceUnavailable)
				return
			}
			for index, value := range values {
				if sample, ok := value.(string); ok && !seen[keys[index]] {
					seen[keys[index]] = true
					_, samples, _ := strings.Cut(sample, "\n")
					body.WriteString(samples)
				}
			}
		}
		cursor = next
		if cursor == 0 {
			break
		}
	}
	if m.additional != nil {
		m.additional(ctx, &body)
	}
	w.Header().Set("Content-Type", "text/plain; version=0.0.4; charset=utf-8")
	_, _ = io.WriteString(w, body.String())
}
