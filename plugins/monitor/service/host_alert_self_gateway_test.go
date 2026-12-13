package service

import (
	"context"
	"testing"
	"time"

	assetbiz "github.com/ydcloud-dy/opshub/internal/biz/asset"
	"github.com/ydcloud-dy/opshub/plugins/monitor/model"
	"gorm.io/gorm"
)

func TestHostAlertServiceEvaluatesSiteGatewaySelfHostWithoutAgentID(t *testing.T) {
	now := time.Now()
	recent := now.Add(-20 * time.Second)
	selfID := uint(102)
	selfHost := &assetbiz.Host{
		Model:          gorm.Model{ID: selfID},
		Name:           "珠海消防-10.42.188.93",
		IP:             "10.42.188.93",
		ManagementMode: assetbiz.ManagementModeAgent,
		LastCollectAt:  &recent,
		CPUUsage:       25.0,
		DiskUsage:      40.0,
	}
	orphanHost := &assetbiz.Host{
		Model:          gorm.Model{ID: 999},
		Name:           "unregistered-host",
		IP:             "10.0.0.99",
		ManagementMode: assetbiz.ManagementModeAgent,
		LastCollectAt:  &recent,
		CPUUsage:       25.0,
	}

	svc := &HostAlertService{
		agentReportInterval: 60 * time.Second,
		selfGatewayLookup: func(_ context.Context, hostID uint) *assetbiz.AgentSiteGateway {
			if hostID == selfID {
				return &assetbiz.AgentSiteGateway{
					ID:           3,
					Name:         "zhxf-93",
					Enabled:      true,
					LastSeenAt:   &recent,
					SelfHostID:   &selfID,
					SelfReportAt: &recent,
				}
			}
			return nil
		},
	}

	cpuRule := &model.HostAlertRule{
		ID:         1,
		Name:       "CPU 使用率持续偏高",
		Metric:     hostAlertMetricCPUUsage,
		Datasource: hostAlertDefaultDatasource,
		Threshold:  85,
		Enabled:    true,
	}
	cfg := effectiveHostAlertRuleConfig(cpuRule)

	eval, ok := svc.evaluateHostAlertRuleSample(context.Background(), selfHost, cpuRule, cfg, now)
	if !ok {
		t.Fatalf("expected gateway self-host CPU evaluation to succeed, got reason=%q", eval.UnavailableReason)
	}
	if eval.Alerting || eval.CurrentValue != 25.0 {
		t.Fatalf("unexpected CPU evaluation: %+v", eval)
	}

	staleRule := &model.HostAlertRule{
		ID:         2,
		Name:       "上报超时",
		Metric:     hostAlertMetricAgentReportStale,
		Datasource: hostAlertDefaultDatasource,
		Threshold:  180,
		Enabled:    true,
	}
	staleEval, staleOK := svc.evaluateHostAlertRuleSample(context.Background(), selfHost, staleRule, effectiveHostAlertRuleConfig(staleRule), now)
	if !staleOK || staleEval.Alerting || staleEval.CurrentValue > 60 {
		t.Fatalf("expected fresh self-gateway stale evaluation, got ok=%v eval=%+v", staleOK, staleEval)
	}

	orphanEval, orphanOK := svc.evaluateHostAlertRuleSample(context.Background(), orphanHost, cpuRule, cfg, now)
	if orphanOK || orphanEval.UnavailableReason != "未关联 Agent" {
		t.Fatalf("ordinary host without AgentID must still fail with 未关联 Agent, got ok=%v reason=%q", orphanOK, orphanEval.UnavailableReason)
	}
}
