// Copyright (c) 2026 DYCloud J.
//
// Permission is hereby granted, free of charge, to any person obtaining a copy of
// this software and associated documentation files (the "Software"), to deal in
// the Software without restriction, including without limitation the rights to
// use, copy, modify, merge, publish, distribute, sublicense, and/or sell copies of
// the Software, and to permit persons to whom the Software is furnished to do so,
// subject to the following conditions:
//
// The above copyright notice and this permission notice shall be included in all
// copies or substantial portions of the Software.
//
// THE SOFTWARE IS PROVIDED "AS IS", WITHOUT WARRANTY OF ANY KIND, EXPRESS OR
// IMPLIED, INCLUDING BUT NOT LIMITED TO THE WARRANTIES OF MERCHANTABILITY, FITNESS
// FOR A PARTICULAR PURPOSE AND NONINFRINGEMENT. IN NO EVENT SHALL THE AUTHORS OR
// COPYRIGHT HOLDERS BE LIABLE FOR ANY CLAIM, DAMAGES OR OTHER LIABILITY, WHETHER
// IN AN ACTION OF CONTRACT, TORT OR OTHERWISE, ARISING FROM, OUT OF OR IN
// CONNECTION WITH THE SOFTWARE OR THE USE OR OTHER DEALINGS IN THE SOFTWARE.

package asset

import (
	"context"
	"crypto/rand"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/google/uuid"
	"github.com/gorilla/websocket"
	assetbiz "github.com/ydcloud-dy/opshub/internal/biz/asset"
	rbacbiz "github.com/ydcloud-dy/opshub/internal/biz/rbac"
	rbacservice "github.com/ydcloud-dy/opshub/internal/service/rbac"
	appLogger "github.com/ydcloud-dy/opshub/pkg/logger"
	"github.com/ydcloud-dy/opshub/pkg/response"
	"go.uber.org/zap"
	"golang.org/x/crypto/ssh"
	"gorm.io/gorm"
)

var upgrader = websocket.Upgrader{
	ReadBufferSize:  1024,
	WriteBufferSize: 1024,
	CheckOrigin:     terminalWebSocketOriginAllowed,
}

const (
	terminalWSReadTimeout   = 90 * time.Second
	terminalWSWriteTimeout  = 10 * time.Second
	terminalWSPingInterval  = 30 * time.Second
	terminalWSOutputBufSize = 128
	terminalTicketTTL       = 45 * time.Second
	terminalWSSubprotocol   = "opshub-terminal"
	terminalTicketPrefix    = "opshub-ticket."
)

var errInvalidTerminalTicket = errors.New("invalid or expired terminal ticket")
var errTerminalPermissionRevoked = errors.New("终端权限已撤销")

type terminalTicketRecord struct {
	rbacservice.JwtClaims
	HostID    uint
	ExpiresAt time.Time
}

type terminalTicketStore struct {
	mu      sync.Mutex
	tickets map[string]terminalTicketRecord
	ttl     time.Duration
	now     func() time.Time
}

func newTerminalTicketStore(ttl time.Duration) *terminalTicketStore {
	if ttl <= 0 {
		ttl = terminalTicketTTL
	}
	return &terminalTicketStore{
		tickets: make(map[string]terminalTicketRecord),
		ttl:     ttl,
		now:     time.Now,
	}
}

func (s *terminalTicketStore) Issue(claims *rbacservice.JwtClaims, hostID uint) (string, time.Time, error) {
	if s == nil || claims == nil || claims.UserID == 0 || hostID == 0 {
		return "", time.Time{}, errInvalidTerminalTicket
	}
	random := make([]byte, 32)
	if _, err := rand.Read(random); err != nil {
		return "", time.Time{}, fmt.Errorf("generate terminal ticket: %w", err)
	}
	ticket := base64.RawURLEncoding.EncodeToString(random)
	now := s.now().UTC()
	expiresAt := now.Add(s.ttl)

	s.mu.Lock()
	defer s.mu.Unlock()
	s.purgeExpiredLocked(now)
	s.tickets[ticket] = terminalTicketRecord{
		JwtClaims: *claims,
		HostID:    hostID,
		ExpiresAt: expiresAt,
	}
	return ticket, expiresAt, nil
}

func (s *terminalTicketStore) Consume(ticket string, hostID uint) (terminalTicketRecord, error) {
	if s == nil || ticket == "" || hostID == 0 {
		return terminalTicketRecord{}, errInvalidTerminalTicket
	}
	now := s.now().UTC()
	s.mu.Lock()
	defer s.mu.Unlock()
	s.purgeExpiredLocked(now)
	record, ok := s.tickets[ticket]
	if !ok || record.HostID != hostID || !record.ExpiresAt.After(now) {
		return terminalTicketRecord{}, errInvalidTerminalTicket
	}
	delete(s.tickets, ticket)
	return record, nil
}

func (s *terminalTicketStore) purgeExpiredLocked(now time.Time) {
	for ticket, record := range s.tickets {
		if !record.ExpiresAt.After(now) {
			delete(s.tickets, ticket)
		}
	}
}

func terminalWebSocketOriginAllowed(req *http.Request) bool {
	if req == nil {
		return false
	}
	originValue := strings.TrimSpace(req.Header.Get("Origin"))
	origin, err := url.Parse(originValue)
	if err != nil || originValue == "" || origin.Scheme == "" || origin.Host == "" || origin.User != nil {
		return false
	}

	requestScheme := "http"
	if req.TLS != nil {
		requestScheme = "https"
	}
	if forwardedProto := firstForwardedHeaderValue(req.Header.Get("X-Forwarded-Proto")); forwardedProto == "http" || forwardedProto == "https" {
		requestScheme = forwardedProto
	}
	if !strings.EqualFold(origin.Scheme, requestScheme) {
		return false
	}

	authorities := []string{req.Host}
	if forwardedHost := firstForwardedHeaderValue(req.Header.Get("X-Forwarded-Host")); forwardedHost != "" {
		authorities = append(authorities, forwardedHost)
	}
	for _, authority := range authorities {
		candidate, parseErr := url.Parse(requestScheme + "://" + authority)
		if parseErr == nil && sameOriginAuthority(origin, candidate) {
			return true
		}
	}
	return false
}

func sameOriginAuthority(left, right *url.URL) bool {
	if left == nil || right == nil || !strings.EqualFold(left.Hostname(), right.Hostname()) {
		return false
	}
	return normalizedOriginPort(left) == normalizedOriginPort(right)
}

func normalizedOriginPort(value *url.URL) string {
	if value == nil {
		return ""
	}
	if port := value.Port(); port != "" {
		return port
	}
	if strings.EqualFold(value.Scheme, "https") {
		return "443"
	}
	return "80"
}

func firstForwardedHeaderValue(value string) string {
	value = strings.TrimSpace(strings.SplitN(value, ",", 2)[0])
	return strings.ToLower(value)
}

func terminalTicketFromSubprotocol(req *http.Request) string {
	if req == nil {
		return ""
	}
	hasTerminalProtocol := false
	ticket := ""
	for _, protocol := range websocket.Subprotocols(req) {
		switch {
		case protocol == terminalWSSubprotocol:
			hasTerminalProtocol = true
		case strings.HasPrefix(protocol, terminalTicketPrefix):
			if ticket != "" {
				return ""
			}
			ticket = strings.TrimPrefix(protocol, terminalTicketPrefix)
		}
	}
	if !hasTerminalProtocol {
		return ""
	}
	return ticket
}

type terminalWSMessage struct {
	messageType int
	data        []byte
}

// HostInfo 主机信息
type HostInfo struct {
	ID           uint
	IP           string
	Port         int
	SSHUser      string
	CredentialID uint
}

// CredentialInfo 凭证信息
type CredentialInfo struct {
	ID         uint
	Type       string
	Username   string
	Password   string
	PrivateKey string
}

// TerminalSession 终端会话
type TerminalSession struct {
	ID             string
	HostID         uint
	HostName       string
	HostIP         string
	SiteGateway    string
	UserID         uint
	Username       string
	AuditRecordID  uint
	SSHClient      *ssh.Client
	Directory      *terminalDirectoryIdentity
	SSHSession     *ssh.Session
	StdinPipe      io.WriteCloser
	StdoutPipe     io.Reader
	StderrPipe     io.Reader
	Recorder       *AsciinemaRecorder // 录制器
	CommandTracker *terminalCommandTracker
	RiskEvents     []*assetbiz.TerminalCommandEvent
	CreatedAt      time.Time
	closeOnce      sync.Once
	closeErr       error
	closeReasonMu  sync.Mutex
	closeReason    string
	abortMu        sync.Mutex
	abortFn        func()
	closedCh       chan struct{}
}

// TerminalManager 终端管理器
type TerminalManager struct {
	sessions         map[string]*TerminalSession
	mu               sync.RWMutex
	hostUseCase      *assetbiz.HostUseCase
	db               *gorm.DB
	recordingStore   *terminalRecordingStore
	openSiteTerminal func(context.Context, uint, uint) (net.Conn, string, error)
}

// NewTerminalManager 创建终端管理器
func NewTerminalManager(hostUseCase *assetbiz.HostUseCase, db *gorm.DB, recordingStore *terminalRecordingStore) *TerminalManager {
	return &TerminalManager{
		sessions:       make(map[string]*TerminalSession),
		hostUseCase:    hostUseCase,
		db:             db,
		recordingStore: recordingStore,
	}
}

func normalizeTerminalCredentialProtocol(protocol string) string {
	protocol = strings.ToLower(strings.TrimSpace(protocol))
	if protocol == "" {
		return assetbiz.ManagementModeSSH
	}
	return protocol
}

func (s *TerminalSession) SetCloseReason(reason string) {
	if reason == "" {
		return
	}
	s.closeReasonMu.Lock()
	defer s.closeReasonMu.Unlock()
	if s.closeReason == "" {
		s.closeReason = reason
	}
}

func (s *TerminalSession) CloseReason() string {
	s.closeReasonMu.Lock()
	defer s.closeReasonMu.Unlock()
	if s.closeReason == "" {
		return "client_closed"
	}
	return s.closeReason
}

func (s *TerminalSession) setAbort(fn func()) {
	s.abortMu.Lock()
	s.abortFn = fn
	s.abortMu.Unlock()
}

func (s *TerminalSession) abort() bool {
	s.abortMu.Lock()
	fn := s.abortFn
	s.abortMu.Unlock()
	if fn == nil {
		return false
	}
	fn()
	return true
}

// CreateSession 创建SSH会话
func (tm *TerminalManager) CreateSession(ctx context.Context, hostID uint, userID uint, username string, cols, rows uint16, approve terminalHostKeyApproval, trackDirectory bool) (*TerminalSession, error) {
	// 获取主机信息
	hostVO, err := tm.hostUseCase.GetByID(ctx, hostID)
	if err != nil {
		return nil, fmt.Errorf("获取主机信息失败: %w", err)
	}
	if !hostVO.SSHAccessEnabled {
		return nil, fmt.Errorf("该主机未启用 SSH 终端")
	}
	if strings.TrimSpace(hostVO.SSHUser) == "" {
		return nil, fmt.Errorf("主机未配置 SSH 用户名")
	}

	// 获取凭证（需要解密后的凭证）
	var credential *assetbiz.Credential
	if hostVO.CredentialID > 0 {
		credentialRepo := tm.hostUseCase.GetCredentialRepo()
		credential, err = credentialRepo.GetByIDDecrypted(ctx, hostVO.CredentialID)
		if err != nil {
			return nil, fmt.Errorf("获取凭证信息失败: %w", err)
		}
	} else {
		return nil, fmt.Errorf("主机未配置凭证")
	}
	if normalizeTerminalCredentialProtocol(credential.Protocol) != assetbiz.ManagementModeSSH {
		return nil, fmt.Errorf("SSH终端需要 SSH 凭据")
	}

	// 解析私钥
	var signer ssh.Signer
	var authMethod ssh.AuthMethod

	if credential.Type == "key" {
		// 使用私钥认证
		signer, err = parseTerminalPrivateKey(credential)
		if err != nil {
			return nil, fmt.Errorf("解析私钥失败: %w", err)
		}
		authMethod = ssh.PublicKeys(signer)
	} else {
		// 使用密码认证
		authMethod = ssh.Password(credential.Password)
	}

	// SSH配置
	address := net.JoinHostPort(hostVO.IP, strconv.Itoa(hostVO.Port))
	config := &ssh.ClientConfig{
		User:            hostVO.SSHUser,
		Auth:            []ssh.AuthMethod{authMethod},
		HostKeyCallback: terminalHostKeyCallback(ctx, terminalDBHostKeyStore{tm.db}, hostID, userID, address, approve),
		Timeout:         10 * time.Second,
	}

	var client *ssh.Client
	var siteGateway string
	if hostVO.AgentSiteGatewayID != 0 {
		if tm.openSiteTerminal == nil {
			return nil, fmt.Errorf("站点网关终端尚未配置")
		}
		var stream net.Conn
		stream, siteGateway, err = tm.openSiteTerminal(ctx, hostID, hostVO.AgentSiteGatewayID)
		if err == nil {
			client, err = terminalSSHClient(ctx, stream, address, config)
		}
	} else {
		client, err = dialTerminalSSH(ctx, address, config)
	}
	if err != nil {
		return nil, fmt.Errorf("SSH连接失败: %w", err)
	}
	// A server that authenticates but never answers channel/PTY requests must
	// not leave the browser permanently connecting or leak an SSH connection.
	setupTimer := time.AfterFunc(15*time.Second, func() { _ = client.Close() })
	defer setupTimer.Stop()
	stopSetup := context.AfterFunc(ctx, func() { _ = client.Close() })
	defer stopSetup()

	// 创建会话
	session, err := client.NewSession()
	if err != nil {
		client.Close()
		return nil, fmt.Errorf("创建SSH会话失败: %w", err)
	}

	// 设置终端模式
	modes := ssh.TerminalModes{
		ssh.ECHO:          1,     // 启用回显
		ssh.TTY_OP_ISPEED: 14400, // 输入速度
		ssh.TTY_OP_OSPEED: 14400, // 输出速度
	}

	if err := session.RequestPty("xterm-256color", int(rows), int(cols), modes); err != nil {
		session.Close()
		client.Close()
		return nil, fmt.Errorf("请求伪终端失败: %w", err)
	}

	// 获取管道
	stdinPipe, err := session.StdinPipe()
	if err != nil {
		session.Close()
		client.Close()
		return nil, fmt.Errorf("获取stdin管道失败: %w", err)
	}

	stdoutPipe, err := session.StdoutPipe()
	if err != nil {
		session.Close()
		client.Close()
		return nil, fmt.Errorf("获取stdout管道失败: %w", err)
	}

	stderrPipe, err := session.StderrPipe()
	if err != nil {
		session.Close()
		client.Close()
		return nil, fmt.Errorf("获取stderr管道失败: %w", err)
	}

	// Start the original login shell, optionally binding directory reads to it.
	var directory *terminalDirectoryIdentity
	var shellErr error
	if trackDirectory && !strings.EqualFold(hostVO.OSType, "windows") {
		directory = newTerminalDirectoryIdentity()
		shellErr = session.Start(directory.command())
		if shellErr != nil {
			directory = nil
			shellErr = session.Shell()
		}
	} else {
		shellErr = session.Shell()
	}
	if err := shellErr; err != nil {
		session.Close()
		client.Close()
		return nil, fmt.Errorf("启动shell失败: %w", err)
	}
	setupTimer.Stop()

	startedAt := time.Now()

	// 创建录制器
	recorder, err := tm.recordingStore.CreateRecorder(int(cols), int(rows))
	if err != nil {
		// 录制失败不影响终端连接，继续
		recorder = nil
	}

	auditRecord := &assetbiz.TerminalSession{
		HostID:    hostID,
		HostName:  hostVO.Name,
		HostIP:    hostVO.IP,
		UserID:    userID,
		Username:  username,
		Status:    "recording",
		StartedAt: &startedAt,
	}
	if recorder != nil {
		auditRecord.RecordingPath = tm.recordingStore.NormalizeForSave(recorder.GetRecordingPath())
	}
	if err := tm.db.Create(auditRecord).Error; err != nil {
		appLogger.Error("创建终端审计记录失败", zap.Error(err))
		auditRecord = nil
	}

	// 创建会话对象
	terminalSession := &TerminalSession{
		ID:             uuid.NewString(),
		HostID:         hostID,
		HostName:       hostVO.Name,
		HostIP:         hostVO.IP,
		SiteGateway:    siteGateway,
		UserID:         userID,
		Username:       username,
		AuditRecordID:  0,
		SSHClient:      client,
		Directory:      directory,
		SSHSession:     session,
		StdinPipe:      stdinPipe,
		StdoutPipe:     stdoutPipe,
		StderrPipe:     stderrPipe,
		Recorder:       recorder,
		CommandTracker: newTerminalCommandTracker(),
		RiskEvents:     make([]*assetbiz.TerminalCommandEvent, 0, 4),
		CreatedAt:      startedAt,
		closedCh:       make(chan struct{}),
	}
	if auditRecord != nil {
		terminalSession.AuditRecordID = auditRecord.ID
	}

	// 保存会话
	tm.mu.Lock()
	tm.sessions[terminalSession.ID] = terminalSession
	tm.mu.Unlock()

	return terminalSession, nil
}

func parseTerminalPrivateKey(credential *assetbiz.Credential) (ssh.Signer, error) {
	if credential == nil {
		return nil, fmt.Errorf("凭据不能为空")
	}
	if credential.Passphrase != "" {
		return ssh.ParsePrivateKeyWithPassphrase([]byte(credential.PrivateKey), []byte(credential.Passphrase))
	}
	return ssh.ParsePrivateKey([]byte(credential.PrivateKey))
}

// GetSession 获取会话
func (tm *TerminalManager) GetSession(sessionID string) (*TerminalSession, bool) {
	tm.mu.RLock()
	defer tm.mu.RUnlock()
	session, ok := tm.sessions[sessionID]
	return session, ok
}

// CloseSession 关闭会话
func (tm *TerminalManager) CloseSession(sessionID string) error {
	tm.mu.Lock()
	session, ok := tm.sessions[sessionID]
	if ok {
		delete(tm.sessions, sessionID)
	}
	tm.mu.Unlock()

	if !ok {
		appLogger.Warn("尝试关闭不存在的会话", zap.String("sessionID", sessionID))
		return fmt.Errorf("会话不存在")
	}

	return tm.closeSession(session)
}

func (tm *TerminalManager) closeSession(session *TerminalSession) error {
	session.closeOnce.Do(func() {
		session.closeErr = tm.finishSession(session)
		if session.closedCh != nil {
			close(session.closedCh)
		}
	})
	return session.closeErr
}

// Shutdown gracefully closes all active SSH terminal sessions when the backend
// receives SIGTERM, flushing .cast recordings and persisting risk events and
// real end timestamps instead of leaving orphan 'recording' rows behind.
func (tm *TerminalManager) Shutdown(ctx context.Context) {
	if tm == nil {
		return
	}
	tm.mu.RLock()
	active := make([]*TerminalSession, 0, len(tm.sessions))
	for _, session := range tm.sessions {
		active = append(active, session)
	}
	tm.mu.RUnlock()
	if len(active) == 0 {
		return
	}

	for _, session := range active {
		session.SetCloseReason("server_shutdown")
		if !session.abort() {
			_ = tm.CloseSession(session.ID)
		}
	}

	waitCtx := ctx
	if waitCtx == nil {
		waitCtx = context.Background()
	}
	waitCtx, cancel := context.WithTimeout(waitCtx, 3*time.Second)
	defer cancel()
	for _, session := range active {
		if session.closedCh == nil {
			continue
		}
		select {
		case <-session.closedCh:
		case <-waitCtx.Done():
			_ = tm.CloseSession(session.ID)
		}
	}
}

func (tm *TerminalManager) finishSession(session *TerminalSession) error {
	endedAt := time.Now()
	appLogger.Info("开始关闭终端会话",
		zap.String("sessionID", session.ID),
		zap.Uint("hostID", session.HostID),
		zap.String("hostName", session.HostName),
		zap.Uint("userID", session.UserID),
		zap.String("username", session.Username))

	closeReason := session.CloseReason()
	status := "failed"
	duration := 0
	fileSize := int64(0)
	recordingPath := ""

	// 关闭录制器并保存会话信息
	if session.Recorder != nil {
		// 关闭录制器
		if err := session.Recorder.Close(); err != nil {
			appLogger.Error("关闭录制器失败", zap.Error(err))
		}

		// 获取录制信息
		duration = session.Recorder.GetDuration()
		fileSize = session.Recorder.GetFileSize()
		recordingPath = tm.recordingStore.NormalizeForSave(session.Recorder.GetRecordingPath())
		if closeReason == "server_shutdown" || closeReason == "server_restarted" {
			status = "interrupted"
		} else {
			status = "completed"
		}

		appLogger.Info("录制信息",
			zap.String("recordingPath", recordingPath),
			zap.Int("duration", duration),
			zap.Int64("fileSize", fileSize))

	} else {
		appLogger.Warn("会话没有录制器", zap.String("sessionID", session.ID))
		if closeReason == "server_shutdown" || closeReason == "server_restarted" {
			status = "interrupted"
		}
		if !session.CreatedAt.IsZero() {
			duration = int(endedAt.Sub(session.CreatedAt).Seconds())
			if duration < 0 {
				duration = 0
			}
		}
	}

	if session.AuditRecordID > 0 {
		updates := map[string]interface{}{
			"recording_path": recordingPath,
			"duration":       duration,
			"file_size":      fileSize,
			"status":         status,
			"started_at":     session.CreatedAt,
			"ended_at":       endedAt,
			"close_reason":   closeReason,
		}
		if err := tm.db.Model(&assetbiz.TerminalSession{}).Where("id = ?", session.AuditRecordID).Updates(updates).Error; err != nil {
			appLogger.Error("更新终端会话记录失败",
				zap.Error(err),
				zap.Uint("sessionID", session.AuditRecordID),
				zap.String("recordingPath", recordingPath))
		}
		if len(session.RiskEvents) > 0 {
			for _, event := range session.RiskEvents {
				event.SessionID = session.AuditRecordID
			}
			if err := tm.db.Create(&session.RiskEvents).Error; err != nil {
				appLogger.Error("保存终端高危命令事件失败",
					zap.Error(err),
					zap.Uint("sessionID", session.AuditRecordID))
			}
		}
	}

	// 关闭SSH连接
	if session.SSHSession != nil {
		session.SSHSession.Close()
	}
	if session.SSHClient != nil {
		session.SSHClient.Close()
	}

	appLogger.Info("终端会话已关闭", zap.String("sessionID", session.ID))
	return nil
}

func (tm *TerminalManager) ReconcileOrphanTerminalSessions(ctx context.Context, now time.Time) (int, error) {
	var sessions []*assetbiz.TerminalSession
	if err := tm.db.WithContext(ctx).
		Where("status = ? OR (close_reason = ? AND (status = ? OR duration <= 0))", "recording", "server_restarted", "timeout").
		Find(&sessions).Error; err != nil {
		return 0, err
	}

	closed := 0
	for _, session := range sessions {
		wasActiveOrphan := session.Status == "recording"
		startedAt := session.CreatedAt
		if session.StartedAt != nil && !session.StartedAt.IsZero() {
			startedAt = *session.StartedAt
		}

		recordingPath := session.RecordingPath
		fileSize := session.FileSize
		var castStats terminalCastStats
		hasCastStats := false
		if tm.recordingStore != nil && strings.TrimSpace(session.RecordingPath) != "" {
			if stats, statErr := tm.recordingStore.InspectStats(session.RecordingPath); statErr == nil {
				hasCastStats = true
				castStats = stats
				recordingPath = tm.recordingStore.NormalizeForSave(stats.ResolvedPath)
				fileSize = stats.FileSize
			}
		}

		var endedAt time.Time
		duration := session.Duration

		switch {
		case hasCastStats && castStats.LastEventOffset > 0 && !startedAt.IsZero():
			endedAt = startedAt.Add(castStats.LastEventOffset)
			if !castStats.ModTime.IsZero() && castStats.ModTime.After(endedAt) && castStats.ModTime.Sub(endedAt) <= 5*time.Minute {
				endedAt = castStats.ModTime
			}
			duration = int(endedAt.Sub(startedAt).Seconds())
			if duration < castStats.DurationSeconds {
				duration = castStats.DurationSeconds
			}
		case hasCastStats && !castStats.ModTime.IsZero() && !startedAt.IsZero() &&
			castStats.ModTime.After(startedAt) && castStats.ModTime.Sub(startedAt) <= 24*time.Hour:
			endedAt = castStats.ModTime
			duration = int(endedAt.Sub(startedAt).Seconds())
		case wasActiveOrphan:
			if !startedAt.IsZero() && session.UpdatedAt.After(startedAt.Add(time.Second)) {
				endedAt = session.UpdatedAt
			} else {
				endedAt = now
			}
			if !startedAt.IsZero() && duration <= 0 {
				duration = int(endedAt.Sub(startedAt).Seconds())
			}
		default:
			if session.EndedAt != nil && !session.EndedAt.IsZero() {
				endedAt = *session.EndedAt
			} else if !session.UpdatedAt.IsZero() {
				endedAt = session.UpdatedAt
			} else {
				endedAt = startedAt
			}
			if !startedAt.IsZero() && duration <= 0 && endedAt.After(startedAt) {
				duration = int(endedAt.Sub(startedAt).Seconds())
			}
		}

		if duration < 0 {
			duration = 0
		}

		updates := map[string]interface{}{
			"duration":     duration,
			"file_size":    fileSize,
			"status":       "interrupted",
			"started_at":   startedAt,
			"ended_at":     endedAt,
			"close_reason": "server_restarted",
		}
		if recordingPath != "" {
			updates["recording_path"] = recordingPath
		}

		if err := tm.db.WithContext(ctx).
			Model(&assetbiz.TerminalSession{}).
			Where("id = ? AND status = ?", session.ID, session.Status).
			Updates(updates).Error; err != nil {
			return closed, err
		}
		closed++
	}

	return closed, nil
}

// IssueTerminalTicket creates a short-lived, host-bound credential for one
// WebSocket upgrade. The surrounding authenticated route and host permission
// middleware must run before this handler.
func (s *HTTPServer) IssueTerminalTicket(c *gin.Context) {
	hostIdStr := c.Param("id")
	hostID, err := strconv.ParseUint(hostIdStr, 10, 32)
	if err != nil || hostID == 0 {
		appLogger.Error("无效的主机ID", zap.String("hostId", hostIdStr), zap.Error(err))
		c.JSON(http.StatusBadRequest, gin.H{"error": "无效的主机ID"})
		return
	}

	claims := rbacservice.GetSessionClaims(c)
	if claims == nil {
		c.JSON(http.StatusUnauthorized, gin.H{"error": "未登录"})
		return
	}
	ticket, expiresAt, err := s.terminalTickets.Issue(claims, uint(hostID))
	if err != nil {
		appLogger.Error("签发终端连接凭据失败", zap.Uint64("hostId", hostID), zap.Uint("userId", claims.UserID), zap.Error(err))
		c.JSON(http.StatusInternalServerError, gin.H{"error": "签发终端连接凭据失败"})
		return
	}

	c.Header("Cache-Control", "no-store")
	c.Header("Pragma", "no-cache")
	response.Success(c, gin.H{
		"ticket":      ticket,
		"expiresAt":   expiresAt,
		"expiresIn":   int(s.terminalTickets.ttl.Seconds()),
		"path":        fmt.Sprintf("/api/v1/public/asset/terminal/%d", hostID),
		"subprotocol": terminalWSSubprotocol,
	})
}

// HandleSSHConnection 处理SSH WebSocket连接
func (s *HTTPServer) HandleSSHConnection(c *gin.Context) {
	hostIdStr := c.Param("id")
	hostId, err := strconv.Atoi(hostIdStr)
	if err != nil || hostId <= 0 {
		appLogger.Error("无效的主机ID", zap.String("hostId", hostIdStr), zap.Error(err))
		c.JSON(http.StatusBadRequest, gin.H{"error": "无效的主机ID"})
		return
	}
	if !websocket.IsWebSocketUpgrade(c.Request) {
		c.JSON(http.StatusBadRequest, gin.H{"error": "请求不是 WebSocket 升级"})
		return
	}
	if !terminalWebSocketOriginAllowed(c.Request) {
		c.JSON(http.StatusForbidden, gin.H{"error": "终端 WebSocket 来源不被允许"})
		return
	}
	ticket := terminalTicketFromSubprotocol(c.Request)
	record, err := s.terminalTickets.Consume(ticket, uint(hostId))
	if err != nil {
		c.JSON(http.StatusUnauthorized, gin.H{"error": "终端连接凭据无效或已过期，请重新申请"})
		return
	}
	authorize := func(ctx context.Context) error {
		if err := s.authMiddleware.ValidateSession(ctx, &record.JwtClaims); err != nil {
			return err
		}
		allowed, err := s.authMiddleware.CheckHostPermission(ctx, record.UserID, record.HostID, rbacbiz.PermissionTerminal)
		if err != nil || !allowed {
			return errTerminalPermissionRevoked
		}
		return nil
	}
	if err := authorize(c.Request.Context()); err != nil {
		status := http.StatusUnauthorized
		if errors.Is(err, errTerminalPermissionRevoked) {
			status = http.StatusForbidden
		}
		c.JSON(status, gin.H{"error": "终端会话已失效或权限已撤销"})
		return
	}
	uid, uname := record.UserID, record.Username
	c.Set("user_id", uid)
	c.Set("username", uname)

	appLogger.Info("WebSocket终端连接请求",
		zap.Int("hostId", hostId),
		zap.Uint("userId", uid),
		zap.String("username", uname))

	// 从URL参数读取终端尺寸，默认80x24
	colsStr := c.DefaultQuery("cols", "80")
	rowsStr := c.DefaultQuery("rows", "24")
	cols, err := strconv.ParseUint(colsStr, 10, 16)
	if err != nil || cols == 0 {
		cols = 80
	}
	rows, err := strconv.ParseUint(rowsStr, 10, 16)
	if err != nil || rows == 0 {
		rows = 24
	}

	appLogger.Info("终端尺寸参数",
		zap.Uint64("cols", cols),
		zap.Uint64("rows", rows),
		zap.String("colsStr", colsStr),
		zap.String("rowsStr", rowsStr))

	// 升级到WebSocket
	responseHeader := http.Header{}
	responseHeader.Set("Sec-WebSocket-Protocol", terminalWSSubprotocol)
	conn, err := upgrader.Upgrade(c.Writer, c.Request, responseHeader)
	if err != nil {
		appLogger.Error("WebSocket升级失败", zap.Error(err))
		c.JSON(http.StatusInternalServerError, gin.H{"error": "WebSocket升级失败"})
		return
	}
	wsCtx, cancel := context.WithCancel(c.Request.Context())
	defer cancel()

	var closeWebSocketOnce sync.Once
	closeWebSocket := func() {
		closeWebSocketOnce.Do(func() {
			_ = conn.Close()
		})
	}
	defer closeWebSocket()
	var revoked atomic.Bool
	go rbacservice.WatchSession(wsCtx, authorize, func() {
		revoked.Store(true)
		cancel()
		closeWebSocket()
	})

	// 设置读取超时，确保连接断开时能及时检测
	refreshReadDeadline := func() {
		_ = conn.SetReadDeadline(time.Now().Add(terminalWSReadTimeout))
	}
	refreshReadDeadline()
	conn.SetPongHandler(func(string) error {
		refreshReadDeadline()
		return nil
	})
	conn.SetCloseHandler(func(code int, text string) error {
		cancel()
		return nil
	})

	// Structured status is opt-in for compatibility with older frontends. SSH
	// output remains binary and cannot be interpreted as a connection event.
	structuredStatus := c.Query("events") == "1"
	var approve terminalHostKeyApproval
	if structuredStatus {
		approve = func(challenge terminalStatus) error { return approveTerminalHostKey(conn, challenge) }
	}
	// Only announce readiness after authentication, PTY and shell startup.
	session, err := s.terminalManager.CreateSession(wsCtx, uint(hostId), uid, uname, uint16(cols), uint16(rows), approve, structuredStatus && c.Query("directory") == "1")
	if err != nil {
		appLogger.Error("SSH会话创建失败", zap.Error(err), zap.Int("hostId", hostId))
		if structuredStatus {
			_ = writeTerminalStatus(conn, terminalStatus{Status: "error", Message: err.Error()})
		} else {
			_ = conn.WriteMessage(websocket.TextMessage, []byte(fmt.Sprintf("连接失败: %s\r\n", err.Error())))
		}
		return
	}

	var closeSSHOnce sync.Once
	closeSSH := func() {
		closeSSHOnce.Do(func() {
			if session.StdinPipe != nil {
				_ = session.StdinPipe.Close()
			}
			if session.SSHSession != nil {
				_ = session.SSHSession.Close()
			}
			if session.SSHClient != nil {
				_ = session.SSHClient.Close()
			}
		})
	}
	session.setAbort(func() {
		cancel()
		closeSSH()
		closeWebSocket()
	})

	defer func() {
		cancel()
		closeSSH()
		if revoked.Load() {
			session.SetCloseReason("permission_revoked")
		}
		if err := s.terminalManager.CloseSession(session.ID); err != nil {
			appLogger.Warn("关闭终端会话失败", zap.String("sessionID", session.ID), zap.Error(err))
		}
	}()
	refreshReadDeadline()
	if structuredStatus {
		if err := writeTerminalStatus(conn, terminalStatus{Status: "ready", SiteGateway: session.SiteGateway, DirectoryTracking: session.Directory != nil}); err != nil {
			return
		}
	}

	appLogger.Info("SSH会话创建成功", zap.String("sessionID", session.ID), zap.Int("hostId", hostId), zap.String("siteGateway", session.SiteGateway))

	monitor := newTerminalMonitor(wsCtx, session.SSHClient)
	defer monitor.close()
	directory := newTerminalDirectory(wsCtx, session.SSHClient, session.Directory)
	defer directory.close()

	writeCh := make(chan terminalWSMessage, terminalWSOutputBufSize)
	var closeWriteOnce sync.Once
	closeWriteCh := func() {
		closeWriteOnce.Do(func() {
			close(writeCh)
		})
	}

	writerDone := make(chan struct{})
	go func() {
		defer close(writerDone)

		pingTicker := time.NewTicker(terminalWSPingInterval)
		defer pingTicker.Stop()

		writeMessage := func(msg terminalWSMessage) bool {
			_ = conn.SetWriteDeadline(time.Now().Add(terminalWSWriteTimeout))
			if err := conn.WriteMessage(msg.messageType, msg.data); err != nil {
				appLogger.Info("WebSocket写入失败",
					zap.String("sessionID", session.ID),
					zap.Error(err))
				session.SetCloseReason("websocket_write_error")
				cancel()
				closeSSH()
				closeWebSocket()
				return false
			}
			return true
		}

		for {
			select {
			case msg, ok := <-writeCh:
				if !ok {
					return
				}
				if !writeMessage(msg) {
					return
				}
			case msg := <-directory.events:
				if !writeMessage(msg) {
					return
				}
			case msg := <-monitor.events:
				if !writeMessage(msg) {
					return
				}
			case <-pingTicker.C:
				if !writeMessage(terminalWSMessage{messageType: websocket.PingMessage, data: []byte("ping")}) {
					return
				}
			case <-wsCtx.Done():
				for {
					select {
					case msg, ok := <-writeCh:
						if !ok {
							return
						}
						if !writeMessage(msg) {
							return
						}
					default:
						return
					}
				}
			}
		}
	}()

	enqueueWebSocketMessage := func(messageType int, data []byte) bool {
		payload := append([]byte(nil), data...)
		select {
		case writeCh <- terminalWSMessage{messageType: messageType, data: payload}:
			return true
		case <-wsCtx.Done():
			return false
		}
	}

	// 启动goroutine从SSH读取输出并投递给单写协程
	var outputWG sync.WaitGroup
	outputWG.Add(2)
	readSSHOutput := func(streamName string, reader io.Reader) {
		defer outputWG.Done()

		buf := make([]byte, 4096)
		for {
			n, err := reader.Read(buf)
			if n > 0 {
				data := append([]byte(nil), buf[:n]...)
				if streamName == "stdout" && session.Directory != nil {
					data = session.Directory.filter(data)
					if len(data) == 0 {
						continue
					}
				}
				// 录制输出
				if session.Recorder != nil {
					if recordErr := session.Recorder.RecordOutput(data); recordErr != nil {
						appLogger.Warn("记录终端输出失败",
							zap.String("sessionID", session.ID),
							zap.String("stream", streamName),
							zap.Error(recordErr))
					}
				}
				if !enqueueWebSocketMessage(websocket.BinaryMessage, data) {
					return
				}
			}
			if err != nil {
				if err != io.EOF {
					appLogger.Info("SSH输出流关闭",
						zap.String("sessionID", session.ID),
						zap.String("stream", streamName),
						zap.Error(err))
					session.SetCloseReason("ssh_stream_closed")
					cancel()
					closeSSH()
					closeWebSocket()
				}
				return
			}
		}
	}

	go readSSHOutput("stdout", session.StdoutPipe)
	go readSSHOutput("stderr", session.StderrPipe)

	outputDone := make(chan struct{})
	go func() {
		outputWG.Wait()
		close(outputDone)
		closeWriteCh()
		session.SetCloseReason("ssh_stream_closed")
		cancel()
		<-writerDone
		closeWebSocket()
	}()

	// 处理来自WebSocket的消息并发送到SSH
readLoop:
	for {
		// 每次读取前更新超时时间
		refreshReadDeadline()

		messageType, data, err := conn.ReadMessage()
		if err != nil {
			appLogger.Info("WebSocket连接关闭", zap.String("sessionID", session.ID), zap.Error(err))
			session.SetCloseReason("websocket_read_error")
			cancel()
			closeSSH()
			break
		}

		if messageType == websocket.TextMessage {
			// 尝试解析JSON消息（可能是resize命令）
			var msg map[string]interface{}
			if err := json.Unmarshal(data, &msg); err == nil {
				if msg["type"] == "directory_subscribe" {
					if structuredStatus {
						enabled, enabledOK := msg["enabled"].(bool)
						id, idOK := msg["subscriptionId"].(string)
						if enabledOK && idOK {
							directory.subscribe(enabled, id)
						}
					}
					continue
				}
				if msg["type"] == "monitor_subscribe" {
					if structuredStatus {
						enabled, enabledOK := msg["enabled"].(bool)
						id, idOK := msg["subscriptionId"].(string)
						if enabledOK && idOK {
							monitor.subscribe(enabled, id)
						}
					}
					// Control messages never reach the shell or command audit stream.
					continue
				}
				if msgType, ok := msg["type"].(string); ok && msgType == "resize" {
					cols, colsOk := msg["cols"].(float64)
					rows, rowsOk := msg["rows"].(float64)
					if colsOk && rowsOk {
						// 调整SSH会话窗口大小
						if err := session.SSHSession.WindowChange(int(rows), int(cols)); err != nil {
							appLogger.Error("调整窗口大小失败", zap.Error(err))
						}
						continue
					}
				}
			}
			// 如果不是resize命令，当作普通输入发送到SSH
			// 录制输入
			if session.Recorder != nil {
				if err := session.Recorder.RecordInput(data); err != nil {
					appLogger.Warn("记录终端输入失败", zap.String("sessionID", session.ID), zap.Error(err))
				}
			}
			for _, command := range session.CommandTracker.Feed(data) {
				if event := buildTerminalRiskEvent(session, command, time.Now()); event != nil {
					session.RiskEvents = append(session.RiskEvents, event)
				}
			}
			if _, err := session.StdinPipe.Write(data); err != nil {
				appLogger.Info("写入SSH输入失败", zap.String("sessionID", session.ID), zap.Error(err))
				session.SetCloseReason("stdin_write_error")
				cancel()
				closeSSH()
				closeWebSocket()
				break readLoop
			}
		} else if messageType == websocket.BinaryMessage {
			// 录制输入
			if session.Recorder != nil {
				if err := session.Recorder.RecordInput(data); err != nil {
					appLogger.Warn("记录终端输入失败", zap.String("sessionID", session.ID), zap.Error(err))
				}
			}
			for _, command := range session.CommandTracker.Feed(data) {
				if event := buildTerminalRiskEvent(session, command, time.Now()); event != nil {
					session.RiskEvents = append(session.RiskEvents, event)
				}
			}
			if _, err := session.StdinPipe.Write(data); err != nil {
				appLogger.Info("写入SSH输入失败", zap.String("sessionID", session.ID), zap.Error(err))
				session.SetCloseReason("stdin_write_error")
				cancel()
				closeSSH()
				closeWebSocket()
				break readLoop
			}
		}
	}

	cancel()
	closeSSH()
	<-outputDone
	closeWriteCh()
	<-writerDone
	appLogger.Info("终端会话结束", zap.String("sessionID", session.ID))
}

// ResizeTerminal 调整终端大小
func (s *HTTPServer) ResizeTerminal(c *gin.Context) {
	c.JSON(http.StatusOK, gin.H{"message": "终端大小调整功能待实现"})
}
