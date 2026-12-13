package main

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"log"
	"net"
	"net/http"
	"net/http/httputil"
	"net/netip"
	"net/url"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"
	"unicode/utf8"

	assetbiz "github.com/ydcloud-dy/opshub/internal/biz/asset"
	"github.com/ydcloud-dy/opshub/pkg/agentgateway"
	"golang.org/x/crypto/ssh"
)

type gateway struct {
	identity        agentgateway.Identity
	upstream        *url.URL
	transport       *http.Transport
	http            *http.Client
	networks        []netip.Prefix
	hostKey         ssh.HostKeyCallback
	winRMCA         []byte
	localFiles      http.Handler
	selfHostID      atomic.Uint64
	selfProcessOnce sync.Once
	selfProcessGate chan struct{}
}

func (g *gateway) dataHandler() http.Handler {
	proxy := g.proxy(false)
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.EscapedPath() != r.URL.Path ||
			!(r.Method == http.MethodGet && r.URL.Path == "/health") && !agentgateway.IsRelayRoute(r.Method, r.URL.Path) {
			http.NotFound(w, r)
			return
		}
		r.Body = http.MaxBytesReader(w, r.Body, agentgateway.MaxSnapshotBytes)
		proxy.ServeHTTP(w, r)
	})
}

func (g *gateway) proxy(localMetrics bool) *httputil.ReverseProxy {
	return &httputil.ReverseProxy{
		Transport: g.transport,
		Rewrite: func(req *httputil.ProxyRequest) {
			req.SetURL(g.upstream)
			req.Out.Header.Del("X-OpsHub-Base-URL")
			req.Out.Header.Del(agentgateway.RelayTokenHeader)
			req.Out.Header.Del("Cookie")
			req.SetXForwarded()
			if localMetrics || req.In.URL.Path == "/health" {
				req.Out.URL.Path = agentgateway.PublicPath + req.In.URL.Path
				req.Out.URL.RawPath = ""
				req.Out.Header.Set("Authorization", "Bearer "+g.identity.Token)
				return
			}
			req.Out.Header.Set(agentgateway.RelayTokenHeader, g.identity.Token)
		},
		ErrorHandler: func(w http.ResponseWriter, _ *http.Request, _ error) {
			http.Error(w, "无法连接 OpsCenter 上游", http.StatusBadGateway)
		},
		ModifyResponse: func(resp *http.Response) error {
			if resp.StatusCode >= 300 && resp.StatusCode < 400 && resp.Header.Get("Location") != "" {
				return fmt.Errorf("站点请求的上游地址发生跳转")
			}
			return nil
		},
	}
}

func (g *gateway) call(ctx context.Context, method, path string, body, output any) error {
	var payload io.Reader
	if body != nil {
		data, err := json.Marshal(body)
		if err != nil {
			return err
		}
		payload = bytes.NewReader(data)
	}
	endpoint := g.upstream.String() + agentgateway.PublicPath + path
	req, err := http.NewRequestWithContext(ctx, method, endpoint, payload)
	if err != nil {
		return err
	}
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	if g.identity.Token != "" {
		req.Header.Set("Authorization", "Bearer "+g.identity.Token)
	}
	res, err := g.http.Do(req)
	if err != nil {
		return err
	}
	defer res.Body.Close()
	if res.StatusCode != http.StatusOK {
		if path == "/enroll" && res.StatusCode == http.StatusConflict {
			return fmt.Errorf("配置的 siteUrl 与 OpsCenter 的站点记录不一致")
		}
		return fmt.Errorf("OpsCenter %s 返回 HTTP %d", path, res.StatusCode)
	}
	var envelope struct {
		Code int             `json:"code"`
		Data json.RawMessage `json:"data"`
	}
	if err := json.NewDecoder(io.LimitReader(res.Body, 1<<20)).Decode(&envelope); err != nil {
		return fmt.Errorf("读取 OpsCenter %s 响应: %w", path, err)
	}
	if envelope.Code != 0 {
		return fmt.Errorf("OpsCenter %s 拒绝请求，响应码 %d", path, envelope.Code)
	}
	if output != nil && len(envelope.Data) > 0 {
		return json.Unmarshal(envelope.Data, output)
	}
	return nil
}

func (g *gateway) checkCentral(ctx context.Context) error {
	endpoint := g.upstream.String() + agentgateway.PublicPath + "/health"
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, endpoint, nil)
	if err != nil {
		return err
	}
	res, err := g.http.Do(req)
	if err != nil {
		return fmt.Errorf("无法直连平台 %s: %w", endpoint, err)
	}
	defer res.Body.Close()
	var envelope struct {
		Code int `json:"code"`
	}
	if res.StatusCode != http.StatusUnauthorized ||
		json.NewDecoder(io.LimitReader(res.Body, 4096)).Decode(&envelope) != nil ||
		envelope.Code != http.StatusUnauthorized {
		return fmt.Errorf("平台 %s 没有返回站点网关身份校验响应（HTTP %d）", endpoint, res.StatusCode)
	}
	return nil
}

func (g *gateway) poll(ctx context.Context) {
	slots := make(chan struct{}, 4)
	terminalSlots := make(chan struct{}, agentgateway.TerminalSessionLimit)
	fileSlots := make(chan struct{}, agentgateway.FileSessionLimit)
	fileTransfers := make(chan struct{}, 1)
	fileTransport := newSiteFilesHTTPTransport()
	defer fileTransport.CloseIdleConnections()
	ticker := time.NewTicker(2 * time.Second)
	defer ticker.Stop()
	var lastHeartbeat time.Time
	var previousErr string
	var selfCollection selfCollectionSchedule
	for ctx.Err() == nil {
		var err error
		if time.Since(lastHeartbeat) >= 8*time.Second {
			heartbeatCtx, cancel := context.WithTimeout(ctx, 5*time.Second)
			var self agentgateway.SelfCollection
			err = g.call(heartbeatCtx, http.MethodPost, "/heartbeat", agentgateway.Heartbeat{RDP: true, WindowsFiles: true, SelfProcessSnapshot: true, Version: gatewayReleaseVersion}, &self)
			cancel()
			if err == nil {
				lastHeartbeat = time.Now()
				g.selfHostID.Store(uint64(self.HostID))
				selfCollection.start(ctx, g, self, lastHeartbeat)
			}
		}
		if err == nil && len(slots) < cap(slots) {
			var task *agentgateway.Assignment
			claimCtx, cancel := context.WithTimeout(ctx, 6*time.Second)
			claimPath := "/claim"
			query := make(url.Values)
			if len(terminalSlots) < cap(terminalSlots) {
				query.Set("terminal", "1")
				query.Set("rdp", "1")
			}
			if len(fileSlots) < cap(fileSlots) {
				query.Set("files", "1")
			}
			if len(query) != 0 {
				claimPath += "?" + query.Encode()
			}
			err = g.call(claimCtx, http.MethodPost, claimPath, nil, &task)
			cancel()
			if err == nil && task != nil {
				switch task.Action {
				case agentgateway.ActionTerminal, agentgateway.ActionRDP:
					select {
					case terminalSlots <- struct{}{}:
						go func() {
							defer func() { <-terminalSlots }()
							g.serveSiteStream(ctx, task)
						}()
					default:
					}
				case agentgateway.ActionFiles:
					select {
					case fileSlots <- struct{}{}:
						go func() {
							defer func() { <-fileSlots }()
							g.serveSiteFiles(ctx, task, fileTransport, fileTransfers)
						}()
					default:
					}
				default:
					slots <- struct{}{}
					go func() {
						defer func() { <-slots }()
						g.execute(ctx, task)
					}()
				}
			}
		}
		if err != nil && err.Error() != previousErr && ctx.Err() == nil {
			log.Printf("站点任务通道: %v", err)
			previousErr = err.Error()
		} else if err == nil {
			previousErr = ""
		}
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
		}
	}
}

func (g *gateway) execute(ctx context.Context, task *agentgateway.Assignment) {
	result := agentgateway.Result{Lease: task.Lease}
	deadline := task.Deadline.Add(-2 * time.Second)
	if task.Action == agentgateway.ActionSelfProcessSnapshot {
		if task.SiteURL != g.identity.URL || task.HostID == 0 || uint64(task.HostID) != g.selfHostID.Load() {
			result.Error = "本机全量进程任务与当前网关关联资产不匹配"
		} else if time.Now().Before(deadline) {
			taskCtx, cancel := context.WithDeadline(ctx, deadline)
			snapshot, err := g.executeSelfProcessSnapshot(taskCtx)
			cancel()
			if err != nil {
				result.Error = limitError(err.Error())
			} else {
				result.Snapshot = snapshot
			}
		} else {
			result.Error = "本站点任务已超时"
		}
	} else if task.SiteURL != g.identity.URL || !g.allowed(task.Target.Address) || task.Target.Port < 1 || task.Target.Port > 65535 {
		result.Error = "任务地址不在本站点授权网段，或网关配置不匹配"
	} else if time.Now().Before(deadline) {
		taskCtx, cancel := context.WithDeadline(ctx, deadline)
		snapshot, err := assetbiz.ExecuteSiteAssignment(taskCtx, task, g.hostKey, g.winRMCA)
		cancel()
		if err != nil {
			result.Error = limitError(err.Error())
		} else {
			result.Snapshot = snapshot
		}
	} else {
		result.Error = "本站点任务已超时"
	}
	endpoint := "/tasks/" + strconv.FormatUint(uint64(task.ID), 10) + "/result"
	for range 2 {
		reportCtx, cancel := context.WithDeadline(context.WithoutCancel(ctx), task.Deadline)
		err := g.call(reportCtx, http.MethodPost, endpoint, result, nil)
		cancel()
		if err == nil {
			return
		}
		if time.Until(task.Deadline) < time.Second {
			break
		}
	}
	log.Printf("任务 %d 的结果未确认，等待平台核对节点上报", task.ID)
}

func (g *gateway) executeSelfProcessSnapshot(ctx context.Context) (json.RawMessage, error) {
	g.selfProcessOnce.Do(func() { g.selfProcessGate = make(chan struct{}, 1) })
	select {
	case g.selfProcessGate <- struct{}{}:
		defer func() { <-g.selfProcessGate }()
	case <-ctx.Done():
		return nil, fmt.Errorf("网关本机进程采集繁忙")
	}
	snapshot, err := collectSelfFullProcessSnapshot(ctx)
	if err != nil {
		return nil, err
	}
	raw, err := json.Marshal(snapshot)
	if err != nil {
		return nil, fmt.Errorf("编码本机进程快照失败")
	}
	if len(raw) > agentgateway.MaxSnapshotBytes {
		return nil, fmt.Errorf("本机全量进程快照超过传输大小上限")
	}
	return raw, nil
}

func (g *gateway) allowed(address string) bool {
	ip, err := netip.ParseAddr(address)
	if err != nil || ip.Zone() != "" || !ip.IsGlobalUnicast() {
		return false
	}
	for _, network := range g.networks {
		if network.Contains(ip.Unmap()) {
			return true
		}
	}
	return false
}

func (g *gateway) metricsHandler() http.Handler {
	mux := http.NewServeMux()
	proxy := g.proxy(true)
	mux.HandleFunc("POST /metrics/write", proxy.ServeHTTP)
	mux.HandleFunc("GET /metrics/targets", func(w http.ResponseWriter, r *http.Request) {
		var targets []agentgateway.MetricTarget
		if err := g.call(r.Context(), http.MethodGet, "/metrics/targets", nil, &targets); err != nil {
			http.Error(w, "无法加载本站点采集目标", http.StatusBadGateway)
			return
		}
		accepted := make([]agentgateway.MetricTarget, 0, len(targets))
		for _, target := range targets {
			if len(target.Targets) != 1 {
				continue
			}
			address, _, err := net.SplitHostPort(target.Targets[0])
			if err == nil && g.allowed(address) {
				accepted = append(accepted, target)
			}
		}
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(accepted)
	})
	return mux
}

func refuseRedirect(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }

func limitError(message string) string {
	if len(message) <= 500 {
		return message
	}
	for size := 497; size > 0; size-- {
		if utf8.RuneStart(message[size]) {
			return strings.TrimSpace(message[:size]) + "…"
		}
	}
	return "站点网关任务失败"
}
