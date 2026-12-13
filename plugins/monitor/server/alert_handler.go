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
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/gin-gonic/gin"
	rbacbiz "github.com/ydcloud-dy/opshub/internal/biz/rbac"
	assetdata "github.com/ydcloud-dy/opshub/internal/data/asset"
	rbacdata "github.com/ydcloud-dy/opshub/internal/data/rbac"
	rbacservice "github.com/ydcloud-dy/opshub/internal/service/rbac"
	k8sservice "github.com/ydcloud-dy/opshub/plugins/kubernetes/service"
	"github.com/ydcloud-dy/opshub/plugins/monitor/model"
	"github.com/ydcloud-dy/opshub/plugins/monitor/service"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

// AlertHandler 告警配置处理器
type AlertHandler struct {
	db *gorm.DB
}

// NewAlertHandler 创建告警配置处理器
func NewAlertHandler(db *gorm.DB) *AlertHandler {
	return &AlertHandler{db: db}
}

func (h *AlertHandler) TestAlertChannel(c *gin.Context) {
	id, err := strconv.ParseUint(c.Param("id"), 10, 32)
	if err != nil || id == 0 {
		c.JSON(http.StatusBadRequest, gin.H{"code": http.StatusBadRequest, "message": "无效的告警通道 ID"})
		return
	}
	var input struct {
		Recipient string `json:"recipient" binding:"max=254"`
	}
	c.Request.Body = http.MaxBytesReader(c.Writer, c.Request.Body, 4096)
	if err := c.ShouldBindJSON(&input); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"code": http.StatusBadRequest, "message": "测试请求格式无效"})
		return
	}

	ctx, cancel := context.WithTimeout(c.Request.Context(), 15*time.Second)
	defer cancel()
	var channel model.AlertChannel
	if err := h.db.WithContext(ctx).First(&channel, id).Error; err != nil {
		status, message := http.StatusInternalServerError, "读取告警通道失败"
		if errors.Is(err, gorm.ErrRecordNotFound) {
			status, message = http.StatusNotFound, "告警通道不存在"
		}
		c.JSON(status, gin.H{"code": status, "message": message})
		return
	}

	config, err := assetdata.ReadCompatibleResourceSecret(ctx, h.db, assetdata.AlertChannelConfigScope, channel.ID, channel.Config)
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"code": http.StatusInternalServerError, "message": "告警通道配置解密失败"})
		return
	}
	channel.Config = config

	start := time.Now()
	deliveryError := service.SendAlertChannelTest(ctx, channel, input.Recipient)
	data := gin.H{"elapsedMs": time.Since(start).Milliseconds()}
	if deliveryError != nil {
		c.JSON(deliveryError.Status, gin.H{"code": deliveryError.Status, "message": deliveryError.Message, "data": data})
		return
	}
	data["message"] = "通知服务已接收测试消息"
	c.JSON(http.StatusOK, gin.H{"code": 0, "message": data["message"], "data": data})
}

// ========== 告警通道配置管理 ==========

const alertConfigMask = "******"

func parseAlertConfig(raw string) (map[string]json.RawMessage, error) {
	fields := make(map[string]json.RawMessage)
	if strings.TrimSpace(raw) == "" {
		return fields, nil
	}
	if err := json.Unmarshal([]byte(raw), &fields); err != nil || fields == nil {
		return nil, errors.New("通道配置必须是 JSON 对象")
	}
	return fields, nil
}

var alertChannelConfigKeys = []string{
	"smtpHost", "smtpPort", "smtpSecurity", "smtpUser", "smtpPassword", "fromEmail", "fromName",
	"webhookUrl", "wechatWebhook", "dingtalkWebhook", "dingtalkSecret", "feishuWebhook",
}

// Alert delivery decodes the config to a Go struct, which matches JSON keys
// case-insensitively. Apply the same matching before testing saved bindings.
func canonicalizeAlertChannelConfig(fields map[string]json.RawMessage) error {
	for key, value := range fields {
		for _, canonical := range alertChannelConfigKeys {
			if key == canonical || !strings.EqualFold(key, canonical) {
				continue
			}
			if _, exists := fields[canonical]; exists {
				return errors.New("通道配置包含重复的字段")
			}
			delete(fields, key)
			fields[canonical] = value
			break
		}
	}
	return nil
}

// Return only fixed-format settings and mask all populated free-form values.
func redactAlertConfig(raw string) string {
	fields, err := parseAlertConfig(raw)
	if err != nil || canonicalizeAlertChannelConfig(fields) != nil {
		return "{}"
	}
	for key, rawValue := range fields {
		if alertConfigValueMissing(rawValue) {
			delete(fields, key)
			continue
		}
		if key == "smtpPort" {
			var port int
			if json.Unmarshal(rawValue, &port) == nil && port > 0 && port <= 65535 {
				continue
			}
		}
		if key == "smtpSecurity" {
			switch string(rawValue) {
			case `"auto"`, `"none"`, `"ssl"`, `"starttls"`:
				continue
			}
		}
		switch key {
		case "smtpHost", "smtpUser", "smtpPassword", "fromEmail", "fromName", "webhookUrl", "wechatWebhook", "dingtalkWebhook", "dingtalkSecret", "feishuWebhook":
			fields[key] = json.RawMessage(`"` + alertConfigMask + `"`)
		default:
			delete(fields, key)
		}
	}
	encoded, _ := json.Marshal(fields)
	return string(encoded)
}

func alertConfigValueMissing(value json.RawMessage) bool {
	switch string(value) {
	case "", "null", `""`:
		return true
	}
	return false
}

func alertConfigValueOmitted(value json.RawMessage) bool {
	return alertConfigValueMissing(value) || string(value) == `"`+alertConfigMask+`"`
}

func mergeAlertConfig(previous, input string, channelType string) (string, error) {
	if strings.TrimSpace(input) == "" {
		return previous, nil
	}
	proposed, err := parseAlertConfig(input)
	if err != nil {
		return "", err
	}
	current, err := parseAlertConfig(previous)
	if err != nil {
		// A complete replacement can repair a malformed legacy config.
		current = make(map[string]json.RawMessage)
	}
	if channelType != "" {
		if err := canonicalizeAlertChannelConfig(proposed); err != nil {
			return "", err
		}
		if err := canonicalizeAlertChannelConfig(current); err != nil {
			return "", err
		}
	}
	secret, bindings := "", []string(nil)
	switch channelType {
	case "email":
		secret, bindings = "smtpPassword", []string{"smtpHost", "smtpPort", "smtpSecurity", "smtpUser"}
	case "dingtalk":
		secret, bindings = "dingtalkSecret", []string{"dingtalkWebhook"}
	}
	if secret != "" && !alertConfigValueOmitted(current[secret]) && alertConfigValueOmitted(proposed[secret]) {
		for _, key := range bindings {
			old, next := current[key], proposed[key]
			if alertConfigValueOmitted(next) || string(old) == string(next) {
				continue
			}
			if key == "smtpSecurity" && alertConfigValueMissing(old) && string(next) == `"auto"` {
				continue
			}
			return "", errors.New("变更通道地址或登录设置时，请重新填写通道密钥")
		}
	}
	for key, value := range proposed {
		if !alertConfigValueOmitted(value) {
			current[key] = value
		}
	}
	encoded, _ := json.Marshal(current)
	return string(encoded), nil
}

func safeAlertChannel(channel model.AlertChannel) model.AlertChannel {
	channel.Config = redactAlertConfig(channel.Config)
	return channel
}

func safeAlertReceiverChannel(relation model.AlertReceiverChannel) model.AlertReceiverChannel {
	relation.Config = ""
	return relation
}

// ListAlertChannels 获取告警通道列表
// @Summary 获取告警通道列表
// @Tags AlertChannel
// @Accept json
// @Produce json
// @Success 200 {array} model.AlertChannel
// @Router /monitor/alerts/channels [get]
func (h *AlertHandler) ListAlertChannels(c *gin.Context) {
	var channels []model.AlertChannel
	if err := h.db.Select("id", "name", "channel_type", "enabled", "created_at", "updated_at").Find(&channels).Error; err != nil {
		c.JSON(500, gin.H{
			"code":    500,
			"message": "获取告警通道列表失败",
		})
		return
	}

	c.JSON(200, gin.H{
		"code":    0,
		"message": "success",
		"data":    channels,
	})
}

// GetAlertChannel 获取告警通道详情
// @Summary 获取告警通道详情
// @Tags AlertChannel
// @Accept json
// @Produce json
// @Param id path int true "通道ID"
// @Success 200 {object} model.AlertChannel
// @Router /monitor/alerts/channels/{id} [get]
func (h *AlertHandler) GetAlertChannel(c *gin.Context) {
	var id uint
	if _, err := fmt.Sscanf(c.Param("id"), "%d", &id); err != nil {
		c.JSON(400, gin.H{
			"code":    400,
			"message": "无效的ID",
		})
		return
	}

	var channel model.AlertChannel
	if err := h.db.First(&channel, id).Error; err != nil {
		c.JSON(404, gin.H{
			"code":    404,
			"message": "告警通道不存在",
		})
		return
	}

	config, err := assetdata.ReadCompatibleResourceSecret(c.Request.Context(), h.db, assetdata.AlertChannelConfigScope, channel.ID, channel.Config)
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"code": http.StatusInternalServerError, "message": "告警通道配置解密失败"})
		return
	}
	channel.Config = config

	c.JSON(200, gin.H{
		"code":    0,
		"message": "success",
		"data":    safeAlertChannel(channel),
	})
}

// CreateAlertChannel 创建告警通道
// @Summary 创建告警通道
// @Tags AlertChannel
// @Accept json
// @Produce json
// @Param channel body model.AlertChannel true "告警通道信息"
// @Success 200 {object} model.AlertChannel
// @Router /monitor/alerts/channels [post]
func (h *AlertHandler) CreateAlertChannel(c *gin.Context) {
	var req model.AlertChannel
	if err := c.ShouldBindJSON(&req); err != nil {
		c.JSON(400, gin.H{
			"code":    400,
			"message": "请求参数错误",
		})
		return
	}

	config, err := mergeAlertConfig("", req.Config, req.ChannelType)
	if err != nil {
		c.JSON(400, gin.H{"code": 400, "message": err.Error()})
		return
	}
	ctx := c.Request.Context()
	req.Config = ""
	err = h.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		if err := tx.Create(&req).Error; err != nil {
			return err
		}
		encrypted, err := assetdata.EncryptCompatibleResourceSecret(ctx, tx, assetdata.AlertChannelConfigScope, req.ID, config)
		if err != nil {
			return err
		}
		return tx.Model(&req).UpdateColumn("config", encrypted).Error
	})
	if err != nil {
		c.JSON(500, gin.H{
			"code":    500,
			"message": "创建告警通道失败",
		})
		return
	}

	req.Config = config

	c.JSON(200, gin.H{
		"code":    0,
		"message": "创建成功",
		"data":    safeAlertChannel(req),
	})
}

// UpdateAlertChannel 更新告警通道
// @Summary 更新告警通道
// @Tags AlertChannel
// @Accept json
// @Produce json
// @Param id path int true "通道ID"
// @Param channel body model.AlertChannel true "告警通道信息"
// @Success 200 {object} model.AlertChannel
// @Router /monitor/alerts/channels/{id} [put]
func (h *AlertHandler) UpdateAlertChannel(c *gin.Context) {
	var id uint
	if _, err := fmt.Sscanf(c.Param("id"), "%d", &id); err != nil {
		c.JSON(400, gin.H{
			"code":    400,
			"message": "无效的ID",
		})
		return
	}

	var req model.AlertChannel
	if err := c.ShouldBindJSON(&req); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"code": http.StatusBadRequest, "message": "请求参数错误"})
		return
	}

	ctx := c.Request.Context()
	var channel model.AlertChannel
	var config string
	var validationErr error
	err := h.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		if err := tx.Clauses(clause.Locking{Strength: "UPDATE"}).First(&channel, id).Error; err != nil {
			return err
		}
		previous := ""
		if channel.ChannelType == req.ChannelType {
			decoded, err := assetdata.ReadCompatibleResourceSecret(ctx, tx, assetdata.AlertChannelConfigScope, channel.ID, channel.Config)
			if err != nil {
				return err
			}
			previous = decoded
		}
		config, validationErr = mergeAlertConfig(previous, req.Config, req.ChannelType)
		if validationErr != nil {
			return validationErr
		}
		encrypted, err := assetdata.EncryptCompatibleResourceSecret(ctx, tx, assetdata.AlertChannelConfigScope, channel.ID, config)
		if err != nil {
			return err
		}
		channel.Name = req.Name
		channel.ChannelType = req.ChannelType
		channel.Enabled = req.Enabled
		channel.Config = encrypted
		return tx.Model(&channel).Select("name", "channel_type", "enabled", "config").Updates(&channel).Error
	})
	if err != nil {
		status, message := http.StatusInternalServerError, "更新告警通道失败"
		switch {
		case errors.Is(err, gorm.ErrRecordNotFound):
			status, message = http.StatusNotFound, "告警通道不存在"
		case validationErr != nil:
			status, message = http.StatusBadRequest, validationErr.Error()
		}
		c.JSON(status, gin.H{"code": status, "message": message})
		return
	}
	channel.Config = config

	c.JSON(200, gin.H{
		"code":    0,
		"message": "更新成功",
		"data":    safeAlertChannel(channel),
	})
}

// DeleteAlertChannel 删除告警通道
// @Summary 删除告警通道
// @Tags AlertChannel
// @Accept json
// @Produce json
// @Param id path int true "通道ID"
// @Success 200 {string} string "success"
// @Router /monitor/alerts/channels/{id} [delete]
func (h *AlertHandler) DeleteAlertChannel(c *gin.Context) {
	var id uint
	if _, err := fmt.Sscanf(c.Param("id"), "%d", &id); err != nil {
		c.JSON(400, gin.H{
			"code":    400,
			"message": "无效的ID",
		})
		return
	}

	if err := h.db.Delete(&model.AlertChannel{}, id).Error; err != nil {
		c.JSON(500, gin.H{
			"code":    500,
			"message": "删除告警通道失败",
		})
		return
	}

	c.JSON(200, gin.H{
		"code":    0,
		"message": "删除成功",
	})
}

// ========== 告警接收人管理 ==========

// ListAlertReceivers 获取告警接收人列表
// @Summary 获取告警接收人列表
// @Tags AlertReceiver
// @Accept json
// @Produce json
// @Success 200 {array} model.AlertReceiver
// @Router /monitor/alerts/receivers [get]
func (h *AlertHandler) ListAlertReceivers(c *gin.Context) {
	var receivers []model.AlertReceiver
	if err := h.db.Find(&receivers).Error; err != nil {
		c.JSON(500, gin.H{
			"code":    500,
			"message": "获取告警接收人列表失败",
			"error":   err.Error(),
		})
		return
	}

	c.JSON(200, gin.H{
		"code":    0,
		"message": "success",
		"data":    receivers,
	})
}

// GetAlertReceiver 获取告警接收人详情
// @Summary 获取告警接收人详情
// @Tags AlertReceiver
// @Accept json
// @Produce json
// @Param id path int true "接收人ID"
// @Success 200 {object} model.AlertReceiver
// @Router /monitor/alerts/receivers/{id} [get]
func (h *AlertHandler) GetAlertReceiver(c *gin.Context) {
	var id uint
	if _, err := fmt.Sscanf(c.Param("id"), "%d", &id); err != nil {
		c.JSON(400, gin.H{
			"code":    400,
			"message": "无效的ID",
		})
		return
	}

	var receiver model.AlertReceiver
	if err := h.db.First(&receiver, id).Error; err != nil {
		c.JSON(404, gin.H{
			"code":    404,
			"message": "告警接收人不存在",
		})
		return
	}

	c.JSON(200, gin.H{
		"code":    0,
		"message": "success",
		"data":    receiver,
	})
}

// CreateAlertReceiver 创建告警接收人
// @Summary 创建告警接收人
// @Tags AlertReceiver
// @Accept json
// @Produce json
// @Param receiver body model.AlertReceiver true "告警接收人信息"
// @Success 200 {object} model.AlertReceiver
// @Router /monitor/alerts/receivers [post]
func (h *AlertHandler) CreateAlertReceiver(c *gin.Context) {
	var req model.AlertReceiver
	if err := c.ShouldBindJSON(&req); err != nil {
		c.JSON(400, gin.H{
			"code":    400,
			"message": "请求参数错误",
			"error":   err.Error(),
		})
		return
	}

	if err := h.db.Create(&req).Error; err != nil {
		c.JSON(500, gin.H{
			"code":    500,
			"message": "创建告警接收人失败",
			"error":   err.Error(),
		})
		return
	}

	c.JSON(200, gin.H{
		"code":    0,
		"message": "创建成功",
		"data":    req,
	})
}

// UpdateAlertReceiver 更新告警接收人
// @Summary 更新告警接收人
// @Tags AlertReceiver
// @Accept json
// @Produce json
// @Param id path int true "接收人ID"
// @Param receiver body model.AlertReceiver true "告警接收人信息"
// @Success 200 {object} model.AlertReceiver
// @Router /monitor/alerts/receivers/{id} [put]
func (h *AlertHandler) UpdateAlertReceiver(c *gin.Context) {
	var id uint
	if _, err := fmt.Sscanf(c.Param("id"), "%d", &id); err != nil {
		c.JSON(400, gin.H{
			"code":    400,
			"message": "无效的ID",
		})
		return
	}

	// 获取现有记录
	var receiver model.AlertReceiver
	if err := h.db.First(&receiver, id).Error; err != nil {
		c.JSON(404, gin.H{
			"code":    404,
			"message": "告警接收人不存在",
		})
		return
	}

	var req model.AlertReceiver
	if err := c.ShouldBindJSON(&req); err != nil {
		c.JSON(400, gin.H{
			"code":    400,
			"message": "请求参数错误",
			"error":   err.Error(),
		})
		return
	}

	// 更新字段
	receiver.Name = req.Name
	receiver.Email = req.Email
	receiver.Phone = req.Phone
	receiver.WeChatID = req.WeChatID
	receiver.DingTalkID = req.DingTalkID
	receiver.FeishuID = req.FeishuID
	receiver.UserID = req.UserID
	receiver.EnableEmail = req.EnableEmail
	receiver.EnableWebhook = req.EnableWebhook
	receiver.EnableWeChat = req.EnableWeChat
	receiver.EnableDingTalk = req.EnableDingTalk
	receiver.EnableFeishu = req.EnableFeishu
	receiver.EnableSystemMsg = req.EnableSystemMsg

	// 保存更新
	if err := h.db.Save(&receiver).Error; err != nil {
		c.JSON(500, gin.H{
			"code":    500,
			"message": "更新告警接收人失败",
			"error":   err.Error(),
		})
		return
	}

	c.JSON(200, gin.H{
		"code":    0,
		"message": "更新成功",
		"data":    receiver,
	})
}

// DeleteAlertReceiver 删除告警接收人
// @Summary 删除告警接收人
// @Tags AlertReceiver
// @Accept json
// @Produce json
// @Param id path int true "接收人ID"
// @Success 200 {string} string "success"
// @Router /monitor/alerts/receivers/{id} [delete]
func (h *AlertHandler) DeleteAlertReceiver(c *gin.Context) {
	var id uint
	if _, err := fmt.Sscanf(c.Param("id"), "%d", &id); err != nil {
		c.JSON(400, gin.H{
			"code":    400,
			"message": "无效的ID",
		})
		return
	}

	if err := h.db.Delete(&model.AlertReceiver{}, id).Error; err != nil {
		c.JSON(500, gin.H{
			"code":    500,
			"message": "删除告警接收人失败",
			"error":   err.Error(),
		})
		return
	}

	c.JSON(200, gin.H{
		"code":    0,
		"message": "删除成功",
	})
}

// ========== 告警接收人与通道关联管理 ==========

// ListReceiverChannels 获取接收人的通道关联列表
// @Summary 获取接收人的通道关联列表
// @Tags AlertReceiverChannel
// @Accept json
// @Produce json
// @Param receiverId path int true "接收人ID"
// @Success 200 {array} model.AlertReceiverChannel
// @Router /monitor/alerts/receiver-channels/:receiverId [get]
func (h *AlertHandler) ListReceiverChannels(c *gin.Context) {
	var receiverID uint
	if _, err := fmt.Sscanf(c.Param("receiverId"), "%d", &receiverID); err != nil {
		c.JSON(400, gin.H{
			"code":    400,
			"message": "无效的接收人ID",
		})
		return
	}

	var channels []model.AlertReceiverChannel
	if err := h.db.Where("receiver_id = ?", receiverID).Find(&channels).Error; err != nil {
		c.JSON(500, gin.H{
			"code":    500,
			"message": "获取通道关联失败",
		})
		return
	}

	for i := range channels {
		decoded, decErr := assetdata.ReadCompatibleResourceSecret(c.Request.Context(), h.db, assetdata.AlertReceiverChannelConfigScope, channels[i].ID, channels[i].Config)
		if decErr != nil {
			c.JSON(500, gin.H{"code": 500, "message": "通道关联配置解密失败"})
			return
		}
		channels[i].Config = decoded
		channels[i] = safeAlertReceiverChannel(channels[i])
	}
	c.JSON(200, gin.H{
		"code":    0,
		"message": "success",
		"data":    channels,
	})
}

// AddReceiverChannel 添加接收人通道关联
// @Summary 添加接收人通道关联
// @Tags AlertReceiverChannel
// @Accept json
// @Produce json
// @Param receiverId path int true "接收人ID"
// @Param req body model.AlertReceiverChannel true "关联信息"
// @Success 200 {object} model.AlertReceiverChannel
// @Router /monitor/alerts/receiver-channels/:receiverId [post]
func (h *AlertHandler) AddReceiverChannel(c *gin.Context) {
	var receiverID uint
	if _, err := fmt.Sscanf(c.Param("receiverId"), "%d", &receiverID); err != nil {
		c.JSON(400, gin.H{
			"code":    400,
			"message": "无效的接收人ID",
		})
		return
	}

	var req struct {
		ChannelID uint   `json:"channelId" binding:"required"`
		Config    string `json:"config"`
	}
	if err := c.ShouldBindJSON(&req); err != nil {
		c.JSON(400, gin.H{
			"code":    400,
			"message": "请求参数错误",
		})
		return
	}

	// 检查接收人和通道是否存在
	var receiver model.AlertReceiver
	if err := h.db.First(&receiver, receiverID).Error; err != nil {
		c.JSON(404, gin.H{
			"code":    404,
			"message": "接收人不存在",
		})
		return
	}

	var channel model.AlertChannel
	if err := h.db.First(&channel, req.ChannelID).Error; err != nil {
		c.JSON(404, gin.H{
			"code":    404,
			"message": "通道不存在",
		})
		return
	}

	// 检查关联是否已存在
	var existing model.AlertReceiverChannel
	result := h.db.Where("receiver_id = ? AND channel_id = ?", receiverID, req.ChannelID).First(&existing)
	if result.RowsAffected > 0 {
		c.JSON(400, gin.H{
			"code":    400,
			"message": "该关联已存在",
		})
		return
	}

	config, err := mergeAlertConfig("", req.Config, "")
	if err != nil {
		c.JSON(400, gin.H{"code": 400, "message": err.Error()})
		return
	}
	// 创建新关联
	rc := model.AlertReceiverChannel{
		ReceiverID: receiverID,
		ChannelID:  req.ChannelID,
		Config:     "",
	}

	ctx := c.Request.Context()
	if err := h.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		if err := tx.Create(&rc).Error; err != nil {
			return err
		}
		encrypted, encErr := assetdata.EncryptCompatibleResourceSecret(ctx, tx, assetdata.AlertReceiverChannelConfigScope, rc.ID, config)
		if encErr != nil {
			return encErr
		}
		return tx.Model(&rc).UpdateColumn("config", encrypted).Error
	}); err != nil {
		c.JSON(500, gin.H{
			"code":    500,
			"message": "添加通道关联失败",
		})
		return
	}
	rc.Config = config

	c.JSON(200, gin.H{
		"code":    0,
		"message": "添加成功",
		"data":    safeAlertReceiverChannel(rc),
	})
}

// RemoveReceiverChannel 删除接收人通道关联
// @Summary 删除接收人通道关联
// @Tags AlertReceiverChannel
// @Accept json
// @Produce json
// @Param receiverId path int true "接收人ID"
// @Param channelId path int true "通道ID"
// @Success 200 {string} string "success"
// @Router /monitor/alerts/receiver-channels/:receiverId/:channelId [delete]
func (h *AlertHandler) RemoveReceiverChannel(c *gin.Context) {
	var receiverID, channelID uint
	if _, err := fmt.Sscanf(c.Param("receiverId"), "%d", &receiverID); err != nil {
		c.JSON(400, gin.H{
			"code":    400,
			"message": "无效的接收人ID",
		})
		return
	}
	if _, err := fmt.Sscanf(c.Param("channelId"), "%d", &channelID); err != nil {
		c.JSON(400, gin.H{
			"code":    400,
			"message": "无效的通道ID",
		})
		return
	}

	if err := h.db.Where("receiver_id = ? AND channel_id = ?", receiverID, channelID).Delete(&model.AlertReceiverChannel{}).Error; err != nil {
		c.JSON(500, gin.H{
			"code":    500,
			"message": "删除通道关联失败",
		})
		return
	}

	c.JSON(200, gin.H{
		"code":    0,
		"message": "删除成功",
	})
}

// UpdateReceiverChannelConfig 更新接收人通道关联配置
// @Summary 更新接收人通道关联配置
// @Tags AlertReceiverChannel
// @Accept json
// @Produce json
// @Param receiverId path int true "接收人ID"
// @Param channelId path int true "通道ID"
// @Param req body map[string]string true "配置"
// @Success 200 {object} model.AlertReceiverChannel
// @Router /monitor/alerts/receiver-channels/:receiverId/:channelId [put]
func (h *AlertHandler) UpdateReceiverChannelConfig(c *gin.Context) {
	var receiverID, channelID uint
	if _, err := fmt.Sscanf(c.Param("receiverId"), "%d", &receiverID); err != nil {
		c.JSON(400, gin.H{
			"code":    400,
			"message": "无效的接收人ID",
		})
		return
	}
	if _, err := fmt.Sscanf(c.Param("channelId"), "%d", &channelID); err != nil {
		c.JSON(400, gin.H{
			"code":    400,
			"message": "无效的通道ID",
		})
		return
	}

	var req struct {
		Config string `json:"config"`
	}
	if err := c.ShouldBindJSON(&req); err != nil {
		c.JSON(400, gin.H{
			"code":    400,
			"message": "请求参数错误",
		})
		return
	}

	ctx := c.Request.Context()
	var rc model.AlertReceiverChannel
	var config string
	var validationErr error
	err := h.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		if err := tx.Clauses(clause.Locking{Strength: "UPDATE"}).Where("receiver_id = ? AND channel_id = ?", receiverID, channelID).First(&rc).Error; err != nil {
			return err
		}
		previous, decErr := assetdata.ReadCompatibleResourceSecret(ctx, tx, assetdata.AlertReceiverChannelConfigScope, rc.ID, rc.Config)
		if decErr != nil {
			return decErr
		}
		config, validationErr = mergeAlertConfig(previous, req.Config, "")
		if validationErr != nil {
			return validationErr
		}
		encrypted, encErr := assetdata.EncryptCompatibleResourceSecret(ctx, tx, assetdata.AlertReceiverChannelConfigScope, rc.ID, config)
		if encErr != nil {
			return encErr
		}
		return tx.Model(&rc).UpdateColumn("config", encrypted).Error
	})
	if err != nil {
		status, message := http.StatusInternalServerError, "更新配置失败"
		switch {
		case errors.Is(err, gorm.ErrRecordNotFound):
			status, message = http.StatusNotFound, "通道关联不存在"
		case validationErr != nil:
			status, message = http.StatusBadRequest, validationErr.Error()
		}
		c.JSON(status, gin.H{"code": status, "message": message})
		return
	}
	rc.Config = config

	c.JSON(200, gin.H{
		"code":    0,
		"message": "更新成功",
		"data":    safeAlertReceiverChannel(rc),
	})
}

// ========== 告警日志管理 ==========

func (h *AlertHandler) scopeAlertLogsQuery(c *gin.Context, query *gorm.DB) (*gorm.DB, error) {
	userID := rbacservice.GetUserID(c)
	if userID == 0 {
		return query.Where("1 = 0"), nil
	}
	ctx := c.Request.Context()
	admin, err := k8sservice.CurrentPlatformAdministrator(ctx, h.db, userID)
	if err != nil {
		return nil, err
	}
	if admin {
		return query, nil
	}

	hostIDs, err := rbacdata.NewAssetPermissionRepo(h.db).GetUserAccessibleHostIDsWithPermission(ctx, userID, rbacbiz.PermissionView)
	if err != nil {
		return nil, err
	}
	if len(hostIDs) == 0 {
		query = query.Where("resource_type <> ?", "host")
	} else {
		query = query.Where("(resource_type <> ? OR resource_id IN ?)", "host", hostIDs)
	}

	type k8sScopeRow struct {
		ClusterID     uint   `gorm:"column:cluster_id"`
		RoleNamespace string `gorm:"column:role_namespace"`
	}
	var bindings []k8sScopeRow
	if err := h.db.WithContext(ctx).Table("k8s_user_role_bindings AS b").
		Select("DISTINCT b.cluster_id, b.role_namespace").
		Joins("JOIN k8s_clusters AS c ON c.id = b.cluster_id AND c.is_deleted = 0").
		Joins("JOIN k8s_user_kube_configs AS k ON k.user_id = b.user_id AND k.cluster_id = b.cluster_id AND k.is_active = 1 AND k.revoked_at IS NULL AND k.service_account <> ''").
		Where("b.user_id = ?", userID).
		Scan(&bindings).Error; err != nil {
		return nil, err
	}

	if len(bindings) == 0 {
		query = query.Where("resource_type NOT LIKE ?", "kubernetes_%")
	} else {
		clauses := make([]string, 0, len(bindings)+1)
		args := make([]any, 0, len(bindings)*2+1)
		clauses = append(clauses, "resource_type NOT LIKE ?")
		args = append(args, "kubernetes_%")
		for _, b := range bindings {
			if strings.TrimSpace(b.RoleNamespace) == "" {
				prefix := fmt.Sprintf("cluster/%d/%%", b.ClusterID)
				clauses = append(clauses, "(resource_target LIKE ? OR domain LIKE ?)")
				args = append(args, prefix, prefix)
			} else {
				nsPrefix := fmt.Sprintf("cluster/%d/namespace/%s/%%", b.ClusterID, strings.TrimSpace(b.RoleNamespace))
				clauses = append(clauses, "resource_target LIKE ?")
				args = append(args, nsPrefix)
			}
		}
		query = query.Where("("+strings.Join(clauses, " OR ")+")", args...)
	}
	return query, nil
}

// ListAlertLogs 获取告警日志列表
// @Summary 获取告警日志列表
// @Tags AlertLog
// @Accept json
// @Produce json
// @Param page query int false "页码"
// @Param pageSize query int false "每页数量"
// @Param domainMonitorId query int false "域名监控ID"
// @Param resourceType query string false "资源类型"
// @Param resourceId query int false "资源ID"
// @Param keyword query string false "资源关键字"
// @Param status query string false "发送状态"
// @Param alertType query string false "告警类型"
// @Success 200 {array} model.AlertLog
// @Router /monitor/alerts/logs [get]
func (h *AlertHandler) ListAlertLogs(c *gin.Context) {
	// 获取分页参数
	page, _ := strconv.Atoi(c.DefaultQuery("page", "1"))
	pageSize, _ := strconv.Atoi(c.DefaultQuery("pageSize", "10"))
	if page < 1 {
		page = 1
	}
	if pageSize < 1 || pageSize > 100 {
		pageSize = 10
	}

	// 构建查询
	query, err := h.scopeAlertLogsQuery(c, h.db.Model(&model.AlertLog{}))
	if err != nil {
		c.JSON(500, gin.H{"code": 500, "message": "校验告警日志访问范围失败"})
		return
	}

	// 过滤条件
	if domainMonitorID := c.Query("domainMonitorId"); domainMonitorID != "" {
		query = query.Where("domain_monitor_id = ?", domainMonitorID)
	}
	if resourceType := strings.TrimSpace(c.Query("resourceType")); resourceType != "" {
		query = query.Where("resource_type = ?", resourceType)
	} else if strings.TrimSpace(c.Query("resourceCategory")) == "kubernetes" {
		query = query.Where("resource_type LIKE ?", "kubernetes_%")
	}
	if resourceID := c.Query("resourceId"); resourceID != "" {
		query = query.Where("resource_id = ?", resourceID)
	}
	if keyword := c.Query("keyword"); keyword != "" {
		like := "%" + keyword + "%"
		query = query.Where("resource_name LIKE ? OR resource_target LIKE ? OR domain LIKE ? OR message LIKE ?", like, like, like, like)
	}
	if alertType := c.Query("alertType"); alertType != "" {
		query = query.Where("alert_type = ?", alertType)
	}
	if status := c.Query("status"); status != "" {
		query = query.Where("status = ?", status)
	}
	if clusterID := strings.TrimSpace(c.Query("clusterId")); clusterID != "" {
		clusterTarget := "cluster/" + clusterID + "/%"
		query = query.Where("resource_target LIKE ? OR domain LIKE ?", clusterTarget, clusterTarget)
	}
	if namespace := strings.TrimSpace(c.Query("namespace")); namespace != "" {
		query = query.Where("resource_target LIKE ?", "%/namespace/"+namespace+"/%")
	}
	if kind := strings.TrimSpace(c.Query("kind")); kind != "" {
		query = query.Where("resource_target LIKE ?", "%/workload/"+kind+"/%")
	}
	if resourceName := strings.TrimSpace(c.Query("kubernetesResourceName")); resourceName != "" {
		query = query.Where("resource_name = ? OR resource_target LIKE ?", resourceName, "%/"+resourceName+"%")
	}

	// 获取总数
	var total int64
	query.Count(&total)

	// 分页查询
	var logs []model.AlertLog
	offset := (page - 1) * pageSize
	if err := query.Order("sent_at DESC").Offset(offset).Limit(pageSize).Find(&logs).Error; err != nil {
		c.JSON(500, gin.H{
			"code":    500,
			"message": "获取告警日志失败",
			"error":   err.Error(),
		})
		return
	}

	c.JSON(200, gin.H{
		"code":    0,
		"message": "success",
		"data": gin.H{
			"list":     logs,
			"total":    total,
			"page":     page,
			"pageSize": pageSize,
		},
	})
}

// GetAlertStats 获取告警统计信息
// @Summary 获取告警统计信息
// @Tags AlertLog
// @Accept json
// @Produce json
// @Success 200 {object} map[string]interface{}
// @Router /monitor/alerts/stats [get]
func (h *AlertHandler) GetAlertStats(c *gin.Context) {
	var stats struct {
		TotalAlerts int64 `json:"totalAlerts"`
		SuccessSent int64 `json:"successSent"`
		FailedSent  int64 `json:"failedSent"`
		TodayAlerts int64 `json:"todayAlerts"`
	}

	baseQuery, err := h.scopeAlertLogsQuery(c, h.db.Model(&model.AlertLog{}))
	if err != nil {
		c.JSON(500, gin.H{"code": 500, "message": "校验告警统计访问范围失败"})
		return
	}

	// 总告警数
	baseQuery.Session(&gorm.Session{}).Count(&stats.TotalAlerts)

	// 发送成功数
	baseQuery.Session(&gorm.Session{}).Where("status = ?", "success").Count(&stats.SuccessSent)

	// 发送失败数
	baseQuery.Session(&gorm.Session{}).Where("status = ?", "failed").Count(&stats.FailedSent)

	// 今日告警数
	baseQuery.Session(&gorm.Session{}).Where("DATE(sent_at) = CURDATE()").Count(&stats.TodayAlerts)

	c.JSON(200, gin.H{
		"code":    0,
		"message": "success",
		"data":    stats,
	})
}
