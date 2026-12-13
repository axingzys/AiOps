package lifecycle

import "testing"

func TestRemovalPolicyDetachNeverMutatesCluster(t *testing.T) {
	plan, err := PlanInstallationRemoval(InstallationRemovalRequest{
		Mode: InstallationRemovalDetach, ReleaseName: "loki", ConfirmedReleaseName: "loki",
	})
	if err != nil {
		t.Fatal(err)
	}
	if plan.ClusterMutation || plan.HelmUninstall || plan.PersistentDataDeletion {
		t.Fatalf("detach gained deletion authority: %+v", plan)
	}
	if !plan.RetainObject(RenderedObject{Kind: "Deployment"}) || !plan.RetainObject(RenderedObject{Kind: "PersistentVolumeClaim"}) {
		t.Fatal("detach must retain every Kubernetes resource")
	}
	retention := DefaultInstallationRetentionPolicy()
	if _, err := PlanInstallationRemoval(InstallationRemovalRequest{
		Mode: InstallationRemovalDetach, ReleaseName: "loki", ConfirmedReleaseName: "loki", Retention: &retention,
	}); err == nil {
		t.Fatal("detach must reject deletion/retention controls")
	}
}

func TestRemovalPolicyNormalUninstallAlwaysUsesConservativeRetention(t *testing.T) {
	plan, err := PlanInstallationRemoval(InstallationRemovalRequest{
		Mode: InstallationRemovalUninstall, ReleaseName: "loki", ConfirmedReleaseName: "loki",
	})
	if err != nil {
		t.Fatal(err)
	}
	if !plan.ClusterMutation || !plan.HelmUninstall || plan.PersistentDataDeletion || plan.Retention != DefaultInstallationRetentionPolicy() {
		t.Fatalf("unsafe normal uninstall plan: %+v", plan)
	}
	for _, object := range []RenderedObject{
		{Kind: "PersistentVolumeClaim"}, {Kind: "CustomResourceDefinition"}, {Kind: "Namespace"},
		{Kind: "ClusterRole", Object: removalObjectAnnotations(map[string]interface{}{AnnotationSharedRBAC: "true"})},
	} {
		if !plan.RetainObject(object) {
			t.Fatalf("normal uninstall would delete retained %s", object.Kind)
		}
	}
	unsafe := DefaultInstallationRetentionPolicy()
	unsafe.PVC = false
	if _, err := PlanInstallationRemoval(InstallationRemovalRequest{
		Mode: InstallationRemovalUninstall, ReleaseName: "loki", ConfirmedReleaseName: "loki", Retention: &unsafe,
	}); err == nil {
		t.Fatal("normal uninstall must not masquerade as PVC purge")
	}
}

func TestRemovalPolicyPurgeRequiresGateAndSecondExactConfirmation(t *testing.T) {
	deletePersistent := InstallationRetentionPolicy{SharedRBAC: true}
	base := InstallationRemovalRequest{
		Mode: InstallationRemovalPurge, ReleaseName: "loki", ConfirmedReleaseName: "loki",
		Retention: &deletePersistent,
	}
	if _, err := PlanInstallationRemoval(base); err == nil {
		t.Fatal("disabled purge gate must fail closed")
	}
	base.PurgeGateEnabled = true
	base.PurgeConfirmation = "purge loki"
	if _, err := PlanInstallationRemoval(base); err == nil {
		t.Fatal("case-insensitive or approximate purge confirmation must be rejected")
	}
	base.PurgeConfirmation = "PURGE loki"
	plan, err := PlanInstallationRemoval(base)
	if err != nil {
		t.Fatal(err)
	}
	if !plan.ClusterMutation || !plan.HelmUninstall || !plan.PersistentDataDeletion {
		t.Fatalf("purge plan did not preserve distinct semantics: %+v", plan)
	}
	if plan.RetainObject(RenderedObject{Kind: "PersistentVolumeClaim"}) ||
		plan.RetainObject(RenderedObject{Kind: "CustomResourceDefinition"}) ||
		plan.RetainObject(RenderedObject{Kind: "Namespace"}) {
		t.Fatal("explicit purge selection was not honored")
	}
	sharedRBAC := RenderedObject{Kind: "RoleBinding", Object: removalObjectAnnotations(map[string]interface{}{AnnotationSharedRBAC: "true"})}
	if !plan.RetainObject(sharedRBAC) {
		t.Fatal("purge must still honor an explicit shared-RBAC retention selection")
	}
}

func TestRemovalPolicyRequiresReleaseNameConfirmationForEveryMode(t *testing.T) {
	for _, mode := range []InstallationRemovalMode{InstallationRemovalDetach, InstallationRemovalUninstall, InstallationRemovalPurge} {
		if _, err := PlanInstallationRemoval(InstallationRemovalRequest{
			Mode: mode, ReleaseName: "loki", ConfirmedReleaseName: "other",
		}); err == nil {
			t.Fatalf("%s accepted a mismatched release confirmation", mode)
		}
	}
}

func removalObjectAnnotations(annotations map[string]interface{}) map[string]interface{} {
	return map[string]interface{}{"metadata": map[string]interface{}{"annotations": annotations}}
}
