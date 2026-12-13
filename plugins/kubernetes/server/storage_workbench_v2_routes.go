package server

import (
	"github.com/gin-gonic/gin"
	"github.com/ydcloud-dy/opshub/plugins/kubernetes/service"
	"gorm.io/gorm"
)

// registerStorageWorkbenchV2Routes registers only the canonical, read-only
// storage workbench surface. Legacy resource routes remain available while the
// frontend and any external consumers migrate to the compact v2 contract.
func registerStorageWorkbenchV2Routes(router *gin.RouterGroup, clusterService *service.ClusterService, db *gorm.DB) {
	handler := NewStorageWorkbenchV2Handler(clusterService, db)
	workbench := router.Group("/clusters/:id/storage")
	{
		workbench.GET("/volumes", handler.GetVolumes)
		workbench.GET("/policies", handler.GetPolicies)
	}
}
