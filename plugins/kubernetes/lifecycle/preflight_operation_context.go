// Copyright (c) 2026 DYCloud J.
// SPDX-License-Identifier: MIT

package lifecycle

import (
	"context"
	"strings"

	"github.com/ydcloud-dy/opshub/plugins/kubernetes/capability"
)

type preflightOperationContextKey struct{}

type preflightOperationContext struct {
	action      capability.ActionName
	releaseName string
}

func withPreflightOperationContext(ctx context.Context, action capability.ActionName, releaseName string) context.Context {
	return context.WithValue(ctx, preflightOperationContextKey{}, preflightOperationContext{
		action: action, releaseName: strings.TrimSpace(releaseName),
	})
}

func preflightOperationFromContext(ctx context.Context) (preflightOperationContext, bool) {
	value, ok := ctx.Value(preflightOperationContextKey{}).(preflightOperationContext)
	return value, ok && value.action != "" && value.releaseName != ""
}
