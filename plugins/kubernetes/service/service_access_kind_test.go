//go:build roadmap_kind

package service

import (
	"context"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/ydcloud-dy/opshub/plugins/kubernetes/model"
	authenticationv1 "k8s.io/api/authentication/v1"
	corev1 "k8s.io/api/core/v1"
	rbacv1 "k8s.io/api/rbac/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/util/intstr"
	"k8s.io/client-go/kubernetes"
	"k8s.io/client-go/rest"
	"k8s.io/client-go/tools/clientcmd"
)

func TestServiceAccessKindHTTPProxyCredentialsRBACAndUID(t *testing.T) {
	path, image := os.Getenv("OPSHUB_ROADMAP_KUBECONFIG"), os.Getenv("OPSHUB_DEBUG_TEST_IMAGE")
	if path == "" || image == "" {
		t.Skip("isolated kind and cached busybox image required")
	}
	raw, err := clientcmd.LoadFromFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if raw.CurrentContext != "kind-opshub-roadmap-ci" {
		t.Fatal("refusing non-roadmap cluster")
	}
	adminConfig, err := clientcmd.NewDefaultClientConfig(*raw, &clientcmd.ConfigOverrides{}).ClientConfig()
	if err != nil {
		t.Fatal(err)
	}
	admin, err := kubernetes.NewForConfig(adminConfig)
	if err != nil {
		t.Fatal(err)
	}
	db := resourceOperationMySQLDB(t)
	if err := MigrateServiceAccessSessions(db); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 90*time.Second)
	defer cancel()
	ns, err := admin.CoreV1().Namespaces().Create(ctx, &corev1.Namespace{ObjectMeta: metav1.ObjectMeta{GenerateName: "roadmap-service-"}}, metav1.CreateOptions{})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		cleanup, done := context.WithTimeout(context.Background(), 10*time.Second)
		defer done()
		_ = admin.CoreV1().Namespaces().Delete(cleanup, ns.Name, metav1.DeleteOptions{})
	})
	_, err = admin.CoreV1().ConfigMaps(ns.Name).Create(ctx, &corev1.ConfigMap{ObjectMeta: metav1.ObjectMeta{Name: "www"}, Data: map[string]string{"index": "<html><a href='/status'>status</a></html>", "status": "kind-service-ok", "echo": "#!/bin/sh\nprintf 'Content-Type: text/plain\\r\\n\\r\\n'\nprintf 'authorization=%s\\ncookie=%s\\nplatform-user=%s\\n' \"$HTTP_AUTHORIZATION\" \"$HTTP_COOKIE\" \"$HTTP_X_FORWARDED_USER\"\n", "redirect": "#!/bin/sh\nprintf 'Status: 302 Found\\r\\nLocation: /status\\r\\nContent-Type: text/plain\\r\\n\\r\\n'\n"}}, metav1.CreateOptions{})
	if err != nil {
		t.Fatal(err)
	}
	mode := int32(0755)
	_, err = admin.CoreV1().Pods(ns.Name).Create(ctx, &corev1.Pod{ObjectMeta: metav1.ObjectMeta{Name: "http", Labels: map[string]string{"app": "http"}}, Spec: corev1.PodSpec{Containers: []corev1.Container{{Name: "http", Image: image, ImagePullPolicy: corev1.PullIfNotPresent, Command: []string{"/bin/httpd", "-f", "-p", "8080", "-h", "/www"}, VolumeMounts: []corev1.VolumeMount{{Name: "www", MountPath: "/www"}}, ReadinessProbe: &corev1.Probe{ProbeHandler: corev1.ProbeHandler{HTTPGet: &corev1.HTTPGetAction{Path: "/status", Port: intstr.FromInt32(8080)}}, PeriodSeconds: 1}}}, Volumes: []corev1.Volume{{Name: "www", VolumeSource: corev1.VolumeSource{ConfigMap: &corev1.ConfigMapVolumeSource{LocalObjectReference: corev1.LocalObjectReference{Name: "www"}, DefaultMode: &mode, Items: []corev1.KeyToPath{{Key: "index", Path: "index.html"}, {Key: "status", Path: "status"}, {Key: "echo", Path: "cgi-bin/echo"}, {Key: "redirect", Path: "cgi-bin/redirect"}}}}}}}}, metav1.CreateOptions{})
	if err != nil {
		t.Fatal(err)
	}
	serviceInput := func() *corev1.Service {
		return &corev1.Service{ObjectMeta: metav1.ObjectMeta{Name: "app"}, Spec: corev1.ServiceSpec{Selector: map[string]string{"app": "http"}, Ports: []corev1.ServicePort{{Name: "http", Port: 8080, TargetPort: intstr.FromInt32(8080), Protocol: corev1.ProtocolTCP}}}}
	}
	target, err := admin.CoreV1().Services(ns.Name).Create(ctx, serviceInput(), metav1.CreateOptions{})
	if err != nil {
		t.Fatal(err)
	}
	for {
		pod, e := admin.CoreV1().Pods(ns.Name).Get(ctx, "http", metav1.GetOptions{})
		if e != nil {
			t.Fatal(e)
		}
		if len(pod.Status.ContainerStatuses) > 0 && pod.Status.ContainerStatuses[0].Ready {
			break
		}
		select {
		case <-ctx.Done():
			t.Fatal("HTTP fixture not ready")
		case <-time.After(250 * time.Millisecond):
		}
	}
	_, err = admin.CoreV1().ServiceAccounts(ns.Name).Create(ctx, &corev1.ServiceAccount{ObjectMeta: metav1.ObjectMeta{Name: "viewer"}}, metav1.CreateOptions{})
	if err != nil {
		t.Fatal(err)
	}
	_, err = admin.RbacV1().Roles(ns.Name).Create(ctx, &rbacv1.Role{ObjectMeta: metav1.ObjectMeta{Name: "proxy-reader"}, Rules: []rbacv1.PolicyRule{{APIGroups: []string{""}, Resources: []string{"services", "services/proxy"}, Verbs: []string{"get"}}}}, metav1.CreateOptions{})
	if err != nil {
		t.Fatal(err)
	}
	newBinding := func() *rbacv1.RoleBinding {
		return &rbacv1.RoleBinding{ObjectMeta: metav1.ObjectMeta{Name: "reader"}, RoleRef: rbacv1.RoleRef{APIGroup: "rbac.authorization.k8s.io", Kind: "Role", Name: "proxy-reader"}, Subjects: []rbacv1.Subject{{Kind: "ServiceAccount", Name: "viewer", Namespace: ns.Name}}}
	}
	if _, err := admin.RbacV1().RoleBindings(ns.Name).Create(ctx, newBinding(), metav1.CreateOptions{}); err != nil {
		t.Fatal(err)
	}
	ttl := int64(600)
	token, err := admin.CoreV1().ServiceAccounts(ns.Name).CreateToken(ctx, "viewer", &authenticationv1.TokenRequest{Spec: authenticationv1.TokenRequestSpec{ExpirationSeconds: &ttl}}, metav1.CreateOptions{})
	if err != nil {
		t.Fatal(err)
	}
	actorConfig := rest.CopyConfig(adminConfig)
	actorConfig.CertData = nil
	actorConfig.KeyData = nil
	actorConfig.CertFile = ""
	actorConfig.KeyFile = ""
	actorConfig.BearerToken = token.Status.Token
	origin, _ := url.Parse("https://access.example.net")
	public, _ := url.Parse("https://ops.example.com")
	gateway := &ServiceAccessGateway{db: db, origin: origin, publicOrigin: public, resolveConfig: func(context.Context, uint, uint) (*rest.Config, error) { return actorConfig, nil }}
	gateway.listening.Store(true)
	created, err := gateway.Create(ctx, 987654341, 1, ServiceAccessRequest{Namespace: ns.Name, ServiceName: "app", ServiceUID: string(target.UID), Port: 8080, Protocol: "http", IdempotencyKey: ns.Name})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		_ = db.Where("session_id = ?", created.Session.ID).Delete(&model.ServiceAccessEvent{}).Error
		_ = db.Where("id = ?", created.Session.ID).Delete(&model.ServiceAccessSession{}).Error
	})
	bootstrapRequest := httptest.NewRequest(http.MethodPost, "/bootstrap", strings.NewReader(url.Values{"ticket": {created.Bootstrap.Fields["ticket"]}}.Encode()))
	bootstrapRequest.Host = origin.Host
	bootstrapRequest.Header.Set("Origin", public.String())
	bootstrapRequest.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	opened := httptest.NewRecorder()
	gateway.ServeHTTP(opened, bootstrapRequest)
	if opened.Code != 200 {
		t.Fatalf("bootstrap status=%d", opened.Code)
	}
	cookie := opened.Result().Cookies()[0]
	request := func(path string) *httptest.ResponseRecorder {
		req := httptest.NewRequest(http.MethodGet, "/s/"+created.Session.ID+path, nil)
		req.Host = origin.Host
		req.AddCookie(cookie)
		req.AddCookie(&http.Cookie{Name: "opshub_session", Value: "PLATFORM_COOKIE_SENTINEL"})
		req.Header.Set("Authorization", "Bearer PLATFORM_TOKEN_SENTINEL")
		req.Header.Set("X-Forwarded-User", "PLATFORM_USER_SENTINEL")
		response := httptest.NewRecorder()
		gateway.ServeHTTP(response, req)
		return response
	}
	response := request("/status")
	if response.Code != 200 || response.Body.String() != "kind-service-ok" {
		t.Fatalf("real service proxy response status=%d", response.Code)
	}
	response = request("/cgi-bin/echo")
	if response.Code != 200 || strings.Contains(response.Body.String(), "SENTINEL") || strings.Contains(response.Body.String(), token.Status.Token) || !strings.Contains(response.Body.String(), "authorization=\ncookie=\nplatform-user=\n") {
		t.Fatal("service received platform or Kubernetes credentials")
	}
	redirect := request("/cgi-bin/redirect")
	if redirect.Code != 302 || redirect.Header().Get("Location") != "/s/"+created.Session.ID+"/status" {
		t.Fatalf("real proxy redirect not session-bound: status=%d location=%q", redirect.Code, redirect.Header().Get("Location"))
	}
	html := request("/")
	if html.Code != 200 || !strings.Contains(html.Body.String(), "/api/v1/namespaces/") {
		t.Fatal("expected K8s HTML rewriting not observed; revisit compatibility boundary")
	}
	wrong := httptest.NewRequest(http.MethodGet, "/s/00000000-0000-0000-0000-000000000000/status", nil)
	wrong.Host = origin.Host
	wrong.AddCookie(cookie)
	denied := httptest.NewRecorder()
	gateway.ServeHTTP(denied, wrong)
	if denied.Code != 403 {
		t.Fatal("cookie silently switched service session")
	}
	if err := admin.RbacV1().RoleBindings(ns.Name).Delete(ctx, "reader", metav1.DeleteOptions{}); err != nil {
		t.Fatal(err)
	}
	for {
		response = request("/status")
		if response.Code == 403 {
			break
		}
		select {
		case <-ctx.Done():
			t.Fatal("RBAC revocation did not block")
		case <-time.After(100 * time.Millisecond):
		}
	}
	if _, err := admin.RbacV1().RoleBindings(ns.Name).Create(ctx, newBinding(), metav1.CreateOptions{}); err != nil {
		t.Fatal(err)
	}
	if err := admin.CoreV1().Services(ns.Name).Delete(ctx, "app", metav1.DeleteOptions{}); err != nil {
		t.Fatal(err)
	}
	if _, err := admin.CoreV1().Services(ns.Name).Create(ctx, serviceInput(), metav1.CreateOptions{}); err != nil {
		t.Fatal(err)
	}
	if response = request("/status"); response.Code != 403 {
		t.Fatal("recreated Service reused old session")
	}
}
