package asset

import (
	"context"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"net"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/google/uuid"
	"github.com/gorilla/websocket"
	assetbiz "github.com/ydcloud-dy/opshub/internal/biz/asset"
	"github.com/ydcloud-dy/opshub/internal/conf"
	assetservice "github.com/ydcloud-dy/opshub/internal/service/asset"
	"github.com/ydcloud-dy/opshub/pkg/agentgateway"
)

type terminalIntegrationGatewayRepo struct {
	assetbiz.AgentSiteGatewayRepo
	gateway assetbiz.AgentSiteGateway
}

func (repo *terminalIntegrationGatewayRepo) GetGateway(_ context.Context, id uint) (*assetbiz.AgentSiteGateway, error) {
	if repo.gateway.ID != id {
		return nil, assetbiz.ErrSiteGatewayUnauthorized
	}
	return &repo.gateway, nil
}

func (repo *terminalIntegrationGatewayRepo) AuthenticateGateway(_ context.Context, hash string) (*assetbiz.AgentSiteGateway, error) {
	if *repo.gateway.RuntimeHash != hash {
		return nil, assetbiz.ErrSiteGatewayUnauthorized
	}
	return &repo.gateway, nil
}

func (*terminalIntegrationGatewayRepo) ClaimSiteTask(context.Context, uint, string, time.Time) (*assetbiz.AgentSiteTask, error) {
	return nil, nil
}

func registerTerminalIntegrationGateway(router *gin.Engine, manager *TerminalManager, hosts *terminalMonitorIntegrationHost) string {
	token := base64.RawURLEncoding.EncodeToString([]byte(uuid.NewString()[:32]))
	tokenHash := fmt.Sprintf("%x", sha256.Sum256([]byte(token)))
	now := time.Now()
	repo := &terminalIntegrationGatewayRepo{
		gateway: assetbiz.AgentSiteGateway{
			ID: hosts.host.AgentSiteGatewayID, Name: "fixture-gateway", URL: "https://site.example.test",
			Enabled: true, LastSeenAt: &now, RuntimeHash: &tokenHash,
		},
	}
	useCase := assetbiz.NewAgentUseCase(hosts, nil, nil, nil, nil, nil, "fixture", conf.AgentConfig{}, conf.PrometheusConfig{})
	useCase.SetSiteGatewayRepo(repo)
	manager.openSiteTerminal = useCase.OpenSiteTerminal
	service := assetservice.NewAgentService(useCase, nil, &conf.Config{})
	router.POST(agentgateway.PublicPath+"/claim", service.SiteGatewayClaim)
	router.GET(agentgateway.TerminalPath, service.SiteTerminalAttach)
	return token
}

func attachTerminalIntegrationGateway(t *testing.T, base, token, sshAddress string, host assetbiz.Host) {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	client := &http.Client{Timeout: 2 * time.Second}
	claim := func(capable bool) *agentgateway.Assignment {
		t.Helper()
		url := base + agentgateway.PublicPath + "/claim"
		if capable {
			url += "?terminal=1"
		}
		req, err := http.NewRequestWithContext(ctx, http.MethodPost, url, nil)
		if err != nil {
			t.Fatal(err)
		}
		req.Header.Set("Authorization", "Bearer "+token)
		response, err := client.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		defer response.Body.Close()
		var reply struct {
			Data *agentgateway.Assignment
		}
		if err := json.NewDecoder(response.Body).Decode(&reply); err != nil || response.StatusCode != http.StatusOK {
			t.Fatalf("claim returned HTTP %d: %v", response.StatusCode, err)
		}
		return reply.Data
	}
	if claim(false) != nil {
		t.Fatal("terminal assignment was handed to an older gateway")
	}
	var request *agentgateway.Assignment
	for request = nil; request == nil && ctx.Err() == nil; {
		request = claim(true)
		if request == nil {
			time.Sleep(10 * time.Millisecond)
		}
	}
	if request == nil || request.Action != agentgateway.ActionTerminal ||
		request.Target.Address != host.IP || request.Target.Port != host.Port ||
		request.Target.Username != "" || request.Target.Password != "" || request.Target.Key != "" {
		t.Fatal("terminal assignment failed to use the bound asset without credentials")
	}

	headers := http.Header{
		"Authorization":                   []string{"Bearer " + token},
		agentgateway.TerminalTicketHeader: []string{request.Lease},
	}
	dialer := websocket.Dialer{HandshakeTimeout: 2 * time.Second}
	url := "ws" + strings.TrimPrefix(base, "http") + agentgateway.TerminalPath
	ws, _, err := dialer.DialContext(ctx, url, headers)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { ws.Close() })

	// The fixture's SSH server is reachable through this connector. The
	// platform knows the asset by a separate address reserved for examples.
	stream, err := (&net.Dialer{}).DialContext(ctx, "tcp", sshAddress)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { stream.Close() })
	if err := ws.WriteJSON(agentgateway.TerminalOpenResult{Ready: true}); err != nil {
		t.Fatal(err)
	}
	bridgeCtx, stop := context.WithCancel(context.Background())
	t.Cleanup(stop)
	go agentgateway.BridgeTerminal(bridgeCtx, stream, ws)

	// The same gateway may not attach a second transport to the first ticket.
	second, response, err := dialer.DialContext(ctx, url, headers)
	if second != nil {
		_ = second.Close()
	}
	if response != nil {
		defer response.Body.Close()
	}
	if err == nil || response == nil || response.StatusCode != http.StatusForbidden {
		t.Fatal("terminal ticket can be reused")
	}
}
