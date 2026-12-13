package asset

import (
	"context"
	"testing"
	"time"

	"gorm.io/gorm"
)

func TestHostConnectionSettingsSurviveCollectionChanges(t *testing.T) {
	host := &Host{
		OSType: OSTypeWindows, SSHUser: "operator", Port: 2222, CredentialID: 11,
		ManagementMode: ManagementModeSSH, ManagementPort: 2222, ManagementCredentialID: 11,
		DesktopEnabled: true, DesktopPort: 3390, DesktopCredentialID: 13,
	}
	uc := &HostUseCase{}
	if port, id := host.WinRMSettings(); port != windowsWinRMPort || id != 0 {
		t.Fatalf("legacy SSH settings must not be used for WinRM: port=%d, credential=%d", port, id)
	}
	if !host.AllowsSSHAccess() {
		t.Fatal("legacy Windows OpenSSH access must remain enabled")
	}
	winRMPort, winRMID := 6598, uint(12)
	req := &HostRequest{
		CollectionMode: ManagementModeAgent, Port: 2222, SSHUser: "operator", CredentialID: 11,
		WinRMPort: &winRMPort, WinRMCredentialID: &winRMID,
		DesktopPort: 3390, DesktopCredentialID: 13,
	}
	uc.applyConnectionConfig(host, req)
	req.WinRMPort, req.WinRMCredentialID = nil, nil
	for _, mode := range []string{ManagementModeNone, ManagementModeWinRM, ManagementModeSSH, ManagementModeAgent} {
		req.CollectionMode = mode
		uc.applyConnectionConfig(host, req)
		if !host.CollectionModeExplicit || host.CollectionMode() != mode {
			t.Fatalf("collection mode = %s, want %s", host.CollectionMode(), mode)
		}
		if host.Port != 2222 || host.SSHCredentialID() != 11 || !host.AllowsSSHAccess() {
			t.Fatal("SSH binding or access changed with the collection mode")
		}
		if port, id := host.WinRMSettings(); port != winRMPort || id != winRMID {
			t.Fatalf("WinRM binding was changed: port=%d, credential=%d", port, id)
		}
		if host.DesktopEnabled || host.DesktopPort != 3390 || host.DesktopCredentialID != 13 {
			t.Fatal("disabling RDP must preserve its settings")
		}
	}
}

func TestAgentRuntimeUsesRegisteredIdentityWithAnyCollectionMode(t *testing.T) {
	now := time.Now()
	host := &Host{
		Model: gorm.Model{ID: 6}, OSType: OSTypeWindows,
		ManagementMode: ManagementModeNone, CollectStatus: CollectStatusNotConfigured,
		AgentID: "installed-agent", AgentLastHeartbeatAt: &now,
	}
	record := &AssetAgent{AgentID: host.AgentID, Status: AgentStatusRunning}
	uc := &AgentUseCase{
		hostRepo: &capabilityHostRepo{host: host}, agentRepo: &capabilityAgentRepo{agent: record},
		signingKey: []byte("test-host-connection-signing-key"),
	}
	token, err := uc.generateAccessToken(host.ID, host.AgentID)
	if err != nil {
		t.Fatal(err)
	}
	if id, err := uc.AuthenticateRuntime(context.Background(), token); err != nil || id != host.ID {
		t.Fatalf("installed Agent should still authenticate: host=%d, err=%v", id, err)
	}
	vo := (&HostUseCase{}).toInfoVO(host)
	if vo.CollectionMode != ManagementModeNone || vo.AgentHeartbeatStatus != AgentHeartbeatStatusFresh ||
		vo.CollectStatus != CollectStatusNotConfigured {
		t.Fatalf("collection=%s, heartbeat=%s, collection status=%s", vo.CollectionMode, vo.AgentHeartbeatStatus, vo.CollectStatus)
	}
	record.Status = AgentStatusUninstalling
	if _, err := uc.AuthenticateRuntime(context.Background(), token); err == nil {
		t.Fatal("an uninstalling Agent must not be authorized for runtime requests")
	}
}
