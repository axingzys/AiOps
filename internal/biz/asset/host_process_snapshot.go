package asset

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strings"
	"time"

	"github.com/ydcloud-dy/opshub/pkg/agentgateway"
	"github.com/ydcloud-dy/opshub/pkg/agentprocess"
)

const agentProcessSnapshotTimeout = 25 * time.Second

var errProcessSnapshotTooLarge = errors.New("全量进程快照超过传输大小上限")

func (uc *HostUseCase) CollectProcessSnapshot(ctx context.Context, host *Host) (agentprocess.Snapshot, error) {
	if host != nil && host.AgentSiteGatewayID != 0 {
		if uc.siteGateway == nil {
			return agentprocess.Snapshot{}, ErrSiteGatewayOffline
		}
		raw, err := uc.siteGateway.runSiteTask(ctx, host, agentgateway.ActionProcessSnapshot, "")
		if err != nil {
			return agentprocess.Snapshot{}, err
		}
		return decodeProcessSnapshotPayload(raw)
	}
	if host != nil && host.ID != 0 && uc.siteGateway != nil {
		if gateways, err := uc.siteGateway.selfGatewaysByHost(ctx, []uint{host.ID}); err == nil {
			if gateway, ok := gateways[host.ID]; ok {
				raw, err := uc.siteGateway.runSiteSelfProcessSnapshot(ctx, &gateway, host)
				if err != nil {
					return agentprocess.Snapshot{}, err
				}
				return decodeProcessSnapshotPayload(raw)
			}
		}
	}

	ctx, cancel := context.WithTimeout(ctx, agentProcessSnapshotTimeout)
	defer cancel()
	candidates, token, agent, err := uc.resolveAgentEndpoints(ctx, host)
	if err != nil {
		return agentprocess.Snapshot{}, err
	}
	client := newAgentSnapshotHTTPClient(agentProcessSnapshotTimeout, agentSnapshotDialTimeout)
	client.CheckRedirect = func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }
	defer client.CloseIdleConnections()
	for _, candidate := range candidates {
		req, err := http.NewRequestWithContext(ctx, http.MethodPost, strings.TrimRight(candidate.Endpoint, "/")+agentprocess.SnapshotPath, nil)
		if err != nil {
			return agentprocess.Snapshot{}, err
		}
		req.Header.Set("Authorization", "Bearer "+token)
		resp, err := client.Do(req)
		if err != nil {
			if ctx.Err() != nil {
				break
			}
			continue
		}
		result, err := decodeProcessSnapshot(resp, 64<<20)
		if err == nil {
			uc.rememberAgentEndpoint(ctx, agent, candidate.Endpoint)
		}
		return result, err
	}
	return agentprocess.Snapshot{}, fmt.Errorf("无法连接 Agent 全量进程接口")
}

func decodeProcessSnapshot(resp *http.Response, limit int64) (agentprocess.Snapshot, error) {
	defer resp.Body.Close()
	if resp.StatusCode == http.StatusNotFound || resp.StatusCode == http.StatusMethodNotAllowed {
		return agentprocess.Snapshot{}, fmt.Errorf("请升级 Agent 后采集全量进程")
	}
	if resp.StatusCode != http.StatusOK {
		return agentprocess.Snapshot{}, fmt.Errorf("全量进程采集返回 %d", resp.StatusCode)
	}
	raw, err := io.ReadAll(io.LimitReader(resp.Body, limit+1))
	if int64(len(raw)) > limit {
		return agentprocess.Snapshot{}, errProcessSnapshotTooLarge
	}
	if errors.Is(err, context.DeadlineExceeded) {
		return agentprocess.Snapshot{}, fmt.Errorf("等待 Agent 全量进程数据超时")
	}
	if err != nil {
		return agentprocess.Snapshot{}, fmt.Errorf("读取 Agent 全量进程数据失败")
	}
	return decodeProcessSnapshotPayload(raw)
}

func decodeProcessSnapshotPayload(raw []byte) (agentprocess.Snapshot, error) {
	var snapshot agentprocess.Snapshot
	if err := json.Unmarshal(raw, &snapshot); err != nil {
		return agentprocess.Snapshot{}, fmt.Errorf("全量进程采集结果无效")
	}
	if snapshot.Version != agentprocess.SnapshotVersion {
		return agentprocess.Snapshot{}, fmt.Errorf("请升级 Agent 后采集进程实时使用率")
	}
	if !snapshot.Valid(time.Now()) {
		return agentprocess.Snapshot{}, fmt.Errorf("全量进程采集结果无效")
	}
	for i := range snapshot.Items {
		snapshot.Items[i].Command = sanitizeInspectionText(snapshot.Items[i].Command)
	}
	return snapshot, nil
}

func encodeSiteProcessSnapshot(snapshot agentprocess.Snapshot) (json.RawMessage, error) {
	raw, err := json.Marshal(snapshot)
	if err != nil {
		return nil, fmt.Errorf("编码全量进程快照失败")
	}
	if len(raw) > agentgateway.MaxSnapshotBytes {
		return nil, errProcessSnapshotTooLarge
	}
	return raw, nil
}
