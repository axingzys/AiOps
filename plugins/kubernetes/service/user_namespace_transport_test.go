package service

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"reflect"
	"strings"
	"testing"

	authorizationv1 "k8s.io/api/authorization/v1"
	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
)

func userNamespaceTestTransport(base http.RoundTripper, namespaces ...string) *userNamespaceTransport {
	return &userNamespaceTransport{base: base, check: func(context.Context) error { return nil }, namespaces: func(context.Context) ([]string, error) { return namespaces, nil }}
}

func TestUserNamespaceTransportNamespaceNamesDiscardedOnMidRequestRevocation(t *testing.T) {
	reviews, checks := 0, 0
	base := governanceRoundTripFunc(func(r *http.Request) (*http.Response, error) {
		if r.Method == http.MethodGet {
			return accessTransportStatus(r, 403, "namespace objects denied"), nil
		}
		reviews++
		return jsonTransportResponse(r, 201, []byte(`{"status":{"resourceRules":[{"verbs":["list"],"apiGroups":[""],"resources":["pods"]}]}}`)), nil
	})
	adapter := userNamespaceTestTransport(base, "dev", "prod")
	adapter.check = func(context.Context) error {
		checks++
		if checks == 3 {
			return ErrClusterAccessDenied
		}
		return nil
	}
	request, _ := http.NewRequest(http.MethodGet, "https://cluster.example/api/v1/namespaces", nil)
	response, err := adapter.RoundTrip(request)
	body := readNamespaceTestResponse(t, response, err)
	if response.StatusCode != http.StatusForbidden || reviews != 1 || strings.Contains(string(body), `"dev"`) {
		t.Fatalf("namespace projection survived revoked membership: status=%d reviews=%d body=%s", response.StatusCode, reviews, body)
	}
}

func readNamespaceTestResponse(t *testing.T, response *http.Response, err error) []byte {
	t.Helper()
	if err != nil {
		t.Fatal(err)
	}
	defer response.Body.Close()
	data, err := io.ReadAll(response.Body)
	if err != nil {
		t.Fatal(err)
	}
	return data
}

func TestUserNamespaceTransportAggregatesOnlyLiveAuthorizedNamespacesWithSameIdentity(t *testing.T) {
	paths := []string{}
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		paths = append(paths, r.URL.Path)
		if r.Header.Get("Authorization") != "Bearer user-token" {
			t.Error("request changed to another Kubernetes identity")
		}
		if r.URL.Query().Get("labelSelector") != "app=api" {
			t.Error("resource filter lost in namespace retry")
		}
		if r.URL.Query().Get("limit") != "100" {
			t.Error("query limit lost")
		}
		w.Header().Set("Content-Type", "application/json")
		switch r.URL.Path {
		case "/apis/apps/v1/deployments", "/apis/apps/v1/namespaces/prod/deployments":
			w.WriteHeader(403)
			_, _ = w.Write([]byte(`{"kind":"Status","code":403}`))
		case "/apis/apps/v1/namespaces/dev/deployments":
			_, _ = w.Write([]byte(`{"apiVersion":"apps/v1","kind":"DeploymentList","metadata":{"resourceVersion":"9"},"items":[{"metadata":{"name":"api","namespace":"dev"}}]}`))
		default:
			t.Errorf("unexpected path: %s", r.URL.Path)
			w.WriteHeader(500)
		}
	}))
	defer upstream.Close()
	request, _ := http.NewRequest("GET", upstream.URL+"/apis/apps/v1/deployments?labelSelector=app%3Dapi&limit=100", nil)
	request.Header.Set("Authorization", "Bearer user-token")
	adapter := userNamespaceTestTransport(upstream.Client().Transport, "dev", "prod")
	response, err := adapter.RoundTrip(request)
	data := readNamespaceTestResponse(t, response, err)
	if response.StatusCode != 200 {
		t.Fatalf("failed to merge authorized namespace: %s", data)
	}
	var result struct {
		Metadata metav1.ListMeta `json:"metadata"`
		Items    []struct {
			Metadata metav1.ObjectMeta `json:"metadata"`
		} `json:"items"`
	}
	if err := json.Unmarshal(data, &result); err != nil {
		t.Fatal(err)
	}
	if len(result.Items) != 1 || result.Items[0].Metadata.Namespace != "dev" || result.Metadata.ResourceVersion != "" {
		t.Fatalf("unauthorized data or invalid aggregate version returned: %s", data)
	}
	expected := []string{"/apis/apps/v1/deployments", "/apis/apps/v1/namespaces/dev/deployments", "/apis/apps/v1/namespaces/prod/deployments"}
	if !reflect.DeepEqual(paths, expected) {
		t.Fatalf("unexpected fallback paths: %#v", paths)
	}
	if request.URL.Path != "/apis/apps/v1/deployments" {
		t.Fatal("original request URL mutated")
	}
}

func TestUserNamespaceTransportNeverRewritesObjectWritesOrClusterResources(t *testing.T) {
	for _, tc := range []struct{ method, path string }{
		{"GET", "/api/v1/nodes"}, {"GET", "/api/v1/persistentvolumes"}, {"GET", "/apis/storage.k8s.io/v1/storageclasses"},
		{"GET", "/apis/apps/v1/namespaces/prod/deployments/api"}, {"GET", "/api/v1/namespaces/prod/pods"},
		{"GET", "/api/v1/namespaces/prod/pods/api/log"}, {"GET", "/api/v1"}, {"GET", "/apis/custom.example/v1/widgets"},
		{"POST", "/api/v1/pods"}, {"PATCH", "/apis/apps/v1/deployments"}, {"DELETE", "/api/v1/nodes/node-1"},
	} {
		t.Run(tc.method+tc.path, func(t *testing.T) {
			calls := 0
			base := governanceRoundTripFunc(func(r *http.Request) (*http.Response, error) {
				calls++
				if r.URL.Path != tc.path || r.Method != tc.method {
					t.Fatal("protected request rewritten")
				}
				return accessTransportStatus(r, 403, "forbidden"), nil
			})
			adapter := userNamespaceTestTransport(base, "dev")
			adapter.namespaces = func(context.Context) ([]string, error) {
				t.Fatal("non-list request read namespace candidates")
				return nil, nil
			}
			request, _ := http.NewRequest(tc.method, "https://cluster.example"+tc.path, nil)
			response, err := adapter.RoundTrip(request)
			_ = readNamespaceTestResponse(t, response, err)
			if response.StatusCode != 403 || calls != 1 {
				t.Fatal("denied original request changed to success")
			}
		})
	}
}

func TestUserNamespaceTransportRejectsCrossNamespaceWatchAndPagination(t *testing.T) {
	for _, query := range []string{"watch=true", "watch=TRUE", "watch=True", "watch=t", "watch=1", "watch=invalid", "continue=abc"} {
		t.Run(query, func(t *testing.T) {
			calls := 0
			adapter := userNamespaceTestTransport(governanceRoundTripFunc(func(r *http.Request) (*http.Response, error) {
				calls++
				return accessTransportStatus(r, 403, "forbidden"), nil
			}), "dev")
			request, _ := http.NewRequest("GET", "https://cluster.example/api/v1/pods?"+query, nil)
			response, err := adapter.RoundTrip(request)
			_ = readNamespaceTestResponse(t, response, err)
			if response.StatusCode != 400 || calls != 1 {
				t.Fatal("watch/pagination forwarded into aggregated namespace requests")
			}
		})
	}
}

func TestUserNamespaceTransportRejectsUnmergedContinueTokensAndExcessItems(t *testing.T) {
	for _, tc := range []string{"continue", "item limit"} {
		t.Run(tc, func(t *testing.T) {
			body := `{"apiVersion":"v1","kind":"PodList","metadata":{"continue":"next"},"items":[]}`
			if tc == "item limit" {
				body = `{"apiVersion":"v1","kind":"PodList","metadata":{},"items":[` + strings.Repeat(`{},`, 100000) + `{}]}`
			}
			adapter := userNamespaceTestTransport(governanceRoundTripFunc(func(r *http.Request) (*http.Response, error) {
				if r.URL.Path == "/api/v1/pods" {
					return accessTransportStatus(r, 403, "forbidden"), nil
				}
				return jsonTransportResponse(r, 200, []byte(body)), nil
			}), "dev")
			request, _ := http.NewRequest("GET", "https://cluster.example/api/v1/pods", nil)
			response, err := adapter.RoundTrip(request)
			_ = readNamespaceTestResponse(t, response, err)
			if response.StatusCode != 400 {
				t.Fatal("partial/oversized result was returned as a complete aggregate")
			}
		})
	}
}

func TestUserNamespaceTransportProjectsOnlyNamespacesWithConfirmedLiveRules(t *testing.T) {
	reviewed := []string{}
	adapter := userNamespaceTestTransport(governanceRoundTripFunc(func(r *http.Request) (*http.Response, error) {
		if r.Header.Get("Authorization") != "Bearer user-token" {
			t.Fatal("review did not use the original identity")
		}
		if r.Method == "GET" {
			return accessTransportStatus(r, 403, "namespace object inaccessible"), nil
		}
		if r.Method != "POST" || r.URL.Path != "/apis/authorization.k8s.io/v1/selfsubjectrulesreviews" || r.URL.RawQuery != "" {
			t.Fatal("wrong review request")
		}
		var review authorizationv1.SelfSubjectRulesReview
		if err := json.NewDecoder(r.Body).Decode(&review); err != nil {
			t.Fatal(err)
		}
		reviewed = append(reviewed, review.Spec.Namespace)
		review.Status.ResourceRules = []authorizationv1.ResourceRule{}
		if review.Spec.Namespace == "dev" {
			review.Status.ResourceRules = []authorizationv1.ResourceRule{{APIGroups: []string{"apps"}, Resources: []string{"deployments"}, Verbs: []string{"get", "list"}}}
		}
		if review.Spec.Namespace == "name-restricted" {
			review.Status.ResourceRules = []authorizationv1.ResourceRule{{APIGroups: []string{""}, Resources: []string{"pods"}, Verbs: []string{"list"}, ResourceNames: []string{"*"}}}
		}
		body, _ := json.Marshal(review)
		return jsonTransportResponse(r, 201, body), nil
	}), "dev", "prod", "name-restricted")
	request, _ := http.NewRequest("GET", "https://cluster.example/api/v1/namespaces", nil)
	request.Header.Set("Authorization", "Bearer user-token")
	response, err := adapter.RoundTrip(request)
	data := readNamespaceTestResponse(t, response, err)
	var result corev1.NamespaceList
	if err := json.Unmarshal(data, &result); err != nil {
		t.Fatal(err)
	}
	if response.StatusCode != 200 || len(result.Items) != 1 || result.Items[0].Name != "dev" || len(result.Items[0].Labels) > 0 {
		t.Fatalf("namespace projection leaked unconfirmed metadata: %s", data)
	}
	if len(reviewed) != 3 {
		t.Fatal("not all namespace candidates checked live")
	}
}

func TestUserNamespaceTransportIncompleteNamespaceReviewFailsClosed(t *testing.T) {
	adapter := userNamespaceTestTransport(governanceRoundTripFunc(func(r *http.Request) (*http.Response, error) {
		if r.Method == "GET" {
			return accessTransportStatus(r, 403, "forbidden"), nil
		}
		return jsonTransportResponse(r, 201, []byte(`{"status":{"incomplete":true,"resourceRules":[{"apiGroups":[""],"resources":["pods"],"verbs":["list"]}]}}`)), nil
	}), "dev")
	request, _ := http.NewRequest("GET", "https://cluster.example/api/v1/namespaces", nil)
	response, err := adapter.RoundTrip(request)
	data := readNamespaceTestResponse(t, response, err)
	if response.StatusCode != 503 || strings.Contains(string(data), `"items"`) {
		t.Fatal("incomplete evaluation disclosed namespace data")
	}
}

func TestUserNamespaceTransportMembershipRevocationBlocksEveryRequest(t *testing.T) {
	calls := 0
	adapter := userNamespaceTestTransport(governanceRoundTripFunc(func(r *http.Request) (*http.Response, error) {
		calls++
		return accessTransportStatus(r, 403, "forbidden"), nil
	}), "dev")
	adapter.check = func(context.Context) error { return ErrClusterAccessDenied }
	request, _ := http.NewRequest("PATCH", "https://cluster.example/api/v1/nodes/node-1", nil)
	response, err := adapter.RoundTrip(request)
	_ = readNamespaceTestResponse(t, response, err)
	if response.StatusCode != 403 || calls != 0 {
		t.Fatal("revoked identity reached Kubernetes")
	}
	checks := 0
	adapter.check = func(context.Context) error {
		checks++
		if checks > 1 {
			return errors.New("membership removed during fallback")
		}
		return nil
	}
	request, _ = http.NewRequest("GET", "https://cluster.example/api/v1/pods", nil)
	response, err = adapter.RoundTrip(request)
	_ = readNamespaceTestResponse(t, response, err)
	if response.StatusCode != 403 || calls != 1 {
		t.Fatal("revocation during aggregation was ignored")
	}
}

func TestUserNamespaceTransportNeverRewritesSuccessfulClusterWideLists(t *testing.T) {
	adapter := userNamespaceTestTransport(governanceRoundTripFunc(func(r *http.Request) (*http.Response, error) {
		return jsonTransportResponse(r, 200, []byte(`{"kind":"PodList","metadata":{"resourceVersion":"42"},"items":[]}`)), nil
	}), "dev")
	adapter.namespaces = func(context.Context) ([]string, error) {
		t.Fatal("successful global list was narrowed using stale grant hints")
		return nil, nil
	}
	request, _ := http.NewRequest("GET", "https://cluster.example/api/v1/pods", nil)
	response, err := adapter.RoundTrip(request)
	data := readNamespaceTestResponse(t, response, err)
	if !strings.Contains(string(data), `"42"`) {
		t.Fatal("successful upstream response changed")
	}
}
