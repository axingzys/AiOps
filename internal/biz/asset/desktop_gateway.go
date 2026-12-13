package asset

import (
	"context"
	"crypto/rand"
	"crypto/subtle"
	"crypto/tls"
	"encoding/base64"
	"errors"
	"fmt"
	"net"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/ydcloud-dy/opshub/pkg/agentgateway"
	"github.com/ydcloud-dy/opshub/pkg/desktop/gateway"
)

var ErrDesktopAccess = errors.New("无权访问该桌面会话")
var ErrDesktopState = errors.New("桌面会话状态已改变，请重新创建连接")
var ErrDesktopTicket = errors.New("桌面连接票据无效或已过期")

type desktopGateway interface {
	Prepare(context.Context, string, string, gateway.Credential) (*gateway.Prepared, error)
	Terminate(context.Context, string) error
	WebSocketURL() string
	TLSConfig() *tls.Config
}

type desktopRuntime struct {
	authorize   func(context.Context) error
	token       string
	destination string
	ticket      string
	expires     time.Time
	claimed     bool
	cancel      context.CancelFunc
	siteRelay   *desktopSiteRelay
	diagnostics desktopDiagnostics
}

type DesktopRecordingOptions struct {
	Enabled            bool  `json:"enabled"`
	MaxChunkBytes      int64 `json:"maxChunkBytes"`
	MaxBytes           int64 `json:"maxBytes"`
	TimesliceMS        int   `json:"timesliceMs"`
	FrameRate          int   `json:"frameRate"`
	VideoBitsPerSecond int   `json:"videoBitsPerSecond"`
}

type DesktopConnectResponse struct {
	SessionID        uint                    `json:"sessionId"`
	SessionUUID      string                  `json:"sessionUuid"`
	GatewayURL       string                  `json:"gatewayUrl"`
	Destination      string                  `json:"destination"`
	AuthToken        string                  `json:"authToken"`
	Username         string                  `json:"username"`
	Password         string                  `json:"password"`
	Width            int                     `json:"width"`
	Height           int                     `json:"height"`
	ConnectionMode   string                  `json:"connectionMode"`
	FixedResolution  bool                    `json:"fixedResolution,omitempty"`
	SiteGatewayName  string                  `json:"siteGatewayName,omitempty"`
	PerformanceFlags    uint32                  `json:"performanceFlags"`
	FileUploadEnabled   *bool                   `json:"fileUploadEnabled,omitempty"`
	FileDownloadEnabled *bool                   `json:"fileDownloadEnabled,omitempty"`
	Recording           DesktopRecordingOptions `json:"recording"`
}

type DesktopTunnel struct {
	Authorize          func(context.Context) error
	Token              string
	Destination        string
	Context            context.Context
	URL                string
	TLSConfig          *tls.Config
	UserID             uint
	HostID             uint
	BrowserDiagnostics *agentgateway.WebSocketLinkDiagnostics
}

func (uc *DesktopSessionUseCase) sessionLock(id uint) *sync.Mutex {
	return &uc.locks[id%uint(len(uc.locks))]
}

func (uc *DesktopSessionUseCase) desktopTarget(ctx context.Context, hostID uint) (*Host, *Credential, error) {
	host, err := uc.hostRepo.GetByID(ctx, hostID)
	if err != nil {
		return nil, nil, fmt.Errorf("主机不存在")
	}
	if host.OSType != "windows" || !host.DesktopEnabled || (host.DesktopProtocol != "" && host.DesktopProtocol != "rdp") {
		return nil, nil, fmt.Errorf("该主机未启用 Windows RDP 桌面访问")
	}
	if !host.DesktopIgnoreCert {
		return nil, nil, fmt.Errorf("当前浏览器 RDP 网关不支持严格校验目标 Windows 证书，请先确认该资产的证书策略")
	}
	if host.DesktopSecurity != "" && host.DesktopSecurity != "nla" && host.DesktopSecurity != "any" {
		return nil, nil, fmt.Errorf("当前浏览器 RDP 需要 NLA 身份认证，请调整资产桌面安全模式")
	}
	if host.DesktopCredentialID == 0 {
		return nil, nil, fmt.Errorf("主机未配置桌面凭据")
	}
	credential, err := uc.credentialRepo.GetByIDDecrypted(ctx, host.DesktopCredentialID)
	if err != nil {
		return nil, nil, fmt.Errorf("获取桌面凭据失败")
	}
	if (credential.Protocol != "" && credential.Protocol != "rdp") || credential.Type != "password" || credential.Username == "" || credential.Password == "" {
		return nil, nil, fmt.Errorf("RDP 桌面需要完整的密码凭据")
	}
	return host, credential, nil
}

func (uc *DesktopSessionUseCase) PrepareConnection(ctx context.Context, id, userID uint, req *DesktopConnectRequest) (*DesktopConnectResponse, error) {
	mu := uc.sessionLock(id)
	mu.Lock()
	defer mu.Unlock()
	session, err := uc.sessionRepo.GetByID(ctx, id)
	if err != nil || session.UserID != userID || userID == 0 {
		return nil, ErrDesktopAccess
	}
	if session.Provider != "ironrdp" || session.Status != "creating" {
		return nil, ErrDesktopState
	}
	if _, exists := uc.runtimes.Load(id); exists {
		return nil, ErrDesktopState
	}
	mode := session.ConnectionMode
	width, height := 1280, 720
	_, _ = fmt.Sscanf(session.Resolution, "%dx%d", &width, &height)
	if req != nil {
		if req.Width < 0 || req.Height < 0 || req.Width > 16384 || req.Height > 16384 {
			return nil, fmt.Errorf("无效的桌面尺寸")
		}
		if req.ConnectionMode != "" {
			mode = req.ConnectionMode
		}
		if req.Width > 0 {
			width = req.Width
		}
		if req.Height > 0 {
			height = req.Height
		}
	}
	profile, err := desktopProfile(mode)
	if err != nil {
		return nil, err
	}
	fixedResolution := req != nil && req.FixedResolution
	if fixedResolution {
		if profile.mode != DesktopModeLowBandwidth {
			return nil, fmt.Errorf("固定分辨率仅适用于省带宽模式")
		}
		width, height = 1280, 720
	}
	width, height = desktopDimensions(width, height)
	var authorize func(context.Context) error
	if req != nil {
		authorize = req.Authorize
	}
	if authorize != nil {
		if err := authorize(ctx); err != nil {
			return nil, ErrDesktopAccess
		}
	}
	if !uc.cfg.Enabled || uc.gateway == nil || uc.gatewayErr != nil {
		return nil, fmt.Errorf("RDP 网关未就绪")
	}
	host, credential, err := uc.desktopTarget(ctx, session.HostID)
	if err != nil {
		return nil, err
	}
	session.ConnectionMode = profile.mode
	session.Resolution = fmt.Sprintf("%dx%d", width, height)
	if err := uc.sessionRepo.Update(ctx, session); err != nil {
		return nil, fmt.Errorf("保存桌面连接配置失败: %w", err)
	}
	port := host.DesktopPort
	if port == 0 {
		port = 3389
	}
	secret := make([]byte, 32)
	if _, err = rand.Read(secret); err != nil {
		return nil, fmt.Errorf("生成连接票据失败")
	}
	ticket := base64.RawURLEncoding.EncodeToString(secret)
	destination := net.JoinHostPort(host.IP, strconv.Itoa(port))
	siteName := ""
	siteDiagnostics := &agentgateway.WebSocketLinkDiagnostics{}
	relay, err := uc.openSiteDesktopRelay(ctx, host, siteDiagnostics)
	if err != nil {
		return nil, err
	}
	if relay != nil {
		destination = relay.listener.Addr().String()
		siteName = relay.gatewayName
	}
	prepared, err := uc.gateway.Prepare(ctx, session.SessionUUID, destination, gateway.Credential{Username: credential.Username, Password: credential.Password, Domain: credential.Domain})
	if err != nil {
		if relay != nil {
			relay.close()
		}
		return nil, fmt.Errorf("RDP 网关准备连接失败")
	}
	runtime := &desktopRuntime{authorize: authorize, ticket: ticket, expires: prepared.ExpiresAt, token: prepared.Token, destination: prepared.Destination, siteRelay: relay}
	if relay != nil {
		runtime.diagnostics.site = siteDiagnostics
		go relay.serve(prepared.ExpiresAt)
	}
	uc.runtimes.Store(id, runtime)
	fileUploadEnabled := !uc.cfg.DisableUpload
	fileDownloadEnabled := !uc.cfg.DisableDownload
	return &DesktopConnectResponse{
		SessionID: id, SessionUUID: session.SessionUUID,
		GatewayURL:  fmt.Sprintf("/api/v1/public/desktop-sessions/%d/tunnel?ticket=%s", id, ticket),
		Destination: prepared.Destination, AuthToken: prepared.Token, Username: prepared.ProxyUsername, Password: prepared.ProxyPassword,
		Width: width, Height: height, ConnectionMode: profile.mode, FixedResolution: fixedResolution, SiteGatewayName: siteName, PerformanceFlags: profile.performanceFlags,
		FileUploadEnabled:   &fileUploadEnabled,
		FileDownloadEnabled: &fileDownloadEnabled,
		Recording:           DesktopRecordingOptions{Enabled: session.RecordingPath != "", MaxChunkBytes: 8 << 20, MaxBytes: 2 << 30, TimesliceMS: 2000, FrameRate: profile.frameRate, VideoBitsPerSecond: profile.videoBitsPerSecond},
	}, nil
}

// ClaimTunnel atomically consumes the opaque platform ticket before opening any
// upstream connection. A second tab cannot attach to or resume this session.
func (uc *DesktopSessionUseCase) ClaimTunnel(ctx context.Context, id uint, ticket string) (*DesktopTunnel, error) {
	mu := uc.sessionLock(id)
	mu.Lock()
	defer mu.Unlock()
	value, ok := uc.runtimes.Load(id)
	if !ok {
		return nil, ErrDesktopTicket
	}
	runtime := value.(*desktopRuntime)
	if runtime.claimed || ticket == "" || time.Now().After(runtime.expires) || subtle.ConstantTimeCompare([]byte(runtime.ticket), []byte(ticket)) != 1 {
		return nil, ErrDesktopTicket
	}
	runtime.ticket = ""
	runtime.claimed = true
	session, err := uc.sessionRepo.GetByID(ctx, id)
	if err != nil || session.Status != "creating" || session.Provider != "ironrdp" {
		return nil, ErrDesktopState
	}
	tunnelCtx, cancel := context.WithCancel(context.Background())
	runtime.cancel = cancel
	return &DesktopTunnel{Authorize: runtime.authorize, Token: runtime.token, Destination: runtime.destination, Context: tunnelCtx, URL: uc.gateway.WebSocketURL(), TLSConfig: uc.gateway.TLSConfig(), UserID: session.UserID, HostID: session.HostID, BrowserDiagnostics: &runtime.diagnostics.browser}, nil
}

func (uc *DesktopSessionUseCase) Connected(ctx context.Context, id, userID uint) error {
	mu := uc.sessionLock(id)
	mu.Lock()
	defer mu.Unlock()
	session, err := uc.sessionRepo.GetByID(ctx, id)
	if err != nil || userID == 0 || session.UserID != userID {
		return ErrDesktopAccess
	}
	value, ok := uc.runtimes.Load(id)
	if !ok || !value.(*desktopRuntime).claimed {
		return ErrDesktopState
	}
	if session.Status == "active" {
		return nil
	}
	if session.Status != "creating" {
		return ErrDesktopState
	}
	now := time.Now()
	session.Status = "active"
	session.StartedAt = &now
	return uc.sessionRepo.Update(ctx, session)
}

func (uc *DesktopSessionUseCase) stopDesktop(ctx context.Context, session *DesktopSession) error {
	if value, ok := uc.runtimes.LoadAndDelete(session.ID); ok {
		runtime := value.(*desktopRuntime)
		if cancel := runtime.cancel; cancel != nil {
			cancel()
		}
		if runtime.siteRelay != nil {
			runtime.siteRelay.close()
		}
		if snapshot := runtime.diagnostics.snapshot(); snapshot != nil {
			uc.diagnosticsArchive.remember(session.ID, snapshot)
			logDesktopDiagnostics("desktop_diagnostics_final", session, snapshot)
		}
	}
	if session.Provider == "ironrdp" && uc.gateway != nil {
		timeout, cancel := context.WithTimeout(context.WithoutCancel(ctx), 10*time.Second)
		defer cancel()
		if err := uc.gateway.Terminate(timeout, session.SessionUUID); err != nil {
			return fmt.Errorf("RDP 连接已断开，但网关未确认终止，请重试")
		}
	}
	return nil
}

// Only configured recording roots are readable/deletable. Legacy recordings
// remain available from the former default root mounted read-only at rollout.
func (uc *DesktopSessionUseCase) validateRecordingPath(session *DesktopSession) error {
	path := strings.TrimSpace(session.RecordingPath)
	if path == "" {
		return nil
	}
	roots := []string{uc.cfg.RecordingPath}
	if session.Provider == "guacamole" {
		roots = append(roots, "/var/lib/guacamole/recordings")
	}
	for _, root := range roots {
		if strings.TrimSpace(root) == "" {
			continue
		}
		base, err := filepath.Abs(root)
		if err != nil {
			continue
		}
		file, err := filepath.Abs(path)
		if err != nil {
			continue
		}
		rel, err := filepath.Rel(base, file)
		if err == nil && rel != "." && rel != ".." && !strings.HasPrefix(rel, ".."+string(filepath.Separator)) {
			return nil
		}
	}
	return fmt.Errorf("录屏文件路径无效")
}
