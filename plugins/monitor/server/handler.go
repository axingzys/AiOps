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

package server

import (
	"crypto/sha256"
	"crypto/tls"
	"crypto/x509"
	"encoding/hex"
	"encoding/pem"
	"errors"
	"fmt"
	"io"
	"mime/multipart"
	"net"
	"net/http"
	"strings"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/ydcloud-dy/opshub/plugins/monitor/model"
	"github.com/ydcloud-dy/opshub/plugins/monitor/repository"
	"github.com/ydcloud-dy/opshub/plugins/monitor/service"
	"gorm.io/gorm"
)

// Handler 域名监控处理器
type Handler struct {
	db   *gorm.DB
	repo *repository.DomainMonitorRepository
}

// NewHandler 创建处理器
func NewHandler(db *gorm.DB) *Handler {
	return &Handler{
		db:   db,
		repo: repository.NewDomainMonitorRepository(db),
	}
}

// ListDomains 获取域名监控列表
// @Summary 获取域名监控列表
// @Tags DomainMonitor
// @Accept json
// @Produce json
// @Success 200 {array} model.DomainMonitor
// @Router /monitor/domains [get]
func (h *Handler) ListDomains(c *gin.Context) {
	h.legacyAvailabilityList(c)
}

// GetDomain 获取域名监控详情
// @Summary 获取域名监控详情
// @Tags DomainMonitor
// @Accept json
// @Produce json
// @Param id path int true "域名ID"
// @Success 200 {object} model.DomainMonitor
// @Router /monitor/domains/{id} [get]
func (h *Handler) GetDomain(c *gin.Context) {
	h.legacyAvailabilityGet(c)
}

// CreateDomain 创建域名监控
// @Summary 创建域名监控
// @Tags DomainMonitor
// @Accept json
// @Produce json
// @Param monitor body model.DomainMonitor true "域名监控信息"
// @Success 200 {object} model.DomainMonitor
// @Router /monitor/domains [post]
func (h *Handler) CreateDomain(c *gin.Context) {
	h.legacyAvailabilityCreate(c)
}

// UpdateDomain 更新域名监控
// @Summary 更新域名监控
// @Tags DomainMonitor
// @Accept json
// @Produce json
// @Param id path int true "域名ID"
// @Param monitor body model.DomainMonitor true "域名监控信息"
// @Success 200 {object} model.DomainMonitor
// @Router /monitor/domains/{id} [put]
func (h *Handler) UpdateDomain(c *gin.Context) {
	h.legacyAvailabilityUpdate(c)
}

// DeleteDomain 删除域名监控
// @Summary 删除域名监控
// @Tags DomainMonitor
// @Accept json
// @Produce json
// @Param id path int true "域名ID"
// @Success 200 {string} string "success"
// @Router /monitor/domains/{id} [delete]
func (h *Handler) DeleteDomain(c *gin.Context) {
	h.legacyAvailabilityDelete(c)
}

// CheckDomain 立即检查域名
// @Summary 立即检查域名
// @Tags DomainMonitor
// @Accept json
// @Produce json
// @Param id path int true "域名ID"
// @Success 200 {object} model.DomainMonitor
// @Router /monitor/domains/{id}/check [post]
func (h *Handler) CheckDomain(c *gin.Context) {
	h.legacyAvailabilityCheck(c)
}

// GetStats 获取统计数据
// @Summary 获取域名监控统计数据
// @Tags DomainMonitor
// @Accept json
// @Produce json
// @Success 200 {object} map[string]int64
// @Router /monitor/domains/stats [get]
func (h *Handler) GetStats(c *gin.Context) {
	h.legacyAvailabilityStats(c)
}

// CheckResult 检查结果
type CheckResult struct {
	Status       string     `json:"status"`       // normal, abnormal
	ResponseTime int        `json:"responseTime"` // 响应时间(ms)
	SSLValid     bool       `json:"sslValid"`     // SSL是否有效
	SSLExpiry    *time.Time `json:"sslExpiry"`    // SSL过期时间
	StatusCode   int        `json:"statusCode"`   // HTTP状态码
	ErrorMessage string     `json:"errorMessage"` // 错误信息
}

// performCheck 执行域名检查
func (h *Handler) performCheck(monitor *model.DomainMonitor) (*CheckResult, error) {
	result := &CheckResult{
		Status:       "abnormal",
		ResponseTime: 0,
		SSLValid:     false,
		SSLExpiry:    nil,
		StatusCode:   0,
		ErrorMessage: "",
	}

	// 构造目标URL
	url := fmt.Sprintf("https://%s", monitor.Domain)

	// 记录开始时间
	start := time.Now()

	// 创建HTTP客户端，跳过SSL验证(用于测试连接)
	client := &http.Client{
		Timeout: 10 * time.Second,
		Transport: &http.Transport{
			TLSClientConfig: &tls.Config{
				InsecureSkipVerify: true, // 跳过证书验证，只测试连接
			},
		},
	}

	// 发送请求
	resp, err := client.Get(url)
	if err != nil {
		// 检查是否是网络错误
		if netErr, ok := err.(net.Error); ok && netErr.Timeout() {
			result.ResponseTime = int(10 * time.Second / time.Millisecond)
			result.ErrorMessage = "请求超时"
		} else {
			result.ErrorMessage = err.Error()
		}
		return result, nil
	}
	defer resp.Body.Close()

	// 计算响应时间
	result.ResponseTime = int(time.Since(start).Milliseconds())
	result.StatusCode = resp.StatusCode

	// 检查响应状态码
	if resp.StatusCode >= 200 && resp.StatusCode < 400 {
		result.Status = "normal"
	} else {
		result.Status = "abnormal"
		result.ErrorMessage = fmt.Sprintf("HTTP状态码异常: %d", resp.StatusCode)
	}

	// 如果启用SSL检查，验证SSL证书
	if monitor.EnableSSL {
		// 解析域名和端口
		tlsHost := monitor.Domain
		// 如果域名不包含端口，默认使用443
		if !strings.Contains(tlsHost, ":") {
			tlsHost = fmt.Sprintf("%s:443", tlsHost)
		}

		// 重新发送请求获取证书信息
		conn, err := tls.Dial("tcp", tlsHost, &tls.Config{
			InsecureSkipVerify: false,
		})
		if err != nil {
			result.SSLValid = false
		} else {
			state := conn.ConnectionState()
			if len(state.PeerCertificates) > 0 {
				cert := state.PeerCertificates[0]
				result.SSLValid = true
				result.SSLExpiry = &cert.NotAfter

				// 检查证书是否即将过期(30天内)
				if time.Until(cert.NotAfter) < 30*24*time.Hour {
					result.SSLValid = false
				}
			}
			conn.Close()
		}
	}

	return result, nil
}

// checkAndSendAlert 检查并发送告警
func (h *Handler) checkAndSendAlert(monitor *model.DomainMonitor, result *CheckResult) {
	// 如果未启用告警，直接返回
	if !monitor.EnableAlert {
		return
	}

	// 检查告警频率控制
	if h.shouldSuppressAlert(monitor.ID, result.Status) {
		return
	}

	// 检查各种告警条件
	alerts := h.checkAlertConditions(monitor, result)

	// 如果有告警，发送通知
	if len(alerts) > 0 {
		for _, alert := range alerts {
			h.sendAlert(monitor, alert)
		}
	}
}

// checkAlertConditions 检查告警条件
func (h *Handler) checkAlertConditions(monitor *model.DomainMonitor, result *CheckResult) []service.AlertMessage {
	var alerts []service.AlertMessage
	now := time.Now()

	// 1. 域名无法访问告警
	if result.Status == "abnormal" && result.ResponseTime == 0 {
		alerts = append(alerts, service.AlertMessage{
			AlertType: "domain_down",
			Domain:    monitor.Domain,
			Status:    result.Status,
			Message:   "域名无法访问或响应超时",
			Timestamp: now.Format("2006-01-02 15:04:05"),
		})
	}

	// 2. 响应时间过高告警
	if monitor.ResponseThreshold != nil && result.ResponseTime > *monitor.ResponseThreshold {
		alerts = append(alerts, service.AlertMessage{
			AlertType:    "high_response_time",
			Domain:       monitor.Domain,
			Status:       result.Status,
			Message:      fmt.Sprintf("响应时间 %dms 超过阈值 %dms", result.ResponseTime, *monitor.ResponseThreshold),
			ResponseTime: result.ResponseTime,
			Timestamp:    now.Format("2006-01-02 15:04:05"),
		})
	}

	// 3. SSL证书即将过期告警
	if monitor.EnableSSL && result.SSLExpiry != nil {
		daysUntilExpiry := int(time.Until(*result.SSLExpiry).Hours() / 24)
		if monitor.SSLExpiryDays != nil && daysUntilExpiry <= *monitor.SSLExpiryDays && daysUntilExpiry > 0 {
			alerts = append(alerts, service.AlertMessage{
				AlertType: "ssl_expiring",
				Domain:    monitor.Domain,
				Status:    result.Status,
				Message:   fmt.Sprintf("SSL证书将在 %d 天后过期", daysUntilExpiry),
				SSLExpiry: result.SSLExpiry.Format("2006-01-02 15:04:05"),
				Timestamp: now.Format("2006-01-02 15:04:05"),
			})
		}
	}

	// 4. SSL证书已过期告警
	if monitor.EnableSSL && result.SSLExpiry != nil && result.SSLExpiry.Before(now) {
		alerts = append(alerts, service.AlertMessage{
			AlertType: "ssl_expired",
			Domain:    monitor.Domain,
			Status:    result.Status,
			Message:   "SSL证书已过期",
			SSLExpiry: result.SSLExpiry.Format("2006-01-02 15:04:05"),
			Timestamp: now.Format("2006-01-02 15:04:05"),
		})
	}

	// 5. SSL证书无效告警
	if monitor.EnableSSL && !result.SSLValid {
		alerts = append(alerts, service.AlertMessage{
			AlertType: "ssl_invalid",
			Domain:    monitor.Domain,
			Status:    result.Status,
			Message:   "SSL证书无效或无法验证",
			Timestamp: now.Format("2006-01-02 15:04:05"),
		})
	}

	return alerts
}

// sendAlert 发送告警
func (h *Handler) sendAlert(monitor *model.DomainMonitor, alert service.AlertMessage) {
	dispatcher := service.NewAlertDispatcher(h.db)
	channelSummary, err := dispatcher.Dispatch(alert)
	if err != nil {
		h.logAlert(monitor.ID, alert, "failed", channelSummary, err.Error())
		return
	}
	h.logAlert(monitor.ID, alert, "success", channelSummary, "")
}

// logAlert 记录告警日志
func (h *Handler) logAlert(domainMonitorID uint, alert service.AlertMessage, status, channel, errorMsg string) {
	alertLog := &model.AlertLog{
		ResourceType:    "domain",
		ResourceID:      domainMonitorID,
		ResourceName:    alert.Domain,
		ResourceTarget:  alert.Domain,
		Metric:          mapDomainAlertMetric(alert.AlertType),
		Severity:        "warning",
		DomainMonitorID: domainMonitorID,
		Domain:          alert.Domain,
		AlertType:       alert.AlertType,
		Status:          status,
		Message:         alert.Message,
		ChannelType:     channel,
		ErrorMsg:        errorMsg,
		SentAt:          time.Now(),
	}

	h.db.Create(alertLog)
}

func mapDomainAlertMetric(alertType string) string {
	switch alertType {
	case "high_response_time":
		return "response_time"
	case "ssl_expiring", "ssl_expired", "ssl_invalid":
		return "ssl"
	default:
		return "availability"
	}
}

// shouldSuppressAlert 检查是否应该抑制告警（告警频率控制）
func (h *Handler) shouldSuppressAlert(domainMonitorID uint, status string) bool {
	// 查询最近的告警日志
	var recentAlertCount int64
	h.db.Model(&model.AlertLog{}).
		Where("domain_monitor_id = ? AND alert_type = ? AND status = ? AND sent_at > ?",
			domainMonitorID, "domain_down", status, time.Now().Add(-10*time.Minute)).
		Count(&recentAlertCount)

	return recentAlertCount > 0
}

// CheckDomainByID 定时任务调用的域名检查方法
func (h *Handler) CheckDomainByID(id uint) {
	// 获取监控记录
	monitor, err := h.repo.GetByID(id)
	if err != nil {
		return
	}

	// 只检查非暂停状态的监控
	if monitor.Status == "paused" {
		return
	}

	// 执行域名检查
	result, err := h.performCheck(monitor)
	if err != nil {
		return
	}

	// 保存检查历史
	h.saveCheckHistory(monitor, result)

	// 更新监控记录
	monitor.Status = result.Status
	monitor.ResponseTime = result.ResponseTime
	monitor.SSLValid = result.SSLValid
	monitor.SSLExpiry = result.SSLExpiry
	now := time.Now()
	monitor.LastCheck = &now

	// 计算下次检查时间
	nextCheck := now.Add(time.Duration(monitor.CheckInterval) * time.Second)
	monitor.NextCheck = &nextCheck

	h.repo.Update(monitor)

	// 检查并发送告警
	h.checkAndSendAlert(monitor, result)
}

// 每个域名保留的最大历史记录数
const maxHistoryPerDomain = 100

// saveCheckHistory 保存检查历史记录
func (h *Handler) saveCheckHistory(monitor *model.DomainMonitor, result *CheckResult) {
	history := &model.DomainCheckHistory{
		DomainID:     monitor.ID,
		Domain:       monitor.Domain,
		Status:       result.Status,
		ResponseTime: result.ResponseTime,
		SSLValid:     result.SSLValid,
		SSLExpiry:    result.SSLExpiry,
		StatusCode:   result.StatusCode,
		ErrorMessage: result.ErrorMessage,
		CheckedAt:    time.Now(),
	}

	h.db.Create(history)

	// 清理旧的历史记录，只保留最近的 maxHistoryPerDomain 条
	h.cleanupOldHistory(monitor.ID)
}

// cleanupOldHistory 清理旧的检查历史记录
func (h *Handler) cleanupOldHistory(domainID uint) {
	// 统计该域名的历史记录数量
	var count int64
	h.db.Model(&model.DomainCheckHistory{}).Where("domain_id = ?", domainID).Count(&count)

	// 如果超过限制，删除最旧的记录
	if count > maxHistoryPerDomain {
		// 找到要保留的最小ID（保留最新的 maxHistoryPerDomain 条）
		var minKeepID uint
		h.db.Model(&model.DomainCheckHistory{}).
			Where("domain_id = ?", domainID).
			Order("checked_at DESC").
			Offset(maxHistoryPerDomain).
			Limit(1).
			Pluck("id", &minKeepID)

		// 删除比这个ID更旧的记录
		if minKeepID > 0 {
			h.db.Where("domain_id = ? AND id <= ?", domainID, minKeepID).
				Delete(&model.DomainCheckHistory{})
		}
	}
}

// GetCheckHistory 获取域名检查历史
// @Summary 获取域名检查历史
// @Description 获取指定域名的检查历史记录
// @Tags DomainMonitor
// @Accept json
// @Produce json
// @Param id path int true "域名ID"
// @Param page query int false "页码" default(1)
// @Param pageSize query int false "每页数量" default(20)
// @Success 200 {object} map[string]interface{} "成功"
// @Router /plugins/monitor/domains/{id}/history [get]
func (h *Handler) GetCheckHistory(c *gin.Context) {
	h.legacyAvailabilityHistory(c)
}

// UploadCertificate 上传证书文件
// @Summary 上传证书文件
// @Tags Certificate
// @Accept multipart/form-data
// @Produce json
// @Param name formData string true "证书名称"
// @Param domain formData string true "域名"
// @Param certFile formData file true "证书文件(.pem/.crt)"
// @Param keyFile formData file false "私钥文件(.key)"
// @Success 200 {object} map[string]interface{}
// @Router /monitor/certificates/upload [post]
func (h *Handler) UploadCertificate(c *gin.Context) {
	name := c.PostForm("name")
	domain := c.PostForm("domain")

	if name == "" || domain == "" {
		c.JSON(400, gin.H{
			"code":    400,
			"message": "证书名称和域名不能为空",
		})
		return
	}

	// 读取证书文件
	certFile, err := c.FormFile("certFile")
	if err != nil {
		c.JSON(400, gin.H{
			"code":    400,
			"message": "请上传证书文件",
			"error":   err.Error(),
		})
		return
	}

	certContent, err := readUploadedFile(certFile)
	if err != nil {
		c.JSON(500, gin.H{
			"code":    500,
			"message": "读取证书文件失败",
			"error":   err.Error(),
		})
		return
	}

	// 验证证书格式
	if !isValidPEM(certContent, "CERTIFICATE") {
		c.JSON(400, gin.H{
			"code":    400,
			"message": "无效的证书文件格式，请确保是PEM格式",
		})
		return
	}

	var keyContent string

	// 如果上传了私钥文件
	keyFile, _ := c.FormFile("keyFile")
	if keyFile != nil {
		keyContent, err = readUploadedFile(keyFile)
		if err != nil {
			c.JSON(500, gin.H{
				"code":    500,
				"message": "读取私钥文件失败",
				"error":   err.Error(),
			})
			return
		}

		// 验证私钥格式
		if !isValidPEM(keyContent, "PRIVATE KEY") && !isValidPEM(keyContent, "RSA PRIVATE KEY") {
			c.JSON(400, gin.H{
				"code":    400,
				"message": "无效的私钥文件格式，请确保是PEM格式",
			})
			return
		}
	}

	// 解析证书获取信息
	certInfo, err := parseCertificateInfo(certContent)
	if err != nil {
		c.JSON(400, gin.H{
			"code":    400,
			"message": "解析证书失败，请检查证书格式",
			"error":   err.Error(),
		})
		return
	}

	// 返回证书信息供前端确认
	c.JSON(200, gin.H{
		"code":    0,
		"message": "success",
		"data": gin.H{
			"name":          name,
			"domain":        domain,
			"certificate":   certContent,
			"privateKey":    keyContent,
			"subject":       certInfo["Subject"],
			"issuer":        certInfo["Issuer"],
			"notBefore":     certInfo["NotBefore"],
			"notAfter":      certInfo["NotAfter"],
			"daysRemaining": certInfo["DaysRemaining"],
			"fingerprint":   certInfo["Fingerprint"],
		},
	})
}

// ValidateCertificate 验证并解析证书（用于手动粘贴）
// @Summary 验证证书内容
// @Tags Certificate
// @Accept json
// @Produce json
// @Success 200 {object} map[string]interface{}
// @Router /monitor/certificates/validate [post]
func (h *Handler) ValidateCertificate(c *gin.Context) {
	var req struct {
		Name        string `json:"name"`
		Domain      string `json:"domain"`
		Certificate string `json:"certificate"`
		PrivateKey  string `json:"privateKey"`
	}

	if err := c.BindJSON(&req); err != nil {
		c.JSON(400, gin.H{"code": 400, "message": "请求格式错误"})
		return
	}

	if req.Name == "" || req.Domain == "" || req.Certificate == "" {
		c.JSON(400, gin.H{"code": 400, "message": "证书名称、域名和证书内容不能为空"})
		return
	}

	// 验证证书格式
	if !isValidPEM(req.Certificate, "CERTIFICATE") {
		c.JSON(400, gin.H{"code": 400, "message": "无效的证书格式"})
		return
	}

	// 验证私钥格式（如果提供）
	if req.PrivateKey != "" && !isValidPEM(req.PrivateKey, "PRIVATE KEY") && !isValidPEM(req.PrivateKey, "RSA PRIVATE KEY") {
		c.JSON(400, gin.H{"code": 400, "message": "无效的私钥格式"})
		return
	}

	// 解析证书信息
	certInfo, err := parseCertificateInfo(req.Certificate)
	if err != nil {
		c.JSON(400, gin.H{"code": 400, "message": "解析证书失败", "error": err.Error()})
		return
	}

	c.JSON(200, gin.H{
		"code":    0,
		"message": "success",
		"data": gin.H{
			"name":          req.Name,
			"domain":        req.Domain,
			"certificate":   req.Certificate,
			"privateKey":    req.PrivateKey,
			"subject":       certInfo["Subject"],
			"issuer":        certInfo["Issuer"],
			"notBefore":     certInfo["NotBefore"],
			"notAfter":      certInfo["NotAfter"],
			"daysRemaining": certInfo["DaysRemaining"],
			"fingerprint":   certInfo["Fingerprint"],
		},
	})
}

// 辅助函数：读取上传的文件
func readUploadedFile(fileHeader *multipart.FileHeader) (string, error) {
	const maxCertUploadBytes = 10 * 1024 * 1024
	if fileHeader.Size > maxCertUploadBytes {
		return "", errors.New("文件大小超过 10MB")
	}

	file, err := fileHeader.Open()
	if err != nil {
		return "", err
	}
	defer file.Close()

	content, err := io.ReadAll(io.LimitReader(file, maxCertUploadBytes+1))
	if err != nil {
		return "", err
	}
	if len(content) > maxCertUploadBytes {
		return "", errors.New("文件大小超过 10MB")
	}

	return string(content), nil
}

// 辅助函数：验证 PEM 格式
func isValidPEM(content string, certType string) bool {
	if content == "" {
		return false
	}

	lines := strings.Split(strings.TrimSpace(content), "\n")
	if len(lines) < 2 {
		return false
	}

	// 检查 PEM 头部
	if !strings.Contains(lines[0], "-----BEGIN") {
		return false
	}

	// 检查 PEM 尾部
	if !strings.Contains(lines[len(lines)-1], "-----END") {
		return false
	}

	// 检查证书类型
	if !strings.Contains(lines[0], certType) {
		return false
	}

	return true
}

// 辅助函数：解析证书信息
func parseCertificateInfo(certPEM string) (map[string]interface{}, error) {
	block, _ := pem.Decode([]byte(certPEM))
	if block == nil {
		return nil, errors.New("无法解析PEM块")
	}

	cert, err := x509.ParseCertificate(block.Bytes)
	if err != nil {
		return nil, err
	}

	daysRemaining := int(cert.NotAfter.Sub(time.Now()).Hours() / 24)
	sum := sha256.Sum256(block.Bytes)
	fingerprint := hex.EncodeToString(sum[:])

	return map[string]interface{}{
		"Subject":       cert.Subject.String(),
		"Issuer":        cert.Issuer.String(),
		"NotBefore":     cert.NotBefore.Format("2006-01-02 15:04:05"),
		"NotAfter":      cert.NotAfter.Format("2006-01-02 15:04:05"),
		"DaysRemaining": daysRemaining,
		"Fingerprint":   fingerprint,
	}, nil
}
