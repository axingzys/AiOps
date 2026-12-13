package asset

import (
	"context"
	"errors"
	"fmt"
	"testing"
	"time"

	"github.com/ydcloud-dy/opshub/pkg/agentgateway"
	"gorm.io/gorm"
)

type fileTargetGatewayRepo struct {
	AgentSiteGatewayRepo
	gateway *AgentSiteGateway
}

func (r *fileTargetGatewayRepo) GetGateway(_ context.Context, id uint) (*AgentSiteGateway, error) {
	if r.gateway.ID != id {
		return nil, gorm.ErrRecordNotFound
	}
	return r.gateway, nil
}

func TestSiteFileTicketRequiresTheCurrentGatewayBindingAndPort(t *testing.T) {
	ctx := context.Background()
	now := time.Now()
	hash := "runtime-identity"
	host := &Host{Model: gorm.Model{ID: 5}, IP: "192.0.2.5", OSType: OSTypeWindows, AgentSiteGatewayID: 1}
	gateway := &AgentSiteGateway{ID: 1, Enabled: true, LastSeenAt: &now, RuntimeHash: &hash}
	agent := &AssetAgent{HostID: host.ID, ListenPort: 19101, AccessToken: "encrypted-agent-token"}
	uc := &AgentUseCase{
		hostRepo:        &capabilityHostRepo{host: host},
		siteGatewayRepo: &fileTargetGatewayRepo{gateway: gateway},
		agentRepo:       &capabilityAgentRepo{agent: agent},
	}
	request := &siteTerminalSession{
		gatewayID: gateway.ID, hostID: host.ID, runtimeHash: hash,
		assignment: agentgateway.Assignment{
			Action: agentgateway.ActionFiles,
			Target: agentgateway.Target{Address: host.IP, Port: agent.ListenPort, OS: OSTypeWindows},
		},
	}
	if _, err := uc.OpenSiteFiles(ctx, host, gateway.ID, agent.ListenPort); !errors.Is(err, ErrSiteFilesUnavailable) {
		t.Fatalf("gateway without a file capability returned %v", err)
	}
	uc.SetSiteFileCapability(gateway, true)
	if _, err := uc.OpenSiteFiles(ctx, host, gateway.ID, agent.ListenPort+1); !errors.Is(err, ErrSiteFilesUnavailable) {
		t.Fatalf("unapproved Agent port returned %v", err)
	}
	if !uc.siteStreamTargetCurrent(ctx, request) {
		t.Fatal("current gateway cannot attach to its Windows member")
	}
	agent.ListenPort++
	if uc.siteStreamTargetCurrent(ctx, request) {
		t.Fatal("ticket valid after the member's Agent port changed")
	}
	agent.ListenPort--
	oldIP := host.IP
	host.IP = "192.0.2.20"
	if uc.siteStreamTargetCurrent(ctx, request) {
		t.Fatal("ticket valid after the member's address changed")
	}
	host.IP = oldIP
	host.AgentSiteGatewayID = 2
	if uc.siteStreamTargetCurrent(ctx, request) {
		t.Fatal("ticket valid after the member was moved to a different gateway")
	}
	host.AgentSiteGatewayID = 0
	gateway.SelfHostID = &host.ID
	uc.agentRepo = nil
	request.assignment.Target = agentgateway.Target{OS: OSTypeWindows}
	if !uc.siteStreamTargetCurrent(ctx, request) {
		t.Fatal("current gateway cannot attach to its self asset without an ordinary Agent")
	}
	gateway.SelfHostID = nil
	if uc.siteStreamTargetCurrent(ctx, request) {
		t.Fatal("ticket valid after removing the self association")
	}
}

func TestSiteFileStreamHasItsOwnSlotsAndTicketScope(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	t.Cleanup(cancel)
	gateway := &AgentSiteGateway{ID: 1, Enabled: true, RuntimeHash: new(string)}
	sessions := &siteTerminalSessions{}
	add := func(action string, i int) error {
		return sessions.add(&siteTerminalSession{
			ctx: ctx, cancel: cancel, gatewayID: gateway.ID, runtimeHash: *gateway.RuntimeHash,
			assignment: agentgateway.Assignment{
				Action: action, Lease: fmt.Sprintf("%s-%d", action, i), Deadline: time.Now().Add(time.Minute),
			},
		})
	}
	for i := range agentgateway.TerminalSessionLimit {
		if err := add(agentgateway.ActionRDP, i); err != nil {
			t.Fatal(err)
		}
	}
	for i := range agentgateway.FileSessionLimit {
		if err := add(agentgateway.ActionFiles, i); err != nil {
			t.Fatalf("desktop streams prevented opening file stream %d: %v", i, err)
		}
	}
	if err := add(agentgateway.ActionFiles, agentgateway.FileSessionLimit); err == nil {
		t.Fatal("separate file concurrency limit was bypassed")
	}
	if err := add(agentgateway.ActionTerminal, agentgateway.TerminalSessionLimit); err == nil {
		t.Fatal("desktop and SSH streams no longer share their limit")
	}
	assignment := sessions.claim(gateway, agentgateway.ActionFiles)
	if assignment == nil || assignment.Action != agentgateway.ActionFiles {
		t.Fatal("file claim did not obtain a file assignment")
	}
	if sessions.take(gateway, assignment.Lease, agentgateway.ActionRDP) != nil {
		t.Fatal("file ticket was accepted through the RDP endpoint")
	}
	if sessions.take(gateway, assignment.Lease, agentgateway.ActionFiles) == nil {
		t.Fatal("file endpoint rejected the offered ticket")
	}
	if sessions.take(gateway, assignment.Lease, agentgateway.ActionFiles) != nil {
		t.Fatal("file ticket was accepted twice")
	}
}
