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
	"encoding/pem"
	"errors"
	"fmt"
	"net/url"
	"os"
	"reflect"
	"strings"
	"time"

	"github.com/ydcloud-dy/opshub/plugins/kubernetes/model"
	authenticationv1 "k8s.io/api/authentication/v1"
	authenticationv1alpha1 "k8s.io/api/authentication/v1alpha1"
	authenticationv1beta1 "k8s.io/api/authentication/v1beta1"
	authorizationv1 "k8s.io/api/authorization/v1"
	certificatesv1 "k8s.io/api/certificates/v1"
	corev1 "k8s.io/api/core/v1"
	rbacv1 "k8s.io/api/rbac/v1"
	k8serrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/util/wait"
	"k8s.io/client-go/kubernetes"
	"k8s.io/client-go/rest"
	"k8s.io/client-go/tools/clientcmd"
	clientcmdapi "k8s.io/client-go/tools/clientcmd/api"
)

const accessGrantLabel = "opshub.ydcloud-dy.com/access-grant"

type accessFailure struct {
	message string
	cause   error
}

func (e *accessFailure) Error() string                  { return e.message }
func (e *accessFailure) NamespaceAccessMessage() string { return e.message }
func (e *accessFailure) Unwrap() error                  { return e.cause }
func accessFail(message string) error                   { return &accessFailure{message: message} }

// Kubernetes errors can contain whole request bodies. Only fixed diagnostics
// cross the task/audit/API boundary.
func accessAPIError(stage string, err error) error {
	suffix := "：集群请求失败，请检查连接后重试"
	switch {
	case k8serrors.IsForbidden(err), k8serrors.IsUnauthorized(err):
		suffix = "：集群凭据权限不足"
	case k8serrors.IsNotFound(err):
		suffix = "：目标资源不存在"
	case k8serrors.IsConflict(err), k8serrors.IsAlreadyExists(err):
		suffix = "：资源状态冲突，请刷新核查"
	case errors.Is(err, context.DeadlineExceeded):
		suffix = "：请求超时"
	}
	return accessFail(stage + suffix)
}

func accessFailureMessage(err error) string {
	var safe *accessFailure
	if errors.As(err, &safe) {
		return safe.message
	}
	for _, allowed := range []error{ErrNamespaceAccessIdentity, ErrNamespaceAccessNotReady, ErrNamespaceAccessKey} {
		if errors.Is(err, allowed) {
			return allowed.Error()
		}
	}
	return "授权任务未完成，请检查集群连接、证书签发权限及服务状态后重试"
}

func accessCSRName(g *model.NamespaceAccessGrant) string { return "opshub-access-" + g.ID }
func accessBindingName(g *model.NamespaceAccessGrant, role string) string {
	return accessCSRName(g) + "-" + role
}

func newAccessMaterial(username string) (accessMaterial, error) {
	var material accessMaterial
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		return material, err
	}
	der, err := x509.MarshalPKCS8PrivateKey(key)
	if err != nil {
		return material, err
	}
	material.PrivateKey = pem.EncodeToMemory(&pem.Block{Type: "PRIVATE KEY", Bytes: der})
	csr, err := x509.CreateCertificateRequest(rand.Reader, &x509.CertificateRequest{Subject: pkix.Name{CommonName: username}}, key)
	if err != nil {
		return material, err
	}
	material.CSR = pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE REQUEST", Bytes: csr})
	return material, nil
}

func validateAccessCertificate(g *model.NamespaceAccessGrant, material accessMaterial) (*x509.Certificate, error) {
	pair, err := tls.X509KeyPair(material.Certificate, material.PrivateKey)
	if err != nil || len(pair.Certificate) == 0 {
		return nil, accessFail("签发证书与用户私钥不匹配")
	}
	cert, err := x509.ParseCertificate(pair.Certificate[0])
	if err != nil || cert.Subject.CommonName != g.Username || len(cert.Subject.Organization) != 0 || cert.IsCA {
		return nil, accessFail("签发证书的用户身份或用途不符合申请")
	}
	clientAuth := false
	for _, usage := range cert.ExtKeyUsage {
		if usage == x509.ExtKeyUsageClientAuth {
			clientAuth = true
		}
	}
	if !clientAuth || cert.NotBefore.After(time.Now()) || !cert.NotAfter.After(time.Now()) {
		return nil, accessFail("签发证书尚未生效、已经过期或不允许客户端认证")
	}
	// The signer may shorten the requested duration. Never silently distribute
	// a credential with a longer lifetime than the administrator requested.
	if cert.NotAfter.Sub(cert.NotBefore) > time.Duration(g.ValidityDays)*24*time.Hour+10*time.Minute {
		return nil, accessFail("签发器返回的证书有效期超过申请，请检查集群签发配置")
	}
	return cert, nil
}

func accessKubeconfig(g *model.NamespaceAccessGrant, admin *rest.Config, material accessMaterial) ([]byte, error) {
	if _, err := validateAccessCertificate(g, material); err != nil {
		return nil, err
	}
	endpoint, err := url.Parse(admin.Host)
	if err != nil || endpoint.Scheme != "https" || endpoint.Host == "" || endpoint.User != nil {
		return nil, accessFail("用户证书访问需要有效的 HTTPS API Server 地址")
	}
	ca := admin.CAData
	if len(ca) == 0 && admin.CAFile != "" {
		var err error
		ca, err = os.ReadFile(admin.CAFile)
		if err != nil {
			return nil, accessFail("无法读取集群 CA 证书")
		}
	}
	if len(ca) == 0 || admin.Host == "" {
		return nil, accessFail("目标集群缺少 API Server 地址或 CA 证书，不能生成独立配置")
	}
	cfg := clientcmdapi.NewConfig()
	cfg.Clusters["kubernetes"] = &clientcmdapi.Cluster{Server: admin.Host, CertificateAuthorityData: ca, TLSServerName: admin.ServerName}
	cfg.AuthInfos[g.Username] = &clientcmdapi.AuthInfo{ClientCertificateData: material.Certificate, ClientKeyData: material.PrivateKey}
	contextName := g.Username + "@" + g.Namespace
	cfg.Contexts[contextName] = &clientcmdapi.Context{Cluster: "kubernetes", AuthInfo: g.Username, Namespace: g.Namespace}
	cfg.CurrentContext = contextName
	// Construct from scratch: never copy administrator token, exec plugins,
	// impersonation, proxy settings or insecure-skip-tls-verify into the file.
	return clientcmd.Write(*cfg)
}

func expectedAccessBinding(g *model.NamespaceAccessGrant, role string) *rbacv1.RoleBinding {
	return &rbacv1.RoleBinding{ObjectMeta: metav1.ObjectMeta{Name: accessBindingName(g, role), Namespace: g.Namespace, Labels: map[string]string{accessGrantLabel: g.ID}},
		RoleRef:  rbacv1.RoleRef{APIGroup: rbacv1.GroupName, Kind: "ClusterRole", Name: role},
		Subjects: []rbacv1.Subject{{APIGroup: rbacv1.GroupName, Kind: "User", Name: g.Username}}}
}

func ownedAccessBinding(actual *rbacv1.RoleBinding, g *model.NamespaceAccessGrant, role string) bool {
	expected := expectedAccessBinding(g, role)
	return actual.Name == expected.Name && actual.Namespace == expected.Namespace && actual.Labels[accessGrantLabel] == g.ID &&
		reflect.DeepEqual(actual.RoleRef, expected.RoleRef) && reflect.DeepEqual(actual.Subjects, expected.Subjects)
}

func checkAccessBinding(ctx context.Context, client kubernetes.Interface, g *model.NamespaceAccessGrant, role string) error {
	rb, err := client.RbacV1().RoleBindings(g.Namespace).Get(ctx, accessBindingName(g, role), metav1.GetOptions{})
	if err != nil {
		return accessAPIError("核查授权绑定失败", err)
	}
	if !ownedAccessBinding(rb, g, role) {
		return accessFail("授权绑定已被其他操作修改，请先核查集群状态")
	}
	return nil
}

func ensureAccessBinding(ctx context.Context, client kubernetes.Interface, g *model.NamespaceAccessGrant, role string, check func(context.Context) error) error {
	rb, err := client.RbacV1().RoleBindings(g.Namespace).Get(ctx, accessBindingName(g, role), metav1.GetOptions{})
	if err == nil {
		if !ownedAccessBinding(rb, g, role) {
			return accessFail("同名授权绑定不属于当前记录，已停止操作")
		}
		return nil
	}
	if !k8serrors.IsNotFound(err) {
		return accessAPIError("查询授权绑定失败", err)
	}
	if err := check(ctx); err != nil {
		return err
	}
	_, err = client.RbacV1().RoleBindings(g.Namespace).Create(ctx, expectedAccessBinding(g, role), metav1.CreateOptions{})
	if err != nil {
		return accessAPIError("创建命名空间授权失败", err)
	}
	return nil
}

func removeAccessBinding(ctx context.Context, client kubernetes.Interface, g *model.NamespaceAccessGrant, role string, check func(context.Context) error) error {
	rb, err := client.RbacV1().RoleBindings(g.Namespace).Get(ctx, accessBindingName(g, role), metav1.GetOptions{})
	if k8serrors.IsNotFound(err) {
		return nil
	}
	if err != nil {
		return accessAPIError("查询待撤销授权失败", err)
	}
	if !ownedAccessBinding(rb, g, role) {
		return accessFail("授权绑定已被修改，不能自动删除，请核查实际资源")
	}
	if err := check(ctx); err != nil {
		return err
	}
	err = client.RbacV1().RoleBindings(g.Namespace).Delete(ctx, rb.Name, metav1.DeleteOptions{Preconditions: &metav1.Preconditions{UID: &rb.UID, ResourceVersion: &rb.ResourceVersion}})
	if err != nil && !k8serrors.IsNotFound(err) {
		return accessAPIError("撤销命名空间授权失败", err)
	}
	// Admission/finalizers may accept deletion without removing the object.
	if _, err := client.RbacV1().RoleBindings(g.Namespace).Get(ctx, rb.Name, metav1.GetOptions{}); !k8serrors.IsNotFound(err) {
		return accessFail("授权绑定尚未完成删除，请核查资源删除状态")
	}
	return nil
}

func accessSubjectMatches(subject rbacv1.Subject, username string) bool {
	return (subject.Kind == "User" && subject.Name == username) || (subject.Kind == "Group" && subject.Name == "system:authenticated")
}

const kuboardMetricsAccessBinding = "system:authenticated-rolebinding-metrics-scraper"
const kuboardMetricsAccessNotice = "此集群向所有已认证用户开放 Kuboard 监控入口。生成的用户配置也会继承 kuboard 命名空间中 http:metrics-scraper:8000 的只读服务代理权限；监控服务可能返回其他命名空间的指标。"
const camelKKameletAccessBinding = "camel-k-kamelet-viewer"
const camelKKameletAccessNotice = "此集群向所有已认证用户开放 Camel K 公共 Kamelet 目录。生成的用户配置也会继承 camel-k 命名空间中 Kamelet 的 get/list/watch 只读权限，即使所选命名空间不是 camel-k。撤销本条授权不会移除这项公共权限。"

// Compatibility with the existing Kuboard metrics endpoint is deliberately
// limited to this binding AND its live rule. A familiar name alone must not
// hide broader resource, service proxy, or write access. Recheck on every
// provisioning and download preflight; never cache the role's permissions.
func compatibleKuboardMetricsAccess(ctx context.Context, client kubernetes.Interface, binding *rbacv1.RoleBinding) (bool, error) {
	if binding.Namespace != "kuboard" || binding.Name != kuboardMetricsAccessBinding ||
		binding.RoleRef != (rbacv1.RoleRef{APIGroup: rbacv1.GroupName, Kind: "Role", Name: "metrics-scraper"}) ||
		len(binding.Subjects) != 1 || binding.Subjects[0] != (rbacv1.Subject{APIGroup: rbacv1.GroupName, Kind: "Group", Name: "system:authenticated"}) {
		return false, nil
	}
	role, err := client.RbacV1().Roles(binding.Namespace).Get(ctx, binding.RoleRef.Name, metav1.GetOptions{})
	if err != nil {
		return false, accessAPIError("检查 Kuboard 公共监控权限失败", err)
	}
	if len(role.Rules) != 1 {
		return false, nil
	}
	rule := role.Rules[0]
	return len(rule.APIGroups) == 1 && rule.APIGroups[0] == "" &&
		len(rule.Resources) == 1 && rule.Resources[0] == "services/proxy" &&
		len(rule.ResourceNames) == 1 && rule.ResourceNames[0] == "http:metrics-scraper:8000" &&
		len(rule.Verbs) == 1 && rule.Verbs[0] == "get" && len(rule.NonResourceURLs) == 0, nil
}

// Like the Kuboard exception, this checks both the exact public binding and the
// live Role. A changed role must fail provisioning and later download preflights.
func compatibleCamelKKameletAccess(ctx context.Context, client kubernetes.Interface, binding *rbacv1.RoleBinding) (bool, error) {
	if binding.Namespace != "camel-k" || binding.Name != camelKKameletAccessBinding ||
		binding.RoleRef != (rbacv1.RoleRef{APIGroup: rbacv1.GroupName, Kind: "Role", Name: camelKKameletAccessBinding}) ||
		len(binding.Subjects) != 1 || binding.Subjects[0] != (rbacv1.Subject{APIGroup: rbacv1.GroupName, Kind: "Group", Name: "system:authenticated"}) {
		return false, nil
	}
	role, err := client.RbacV1().Roles(binding.Namespace).Get(ctx, binding.RoleRef.Name, metav1.GetOptions{})
	if err != nil {
		return false, accessAPIError("检查 Camel K 公共目录权限失败", err)
	}
	if len(role.Rules) != 1 {
		return false, nil
	}
	rule := role.Rules[0]
	if len(rule.APIGroups) != 1 || rule.APIGroups[0] != "camel.apache.org" ||
		len(rule.Resources) != 1 || rule.Resources[0] != "kamelets" ||
		len(rule.ResourceNames) != 0 || len(rule.NonResourceURLs) != 0 || len(rule.Verbs) != 3 {
		return false, nil
	}
	// Verb order does not affect RBAC, but duplicates cannot stand in for a verb.
	verbs := make(map[string]bool, 3)
	for _, verb := range rule.Verbs {
		if verb != "get" && verb != "list" && verb != "watch" {
			return false, nil
		}
		verbs[verb] = true
	}
	return len(verbs) == 3, nil
}

func compatiblePublicNamespaceAccess(ctx context.Context, client kubernetes.Interface, binding *rbacv1.RoleBinding) (bool, error) {
	compatible, err := compatibleKuboardMetricsAccess(ctx, client, binding)
	if err != nil || compatible {
		return compatible, err
	}
	return compatibleCamelKKameletAccess(ctx, client, binding)
}

func namespaceAccessNotices(ctx context.Context, client kubernetes.Interface) ([]string, error) {
	var notices []string
	for _, public := range []struct{ namespace, binding, notice, stage string }{
		{"kuboard", kuboardMetricsAccessBinding, kuboardMetricsAccessNotice, "读取公共监控授权失败"},
		{"camel-k", camelKKameletAccessBinding, camelKKameletAccessNotice, "读取 Camel K 公共目录授权失败"},
	} {
		binding, err := client.RbacV1().RoleBindings(public.namespace).Get(ctx, public.binding, metav1.GetOptions{})
		if k8serrors.IsNotFound(err) {
			continue
		}
		if err != nil {
			return nil, accessAPIError(public.stage, err)
		}
		compatible, err := compatiblePublicNamespaceAccess(ctx, client, binding)
		if err != nil {
			return nil, err
		}
		if compatible {
			notices = append(notices, public.notice)
		}
	}
	return notices, nil
}

func accessIdentityConflict(kind, namespace, name string, role rbacv1.RoleRef, subject rbacv1.Subject) error {
	location := name
	if namespace != "" {
		location = namespace + "/" + name
	}
	principal := "用户"
	if subject.Kind == "Group" {
		principal = "用户组"
	}
	// Include only RBAC object identifiers, never upstream error bodies or
	// arbitrary annotations, so the same message is safe for API/task history.
	return &accessFailure{
		message: fmt.Sprintf("检测到额外授权：%s %s 将%s %s 绑定到 %s %s；请核查该绑定及角色的权限范围", kind, location, principal, subject.Name, role.Kind, role.Name),
		cause:   ErrNamespaceAccessIdentity,
	}
}

func safeAuthenticatedAccessRole(role *rbacv1.ClusterRole) bool {
	publicURLs := map[string]bool{"/api": true, "/api/*": true, "/apis": true, "/apis/*": true, "/healthz": true, "/livez": true, "/readyz": true, "/openapi": true, "/openapi/*": true, "/version": true, "/version/": true}
	for _, rule := range role.Rules {
		if len(rule.NonResourceURLs) > 0 {
			for _, verb := range rule.Verbs {
				if verb != "get" {
					return false
				}
			}
			for _, path := range rule.NonResourceURLs {
				if !publicURLs[path] {
					return false
				}
			}
			if len(rule.Resources) > 0 {
				return false
			}
			continue
		}
		for _, verb := range rule.Verbs {
			if verb != "create" {
				return false
			}
		}
		for _, group := range rule.APIGroups {
			for _, resource := range rule.Resources {
				if group == "authentication.k8s.io" && resource == "selfsubjectreviews" {
					continue
				}
				if group == "authorization.k8s.io" && (resource == "selfsubjectaccessreviews" || resource == "selfsubjectrulesreviews") {
					continue
				}
				return false
			}
		}
	}
	return true
}

// RBAC is additive. Refuse untracked grants rather than claiming a namespace
// dropdown can narrow a pre-existing identity's permissions. Only the explicitly
// disclosed Kuboard metrics endpoint and Camel K public Kamelet catalog are exempt.
func checkAccessIdentity(ctx context.Context, client kubernetes.Interface, g *model.NamespaceAccessGrant, managed []model.NamespaceAccessGrant) error {
	global, err := client.RbacV1().ClusterRoleBindings().List(ctx, metav1.ListOptions{})
	if err != nil {
		return accessAPIError("检查用户已有集群权限失败", err)
	}
	for _, binding := range global.Items {
		for _, subject := range binding.Subjects {
			if !accessSubjectMatches(subject, g.Username) {
				continue
			}
			if subject.Kind == "Group" && (binding.RoleRef.Name == "system:basic-user" || binding.RoleRef.Name == "system:discovery" || binding.RoleRef.Name == "system:public-info-viewer") {
				role, err := client.RbacV1().ClusterRoles().Get(ctx, binding.RoleRef.Name, metav1.GetOptions{})
				if err != nil {
					return accessAPIError("检查认证用户组权限失败", err)
				}
				if binding.RoleRef.Kind != "ClusterRole" || !safeAuthenticatedAccessRole(role) {
					return accessIdentityConflict("ClusterRoleBinding", "", binding.Name, binding.RoleRef, subject)
				}
				continue
			}
			return accessIdentityConflict("ClusterRoleBinding", "", binding.Name, binding.RoleRef, subject)
		}
	}
	bindings, err := client.RbacV1().RoleBindings("").List(ctx, metav1.ListOptions{})
	if err != nil {
		return accessAPIError("检查用户已有命名空间权限失败", err)
	}
	for _, binding := range bindings.Items {
		for _, subject := range binding.Subjects {
			if !accessSubjectMatches(subject, g.Username) {
				continue
			}
			compatible, err := compatiblePublicNamespaceAccess(ctx, client, &binding)
			if err != nil {
				return err
			}
			if compatible {
				continue
			}
			owned := false
			for i := range managed {
				if managed[i].Username != g.Username || managed[i].ClusterID != g.ClusterID || managed[i].RevokedAt != nil {
					continue
				}
				for _, role := range accessRoles {
					if ownedAccessBinding(&binding, &managed[i], role) {
						owned = true
					}
				}
			}
			if !owned {
				return accessIdentityConflict("RoleBinding", binding.Namespace, binding.Name, binding.RoleRef, subject)
			}
		}
	}
	return nil
}

func validAccessCSR(csr *certificatesv1.CertificateSigningRequest, g *model.NamespaceAccessGrant, material accessMaterial) bool {
	return csr.Name == accessCSRName(g) && csr.Labels[accessGrantLabel] == g.ID && bytes.Equal(csr.Spec.Request, material.CSR) &&
		csr.Spec.SignerName == certificatesv1.KubeAPIServerClientSignerName && reflect.DeepEqual(csr.Spec.Usages, []certificatesv1.KeyUsage{certificatesv1.UsageClientAuth}) &&
		csr.Spec.ExpirationSeconds != nil && *csr.Spec.ExpirationSeconds == int32(g.ValidityDays*86400)
}

func issueAccessCertificate(ctx context.Context, client kubernetes.Interface, g *model.NamespaceAccessGrant, material accessMaterial, check func(context.Context) error) ([]byte, error) {
	csrs := client.CertificatesV1().CertificateSigningRequests()
	csr, err := csrs.Get(ctx, accessCSRName(g), metav1.GetOptions{})
	if k8serrors.IsNotFound(err) {
		if err := check(ctx); err != nil {
			return nil, err
		}
		expiration := int32(g.ValidityDays * 86400)
		csr, err = csrs.Create(ctx, &certificatesv1.CertificateSigningRequest{ObjectMeta: metav1.ObjectMeta{Name: accessCSRName(g), Labels: map[string]string{accessGrantLabel: g.ID}}, Spec: certificatesv1.CertificateSigningRequestSpec{Request: material.CSR, SignerName: certificatesv1.KubeAPIServerClientSignerName, ExpirationSeconds: &expiration, Usages: []certificatesv1.KeyUsage{certificatesv1.UsageClientAuth}}}, metav1.CreateOptions{})
	}
	if err != nil {
		return nil, accessAPIError("提交证书申请失败", err)
	}
	if !validAccessCSR(csr, g, material) {
		return nil, accessFail("同名证书申请与当前用户不匹配，已拒绝批准")
	}
	approved := false
	for _, condition := range csr.Status.Conditions {
		if condition.Status != corev1.ConditionTrue {
			continue
		}
		if condition.Type == certificatesv1.CertificateDenied || condition.Type == certificatesv1.CertificateFailed {
			return nil, accessFail("集群拒绝或无法签发此证书，请检查 CSR 状态")
		}
		if condition.Type == certificatesv1.CertificateApproved {
			approved = true
		}
	}
	if !approved {
		if err := check(ctx); err != nil {
			return nil, err
		}
		csr.Status.Conditions = append(csr.Status.Conditions, certificatesv1.CertificateSigningRequestCondition{Type: certificatesv1.CertificateApproved, Status: corev1.ConditionTrue, Reason: "OpsHubNamespaceAccess", Message: "Approved after administrator and identity validation", LastUpdateTime: metav1.Now()})
		csr, err = csrs.UpdateApproval(ctx, csr.Name, csr, metav1.UpdateOptions{})
		if err != nil {
			return nil, accessAPIError("批准证书申请失败", err)
		}
	}
	err = wait.PollUntilContextTimeout(ctx, time.Second, 90*time.Second, true, func(ctx context.Context) (bool, error) {
		current, err := csrs.Get(ctx, csr.Name, metav1.GetOptions{})
		if err != nil {
			return false, accessAPIError("读取签发结果失败", err)
		}
		if !validAccessCSR(current, g, material) || current.UID != csr.UID {
			return false, accessFail("证书申请在签发过程中发生变更")
		}
		for _, c := range current.Status.Conditions {
			if c.Status == corev1.ConditionTrue && (c.Type == certificatesv1.CertificateDenied || c.Type == certificatesv1.CertificateFailed) {
				return false, accessFail("集群拒绝或无法签发此证书")
			}
		}
		csr = current
		return len(current.Status.Certificate) > 0, nil
	})
	if errors.Is(err, context.DeadlineExceeded) {
		return nil, accessFail("证书签发超时：请检查 kube-controller-manager 的客户端证书签发器配置后重试")
	}
	if err != nil {
		return nil, err
	}
	return csr.Status.Certificate, nil
}

func removeAccessCSR(ctx context.Context, client kubernetes.Interface, g *model.NamespaceAccessGrant, check func(context.Context) error) error {
	csr, err := client.CertificatesV1().CertificateSigningRequests().Get(ctx, accessCSRName(g), metav1.GetOptions{})
	if k8serrors.IsNotFound(err) {
		return nil
	}
	if err != nil {
		return accessAPIError("查询证书申请失败", err)
	}
	material, err := openAccessMaterial(g)
	if err != nil {
		return err
	}
	defer clear(material.PrivateKey)
	if !validAccessCSR(csr, g, material) {
		return accessFail("证书申请已被修改，不能自动删除")
	}
	if err := check(ctx); err != nil {
		return err
	}
	err = client.CertificatesV1().CertificateSigningRequests().Delete(ctx, csr.Name, metav1.DeleteOptions{Preconditions: &metav1.Preconditions{UID: &csr.UID, ResourceVersion: &csr.ResourceVersion}})
	if err != nil && !k8serrors.IsNotFound(err) {
		return accessAPIError("删除证书申请失败", err)
	}
	return nil
}

func verifyAccessKubeconfig(ctx context.Context, content []byte, g *model.NamespaceAccessGrant, role string) error {
	cfg, err := clientcmd.RESTConfigFromKubeConfig(content)
	if err != nil {
		return ErrNamespaceAccessNotReady
	}
	if cfg.BearerToken != "" || cfg.BearerTokenFile != "" || cfg.Username != "" || cfg.Password != "" || cfg.AuthProvider != nil || cfg.ExecProvider != nil ||
		cfg.Impersonate.UserName != "" || cfg.Impersonate.UID != "" || len(cfg.Impersonate.Groups) != 0 || len(cfg.Impersonate.Extra) != 0 || cfg.Insecure {
		return accessFail("用户配置必须仅使用签发的客户端证书，并验证集群 CA")
	}
	// Older API servers cannot return SelfSubjectReview. Their X.509 identity
	// comes from the validated certificate's CN and organizations, followed by
	// authenticated SelfSubjectAccessReviews using only that certificate.
	if _, err := validateAccessCertificate(g, accessMaterial{Certificate: cfg.CertData, PrivateKey: cfg.KeyData}); err != nil {
		return err
	}
	cfg.Timeout = 10 * time.Second
	client, err := kubernetes.NewForConfig(cfg)
	if err != nil {
		return ErrNamespaceAccessNotReady
	}
	return verifyAccessClient(ctx, client, g, role)
}

func accessSelfSubjectIdentity(ctx context.Context, client kubernetes.Interface) (*authenticationv1.UserInfo, error) {
	for _, version := range []string{"v1", "v1beta1", "v1alpha1"} {
		resources, err := client.Discovery().ServerResourcesForGroupVersion(authenticationv1.GroupName + "/" + version)
		if k8serrors.IsNotFound(err) {
			continue
		}
		if err != nil {
			return nil, accessAPIError("读取集群身份校验能力失败", err)
		}
		served := false
		for _, resource := range resources.APIResources {
			if resource.Name == "selfsubjectreviews" {
				served = true
				break
			}
		}
		if !served {
			continue
		}
		var user authenticationv1.UserInfo
		switch version {
		case "v1":
			review, reviewErr := client.AuthenticationV1().SelfSubjectReviews().Create(ctx, &authenticationv1.SelfSubjectReview{}, metav1.CreateOptions{})
			err = reviewErr
			if err == nil {
				user = review.Status.UserInfo
			}
		case "v1beta1":
			review, reviewErr := client.AuthenticationV1beta1().SelfSubjectReviews().Create(ctx, &authenticationv1beta1.SelfSubjectReview{}, metav1.CreateOptions{})
			err = reviewErr
			if err == nil {
				user = review.Status.UserInfo
			}
		case "v1alpha1":
			review, reviewErr := client.AuthenticationV1alpha1().SelfSubjectReviews().Create(ctx, &authenticationv1alpha1.SelfSubjectReview{}, metav1.CreateOptions{})
			err = reviewErr
			if err == nil {
				user = review.Status.UserInfo
			}
		}
		// An advertised endpoint must work. Never interpret authorization or
		// transport failures as permission to skip the server's identity check.
		if k8serrors.IsForbidden(err) {
			return nil, accessFail("集群身份校验接口拒绝访问，请检查 SelfSubjectReview 权限")
		}
		if k8serrors.IsUnauthorized(err) {
			return nil, accessFail("新凭据未通过集群身份认证")
		}
		if err != nil {
			return nil, accessAPIError("新凭据身份认证失败", err)
		}
		return &user, nil
	}
	return nil, nil
}

func verifyAccessClient(ctx context.Context, client kubernetes.Interface, g *model.NamespaceAccessGrant, role string) error {
	identity, err := accessSelfSubjectIdentity(ctx, client)
	if err != nil {
		return err
	}
	if identity != nil && identity.Username != g.Username {
		return accessFail("新凭据返回的用户身份不匹配")
	}
	if identity != nil {
		for _, group := range identity.Groups {
			if group != "system:authenticated" {
				return accessFail("新凭据具有额外用户组，已拒绝交付")
			}
		}
	}
	checks := []struct {
		namespace, group, resource, verb string
		allowed                          bool
	}{
		{g.Namespace, "", "pods", "list", true},
		{g.Namespace, "apps", "deployments", "patch", role != "view"},
		{g.Namespace, "", "secrets", "get", role != "view"},
		{g.Namespace, "", "secrets", "list", role != "view"},
		{g.Namespace, "", "pods/exec", "create", role != "view"},
		{g.Namespace, rbacv1.GroupName, "rolebindings", "create", role == "admin"},
		{"", "", "pods", "list", false},
		{"", "", "nodes", "list", false},
		{"", rbacv1.GroupName, "clusterrolebindings", "create", false},
	}
	for _, c := range checks {
		resource, subresource, _ := strings.Cut(c.resource, "/")
		review, err := client.AuthorizationV1().SelfSubjectAccessReviews().Create(ctx, &authorizationv1.SelfSubjectAccessReview{Spec: authorizationv1.SelfSubjectAccessReviewSpec{ResourceAttributes: &authorizationv1.ResourceAttributes{Namespace: c.namespace, Group: c.group, Resource: resource, Subresource: subresource, Verb: c.verb}}}, metav1.CreateOptions{})
		if err != nil {
			return accessAPIError("新凭据权限验证失败", err)
		}
		if review.Status.EvaluationError != "" || review.Status.Allowed != c.allowed || (review.Status.Allowed && review.Status.Denied) {
			return accessFail("新凭据实际权限与所选范围不一致，请核查角色规则和已有授权")
		}
	}
	return nil
}
