// Copyright (c) 2026 DYCloud J.
// SPDX-License-Identifier: MIT

package lifecycle

import (
	"errors"
	"fmt"
	"strings"
)

type InstallationRemovalMode string

const (
	InstallationRemovalDetach    InstallationRemovalMode = "detach"
	InstallationRemovalUninstall InstallationRemovalMode = "uninstall"
	InstallationRemovalPurge     InstallationRemovalMode = "purge"
)

// InstallationRetentionPolicy uses conservative product defaults. A normal
// uninstall cannot turn these flags off; deleting retained data is a distinct
// purge operation with a separate gate and confirmation.
type InstallationRetentionPolicy struct {
	PVC        bool
	CRD        bool
	Namespace  bool
	SharedRBAC bool
}

func DefaultInstallationRetentionPolicy() InstallationRetentionPolicy {
	return InstallationRetentionPolicy{PVC: true, CRD: true, Namespace: true, SharedRBAC: true}
}

type InstallationRemovalRequest struct {
	Mode                 InstallationRemovalMode
	ReleaseName          string
	ConfirmedReleaseName string
	PurgeConfirmation    string
	PurgeGateEnabled     bool
	Retention            *InstallationRetentionPolicy
}

type InstallationRemovalPlan struct {
	Mode                   InstallationRemovalMode
	ClusterMutation        bool
	HelmUninstall          bool
	PersistentDataDeletion bool
	Retention              InstallationRetentionPolicy
}

func PlanInstallationRemoval(request InstallationRemovalRequest) (InstallationRemovalPlan, error) {
	releaseName := strings.TrimSpace(request.ReleaseName)
	if releaseName == "" || request.ConfirmedReleaseName != releaseName {
		return InstallationRemovalPlan{}, errors.New("release name confirmation is required")
	}
	defaults := DefaultInstallationRetentionPolicy()
	switch request.Mode {
	case InstallationRemovalDetach:
		if request.PurgeGateEnabled || request.PurgeConfirmation != "" || request.Retention != nil {
			return InstallationRemovalPlan{}, errors.New("detach cannot carry deletion options")
		}
		return InstallationRemovalPlan{Mode: request.Mode, Retention: defaults}, nil
	case InstallationRemovalUninstall:
		if request.PurgeGateEnabled || request.PurgeConfirmation != "" {
			return InstallationRemovalPlan{}, errors.New("purge controls are not valid for uninstall")
		}
		if request.Retention != nil && *request.Retention != defaults {
			return InstallationRemovalPlan{}, errors.New("normal uninstall must retain PVC, CRD, Namespace and shared RBAC")
		}
		return InstallationRemovalPlan{
			Mode: request.Mode, ClusterMutation: true, HelmUninstall: true, Retention: defaults,
		}, nil
	case InstallationRemovalPurge:
		if !request.PurgeGateEnabled {
			return InstallationRemovalPlan{}, errors.New("persistent data purge is disabled")
		}
		if request.Retention == nil {
			return InstallationRemovalPlan{}, errors.New("purge requires an explicit retention selection")
		}
		expected := "PURGE " + releaseName
		if request.PurgeConfirmation != expected {
			return InstallationRemovalPlan{}, fmt.Errorf("purge requires the exact second confirmation %q", expected)
		}
		return InstallationRemovalPlan{
			Mode: request.Mode, ClusterMutation: true, HelmUninstall: true,
			PersistentDataDeletion: true, Retention: *request.Retention,
		}, nil
	default:
		return InstallationRemovalPlan{}, errors.New("unknown installation removal mode")
	}
}

// RetainObject reports the immutable product policy for a rendered object.
// Detach always retains everything. Unknown ownership is handled separately
// and must never be converted into deletion authority by this helper.
func (plan InstallationRemovalPlan) RetainObject(object RenderedObject) bool {
	if plan.Mode == InstallationRemovalDetach {
		return true
	}
	switch object.Kind {
	case "PersistentVolumeClaim":
		return plan.Retention.PVC
	case "CustomResourceDefinition":
		return plan.Retention.CRD
	case "Namespace":
		return plan.Retention.Namespace
	case "Role", "RoleBinding", "ClusterRole", "ClusterRoleBinding":
		if strings.EqualFold(objectAnnotation(object, AnnotationSharedRBAC), "true") {
			return plan.Retention.SharedRBAC
		}
	}
	return false
}

func objectAnnotation(object RenderedObject, key string) string {
	metadata, ok := object.Object["metadata"].(map[string]interface{})
	if !ok {
		return ""
	}
	annotations, ok := metadata["annotations"].(map[string]interface{})
	if !ok {
		return ""
	}
	value, _ := annotations[key].(string)
	return value
}
