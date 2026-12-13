// Copyright (c) 2026 DYCloud J.
// SPDX-License-Identifier: MIT

package service

import (
	"testing"

	"github.com/ydcloud-dy/opshub/plugins/kubernetes/capability"
)

func TestLegacyComponentStateFailsClosedForUnknownValues(t *testing.T) {
	tests := []struct {
		status   string
		presence string
		health   capability.HealthStatus
	}{
		{status: "Ready", presence: "Present", health: capability.HealthHealthy},
		{status: "Installing", presence: "Present", health: capability.HealthProgressing},
		{status: "Failed", presence: "Present", health: capability.HealthDegraded},
		{status: "Disabled", presence: "Present", health: capability.HealthSuspended},
		{status: "NotConfigured", presence: "Absent", health: capability.HealthUnknown},
		{status: "future-status", presence: "Unknown", health: capability.HealthUnknown},
	}
	for _, test := range tests {
		presence, health := legacyComponentState(test.status)
		if presence != test.presence || health != test.health {
			t.Fatalf("state %q = %s/%s, want %s/%s", test.status, presence, health, test.presence, test.health)
		}
	}
}
