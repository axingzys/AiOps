package service

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/ydcloud-dy/opshub/plugins/kubernetes/model"
	corev1 "k8s.io/api/core/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/fields"
	"k8s.io/apimachinery/pkg/runtime/schema"
	"k8s.io/apimachinery/pkg/util/validation"
	"k8s.io/client-go/discovery"
	"k8s.io/client-go/kubernetes"
	"k8s.io/client-go/metadata"
	"k8s.io/client-go/rest"
)

const applicationEventPageSize = int64(100)
const applicationEventMaxPages = 5
const applicationEventMaxItems = 100

type applicationKubernetesClients struct {
	discovery discovery.DiscoveryInterface
	metadata  metadata.Interface
	typed     kubernetes.Interface
}
type applicationKubernetesResolver struct {
	resolveConfig func(context.Context, uint, uint) (*rest.Config, error)
	clients       func(*rest.Config) (applicationKubernetesClients, error)
}

func NewApplicationKubernetesResolver(clusters *ClusterService) ApplicationKubernetesResolver {
	return &applicationKubernetesResolver{resolveConfig: clusters.GetRESTConfigForUser, clients: func(config *rest.Config) (applicationKubernetesClients, error) {
		typed, err := kubernetes.NewForConfig(config)
		if err != nil {
			return applicationKubernetesClients{}, err
		}
		meta, err := metadata.NewForConfig(config)
		if err != nil {
			return applicationKubernetesClients{}, err
		}
		return applicationKubernetesClients{typed.Discovery(), meta, typed}, nil
	}}
}

type applicationEvidenceReadTransport struct {
	base http.RoundTripper
	ctx  context.Context
}

type applicationEvidenceResponseBody struct {
	io.ReadCloser
	cancel context.CancelFunc
	stop   func() bool
}

func (body applicationEvidenceResponseBody) Close() error {
	defer body.cancel()
	defer body.stop()
	return body.ReadCloser.Close()
}

func (t applicationEvidenceReadTransport) RoundTrip(request *http.Request) (*http.Response, error) {
	if request.Method != http.MethodGet && request.Method != http.MethodHead {
		return nil, ErrClusterAccessDenied
	}
	if err := t.ctx.Err(); err != nil {
		return nil, err
	}
	// Discovery does not accept a context. Tie its request to collection while
	// preserving net/http's existing per-request timeout and cancellation.
	ctx, cancel := context.WithCancel(request.Context())
	stop := context.AfterFunc(t.ctx, cancel)
	response, err := t.base.RoundTrip(request.Clone(ctx))
	if err != nil {
		stop()
		cancel()
		return nil, err
	}
	response.Body = applicationEvidenceResponseBody{response.Body, cancel, stop}
	return response, nil
}

func (r *applicationKubernetesResolver) currentClients(ctx context.Context, actor uint, ref model.ResourceRef) (applicationKubernetesClients, error) {
	config, err := r.resolveConfig(ctx, ref.ClusterID, actor)
	if err != nil {
		return applicationKubernetesClients{}, err
	}
	config = rest.CopyConfig(config)
	config.Timeout = 8 * time.Second
	previous := config.WrapTransport
	config.WrapTransport = func(base http.RoundTripper) http.RoundTripper {
		if previous != nil {
			base = previous(base)
		}
		return applicationEvidenceReadTransport{base, ctx}
	}
	return r.clients(config)
}

func validApplicationResourceRef(ref model.ResourceRef) bool {
	return ref.ClusterID > 0 && ref.UID != "" && len(ref.UID) <= 128 && !strings.ContainsAny(ref.UID, "\x00\r\n") && ref.Version != "" && len(validation.IsDNS1123Label(ref.Version)) == 0 && ref.Resource != "" && len(validation.IsDNS1123Subdomain(ref.Resource)) == 0 && !strings.Contains(ref.Resource, "/") && ref.Kind != "" && len(ref.Kind) <= 128 && helmManifestKindPattern.MatchString(ref.Kind) && (ref.APIGroup == "" || len(validation.IsDNS1123Subdomain(ref.APIGroup)) == 0) && len(validation.IsDNS1123Subdomain(ref.Name)) == 0 && (ref.Namespace == "" || len(validation.IsDNS1123Label(ref.Namespace)) == 0)
}

func applicationResolutionStatus(err error) string {
	if errors.Is(err, ErrClusterAccessDenied) || apierrors.IsForbidden(err) || apierrors.IsUnauthorized(err) {
		return "forbidden"
	}
	if apierrors.IsNotFound(err) {
		return "missing"
	}
	return "unavailable"
}

func resolveApplicationResource(ctx context.Context, clients applicationKubernetesClients, ref model.ResourceRef) model.ApplicationResourceResolution {
	result := model.ApplicationResourceResolution{Status: "unavailable", VerifiedAt: time.Now().UTC()}
	gv := schema.GroupVersion{Group: ref.APIGroup, Version: ref.Version}
	discovered, err := clients.discovery.ServerResourcesForGroupVersion(gv.String())
	if err != nil {
		result.Status = applicationResolutionStatus(err)
		return result
	}
	var matched *metav1.APIResource
	for i := range discovered.APIResources {
		resource := &discovered.APIResources[i]
		if resource.Name == ref.Resource {
			matched = resource
			break
		}
	}
	if matched == nil {
		result.Status = "missing"
		return result
	}
	if matched.Kind != ref.Kind || matched.Namespaced != (ref.Namespace != "") {
		result.Status = "stale"
		return result
	}
	canGet := false
	for _, verb := range matched.Verbs {
		if verb == "get" {
			canGet = true
		}
	}
	if !canGet {
		return result
	}
	resource := clients.metadata.Resource(schema.GroupVersionResource{Group: ref.APIGroup, Version: ref.Version, Resource: ref.Resource})
	var object *metav1.PartialObjectMetadata
	if matched.Namespaced {
		object, err = resource.Namespace(ref.Namespace).Get(ctx, ref.Name, metav1.GetOptions{})
	} else {
		object, err = resource.Get(ctx, ref.Name, metav1.GetOptions{})
	}
	if err != nil {
		result.Status = applicationResolutionStatus(err)
		return result
	}
	if string(object.UID) != ref.UID || object.Name != ref.Name || object.Namespace != ref.Namespace {
		result.Status = "stale"
		return result
	}
	ref.ResourceVersion = object.ResourceVersion
	result.Ref, result.Status, result.DisplayName = ref, "ready", ref.Kind+" "+ref.Name
	return result
}

func (r *applicationKubernetesResolver) Resolve(ctx context.Context, actor uint, ref model.ResourceRef) (model.ApplicationResourceResolution, error) {
	if actor == 0 || !validApplicationResourceRef(ref) {
		return model.ApplicationResourceResolution{Status: "unavailable", VerifiedAt: time.Now().UTC()}, nil
	}
	clients, err := r.currentClients(ctx, actor, ref)
	if err != nil {
		return model.ApplicationResourceResolution{Status: applicationResolutionStatus(err), VerifiedAt: time.Now().UTC()}, nil
	}
	return resolveApplicationResource(ctx, clients, ref), nil
}

func emptyApplicationEvidence(source, status, warning string, at time.Time) model.EvidenceSourceResult {
	return model.EvidenceSourceResult{Source: source, Status: status, Items: []model.EvidenceItem{}, CollectedAt: at, WarningCode: warning}
}

func applicationKubernetesResourceLink(ref model.ResourceRef) *model.EvidenceLink {
	// Only expose routes the resource explorer can actually locate. The exact
	// Event object's identity is retained separately in SourceRef.
	switch ref.Kind {
	case "Pod", "Deployment", "StatefulSet", "DaemonSet", "Job", "CronJob", "Service", "Ingress":
		return &model.EvidenceLink{Path: "/kubernetes/explorer", Query: map[string]string{"view": "search", "clusterIds": strconv.FormatUint(uint64(ref.ClusterID), 10), "namespace": ref.Namespace, "kinds": ref.Kind, "q": ref.Name, "uid": ref.UID, "apiGroup": ref.APIGroup, "version": ref.Version, "resource": ref.Resource}}
	default:
		return nil
	}
}

func (r *applicationKubernetesResolver) Evidence(ctx context.Context, actor uint, ref model.ResourceRef, window model.EvidenceWindow) ([]model.EvidenceSourceResult, error) {
	at := time.Now().UTC()
	unavailable := func(status, warning string) []model.EvidenceSourceResult {
		return []model.EvidenceSourceResult{emptyApplicationEvidence("kubernetes.events", status, warning, at), emptyApplicationEvidence("kubernetes.observations", status, warning, at)}
	}
	if window.From.IsZero() || window.To.IsZero() || !window.To.After(window.From) || window.To.Sub(window.From) > 24*time.Hour {
		return unavailable("unavailable", "invalid_time_window"), nil
	}
	resolved, err := r.Resolve(ctx, actor, ref)
	if err != nil || resolved.Status != "ready" {
		status := "unavailable"
		if resolved.Status == "forbidden" {
			status = "forbidden"
		}
		return unavailable(status, "target_not_currently_accessible"), nil
	}
	clients, err := r.currentClients(ctx, actor, ref)
	if err != nil {
		return unavailable(applicationEvidenceErrorStatus(err), "current_authorization_failed"), nil
	}
	ownedTargets := discoverControlledWorkloadTargets(ctx, clients.typed, ref)
	events := applicationKubernetesEventsWithOwned(ctx, clients.typed, ref, ownedTargets, window, at)
	observations := applicationKubernetesObservations(ctx, clients.typed, ref, at)
	// Identity and active-principal checks apply again before publishing already
	// collected data. A replacement or revoked binding never reuses old evidence.
	final, err := r.Resolve(ctx, actor, ref)
	if err != nil || final.Status != "ready" {
		status := "unavailable"
		if final.Status == "forbidden" {
			status = "forbidden"
		}
		return unavailable(status, "target_changed_during_collection"), nil
	}
	return []model.EvidenceSourceResult{events, observations}, nil
}

func applicationEvidenceErrorStatus(err error) string {
	if errors.Is(err, ErrClusterAccessDenied) || apierrors.IsForbidden(err) || apierrors.IsUnauthorized(err) {
		return "forbidden"
	}
	return "unavailable"
}

var applicationKnownEventReasons = map[string]bool{
	"Scheduled": true, "Pulled": true, "Pulling": true, "Created": true, "Started": true,
	"Killing": true, "BackOff": true, "CrashLoopBackOff": true, "ErrImagePull": true, "ImagePullBackOff": true,
	"Failed": true, "FailedScheduling": true, "Unhealthy": true, "ProbeWarning": true, "StartupProbeFailed": true,
	"FailedMount": true, "FailedAttachVolume": true, "SuccessfulCreate": true, "ScalingReplicaSet": true,
	"NodeNotReady": true, "NodeReady": true, "NetworkNotReady": true, "Evicted": true,
	"OOMKilling": true, "OOMKilled": true, "Preempting": true, "FailedCreate": true, "FailedDelete": true,
	"FailedSync": true, "FailedKillPod": true, "FailedPostStartHook": true, "FailedPreStopHook": true,
	"ExceedGracePeriod": true, "ProvisioningFailed": true, "FailedValidation": true, "SyncLoadBalancerFailed": true,
}

var applicationKnownContainerReasons = map[string]bool{
	"CrashLoopBackOff": true, "ImagePullBackOff": true, "ErrImagePull": true,
	"CreateContainerConfigError": true, "CreateContainerError": true, "InvalidImageName": true,
	"RunContainerError": true, "OOMKilled": true, "ContainerCannotRun": true,
	"DeadlineExceeded": true, "Evicted": true, "Error": true, "Completed": true,
}

type applicationOwnedTarget struct {
	APIGroup  string
	Resource  string
	Kind      string
	Namespace string
	Name      string
	UID       string
}

func isPenetratingWorkloadRef(ref model.ResourceRef) bool {
	if ref.Namespace == "" || ref.UID == "" {
		return false
	}
	if ref.APIGroup == "apps" && ref.Version == "v1" {
		return (ref.Resource == "deployments" && ref.Kind == "Deployment") ||
			(ref.Resource == "statefulsets" && ref.Kind == "StatefulSet") ||
			(ref.Resource == "daemonsets" && ref.Kind == "DaemonSet")
	}
	if ref.APIGroup == "batch" && ref.Version == "v1" {
		return ref.Resource == "jobs" && ref.Kind == "Job"
	}
	return false
}

func hasVerifiedOwnerUID(owners []metav1.OwnerReference, allowed map[string]string) bool {
	for _, owner := range owners {
		if expectedKind, ok := allowed[string(owner.UID)]; ok && (expectedKind == "" || owner.Kind == expectedKind) {
			return true
		}
	}
	return false
}

func discoverControlledWorkloadTargets(ctx context.Context, client kubernetes.Interface, ref model.ResourceRef) map[string]applicationOwnedTarget {
	if !isPenetratingWorkloadRef(ref) {
		return nil
	}
	ownerUIDs := map[string]string{ref.UID: ref.Kind}
	owned := map[string]applicationOwnedTarget{}

	switch ref.Kind {
	case "Deployment":
		dep, err := client.AppsV1().Deployments(ref.Namespace).Get(ctx, ref.Name, metav1.GetOptions{})
		if err != nil || string(dep.UID) != ref.UID {
			return nil
		}
		if rsList, err := client.AppsV1().ReplicaSets(ref.Namespace).List(ctx, metav1.ListOptions{Limit: 200}); err == nil {
			for i := range rsList.Items {
				rs := &rsList.Items[i]
				if rs.UID == "" || len(validation.IsDNS1123Subdomain(rs.Name)) != 0 {
					continue
				}
				if hasVerifiedOwnerUID(rs.OwnerReferences, map[string]string{ref.UID: "Deployment"}) {
					uid := string(rs.UID)
					ownerUIDs[uid] = "ReplicaSet"
					owned[uid] = applicationOwnedTarget{APIGroup: "apps", Resource: "replicasets", Kind: "ReplicaSet", Namespace: rs.Namespace, Name: rs.Name, UID: uid}
				}
			}
		}
	case "StatefulSet":
		sts, err := client.AppsV1().StatefulSets(ref.Namespace).Get(ctx, ref.Name, metav1.GetOptions{})
		if err != nil || string(sts.UID) != ref.UID {
			return nil
		}
	case "DaemonSet":
		ds, err := client.AppsV1().DaemonSets(ref.Namespace).Get(ctx, ref.Name, metav1.GetOptions{})
		if err != nil || string(ds.UID) != ref.UID {
			return nil
		}
	case "Job":
		job, err := client.BatchV1().Jobs(ref.Namespace).Get(ctx, ref.Name, metav1.GetOptions{})
		if err != nil || string(job.UID) != ref.UID {
			return nil
		}
	}

	if podList, err := client.CoreV1().Pods(ref.Namespace).List(ctx, metav1.ListOptions{Limit: 200}); err == nil {
		for i := range podList.Items {
			pod := &podList.Items[i]
			if pod.UID == "" || len(validation.IsDNS1123Subdomain(pod.Name)) != 0 {
				continue
			}
			if hasVerifiedOwnerUID(pod.OwnerReferences, ownerUIDs) {
				uid := string(pod.UID)
				owned[uid] = applicationOwnedTarget{APIGroup: "", Resource: "pods", Kind: "Pod", Namespace: pod.Namespace, Name: pod.Name, UID: uid}
			}
		}
	}
	if len(owned) == 0 {
		return nil
	}
	return owned
}

// EventTime is producer-reported time; ReceivedAt is the Kubernetes Event
// object's creation timestamp, never the OpsHub query timestamp. CollectedAt
// records this retrieval. Events are retained/aggregated by Kubernetes and are
// not a complete historical log of every occurrence.
func applicationEventTimestamp(event *corev1.Event) (*time.Time, *time.Time, string) {
	var occurred, received *time.Time
	basis := "source_time_unknown"
	if !event.CreationTimestamp.IsZero() {
		value := event.CreationTimestamp.Time.UTC()
		received = &value
	}
	var source time.Time
	switch {
	case event.Series != nil && !event.Series.LastObservedTime.IsZero():
		source, basis = event.Series.LastObservedTime.Time, "event_series_last_observed"
	case !event.LastTimestamp.IsZero():
		source, basis = event.LastTimestamp.Time, "event_last_timestamp"
	case !event.EventTime.IsZero():
		source, basis = event.EventTime.Time, "event_time"
	case !event.FirstTimestamp.IsZero():
		source, basis = event.FirstTimestamp.Time, "event_first_timestamp"
	case received != nil:
		basis = "k8s_event_object_created"
	}
	if !source.IsZero() {
		value := source.UTC()
		occurred = &value
	}
	return occurred, received, basis
}

func applicationKubernetesEvents(ctx context.Context, client kubernetes.Interface, ref model.ResourceRef, window model.EvidenceWindow, at time.Time) model.EvidenceSourceResult {
	return applicationKubernetesEventsWithOwned(ctx, client, ref, nil, window, at)
}

func applicationKubernetesEventsWithOwned(ctx context.Context, client kubernetes.Interface, ref model.ResourceRef, owned map[string]applicationOwnedTarget, window model.EvidenceWindow, at time.Time) model.EvidenceSourceResult {
	result := emptyApplicationEvidence("kubernetes.events", "empty", "kubernetes_event_retention_is_not_complete_history", at)
	selector := fields.AndSelectors(fields.OneTermEqualSelector("involvedObject.uid", ref.UID), fields.OneTermEqualSelector("involvedObject.namespace", ref.Namespace)).String()
	if len(owned) > 0 && ref.Namespace != "" {
		selector = fields.OneTermEqualSelector("involvedObject.namespace", ref.Namespace).String()
	}
	options := metav1.ListOptions{FieldSelector: selector, Limit: applicationEventPageSize}
	seen := map[string]bool{}
	seenContinue := map[string]bool{}
	for page := 0; page < applicationEventMaxPages; page++ {
		events, err := client.CoreV1().Events(ref.Namespace).List(ctx, options)
		if err != nil {
			return emptyApplicationEvidence(result.Source, applicationEvidenceErrorStatus(err), "events_not_currently_accessible", at)
		}
		for _, event := range events.Items {
			involved := event.InvolvedObject
			eventGV, versionErr := schema.ParseGroupVersion(involved.APIVersion)
			if versionErr != nil || (ref.Namespace != "" && event.Namespace != ref.Namespace) || event.UID == "" {
				continue
			}
			// Served API versions can change while UID remains stable (for
			// example a CRD conversion). Match its group, not the historical version.
			isSelf := string(involved.UID) == ref.UID && involved.Namespace == ref.Namespace && involved.Name == ref.Name && involved.Kind == ref.Kind && eventGV.Group == ref.APIGroup
			var childTarget *applicationOwnedTarget
			if !isSelf && len(owned) > 0 {
				if candidate, ok := owned[string(involved.UID)]; ok && involved.Namespace == candidate.Namespace && involved.Name == candidate.Name && involved.Kind == candidate.Kind && eventGV.Group == candidate.APIGroup {
					c := candidate
					childTarget = &c
				}
			}
			if !isSelf && childTarget == nil {
				continue
			}
			identity := string(event.UID)
			if seen[identity] {
				continue
			}
			seen[identity] = true
			occurred, received, basis := applicationEventTimestamp(&event)
			effective := occurred
			if effective == nil {
				effective = received
			}
			if effective == nil || effective.Before(window.From) || effective.After(window.To) {
				continue
			}
			if len(result.Items) >= applicationEventMaxItems {
				result.Truncated = true
				break
			}
			suffix := ""
			itemLink := applicationKubernetesResourceLink(ref)
			if childTarget != nil {
				suffix = fmt.Sprintf("（%s %s）", childTarget.Kind, childTarget.Name)
				if childTarget.Kind == "Pod" {
					itemLink = applicationKubernetesResourceLink(model.ResourceRef{
						ClusterID: ref.ClusterID, APIGroup: "", Version: "v1", Resource: "pods",
						Kind: "Pod", Namespace: childTarget.Namespace, Name: childTarget.Name, UID: childTarget.UID,
					})
				}
			}
			title := "其他 Kubernetes 事件（正文隐藏）" + suffix
			if applicationKnownEventReasons[event.Reason] {
				title = "Kubernetes 事件：" + event.Reason + suffix
			}
			severity, status := "info", "reported"
			if event.Type == corev1.EventTypeWarning {
				severity = "warning"
			} else if event.Type != corev1.EventTypeNormal {
				severity = "unknown"
			}
			sourceRef := model.ResourceRef{ClusterID: ref.ClusterID, Version: "v1", Resource: "events", Kind: "Event", Namespace: event.Namespace, Name: event.Name, UID: string(event.UID), ResourceVersion: event.ResourceVersion}
			result.Items = append(result.Items, model.EvidenceItem{ID: "k8s-event-" + helmContentDigest([]byte(ref.Key()+"/"+identity)), Source: result.Source, Kind: "KubernetesEvent", Title: title, Status: status, Severity: severity, EventTime: occurred, ReceivedAt: received, CollectedAt: at, TimeBasis: basis, SourceRef: &sourceRef, Link: itemLink})
		}
		if result.Truncated {
			break
		}
		if events.Continue == "" {
			break
		}
		if page == applicationEventMaxPages-1 || seenContinue[events.Continue] {
			result.Truncated = true
			break
		}
		seenContinue[events.Continue] = true
		options.Continue = events.Continue
	}
	// Re-probe this source's list permission after collection. A user may retain
	// Pod get while losing Events list during the same request.
	if _, err := client.CoreV1().Events(ref.Namespace).List(ctx, metav1.ListOptions{FieldSelector: selector, Limit: 1}); err != nil {
		return emptyApplicationEvidence(result.Source, applicationEvidenceErrorStatus(err), "events_authorization_changed", at)
	}
	if len(result.Items) > 0 {
		result.Status = "available"
	}
	result.CollectedAt = time.Now().UTC()
	for i := range result.Items {
		result.Items[i].CollectedAt = result.CollectedAt
	}
	if result.Truncated {
		result.WarningCode = "events_collection_truncated"
	}
	sort.SliceStable(result.Items, func(i, j int) bool {
		timeOf := func(item model.EvidenceItem) time.Time {
			if item.EventTime != nil {
				return *item.EventTime
			}
			if item.ReceivedAt != nil {
				return *item.ReceivedAt
			}
			return item.CollectedAt
		}
		return timeOf(result.Items[i]).Before(timeOf(result.Items[j]))
	})
	return result
}

func summarizePodContainerAnomalies(pod *corev1.Pod) (restarts int64, ready bool, reasons []string) {
	ready = pod.Status.Phase == corev1.PodRunning
	for _, cond := range pod.Status.Conditions {
		if cond.Type == corev1.PodReady {
			ready = cond.Status == corev1.ConditionTrue
			break
		}
	}
	seenReason := map[string]bool{}
	addReason := func(r string) {
		if r != "" && !seenReason[r] {
			seenReason[r] = true
			reasons = append(reasons, r)
		}
	}
	for _, statuses := range [][]corev1.ContainerStatus{pod.Status.ContainerStatuses, pod.Status.InitContainerStatuses, pod.Status.EphemeralContainerStatuses} {
		for _, cs := range statuses {
			if cs.RestartCount > 0 {
				restarts += int64(cs.RestartCount)
			}
			if cs.State.Waiting != nil && applicationKnownContainerReasons[cs.State.Waiting.Reason] {
				addReason(cs.State.Waiting.Reason)
			}
			if cs.State.Terminated != nil && cs.State.Terminated.ExitCode != 0 {
				if applicationKnownContainerReasons[cs.State.Terminated.Reason] {
					addReason(fmt.Sprintf("%s(Exit=%d)", cs.State.Terminated.Reason, cs.State.Terminated.ExitCode))
				} else {
					addReason(fmt.Sprintf("Exit=%d", cs.State.Terminated.ExitCode))
				}
			}
			if cs.LastTerminationState.Terminated != nil && cs.LastTerminationState.Terminated.ExitCode != 0 {
				if applicationKnownContainerReasons[cs.LastTerminationState.Terminated.Reason] {
					addReason(fmt.Sprintf("上次退出:%s(Exit=%d)", cs.LastTerminationState.Terminated.Reason, cs.LastTerminationState.Terminated.ExitCode))
				} else {
					addReason(fmt.Sprintf("上次退出:Exit=%d", cs.LastTerminationState.Terminated.ExitCode))
				}
			}
		}
	}
	return restarts, ready, reasons
}

func appendControlledPodsObservations(
	ctx context.Context,
	client kubernetes.Interface,
	ref model.ResourceRef,
	ownerUIDs map[string]string,
	at time.Time,
	appendItem func(idSuffix, kind, title, severity string, link *model.EvidenceLink),
) {
	podList, err := client.CoreV1().Pods(ref.Namespace).List(ctx, metav1.ListOptions{Limit: 200})
	if err != nil {
		return
	}
	totalPods, readyPods, abnormalPods := 0, 0, 0
	var totalRestarts int64
	type podIssue struct {
		name     string
		uid      string
		phase    string
		restarts int64
		reasons  []string
	}
	var issues []podIssue
	for i := range podList.Items {
		pod := &podList.Items[i]
		if pod.UID == "" || len(validation.IsDNS1123Subdomain(pod.Name)) != 0 || !hasVerifiedOwnerUID(pod.OwnerReferences, ownerUIDs) {
			continue
		}
		totalPods++
		restarts, ready, reasons := summarizePodContainerAnomalies(pod)
		totalRestarts += restarts
		succeededJobPod := ref.Kind == "Job" && pod.Status.Phase == corev1.PodSucceeded
		if ready || succeededJobPod {
			readyPods++
		} else {
			abnormalPods++
		}
		if (!ready && !succeededJobPod) || len(reasons) > 0 || restarts > 0 {
			phase := string(pod.Status.Phase)
			switch pod.Status.Phase {
			case corev1.PodPending, corev1.PodRunning, corev1.PodSucceeded, corev1.PodFailed, corev1.PodUnknown:
			default:
				phase = "Unknown"
			}
			issues = append(issues, podIssue{name: pod.Name, uid: string(pod.UID), phase: phase, restarts: restarts, reasons: reasons})
		}
	}
	if totalPods == 0 {
		return
	}
	summarySeverity := "info"
	if abnormalPods > 0 || totalRestarts > 0 {
		summarySeverity = "warning"
	}
	appendItem(
		"ControlledPodsSummary",
		"ControlledPodsObservation",
		fmt.Sprintf("受控 Pod 观测：共 %d 个 Pod，就绪 %d，未就绪 %d，累计重启 %d 次（当前观测）", totalPods, readyPods, abnormalPods, totalRestarts),
		summarySeverity,
		applicationKubernetesResourceLink(ref),
	)
	sort.SliceStable(issues, func(i, j int) bool {
		if len(issues[i].reasons) != len(issues[j].reasons) {
			return len(issues[i].reasons) > len(issues[j].reasons)
		}
		if issues[i].restarts != issues[j].restarts {
			return issues[i].restarts > issues[j].restarts
		}
		return issues[i].name < issues[j].name
	})
	limit := len(issues)
	if limit > 5 {
		limit = 5
	}
	for i := 0; i < limit; i++ {
		issue := issues[i]
		detail := fmt.Sprintf("阶段 %s，累计重启 %d 次", issue.phase, issue.restarts)
		if len(issue.reasons) > 0 {
			detail = fmt.Sprintf("阶段 %s，异常 %s，累计重启 %d 次", issue.phase, strings.Join(issue.reasons, " / "), issue.restarts)
		}
		podLink := applicationKubernetesResourceLink(model.ResourceRef{
			ClusterID: ref.ClusterID, APIGroup: "", Version: "v1", Resource: "pods",
			Kind: "Pod", Namespace: ref.Namespace, Name: issue.name, UID: issue.uid,
		})
		appendItem(
			"PodIssue:"+issue.uid,
			"PodAnomalyObservation",
			fmt.Sprintf("受控 Pod %s：%s（当前观测）", issue.name, detail),
			"warning",
			podLink,
		)
	}
}

func applicationKubernetesObservations(ctx context.Context, client kubernetes.Interface, ref model.ResourceRef, at time.Time) model.EvidenceSourceResult {
	result := emptyApplicationEvidence("kubernetes.observations", "empty", "current_observation_not_historical", at)
	appendObservationWithLink := func(idSuffix, kind, title, severity string, link *model.EvidenceLink) {
		result.Items = append(result.Items, model.EvidenceItem{ID: "k8s-observation-" + helmContentDigest([]byte(ref.Key()+"/"+idSuffix)), Source: result.Source, Kind: kind, Title: title, Status: "observed", Severity: severity, CollectedAt: at, TimeBasis: "collected_at", Link: link})
	}
	appendObservation := func(kind, title, severity string) {
		appendObservationWithLink(kind, kind, title, severity, applicationKubernetesResourceLink(ref))
	}
	switch {
	case ref.APIGroup == "" && ref.Version == "v1" && ref.Resource == "pods" && ref.Kind == "Pod":
		pod, err := client.CoreV1().Pods(ref.Namespace).Get(ctx, ref.Name, metav1.GetOptions{})
		if err != nil {
			return emptyApplicationEvidence(result.Source, applicationEvidenceErrorStatus(err), "observation_not_currently_accessible", at)
		}
		if string(pod.UID) != ref.UID {
			return emptyApplicationEvidence(result.Source, "unavailable", "target_identity_changed", at)
		}
		at = time.Now().UTC()
		result.CollectedAt = at
		restarts, _, reasons := summarizePodContainerAnomalies(pod)
		severity := "info"
		if restarts > 0 {
			severity = "warning"
		}
		appendObservation("PodRestartObservation", fmt.Sprintf("Pod 累计重启 %d 次（当前观测，不代表所选窗口内次数）", restarts), severity)
		if len(reasons) > 0 {
			appendObservation("PodContainerAnomalyObservation", fmt.Sprintf("容器异常状态：%s（当前观测）", strings.Join(reasons, " / ")), "warning")
		}
	case ref.APIGroup == "apps" && ref.Version == "v1" && ref.Resource == "deployments" && ref.Kind == "Deployment" && ref.Namespace != "":
		dep, err := client.AppsV1().Deployments(ref.Namespace).Get(ctx, ref.Name, metav1.GetOptions{})
		if err != nil {
			return emptyApplicationEvidence(result.Source, applicationEvidenceErrorStatus(err), "observation_not_currently_accessible", at)
		}
		if string(dep.UID) != ref.UID {
			return emptyApplicationEvidence(result.Source, "unavailable", "target_identity_changed", at)
		}
		at = time.Now().UTC()
		result.CollectedAt = at
		desired := int32(1)
		if dep.Spec.Replicas != nil {
			desired = *dep.Spec.Replicas
		}
		severity := "info"
		if dep.Status.ReadyReplicas < desired || dep.Status.UnavailableReplicas > 0 {
			severity = "warning"
		}
		appendObservation("DeploymentReplicaObservation", fmt.Sprintf("Deployment 副本状态：就绪 %d/%d，可用 %d，不可用 %d（当前观测）", dep.Status.ReadyReplicas, desired, dep.Status.AvailableReplicas, dep.Status.UnavailableReplicas), severity)
		ownerUIDs := map[string]string{ref.UID: "Deployment"}
		if rsList, err := client.AppsV1().ReplicaSets(ref.Namespace).List(ctx, metav1.ListOptions{Limit: 200}); err == nil {
			for i := range rsList.Items {
				rs := &rsList.Items[i]
				if rs.UID != "" && hasVerifiedOwnerUID(rs.OwnerReferences, map[string]string{ref.UID: "Deployment"}) {
					ownerUIDs[string(rs.UID)] = "ReplicaSet"
				}
			}
		}
		appendControlledPodsObservations(ctx, client, ref, ownerUIDs, at, appendObservationWithLink)
	case ref.APIGroup == "apps" && ref.Version == "v1" && ref.Resource == "statefulsets" && ref.Kind == "StatefulSet" && ref.Namespace != "":
		sts, err := client.AppsV1().StatefulSets(ref.Namespace).Get(ctx, ref.Name, metav1.GetOptions{})
		if err != nil {
			return emptyApplicationEvidence(result.Source, applicationEvidenceErrorStatus(err), "observation_not_currently_accessible", at)
		}
		if string(sts.UID) != ref.UID {
			return emptyApplicationEvidence(result.Source, "unavailable", "target_identity_changed", at)
		}
		at = time.Now().UTC()
		result.CollectedAt = at
		desired := int32(1)
		if sts.Spec.Replicas != nil {
			desired = *sts.Spec.Replicas
		}
		severity := "info"
		if sts.Status.ReadyReplicas < desired {
			severity = "warning"
		}
		appendObservation("StatefulSetReplicaObservation", fmt.Sprintf("StatefulSet 副本状态：就绪 %d/%d，当前 %d（当前观测）", sts.Status.ReadyReplicas, desired, sts.Status.CurrentReplicas), severity)
		appendControlledPodsObservations(ctx, client, ref, map[string]string{ref.UID: "StatefulSet"}, at, appendObservationWithLink)
	case ref.APIGroup == "apps" && ref.Version == "v1" && ref.Resource == "daemonsets" && ref.Kind == "DaemonSet" && ref.Namespace != "":
		ds, err := client.AppsV1().DaemonSets(ref.Namespace).Get(ctx, ref.Name, metav1.GetOptions{})
		if err != nil {
			return emptyApplicationEvidence(result.Source, applicationEvidenceErrorStatus(err), "observation_not_currently_accessible", at)
		}
		if string(ds.UID) != ref.UID {
			return emptyApplicationEvidence(result.Source, "unavailable", "target_identity_changed", at)
		}
		at = time.Now().UTC()
		result.CollectedAt = at
		severity := "info"
		if ds.Status.NumberReady < ds.Status.DesiredNumberScheduled || ds.Status.NumberUnavailable > 0 {
			severity = "warning"
		}
		appendObservation("DaemonSetReplicaObservation", fmt.Sprintf("DaemonSet 调度状态：就绪 %d/%d，不可用 %d（当前观测）", ds.Status.NumberReady, ds.Status.DesiredNumberScheduled, ds.Status.NumberUnavailable), severity)
		appendControlledPodsObservations(ctx, client, ref, map[string]string{ref.UID: "DaemonSet"}, at, appendObservationWithLink)
	case ref.APIGroup == "batch" && ref.Version == "v1" && ref.Resource == "jobs" && ref.Kind == "Job" && ref.Namespace != "":
		job, err := client.BatchV1().Jobs(ref.Namespace).Get(ctx, ref.Name, metav1.GetOptions{})
		if err != nil {
			return emptyApplicationEvidence(result.Source, applicationEvidenceErrorStatus(err), "observation_not_currently_accessible", at)
		}
		if string(job.UID) != ref.UID {
			return emptyApplicationEvidence(result.Source, "unavailable", "target_identity_changed", at)
		}
		at = time.Now().UTC()
		result.CollectedAt = at
		severity := "info"
		if job.Status.Failed > 0 {
			severity = "warning"
		}
		appendObservation("JobStatusObservation", fmt.Sprintf("Job 执行状态：活跃 %d，成功 %d，失败 %d（当前观测）", job.Status.Active, job.Status.Succeeded, job.Status.Failed), severity)
		appendControlledPodsObservations(ctx, client, ref, map[string]string{ref.UID: "Job"}, at, appendObservationWithLink)
	case ref.APIGroup == "" && ref.Version == "v1" && ref.Resource == "services" && ref.Kind == "Service" && ref.Namespace != "":
		svc, err := client.CoreV1().Services(ref.Namespace).Get(ctx, ref.Name, metav1.GetOptions{})
		if err != nil {
			return emptyApplicationEvidence(result.Source, applicationEvidenceErrorStatus(err), "observation_not_currently_accessible", at)
		}
		if string(svc.UID) != ref.UID {
			return emptyApplicationEvidence(result.Source, "unavailable", "target_identity_changed", at)
		}
		at = time.Now().UTC()
		result.CollectedAt = at
		if ep, err := client.CoreV1().Endpoints(ref.Namespace).Get(ctx, ref.Name, metav1.GetOptions{}); err == nil {
			readyCount, notReadyCount := 0, 0
			for _, subset := range ep.Subsets {
				readyCount += len(subset.Addresses)
				notReadyCount += len(subset.NotReadyAddresses)
			}
			severity := "info"
			if svc.Spec.Type != corev1.ServiceTypeExternalName && svc.Spec.ClusterIP != corev1.ClusterIPNone && readyCount == 0 {
				severity = "warning"
			}
			appendObservation("ServiceEndpointObservation", fmt.Sprintf("Service 后端端点：就绪 %d 个，未就绪 %d 个（当前观测）", readyCount, notReadyCount), severity)
		} else {
			svcType := string(svc.Spec.Type)
			if svcType == "" {
				svcType = "ClusterIP"
			}
			appendObservation("ServiceTypeObservation", fmt.Sprintf("Service 类型 %s，端口 %d 个（当前观测）", svcType, len(svc.Spec.Ports)), "info")
		}
	case ref.APIGroup == "" && ref.Version == "v1" && ref.Resource == "nodes" && ref.Kind == "Node" && ref.Namespace == "":
		node, err := client.CoreV1().Nodes().Get(ctx, ref.Name, metav1.GetOptions{})
		if err != nil {
			return emptyApplicationEvidence(result.Source, applicationEvidenceErrorStatus(err), "observation_not_currently_accessible", at)
		}
		if string(node.UID) != ref.UID {
			return emptyApplicationEvidence(result.Source, "unavailable", "target_identity_changed", at)
		}
		at = time.Now().UTC()
		result.CollectedAt = at
		for _, condition := range node.Status.Conditions {
			if condition.Type != corev1.NodeMemoryPressure && condition.Type != corev1.NodeDiskPressure && condition.Type != corev1.NodePIDPressure {
				continue
			}
			status, severity := "Unknown", "unknown"
			if condition.Status == corev1.ConditionTrue {
				status, severity = "True", "warning"
			} else if condition.Status == corev1.ConditionFalse {
				status, severity = "False", "info"
			}
			appendObservation("Node"+string(condition.Type)+"Observation", "节点 "+string(condition.Type)+"="+status+"（当前观测）", severity)
		}
	default:
		result.WarningCode = "no_supported_current_observation_for_resource"
	}
	if len(result.Items) > 0 {
		result.Status = "available"
	}
	return result
}
