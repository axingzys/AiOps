package service

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/ydcloud-dy/opshub/plugins/kubernetes/model"
	authorizationv1 "k8s.io/api/authorization/v1"
	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/client-go/rest"
)

func TestServiceAccessConfigurationRequiresDifferentHostAndLoopback(t *testing.T) {
	for _, item := range []struct {
		name, origin, public, listen string
		valid                        bool
	}{{"valid", "https://access.example.net", "https://ops.example.com", "127.0.0.1:18091", true}, {"port-is-not-isolation", "https://ops.example.com:8443", "https://ops.example.com", "127.0.0.1:18091", false}, {"trailing-dot-is-not-isolation", "https://ops.example.com.", "https://ops.example.com", "127.0.0.1:18091", false}, {"plaintext", "http://access.example.net", "https://ops.example.com", "127.0.0.1:18091", false}, {"public-listener", "https://access.example.net", "https://ops.example.com", "0.0.0.0:18091", false}, {"path", "https://access.example.net/proxy", "https://ops.example.com", "127.0.0.1:18091", false}} {
		t.Run(item.name, func(t *testing.T) {
			t.Setenv("OPSHUB_SERVICE_ACCESS_ORIGIN", item.origin)
			t.Setenv("OPSHUB_PUBLIC_ORIGIN", item.public)
			t.Setenv("OPSHUB_SERVICE_ACCESS_LISTEN_ADDR", item.listen)
			gateway, err := NewServiceAccessGatewayFromEnv(nil, &ClusterService{})
			if (err == nil) != item.valid || gateway.Configuration().Enabled {
				t.Fatalf("config accepted=%v enabled=%v", err == nil, gateway.Configuration().Enabled)
			}
		})
	}
	t.Setenv("OPSHUB_SERVICE_ACCESS_ORIGIN", "")
	gateway, err := NewServiceAccessGatewayFromEnv(nil, &ClusterService{})
	if err != nil || gateway.Configuration().Enabled {
		t.Fatal("unconfigured gateway must be safely disabled")
	}
}

func TestServiceAccessTargetRejectsExternalOrAmbiguousPorts(t *testing.T) {
	session := &model.ServiceAccessSession{ServiceUID: "original", Port: 8080, Protocol: "http"}
	base := &corev1.Service{ObjectMeta: metav1.ObjectMeta{UID: "original"}, Spec: corev1.ServiceSpec{Selector: map[string]string{"app": "demo"}, Ports: []corev1.ServicePort{{Name: "http-web", Port: 8080, Protocol: corev1.ProtocolTCP}}}}
	if err := validateServiceAccessTarget(base, session); err != nil {
		t.Fatal(err)
	}
	for _, mutate := range []func(*corev1.Service){func(s *corev1.Service) { s.UID = "replaced" }, func(s *corev1.Service) { s.Spec.Type = corev1.ServiceTypeExternalName }, func(s *corev1.Service) { s.Spec.Selector = nil }, func(s *corev1.Service) { s.Spec.Ports[0].Name = "redis" }, func(s *corev1.Service) { s.Spec.Ports[0].Name = "https-admin" }, func(s *corev1.Service) { s.Spec.Ports[0].Protocol = corev1.ProtocolUDP }, func(s *corev1.Service) { v := "kubernetes.io/h2c"; s.Spec.Ports[0].AppProtocol = &v }} {
		target := base.DeepCopy()
		mutate(target)
		if err := validateServiceAccessTarget(target, session); !errors.Is(err, ErrServiceAccessTarget) {
			t.Fatal("unsafe target accepted")
		}
	}
}

func TestServiceAccessPathAndRedirectCannotEscapeSession(t *testing.T) {
	origin, _ := url.Parse("https://access.example.net")
	for _, path := range []string{"/../api", "/%2e%2e/api", "/%252e%252e/api", "//attacker", "/a%2fb", "/a%5cb"} {
		parsed, err := url.Parse(path)
		if err == nil && serviceAccessPathAllowed(parsed) {
			t.Fatalf("unsafe path accepted: %q", path)
		}
	}
	for _, location := range []string{"https://attacker.example/path", "//attacker/path", "http://access.example.net/", "https://user@access.example.net/", "/bootstrap", "/?ticket=secret", "/../outside"} {
		if _, err := serviceAccessRedirect(location, origin, "session"); err == nil {
			t.Fatalf("unsafe redirect accepted: %s", location)
		}
	}
	if redirect, err := serviceAccessRedirect("https://access.example.net/status?view=summary", origin, "session"); err != nil || redirect != "/s/session/status?view=summary" {
		t.Fatal("safe dedicated-origin redirect rejected")
	}
	apiURL, _ := url.Parse("https://kubernetes.example/api/v1/namespaces/demo/services/http:app:8080/proxy/dir/page")
	businessURL, _ := url.Parse("/dir/page")
	for _, item := range []struct{ location, expected string }{{"next", "/s/session/dir/next"}, {"/api/v1/namespaces/demo/services/http:app:8080/proxy/status", "/s/session/status"}, {"https://kubernetes.example/api/v1/namespaces/demo/services/http:app:8080/proxy/status", "/s/session/status"}} {
		actual, err := serviceAccessRedirect(item.location, origin, "session", apiURL, businessURL)
		if err != nil || actual != item.expected {
			t.Fatalf("bound redirect=%q err=%v", actual, err)
		}
	}
	if _, err := serviceAccessRedirect("/api/v1/namespaces/other/services/http:other:8080/proxy/secret", origin, "session", apiURL, businessURL); err == nil {
		t.Fatal("different K8s proxy target accepted")
	}
	if _, err := serviceAccessRedirect("/s/different/status", origin, "session", apiURL, businessURL); err == nil {
		t.Fatal("different session redirect accepted")
	}
}

func TestServiceAccessListenerFailureCannotReportEnabled(t *testing.T) {
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer listener.Close()
	t.Setenv("OPSHUB_SERVICE_ACCESS_ORIGIN", "https://access.example.net")
	t.Setenv("OPSHUB_PUBLIC_ORIGIN", "https://ops.example.com")
	t.Setenv("OPSHUB_SERVICE_ACCESS_LISTEN_ADDR", listener.Addr().String())
	gateway, err := NewServiceAccessGatewayFromEnv(nil, &ClusterService{})
	if err != nil {
		t.Fatal(err)
	}
	if err := gateway.Start(context.Background()); err == nil || gateway.Configuration().Enabled {
		t.Fatal("failed listener advertised as enabled")
	}
}

func TestServiceAccessMySQLBootstrapIsolationProxyAndLiveClose(t *testing.T) {
	db := resourceOperationMySQLDB(t)
	if err := MigrateServiceAccessSessions(db); err != nil {
		t.Fatal(err)
	}
	var revoked atomic.Bool
	var proxyCalls atomic.Int32
	streamEntered, streamCancelled := make(chan struct{}), make(chan struct{})
	api := httptest.NewServer(http.HandlerFunc(func(writer http.ResponseWriter, request *http.Request) {
		writer.Header().Set("Content-Type", "application/json")
		switch {
		case request.URL.Path == "/api/v1/namespaces/demo/services/app":
			_ = json.NewEncoder(writer).Encode(&corev1.Service{TypeMeta: metav1.TypeMeta{APIVersion: "v1", Kind: "Service"}, ObjectMeta: metav1.ObjectMeta{Name: "app", Namespace: "demo", UID: "original"}, Spec: corev1.ServiceSpec{Selector: map[string]string{"app": "demo"}, Ports: []corev1.ServicePort{{Name: "http", Port: 8080, Protocol: corev1.ProtocolTCP}}}})
		case request.URL.Path == "/apis/authorization.k8s.io/v1/selfsubjectaccessreviews":
			var review authorizationv1.SelfSubjectAccessReview
			if json.NewDecoder(request.Body).Decode(&review) != nil {
				t.Error("invalid SAR")
			}
			attrs := review.Spec.ResourceAttributes
			if attrs.Resource != "services" || attrs.Subresource != "proxy" || attrs.Name != "http:app:8080" || attrs.Namespace != "demo" || attrs.Verb != "get" {
				t.Error("incorrect proxy SAR")
			}
			review.APIVersion = "authorization.k8s.io/v1"
			review.Kind = "SelfSubjectAccessReview"
			review.Status.Allowed = !revoked.Load()
			_ = json.NewEncoder(writer).Encode(&review)
		case strings.HasPrefix(request.URL.Path, "/api/v1/namespaces/demo/services/http:app:8080/proxy/"):
			proxyCalls.Add(1)
			if request.Header.Get("Authorization") != "Bearer kube-only" || request.Header.Get("Cookie") != "" || request.Header.Get("X-Forwarded-User") != "" || request.Header.Get("Origin") != "" || request.Header.Get("Sec-WebSocket-Protocol") != "" {
				t.Error("platform credentials/headers reached API proxy")
			}
			writer.Header().Set("Content-Type", "text/plain")
			writer.Header().Set("Set-Cookie", "attacker=bad")
			writer.Header().Set("Access-Control-Allow-Origin", "*")
			if strings.HasSuffix(request.URL.Path, "/redirect") {
				writer.Header().Set("Location", "https://attacker.example/escape")
				writer.WriteHeader(302)
				return
			}
			if strings.HasSuffix(request.URL.Path, "/stream") {
				writer.WriteHeader(200)
				writer.(http.Flusher).Flush()
				close(streamEntered)
				<-request.Context().Done()
				close(streamCancelled)
				return
			}
			_, _ = writer.Write([]byte("service response"))
		default:
			t.Errorf("unexpected API request: %s", request.URL.Path)
			http.NotFound(writer, request)
		}
	}))
	defer api.Close()
	origin, _ := url.Parse("https://access.example.net")
	public, _ := url.Parse("https://ops.example.com")
	gateway := &ServiceAccessGateway{db: db, origin: origin, publicOrigin: public, resolveConfig: func(_ context.Context, cluster, actor uint) (*rest.Config, error) {
		if actor != 987654340 || cluster != 1 {
			t.Fatal("actor binding mismatch")
		}
		return &rest.Config{Host: api.URL, BearerToken: "kube-only", ContentConfig: rest.ContentConfig{ContentType: "application/json"}}, nil
	}}
	gateway.listening.Store(true)
	created, err := gateway.Create(context.Background(), 987654340, 1, ServiceAccessRequest{Namespace: "demo", ServiceName: "app", ServiceUID: "original", Port: 8080, Protocol: "http", IdempotencyKey: uuid.NewString()})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		_ = db.Where("session_id = ?", created.Session.ID).Delete(&model.ServiceAccessEvent{}).Error
		_ = db.Where("id = ?", created.Session.ID).Delete(&model.ServiceAccessSession{}).Error
	})
	bootstrap := func(ticket, origin string) *httptest.ResponseRecorder {
		recorder := httptest.NewRecorder()
		request := httptest.NewRequest(http.MethodPost, "/bootstrap", strings.NewReader(url.Values{"ticket": {ticket}}.Encode()))
		request.Host = "access.example.net"
		request.Header.Set("Origin", origin)
		request.Header.Set("Content-Type", "application/x-www-form-urlencoded")
		gateway.ServeHTTP(recorder, request)
		return recorder
	}
	ticket := created.Bootstrap.Fields["ticket"]
	if response := bootstrap(ticket, "https://evil.example"); response.Code != 403 {
		t.Fatal("foreign bootstrap origin accepted")
	}
	opened := bootstrap(ticket, public.String())
	if opened.Code != 200 {
		t.Fatalf("bootstrap=%d %s", opened.Code, opened.Body.String())
	}
	cookies := opened.Result().Cookies()
	if len(cookies) != 1 || !cookies[0].Secure || !cookies[0].HttpOnly || cookies[0].SameSite != http.SameSiteStrictMode || cookies[0].Domain != "" || cookies[0].Path != "/" || cookies[0].Name != serviceAccessCookie {
		t.Fatal("cookie isolation failed")
	}
	if replay := bootstrap(ticket, public.String()); replay.Code != 403 {
		t.Fatal("bootstrap replay accepted")
	}
	if strings.Contains(opened.Body.String(), ticket) || strings.Contains(opened.Body.String(), cookies[0].Value) {
		t.Fatal("bootstrap page reflected credentials")
	}
	var stored model.ServiceAccessSession
	if err := db.First(&stored, "id = ?", created.Session.ID).Error; err != nil {
		t.Fatal(err)
	}
	if stored.BootstrapHash == ticket || stored.CookieHash == cookies[0].Value {
		t.Fatal("raw bearer persisted")
	}
	requestFor := func(method, path string) *http.Request {
		request := httptest.NewRequest(method, "/s/"+created.Session.ID+path, nil)
		request.Host = origin.Host
		request.AddCookie(cookies[0])
		request.AddCookie(&http.Cookie{Name: "opshub_session", Value: "platform-cookie"})
		request.Header.Set("Authorization", "Bearer PLATFORM_JWT")
		request.Header.Set("X-Forwarded-User", "admin")
		request.Header.Set("Origin", public.String())
		request.Header.Set("Sec-WebSocket-Protocol", "opshub-bearer.PLATFORM_JWT")
		return request
	}
	response := httptest.NewRecorder()
	gateway.ServeHTTP(response, requestFor(http.MethodGet, "/status"))
	if response.Code != 200 || response.Body.String() != "service response" || response.Header().Get("Set-Cookie") != "" || response.Header().Get("Access-Control-Allow-Origin") != "" || !strings.Contains(response.Header().Get("Content-Security-Policy"), "sandbox") {
		t.Fatalf("proxy isolation response=%d body=%s", response.Code, response.Body.String())
	}
	redirect := httptest.NewRecorder()
	gateway.ServeHTTP(redirect, requestFor(http.MethodGet, "/redirect"))
	if redirect.Code != 502 || redirect.Header().Get("Location") != "" {
		t.Fatal("external redirect escaped")
	}
	before := proxyCalls.Load()
	denied := httptest.NewRecorder()
	gateway.ServeHTTP(denied, requestFor(http.MethodPost, "/write"))
	if denied.Code != 405 || proxyCalls.Load() != before {
		t.Fatal("write forwarded")
	}
	revoked.Store(true)
	denied = httptest.NewRecorder()
	gateway.ServeHTTP(denied, requestFor(http.MethodGet, "/status"))
	if denied.Code != 403 || proxyCalls.Load() != before {
		t.Fatal("revoked access forwarded")
	}
	revoked.Store(false)
	done := make(chan struct{})
	go func() {
		defer close(done)
		gateway.ServeHTTP(httptest.NewRecorder(), requestFor(http.MethodGet, "/stream"))
	}()
	select {
	case <-streamEntered:
	case <-time.After(3 * time.Second):
		t.Fatal("stream did not start")
	}
	if _, err := gateway.CloseSession(context.Background(), 987654340, 1, created.Session.ID); err != nil {
		t.Fatal(err)
	}
	select {
	case <-streamCancelled:
	case <-time.After(8 * time.Second):
		t.Fatal("live close did not cancel upstream")
	}
	select {
	case <-done:
	case <-time.After(3 * time.Second):
		t.Fatal("stream handler leaked")
	}
	denied = httptest.NewRecorder()
	gateway.ServeHTTP(denied, requestFor(http.MethodGet, "/status"))
	if denied.Code != 403 {
		t.Fatal("closed cookie remains usable")
	}
	var events int64
	db.Model(&model.ServiceAccessEvent{}).Where("session_id = ?", created.Session.ID).Count(&events)
	if events < 5 {
		t.Fatal(fmt.Sprintf("missing access audit events: %d", events))
	}
}
