package service

import (
	"testing"

	assetbiz "github.com/ydcloud-dy/opshub/internal/biz/asset"
	"github.com/ydcloud-dy/opshub/plugins/monitor/model"
)

func TestProcessMetricRequiresDedicatedWatchResult(t *testing.T) {
	watch := &model.HostAlertWatchConfig{WatchID: "business_java", Type: "process", NameRegex: "^java$", CmdlineRegex: "twms", MinCount: 48}
	processes := make([]assetbiz.AgentProcessInfo, 20)
	for i := range processes {
		processes[i] = assetbiz.AgentProcessInfo{Name: "other"}
		if i < 6 {
			processes[i] = assetbiz.AgentProcessInfo{Name: "java", Command: "java -jar twms.jar", CPUPercent: 80, MemoryPercent: 70}
		}
	}
	inventory := &assetbiz.AssetHostInventory{TopProcessesJSON: mustHostAlertTestJSON(t, processes)}
	for _, metric := range []string{hostAlertMetricProcessMissing, hostAlertMetricProcessCPUUsage, hostAlertMetricProcessMemoryUsage, hostAlertMetricProcessRestarted} {
		t.Run(metric, func(t *testing.T) {
			rule := &model.HostAlertRule{Metric: metric, Threshold: 48, WatchConfig: watch}
			for _, results := range [][]assetbiz.AgentWatchResult{
				nil,
				{{WatchID: "another_watch", Type: "process", Count: 45}},
				{{WatchID: watch.WatchID, Type: "port", Count: 45}},
				{{WatchID: watch.WatchID, Type: "process", Message: "permission denied"}},
			} {
				inventory.WatchResultsJSON = mustHostAlertTestJSON(t, results)
				if value, _, _, ok := agentWatchHostAlertMetricValue(inventory, rule, watch); ok {
					t.Fatalf("incomplete/error data accepted as %v: %#v", value, results)
				}
			}
		})
	}
	for _, count := range []int{45, 48, 0} {
		inventory.WatchResultsJSON = mustHostAlertTestJSON(t, []assetbiz.AgentWatchResult{{WatchID: watch.WatchID, Type: "process", Count: count, CPUPercent: 12, MemoryPercent: 34}})
		rule := &model.HostAlertRule{Metric: hostAlertMetricProcessMissing, Threshold: 48, WatchConfig: watch}
		value, key, id, ok := agentWatchHostAlertMetricValue(inventory, rule, watch)
		if !ok || value != float64(count) || key != "watch_id" || id != watch.WatchID {
			t.Fatalf("dedicated count=%d: got (%v,%s,%s,%v)", count, value, key, id, ok)
		}
		if hostAlertMetricIsAlerting(rule.Metric, value, rule.Threshold) != (count < 48) {
			t.Fatalf("wrong threshold comparison for count=%d", count)
		}
		for metric, want := range map[string]float64{hostAlertMetricProcessCPUUsage: 12, hostAlertMetricProcessMemoryUsage: 34} {
			rule.Metric = metric
			if value, _, _, ok := agentWatchHostAlertMetricValue(inventory, rule, watch); !ok || value != want {
				t.Fatalf("%s: value=%v available=%v", metric, value, ok)
			}
		}
	}
}

func TestProcessPreviewWatchIdentityAndValidation(t *testing.T) {
	rule := &model.HostAlertRule{Metric: hostAlertMetricProcessMissing, Threshold: 48, WatchConfig: &model.HostAlertWatchConfig{WatchID: "business_java", Type: "process", NameRegex: "^java$", CmdlineRegex: "twms", MinCount: 1}}
	original, err := processPreviewWatch(75, rule)
	if err != nil {
		t.Fatal(err)
	}
	rule.Threshold = 47
	rule.WatchConfig.MinCount = 48
	rule.WatchConfig.WatchID = "manually_changed_id"
	same, _ := processPreviewWatch(75, rule)
	if same.WatchID != original.WatchID || len(original.WatchID) > 64 {
		t.Fatal("changing only threshold or display ID must reuse collection")
	}
	otherHost, _ := processPreviewWatch(76, rule)
	rule.WatchConfig.CmdlineRegex = "another_service"
	otherCommand, _ := processPreviewWatch(75, rule)
	rule.WatchConfig.NameRegex = "^python$"
	otherName, _ := processPreviewWatch(75, rule)
	if otherHost.WatchID == original.WatchID || otherCommand.WatchID == original.WatchID || otherName.WatchID == otherCommand.WatchID {
		t.Fatal("host and matching changes must invalidate collected results")
	}
	if rule.WatchConfig.WatchID != "manually_changed_id" {
		t.Fatal("preview mutated the rule")
	}
	for _, config := range []*model.HostAlertWatchConfig{nil, {Type: "process"}, {Type: "process", NameRegex: "["}, {Type: "process", NameRegex: "java", CmdlineRegex: "["}, {Type: "port", NameRegex: "java"}} {
		rule.WatchConfig = config
		if _, err := processPreviewWatch(75, rule); err == nil {
			t.Fatalf("invalid configuration accepted: %#v", config)
		}
	}
}
