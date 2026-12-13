// Copyright (c) 2026 DYCloud J.
// SPDX-License-Identifier: MIT

package server

import (
	"net/http"

	"github.com/gin-gonic/gin"

	"github.com/ydcloud-dy/opshub/plugins/kubernetes/capability"
)

// CapabilityManagedActionHandler keeps the asynchronous P4 action contract
// addressable without connecting production HTTP traffic to an executor. The
// production router deliberately constructs only this disabled variant; an
// isolated kind composition must replace it before any action can be queued.
type CapabilityManagedActionHandler struct{}

func NewDisabledCapabilityManagedActionHandler() *CapabilityManagedActionHandler {
	return &CapabilityManagedActionHandler{}
}

func (handler *CapabilityManagedActionHandler) SyncRepository(c *gin.Context) {
	handler.reject(c, capability.ActionRepositorySync)
}

func (handler *CapabilityManagedActionHandler) DiscoverIntegration(c *gin.Context) {
	handler.reject(c, capability.ActionIntegrationDiscover)
}

func (handler *CapabilityManagedActionHandler) ObserveComponent(c *gin.Context) {
	handler.reject(c, capability.ActionComponentObserve)
}

func (*CapabilityManagedActionHandler) reject(c *gin.Context, action capability.ActionName) {
	c.Header("Cache-Control", "no-store")
	writeCapabilityV2Error(
		c,
		http.StatusForbidden,
		"MANAGED_WRITES_DISABLED",
		"持久操作仅对隔离 kind 集群的允许目标开放",
		gin.H{"action": action, "managedWrites": false},
	)
}
