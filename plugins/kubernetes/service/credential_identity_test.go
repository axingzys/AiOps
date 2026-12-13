package service

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/DATA-DOG/go-sqlmock"
	"github.com/ydcloud-dy/opshub/plugins/kubernetes/data/models"
	authenticationv1 "k8s.io/api/authentication/v1"
	corev1 "k8s.io/api/core/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/apimachinery/pkg/runtime/schema"
	"k8s.io/client-go/kubernetes"
	"k8s.io/client-go/kubernetes/fake"
	"k8s.io/client-go/rest"
	ktesting "k8s.io/client-go/testing"
	"k8s.io/client-go/tools/clientcmd"
)

func credentialIdentityCluster(server string) *models.Cluster {
	return &models.Cluster{ID: 4, Name: "test", APIEndpoint: server, KubeConfig: `apiVersion: v1
kind: Config
clusters:
- name: registered
  cluster:
    server: ` + server + `
    insecure-skip-tls-verify: true
users:
- name: admin
  user:
    token: registered-admin-sentinel
contexts:
- name: registered
  context:
    cluster: registered
    user: admin
current-context: registered
`}
}

func TestCredentialIdentityUsesOnlyRecordedNamespace(t *testing.T) {
	client := fake.NewSimpleClientset(
		&corev1.ServiceAccount{ObjectMeta: metav1.ObjectMeta{Name: "opshub-alice", Namespace: "default", UID: "recorded"}},
		&corev1.ServiceAccount{ObjectMeta: metav1.ObjectMeta{Name: "opshub-alice", Namespace: OpsHubAuthNamespace, UID: "different-identity"}},
	)
	client.PrependReactor("create", "serviceaccounts", func(action ktesting.Action) (bool, runtime.Object, error) {
		if action.GetSubresource() != "token" {
			t.Fatal("unexpected SA mutation")
		}
		if action.GetNamespace() != "default" {
			t.Fatal("token minted for a different ServiceAccount identity")
		}
		return true, &authenticationv1.TokenRequest{Status: authenticationv1.TokenRequestStatus{Token: "recorded-user-token"}}, nil
	})
	content, err := NewClusterService(nil).generateKubeConfigForServiceAccount(context.Background(), client, credentialIdentityCluster("https://cluster.example"), "default", "opshub-alice")
	if err != nil {
		t.Fatal(err)
	}
	config, err := clientcmd.RESTConfigFromKubeConfig([]byte(content))
	if err != nil {
		t.Fatal(err)
	}
	if config.BearerToken != "recorded-user-token" || strings.Contains(content, "registered-admin-sentinel") || !config.Insecure {
		t.Fatal("user configuration borrowed administrator auth or lost cluster transport settings")
	}
	for _, action := range client.Actions() {
		if action.GetNamespace() != "default" || action.GetResource().Resource != "serviceaccounts" {
			t.Fatalf("unrelated namespace or Secret enumeration: %#v", action)
		}
	}
}

func TestCredentialIdentityDoesNotFallbackOnMissingOrForbiddenToken(t *testing.T) {
	for _, missing := range []bool{true, false} {
		t.Run(map[bool]string{true: "missing recorded SA", false: "forbidden token"}[missing], func(t *testing.T) {
			objects := []runtime.Object{&corev1.ServiceAccount{ObjectMeta: metav1.ObjectMeta{Name: "opshub-alice", Namespace: OpsHubAuthNamespace, UID: "unrelated"}}}
			if !missing {
				objects = append(objects, &corev1.ServiceAccount{ObjectMeta: metav1.ObjectMeta{Name: "opshub-alice", Namespace: "default", UID: "recorded"}})
			}
			client := fake.NewSimpleClientset(objects...)
			client.PrependReactor("create", "serviceaccounts", func(ktesting.Action) (bool, runtime.Object, error) {
				return true, nil, apierrors.NewForbidden(schema.GroupResource{Resource: "serviceaccounts/token"}, "opshub-alice", errors.New("denied"))
			})
			_, err := NewClusterService(nil).generateKubeConfigForServiceAccount(context.Background(), client, credentialIdentityCluster("https://cluster.example"), "default", "opshub-alice")
			if err == nil {
				t.Fatal("unavailable recorded identity silently replaced")
			}
			for _, action := range client.Actions() {
				if action.GetNamespace() != "default" || action.GetResource().Resource == "secrets" {
					t.Fatal("forbidden identity triggered unsafe fallback")
				}
			}
		})
	}
}

func TestCredentialIdentityLegacySecretMustMatchExactServiceAccountUID(t *testing.T) {
	client := fake.NewSimpleClientset(
		&corev1.ServiceAccount{ObjectMeta: metav1.ObjectMeta{Name: "opshub-alice", Namespace: "legacy", UID: "current"}},
		&corev1.Secret{ObjectMeta: metav1.ObjectMeta{Name: "opshub-alice-token-old", Namespace: "legacy", Annotations: map[string]string{corev1.ServiceAccountNameKey: "opshub-alice", corev1.ServiceAccountUIDKey: "old"}}, Type: corev1.SecretTypeServiceAccountToken, Data: map[string][]byte{corev1.ServiceAccountTokenKey: []byte("wrong-token")}},
		&corev1.Secret{ObjectMeta: metav1.ObjectMeta{Name: "unrelated-name", Namespace: "legacy", Annotations: map[string]string{corev1.ServiceAccountNameKey: "opshub-alice", corev1.ServiceAccountUIDKey: "current"}}, Type: corev1.SecretTypeServiceAccountToken, Data: map[string][]byte{corev1.ServiceAccountTokenKey: []byte("correct-token")}},
	)
	client.PrependReactor("create", "serviceaccounts", func(ktesting.Action) (bool, runtime.Object, error) {
		return true, nil, apierrors.NewNotFound(schema.GroupResource{Resource: "serviceaccounts/token"}, "token")
	})
	content, err := NewClusterService(nil).generateKubeConfigForServiceAccount(context.Background(), client, credentialIdentityCluster("https://cluster.example"), "legacy", "opshub-alice")
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(content, "correct-token") || strings.Contains(content, "wrong-token") {
		t.Fatal("legacy token selected by a name prefix instead of SA UID")
	}
}

func TestCredentialIdentityTokenAndCALookupsHonorCancellation(t *testing.T) {
	for _, target := range []string{"token", "ca"} {
		t.Run(target, func(t *testing.T) {
			entered := make(chan struct{}, 1)
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				w.Header().Set("Content-Type", "application/json")
				if strings.HasSuffix(r.URL.Path, "/serviceaccounts/opshub-alice") {
					_ = json.NewEncoder(w).Encode(corev1.ServiceAccount{ObjectMeta: metav1.ObjectMeta{Name: "opshub-alice", Namespace: "legacy", UID: "recorded"}})
					return
				}
				_, _ = io.Copy(io.Discard, r.Body)
				entered <- struct{}{}
				<-r.Context().Done()
			}))
			defer server.Close()
			client, err := kubernetes.NewForConfig(&rest.Config{Host: server.URL})
			if err != nil {
				t.Fatal(err)
			}
			ctx, cancel := context.WithTimeout(context.Background(), 80*time.Millisecond)
			defer cancel()
			if target == "token" {
				_, err = NewClusterService(nil).generateKubeConfigForServiceAccount(ctx, client, credentialIdentityCluster(server.URL), "legacy", "opshub-alice")
			} else {
				_, err = NewClusterService(nil).getClusterCACert(ctx, client)
			}
			if err == nil || ctx.Err() == nil {
				t.Fatal("credential network request ignored cancellation")
			}
			select {
			case <-entered:
			default:
				t.Fatal("test did not reach blocking upstream")
			}
		})
	}
}

func TestCredentialIdentityCanceledRequestDoesNotReachKubernetes(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	client := fake.NewSimpleClientset()
	_, err := NewClusterService(nil).generateKubeConfigForServiceAccount(ctx, client, credentialIdentityCluster("https://cluster.example"), "default", "opshub-alice")
	if !errors.Is(err, context.Canceled) || len(client.Actions()) != 0 {
		t.Fatal("canceled identity generation performed API calls")
	}
}

func TestCredentialIdentityCreationRefusesAllUnregisteredNameCollisions(t *testing.T) {
	for _, labels := range []map[string]string{nil, {memberManagedLabel: "opshub"}} {
		client := fake.NewSimpleClientset(&corev1.ServiceAccount{ObjectMeta: metav1.ObjectMeta{Name: "opshub-alice", Namespace: OpsHubAuthNamespace, Labels: labels}})
		if err := ensureMemberServiceAccount(context.Background(), client, "opshub-alice", OpsHubAuthNamespace, false); err == nil {
			t.Fatal("unregistered same-name SA adopted")
		}
		for _, action := range client.Actions() {
			if action.GetVerb() != "get" {
				t.Fatal("collision mutated or issued a credential")
			}
		}
	}
}

func TestCredentialIdentityReapplicationNeverReactivatesRevokedRecord(t *testing.T) {
	db, mock := governanceAccessDB(t)
	mock.ExpectQuery("SELECT .*FROM `k8s_user_kube_configs`.*cluster_id = .*user_id =").WithArgs(uint(4), uint(7), 1).
		WillReturnRows(sqlmock.NewRows([]string{"id", "service_account", "namespace", "is_active", "revoked_at"}).AddRow(1, "opshub-alice", "legacy", true, time.Now()))
	_, _, err := NewClusterService(db).GenerateUserKubeConfig(context.Background(), 4, "alice", 7)
	if err == nil {
		t.Fatal("revoked record revived")
	}
}

func TestCredentialIdentityRevocationDeletesOnlyExactNamespaceWithUID(t *testing.T) {
	client := fake.NewSimpleClientset(
		&corev1.ServiceAccount{ObjectMeta: metav1.ObjectMeta{Name: "opshub-alice", Namespace: "legacy", UID: "recorded"}},
		&corev1.ServiceAccount{ObjectMeta: metav1.ObjectMeta{Name: "opshub-alice", Namespace: OpsHubAuthNamespace, UID: "unrelated"}},
	)
	if err := deleteCredentialServiceAccount(context.Background(), client, "legacy", "opshub-alice"); err != nil {
		t.Fatal(err)
	}
	for _, action := range client.Actions() {
		if action.GetNamespace() != "legacy" {
			t.Fatal("revocation touched same-named identity in another namespace")
		}
		if action.GetVerb() == "delete" {
			options := action.(ktesting.DeleteAction).GetDeleteOptions()
			if options.Preconditions == nil || options.Preconditions.UID == nil || *options.Preconditions.UID != "recorded" {
				t.Fatal("revocation omitted SA UID condition")
			}
		}
	}
}
