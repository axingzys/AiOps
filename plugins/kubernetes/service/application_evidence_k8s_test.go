package service

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/ydcloud-dy/opshub/plugins/kubernetes/model"
	appsv1 "k8s.io/api/apps/v1"
	corev1 "k8s.io/api/core/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/apimachinery/pkg/runtime/schema"
	"k8s.io/apimachinery/pkg/types"
	"k8s.io/client-go/kubernetes/fake"
	metadatafake "k8s.io/client-go/metadata/fake"
	"k8s.io/client-go/rest"
	k8stesting "k8s.io/client-go/testing"
)

type applicationEvidenceRoundTripFunc func(*http.Request) (*http.Response, error)

func (fn applicationEvidenceRoundTripFunc) RoundTrip(request *http.Request) (*http.Response, error) {
	return fn(request)
}

func TestApplicationKubernetesReadTransportPreservesRequestCancellation(t *testing.T) {
	for _, origin := range []string{"request", "collection"} {
		t.Run(origin, func(t *testing.T) {
			requestContext, cancelRequest := context.WithCancel(context.Background())
			defer cancelRequest()
			collectionContext, cancelCollection := context.WithCancel(context.Background())
			defer cancelCollection()
			transport := applicationEvidenceReadTransport{ctx: collectionContext, base: applicationEvidenceRoundTripFunc(func(request *http.Request) (*http.Response, error) {
				if origin == "request" {
					cancelRequest()
				} else {
					cancelCollection()
				}
				select {
				case <-request.Context().Done():
					return nil, request.Context().Err()
				case <-time.After(time.Second):
					t.Fatal("transport lost cancellation")
					return nil, errors.New("timeout")
				}
			})}
			request, _ := http.NewRequestWithContext(requestContext, http.MethodGet, "https://unused/api/v1", nil)
			if _, err := transport.RoundTrip(request); !errors.Is(err, context.Canceled) {
				t.Fatalf("error=%v", err)
			}
		})
	}
	transport := applicationEvidenceReadTransport{ctx: context.Background(), base: applicationEvidenceRoundTripFunc(func(*http.Request) (*http.Response, error) {
		t.Fatal("evidence attempted an external write")
		return nil, nil
	})}
	request, _ := http.NewRequest(http.MethodPost, "https://unused/api/v1", nil)
	if _, err := transport.RoundTrip(request); !errors.Is(err, ErrClusterAccessDenied) {
		t.Fatal("non-read request not rejected")
	}
}

func applicationTestRef() model.ResourceRef {
	return model.ResourceRef{ClusterID: 4, Version: "v1", Resource: "pods", Kind: "Pod", Namespace: "demo", Name: "app", UID: "original", ResourceVersion: "1"}
}
func applicationTestWindow() model.EvidenceWindow {
	now := time.Now().UTC()
	return model.EvidenceWindow{From: now.Add(-time.Hour), To: now.Add(time.Second)}
}
func applicationTestEvent(uid string, at time.Time) *corev1.Event {
	return &corev1.Event{ObjectMeta: metav1.ObjectMeta{UID: types.UID(uid), Name: uid, Namespace: "demo", CreationTimestamp: metav1.NewTime(at.Add(time.Second))}, InvolvedObject: corev1.ObjectReference{APIVersion: "v1", Kind: "Pod", Namespace: "demo", Name: "app", UID: "original"}, Reason: "BackOff", Type: corev1.EventTypeWarning, Message: "PRIVATE_MESSAGE_SENTINEL", LastTimestamp: metav1.NewTime(at)}
}

func applicationTestResolver(t *testing.T, objects ...runtime.Object) (*applicationKubernetesResolver, *fake.Clientset, *metadatafake.FakeMetadataClient) {
	t.Helper()
	client := fake.NewSimpleClientset(objects...)
	client.Resources = []*metav1.APIResourceList{
		{GroupVersion: "v1", APIResources: []metav1.APIResource{{Name: "pods", Kind: "Pod", Namespaced: true, Verbs: []string{"get"}}, {Name: "nodes", Kind: "Node", Namespaced: false, Verbs: []string{"get"}}, {Name: "secrets", Kind: "Secret", Namespaced: true, Verbs: []string{"get"}}}},
		{GroupVersion: "apps/v1", APIResources: []metav1.APIResource{{Name: "deployments", Kind: "Deployment", Namespaced: true, Verbs: []string{"get"}}}},
	}
	meta := metadatafake.NewSimpleMetadataClient(runtime.NewScheme())
	meta.PrependReactor("get", "*", func(action k8stesting.Action) (bool, runtime.Object, error) {
		get := action.(k8stesting.GetAction)
		var object metav1.Object
		switch action.GetResource().Resource {
		case "pods":
			pod, err := client.CoreV1().Pods(action.GetNamespace()).Get(context.Background(), get.GetName(), metav1.GetOptions{})
			if err != nil {
				return true, nil, err
			}
			object = pod
		case "deployments":
			dep, err := client.AppsV1().Deployments(action.GetNamespace()).Get(context.Background(), get.GetName(), metav1.GetOptions{})
			if err != nil {
				return true, nil, err
			}
			object = dep
		case "nodes":
			node, err := client.CoreV1().Nodes().Get(context.Background(), get.GetName(), metav1.GetOptions{})
			if err != nil {
				return true, nil, err
			}
			object = node
		default:
			return true, nil, apierrors.NewForbidden(schema.GroupResource{Resource: "secrets"}, get.GetName(), errors.New("SECRET_BODY_MUST_NOT_ESCAPE"))
		}
		return true, &metav1.PartialObjectMetadata{ObjectMeta: metav1.ObjectMeta{Name: object.GetName(), Namespace: object.GetNamespace(), UID: object.GetUID(), ResourceVersion: object.GetResourceVersion(), Annotations: map[string]string{"private": "PRIVATE_METADATA_SENTINEL"}}}, nil
	})
	resolver := &applicationKubernetesResolver{resolveConfig: func(_ context.Context, cluster, actor uint) (*rest.Config, error) {
		if cluster != 4 || actor != 9 {
			t.Fatal("incorrect principal binding")
		}
		return &rest.Config{Host: "https://unused"}, nil
	}, clients: func(*rest.Config) (applicationKubernetesClients, error) {
		return applicationKubernetesClients{client.Discovery(), meta, client}, nil
	}}
	return resolver, client, meta
}

func TestApplicationKubernetesResolveDiscoveryUIDAndNoPrivateMetadata(t *testing.T) {
	resolver, _, meta := applicationTestResolver(t, debugTestPod())
	ref := applicationTestRef()
	result, err := resolver.Resolve(context.Background(), 9, ref)
	if err != nil || result.Status != "ready" || result.Ref.ResourceVersion != "4" {
		t.Fatalf("resolution=%+v err=%v", result, err)
	}
	encoded, _ := json.Marshal(result)
	if strings.Contains(string(encoded), "PRIVATE_") {
		t.Fatal("metadata content leaked")
	}
	ref.UID = "old"
	result, err = resolver.Resolve(context.Background(), 9, ref)
	if err != nil || result.Status != "stale" || result.DisplayName != "" || result.Ref.Name != "" {
		t.Fatal("stale identity leaked")
	}
	before := len(meta.Actions())
	ref = applicationTestRef()
	ref.Namespace = ""
	result, _ = resolver.Resolve(context.Background(), 9, ref)
	if result.Status != "stale" || len(meta.Actions()) != before {
		t.Fatal("discovery scope mismatch fetched object")
	}
	ref = applicationTestRef()
	ref.Resource = "secrets"
	ref.Kind = "Secret"
	result, _ = resolver.Resolve(context.Background(), 9, ref)
	if result.Status != "forbidden" || result.Ref.Name != "" {
		t.Fatal("forbidden target leaked")
	}
	ref = applicationTestRef()
	ref.UID = ""
	result, _ = resolver.Resolve(context.Background(), 9, ref)
	if result.Status == "ready" {
		t.Fatal("name-only binding accepted")
	}
}

func TestApplicationKubernetesEventsStrictIdentityRedactionAndTimeBasis(t *testing.T) {
	window := applicationTestWindow()
	at := window.From.Add(20 * time.Minute)
	valid := applicationTestEvent("valid", at)
	valid.Reason = "PRIVATE_REASON_SENTINEL"
	wrongUID := applicationTestEvent("wrong-uid", at)
	wrongUID.InvolvedObject.UID = "different"
	wrongNamespace := applicationTestEvent("wrong-ns", at)
	wrongNamespace.InvolvedObject.Namespace = "other"
	wrongKind := applicationTestEvent("wrong-kind", at)
	wrongKind.InvolvedObject.Kind = "Secret"
	old := applicationTestEvent("outside-window", window.From.Add(-time.Hour))
	missingTime := applicationTestEvent("source-time-missing", at)
	missingTime.LastTimestamp = metav1.Time{}
	resolver, _, _ := applicationTestResolver(t, debugTestPod(), valid, wrongUID, wrongNamespace, wrongKind, old, missingTime)
	sources, err := resolver.Evidence(context.Background(), 9, applicationTestRef(), window)
	if err != nil {
		t.Fatal(err)
	}
	events := sources[0]
	if events.Status != "available" || len(events.Items) != 2 {
		t.Fatalf("events count=%d status=%s", len(events.Items), events.Status)
	}
	encoded, _ := json.Marshal(sources)
	if strings.Contains(string(encoded), "PRIVATE_") || strings.Contains(string(encoded), "wrong-uid") || strings.Contains(string(encoded), "outside-window") {
		t.Fatal("unrelated or sensitive event content leaked")
	}
	missingFound := false
	for _, item := range events.Items {
		if item.SourceRef == nil || item.SourceRef.UID == "" || item.SourceRef.Resource != "events" || item.SourceRef.Namespace != "demo" || item.Link == nil || item.Link.Query["uid"] != "original" {
			t.Fatal("event source metadata or bound target navigation missing")
		}
		if item.EventTime == nil {
			missingFound = true
			if item.ReceivedAt == nil || item.TimeBasis != "k8s_event_object_created" {
				t.Fatal("missing event time fabricated")
			}
		} else {
			if !item.EventTime.Equal(at) || item.ReceivedAt == nil || !item.ReceivedAt.Equal(at.Add(time.Second)) || item.TimeBasis != "event_last_timestamp" {
				t.Fatal("source/receive/collection times conflated")
			}
		}
	}
	if !missingFound {
		t.Fatal("unknown producer time lost")
	}
	observation := sources[1].Items[0]
	if observation.EventTime != nil || observation.ReceivedAt != nil || observation.TimeBasis != "collected_at" || sources[1].WarningCode != "current_observation_not_historical" {
		t.Fatal("current observation masquerades as history")
	}
}

func TestApplicationKubernetesEventsPaginationTruncationAndSourceRevocation(t *testing.T) {
	window := applicationTestWindow()
	resolver, client, _ := applicationTestResolver(t, debugTestPod())
	pages, probes := 0, 0
	client.PrependReactor("list", "events", func(action k8stesting.Action) (bool, runtime.Object, error) {
		options := action.(interface{ GetListOptions() metav1.ListOptions }).GetListOptions()
		if action.GetNamespace() != "demo" || !strings.Contains(options.FieldSelector, "involvedObject.uid=original") || !strings.Contains(options.FieldSelector, "involvedObject.namespace=demo") {
			t.Fatal("unscoped events read")
		}
		if options.Limit == 1 {
			probes++
			return true, &corev1.EventList{}, nil
		}
		if options.Limit != 100 {
			t.Fatal("unbounded page")
		}
		pages++
		result := &corev1.EventList{ListMeta: metav1.ListMeta{Continue: "next"}}
		for i := 0; i < 60; i++ {
			result.Items = append(result.Items, *applicationTestEvent(fmt.Sprintf("page%d-event%d", pages, i), window.From.Add(time.Minute)))
		}
		return true, result, nil
	})
	sources, err := resolver.Evidence(context.Background(), 9, applicationTestRef(), window)
	if err != nil || len(sources[0].Items) != 100 || !sources[0].Truncated || pages != 2 || probes != 1 {
		t.Fatalf("pagination items=%d pages=%d probes=%d err=%v", len(sources[0].Items), pages, probes, err)
	}
	client.PrependReactor("list", "events", func(action k8stesting.Action) (bool, runtime.Object, error) {
		options := action.(interface{ GetListOptions() metav1.ListOptions }).GetListOptions()
		if options.Limit == 1 {
			return true, nil, apierrors.NewForbidden(schema.GroupResource{Resource: "events"}, "", errors.New("PRIVATE_ERROR"))
		}
		return true, &corev1.EventList{Items: []corev1.Event{*applicationTestEvent("collected-before-revocation", window.From.Add(time.Minute))}}, nil
	})
	sources, err = resolver.Evidence(context.Background(), 9, applicationTestRef(), window)
	if err != nil || sources[0].Status != "forbidden" || len(sources[0].Items) != 0 || sources[1].Status != "available" {
		t.Fatal("source-specific revocation did not drop only event data")
	}
}

func TestApplicationKubernetesFinalPrincipalCheckDiscardsCollectedData(t *testing.T) {
	resolver, _, _ := applicationTestResolver(t, debugTestPod(), applicationTestEvent("event", time.Now().Add(-time.Minute)))
	calls := 0
	resolver.resolveConfig = func(context.Context, uint, uint) (*rest.Config, error) {
		calls++
		if calls == 3 {
			return nil, ErrClusterAccessDenied
		}
		return &rest.Config{}, nil
	}
	sources, err := resolver.Evidence(context.Background(), 9, applicationTestRef(), applicationTestWindow())
	if err != nil || calls != 3 {
		t.Fatal(err)
	}
	for _, source := range sources {
		if source.Status != "forbidden" || len(source.Items) != 0 {
			t.Fatal("evidence escaped final authorization failure")
		}
	}
}

func TestApplicationKubernetesObservationCountsAreCurrentNotHistorical(t *testing.T) {
	pod := debugTestPod()
	pod.Status.ContainerStatuses[0].RestartCount = 3
	pod.Status.InitContainerStatuses = []corev1.ContainerStatus{{RestartCount: 2}}
	resolver, _, _ := applicationTestResolver(t, pod)
	window := model.EvidenceWindow{From: time.Now().Add(-20 * time.Hour), To: time.Now().Add(-19 * time.Hour)}
	sources, err := resolver.Evidence(context.Background(), 9, applicationTestRef(), window)
	if err != nil || len(sources[1].Items) != 1 || !strings.Contains(sources[1].Items[0].Title, "5") || !sources[1].Items[0].CollectedAt.After(window.To) || sources[1].Items[0].EventTime != nil {
		t.Fatal("current restarts were filtered or backdated into incident window")
	}
	node := &corev1.Node{ObjectMeta: metav1.ObjectMeta{Name: "worker", UID: "node", ResourceVersion: "2"}, Status: corev1.NodeStatus{Conditions: []corev1.NodeCondition{{Type: corev1.NodeMemoryPressure, Status: corev1.ConditionTrue, Message: "PRIVATE_NODE_MESSAGE", LastTransitionTime: metav1.NewTime(window.From)}}}}
	resolver, _, _ = applicationTestResolver(t, node)
	ref := model.ResourceRef{ClusterID: 4, Version: "v1", Resource: "nodes", Kind: "Node", Name: "worker", UID: "node"}
	sources, err = resolver.Evidence(context.Background(), 9, ref, window)
	if err != nil || sources[1].Items[0].EventTime != nil || sources[1].Items[0].TimeBasis != "collected_at" {
		t.Fatal("Node transition treated as historical pressure sample")
	}
	data, _ := json.Marshal(sources)
	if strings.Contains(string(data), "PRIVATE_NODE_MESSAGE") {
		t.Fatal("Node message leaked")
	}
}

func TestApplicationKubernetesDeploymentPenetratesOwnedReplicaSetAndPodEvidence(t *testing.T) {
	window := applicationTestWindow()
	at := window.From.Add(15 * time.Minute)
	replicas := int32(2)
	dep := &appsv1.Deployment{
		ObjectMeta: metav1.ObjectMeta{Name: "checkout", Namespace: "demo", UID: "dep-uid", ResourceVersion: "7"},
		Spec:       appsv1.DeploymentSpec{Replicas: &replicas},
		Status:     appsv1.DeploymentStatus{ReadyReplicas: 1, AvailableReplicas: 1, UnavailableReplicas: 1},
	}
	rs := &appsv1.ReplicaSet{
		ObjectMeta: metav1.ObjectMeta{
			Name: "checkout-6d4b", Namespace: "demo", UID: "rs-uid",
			OwnerReferences: []metav1.OwnerReference{{APIVersion: "apps/v1", Kind: "Deployment", Name: "checkout", UID: "dep-uid"}},
		},
	}
	ownedPod := &corev1.Pod{
		ObjectMeta: metav1.ObjectMeta{
			Name: "checkout-6d4b-x9k2", Namespace: "demo", UID: "owned-pod-uid",
			OwnerReferences: []metav1.OwnerReference{{APIVersion: "apps/v1", Kind: "ReplicaSet", Name: "checkout-6d4b", UID: "rs-uid"}},
		},
		Status: corev1.PodStatus{
			Phase: corev1.PodRunning,
			Conditions: []corev1.PodCondition{{Type: corev1.PodReady, Status: corev1.ConditionFalse}},
			ContainerStatuses: []corev1.ContainerStatus{{
				Name:         "api",
				RestartCount: 4,
				State:        corev1.ContainerState{Waiting: &corev1.ContainerStateWaiting{Reason: "CrashLoopBackOff", Message: "PRIVATE_WAITING_MESSAGE"}},
				LastTerminationState: corev1.ContainerState{Terminated: &corev1.ContainerStateTerminated{
					ExitCode: 137, Reason: "OOMKilled", Message: "PRIVATE_OOM_MESSAGE",
				}},
			}},
		},
	}
	unrelatedPod := &corev1.Pod{
		ObjectMeta: metav1.ObjectMeta{Name: "checkout-other", Namespace: "demo", UID: "unrelated-pod-uid"},
		Status:     corev1.PodStatus{Phase: corev1.PodFailed},
	}
	ownedEvent := &corev1.Event{
		ObjectMeta:        metav1.ObjectMeta{UID: "ev-owned", Name: "ev-owned", Namespace: "demo", CreationTimestamp: metav1.NewTime(at)},
		InvolvedObject:    corev1.ObjectReference{APIVersion: "v1", Kind: "Pod", Namespace: "demo", Name: "checkout-6d4b-x9k2", UID: "owned-pod-uid"},
		Reason:            "BackOff",
		Type:              corev1.EventTypeWarning,
		Message:           "PRIVATE_POD_EVENT_MESSAGE",
		LastTimestamp:     metav1.NewTime(at),
	}
	unrelatedEvent := &corev1.Event{
		ObjectMeta:        metav1.ObjectMeta{UID: "ev-unrelated", Name: "ev-unrelated", Namespace: "demo", CreationTimestamp: metav1.NewTime(at)},
		InvolvedObject:    corev1.ObjectReference{APIVersion: "v1", Kind: "Pod", Namespace: "demo", Name: "checkout-other", UID: "unrelated-pod-uid"},
		Reason:            "Failed",
		Type:              corev1.EventTypeWarning,
		LastTimestamp:     metav1.NewTime(at),
	}
	resolver, _, _ := applicationTestResolver(t, dep, rs, ownedPod, unrelatedPod, ownedEvent, unrelatedEvent)
	ref := model.ResourceRef{ClusterID: 4, APIGroup: "apps", Version: "v1", Resource: "deployments", Kind: "Deployment", Namespace: "demo", Name: "checkout", UID: "dep-uid", ResourceVersion: "7"}
	sources, err := resolver.Evidence(context.Background(), 9, ref, window)
	if err != nil {
		t.Fatal(err)
	}
	if len(sources) != 2 || sources[0].Status != "available" || len(sources[0].Items) != 1 {
		t.Fatalf("unexpected deployment events: %+v", sources[0])
	}
	if !strings.Contains(sources[0].Items[0].Title, "BackOff") || !strings.Contains(sources[0].Items[0].Title, "checkout-6d4b-x9k2") {
		t.Fatalf("owned pod event title mismatch: %s", sources[0].Items[0].Title)
	}
	if sources[1].Status != "available" || len(sources[1].Items) != 3 {
		t.Fatalf("unexpected deployment observations: %+v", sources[1])
	}
	encoded, _ := json.Marshal(sources)
	text := string(encoded)
	for _, mustContain := range []string{"就绪 1/2", "CrashLoopBackOff", "OOMKilled(Exit=137)", "checkout-6d4b-x9k2"} {
		if !strings.Contains(text, mustContain) {
			t.Fatalf("missing expected workload observation %q in %s", mustContain, text)
		}
	}
	if strings.Contains(text, "PRIVATE_") || strings.Contains(text, "checkout-other") || strings.Contains(text, "ev-unrelated") {
		t.Fatalf("leaked private message or unowned sibling pod in %s", text)
	}
}
