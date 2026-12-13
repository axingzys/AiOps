package asset

import (
	"context"
	"testing"
	"time"

	"github.com/ydcloud-dy/opshub/pkg/agentgateway"
	"gorm.io/gorm"
)

func TestSiteTerminalTicketNeedsTheOfferedGatewayIdentity(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	runtimeHash := "current-identity"
	staleHash := "previous-identity"
	request := &siteTerminalSession{
		ctx: ctx, cancel: cancel, gatewayID: 1, runtimeHash: runtimeHash,
		assignment: agentgateway.Assignment{Action: agentgateway.ActionTerminal, Lease: "terminal-ticket", Deadline: time.Now().Add(time.Minute)},
	}
	sessions := &siteTerminalSessions{}
	if err := sessions.add(request); err != nil {
		t.Fatal(err)
	}
	gateway := &AgentSiteGateway{ID: 1, Enabled: true, RuntimeHash: &runtimeHash}
	if sessions.take(gateway, request.assignment.Lease, agentgateway.ActionTerminal) != nil {
		t.Fatal("terminal attach succeeded before the ticket was offered")
	}
	request.offered = true
	for _, invalid := range []*AgentSiteGateway{
		{ID: 2, Enabled: true, RuntimeHash: &runtimeHash},
		{ID: 1, Enabled: false, RuntimeHash: &runtimeHash},
		{ID: 1, Enabled: true, RuntimeHash: &staleHash},
	} {
		if sessions.take(invalid, request.assignment.Lease, agentgateway.ActionTerminal) != nil {
			t.Fatal("invalid gateway identity obtained the terminal transport")
		}
	}
	request.assignment.Deadline = time.Now().Add(-time.Second)
	if sessions.take(gateway, request.assignment.Lease, agentgateway.ActionTerminal) != nil {
		t.Fatal("expired terminal ticket was accepted")
	}
	request.assignment.Deadline = time.Now().Add(time.Minute)
	if sessions.take(gateway, request.assignment.Lease, agentgateway.ActionRDP) != nil {
		t.Fatal("an SSH ticket was accepted by the RDP endpoint")
	}
	if sessions.take(gateway, request.assignment.Lease, agentgateway.ActionTerminal) != request {
		t.Fatal("the originating gateway could not attach")
	}
	if sessions.take(gateway, request.assignment.Lease, agentgateway.ActionTerminal) != nil {
		t.Fatal("terminal ticket was accepted twice")
	}
	sessions.closeGateway(gateway.ID)
	if ctx.Err() != context.Canceled {
		t.Fatal("disabling a gateway did not close its terminal session")
	}
}

type selfRDPTargetRepo struct {
	AgentSiteGatewayRepo
	self *AgentSiteGateway
}

func (r *selfRDPTargetRepo) ListSelfGateways(context.Context, []uint) ([]AgentSiteGateway, error) {
	if r.self == nil {
		return nil, nil
	}
	return []AgentSiteGateway{*r.self}, nil
}

func TestSelfRDPRequiresTheCurrentGatewayBindingAndTarget(t *testing.T) {
	host := &Host{Model: gorm.Model{ID: 2}, IP: "192.0.2.2", OSType: "windows", DesktopEnabled: true}
	repo := &selfRDPTargetRepo{self: &AgentSiteGateway{ID: 9, Enabled: true, SelfHostID: &host.ID}}
	uc := &AgentUseCase{hostRepo: &capabilityHostRepo{host: host}, siteGatewayRepo: repo}
	request := &siteTerminalSession{
		gatewayID: 9,
		hostID:    host.ID,
		assignment: agentgateway.Assignment{
			Action: agentgateway.ActionRDP,
			Target: agentgateway.Target{Address: host.IP, Port: 3389, OS: "windows"},
		},
	}
	ctx := context.Background()
	if !uc.siteStreamTargetCurrent(ctx, request) {
		t.Fatal("current gateway could not attach to its local desktop")
	}
	host.DesktopPort = 3390
	if uc.siteStreamTargetCurrent(ctx, request) {
		t.Fatal("ticket still valid after the desktop port changed")
	}
	host.DesktopPort = 3389
	repo.self.ID = 10
	if uc.siteStreamTargetCurrent(ctx, request) {
		t.Fatal("previous gateway could attach after reassignment")
	}
	repo.self = nil
	if uc.siteStreamTargetCurrent(ctx, request) {
		t.Fatal("gateway could attach after removing its local host association")
	}
}
