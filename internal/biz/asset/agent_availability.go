package asset

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/ydcloud-dy/opshub/pkg/availabilityprobe"
)

// ExecuteAvailabilityProbe uses the existing Agent endpoint selection and
// encrypted access token. The caller must authorize the selected node's host.
func (uc *HostUseCase) ExecuteAvailabilityProbe(ctx context.Context, hostID uint, config availabilityprobe.Config) (availabilityprobe.Result, error) {
	host, e := uc.hostRepo.GetByID(ctx, hostID)
	if e != nil {
		return availabilityprobe.Result{}, errors.New("探测节点主机不存在")
	}
	candidates, token, agent, e := uc.resolveAgentEndpoints(ctx, host)
	if e != nil {
		return availabilityprobe.Result{}, errors.New("探测节点认证不可用")
	}
	if availabilityprobe.NeedsExtendedAgent(config) {
		version := strings.TrimPrefix(host.AgentVersion, "opshub-agent/")
		parts := strings.Split(version, ".")
		supported := false
		if len(parts) >= 3 {
			major, _ := strconv.Atoi(parts[0])
			minor, _ := strconv.Atoi(parts[1])
			patch, _ := strconv.Atoi(parts[2])
			supported = major > 0 || minor > 2 || (minor == 2 && patch >= 12)
		}
		if !supported {
			return availabilityprobe.Result{}, errors.New("此检测配置需要 Agent 0.2.12 或更高版本")
		}
	}
	body, e := json.Marshal(config)
	if e != nil {
		return availabilityprobe.Result{}, e
	}
	client := newAgentSnapshotHTTPClient(time.Duration(config.Timeout+3)*time.Second, 2*time.Second)
	defer client.CloseIdleConnections()
	client.CheckRedirect = func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }
	for _, candidate := range candidates {
		req, e := http.NewRequestWithContext(ctx, http.MethodPost, strings.TrimRight(candidate.Endpoint, "/")+availabilityprobe.Path, bytes.NewReader(body))
		if e != nil {
			continue
		}
		req.Header.Set("Authorization", "Bearer "+token)
		req.Header.Set("Content-Type", "application/json")
		resp, e := client.Do(req)
		if e != nil {
			if ctx.Err() != nil {
				break
			}
			continue
		}
		var result availabilityprobe.Result
		e = json.NewDecoder(io.LimitReader(resp.Body, 1<<20)).Decode(&result)
		resp.Body.Close()
		if resp.StatusCode == http.StatusNotFound {
			return result, errors.New("Agent 需要升级到 0.2.10 或更高版本")
		}
		if resp.StatusCode == http.StatusOK && e == nil && (result.Status == "normal" || result.Status == "abnormal" || result.Status == "unknown") {
			uc.rememberAgentEndpoint(ctx, agent, candidate.Endpoint)
			return result, nil
		}
	}
	return availabilityprobe.Result{}, errors.New("探测节点不可达或版本不支持")
}
