package main

import (
	"context"
	"errors"
	"io"
	"net"
	"net/http"
	"net/http/httputil"
	"net/url"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/ydcloud-dy/opshub/pkg/agentfiles"
	"github.com/ydcloud-dy/opshub/pkg/agentgateway"
	"golang.org/x/time/rate"
)

const (
	siteFileBytesPerSecond = 2 << 20
	siteFileReadBurst      = 64 << 10
	siteFileBodyLimit      = agentfiles.MaxUploadBytes + 1<<20
	siteFileSessionTimeout = 30 * time.Minute
)

func newSiteFilesHTTPTransport() *http.Transport {
	return &http.Transport{
		DialContext:            (&net.Dialer{Timeout: 5 * time.Second}).DialContext,
		DisableCompression:     true,
		DisableKeepAlives:      true,
		ResponseHeaderTimeout:  30 * time.Second,
		MaxResponseHeaderBytes: 64 << 10,
	}
}

func (g *gateway) serveSiteFiles(ctx context.Context, assignment *agentgateway.Assignment, transport http.RoundTripper, transfers chan struct{}) {
	openCtx, stopOpen := context.WithDeadline(ctx, assignment.Deadline)
	defer stopOpen()
	ws := g.dialSiteStream(openCtx, agentgateway.FilesPath, agentgateway.FilesTicketHeader, assignment.Lease, "Windows 文件")
	if ws == nil {
		return
	}
	defer ws.Close()

	handler, err := g.siteFileTargetHandler(assignment, transport, transfers)
	opened := agentgateway.TerminalOpenResult{Ready: err == nil}
	if err != nil {
		opened.Error = err.Error()
	}
	_ = ws.SetWriteDeadline(assignment.Deadline)
	if err := ws.WriteJSON(opened); err != nil || !opened.Ready {
		return
	}
	stopOpen()

	sessionCtx, cancel := context.WithTimeout(ctx, siteFileSessionTimeout)
	defer cancel()
	srv := &http.Server{
		Handler:                      handler,
		BaseContext:                  func(net.Listener) context.Context { return sessionCtx },
		ReadHeaderTimeout:            5 * time.Second,
		ReadTimeout:                  siteFileSessionTimeout,
		WriteTimeout:                 siteFileSessionTimeout,
		MaxHeaderBytes:               16 << 10,
		DisableGeneralOptionsHandler: true,
	}
	srv.SetKeepAlivesEnabled(false)
	bridge, httpConn := net.Pipe()
	listener := &siteFileListener{conn: httpConn, closed: make(chan struct{})}
	defer httpConn.Close()
	defer bridge.Close()
	defer listener.Close()
	defer srv.Close()
	go func() { _ = srv.Serve(listener) }()
	agentgateway.BridgeTerminal(sessionCtx, bridge, ws)
}

func (g *gateway) siteFileTargetHandler(task *agentgateway.Assignment, transport http.RoundTripper, transfers chan struct{}) (http.Handler, error) {
	target := task.Target
	if task.SiteURL != g.identity.URL || target.OS != "windows" {
		return nil, errors.New("站点网关身份或目标系统与文件任务不匹配")
	}
	if target.Address == "" && target.Port == 0 {
		if g.localFiles == nil {
			return nil, errors.New("网关本机未启用 Windows 文件服务，请配置授权上传目录")
		}
		return restrictSiteFileRequests(g.localFiles, transfers, false), nil
	}
	if !g.allowed(target.Address) || target.Port < 1 || target.Port > 65535 {
		return nil, errors.New("Windows 文件任务的目标地址或端口超出本站点授权范围")
	}

	endpoint := &url.URL{Scheme: "http", Host: net.JoinHostPort(target.Address, strconv.Itoa(target.Port))}
	proxy := &httputil.ReverseProxy{
		Transport: transport,
		Rewrite: func(request *httputil.ProxyRequest) {
			request.SetURL(endpoint)
			// Relay only the headers that the ordinary Agent file API uses.
			for name := range request.Out.Header {
				switch http.CanonicalHeaderKey(name) {
				case "Authorization", "Content-Type", "Range", "If-Range", "X-Upload-Offset", "X-Chunk-Sha256":
				default:
					request.Out.Header.Del(name)
				}
			}
		},
		ModifyResponse: func(resp *http.Response) error {
			if resp.StatusCode >= 300 && resp.StatusCode < 400 && resp.Header.Get("Location") != "" {
				return errors.New("目标 Windows Agent 文件服务返回了跳转")
			}
			if resp.Request != nil && resp.Request.URL.Path == "/files/download" && (resp.StatusCode == http.StatusOK || resp.StatusCode == http.StatusPartialContent) {
				resp.Body = newSiteFileRateBody(resp.Request.Context(), resp.Body)
			}
			return nil
		},
		ErrorHandler: func(w http.ResponseWriter, _ *http.Request, _ error) {
			http.Error(w, "站点网关无法访问目标 Windows Agent 文件服务", http.StatusBadGateway)
		},
	}
	return restrictSiteFileRequests(proxy, transfers, true), nil
}

func restrictSiteFileRequests(next http.Handler, transfers chan struct{}, allowDownload bool) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if !validSiteFileRequest(r, allowDownload) {
			http.NotFound(w, r)
			return
		}
		upload := r.Method == http.MethodPost
		chunkUpload := r.Method == http.MethodPatch
		if upload && r.ContentLength > siteFileBodyLimit {
			http.Error(w, "文件超过站点网关上传大小限制", http.StatusRequestEntityTooLarge)
			return
		}
		if chunkUpload && r.ContentLength > agentfiles.MaxResumableChunkBytes+(64<<10) {
			http.Error(w, "分片超过站点网关上传大小限制", http.StatusRequestEntityTooLarge)
			return
		}
		if r.Method == http.MethodPut && r.ContentLength > (32<<10) {
			http.Error(w, "续传初始化请求过大", http.StatusRequestEntityTooLarge)
			return
		}
		if upload || chunkUpload || r.URL.Path == "/files/download" {
			select {
			case transfers <- struct{}{}:
				defer func() { <-transfers }()
			default:
				http.Error(w, "本站点已有文件传输，请稍后重试", http.StatusTooManyRequests)
				return
			}
		}
		if upload {
			r.Body = newSiteFileRateBody(r.Context(), http.MaxBytesReader(w, r.Body, siteFileBodyLimit))
		} else if chunkUpload {
			r.Body = newSiteFileRateBody(r.Context(), http.MaxBytesReader(w, r.Body, agentfiles.MaxResumableChunkBytes+(64<<10)))
		} else if r.Method == http.MethodPut {
			r.Body = http.MaxBytesReader(w, r.Body, 32<<10)
		}
		next.ServeHTTP(w, r)
	})
}

func validSiteFileRequest(r *http.Request, allowDownload bool) bool {
	hasBodyAllowed := r.Method == http.MethodPost || r.Method == http.MethodPatch || r.Method == http.MethodPut
	if r.URL.IsAbs() || r.URL.Opaque != "" || r.URL.Host != "" || r.URL.EscapedPath() != r.URL.Path ||
		(!hasBodyAllowed && r.ContentLength != 0) {
		return false
	}
	switch r.URL.Path {
	case "/files", "/files/capabilities":
		return r.Method == http.MethodGet
	case "/files/upload":
		return r.Method == http.MethodPost
	case "/files/download":
		return allowDownload && r.Method == http.MethodGet
	}
	if id, ok := strings.CutPrefix(r.URL.Path, "/files/transfers/"); ok &&
		len(id) > 0 && len(id) <= 128 &&
		(r.Method == http.MethodGet || r.Method == http.MethodDelete || r.Method == http.MethodPut || r.Method == http.MethodPatch) {
		for _, ch := range id {
			if ch != '-' && ch != '_' && !(ch >= '0' && ch <= '9') && !(ch >= 'a' && ch <= 'z') && !(ch >= 'A' && ch <= 'Z') {
				return false
			}
		}
		return true
	}
	return false
}

type siteFileRateBody struct {
	io.ReadCloser
	ctx     context.Context
	limiter *rate.Limiter
}

func newSiteFileRateBody(ctx context.Context, body io.ReadCloser) *siteFileRateBody {
	return &siteFileRateBody{ReadCloser: body, ctx: ctx, limiter: rate.NewLimiter(siteFileBytesPerSecond, siteFileReadBurst)}
}

func (b *siteFileRateBody) Read(buffer []byte) (int, error) {
	if len(buffer) > siteFileReadBurst {
		buffer = buffer[:siteFileReadBurst]
	}
	n, err := b.ReadCloser.Read(buffer)
	if n > 0 {
		if waitErr := b.limiter.WaitN(b.ctx, n); waitErr != nil {
			return 0, waitErr
		}
	}
	return n, err
}

// A site file HTTP exchange is private to the authenticated WebSocket and
// serves exactly one connection, without opening a local listening port.
type siteFileListener struct {
	conn     net.Conn
	accepted bool
	closed   chan struct{}
	once     sync.Once
}

func (l *siteFileListener) Accept() (net.Conn, error) {
	if !l.accepted {
		l.accepted = true
		return l.conn, nil
	}
	<-l.closed
	return nil, net.ErrClosed
}

func (l *siteFileListener) Close() error {
	l.once.Do(func() { close(l.closed) })
	return nil
}

func (l *siteFileListener) Addr() net.Addr { return l.conn.LocalAddr() }
