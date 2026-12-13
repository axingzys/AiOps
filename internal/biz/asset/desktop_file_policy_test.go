package asset

import (
	"context"
	"encoding/json"
	"strings"
	"testing"

	"github.com/ydcloud-dy/opshub/internal/conf"
	"gorm.io/gorm"
)

func TestDesktopLaunchHasNoCredentialsOrMappedDrive(t *testing.T) {
	host := &Host{Model: gorm.Model{ID: 2}, Name: "Windows", IP: "192.0.2.2", OSType: "windows", DesktopEnabled: true, DesktopIgnoreCert: true, DesktopCredentialID: 3}
	credentials := &credentialCenterRepoStub{credential: &Credential{Type: "password", Protocol: "rdp", Username: "actual-target-user", Password: "actual-target-password"}}
	uc := NewDesktopSessionUseCase(&capabilityHostRepo{host: host}, credentials, &fakeDesktopSessionRepo{}, conf.DesktopConfig{Enabled: true, Provider: "ironrdp"})
	uc.gateway = &fakeDesktopGateway{}
	uc.gatewayErr = nil
	launch, err := uc.CreateLaunch(context.Background(), 2, 7, "platform-user", "127.0.0.1", nil)
	if err != nil {
		t.Fatal(err)
	}
	encoded, _ := json.Marshal(launch)
	for _, forbidden := range []string{"actual-target-user", "actual-target-password", "launchUrl", "drive-", "guacamole"} {
		if strings.Contains(string(encoded), forbidden) {
			t.Fatalf("launch exposes %s", forbidden)
		}
	}
	if launch.Provider != "ironrdp" || launch.Status != "creating" {
		t.Fatalf("unexpected launch: %+v", launch)
	}
}
