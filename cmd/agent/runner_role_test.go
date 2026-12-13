package main

import (
	"context"
	"testing"
)

func TestDedicatedRunnerNeverEntersHostReportLoop(t *testing.T) {
	for _, cfg := range []*agentConfig{
		{Role: "database_runner", AgentID: "ssh:192.0.2.1:22"},
		{ServiceName: "opshub-agent-runner-44", AgentID: "ssh:192.0.2.1:22"},
	} {
		if !dedicatedDatabaseRunner(cfg) {
			t.Fatal("runner role not detected")
		}
		ctx, cancel := context.WithCancel(context.Background())
		cancel()
		// No HTTP client: entering reportOnce would attempt host collection.
		(&agentApp{cfg: cfg}).run(ctx)
	}
	if dedicatedDatabaseRunner(&agentConfig{AgentID: "uuid", HostID: 1}) || dedicatedDatabaseRunner(&agentConfig{AgentID: "ssh:192.0.2.1:22", HostID: 1, Role: "database_runner"}) {
		t.Fatal("normal host reporting disabled")
	}
}
