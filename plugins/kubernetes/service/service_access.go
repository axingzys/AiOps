package service

import (
	"context"
	"crypto/rand"
	"encoding/base64"
	"encoding/json"
	"errors"
	"net"
	"net/http"
	"net/url"
	"os"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/google/uuid"
	"github.com/ydcloud-dy/opshub/plugins/kubernetes/model"
	"gorm.io/gorm"
	authorizationv1 "k8s.io/api/authorization/v1"
	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/util/validation"
	"k8s.io/client-go/kubernetes"
	"k8s.io/client-go/rest"
)

var (
	ErrServiceAccessUnavailable   = errors.New("临时访问未启用：需要可用的专用 HTTPS 域名及独立监听器")
	ErrServiceAccessConfiguration = errors.New("临时访问配置无效：专用 HTTPS 域名必须与平台使用不同主机名，监听地址必须是本机地址")
	ErrServiceAccessTarget        = errors.New("Service 身份、类型、选择器或 HTTP(S) 端口不符合临时访问要求")
	ErrServiceAccessSession       = errors.New("临时访问会话不存在、已关闭或到期")
	ErrServiceAccessConflict      = errors.New("幂等键已用于不同的临时访问请求")
)

type ServiceAccessRequest struct {
	Namespace      string `json:"namespace"`
	ServiceName    string `json:"serviceName"`
	ServiceUID     string `json:"serviceUid"`
	Port           int32  `json:"port"`
	Protocol       string `json:"protocol"`
	IdempotencyKey string `json:"idempotencyKey"`
}
type ServiceAccessConfiguration struct {
	Enabled           bool     `json:"enabled"`
	Origin            string   `json:"origin"`
	MaxSessionSeconds int      `json:"maxSessionSeconds"`
	AllowedMethods    []string `json:"allowedMethods"`
	Warnings          []string `json:"warnings"`
	Reason            string   `json:"reason,omitempty"`
}
type ServiceAccessBootstrap struct {
	URL    string            `json:"url"`
	Method string            `json:"method"`
	Fields map[string]string `json:"fields"`
}
type ServiceAccessCreated struct {
	Session   model.ServiceAccessSession `json:"session"`
	Bootstrap ServiceAccessBootstrap     `json:"bootstrap"`
}

type ServiceAccessGateway struct {
	db                 *gorm.DB
	resolveConfig      func(context.Context, uint, uint) (*rest.Config, error)
	origin             *url.URL
	publicOrigin       *url.URL
	listenAddr         string
	configurationError error
	listening          atomic.Bool
	mu                 sync.Mutex
	server             *http.Server
	requestCancel      context.CancelFunc
}

func MigrateServiceAccessSessions(db *gorm.DB) error {
	return db.AutoMigrate(&model.ServiceAccessSession{}, &model.ServiceAccessEvent{})
}

func NewServiceAccessGatewayFromEnv(db *gorm.DB, clusters *ClusterService) (*ServiceAccessGateway, error) {
	g := &ServiceAccessGateway{db: db, resolveConfig: clusters.GetRESTConfigForUser}
	origin, public, address := strings.TrimSpace(os.Getenv("OPSHUB_SERVICE_ACCESS_ORIGIN")), strings.TrimSpace(os.Getenv("OPSHUB_PUBLIC_ORIGIN")), strings.TrimSpace(os.Getenv("OPSHUB_SERVICE_ACCESS_LISTEN_ADDR"))
	if origin == "" {
		return g, nil
	}
	if address == "" {
		address = "127.0.0.1:18091"
	}
	parseOrigin := func(value string) (*url.URL, error) {
		parsed, err := url.Parse(value)
		if err != nil || parsed.Scheme != "https" || parsed.Host == "" || parsed.User != nil || parsed.RawQuery != "" || parsed.Fragment != "" || parsed.Path != "" && parsed.Path != "/" {
			return nil, ErrServiceAccessConfiguration
		}
		hostname := strings.ToLower(parsed.Hostname())
		if strings.HasSuffix(hostname, ".") || net.ParseIP(hostname) == nil && len(validation.IsDNS1123Subdomain(hostname)) != 0 {
			return nil, ErrServiceAccessConfiguration
		}
		parsed.Host = strings.ToLower(parsed.Host)
		if parsed.Port() == "443" {
			parsed.Host = hostname
			if strings.Contains(hostname, ":") {
				parsed.Host = "[" + hostname + "]"
			}
		}
		parsed.Path = ""
		return parsed, nil
	}
	var err error
	g.origin, err = parseOrigin(origin)
	if err != nil {
		g.configurationError = err
		return g, err
	}
	g.publicOrigin, err = parseOrigin(public)
	if err != nil {
		g.configurationError = err
		return g, err
	}
	host, port, err := net.SplitHostPort(address)
	portNumber, portErr := strconv.Atoi(port)
	ip := net.ParseIP(host)
	if strings.EqualFold(g.origin.Hostname(), g.publicOrigin.Hostname()) || err != nil || portErr != nil || portNumber < 1 || portNumber > 65535 || ip == nil || !ip.IsLoopback() {
		g.configurationError = ErrServiceAccessConfiguration
		return g, g.configurationError
	}
	g.listenAddr = address
	return g, nil
}

func (g *ServiceAccessGateway) Start(ctx context.Context) error {
	g.mu.Lock()
	defer g.mu.Unlock()
	if g.configurationError != nil {
		return g.configurationError
	}
	if g.origin == nil {
		return nil
	}
	if g.server != nil {
		return nil
	}
	listener, err := net.Listen("tcp", g.listenAddr)
	if err != nil {
		g.configurationError = ErrServiceAccessUnavailable
		return g.configurationError
	}
	requestContext, cancel := context.WithCancel(ctx)
	g.requestCancel = cancel
	g.server = &http.Server{Handler: g, BaseContext: func(net.Listener) context.Context { return requestContext }, ReadHeaderTimeout: 5 * time.Second, ReadTimeout: 10 * time.Second, WriteTimeout: 45 * time.Second, IdleTimeout: 30 * time.Second, MaxHeaderBytes: 32 << 10}
	g.listening.Store(true)
	server := g.server
	go func() { _ = server.Serve(listener); g.listening.Store(false) }()
	go func() {
		<-ctx.Done()
		shutdown, done := context.WithTimeout(context.Background(), 5*time.Second)
		defer done()
		_ = server.Shutdown(shutdown)
		g.listening.Store(false)
	}()
	return nil
}
func (g *ServiceAccessGateway) Close(ctx context.Context) error {
	g.listening.Store(false)
	g.mu.Lock()
	server := g.server
	if g.requestCancel != nil {
		g.requestCancel()
	}
	g.mu.Unlock()
	if server != nil {
		return server.Shutdown(ctx)
	}
	return nil
}
func (g *ServiceAccessGateway) Configuration() ServiceAccessConfiguration {
	config := ServiceAccessConfiguration{Enabled: g.listening.Load(), MaxSessionSeconds: 900, AllowedMethods: []string{"GET", "HEAD"}, Warnings: []string{"独立域名访问，首次打开使用一次性 POST 票据；凭据不会进入 URL", "仅保留最近打开的浏览器会话，旧窗口将拒绝访问；地址中的会话 ID 不能代替授权 Cookie", "仅支持 GET/HEAD，不支持 WebSocket、上游登录 Cookie、表单写入或需要平台凭据的应用", "根绝对资源路径不兼容；响应在受限沙箱中显示，复杂控制台可能不兼容；GET 请求的业务副作用取决于目标应用", "会话 15 分钟到期，关闭或撤销权限会阻止后续访问"}}
	if g.origin != nil {
		config.Origin = g.origin.String()
	}
	g.mu.Lock()
	defer g.mu.Unlock()
	if g.configurationError != nil {
		config.Reason = g.configurationError.Error()
	} else if !config.Enabled {
		config.Reason = ErrServiceAccessUnavailable.Error()
	}
	return config
}

func (g *ServiceAccessGateway) ManagementOriginAllowed(origin string) bool {
	return g.publicOrigin != nil && origin == g.publicOrigin.String()
}

func (g *ServiceAccessGateway) CheckClusterAccess(ctx context.Context, actor, cluster uint) error {
	_, err := g.resolveConfig(ctx, cluster, actor)
	return err
}

func validateServiceAccessRequest(input ServiceAccessRequest) error {
	if len(validation.IsDNS1123Label(input.Namespace)) != 0 || len(validation.IsDNS1035Label(input.ServiceName)) != 0 || input.ServiceUID == "" || len(input.ServiceUID) > 128 || input.Port < 1 || input.Port > 65535 || input.Protocol != "http" && input.Protocol != "https" || strings.TrimSpace(input.IdempotencyKey) == "" || len(input.IdempotencyKey) > 128 {
		return ErrServiceAccessTarget
	}
	return nil
}
func serviceAccessTargetName(session *model.ServiceAccessSession) string {
	return session.Protocol + ":" + session.ServiceName + ":" + strconv.Itoa(int(session.Port))
}

func validateServiceAccessTarget(target *corev1.Service, session *model.ServiceAccessSession) error {
	if string(target.UID) != session.ServiceUID || target.Spec.Type == corev1.ServiceTypeExternalName || len(target.Spec.Selector) == 0 || target.DeletionTimestamp != nil {
		return ErrServiceAccessTarget
	}
	for _, port := range target.Spec.Ports {
		if port.Port != session.Port || port.Protocol != corev1.ProtocolTCP {
			continue
		}
		if port.AppProtocol != nil && *port.AppProtocol != "" {
			if *port.AppProtocol != session.Protocol {
				return ErrServiceAccessTarget
			}
		} else if port.Name != session.Protocol && !strings.HasPrefix(port.Name, session.Protocol+"-") {
			return ErrServiceAccessTarget
		}
		return nil
	}
	return ErrServiceAccessTarget
}

func (g *ServiceAccessGateway) authorize(ctx context.Context, session *model.ServiceAccessSession) (*rest.Config, error) {
	config, err := g.resolveConfig(ctx, session.ClusterID, session.ActorID)
	if err != nil {
		return nil, err
	}
	client, err := kubernetes.NewForConfig(config)
	if err != nil {
		return nil, ErrServiceAccessTarget
	}
	target, err := client.CoreV1().Services(session.Namespace).Get(ctx, session.ServiceName, metav1.GetOptions{})
	if err != nil {
		return nil, ErrClusterAccessDenied
	}
	if err := validateServiceAccessTarget(target, session); err != nil {
		return nil, err
	}
	attrs := authorizationv1.ResourceAttributes{Namespace: session.Namespace, Resource: "services", Subresource: "proxy", Name: serviceAccessTargetName(session), Verb: "get"}
	review, err := client.AuthorizationV1().SelfSubjectAccessReviews().Create(ctx, &authorizationv1.SelfSubjectAccessReview{Spec: authorizationv1.SelfSubjectAccessReviewSpec{ResourceAttributes: &attrs}}, metav1.CreateOptions{})
	if err != nil || !review.Status.Allowed || review.Status.Denied || review.Status.EvaluationError != "" {
		return nil, ErrClusterAccessDenied
	}
	return config, nil
}

func serviceAccessToken() (string, error) {
	value := make([]byte, 32)
	if _, err := rand.Read(value); err != nil {
		return "", ErrServiceAccessUnavailable
	}
	return base64.RawURLEncoding.EncodeToString(value), nil
}
func serviceAccessSessionActive(session *model.ServiceAccessSession) bool {
	return session.ClosedAt == nil && session.ExpiresAt.After(time.Now()) && session.Status == "Active"
}
func (g *ServiceAccessGateway) load(ctx context.Context, actor, cluster uint, id string) (model.ServiceAccessSession, error) {
	var session model.ServiceAccessSession
	if _, err := uuid.Parse(id); err != nil {
		return session, ErrServiceAccessSession
	}
	if g.db.WithContext(ctx).Where("id = ? AND actor_id = ? AND cluster_id = ?", id, actor, cluster).First(&session).Error != nil {
		return session, ErrServiceAccessSession
	}
	return session, nil
}

func (g *ServiceAccessGateway) Create(ctx context.Context, actor, cluster uint, input ServiceAccessRequest) (*ServiceAccessCreated, error) {
	if !g.listening.Load() {
		return nil, ErrServiceAccessUnavailable
	}
	if actor == 0 || cluster == 0 {
		return nil, ErrClusterAccessDenied
	}
	if err := validateServiceAccessRequest(input); err != nil {
		return nil, err
	}
	encoded, _ := json.Marshal(struct {
		Cluster uint
		Input   ServiceAccessRequest
	}{cluster, input})
	digest := helmContentDigest(encoded)
	var session model.ServiceAccessSession
	err := g.db.WithContext(ctx).Where("actor_id = ? AND idempotency_key = ?", actor, input.IdempotencyKey).First(&session).Error
	if err == nil {
		if session.RequestDigest != digest {
			return nil, ErrServiceAccessConflict
		}
		if !serviceAccessSessionActive(&session) {
			return nil, ErrServiceAccessSession
		}
		if _, err := g.authorize(ctx, &session); err != nil {
			return nil, err
		}
		bootstrap, err := g.issueBootstrap(ctx, &session)
		if err != nil {
			return nil, err
		}
		return &ServiceAccessCreated{session, bootstrap}, nil
	}
	if !errors.Is(err, gorm.ErrRecordNotFound) {
		return nil, ErrServiceAccessUnavailable
	}
	session = model.ServiceAccessSession{ID: uuid.NewString(), ActorID: actor, ClusterID: cluster, IdempotencyKey: input.IdempotencyKey, RequestDigest: digest, Namespace: input.Namespace, ServiceName: input.ServiceName, ServiceUID: input.ServiceUID, Port: input.Port, Protocol: input.Protocol, Status: "Active", Reason: "限时访问已创建，尚需通过专用域名的一次性票据打开", BootstrapExpiresAt: time.Now().UTC(), ExpiresAt: time.Now().UTC().Add(15 * time.Minute)}
	if _, err := g.authorize(ctx, &session); err != nil {
		return nil, err
	}
	if err := g.db.WithContext(ctx).Create(&session).Error; err != nil {
		if g.db.WithContext(ctx).Where("actor_id = ? AND idempotency_key = ?", actor, input.IdempotencyKey).First(&session).Error != nil || session.RequestDigest != digest {
			return nil, ErrServiceAccessConflict
		}
	}
	bootstrap, err := g.issueBootstrap(ctx, &session)
	if err != nil {
		return nil, err
	}
	g.record(ctx, session.ID, "created", 0, 0)
	return &ServiceAccessCreated{session, bootstrap}, nil
}

func (g *ServiceAccessGateway) issueBootstrap(ctx context.Context, session *model.ServiceAccessSession) (ServiceAccessBootstrap, error) {
	token, err := serviceAccessToken()
	if err != nil {
		return ServiceAccessBootstrap{}, err
	}
	expiry := time.Now().UTC().Add(time.Minute)
	result := g.db.WithContext(ctx).Model(&model.ServiceAccessSession{}).Where("id = ? AND closed_at IS NULL AND expires_at > ?", session.ID, time.Now()).Updates(map[string]interface{}{"bootstrap_hash": helmContentDigest([]byte(token)), "bootstrap_expires_at": expiry, "bootstrap_consumed_at": nil})
	if result.Error != nil || result.RowsAffected != 1 {
		return ServiceAccessBootstrap{}, ErrServiceAccessSession
	}
	return ServiceAccessBootstrap{URL: g.origin.String() + "/bootstrap", Method: http.MethodPost, Fields: map[string]string{"ticket": token}}, nil
}
func (g *ServiceAccessGateway) Bootstrap(ctx context.Context, actor, cluster uint, id string) (ServiceAccessBootstrap, error) {
	if !g.listening.Load() {
		return ServiceAccessBootstrap{}, ErrServiceAccessUnavailable
	}
	session, err := g.load(ctx, actor, cluster, id)
	if err != nil || !serviceAccessSessionActive(&session) {
		return ServiceAccessBootstrap{}, ErrServiceAccessSession
	}
	if _, err := g.authorize(ctx, &session); err != nil {
		return ServiceAccessBootstrap{}, err
	}
	return g.issueBootstrap(ctx, &session)
}
func (g *ServiceAccessGateway) Get(ctx context.Context, actor, cluster uint, id string) (*model.ServiceAccessSession, error) {
	session, err := g.load(ctx, actor, cluster, id)
	if err != nil {
		return nil, err
	}
	if _, err := g.authorize(ctx, &session); err != nil {
		return nil, err
	}
	if session.ClosedAt != nil {
		session.Status, session.Reason = "Closed", "访问已关闭"
	} else if !session.ExpiresAt.After(time.Now()) {
		session.Status, session.Reason = "Expired", "访问已到期"
	}
	return &session, nil
}
func (g *ServiceAccessGateway) CloseSession(ctx context.Context, actor, cluster uint, id string) (*model.ServiceAccessSession, error) {
	session, err := g.load(ctx, actor, cluster, id)
	if err != nil {
		return nil, err
	}
	if _, err := g.resolveConfig(ctx, cluster, actor); err != nil {
		return nil, err
	}
	now := time.Now().UTC()
	session.Status, session.Reason, session.ClosedAt = "Closed", "访问已关闭", &now
	if g.db.WithContext(ctx).Model(&model.ServiceAccessSession{}).Where("id = ? AND actor_id = ?", id, actor).Updates(map[string]interface{}{"closed_at": now, "status": "Closed", "reason": session.Reason, "cookie_hash": "", "bootstrap_hash": ""}).Error != nil {
		return nil, ErrServiceAccessSession
	}
	g.record(ctx, id, "closed", 0, 0)
	return &session, nil
}
func (g *ServiceAccessGateway) record(ctx context.Context, id, event string, status int, bytes int64) {
	ctx, cancel := context.WithTimeout(ctx, 3*time.Second)
	defer cancel()
	_ = g.db.WithContext(ctx).Create(&model.ServiceAccessEvent{SessionID: id, Event: event, HTTPStatus: status, Bytes: bytes}).Error
}
