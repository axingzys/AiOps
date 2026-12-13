package service

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"sort"
	"strings"
	"time"

	"github.com/ydcloud-dy/opshub/plugins/kubernetes/model"
	"helm.sh/helm/v3/pkg/action"
	"helm.sh/helm/v3/pkg/chart"
	"helm.sh/helm/v3/pkg/release"
	authorizationv1 "k8s.io/api/authorization/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/runtime/schema"
	"k8s.io/apimachinery/pkg/types"
	"k8s.io/apimachinery/pkg/util/strategicpatch"
	"k8s.io/apimachinery/pkg/util/validation"
	k8syaml "k8s.io/apimachinery/pkg/util/yaml"
	"k8s.io/client-go/dynamic"
	"k8s.io/client-go/kubernetes"
	"k8s.io/client-go/kubernetes/scheme"
	"k8s.io/client-go/rest"
)

type helmSDKPlanRuntime struct{}

var helmPlannableResources = map[string]string{
	"v1/ConfigMap": "configmaps", "v1/Secret": "secrets", "v1/Service": "services", "v1/ServiceAccount": "serviceaccounts",
	"apps/v1/Deployment": "deployments", "apps/v1/StatefulSet": "statefulsets", "apps/v1/DaemonSet": "daemonsets",
	"batch/v1/Job": "jobs", "batch/v1/CronJob": "cronjobs", "networking.k8s.io/v1/Ingress": "ingresses", "networking.k8s.io/v1/NetworkPolicy": "networkpolicies",
	"autoscaling/v2/HorizontalPodAutoscaler": "horizontalpodautoscalers", "policy/v1/PodDisruptionBudget": "poddisruptionbudgets",
}

func decodeHelmPlanManifest(manifest, namespace, releaseName string) (map[string]*unstructured.Unstructured, string, error) {
	if len(manifest) > 8<<20 {
		return nil, "", ErrHelmChartUnsupported
	}
	objects := map[string]*unstructured.Unstructured{}
	decoder := k8syaml.NewYAMLOrJSONDecoder(strings.NewReader(manifest), 4096)
	for {
		var raw map[string]interface{}
		if err := decoder.Decode(&raw); err != nil {
			if err == io.EOF {
				break
			}
			return nil, "", ErrHelmChartUnsupported
		}
		if len(raw) == 0 {
			continue
		}
		object := &unstructured.Unstructured{Object: raw}
		gv, err := schema.ParseGroupVersion(object.GetAPIVersion())
		resource := helmPlannableResources[object.GetAPIVersion()+"/"+object.GetKind()]
		if err != nil || resource == "" || len(objects) >= 100 || len(validation.IsDNS1123Subdomain(object.GetName())) != 0 || object.GetGenerateName() != "" {
			return nil, "", ErrHelmChartUnsupported
		}
		if object.GetNamespace() == "" {
			object.SetNamespace(namespace)
		}
		if object.GetNamespace() != namespace {
			return nil, "", ErrHelmChartUnsupported
		}
		if resource == "secrets" && strings.HasPrefix(object.GetName(), "sh.helm.release.v1.") {
			// Chart resources must never overlap Helm's release bookkeeping.
			return nil, "", ErrHelmChartUnsupported
		}
		annotations := object.GetAnnotations()
		if annotations == nil {
			annotations = map[string]string{}
		}
		if annotations["helm.sh/hook"] != "" || annotations["helm.sh/resource-policy"] != "" {
			return nil, "", ErrHelmChartUnsupported
		}
		annotations["meta.helm.sh/release-name"], annotations["meta.helm.sh/release-namespace"] = releaseName, namespace
		object.SetAnnotations(annotations)
		labels := object.GetLabels()
		if labels == nil {
			labels = map[string]string{}
		}
		labels["app.kubernetes.io/managed-by"] = "Helm"
		object.SetLabels(labels)
		key := (helmPlanObject{APIGroup: gv.Group, Version: gv.Version, Resource: resource, Namespace: namespace, Name: object.GetName()}).key()
		if _, exists := objects[key]; exists {
			return nil, "", ErrHelmChartUnsupported
		}
		objects[key] = object
	}
	canonical, err := json.Marshal(objects)
	if err != nil {
		return nil, "", ErrHelmChartUnsupported
	}
	return objects, helmContentDigest(canonical), nil
}

func readHelmPlanReleases(ctx context.Context, config *rest.Config, namespace, name string) (map[int]*release.Release, map[int]helmPlanBaseline, error) {
	client, err := kubernetes.NewForConfig(config)
	if err != nil {
		return nil, nil, ErrHelmPlanRejected
	}
	records, err := readHelmStorageRecords(ctx, client, HelmReadonlyQuery{Namespace: namespace, Name: name, Storage: "secrets"})
	if err != nil {
		return nil, nil, err
	}
	releases, baselines := map[int]*release.Release{}, map[int]helmPlanBaseline{}
	decodedTotal := 0
	for _, record := range records {
		metadata, err := decodeHelmReadonlyRecord(record)
		if err != nil || metadata.Name != name || metadata.Namespace != namespace {
			return nil, nil, ErrHelmRecordInvalid
		}
		decodedTotal += metadata.decodedSize
		if decodedTotal > helmReadonlyMaxTotalDecoded {
			return nil, nil, ErrHelmReadLimit
		}
		payload, err := decodeHelmReadonlyPayload(record.encoded)
		if err != nil {
			return nil, nil, ErrHelmRecordInvalid
		}
		var full release.Release
		if json.Unmarshal(payload, &full) != nil || full.Info == nil || full.Chart == nil || full.Chart.Metadata == nil || len(full.Hooks) != 0 {
			return nil, nil, ErrHelmChartUnsupported
		}
		if releases[full.Version] != nil || record.meta.UID == "" || record.meta.ResourceVersion == "" {
			return nil, nil, ErrHelmRecordInvalid
		}
		releases[full.Version] = &full
		baselines[full.Version] = helmPlanBaseline{Revision: full.Version, StorageName: record.meta.Name, UID: string(record.meta.UID), ResourceVersion: record.meta.ResourceVersion}
	}
	return releases, baselines, nil
}

func latestHelmRevision(releases map[int]*release.Release) int {
	latest := 0
	for revision := range releases {
		if revision > latest {
			latest = revision
		}
	}
	return latest
}

func (r helmSDKPlanRuntime) Prepare(ctx context.Context, config *rest.Config, request HelmPlanRequest, archive []byte, values map[string]interface{}) (helmPlanMaterial, HelmChartSummary, error) {
	material := helmPlanMaterial{ChartArchive: archive, Values: values, TimeoutSeconds: request.TimeoutSeconds, TargetRevision: request.TargetRevision, Objects: []helmPlanObject{}}
	guarded := helmReadOnlyConfig(ctx, config, request.Namespace)
	releases, baselines, err := readHelmPlanReleases(ctx, guarded, request.Namespace, request.ReleaseName)
	if err != nil {
		return material, HelmChartSummary{}, err
	}
	latest := latestHelmRevision(releases)
	if request.Action == "install" && latest != 0 || request.Action != "install" && latest == 0 {
		return material, HelmChartSummary{}, ErrHelmPlanRejected
	}
	if latest > 0 {
		if releases[latest].Info.Status != release.StatusDeployed {
			return material, HelmChartSummary{}, errors.New("当前 Release 不是稳定部署状态，请先核实并处理现有状态")
		}
		material.Baseline = baselines[latest]
		material.PreviousManifest = releases[latest].Manifest
	}
	var planned *release.Release
	if request.Action == "rollback" {
		planned = releases[request.TargetRevision]
		if planned == nil || request.TargetRevision >= latest {
			return material, HelmChartSummary{}, ErrHelmPlanRejected
		}
		if actionCheckChartDependencies(planned.Chart) != nil {
			return material, HelmChartSummary{}, ErrHelmChartUnsupported
		}
		material.RollbackBaseline = baselines[request.TargetRevision]
		material.ChartArchive, _ = json.Marshal(planned.Chart)
		material.Values = planned.Config
	} else {
		loaded, err := loadControlledHelmChart(archive)
		if err != nil {
			return material, HelmChartSummary{}, err
		}
		configuration, err := helmActionConfiguration(guarded, request.Namespace)
		if err != nil {
			return material, HelmChartSummary{}, ErrHelmPlanRejected
		}
		if request.Action == "install" {
			install := action.NewInstall(configuration)
			install.ReleaseName, install.Namespace, install.DryRun, install.DryRunOption, install.SkipCRDs = request.ReleaseName, request.Namespace, true, "server", true
			planned, err = install.RunWithContext(ctx, loaded, values)
		} else {
			upgrade := action.NewUpgrade(configuration)
			upgrade.Namespace, upgrade.DryRun, upgrade.DryRunOption, upgrade.ResetValues, upgrade.MaxHistory = request.Namespace, true, "server", true, 0
			planned, err = upgrade.RunWithContext(ctx, request.ReleaseName, loaded, values)
		}
		if err != nil {
			return material, HelmChartSummary{}, errors.New("Helm 渲染或当前资源检查失败；为保护敏感数据未返回模板原始错误")
		}
		if len(planned.Hooks) != 0 {
			return material, HelmChartSummary{}, ErrHelmChartUnsupported
		}
	}
	material.ChartDigest = helmContentDigest(material.ChartArchive)
	material.Manifest = planned.Manifest
	desired, manifestDigest, err := decodeHelmPlanManifest(material.Manifest, request.Namespace, request.ReleaseName)
	if err != nil {
		return material, HelmChartSummary{}, err
	}
	material.ManifestDigest = manifestDigest
	previous, _, err := decodeHelmPlanManifest(material.PreviousManifest, request.Namespace, request.ReleaseName)
	if err != nil {
		return material, HelmChartSummary{}, err
	}
	material.Objects, err = preflightHelmObjects(ctx, guarded, desired, previous, request.Namespace, request.ReleaseName)
	if err != nil {
		return material, HelmChartSummary{}, err
	}
	if err := r.Authorize(ctx, guarded, request.Namespace, material); err != nil {
		return material, HelmChartSummary{}, err
	}
	chart := HelmChartSummary{Name: helmDisplayMetadata(planned.Chart.Metadata.Name), Version: helmDisplayMetadata(planned.Chart.Metadata.Version), AppVersion: helmDisplayMetadata(planned.Chart.Metadata.AppVersion)}
	return material, chart, nil
}

func preflightHelmObjects(ctx context.Context, config *rest.Config, desired, previous map[string]*unstructured.Unstructured, namespace, name string) ([]helmPlanObject, error) {
	client, err := dynamic.NewForConfig(config)
	if err != nil {
		return nil, ErrHelmPlanRejected
	}
	keys := map[string]bool{}
	for key := range desired {
		keys[key] = true
	}
	for key := range previous {
		keys[key] = true
	}
	ordered := []string{}
	for key := range keys {
		ordered = append(ordered, key)
	}
	sort.Strings(ordered)
	objects := []helmPlanObject{}
	for _, key := range ordered {
		object := desired[key]
		if object == nil {
			object = previous[key]
		}
		gv, _ := schema.ParseGroupVersion(object.GetAPIVersion())
		resource := helmPlannableResources[object.GetAPIVersion()+"/"+object.GetKind()]
		target := helmPlanObject{APIGroup: gv.Group, Version: gv.Version, Resource: resource, Kind: object.GetKind(), Namespace: namespace, Name: object.GetName(), Change: "create"}
		api := client.Resource(schema.GroupVersionResource{Group: gv.Group, Version: gv.Version, Resource: resource}).Namespace(namespace)
		live, err := api.Get(ctx, object.GetName(), metav1.GetOptions{})
		if err != nil && !apierrors.IsNotFound(err) {
			return nil, errors.New("预检查无法读取待变更资源，请检查读取权限")
		}
		if err == nil {
			if live.GetAnnotations()["meta.helm.sh/release-name"] != name || live.GetAnnotations()["meta.helm.sh/release-namespace"] != namespace || live.GetLabels()["app.kubernetes.io/managed-by"] != "Helm" {
				return nil, errors.New("资源已存在且不属于目标 Release，拒绝接管")
			}
			for _, key := range []string{"argocd.argoproj.io/instance", "kustomize.toolkit.fluxcd.io/name", "helm.toolkit.fluxcd.io/name"} {
				if live.GetLabels()[key] != "" || live.GetAnnotations()[key] != "" {
					return nil, errors.New("资源存在 GitOps 管理标识，请通过原交付来源变更")
				}
			}
			target.Exists, target.UID, target.ResourceVersion, target.Change = true, string(live.GetUID()), live.GetResourceVersion(), "update"
		}
		if desired[key] == nil {
			if !target.Exists {
				continue
			}
			target.Change = "delete"
			uid, rv := types.UID(target.UID), target.ResourceVersion
			err = api.Delete(ctx, target.Name, metav1.DeleteOptions{DryRun: []string{metav1.DryRunAll}, Preconditions: &metav1.Preconditions{UID: &uid, ResourceVersion: &rv}})
		} else {
			input := object.DeepCopy()
			if target.Exists {
				// Match Helm's three-way strategic patch semantics: fields allocated
				// by the API (for example Service clusterIP) must survive an upgrade.
				old := previous[key]
				if old == nil {
					old = live
				}
				var patch []byte
				patch, err = helmPreflightPatch(old, input, live)
				if err == nil {
					_, err = api.Patch(ctx, target.Name, types.StrategicMergePatchType, patch, metav1.PatchOptions{DryRun: []string{metav1.DryRunAll}})
				}
			} else {
				_, err = api.Create(ctx, input, metav1.CreateOptions{DryRun: []string{metav1.DryRunAll}})
			}
		}
		if err != nil {
			return nil, errors.New("资源服务端 dry-run 未通过，请检查权限、配置及准入约束")
		}
		objects = append(objects, target)
	}
	return objects, nil
}

func helmPreflightPatch(previous, desired, live *unstructured.Unstructured) ([]byte, error) {
	oldJSON, _ := json.Marshal(previous.Object)
	newJSON, _ := json.Marshal(desired.Object)
	liveJSON, _ := json.Marshal(live.Object)
	typed, err := scheme.Scheme.New(desired.GroupVersionKind())
	if err != nil {
		return nil, err
	}
	metadata, err := strategicpatch.NewPatchMetaFromStruct(typed)
	if err != nil {
		return nil, err
	}
	patch, err := strategicpatch.CreateThreeWayMergePatch(oldJSON, newJSON, liveJSON, metadata, true)
	if err != nil {
		return nil, err
	}
	var object map[string]interface{}
	if err := json.Unmarshal(patch, &object); err != nil {
		return nil, err
	}
	meta, _ := object["metadata"].(map[string]interface{})
	if meta == nil {
		meta = map[string]interface{}{}
		object["metadata"] = meta
	}
	meta["uid"], meta["resourceVersion"] = string(live.GetUID()), live.GetResourceVersion()
	return json.Marshal(object)
}

func (helmSDKPlanRuntime) Authorize(ctx context.Context, config *rest.Config, namespace string, material helmPlanMaterial) error {
	client, err := kubernetes.NewForConfig(config)
	if err != nil {
		return ErrClusterAccessDenied
	}
	checks := map[string]authorizationv1.ResourceAttributes{}
	add := func(group, resource, name, verb string) {
		attr := authorizationv1.ResourceAttributes{Namespace: namespace, Group: group, Resource: resource, Name: name, Verb: verb}
		checks[group+"/"+resource+"/"+name+"/"+verb] = attr
	}
	for _, verb := range []string{"get", "list", "create", "update"} {
		add("", "secrets", "", verb)
	}
	for _, object := range material.Objects {
		add(object.APIGroup, object.Resource, object.Name, "get")
		if object.Kind == "Deployment" && object.Change != "delete" {
			add("apps", "replicasets", "", "list")
		}
		switch object.Change {
		case "create":
			add(object.APIGroup, object.Resource, "", "create")
		case "update":
			add(object.APIGroup, object.Resource, object.Name, "patch")
			add(object.APIGroup, object.Resource, object.Name, "update")
		case "delete":
			add(object.APIGroup, object.Resource, object.Name, "delete")
		}
	}
	for _, attributes := range checks {
		review, err := client.AuthorizationV1().SelfSubjectAccessReviews().Create(ctx, &authorizationv1.SelfSubjectAccessReview{Spec: authorizationv1.SelfSubjectAccessReviewSpec{ResourceAttributes: &attributes}}, metav1.CreateOptions{})
		if err != nil || !review.Status.Allowed || review.Status.Denied || review.Status.EvaluationError != "" {
			return ErrClusterAccessDenied
		}
	}
	return nil
}

func (helmSDKPlanRuntime) Recheck(ctx context.Context, config *rest.Config, plan *model.HelmReleasePlan, material helmPlanMaterial) error {
	releases, baselines, err := readHelmPlanReleases(ctx, config, plan.Namespace, plan.ReleaseName)
	if err != nil {
		return err
	}
	latest := latestHelmRevision(releases)
	if latest != material.Baseline.Revision || latest > 0 && baselines[latest] != material.Baseline {
		return ErrHelmPlanRejected
	}
	if plan.Action == "rollback" && baselines[material.TargetRevision] != material.RollbackBaseline {
		return ErrHelmPlanRejected
	}
	client, err := dynamic.NewForConfig(config)
	if err != nil {
		return ErrHelmPlanRejected
	}
	for _, object := range material.Objects {
		live, err := client.Resource(schema.GroupVersionResource{Group: object.APIGroup, Version: object.Version, Resource: object.Resource}).Namespace(object.Namespace).Get(ctx, object.Name, metav1.GetOptions{})
		if !object.Exists && apierrors.IsNotFound(err) {
			continue
		}
		if err != nil || !object.Exists || string(live.GetUID()) != object.UID || live.GetResourceVersion() != object.ResourceVersion {
			return ErrHelmPlanRejected
		}
	}
	return nil
}

type helmPlanPostRenderer struct{ namespace, name, digest string }

func (r helmPlanPostRenderer) Run(input *bytes.Buffer) (*bytes.Buffer, error) {
	_, digest, err := decodeHelmPlanManifest(input.String(), r.namespace, r.name)
	if err != nil || digest != r.digest {
		return nil, ErrHelmPlanRejected
	}
	return input, nil
}

func (r helmSDKPlanRuntime) Execute(ctx context.Context, config *rest.Config, plan *model.HelmReleasePlan, material helmPlanMaterial, check func(context.Context) error) (json.RawMessage, error) {
	ctx, cancel := context.WithTimeout(ctx, time.Duration(material.TimeoutSeconds)*time.Second)
	defer cancel()
	guard := newHelmPlanTransportGuard(ctx, plan, material, check)
	guarded := helmGuardedExecutionConfig(config, guard)
	configuration, err := helmActionConfiguration(guarded, plan.Namespace)
	if err != nil {
		return nil, ResourceOperationSafeFailure("helm_configuration", "无法准备用户 Helm 客户端，未执行变更")
	}
	var loaded *chart.Chart
	if plan.Action != "rollback" {
		loaded, err = loadControlledHelmChart(material.ChartArchive)
		if err != nil {
			return nil, ResourceOperationSafeFailure("helm_chart_invalid", "加密 Chart 材料校验失败，未执行变更")
		}
	}
	if err := check(ctx); err != nil {
		return nil, ResourceOperationSafeFailure("helm_guard_rejected", "任务执行前授权或租约已失效，未执行变更")
	}
	switch plan.Action {
	case "install":
		install := action.NewInstall(configuration)
		install.ReleaseName, install.Namespace = plan.ReleaseName, plan.Namespace
		install.DisableHooks, install.SkipCRDs, install.Wait, install.WaitForJobs = true, true, true, true
		install.Timeout = time.Duration(material.TimeoutSeconds) * time.Second
		install.PostRenderer = helmPlanPostRenderer{plan.Namespace, plan.ReleaseName, material.ManifestDigest}
		_, err = install.RunWithContext(ctx, loaded, material.Values)
	case "upgrade":
		upgrade := action.NewUpgrade(configuration)
		upgrade.Namespace, upgrade.DisableHooks, upgrade.ResetValues, upgrade.Wait, upgrade.WaitForJobs, upgrade.MaxHistory = plan.Namespace, true, true, true, true, 0
		upgrade.Timeout = time.Duration(material.TimeoutSeconds) * time.Second
		upgrade.PostRenderer = helmPlanPostRenderer{plan.Namespace, plan.ReleaseName, material.ManifestDigest}
		_, err = upgrade.RunWithContext(ctx, plan.ReleaseName, loaded, material.Values)
	case "rollback":
		rollback := action.NewRollback(configuration)
		rollback.Version, rollback.DisableHooks, rollback.Wait, rollback.WaitForJobs, rollback.MaxHistory = material.TargetRevision, true, true, true, 0
		rollback.Timeout = time.Duration(material.TimeoutSeconds) * time.Second
		err = rollback.Run(plan.ReleaseName)
	default:
		return nil, ResourceOperationSafeFailure("helm_action_invalid", "不支持的 Helm 操作")
	}
	if err != nil || guard.failedRequest() {
		if !guard.attemptedMutation() {
			return nil, ResourceOperationSafeFailure("helm_precommit_failed", "Helm 在首个写请求前停止，未提交变更；请重新生成计划")
		}
		return nil, errors.New("Helm 变更未完成或结果待核实；请检查集群状态，任务不会自动回滚或重试")
	}
	return json.Marshal(map[string]interface{}{"action": plan.Action, "namespace": plan.Namespace, "releaseName": plan.ReleaseName, "revision": material.Baseline.Revision + 1, "status": "deployed", "readiness": "helm_wait_passed"})
}
