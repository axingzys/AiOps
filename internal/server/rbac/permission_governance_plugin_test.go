package rbac

import (
	"testing"

	data "github.com/ydcloud-dy/opshub/internal/data/rbac"
)

func TestPermissionGovernanceFiltersDisabledPluginsWhileKeepingCoreMonitorMenus(t *testing.T) {
	enabled := map[string]bool{
		"kubernetes": false,
		"monitor":    false,
		"nginx":      true,
	}
	h := permissionGovernance{
		kubernetesOn:  func() bool { return enabled["kubernetes"] },
		pluginEnabled: func(name string) bool { return enabled[name] },
	}

	cases := []struct {
		code string
		path string
		want bool
	}{
		{code: "_kubernetes", path: "/kubernetes", want: false},
		{code: "kubernetes:cluster:manage", path: "", want: false},
		{code: "_monitor_monitor_domain", path: "/monitor/domain", want: false},
		{code: "_monitor", path: "/monitor", want: true},
		{code: "database_monitoring", path: "/monitor/databases", want: true},
		{code: "network_device_monitoring", path: "/monitor/network-devices", want: true},
		{code: "_nginx_nginx_overview", path: "/nginx/overview", want: true},
		{code: "nginx:source:manage", path: "", want: true},
	}

	for _, tc := range cases {
		got := h.usablePermission(data.MenuPermissionSource{Code: tc.code, Path: tc.path, Visible: 1, Type: 2})
		if got != tc.want {
			t.Fatalf("usablePermission(code=%q, path=%q) = %v, want %v", tc.code, tc.path, got, tc.want)
		}
	}
}
