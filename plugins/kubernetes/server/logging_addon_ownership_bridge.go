// Copyright (c) 2026 DYCloud J.
// SPDX-License-Identifier: MIT

package server

import (
	"net/http"

	"github.com/gin-gonic/gin"
	"gorm.io/gorm"

	"github.com/ydcloud-dy/opshub/plugins/kubernetes/model"
)

const legacyLoggingPackageKey = "opshub-logging"

// legacyLoggingOwnershipClaimQuery deliberately resolves ownership through the
// installation's persisted ownership key. Legacy requests do not get to choose
// or synthesize a scope key, which prevents them from bypassing a completed
// ownership handoff by changing request values.
const legacyLoggingOwnershipClaimQuery = `SELECT EXISTS (
	SELECT 1
	FROM k8s_addon_installations AS installation
	INNER JOIN k8s_addon_packages AS package_record ON package_record.id = installation.package_id
	INNER JOIN k8s_addon_engine_ownership AS ownership ON ownership.scope_key = installation.ownership_key
	WHERE installation.cluster_id = ?
		AND package_record.package_key = ?
		AND ownership.owner = ?
		AND ownership.ownership_epoch > 0
) AS claimed_by_new_engine`

// legacyLoggingLifecycleOwnershipBridge protects the remaining legacy route
// surface during the ownership migration. The fallback is currently the stable
// FEATURE_DISABLED response; the guard intentionally has no Kubernetes client
// and fails closed whenever persisted ownership cannot be verified.
func legacyLoggingLifecycleOwnershipBridge(db *gorm.DB, fallback gin.HandlerFunc) gin.HandlerFunc {
	return func(c *gin.Context) {
		clusterID, ok := parseClusterIDParam(c, "id")
		if !ok {
			return
		}
		if db == nil {
			writeLegacyLoggingOwnershipUnavailable(c)
			return
		}

		var claimedByNewEngine bool
		err := db.WithContext(c.Request.Context()).
			Raw(
				legacyLoggingOwnershipClaimQuery,
				uint64(clusterID),
				legacyLoggingPackageKey,
				model.EngineOwnerNew,
			).
			Row().
			Scan(&claimedByNewEngine)
		if err != nil {
			writeLegacyLoggingOwnershipUnavailable(c)
			return
		}
		if claimedByNewEngine {
			c.Header("Cache-Control", "no-store")
			writeCapabilityV2Error(
				c,
				http.StatusConflict,
				"INSTALLATION_MANAGED_BY_NEW_ENGINE",
				"该日志套件已由新生命周期引擎接管",
				gin.H{"packageKey": legacyLoggingPackageKey},
			)
			return
		}
		if fallback == nil {
			writeLegacyLoggingOwnershipUnavailable(c)
			return
		}
		fallback(c)
	}
}

func writeLegacyLoggingOwnershipUnavailable(c *gin.Context) {
	c.Header("Cache-Control", "no-store")
	writeCapabilityV2Error(
		c,
		http.StatusServiceUnavailable,
		"OWNERSHIP_CHECK_UNAVAILABLE",
		"暂时无法验证日志套件的生命周期引擎归属",
		nil,
	)
}
