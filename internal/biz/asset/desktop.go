package asset

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"github.com/google/uuid"
	"github.com/ydcloud-dy/opshub/internal/conf"
	"github.com/ydcloud-dy/opshub/pkg/desktop/gateway"
)

type DesktopSessionUseCase struct {
	recordings         *DesktopRecordingStore
	hostRepo           HostRepo
	credentialRepo     CredentialRepo
	sessionRepo        DesktopSessionRepo
	cfg                conf.DesktopConfig
	gateway            desktopGateway
	gatewayErr         error
	siteRDP            siteRDPConnector
	sitePreflightRepo  SiteGatewayPreflightRepo
	locks              [64]sync.Mutex
	runtimes           sync.Map
	diagnosticsArchive desktopDiagnosticsArchive
}

const (
	desktopSessionStaleAfter        = 2 * time.Minute
	desktopSessionReconcileInterval = 1 * time.Minute
	desktopSessionReconcileBatch    = 100
)

func NewDesktopSessionUseCase(hostRepo HostRepo, credentialRepo CredentialRepo, sessionRepo DesktopSessionRepo, cfg conf.DesktopConfig) *DesktopSessionUseCase {
	uc := &DesktopSessionUseCase{
		hostRepo:       hostRepo,
		credentialRepo: credentialRepo,
		sessionRepo:    sessionRepo,
		cfg:            cfg,
		recordings:     NewDesktopRecordingStore(),
	}
	if cfg.Enabled {
		uc.gateway, uc.gatewayErr = gateway.NewClient(gateway.Config{BaseURL: cfg.GatewayURL, ProvisionerPrivateKeyFile: cfg.GatewayProvisionerPrivateKeyFile, TLSCAFile: cfg.GatewayTLSCAFile, TokenTTL: time.Duration(cfg.TokenTTLSeconds) * time.Second})
	}
	return uc
}

func (uc *DesktopSessionUseCase) CreateLaunch(ctx context.Context, hostID, userID uint, username, clientIP string, req *DesktopLaunchRequest) (*DesktopLaunchResponse, error) {
	if !uc.cfg.Enabled {
		return nil, fmt.Errorf("远程桌面功能未启用")
	}
	if uc.cfg.Provider != "" && uc.cfg.Provider != "ironrdp" {
		return nil, fmt.Errorf("请将桌面网关配置迁移至 ironrdp")
	}
	if uc.gateway == nil || uc.gatewayErr != nil {
		return nil, fmt.Errorf("RDP 网关配置无效，请检查网关地址和签名密钥")
	}
	if userID == 0 {
		return nil, fmt.Errorf("请先登录")
	}
	host, _, err := uc.desktopTarget(ctx, hostID)
	if err != nil {
		return nil, err
	}
	sessionUUID := uuid.NewString()
	resolution := ""
	if req != nil && req.Width > 0 && req.Height > 0 {
		resolution = fmt.Sprintf("%dx%d", min(req.Width, 7680), min(req.Height, 4320))
	}
	recordingPath := ""
	if uc.cfg.RecordingPath != "" {
		recordingPath, err = filepath.Abs(filepath.Join(uc.cfg.RecordingPath, sessionUUID+".webm"))
		if err != nil {
			return nil, fmt.Errorf("录像目录配置无效")
		}
	}
	session := &DesktopSession{SessionUUID: sessionUUID, HostID: host.ID, HostName: host.Name, HostIP: host.IP, UserID: userID, Username: username, Provider: "ironrdp", Protocol: "rdp", Status: "creating", ClientIP: clientIP, Resolution: resolution, RecordingPath: recordingPath}
	if err := uc.sessionRepo.Create(ctx, session); err != nil {
		return nil, fmt.Errorf("创建桌面会话失败: %w", err)
	}
	return &DesktopLaunchResponse{SessionID: session.ID, SessionUUID: sessionUUID, Provider: "ironrdp", Status: session.Status}, nil
}

func (uc *DesktopSessionUseCase) StartStaleSessionReconciler(ctx context.Context) {
	go func() {
		_, _ = uc.ReconcileStaleOpenSessions(ctx, time.Now())
		uc.ReconcileHistoricalRecordings(ctx)

		ticker := time.NewTicker(desktopSessionReconcileInterval)
		defer ticker.Stop()

		for {
			select {
			case <-ctx.Done():
				return
			case now := <-ticker.C:
				_, _ = uc.ReconcileStaleOpenSessions(ctx, now)
				uc.ReconcileHistoricalRecordings(ctx)
			}
		}
	}()
}

func (uc *DesktopSessionUseCase) List(ctx context.Context, page, pageSize int, keyword, status string, userID uint) ([]*DesktopSessionInfo, int64, error) {
	list, total, err := uc.sessionRepo.List(ctx, page, pageSize, keyword, status, userID)
	if err != nil {
		return nil, 0, err
	}

	out := make([]*DesktopSessionInfo, 0, len(list))
	for _, session := range list {
		out = append(out, uc.toDesktopSessionInfo(session))
	}

	return out, total, nil
}

func (uc *DesktopSessionUseCase) ListByUserID(ctx context.Context, userID uint, page, pageSize int) ([]*DesktopSessionInfo, int64, error) {
	return uc.List(ctx, page, pageSize, "", "", userID)
}

func (uc *DesktopSessionUseCase) GetByID(ctx context.Context, id, userID uint) (*DesktopSessionInfo, error) {
	session, err := uc.sessionRepo.GetByID(ctx, id)
	if err != nil {
		return nil, err
	}
	if session.UserID != userID {
		return nil, fmt.Errorf("无权访问该桌面会话")
	}
	return uc.toDesktopSessionInfo(session), nil
}

// FileTransferPolicy preserves the administrator's global desktop file policy.
func (uc *DesktopSessionUseCase) FileTransferPolicy() (upload, download bool) {
	return !uc.cfg.DisableUpload, !uc.cfg.DisableDownload
}

func (uc *DesktopSessionUseCase) Heartbeat(ctx context.Context, id, userID uint) error {
	mu := uc.sessionLock(id)
	mu.Lock()
	defer mu.Unlock()
	session, err := uc.sessionRepo.GetByID(ctx, id)
	if err != nil {
		return err
	}
	if session.UserID != userID {
		return fmt.Errorf("无权访问该桌面会话")
	}
	if session.Status != "active" && session.Status != "creating" {
		return nil
	}

	return uc.sessionRepo.Touch(ctx, id, time.Now())
}

func (uc *DesktopSessionUseCase) Close(ctx context.Context, id, userID uint, reason string) error {
	mu := uc.sessionLock(id)
	mu.Lock()
	defer mu.Unlock()
	session, err := uc.sessionRepo.GetByID(ctx, id)
	if err != nil {
		return err
	}
	if session.UserID != userID {
		return fmt.Errorf("无权关闭该桌面会话")
	}
	if session.Status != "active" && session.Status != "creating" {
		return nil
	}

	if err := uc.stopDesktop(ctx, session); err != nil {
		return err
	}
	now := time.Now()
	session.Status = "closed"
	session.CloseReason = reason
	session.EndedAt = &now
	return uc.sessionRepo.Update(ctx, session)
}

func (uc *DesktopSessionUseCase) ReconcileStaleOpenSessions(ctx context.Context, now time.Time) (int, error) {
	cutoff := now.Add(-desktopSessionStaleAfter)
	sessions, err := uc.sessionRepo.ListStaleOpen(ctx, cutoff, desktopSessionReconcileBatch)
	if err != nil {
		return 0, err
	}

	closed := 0
	for _, candidate := range sessions {
		didClose, err := uc.reconcileStaleSession(ctx, candidate.ID, cutoff, now)
		if err != nil {
			return closed, err
		}
		if didClose {
			closed++
		}
	}

	return closed, nil
}

func (uc *DesktopSessionUseCase) Delete(ctx context.Context, id uint) error {
	mu := uc.sessionLock(id)
	mu.Lock()
	defer mu.Unlock()
	session, err := uc.sessionRepo.GetByID(ctx, id)
	if err != nil {
		return err
	}

	if session.Status == "active" || session.Status == "creating" {
		return fmt.Errorf("请先关闭桌面会话再删除")
	}
	if err := uc.validateRecordingPath(session); err != nil {
		return err
	}

	recordingPath := filepath.Clean(strings.TrimSpace(session.RecordingPath))
	if recordingPath != "" && recordingPath != "." {
		if err := os.Remove(recordingPath); err != nil && !os.IsNotExist(err) {
			return fmt.Errorf("删除录屏文件失败: %w", err)
		}
	}

	if recordingPath != "" && recordingPath != "." {
		_ = os.Remove(recordingPath + ".meta.json")
	}
	if err := uc.sessionRepo.Delete(ctx, id); err != nil {
		return fmt.Errorf("删除桌面会话失败: %w", err)
	}

	return nil
}

func (uc *DesktopSessionUseCase) GetRecordingFile(ctx context.Context, id uint) (string, string, error) {
	session, err := uc.sessionRepo.GetByID(ctx, id)
	if err != nil {
		return "", "", err
	}

	recordingPath := filepath.Clean(strings.TrimSpace(session.RecordingPath))
	if recordingPath == "" || recordingPath == "." {
		return "", "", fmt.Errorf("该桌面会话没有录屏文件")
	}

	if err := uc.validateRecordingPath(session); err != nil {
		return "", "", err
	}
	_ = uc.prepareSessionRecording(session)

	fileInfo, err := os.Stat(recordingPath)
	if err != nil {
		return "", "", fmt.Errorf("录屏文件不存在: %w", err)
	}
	if fileInfo.IsDir() {
		return "", "", fmt.Errorf("录屏文件路径无效")
	}

	return recordingPath, filepath.Base(recordingPath), nil
}

func (uc *DesktopSessionUseCase) toDesktopSessionInfo(session *DesktopSession) *DesktopSessionInfo {
	info := &DesktopSessionInfo{
		ID:             session.ID,
		SessionUUID:    session.SessionUUID,
		HostID:         session.HostID,
		HostName:       session.HostName,
		HostIP:         session.HostIP,
		UserID:         session.UserID,
		Username:       session.Username,
		Provider:       session.Provider,
		Protocol:       session.Protocol,
		Status:         session.Status,
		ClientIP:       session.ClientIP,
		Resolution:     session.Resolution,
		ConnectionMode: session.ConnectionMode,
		RecordingPath:  session.RecordingPath,
		CreateTime:     session.CreatedAt.Format("2006-01-02 15:04:05"),
		UpdateTime:     session.UpdatedAt.Format("2006-01-02 15:04:05"),
		CloseReason:    session.CloseReason,
	}
	if session.StartedAt != nil {
		info.StartedAt = session.StartedAt.Format("2006-01-02 15:04:05")
	}
	if session.EndedAt != nil {
		info.EndedAt = session.EndedAt.Format("2006-01-02 15:04:05")
	}
	info.DurationSeconds = calculateDesktopSessionDurationSeconds(session)
	var ironRecordingMeta *RecordingMetadata
	if session.Provider == "ironrdp" {
		ironRecordingMeta = uc.prepareSessionRecording(session)
	}
	if uc.validateRecordingPath(session) == nil {
		info.RecordingAvailable, info.FileSize = getDesktopSessionRecordingMeta(session)
	}
	if session.Provider == "ironrdp" {
		info.RecordingFormat = "webm"
		info.RecordingSource = "browser"
		if ironRecordingMeta != nil {
			info.RecordingComplete = ironRecordingMeta.Complete
		}
	} else {
		info.RecordingFormat = "guac"
		info.RecordingSource = "gateway"
		info.RecordingComplete = info.RecordingAvailable && session.Status != "active" && session.Status != "creating"
	}
	return info
}

func calculateDesktopSessionDurationSeconds(session *DesktopSession) int64 {
	if session.StartedAt == nil {
		return 0
	}

	endTime := time.Now()
	if session.EndedAt != nil && !session.EndedAt.IsZero() {
		endTime = *session.EndedAt
	}

	duration := endTime.Sub(*session.StartedAt)
	if duration < 0 {
		return 0
	}

	return int64(duration.Seconds())
}

func getDesktopSessionRecordingMeta(session *DesktopSession) (bool, int64) {
	recordingPath := filepath.Clean(strings.TrimSpace(session.RecordingPath))
	if recordingPath == "" || recordingPath == "." {
		return false, 0
	}

	fileInfo, err := os.Stat(recordingPath)
	if err != nil || fileInfo.IsDir() {
		return false, 0
	}

	return fileInfo.Size() > 0, fileInfo.Size()
}

func (uc *DesktopSessionUseCase) reconcileStaleSession(ctx context.Context, id uint, cutoff, now time.Time) (bool, error) {
	mu := uc.sessionLock(id)
	mu.Lock()
	defer mu.Unlock()
	session, err := uc.sessionRepo.GetByID(ctx, id)
	if err != nil {
		return false, err
	}
	// Re-read under the same lock as heartbeat and close: the query result may
	// predate a successful heartbeat or an explicit close.
	if (session.Status != "active" && session.Status != "creating") || session.UpdatedAt.After(cutoff) {
		return false, nil
	}
	if err := uc.stopDesktop(ctx, session); err != nil {
		return false, err
	}
	endedAt := session.UpdatedAt.Add(desktopSessionStaleAfter)
	if session.UpdatedAt.IsZero() || endedAt.After(now) {
		endedAt = now
	}
	session.Status = "timeout"
	session.CloseReason = "heartbeat_timeout"
	session.EndedAt = &endedAt
	return true, uc.sessionRepo.Update(ctx, session)
}
