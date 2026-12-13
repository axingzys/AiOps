package service

import (
	"testing"

	"github.com/ydcloud-dy/opshub/plugins/monitor/model"
)

func TestHostAlertRuleWithinScope(t *testing.T) {
	legacyHost := uint(86)
	tests := []struct {
		name  string
		rule  model.HostAlertRule
		scope []uint
		want  bool
	}{
		{name: "administrator can see global rules", want: true},
		{name: "ordinary user cannot see global rules", scope: []uint{86}},
		{name: "empty scope cannot see legacy rule", rule: model.HostAlertRule{HostID: &legacyHost}, scope: []uint{}},
		{name: "legacy target is scoped", rule: model.HostAlertRule{HostID: &legacyHost}, scope: []uint{86}, want: true},
		{name: "one missing target", rule: model.HostAlertRule{HostIDs: []uint{86, 87}}, scope: []uint{86}},
		{name: "all targets granted", rule: model.HostAlertRule{HostIDs: []uint{86, 87}}, scope: []uint{87, 86}, want: true},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			if got := HostAlertRuleWithinScope(&test.rule, test.scope); got != test.want {
				t.Fatalf("got %t, want %t", got, test.want)
			}
		})
	}
}
