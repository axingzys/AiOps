package asset

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"sort"
	"sync"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/ydcloud-dy/opshub/internal/biz/asset"
	rbacservice "github.com/ydcloud-dy/opshub/internal/service/rbac"
	"github.com/ydcloud-dy/opshub/pkg/availabilityprobe"
	"github.com/ydcloud-dy/opshub/pkg/logger"
	"github.com/ydcloud-dy/opshub/pkg/response"
	"go.uber.org/zap"
)

const (
	networkVPNUsersMetric        = "opshub_network_vpn_online_users"
	networkVPNGatewayUsersMetric = "opshub_network_vpn_gateway_online_users"
	networkVPNPoolUsedMetric     = "opshub_network_vpn_ip_pool_used"
	networkVPNPoolTotalMetric    = "opshub_network_vpn_ip_pool_total"
	networkSystemDiscardMetric   = "opshub_network_firewall_system_discards_per_second"
	networkIPsecSAMetric         = "opshub_network_firewall_ipsec_sa_active"
	networkCertDaysMetric        = "opshub_network_device_cert_days_remaining"
)

func (s *NetworkDeviceMonitorService) pollVPNDue(ctx context.Context) {
	rows, err := s.repo.DueVPN(ctx, time.Now(), 2)
	if err != nil {
		if ctx.Err() == nil {
			logger.Warn("读取待采集的 VPN 设备失败", zap.Error(err))
		}
		return
	}
	var workers sync.WaitGroup
	for _, row := range rows {
		workers.Go(func() {
			now := time.Now().Truncate(time.Second)
			row.NextPollAt = now.Add(asset.NetworkMonitorInterval)
			claimed, err := s.repo.ClaimVPN(ctx, row, now)
			if err != nil || !claimed {
				return
			}
			snapshot, err := s.collectVPN(ctx, row)
			message := ""
			if err != nil {
				message = err.Error()
			}
			if err := s.repo.RecordVPN(ctx, row, time.Now(), snapshot, message); err != nil && ctx.Err() == nil {
				logger.Warn("保存 VPN 采集状态失败", zap.Uint("deviceID", row.DeviceID))
			}
		})
	}
	workers.Wait()
}

func (s *NetworkDeviceMonitorService) collectVPN(ctx context.Context, row asset.NetworkDeviceVPN) (*availabilityprobe.VPNUsers, error) {
	ctx, cancel := context.WithTimeout(ctx, 50*time.Second)
	defer cancel()
	device, current, err := s.repo.VPN(ctx, row.DeviceID)
	if err != nil || current == nil || !current.Enabled || current.Generation != row.Generation || device.DeviceType != "firewall" {
		return nil, errors.New("VPN 采集配置已变化")
	}
	host := asset.NetworkDeviceHost(device.Address)
	if host == "" {
		return nil, errors.New("网络设备管理地址无效")
	}
	credential, err := s.credentials.GetByIDDecrypted(ctx, current.CredentialID)
	if err != nil || asset.ValidateCredentialForBinding(credential, asset.CredentialOptionQuery{Purpose: asset.NetworkDeviceVPNPurpose}) != nil ||
		credential.Username == "" || credential.Password == "" {
		return nil, asset.ErrNetworkVPNCredential
	}
	includeInspection := current.LastInspectAt == nil || time.Since(*current.LastInspectAt) >= asset.NetworkVPNInspectInterval
	return availabilityprobe.ReadHuaweiVPNUsers(ctx, availabilityprobe.HuaweiVPNConfig{
		Host:              host,
		Port:              current.Port,
		Username:          credential.Username,
		Password:          credential.Password,
		Fingerprint:       current.Fingerprint,
		IncludeInspection: includeInspection,
	})
}

func (s *NetworkDeviceMonitorService) appendVPNMetrics(ctx context.Context, writer io.Writer) {
	rows, err := s.repo.FreshVPN(ctx, time.Now().Add(-asset.NetworkMonitorFreshness))
	if err != nil || len(rows) == 0 {
		return
	}
	_, _ = fmt.Fprintf(writer, "# TYPE %s gauge\n# TYPE %s gauge\n# TYPE %s gauge\n# TYPE %s gauge\n# TYPE %s gauge\n# TYPE %s gauge\n# TYPE %s gauge\n",
		networkVPNUsersMetric, networkVPNGatewayUsersMetric, networkVPNPoolUsedMetric, networkVPNPoolTotalMetric,
		networkSystemDiscardMetric, networkIPsecSAMetric, networkCertDaysMetric)
	for _, row := range rows {
		if row.LastSuccessAt == nil {
			continue
		}
		stamp := row.LastSuccessAt.UnixMilli()
		if row.OnlineCount != nil {
			_, _ = fmt.Fprintf(writer, "%s{network_device_id=\"%d\",monitor_generation=\"%d\"} %d %d\n",
				networkVPNUsersMetric, row.DeviceID, row.Generation, *row.OnlineCount, stamp)
		}
		snap := row.Snapshot
		if snap == nil {
			continue
		}
		for _, gw := range snap.Gateways {
			_, _ = fmt.Fprintf(writer, "%s{network_device_id=\"%d\",monitor_generation=\"%d\",gateway=%q} %d %d\n",
				networkVPNGatewayUsersMetric, row.DeviceID, row.Generation, gw.Name, gw.Count, stamp)
		}
		for _, pool := range snap.IPPools {
			_, _ = fmt.Fprintf(writer, "%s{network_device_id=\"%d\",monitor_generation=\"%d\",pool=%q} %d %d\n",
				networkVPNPoolUsedMetric, row.DeviceID, row.Generation, pool.Name, pool.Used, stamp)
			_, _ = fmt.Fprintf(writer, "%s{network_device_id=\"%d\",monitor_generation=\"%d\",pool=%q} %d %d\n",
				networkVPNPoolTotalMetric, row.DeviceID, row.Generation, pool.Name, pool.Total, stamp)
		}
		for category, rate := range snap.CategoryDiscardRates {
			_, _ = fmt.Fprintf(writer, "%s{network_device_id=\"%d\",monitor_generation=\"%d\",category=%q} %g %d\n",
				networkSystemDiscardMetric, row.DeviceID, row.Generation, category, rate, stamp)
		}
		if snap.IPsec != nil {
			_, _ = fmt.Fprintf(writer, "%s{network_device_id=\"%d\",monitor_generation=\"%d\"} %d %d\n",
				networkIPsecSAMetric, row.DeviceID, row.Generation, snap.IPsec.IPsecSACount, stamp)
		}
		if snap.Certificate != nil && snap.Certificate.DaysRemaining != nil {
			_, _ = fmt.Fprintf(writer, "%s{network_device_id=\"%d\",monitor_generation=\"%d\"} %d %d\n",
				networkCertDaysMetric, row.DeviceID, row.Generation, *snap.Certificate.DaysRemaining, stamp)
		}
	}
}

func (s *NetworkDeviceMonitorService) VPNDetails(c *gin.Context) {
	id, ok := networkDeviceID(c)
	if !ok {
		return
	}
	ctx := c.Request.Context()
	device, monitor, err := s.repo.VPN(ctx, id)
	if err != nil {
		writeNetworkMonitorError(c, err)
		return
	}
	if device.DeviceType != "firewall" {
		writeNetworkMonitorError(c, asset.ErrNetworkVPNDevice)
		return
	}
	user := rbacservice.GetUserID(c)
	canViewUsers, err := s.auth.HasMenuPermission(ctx, user, asset.NetworkDeviceManagePermission)
	if err != nil {
		writeNetworkMonitorError(c, err)
		return
	}
	canConfigure := false
	if canViewUsers {
		canConfigure, err = s.auth.HasMenuPermission(ctx, user, "credential:bind")
		if err != nil {
			writeNetworkMonitorError(c, err)
			return
		}
	}
	view := gin.H{"status": "disabled", "count": nil, "canViewUsers": canViewUsers, "canConfigure": canConfigure}
	if monitor != nil {
		view["status"] = monitor.Status(time.Now())
		view["lastError"], view["lastSuccessAt"] = monitor.LastError, monitor.LastSuccessAt
		if canConfigure {
			view["settings"] = asset.NetworkVPNInput{Enabled: monitor.Enabled, CredentialID: monitor.CredentialID,
				Port: monitor.Port, Fingerprint: monitor.Fingerprint}
		}
		if monitor.Snapshot != nil {
			view["count"], view["gateways"] = monitor.Snapshot.Count, monitor.Snapshot.Gateways
			view["ipPools"], view["certificate"] = monitor.Snapshot.IPPools, monitor.Snapshot.Certificate
			if canViewUsers {
				view["users"] = monitor.Snapshot.Users
			}
		}
	}
	c.Header("Cache-Control", "no-store")
	response.Success(c, view)
}

func (s *NetworkDeviceMonitorService) ConfigureVPN(c *gin.Context) {
	id, ok := networkDeviceID(c)
	if !ok {
		return
	}
	var input asset.NetworkVPNInput
	if c.ShouldBindJSON(&input) != nil {
		response.ErrorCode(c, http.StatusBadRequest, "VPN 采集配置无效")
		return
	}
	config, err := input.Config()
	if err == nil {
		err = s.repo.ConfigureVPN(c.Request.Context(), id, config)
	}
	if err != nil {
		writeNetworkMonitorError(c, err)
		return
	}
	response.Success(c, nil)
}

func (s *NetworkDeviceMonitorService) VPNTrend(c *gin.Context) {
	id, ok := networkDeviceID(c)
	if !ok {
		return
	}
	duration, step := networkTrendWindow(c.DefaultQuery("range", "1h"))
	if duration == 0 {
		response.ErrorCode(c, http.StatusBadRequest, "无效的时间范围")
		return
	}
	ctx := c.Request.Context()
	_, monitor, err := s.repo.VPN(ctx, id)
	if err != nil {
		writeNetworkMonitorError(c, err)
		return
	}
	type point struct {
		Time  int64    `json:"time"`
		Count *float64 `json:"count"`
	}
	type gatewaySeries struct {
		Name   string  `json:"name"`
		Points []point `json:"points"`
	}
	points := make([]point, 0)
	gateways := make([]gatewaySeries, 0)
	if monitor != nil && monitor.Enabled {
		selector := fmt.Sprintf(`{__name__=~"%s|%s",network_device_id="%d",monitor_generation="%d"}`,
			networkVPNUsersMetric, networkVPNGatewayUsersMetric, id, monitor.Generation)
		end := time.Now().Truncate(time.Minute)
		start := end.Add(-duration)
		series, err := s.queryTrend(ctx, selector, start, end, step)
		if err != nil {
			response.ErrorCode(c, http.StatusServiceUnavailable, "VPN 人数趋势暂不可用")
			return
		}
		var totalSeries []asset.PrometheusMatrixSeries
		var gwSeries []asset.PrometheusMatrixSeries
		for _, stream := range series {
			if stream.Metric["gateway"] != "" {
				gwSeries = append(gwSeries, stream)
			} else {
				totalSeries = append(totalSeries, stream)
			}
		}
		values := networkTrendValues(totalSeries, "")[""]
		for at := start; !at.After(end); at = at.Add(step) {
			points = append(points, point{Time: at.UnixMilli(), Count: values[at.Unix()]})
		}
		gwValues := networkTrendValues(gwSeries, "gateway")
		gwNames := make([]string, 0, len(gwValues))
		for name := range gwValues {
			if name != "" {
				gwNames = append(gwNames, name)
			}
		}
		sort.Strings(gwNames)
		for _, name := range gwNames {
			gwPts := make([]point, 0, len(points))
			vals := gwValues[name]
			for at := start; !at.After(end); at = at.Add(step) {
				gwPts = append(gwPts, point{Time: at.UnixMilli(), Count: vals[at.Unix()]})
			}
			gateways = append(gateways, gatewaySeries{Name: name, Points: gwPts})
		}
	}
	response.Success(c, gin.H{"points": points, "gateways": gateways})
}

func (s *NetworkDeviceMonitorService) DiscardTrend(c *gin.Context) {
	id, ok := networkDeviceID(c)
	if !ok {
		return
	}
	rangeKey := c.DefaultQuery("range", "1h")
	duration, step := networkTrendWindow(rangeKey)
	if duration == 0 {
		response.ErrorCode(c, http.StatusBadRequest, "无效的时间范围")
		return
	}
	ctx := c.Request.Context()
	_, monitor, err := s.repo.VPN(ctx, id)
	if err != nil {
		writeNetworkMonitorError(c, err)
		return
	}
	type discardPoint struct {
		Time              int64    `json:"time"`
		Total             *float64 `json:"total"`
		TTLExceed         *float64 `json:"ttlExceed"`
		ServiceManageDeny *float64 `json:"serviceManageDeny"`
		CAR               *float64 `json:"car"`
		Fragment          *float64 `json:"fragment"`
		SessionLimit      *float64 `json:"sessionLimit"`
		NAT               *float64 `json:"nat"`
		SLB               *float64 `json:"slb"`
		Other             *float64 `json:"other"`
	}
	points := make([]discardPoint, 0)
	if monitor != nil && monitor.Enabled {
		selector := fmt.Sprintf(`%s{network_device_id="%d",monitor_generation="%d"}`, networkSystemDiscardMetric, id, monitor.Generation)
		end := time.Now().Truncate(time.Minute)
		start := end.Add(-duration)
		series, err := s.queryTrend(ctx, selector, start, end, step)
		if err != nil {
			response.ErrorCode(c, http.StatusServiceUnavailable, "系统丢包趋势暂不可用")
			return
		}
		values := networkTrendValues(series, "category")
		for at := start; !at.After(end); at = at.Add(step) {
			ts := at.Unix()
			points = append(points, discardPoint{
				Time:              at.UnixMilli(),
				Total:             values["total"][ts],
				TTLExceed:         values["ttl_exceed"][ts],
				ServiceManageDeny: values["service_manage_deny"][ts],
				CAR:               values["car"][ts],
				Fragment:          values["fragment"][ts],
				SessionLimit:      values["session_limit"][ts],
				NAT:               values["nat"][ts],
				SLB:               values["slb"][ts],
				Other:             values["other"][ts],
			})
		}
	}
	response.Success(c, gin.H{"range": rangeKey, "points": points})
}
