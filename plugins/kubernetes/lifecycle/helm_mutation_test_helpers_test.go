// Copyright (c) 2026 DYCloud J.
// SPDX-License-Identifier: MIT

package lifecycle

import (
	"fmt"
	"strings"
	"testing"

	"github.com/ydcloud-dy/opshub/plugins/kubernetes/capability"
)

func testInstallHelmMutationPlan(t *testing.T, bundle RenderedBundle, namespace, releaseName string) HelmMutationPlan {
	t.Helper()
	targets := make([]HelmMutationTargetEntry, 0, len(bundle.Objects()))
	for _, object := range bundle.Objects() {
		group, resource := testHelmMutationResource(object.APIVersion, object.Kind)
		if resource == "" {
			t.Fatalf("test mutation plan has no mapping for %s/%s", object.APIVersion, object.Kind)
		}
		objectNamespace := object.Namespace
		if objectNamespace == "" && object.Kind != "CustomResourceDefinition" && object.Kind != "Namespace" &&
			object.Kind != "ClusterRole" && object.Kind != "ClusterRoleBinding" {
			objectNamespace = namespace
		}
		targets = append(targets, HelmMutationTargetEntry{
			APIVersion: object.APIVersion, Kind: object.Kind, Group: group, Resource: resource,
			Namespace: objectNamespace, Name: object.Name, Phase: helmMutationTargetPhase(object),
		})
	}
	sortHelmMutationTargets(targets)
	plan := HelmMutationPlan{
		SchemaVersion: helmMutationPlanSchema, Action: capability.ActionInstallationInstall,
		Namespace: namespace, ReleaseName: releaseName, ReleaseStorageState: helmMutationStorageAbsent,
		ReleaseStorageSecretName:   fmt.Sprintf("sh.helm.release.v1.%s.v1", releaseName),
		ReleaseStorageBaselineHash: strings.Repeat("a", 64), Targets: targets,
	}
	var err error
	plan.TargetLiveBaselineHash, err = helmMutationTargetBaselineHash(plan.Targets)
	if err != nil {
		t.Fatal(err)
	}
	plan.LiveRemovalBaselineHash, err = helmMutationLiveBaselineHash(plan.Entries)
	if err != nil {
		t.Fatal(err)
	}
	plan.PlanHash, err = helmMutationPlanHash(plan)
	if err != nil {
		t.Fatal(err)
	}
	if err := ValidateHelmMutationPlan(plan); err != nil {
		t.Fatalf("invalid test Helm mutation plan: %v", err)
	}
	return plan
}

func testEmptyInstallHelmMutationPlan(namespace, releaseName string) (HelmMutationPlan, error) {
	plan := HelmMutationPlan{
		SchemaVersion: helmMutationPlanSchema, Action: capability.ActionInstallationInstall,
		Namespace: namespace, ReleaseName: releaseName, ReleaseStorageState: helmMutationStorageAbsent,
		ReleaseStorageSecretName:   fmt.Sprintf("sh.helm.release.v1.%s.v1", releaseName),
		ReleaseStorageBaselineHash: strings.Repeat("a", 64),
	}
	var err error
	plan.TargetLiveBaselineHash, err = helmMutationTargetBaselineHash(nil)
	if err != nil {
		return HelmMutationPlan{}, err
	}
	plan.LiveRemovalBaselineHash, err = helmMutationLiveBaselineHash(nil)
	if err != nil {
		return HelmMutationPlan{}, err
	}
	plan.PlanHash, err = helmMutationPlanHash(plan)
	return plan, err
}

func sortHelmMutationTargets(targets []HelmMutationTargetEntry) {
	for index := 1; index < len(targets); index++ {
		for current := index; current > 0 && helmMutationTargetKey(targets[current]) < helmMutationTargetKey(targets[current-1]); current-- {
			targets[current], targets[current-1] = targets[current-1], targets[current]
		}
	}
}

func testHelmMutationResource(apiVersion, kind string) (string, string) {
	switch apiVersion + "\x00" + kind {
	case "apps/v1\x00Deployment":
		return "apps", "deployments"
	case "v1\x00ConfigMap":
		return "", "configmaps"
	case "v1\x00Secret":
		return "", "secrets"
	case "v1\x00PersistentVolumeClaim":
		return "", "persistentvolumeclaims"
	case "v1\x00Namespace":
		return "", "namespaces"
	case "apiextensions.k8s.io/v1\x00CustomResourceDefinition":
		return "apiextensions.k8s.io", "customresourcedefinitions"
	case "rbac.authorization.k8s.io/v1\x00ClusterRole":
		return "rbac.authorization.k8s.io", "clusterroles"
	case "rbac.authorization.k8s.io/v1\x00ClusterRoleBinding":
		return "rbac.authorization.k8s.io", "clusterrolebindings"
	default:
		return "", ""
	}
}
