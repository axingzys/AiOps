package system

import (
	"context"
	"encoding/json"
	"testing"

	"github.com/ydcloud-dy/opshub/internal/biz/system"
)

type testLDAPConfigRepo struct {
	system.ConfigRepoInterface
	config system.LDAPConfig
}

func (r testLDAPConfigRepo) GetByKey(_ context.Context, key string) (*system.SysConfig, error) {
	value, err := json.Marshal(r.config)
	return &system.SysConfig{Key: key, Value: string(value)}, err
}

func TestSavedLDAPPasswordCannotFollowChangedBindTarget(t *testing.T) {
	saved := system.LDAPConfig{
		Host: "directory.example", Port: 636, BindDN: "cn=service,dc=example",
		BindPassword: "test-bind-password", UseTLS: true,
	}
	service := NewConfigService(system.NewConfigUseCase(testLDAPConfigRepo{config: saved}, nil), "")
	request := saved
	request.BindPassword = "******"
	if err := service.resolveSavedLDAPPassword(context.Background(), &request); err != nil || request.BindPassword != saved.BindPassword {
		t.Fatalf("saved bind credentials were not available for their original destination: %v", err)
	}

	for _, change := range []func(*system.LDAPConfig){
		func(target *system.LDAPConfig) { target.Host = "other.example" },
		func(target *system.LDAPConfig) { target.Port = 389 },
		func(target *system.LDAPConfig) { target.UseTLS = false },
		func(target *system.LDAPConfig) { target.SkipVerify = true },
		func(target *system.LDAPConfig) { target.BindDN = "cn=other,dc=example" },
	} {
		request = saved
		change(&request)
		request.BindPassword = "******"
		if err := service.resolveSavedLDAPPassword(context.Background(), &request); err == nil || request.BindPassword != "******" {
			t.Error("saved bind credentials followed a changed target")
		}
	}
}
