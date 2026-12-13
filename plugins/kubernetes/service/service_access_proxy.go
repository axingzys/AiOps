package service

import (
	"context"
	"encoding/base64"
	"errors"
	"io"
	"net/http"
	"net/url"
	"path"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/ydcloud-dy/opshub/plugins/kubernetes/model"
	"k8s.io/client-go/kubernetes"
	"k8s.io/client-go/rest"
)

const serviceAccessCookie = "__Host-opshub-service-access"
const serviceAccessMaxResponse = int64(32 << 20)

func serviceAccessHeaders(header http.Header) {
	header.Set("Cache-Control", "no-store")
	header.Set("Pragma", "no-cache")
	header.Set("Referrer-Policy", "no-referrer")
	header.Set("X-Content-Type-Options", "nosniff")
	header.Set("X-Frame-Options", "DENY")
	header.Set("Cross-Origin-Opener-Policy", "same-origin")
	// No allow-same-origin: untrusted HTML never obtains a normal origin or
	// access to this host's cookie storage. Complex JavaScript apps may not work.
	header.Set("Content-Security-Policy", "sandbox allow-scripts; default-src 'self'; script-src 'self' 'unsafe-inline'; style-src 'self' 'unsafe-inline'; img-src 'self' data:; connect-src 'none'; form-action 'none'; frame-src 'none'; object-src 'none'; base-uri 'none'; worker-src 'none'")
}

func (g *ServiceAccessGateway) ServeHTTP(writer http.ResponseWriter, request *http.Request) {
	serviceAccessHeaders(writer.Header())
	if !g.listening.Load() || g.origin == nil || !strings.EqualFold(request.Host, g.origin.Host) {
		http.Error(writer, "临时访问不可用", 503)
		return
	}
	if request.URL.IsAbs() || request.URL.User != nil || request.URL.Query().Has("ticket") || request.URL.Query().Has("token") {
		http.Error(writer, "不支持的访问参数", 400)
		return
	}
	if request.URL.Path == "/bootstrap" {
		g.bootstrapHTTP(writer, request)
		return
	}
	if request.Method != http.MethodGet && request.Method != http.MethodHead {
		writer.Header().Set("Allow", "GET, HEAD")
		http.Error(writer, "临时访问仅允许 GET/HEAD", 405)
		return
	}
	if request.Header.Get("Upgrade") != "" {
		http.Error(writer, "当前不支持 WebSocket 或协议升级", 400)
		return
	}
	if len(request.URL.RawQuery) > 4096 || !serviceAccessPathAllowed(request.URL) {
		http.Error(writer, "不支持的服务路径", 400)
		return
	}
	pathParts := strings.SplitN(strings.TrimPrefix(request.URL.Path, "/s/"), "/", 2)
	if !strings.HasPrefix(request.URL.Path, "/s/") || len(pathParts) != 2 {
		http.Error(writer, "服务访问地址必须绑定会话", 404)
		return
	}
	if _, err := uuid.Parse(pathParts[0]); err != nil {
		http.Error(writer, "无效的会话地址", 404)
		return
	}
	session, err := g.sessionFromCookie(request)
	if err != nil || session.ID != pathParts[0] {
		http.Error(writer, "访问会话已失效，请从平台重新打开", 403)
		return
	}
	scopedRequest := request.Clone(request.Context())
	scopedURL := *request.URL
	scopedURL.Path = "/" + pathParts[1]
	scopedURL.RawPath = ""
	scopedRequest.URL = &scopedURL
	deadline := time.Now().Add(30 * time.Second)
	if session.ExpiresAt.Before(deadline) {
		deadline = session.ExpiresAt
	}
	ctx, cancel := context.WithDeadline(request.Context(), deadline)
	defer cancel()
	config, err := g.authorize(ctx, &session)
	if err != nil {
		g.record(ctx, session.ID, "access_denied", 403, 0)
		http.Error(writer, "当前授权或 Service 身份已变化", 403)
		return
	}
	go g.watchAccess(ctx, cancel, session.ID, session.CookieHash)
	g.proxyHTTP(ctx, writer, scopedRequest, &session, config)
}

func serviceAccessPathAllowed(target *url.URL) bool {
	if len(target.Path) > 2048 || !strings.HasPrefix(target.Path, "/") || strings.HasPrefix(target.Path, "//") || strings.ContainsAny(target.Path, "%\\\x00\r\n") {
		return false
	}
	for _, segment := range strings.Split(target.Path, "/") {
		if segment == "." || segment == ".." {
			return false
		}
	}
	decoded, err := url.PathUnescape(target.EscapedPath())
	return err == nil && decoded == target.Path && !strings.Contains(strings.ToLower(target.EscapedPath()), "%2f") && !strings.Contains(strings.ToLower(target.EscapedPath()), "%5c")
}

func (g *ServiceAccessGateway) bootstrapHTTP(writer http.ResponseWriter, request *http.Request) {
	if request.Method != http.MethodPost {
		writer.Header().Set("Allow", "POST")
		http.Error(writer, "票据仅可通过 POST 使用", 405)
		return
	}
	if g.publicOrigin == nil || request.Header.Get("Origin") != g.publicOrigin.String() || request.URL.RawQuery != "" {
		http.Error(writer, "无效的票据来源", 403)
		return
	}
	request.Body = http.MaxBytesReader(writer, request.Body, 1024)
	if request.ParseForm() != nil || len(request.PostForm) != 1 || len(request.PostForm["ticket"]) != 1 {
		http.Error(writer, "无效的访问票据", 400)
		return
	}
	token := request.PostForm.Get("ticket")
	decoded, err := base64.RawURLEncoding.DecodeString(token)
	if err != nil || len(decoded) != 32 {
		http.Error(writer, "无效的访问票据", 403)
		return
	}
	ctx, cancel := context.WithTimeout(request.Context(), 10*time.Second)
	defer cancel()
	hash := helmContentDigest([]byte(token))
	var session model.ServiceAccessSession
	if g.db.WithContext(ctx).Where("bootstrap_hash = ? AND bootstrap_consumed_at IS NULL AND bootstrap_expires_at > ? AND closed_at IS NULL AND expires_at > ?", hash, time.Now(), time.Now()).First(&session).Error != nil || !serviceAccessSessionActive(&session) {
		http.Error(writer, "访问票据已失效或已使用", 403)
		return
	}
	if _, err := g.authorize(ctx, &session); err != nil {
		http.Error(writer, "当前用户无权临时访问目标服务", 403)
		return
	}
	cookie, err := serviceAccessToken()
	if err != nil {
		http.Error(writer, "访问会话暂不可用", 503)
		return
	}
	now := time.Now().UTC()
	result := g.db.WithContext(ctx).Model(&model.ServiceAccessSession{}).Where("id = ? AND bootstrap_hash = ? AND bootstrap_consumed_at IS NULL AND bootstrap_expires_at > ? AND closed_at IS NULL AND expires_at > ?", session.ID, hash, now, now).Updates(map[string]interface{}{"bootstrap_consumed_at": now, "cookie_hash": helmContentDigest([]byte(cookie))})
	if result.Error != nil || result.RowsAffected != 1 {
		http.Error(writer, "访问票据已失效或已使用", 403)
		return
	}
	http.SetCookie(writer, &http.Cookie{Name: serviceAccessCookie, Value: cookie, Path: "/", Secure: true, HttpOnly: true, SameSite: http.SameSiteStrictMode, Expires: session.ExpiresAt, MaxAge: int(time.Until(session.ExpiresAt).Seconds())})
	g.record(ctx, session.ID, "opened", 200, 0)
	// The POST landing page establishes the dedicated site before navigation;
	// it contains no ticket, platform credential, or untrusted upstream content.
	writer.Header().Set("Content-Type", "text/html; charset=utf-8")
	writer.Header().Set("Content-Security-Policy", "default-src 'none'; style-src 'unsafe-inline'; base-uri 'none'; form-action 'none'")
	_, _ = io.WriteString(writer, "<!doctype html><html lang=zh-CN><meta charset=utf-8><meta name=referrer content=no-referrer><title>限时服务访问</title><p>限时访问已就绪。</p><p><a href=\"/s/"+session.ID+"/\" rel=\"noreferrer\">打开服务</a></p></html>")
}

func (g *ServiceAccessGateway) sessionFromCookie(request *http.Request) (model.ServiceAccessSession, error) {
	var session model.ServiceAccessSession
	token := ""
	for _, cookie := range request.Cookies() {
		if cookie.Name == serviceAccessCookie {
			if token != "" {
				return session, ErrServiceAccessSession
			}
			token = cookie.Value
		}
	}
	decoded, err := base64.RawURLEncoding.DecodeString(token)
	if err != nil || len(decoded) != 32 {
		return session, ErrServiceAccessSession
	}
	if g.db.WithContext(request.Context()).Where("cookie_hash = ? AND closed_at IS NULL AND expires_at > ?", helmContentDigest([]byte(token)), time.Now()).First(&session).Error != nil || !serviceAccessSessionActive(&session) {
		return session, ErrServiceAccessSession
	}
	return session, nil
}

func (g *ServiceAccessGateway) watchAccess(ctx context.Context, cancel context.CancelFunc, id, cookieHash string) {
	ticker := time.NewTicker(5 * time.Second)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			check, done := context.WithTimeout(ctx, 5*time.Second)
			var session model.ServiceAccessSession
			err := g.db.WithContext(check).Where("id = ? AND cookie_hash = ? AND closed_at IS NULL AND expires_at > ?", id, cookieHash, time.Now()).First(&session).Error
			if err == nil {
				_, err = g.authorize(check, &session)
			}
			done()
			if err != nil {
				cancel()
				return
			}
		}
	}
}

func (g *ServiceAccessGateway) proxyHTTP(ctx context.Context, writer http.ResponseWriter, incoming *http.Request, session *model.ServiceAccessSession, config *rest.Config) {
	client, err := kubernetes.NewForConfig(config)
	if err != nil {
		http.Error(writer, "无法连接目标集群", 502)
		return
	}
	base := client.CoreV1().RESTClient().Get().Namespace(session.Namespace).Resource("services").Name(serviceAccessTargetName(session)).SubResource("proxy").URL()
	base.Path = strings.TrimRight(base.Path, "/") + incoming.URL.Path
	base.RawPath = ""
	base.RawQuery = incoming.URL.RawQuery
	upstream, err := http.NewRequestWithContext(ctx, incoming.Method, base.String(), nil)
	if err != nil {
		http.Error(writer, "无效的服务请求", 400)
		return
	}
	// An allowlist deliberately excludes Cookie, Authorization, forwarding
	// headers, Origin, Referer, WebSocket credentials, and platform user headers.
	for _, name := range []string{"Accept", "Accept-Language", "Range", "If-Range", "If-None-Match", "If-Modified-Since"} {
		if value := incoming.Header.Get(name); value != "" {
			upstream.Header.Set(name, value)
		}
	}
	upstream.Header.Set("Accept-Encoding", "identity")
	transport, err := rest.TransportFor(config)
	if err != nil {
		http.Error(writer, "无法连接目标集群", 502)
		return
	}
	response, err := transport.RoundTrip(upstream)
	if err != nil {
		g.record(context.WithoutCancel(ctx), session.ID, "upstream_failed", 502, 0)
		http.Error(writer, "目标服务访问失败或已停止", 502)
		return
	}
	defer response.Body.Close()
	if response.StatusCode == http.StatusSwitchingProtocols {
		http.Error(writer, "不支持协议升级", 502)
		return
	}
	if response.ContentLength > serviceAccessMaxResponse {
		g.record(ctx, session.ID, "size_limit", 413, 0)
		http.Error(writer, "目标响应超过 32 MiB 上限", 413)
		return
	}
	if location := response.Header.Get("Location"); location != "" {
		redirect, err := serviceAccessRedirect(location, g.origin, session.ID, base, incoming.URL)
		if err != nil {
			g.record(ctx, session.ID, "redirect_blocked", 502, 0)
			http.Error(writer, "目标服务请求跳转至会话范围之外", 502)
			return
		}
		writer.Header().Set("Location", redirect)
	}
	for _, name := range []string{"Content-Type", "Content-Language", "Content-Range", "Accept-Ranges"} {
		if value := response.Header.Get(name); value != "" {
			writer.Header().Set(name, value)
		}
	}
	if writer.Header().Get("Content-Type") == "" {
		writer.Header().Set("Content-Type", "application/octet-stream")
	}
	// Do not forward Set-Cookie, CORS, security policy, Refresh, or authentication
	// challenges. The dedicated gateway retains authority over these headers.
	serviceAccessHeaders(writer.Header())
	writer.Header().Set("Trailer", "X-OpsHub-Proxy-Result")
	writer.WriteHeader(response.StatusCode)
	if incoming.Method == http.MethodHead {
		g.record(ctx, session.ID, "request", response.StatusCode, 0)
		return
	}
	written, err := io.CopyN(writer, response.Body, serviceAccessMaxResponse)
	event, result := "request", "complete"
	if err == nil {
		var probe [1]byte
		n, readErr := response.Body.Read(probe[:])
		if n > 0 || readErr != io.EOF {
			event, result = "size_limit", "truncated"
		}
	} else if !errors.Is(err, io.EOF) {
		event, result = "stream_stopped", "interrupted"
	}
	writer.Header().Set("X-OpsHub-Proxy-Result", result)
	recordCtx, done := context.WithTimeout(context.WithoutCancel(ctx), 3*time.Second)
	defer done()
	g.record(recordCtx, session.ID, event, response.StatusCode, written)
}

func serviceAccessRedirect(location string, origin *url.URL, sessionID string, source ...*url.URL) (string, error) {
	if len(location) > 4096 || strings.ContainsAny(location, "\r\n\\") {
		return "", ErrServiceAccessTarget
	}
	parsed, err := url.Parse(location)
	if err != nil || parsed.User != nil || strings.HasPrefix(location, "//") {
		return "", ErrServiceAccessTarget
	}
	apiPrefix := ""
	var apiURL, businessURL *url.URL
	if len(source) == 2 {
		apiURL, businessURL = source[0], source[1]
		apiPrefix = strings.TrimSuffix(apiURL.Path, businessURL.Path)
	}
	if parsed.IsAbs() {
		gatewayOrigin := parsed.Scheme == origin.Scheme && strings.EqualFold(parsed.Host, origin.Host)
		boundAPIOrigin := apiURL != nil && parsed.Scheme == apiURL.Scheme && strings.EqualFold(parsed.Host, apiURL.Host) && strings.HasPrefix(parsed.Path, apiPrefix+"/")
		if !gatewayOrigin && !boundAPIOrigin {
			return "", ErrServiceAccessTarget
		}
		parsed.Scheme, parsed.Host = "", ""
	}
	if apiPrefix != "" && strings.HasPrefix(parsed.Path, apiPrefix+"/") {
		parsed.Path = strings.TrimPrefix(parsed.Path, apiPrefix)
	} else if strings.HasPrefix(parsed.Path, "/api/v1/namespaces/") {
		return "", ErrServiceAccessTarget
	}
	if businessURL != nil && !strings.HasPrefix(parsed.Path, "/") {
		parsed = businessURL.ResolveReference(parsed)
	}
	if parsed.Path == "" {
		parsed.Path = "/"
	} else if !strings.HasPrefix(parsed.Path, "/") {
		parsed.Path = "/" + path.Clean(parsed.Path)
	}
	if !serviceAccessPathAllowed(parsed) || parsed.Path == "/bootstrap" || parsed.Query().Has("token") || parsed.Query().Has("ticket") {
		return "", ErrServiceAccessTarget
	}
	prefix := "/s/" + sessionID + "/"
	if strings.HasPrefix(parsed.Path, "/s/") {
		if !strings.HasPrefix(parsed.Path, prefix) {
			return "", ErrServiceAccessTarget
		}
	} else {
		parsed.Path = prefix + strings.TrimPrefix(parsed.Path, "/")
	}
	return parsed.String(), nil
}
