package server

import (
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"strings"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/ydcloud-dy/opshub/plugins/kubernetes/capability"
	"github.com/ydcloud-dy/opshub/plugins/kubernetes/model"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

type loggingConnectionRequest struct {
	loggingBindRequest
	ExpectedGeneration *uint64 `json:"expectedGeneration,omitempty"`
}

func decodeLoggingConnection(c *gin.Context) (loggingConnectionRequest, error) {
	var req loggingConnectionRequest
	decoder := json.NewDecoder(http.MaxBytesReader(c.Writer, c.Request.Body, 16<<10))
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(&req); err != nil {
		return req, err
	}
	if err := decoder.Decode(&struct{}{}); err != io.EOF {
		return req, errors.New("trailing JSON")
	}
	// Cluster credentials are supplied exclusively by the configured observer.
	// External URLs and arbitrary headers are not supported by this connector.
	if req.Endpoint.Type != loggingEndpointClusterService || req.Endpoint.URL != "" || req.Endpoint.LogicalURL != "" || req.Endpoint.Scheme != "http" || req.Endpoint.PortName != "" || req.Tenant != (loggingTenantConfig{}) {
		return req, errors.New("请选择集群 Service 和 HTTP 协议；当前接入使用专用集群只读身份，不支持自定义认证头")
	}
	if err := validateLoggingDataScope(req.DataScope, nil, false); err != nil {
		return req, err
	}
	if err := validateLoggingEndpoint(req.Endpoint); err != nil {
		return req, err
	}
	return req, nil
}

func (h *AddonHandler) TestLoggingConnection(c *gin.Context) { h.configureLoggingConnection(c, false) }
func (h *AddonHandler) SaveLoggingConnection(c *gin.Context) { h.configureLoggingConnection(c, true) }

func (h *AddonHandler) configureLoggingConnection(c *gin.Context, save bool) {
	if !RequireAdmin(c, h.db) {
		return
	}
	clusterID, ok := parseClusterIDParam(c, "clusterId")
	if !ok {
		return
	}
	userID, ok := GetCurrentUserID(c)
	if !ok {
		return
	}
	req, err := decodeLoggingConnection(c)
	if err != nil {
		writeLoggingError(c, 400, errorCodeLoggingInvalid, err.Error())
		return
	}
	if save && req.ExpectedGeneration == nil {
		writeLoggingError(c, 428, "LOGGING_CONNECTION_PRECONDITION_REQUIRED", "请先刷新日志连接状态")
		return
	}
	cfg, ok := h.loggingConfigFromRequestData(c, req.loggingBindRequest, userID)
	if !ok {
		return
	}
	if err := h.checkLoggingConnectionPrerequisites(c.Request.Context(), clusterID, cfg.Endpoint); err != nil {
		writeLoggingClientError(c, err)
		return
	}
	probed, labels, err := h.probeLoggingConfig(c.Request.Context(), clusterID, userID, cfg)
	if err != nil {
		writeLoggingClientError(c, err)
		return
	}
	if !probed.Health.Ready {
		writeLoggingError(c, 422, errorCodeLoggingLokiUnavailable, "连接测试失败："+probed.Health.Message)
		return
	}
	if !save {
		c.JSON(200, gin.H{"code": 0, "data": h.loggingConnectionStatus(c.Request.Context(), clusterID, probed, loggingDiagnosticsFromConfig(probed, labels, nil))})
		return
	}
	err = h.db.WithContext(c.Request.Context()).Transaction(func(tx *gorm.DB) error {
		var cluster struct{ ID uint64 }
		if err := tx.Table("k8s_clusters").Clauses(clause.Locking{Strength: "UPDATE"}).Select("id").Where("id = ?", clusterID).Take(&cluster).Error; err != nil {
			return err
		}
		var owned bool
		if err := tx.Raw(legacyLoggingOwnershipClaimQuery, uint64(clusterID), legacyLoggingPackageKey, model.EngineOwnerNew).Row().Scan(&owned); err != nil {
			return err
		}
		if owned {
			return errors.New("logging installation is owned by lifecycle engine")
		}
		current, _, err := loadLoggingAddonConfigFromDB(c.Request.Context(), tx, clusterID)
		if err != nil {
			return err
		}
		if current.Mode == loggingModeManaged || current.Managed != nil {
			return errors.New("managed logging is read-only")
		}
		var binding model.IntegrationBinding
		err = tx.Where("cluster_id = ? AND integration_key = ?", clusterID, "loki").Take(&binding).Error
		exists := err == nil
		if err != nil && !errors.Is(err, gorm.ErrRecordNotFound) {
			return err
		}
		if binding.Generation != *req.ExpectedGeneration {
			return errLoggingConnectionConflict
		}
		if exists && (binding.AuthSecretRef != nil || (binding.ConfigJSON != "{}" && !strings.Contains(binding.ConfigJSON, "\"loggingWorkbench\""))) {
			return errors.New("existing integration uses a different connection provider")
		}
		now := time.Now().UTC()
		probed.Bound = true
		probed.Mode = loggingModeExternal
		probed.BoundAt = now.Format(time.RFC3339)
		probed.UpdatedAt = probed.BoundAt
		probed.BoundBy = userID
		probed.UpdatedBy = userID
		probed.LastTestedAt = probed.BoundAt
		probed.ConnectionGeneration = binding.Generation + 1
		if !exists {
			uid, err := capability.NewUID()
			if err != nil {
				return err
			}
			binding.UID = uid
			binding.ClusterID = uint64(clusterID)
			binding.IntegrationKey = "loki"
			binding.CreatedBy = uint64(userID)
		}
		endpoint := probed.Endpoint.LogicalURL
		binding.EndpointURL = &endpoint
		binding.TLSConfigJSON = `{"mode":"SystemCA"}`
		configJSON, _ := json.Marshal(map[string]any{"loggingWorkbench": probed})
		binding.ConfigJSON = string(configJSON)
		capsJSON, _ := json.Marshal(probed.Capabilities)
		binding.CapabilitiesJSON = string(capsJSON)
		binding.BindingStatus = "Bound"
		binding.HealthStatus = "Healthy"
		binding.Generation = probed.ConnectionGeneration
		binding.ObservedGeneration = binding.Generation
		binding.LastTestedAt = &now
		binding.UpdatedBy = uint64(userID)
		if err := tx.Save(&binding).Error; err != nil {
			return err
		}
		return persistLoggingAddonConfigToDB(c.Request.Context(), tx, clusterID, userID, probed)
	})
	if errors.Is(err, errLoggingConnectionConflict) {
		writeLoggingError(c, 409, "LOGGING_CONNECTION_CHANGED", "连接已被其他操作修改，请刷新后重试")
		return
	}
	if err != nil {
		writeLoggingError(c, 409, "LOGGING_CONNECTION_SAVE_FAILED", "保存失败或现有配置受保护，请刷新连接状态后重试")
		return
	}
	c.JSON(200, gin.H{"code": 0, "data": h.loggingConnectionStatus(c.Request.Context(), clusterID, probed, loggingDiagnosticsFromConfig(probed, labels, nil))})
}

var errLoggingConnectionConflict = errors.New("logging connection generation changed")
