//go:build !windows

package main

import (
	"context"

	assetbiz "github.com/ydcloud-dy/opshub/internal/biz/asset"
)

func collectSelfPerformance(context.Context, *assetbiz.AgentReportRequest, *selfPerformanceState) {}
