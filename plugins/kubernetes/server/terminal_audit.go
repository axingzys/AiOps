package server

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"strconv"
	"time"

	"github.com/gin-gonic/gin"
	rbacdata "github.com/ydcloud-dy/opshub/internal/data/rbac"
	"github.com/ydcloud-dy/opshub/plugins/kubernetes/data/models"
	"github.com/ydcloud-dy/opshub/plugins/kubernetes/model"
	"gorm.io/gorm"
)

const TerminalAuditPermission = "kubernetes:terminal:audit"

const terminalRecordingDir = "./data/terminal-recordings"

func (h *ResourceHandler) terminalClusterName(ctx context.Context, clusterID uint) string {
	var cluster models.Cluster
	if err := h.db.WithContext(ctx).Select("name", "alias").First(&cluster, clusterID).Error; err == nil {
		if cluster.Alias != "" {
			return cluster.Alias
		}
		if cluster.Name != "" {
			return cluster.Name
		}
	}
	return fmt.Sprintf("Cluster-%d", clusterID)
}

func (h *ResourceHandler) terminalAuditQuery(c *gin.Context) (*gorm.DB, uint, bool) {
	actor, ok := GetCurrentUserID(c)
	if !ok {
		return nil, 0, false
	}
	ctx := c.Request.Context()
	canAudit, err := rbacdata.NewMenuPermissionChecker(h.db)(ctx, actor, TerminalAuditPermission)
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"code": 500, "message": "终端审计权限检查失败"})
		return nil, 0, false
	}
	query := h.db.WithContext(ctx).Model(&model.TerminalSession{})
	if !canAudit {
		query = query.Where("user_id = ?", actor)
	}
	return query, actor, true
}

type TerminalSessionInfo struct {
	ID            uint   `json:"id"`
	ClusterID     uint   `json:"clusterId"`
	ClusterName   string `json:"clusterName"`
	TargetType    string `json:"targetType"`
	NodeName      string `json:"nodeName"`
	Namespace     string `json:"namespace"`
	PodName       string `json:"podName"`
	ContainerName string `json:"containerName"`
	UserID        uint   `json:"userId"`
	Username      string `json:"username"`
	Duration      int    `json:"duration"`
	FileSize      int64  `json:"fileSize"`
	Status        string `json:"status"`
	CreatedAt     string `json:"createdAt"`
}

func (h *ResourceHandler) ListTerminalSessions(c *gin.Context) {
	query, _, ok := h.terminalAuditQuery(c)
	if !ok {
		return
	}
	var sessions []model.TerminalSession
	if err := query.Order("created_at DESC, id DESC").Find(&sessions).Error; err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"code": 500, "message": "获取会话列表失败"})
		return
	}

	result := make([]TerminalSessionInfo, 0, len(sessions))
	for _, session := range sessions {
		targetType := session.TargetType
		if targetType == "" {
			targetType = model.TerminalTargetPod
		}
		clusterName := session.ClusterName
		if clusterName == "" {
			clusterName = fmt.Sprintf("Cluster-%d", session.ClusterID)
		}
		result = append(result, TerminalSessionInfo{
			ID: session.ID, ClusterID: session.ClusterID, ClusterName: clusterName,
			TargetType: targetType, NodeName: session.NodeName, Namespace: session.Namespace,
			PodName: session.PodName, ContainerName: session.ContainerName,
			UserID: session.UserID, Username: session.Username, Duration: session.Duration,
			FileSize: session.FileSize, Status: session.Status,
			CreatedAt: session.CreatedAt.Format("2006-01-02 15:04:05"),
		})
	}
	c.JSON(http.StatusOK, gin.H{"code": 0, "message": "success", "data": result})
}

// openTerminalRecording restricts persisted recording paths to the recordings
// mount, including when a path contains symlinks.
func openTerminalRecording(dir, path string) (*os.File, os.FileInfo, error) {
	rootPath, err := filepath.Abs(dir)
	if err != nil {
		return nil, nil, err
	}
	absolute, err := filepath.Abs(path)
	if err != nil {
		return nil, nil, err
	}
	relative, err := filepath.Rel(rootPath, absolute)
	if err != nil || !filepath.IsLocal(relative) || filepath.Ext(relative) != ".cast" {
		return nil, nil, os.ErrNotExist
	}

	root, err := os.OpenRoot(rootPath)
	if err != nil {
		return nil, nil, err
	}
	defer root.Close()
	info, err := root.Stat(relative)
	if err != nil || !info.Mode().IsRegular() {
		return nil, nil, os.ErrNotExist
	}
	file, err := root.Open(relative)
	if err != nil {
		return nil, nil, err
	}
	info, err = file.Stat()
	if err != nil || !info.Mode().IsRegular() {
		_ = file.Close()
		return nil, nil, os.ErrNotExist
	}
	return file, info, nil
}

func (h *ResourceHandler) PlayTerminalSession(c *gin.Context) {
	id, err := strconv.ParseUint(c.Param("id"), 10, 64)
	if err != nil || id == 0 {
		c.JSON(http.StatusBadRequest, gin.H{"code": 400, "message": "会话 ID 无效"})
		return
	}
	query, actor, ok := h.terminalAuditQuery(c)
	if !ok {
		return
	}
	var session model.TerminalSession
	if err := query.First(&session, id).Error; err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			c.JSON(http.StatusNotFound, gin.H{"code": 404, "message": "会话不存在或无权回放"})
			return
		}
		c.JSON(http.StatusInternalServerError, gin.H{"code": 500, "message": "读取会话失败"})
		return
	}
	if session.Status == model.SessionStatusRecording {
		c.JSON(http.StatusConflict, gin.H{"code": 409, "message": "终端会话尚未完成"})
		return
	}

	file, info, err := openTerminalRecording(terminalRecordingDir, session.RecordingPath)
	if err != nil {
		c.JSON(http.StatusNotFound, gin.H{"code": 404, "message": "录制文件不可用"})
		return
	}
	defer file.Close()
	filename := fmt.Sprintf("terminal-%d.cast", session.ID)
	c.Header("Content-Type", "application/json")
	c.Header("Content-Disposition", "attachment; filename="+filename)
	c.Header("Cache-Control", "no-store")
	fmt.Printf("Kubernetes terminal replay access: session=%d user=%d owner=%d\n", session.ID, actor, session.UserID)
	http.ServeContent(c.Writer, c.Request, filename, info.ModTime(), file)
}

func (h *ResourceHandler) startNodeShellRecording(ctx context.Context, session *model.TerminalSession, cols, rows int) (*AsciinemaRecorder, error) {
	recorder, err := NewAsciinemaRecorder(terminalRecordingDir, cols, rows)
	if err != nil {
		return nil, err
	}
	session.ClusterName = h.terminalClusterName(ctx, session.ClusterID)
	session.RecordingPath = recorder.GetRecordingPath()
	session.Status = model.SessionStatusRecording
	if err := h.db.WithContext(ctx).Create(session).Error; err != nil {
		_ = recorder.Close()
		_ = os.Remove(recorder.GetRecordingPath())
		return nil, err
	}
	return recorder, nil
}

func (h *ResourceHandler) finishNodeShellRecording(session *model.TerminalSession, recorder *AsciinemaRecorder) error {
	var closeErr error
	if err := recorder.Close(); err != nil {
		session.Status = model.SessionStatusFailed
		closeErr = err
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	updateErr := h.db.WithContext(ctx).Model(&model.TerminalSession{}).Where("id = ?", session.ID).Updates(map[string]any{
		"duration": recorder.GetDuration(), "file_size": recorder.GetFileSize(), "status": session.Status,
		"namespace": session.Namespace, "pod_name": session.PodName,
	}).Error
	return errors.Join(closeErr, updateErr)
}
