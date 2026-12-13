package service

import (
	"bytes"
	"context"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/tls"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/base64"
	"encoding/json"
	"encoding/pem"
	"errors"
	"io"
	"math/big"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/ydcloud-dy/opshub/plugins/kubernetes/model"
	authenticationv1 "k8s.io/api/authentication/v1"
	authorizationv1 "k8s.io/api/authorization/v1"
	certificatesv1 "k8s.io/api/certificates/v1"
	corev1 "k8s.io/api/core/v1"
	rbacv1 "k8s.io/api/rbac/v1"
	k8serrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/apimachinery/pkg/runtime/schema"
	"k8s.io/client-go/kubernetes/fake"
	"k8s.io/client-go/kubernetes/scheme"
	"k8s.io/client-go/rest"
	ktesting "k8s.io/client-go/testing"
	"k8s.io/client-go/tools/clientcmd"
)

func accessTestGrant() *model.NamespaceAccessGrant {
	return &model.NamespaceAccessGrant{ID: "5f075026-cc92-4a31-931b-658eb0810caf", ClusterID: 3, Username: "laiying", Namespace: "ids-service-dev", RoleName: "view", ValidityDays: 90, CreatedAt: time.Now().UTC()}
}

func accessTestKey(t *testing.T) {
	t.Helper()
	key := make([]byte, 32)
	if _, err := rand.Read(key); err != nil {
		t.Fatal(err)
	}
	t.Setenv("OPSHUB_K8S_ACCESS_KEY", base64.StdEncoding.EncodeToString(key))
}

func signAccessTestCertificate(t *testing.T, material accessMaterial, groups []string) (accessMaterial, *x509.Certificate, *ecdsa.PrivateKey) {
	t.Helper()
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	caTemplate := &x509.Certificate{SerialNumber: big.NewInt(1), Subject: pkix.Name{CommonName: "test-client-ca"}, NotBefore: time.Now().Add(-time.Hour), NotAfter: time.Now().Add(366 * 24 * time.Hour), IsCA: true, BasicConstraintsValid: true, KeyUsage: x509.KeyUsageCertSign}
	der, err := x509.CreateCertificate(rand.Reader, caTemplate, caTemplate, &key.PublicKey, key)
	if err != nil {
		t.Fatal(err)
	}
	ca, err := x509.ParseCertificate(der)
	if err != nil {
		t.Fatal(err)
	}
	block, _ := pem.Decode(material.CSR)
	csr, err := x509.ParseCertificateRequest(block.Bytes)
	if err != nil {
		t.Fatal(err)
	}
	if err := csr.CheckSignature(); err != nil {
		t.Fatal(err)
	}
	cert := &x509.Certificate{SerialNumber: big.NewInt(2), Subject: pkix.Name{CommonName: csr.Subject.CommonName, Organization: groups}, NotBefore: time.Now().Add(-time.Minute), NotAfter: time.Now().Add(30 * 24 * time.Hour), ExtKeyUsage: []x509.ExtKeyUsage{x509.ExtKeyUsageClientAuth}, KeyUsage: x509.KeyUsageDigitalSignature}
	der, err = x509.CreateCertificate(rand.Reader, cert, ca, csr.PublicKey, key)
	if err != nil {
		t.Fatal(err)
	}
	material.Certificate = pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: der})
	return material, ca, key
}

func TestNamespaceAccessValidationRejectsReservedAndMalformedIdentity(t *testing.T) {
	req := NamespaceAccessRequest{Username: "laiying", Namespace: "ids-service-dev", RoleName: "view", ValidityDays: 90, IdempotencyKey: "request-1"}
	if err := validateNamespaceAccess(req); err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"admin", "root", "kubernetes-admin", "system:masters", "system:node:test", "Alice", "alice\nadmin", "../../admin", "", strings.Repeat("x", 64)} {
		copy := req
		copy.Username = name
		if validateNamespaceAccess(copy) == nil {
			t.Fatalf("accepted identity %q", name)
		}
	}
	for _, role := range []string{"cluster-admin", "*", "", "Role"} {
		copy := req
		copy.RoleName = role
		if validateNamespaceAccess(copy) == nil {
			t.Fatalf("accepted role %q", role)
		}
	}
	for _, ns := range []string{"", "*", "a/b", "kube-system\n"} {
		copy := req
		copy.Namespace = ns
		if validateNamespaceAccess(copy) == nil {
			t.Fatalf("accepted namespace %q", ns)
		}
	}
	for _, days := range []int{-1, 0, 1, 366, 1000000} {
		copy := req
		copy.ValidityDays = days
		if validateNamespaceAccess(copy) == nil {
			t.Fatalf("accepted lifetime %d", days)
		}
	}
}

func TestNamespaceAccessEncryptionBindsIdentityAndUsesRandomNonce(t *testing.T) {
	accessTestKey(t)
	g := accessTestGrant()
	m, err := newAccessMaterial(g.Username)
	if err != nil {
		t.Fatal(err)
	}
	g.CredentialCipher, err = sealAccessMaterial(g, m)
	if err != nil {
		t.Fatal(err)
	}
	second, err := sealAccessMaterial(g, m)
	if err != nil {
		t.Fatal(err)
	}
	if second == g.CredentialCipher || strings.Contains(g.CredentialCipher, "PRIVATE KEY") {
		t.Fatal("deterministic or plaintext private material")
	}
	opened, err := openAccessMaterial(g)
	if err != nil || !bytes.Equal(opened.PrivateKey, m.PrivateKey) {
		t.Fatal("encrypted credential did not round trip")
	}
	for _, mutate := range []func(*model.NamespaceAccessGrant){func(g *model.NamespaceAccessGrant) { g.ID = "another" }, func(g *model.NamespaceAccessGrant) { g.ClusterID++ }, func(g *model.NamespaceAccessGrant) { g.Username = "another" }, func(g *model.NamespaceAccessGrant) { g.Namespace = "production" }} {
		copy := *g
		mutate(&copy)
		if _, err := openAccessMaterial(&copy); err == nil {
			t.Fatal("credential could be transplanted")
		}
	}
	var envelope accessEnvelope
	_ = json.Unmarshal([]byte(g.CredentialCipher), &envelope)
	envelope.Data[len(envelope.Data)-1] ^= 1
	raw, _ := json.Marshal(envelope)
	g.CredentialCipher = string(raw)
	if _, err := openAccessMaterial(g); err == nil {
		t.Fatal("ciphertext tampering was accepted")
	}
}

func TestNamespaceAccessKeyringRotationRetainsDownloads(t *testing.T) {
	t.Setenv("OPSHUB_K8S_ACCESS_KEY", "")
	path := filepath.Join(t.TempDir(), "keyring.json")
	t.Setenv("OPSHUB_CREDENTIAL_KEYRING_FILE", path)
	key1, key2 := make([]byte, 32), make([]byte, 32)
	_, _ = rand.Read(key1)
	_, _ = rand.Read(key2)
	write := func(active string, keys map[string]string) {
		t.Helper()
		raw, _ := json.Marshal(map[string]any{"activeKeyId": active, "keys": keys})
		if err := os.WriteFile(path, raw, 0600); err != nil {
			t.Fatal(err)
		}
	}
	keys := map[string]string{"old": base64.StdEncoding.EncodeToString(key1)}
	write("old", keys)
	g := accessTestGrant()
	material, _ := newAccessMaterial(g.Username)
	var err error
	g.CredentialCipher, err = sealAccessMaterial(g, material)
	if err != nil {
		t.Fatal(err)
	}
	keys["new"] = base64.StdEncoding.EncodeToString(key2)
	write("new", keys)
	if _, err := openAccessMaterial(g); err != nil {
		t.Fatal("rotation broke old ciphertext", err)
	}
	delete(keys, "old")
	write("new", keys)
	if _, err := openAccessMaterial(g); !errors.Is(err, ErrNamespaceAccessKey) {
		t.Fatal("missing historical key did not fail closed")
	}
}

func TestNamespaceAccessCSRApprovalCannotApproveForeignRequest(t *testing.T) {
	g := accessTestGrant()
	material, _ := newAccessMaterial(g.Username)
	client := fake.NewClientset()
	client.PrependReactor("update", "certificatesigningrequests", func(action ktesting.Action) (bool, runtime.Object, error) {
		if action.GetSubresource() != "approval" {
			return false, nil, nil
		}
		csr := action.(ktesting.UpdateAction).GetObject().(*certificatesv1.CertificateSigningRequest)
		if !validAccessCSR(csr, g, material) {
			t.Fatal("foreign CSR approved")
		}
		issued, _, _ := signAccessTestCertificate(t, material, nil)
		csr.Status.Certificate = issued.Certificate
		if err := client.Tracker().Update(certificatesv1.SchemeGroupVersion.WithResource("certificatesigningrequests"), csr, ""); err != nil {
			t.Fatal(err)
		}
		return true, csr, nil
	})
	certificate, err := issueAccessCertificate(context.Background(), client, g, material, func(context.Context) error { return nil })
	if err != nil || len(certificate) == 0 {
		t.Fatal("CSR was not signed", err)
	}
	csr, _ := client.CertificatesV1().CertificateSigningRequests().Get(context.Background(), accessCSRName(g), metav1.GetOptions{})
	if csr.Spec.SignerName != certificatesv1.KubeAPIServerClientSignerName || *csr.Spec.ExpirationSeconds != 90*86400 {
		t.Fatal("wrong signer or lifetime")
	}
	csr.Spec.Request = []byte("foreign CSR")
	_ = client.Tracker().Update(certificatesv1.SchemeGroupVersion.WithResource("certificatesigningrequests"), csr, "")
	client.ClearActions()
	if _, err := issueAccessCertificate(context.Background(), client, g, material, func(context.Context) error { return nil }); err == nil {
		t.Fatal("foreign CSR accepted")
	}
	for _, a := range client.Actions() {
		if a.GetVerb() != "get" {
			t.Fatal("foreign CSR was mutated")
		}
	}
}

func TestNamespaceAccessExportsIndependentCertificateAndAuthenticatesWithIt(t *testing.T) {
	for _, identityVersion := range []string{"v1", "v1beta1", "v1alpha1", "legacy"} {
		t.Run(identityVersion, func(t *testing.T) {
			g := accessTestGrant()
			material, _ := newAccessMaterial(g.Username)
			material, clientCA, _ := signAccessTestCertificate(t, material, nil)
			pool := x509.NewCertPool()
			pool.AddCert(clientCA)
			requests := 0
			identityRequests := 0
			server := httptest.NewUnstartedServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				requests++
				if r.Header.Get("Authorization") != "" || r.Header.Get("Impersonate-User") != "" {
					t.Error("administrator authentication leaked")
				}
				if len(r.TLS.VerifiedChains) == 0 || r.TLS.PeerCertificates[0].Subject.CommonName != g.Username {
					t.Error("request did not use issued user certificate")
				}
				w.Header().Set("Content-Type", "application/json")
				switch r.URL.Path {
				case "/apis/authentication.k8s.io/v1", "/apis/authentication.k8s.io/v1beta1", "/apis/authentication.k8s.io/v1alpha1":
					version := strings.TrimPrefix(r.URL.Path, "/apis/authentication.k8s.io/")
					resources := []metav1.APIResource{{Name: "tokenreviews", Kind: "TokenReview", Verbs: metav1.Verbs{"create"}}}
					if version == identityVersion {
						resources = append(resources, metav1.APIResource{Name: "selfsubjectreviews", Kind: "SelfSubjectReview", Verbs: metav1.Verbs{"create"}})
					} else if version != "v1" {
						w.WriteHeader(http.StatusNotFound)
						_ = json.NewEncoder(w).Encode(&metav1.Status{TypeMeta: metav1.TypeMeta{APIVersion: "v1", Kind: "Status"}, Reason: metav1.StatusReasonNotFound, Code: http.StatusNotFound})
						return
					}
					_ = json.NewEncoder(w).Encode(&metav1.APIResourceList{GroupVersion: "authentication.k8s.io/" + version, APIResources: resources})
				case "/apis/authentication.k8s.io/v1/selfsubjectreviews", "/apis/authentication.k8s.io/v1beta1/selfsubjectreviews", "/apis/authentication.k8s.io/v1alpha1/selfsubjectreviews":
					identityRequests++
					if identityVersion == "legacy" || !strings.Contains(r.URL.Path, "/"+identityVersion+"/") {
						t.Error("called an unavailable identity API")
						w.WriteHeader(http.StatusForbidden)
						return
					}
					_ = json.NewEncoder(w).Encode(&authenticationv1.SelfSubjectReview{TypeMeta: metav1.TypeMeta{APIVersion: "authentication.k8s.io/" + identityVersion, Kind: "SelfSubjectReview"}, Status: authenticationv1.SelfSubjectReviewStatus{UserInfo: authenticationv1.UserInfo{Username: g.Username, Groups: []string{"system:authenticated"}}}})
				case "/apis/authorization.k8s.io/v1/selfsubjectaccessreviews":
					var review authorizationv1.SelfSubjectAccessReview
					body, _ := io.ReadAll(r.Body)
					if err := runtime.DecodeInto(scheme.Codecs.UniversalDeserializer(), body, &review); err != nil {
						t.Error("cannot decode access review", err)
						http.Error(w, "invalid review", http.StatusBadRequest)
						return
					}
					a := review.Spec.ResourceAttributes
					review.TypeMeta = metav1.TypeMeta{APIVersion: "authorization.k8s.io/v1", Kind: "SelfSubjectAccessReview"}
					review.Status.Allowed = a.Namespace == g.Namespace && a.Resource == "pods" && a.Verb == "list"
					_ = json.NewEncoder(w).Encode(&review)
				default:
					t.Errorf("unexpected endpoint %s", r.URL.Path)
					http.NotFound(w, r)
				}
			}))
			server.TLS = &tls.Config{ClientAuth: tls.RequireAndVerifyClientCert, ClientCAs: pool, MinVersion: tls.VersionTLS12}
			server.StartTLS()
			defer server.Close()
			admin := &rest.Config{Host: server.URL, BearerToken: "ADMIN-TOKEN-MUST-NOT-LEAK", Impersonate: rest.ImpersonationConfig{UserName: "admin"}, TLSClientConfig: rest.TLSClientConfig{Insecure: true, CAData: pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: server.Certificate().Raw}), CertData: []byte("ADMIN-CERT"), KeyData: []byte("ADMIN-KEY")}}
			content, err := accessKubeconfig(g, admin, material)
			if err != nil {
				t.Fatal(err)
			}
			cfg, err := clientcmd.Load(content)
			if err != nil {
				t.Fatal(err)
			}
			if cfg.CurrentContext != "laiying@ids-service-dev" || cfg.Contexts[cfg.CurrentContext].Namespace != g.Namespace || cfg.AuthInfos[g.Username].Token != "" || cfg.Clusters["kubernetes"].InsecureSkipTLSVerify || bytes.Contains(content, []byte("ADMIN-")) {
				t.Fatal("export has wrong context or leaked administrator settings")
			}
			if err := verifyAccessKubeconfig(context.Background(), content, g, "view"); err != nil {
				t.Fatal(err)
			}
			if requests < 8 {
				t.Fatal("expected actual certificate authentication and permission checks")
			}
			if (identityVersion == "legacy" && identityRequests != 0) || (identityVersion != "legacy" && identityRequests != 1) {
				t.Fatalf("unexpected number of identity requests: %d", identityRequests)
			}
			material, _, _ = signAccessTestCertificate(t, material, []string{"system:masters"})
			if _, err := accessKubeconfig(g, admin, material); err == nil {
				t.Fatal("privileged organization escaped certificate validation")
			}
			// Check the verifier too: a caller must not be able to bypass certificate
			// identity validation by supplying an already assembled kubeconfig.
			cfg.AuthInfos[g.Username].ClientCertificateData = material.Certificate
			invalid, err := clientcmd.Write(*cfg)
			if err != nil {
				t.Fatal(err)
			}
			before := requests
			if err := verifyAccessKubeconfig(context.Background(), invalid, g, "view"); err == nil || requests != before {
				t.Fatal("invalid certificate reached the cluster verifier", err)
			}
		})
	}
}

func TestNamespaceAccessBindingLifecycleUsesNamespaceAndPreservesForeignResources(t *testing.T) {
	g := accessTestGrant()
	ctx := context.Background()
	check := func(context.Context) error { return nil }
	client := fake.NewClientset()
	for _, role := range []string{"edit", "view"} {
		if err := ensureAccessBinding(ctx, client, g, role, check); err != nil {
			t.Fatal(err)
		}
	}
	if err := removeAccessBinding(ctx, client, g, "edit", check); err != nil {
		t.Fatal(err)
	}
	if err := checkAccessBinding(ctx, client, g, "view"); err != nil {
		t.Fatal(err)
	}
	for _, action := range client.Actions() {
		if action.GetResource().Resource == "clusterrolebindings" {
			t.Fatal("namespace grant wrote cluster-wide binding")
		}
	}
	if err := cleanupAccessBindings(ctx, client, g, check); err != nil {
		t.Fatal(err)
	}
	if bindings, _ := client.RbacV1().RoleBindings(g.Namespace).List(ctx, metav1.ListOptions{}); len(bindings.Items) != 0 {
		t.Fatal("revocation left permissions")
	}
	foreign := expectedAccessBinding(g, "view")
	foreign.Subjects[0].Name = "someone-else"
	_, _ = client.RbacV1().RoleBindings(g.Namespace).Create(ctx, foreign, metav1.CreateOptions{})
	if err := removeAccessBinding(ctx, client, g, "view", check); err == nil {
		t.Fatal("foreign resource was deleted")
	}
	if _, err := client.RbacV1().RoleBindings(g.Namespace).Get(ctx, foreign.Name, metav1.GetOptions{}); err != nil {
		t.Fatal("foreign binding lost")
	}
}

func TestNamespaceAccessFailedRevocationNeverReportsSuccess(t *testing.T) {
	for _, mode := range []string{"forbidden", "still-present", "lost-lease"} {
		t.Run(mode, func(t *testing.T) {
			g := accessTestGrant()
			client := fake.NewClientset(expectedAccessBinding(g, "view"))
			check := func(context.Context) error { return nil }
			switch mode {
			case "forbidden":
				client.PrependReactor("delete", "rolebindings", func(ktesting.Action) (bool, runtime.Object, error) {
					return true, nil, k8serrors.NewForbidden(schema.GroupResource{Group: rbacv1.GroupName, Resource: "rolebindings"}, accessBindingName(g, "view"), errors.New("denied"))
				})
			case "still-present":
				client.PrependReactor("delete", "rolebindings", func(ktesting.Action) (bool, runtime.Object, error) { return true, nil, nil })
			case "lost-lease":
				check = func(context.Context) error { return ErrResourceOperationLeaseLost }
			}
			if err := cleanupAccessBindings(context.Background(), client, g, check); err == nil {
				t.Fatal("uncertain revocation claimed success")
			}
		})
	}
}

func TestNamespaceAccessIdentityRejectsUntrackedAndGroupGrants(t *testing.T) {
	g := accessTestGrant()
	for _, binding := range []runtime.Object{
		&rbacv1.RoleBinding{ObjectMeta: metav1.ObjectMeta{Name: "outside", Namespace: "production"}, Subjects: []rbacv1.Subject{{Kind: "User", Name: g.Username}}, RoleRef: rbacv1.RoleRef{Kind: "ClusterRole", Name: "view"}},
		&rbacv1.ClusterRoleBinding{ObjectMeta: metav1.ObjectMeta{Name: "global"}, Subjects: []rbacv1.Subject{{Kind: "Group", Name: "system:authenticated"}}, RoleRef: rbacv1.RoleRef{Kind: "ClusterRole", Name: "cluster-admin"}},
		&rbacv1.ClusterRoleBinding{ObjectMeta: metav1.ObjectMeta{Name: "global-user"}, Subjects: []rbacv1.Subject{{Kind: "User", Name: g.Username}}, RoleRef: rbacv1.RoleRef{Kind: "ClusterRole", Name: "view"}},
	} {
		if err := checkAccessIdentity(context.Background(), fake.NewClientset(binding), g, []model.NamespaceAccessGrant{*g}); !errors.Is(err, ErrNamespaceAccessIdentity) {
			t.Fatal("untracked identity accepted", err)
		}
	}
	if err := checkAccessIdentity(context.Background(), fake.NewClientset(expectedAccessBinding(g, "view")), g, []model.NamespaceAccessGrant{*g}); err != nil {
		t.Fatal("owned binding rejected", err)
	}
}

// Match the public metrics binding observed in Kuboard, independently of the
// implementation constants so broadening the exception cannot weaken tests.
func kuboardMetricsAccessFixture() (*rbacv1.RoleBinding, *rbacv1.Role) {
	binding := &rbacv1.RoleBinding{
		ObjectMeta: metav1.ObjectMeta{Name: "system:authenticated-rolebinding-metrics-scraper", Namespace: "kuboard"},
		Subjects:   []rbacv1.Subject{{APIGroup: rbacv1.GroupName, Kind: "Group", Name: "system:authenticated"}},
		RoleRef:    rbacv1.RoleRef{APIGroup: rbacv1.GroupName, Kind: "Role", Name: "metrics-scraper"},
	}
	role := &rbacv1.Role{
		ObjectMeta: metav1.ObjectMeta{Name: "metrics-scraper", Namespace: "kuboard"},
		Rules: []rbacv1.PolicyRule{{APIGroups: []string{""}, Resources: []string{"services/proxy"},
			ResourceNames: []string{"http:metrics-scraper:8000"}, Verbs: []string{"get"}}},
	}
	return binding, role
}

func TestNamespaceAccessKuboardMetricsCompatibility(t *testing.T) {
	ctx := context.Background()
	g := accessTestGrant()
	binding, role := kuboardMetricsAccessFixture()
	client := fake.NewClientset(binding, role, expectedAccessBinding(g, "view"))
	if err := checkAccessIdentity(ctx, client, g, []model.NamespaceAccessGrant{*g}); err != nil {
		t.Fatal("Kuboard public metrics prevented a namespace grant", err)
	}
	notices, err := namespaceAccessNotices(ctx, client)
	if err != nil || len(notices) != 1 || !strings.Contains(notices[0], "http:metrics-scraper:8000") || !strings.Contains(notices[0], "其他命名空间") {
		t.Fatal("inherited proxy access was not disclosed", notices, err)
	}
	// A later download must reread the role rather than trusting its name or a
	// previously successful preflight. Keep the binding itself unchanged.
	role.Rules[0].ResourceNames = nil
	if _, err := client.RbacV1().Roles("kuboard").Update(ctx, role, metav1.UpdateOptions{}); err != nil {
		t.Fatal(err)
	}
	err = checkAccessIdentity(ctx, client, g, []model.NamespaceAccessGrant{*g})
	if !errors.Is(err, ErrNamespaceAccessIdentity) {
		t.Fatal("a changed role silently allowed proxying every service", err)
	}
	for _, detail := range []string{"RoleBinding", "kuboard/" + binding.Name, "system:authenticated", "Role metrics-scraper"} {
		if !strings.Contains(accessFailureMessage(err), detail) {
			t.Fatalf("task failure lost useful conflict detail %q: %v", detail, err)
		}
	}
	if notices, err := namespaceAccessNotices(ctx, client); err != nil || len(notices) != 0 {
		t.Fatal("unsafe rule still advertised as compatible", notices, err)
	}
}

func TestNamespaceAccessKuboardExceptionCannotHideOtherPermissions(t *testing.T) {
	for _, tc := range []struct {
		name   string
		change func(*rbacv1.RoleBinding, *rbacv1.Role)
	}{
		{"write", func(_ *rbacv1.RoleBinding, r *rbacv1.Role) { r.Rules[0].Verbs = []string{"get", "create"} }},
		{"wildcard-verb", func(_ *rbacv1.RoleBinding, r *rbacv1.Role) { r.Rules[0].Verbs = []string{"*"} }},
		{"wildcard-resource", func(_ *rbacv1.RoleBinding, r *rbacv1.Role) { r.Rules[0].Resources = []string{"*"} }},
		{"secrets", func(_ *rbacv1.RoleBinding, r *rbacv1.Role) {
			r.Rules = append(r.Rules, rbacv1.PolicyRule{APIGroups: []string{""}, Resources: []string{"secrets"}, Verbs: []string{"get"}})
		}},
		{"other-service", func(_ *rbacv1.RoleBinding, r *rbacv1.Role) {
			r.Rules[0].ResourceNames = []string{"http:other-service:8000"}
		}},
		{"extra-service", func(_ *rbacv1.RoleBinding, r *rbacv1.Role) {
			r.Rules[0].ResourceNames = append(r.Rules[0].ResourceNames, "http:other-service:8000")
		}},
		{"all-services", func(_ *rbacv1.RoleBinding, r *rbacv1.Role) { r.Rules[0].ResourceNames = nil }},
		{"api-group", func(_ *rbacv1.RoleBinding, r *rbacv1.Role) { r.Rules[0].APIGroups = []string{"*"} }},
		{"nonresource-url", func(_ *rbacv1.RoleBinding, r *rbacv1.Role) { r.Rules[0].NonResourceURLs = []string{"/metrics"} }},
		{"other-namespace", func(b *rbacv1.RoleBinding, r *rbacv1.Role) { b.Namespace = "production"; r.Namespace = "production" }},
		{"other-binding", func(b *rbacv1.RoleBinding, _ *rbacv1.Role) { b.Name = "unreviewed-metrics-binding" }},
		{"cluster-role", func(b *rbacv1.RoleBinding, _ *rbacv1.Role) { b.RoleRef.Kind = "ClusterRole" }},
		{"other-role", func(b *rbacv1.RoleBinding, _ *rbacv1.Role) { b.RoleRef.Name = "admin" }},
		{"binding-api-group", func(b *rbacv1.RoleBinding, _ *rbacv1.Role) { b.RoleRef.APIGroup = "other.io" }},
		{"user-binding", func(b *rbacv1.RoleBinding, _ *rbacv1.Role) {
			b.Subjects = []rbacv1.Subject{{APIGroup: rbacv1.GroupName, Kind: "User", Name: "laiying"}}
		}},
		{"extra-subject", func(b *rbacv1.RoleBinding, _ *rbacv1.Role) {
			b.Subjects = append(b.Subjects, rbacv1.Subject{Kind: "User", Name: "laiying"})
		}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			binding, role := kuboardMetricsAccessFixture()
			tc.change(binding, role)
			err := checkAccessIdentity(context.Background(), fake.NewClientset(binding, role), accessTestGrant(), nil)
			if !errors.Is(err, ErrNamespaceAccessIdentity) || !strings.Contains(accessFailureMessage(err), binding.Name) {
				t.Fatal("unexpected authorization accepted or conflict location omitted", err)
			}
		})
	}
	// The exception must not short-circuit the rest of the identity scan.
	binding, role := kuboardMetricsAccessFixture()
	outside := expectedAccessBinding(accessTestGrant(), "view")
	outside.Name = "unmanaged-user-access"
	err := checkAccessIdentity(context.Background(), fake.NewClientset(binding, role, outside), accessTestGrant(), nil)
	if !errors.Is(err, ErrNamespaceAccessIdentity) || !strings.Contains(accessFailureMessage(err), outside.Name) {
		t.Fatal("compatible metrics masked a separate unmanaged grant", err)
	}
}

func TestNamespaceAccessKuboardPreflightFailsClosedWhenRoleUnreadable(t *testing.T) {
	ctx := context.Background()
	if notices, err := namespaceAccessNotices(ctx, fake.NewClientset()); err != nil || len(notices) != 0 {
		t.Fatal("cluster without Kuboard was affected", notices, err)
	}
	binding, role := kuboardMetricsAccessFixture()
	client := fake.NewClientset(binding, role)
	client.PrependReactor("get", "roles", func(ktesting.Action) (bool, runtime.Object, error) {
		return true, nil, errors.New("PRIVATE KEY upstream body")
	})
	for _, err := range []error{func() error { _, err := namespaceAccessNotices(ctx, client); return err }(), checkAccessIdentity(ctx, client, accessTestGrant(), nil)} {
		if err == nil || strings.Contains(accessFailureMessage(err), "PRIVATE KEY") {
			t.Fatal("unreadable role accepted or raw error leaked", err)
		}
	}
}

func TestNamespaceAccessVerifierRejectsAdditionalEffectivePrivileges(t *testing.T) {
	g := accessTestGrant()
	client := fake.NewClientset()
	client.Resources = []*metav1.APIResourceList{{GroupVersion: "authentication.k8s.io/v1", APIResources: []metav1.APIResource{{Name: "selfsubjectreviews"}}}}
	client.PrependReactor("create", "selfsubjectreviews", func(ktesting.Action) (bool, runtime.Object, error) {
		return true, &authenticationv1.SelfSubjectReview{Status: authenticationv1.SelfSubjectReviewStatus{UserInfo: authenticationv1.UserInfo{Username: g.Username}}}, nil
	})
	client.PrependReactor("create", "selfsubjectaccessreviews", func(action ktesting.Action) (bool, runtime.Object, error) {
		review := action.(ktesting.CreateAction).GetObject().(*authorizationv1.SelfSubjectAccessReview)
		a := review.Spec.ResourceAttributes
		review.Status.Allowed = a.Resource == "pods" || a.Resource == "secrets" // Unexpected Secret and cross-namespace reads.
		return true, review, nil
	})
	if err := verifyAccessClient(context.Background(), client, g, "view"); err == nil {
		t.Fatal("overprivileged identity was distributed")
	}
}

func TestNamespaceAccessDownloadGateAndPublicJSON(t *testing.T) {
	future := time.Now().Add(time.Hour)
	past := time.Now().Add(-time.Hour)
	for _, tc := range []struct {
		state, status string
		expires       *time.Time
		download      bool
	}{
		{"active", model.ResourceOperationSucceeded, &future, true},
		{"active", model.ResourceOperationRunning, &future, false},
		{"active", model.ResourceOperationNeedsAttention, &future, false},
		{"active", model.ResourceOperationFailed, &future, false},
		{"active", model.ResourceOperationSucceeded, &past, false},
		{"revoked", model.ResourceOperationSucceeded, &future, false},
		{"issuing", model.ResourceOperationRunning, nil, false},
	} {
		g := accessTestGrant()
		g.State = tc.state
		g.ExpiresAt = tc.expires
		g.CredentialCipher = "PRIVATE-MATERIAL"
		g.RequestKey = "PRIVATE-REQUEST"
		decorateAccessGrant(g, &model.ResourceOperation{Status: tc.status})
		if g.CanDownload != tc.download {
			t.Fatalf("wrong gate for %s/%s", tc.state, tc.status)
		}
		if tc.state == "active" && tc.status == model.ResourceOperationRunning && g.State != "authorizing" {
			t.Fatal("polling would stop before the task commits its result")
		}
		raw, _ := json.Marshal(g)
		if strings.Contains(string(raw), "PRIVATE-") || strings.Contains(string(raw), "credentialCipher") {
			t.Fatal("list leaked private fields")
		}
	}
}

func TestNamespaceAccessAuthenticatedDefaultsCannotHideBusinessPermissions(t *testing.T) {
	role := &rbacv1.ClusterRole{Rules: []rbacv1.PolicyRule{{APIGroups: []string{"authorization.k8s.io"}, Resources: []string{"selfsubjectaccessreviews", "selfsubjectrulesreviews"}, Verbs: []string{"create"}}, {NonResourceURLs: []string{"/api", "/apis/*", "/openapi/*", "/version"}, Verbs: []string{"get"}}}}
	if !safeAuthenticatedAccessRole(role) {
		t.Fatal("normal API discovery was rejected")
	}
	role.Rules = append(role.Rules, rbacv1.PolicyRule{APIGroups: []string{""}, Resources: []string{"secrets"}, Verbs: []string{"get"}})
	if safeAuthenticatedAccessRole(role) {
		t.Fatal("modified system role hid additional Secret access")
	}
	role.Rules = []rbacv1.PolicyRule{{NonResourceURLs: []string{"*"}, Verbs: []string{"get"}}}
	if safeAuthenticatedAccessRole(role) {
		t.Fatal("wildcard discovery exposed arbitrary nonresource endpoints")
	}
}

func TestNamespaceAccessFailedRevokeCannotRetryAsProvision(t *testing.T) {
	for _, action := range []string{"create", "update", "retry", "revoke"} {
		for _, status := range []string{model.ResourceOperationFailed, model.ResourceOperationCancelled} {
			g := accessTestGrant()
			g.State = "revoking"
			payload, _ := json.Marshal(accessOperationPayload{GrantID: g.ID, Action: action, RoleName: g.RoleName})
			decorateAccessGrant(g, &model.ResourceOperation{Status: status, Payload: payload})
			if g.CanDownload || !g.CanManage || g.CanRetry != (action != "revoke") {
				t.Fatalf("incorrect retry controls for %s/%s", action, status)
			}
		}
	}
}

func TestNamespaceAccessCSRDeniedDoesNotBecomeDownloadable(t *testing.T) {
	g := accessTestGrant()
	material, _ := newAccessMaterial(g.Username)
	ttl := int32(g.ValidityDays * 86400)
	csr := &certificatesv1.CertificateSigningRequest{ObjectMeta: metav1.ObjectMeta{Name: accessCSRName(g), Labels: map[string]string{accessGrantLabel: g.ID}}, Spec: certificatesv1.CertificateSigningRequestSpec{Request: material.CSR, SignerName: certificatesv1.KubeAPIServerClientSignerName, ExpirationSeconds: &ttl, Usages: []certificatesv1.KeyUsage{certificatesv1.UsageClientAuth}}, Status: certificatesv1.CertificateSigningRequestStatus{Conditions: []certificatesv1.CertificateSigningRequestCondition{{Type: certificatesv1.CertificateDenied, Status: corev1.ConditionTrue}}}}
	client := fake.NewClientset(csr)
	if _, err := issueAccessCertificate(context.Background(), client, g, material, func(context.Context) error { return nil }); err == nil {
		t.Fatal("denied CSR succeeded")
	}
	for _, a := range client.Actions() {
		if a.GetVerb() != "get" {
			t.Fatal("denied CSR was approved")
		}
	}
}
