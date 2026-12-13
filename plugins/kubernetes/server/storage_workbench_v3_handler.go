package server

import (
	"encoding/json"
	"errors"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/ydcloud-dy/opshub/plugins/kubernetes/model"
	"github.com/ydcloud-dy/opshub/plugins/kubernetes/service"
	"gorm.io/gorm"
)

type StorageWorkbenchV3Handler struct {
	base       *StorageOverviewHandler
	resources  *ResourceHandler
	operations *service.ResourceOperationService
	lists      *service.StorageV3Service
}

func NewStorageWorkbenchV3Handler(clusters *service.ClusterService, db *gorm.DB, ops *service.ResourceOperationService) *StorageWorkbenchV3Handler {
	return &StorageWorkbenchV3Handler{base: NewStorageOverviewHandler(clusters, db), resources: NewResourceHandler(clusters, db), operations: ops, lists: service.NewStorageV3Service()}
}

func (h *StorageWorkbenchV3Handler) GetVolumes(c *gin.Context) {
	query, ok := parseStorageWorkbenchV2VolumeQuery(c)
	if !ok {
		return
	}
	volumeType := c.DefaultQuery("volumeType", "pvc")
	if volumeType != "pvc" && volumeType != "pv" && volumeType != "unpaired-pv" {
		c.JSON(400, gin.H{"code": 400, "message": "volumeType 仅支持 pvc、pv、unpaired-pv"})
		return
	}
	cluster, actor, k, ok := h.base.clientsetForRequest(c)
	if !ok {
		return
	}
	query.ClusterID = cluster
	loader := (&StorageWorkbenchV2Handler{base: h.base}).usageLoader(cluster, actor, k)
	data, err := h.lists.ListVolumes(c.Request.Context(), k, actor, service.StorageV3VolumeQuery{StorageWorkbenchV2VolumeQuery: query, VolumeType: volumeType, SnapshotID: c.Query("snapshotId")}, loader)
	if errors.Is(err, service.ErrStorageSnapshotExpired) {
		c.JSON(409, gin.H{"code": 409, "reasonCode": "SNAPSHOT_EXPIRED", "message": err.Error()})
		return
	}
	if err != nil {
		storageV3Error(c, err)
		return
	}
	c.JSON(200, gin.H{"code": 0, "data": data})
}
func (h *StorageWorkbenchV3Handler) GetClasses(c *gin.Context) {
	query, ok := parseStorageWorkbenchV2PolicyQuery(c)
	if !ok {
		return
	}
	cluster, actor, k, ok := h.base.clientsetForRequest(c)
	if !ok {
		return
	}
	query.ClusterID = cluster
	loader := (&StorageWorkbenchV2Handler{base: h.base}).usageLoader(cluster, actor, k)
	data, err := h.lists.ListClasses(c.Request.Context(), k, query, loader)
	if err != nil {
		storageV3Error(c, err)
		return
	}
	c.JSON(200, gin.H{"code": 0, "data": data})
}
func storageV3Ref(c *gin.Context, cluster uint) (model.ResourceRef, bool) {
	kind := c.Param("kind")
	gvr, ns, ok := service.StorageKindResource(kind)
	ref := model.ResourceRef{ClusterID: cluster, APIGroup: gvr.Group, Version: gvr.Version, Resource: gvr.Resource, Kind: kind, Name: c.Param("name"), Namespace: strings.TrimSpace(c.Query("namespace")), UID: strings.TrimSpace(c.Query("uid"))}
	if !ok || (!ns && ref.Namespace != "") || service.ValidateStorageResourceRef(ref) != nil {
		c.JSON(400, gin.H{"code": 400, "reasonCode": "INVALID_QUERY", "message": "需要有效的存储种类、名称、命名空间与 UID"})
		return ref, false
	}
	return ref, true
}
func storageV3Error(c *gin.Context, err error) {
	if errors.Is(err, service.ErrStorageAPINotProvided) {
		c.JSON(404, gin.H{"code": 404, "reasonCode": "API_NOT_PROVIDED", "message": err.Error()})
		return
	}
	if storageDomainError(c, err) {
		return
	}
	if errors.Is(err, service.ErrStorageResourceReplaced) {
		c.JSON(409, gin.H{"code": 409, "reasonCode": "RESOURCE_REPLACED", "message": "原对象已不存在或已重建，请重新选择资源"})
		return
	}
	HandleK8sError(c, err, "存储资源")
}
func (h *StorageWorkbenchV3Handler) GetDetail(c *gin.Context) {
	cluster, actor, k, ok := h.base.clientsetForRequest(c)
	if !ok {
		return
	}
	ref, ok := storageV3Ref(c, cluster)
	if !ok {
		return
	}
	loader := (&StorageWorkbenchV2Handler{base: h.base}).usageLoader(cluster, actor, k)
	detail, err := service.ReadStorageResourceDetail(c.Request.Context(), k, ref, loader)
	if err != nil {
		storageV3Error(c, err)
		return
	}
	c.JSON(200, gin.H{"code": 0, "data": detail})
}
func (h *StorageWorkbenchV3Handler) GetEvents(c *gin.Context) {
	cluster, _, k, ok := h.base.clientsetForRequest(c)
	if !ok {
		return
	}
	ref, ok := storageV3Ref(c, cluster)
	if !ok {
		return
	}
	var from, to time.Time
	if c.Query("from") != "" || c.Query("to") != "" {
		var e1, e2 error
		from, e1 = time.Parse(time.RFC3339, c.Query("from"))
		to, e2 = time.Parse(time.RFC3339, c.Query("to"))
		if e1 != nil || e2 != nil || !to.After(from) || to.Sub(from) > 24*time.Hour {
			c.JSON(400, gin.H{"code": 400, "message": "事件窗口须为有效的 24 小时以内范围"})
			return
		}
	}
	events, err := service.ReadStorageResourceEventPage(c.Request.Context(), k, ref, from, to)
	if err != nil {
		storageV3Error(c, err)
		return
	}
	c.JSON(200, gin.H{"code": 0, "data": events})
}
func (h *StorageWorkbenchV3Handler) GetUsageHistory(c *gin.Context) {
	if c.Param("kind") != "PersistentVolumeClaim" {
		c.JSON(400, gin.H{"code": 400, "message": "文件系统趋势仅支持 PVC"})
		return
	}
	if c.Query("uid") == "" {
		c.JSON(400, gin.H{"code": 400, "message": "趋势查询必须携带 UID"})
		return
	}
	if r := c.Query("range"); r != "" && r != "1h" && r != "24h" && r != "7d" {
		c.JSON(400, gin.H{"code": 400, "message": "趋势范围仅支持 1h、24h、7d"})
		return
	}
	c.Params = append(c.Params, gin.Param{Key: "namespace", Value: c.Query("namespace")}, gin.Param{Key: "pvcName", Value: c.Param("name")})
	h.base.GetVolumeUsageHistory(c)
}
func (h *StorageWorkbenchV3Handler) GetChanges(c *gin.Context) {
	cluster, actor, k, ok := h.base.clientsetForRequest(c)
	if !ok {
		return
	}
	ref, ok := storageV3Ref(c, cluster)
	if !ok {
		return
	}
	if err := service.VerifyStorageResourceUID(c.Request.Context(), k, ref); err != nil {
		storageV3Error(c, err)
		return
	}
	items := []model.ResourceOperation{}
	history := []storageV3YAMLHistory{}
	if h.operations != nil {
		ops, err := h.operations.List(c.Request.Context(), actor, 100)
		if err != nil {
			storageV3Error(c, err)
			return
		}
		for _, op := range ops {
			target := op.Target
			if target.UID == "" {
				var result struct {
					CreatedRef model.ResourceRef `json:"createdRef"`
				}
				_ = json.Unmarshal(op.Result, &result)
				target = result.CreatedRef
			}
			if target.Key() == ref.Key() {
				items = append(items, op)
			}
		}
	}
	if h.base.db != nil {
		if err := h.base.db.WithContext(c.Request.Context()).Model(&model.ResourceYAMLHistory{}).
			Select("id, operation, success, yaml_hash_before, yaml_hash_after, created_at").
			Where("cluster_id = ? AND api_group = ? AND resource = ? AND namespace = ? AND resource_name = ? AND uid = ? AND operator_id = ?", cluster, ref.APIGroup, ref.Resource, ref.Namespace, ref.Name, ref.UID, actor).
			Order("created_at DESC, id DESC").Limit(50).Find(&history).Error; err != nil {
			storageV3Error(c, err)
			return
		}
	}
	if err := service.VerifyStorageResourceUID(c.Request.Context(), k, ref); err != nil {
		storageV3Error(c, err)
		return
	}
	c.JSON(http.StatusOK, gin.H{"code": 0, "data": gin.H{"items": items, "yamlHistory": history, "scope": "current_actor", "limit": 100, "historySource": "resource_operations_and_yaml_hashes", "observedAt": time.Now().UTC().Format(time.RFC3339)}})
}

type storageV3YAMLHistory struct {
	ID             uint64    `json:"id"`
	Operation      string    `json:"operation"`
	Success        bool      `json:"success"`
	YAMLHashBefore string    `json:"yamlHashBefore"`
	YAMLHashAfter  string    `json:"yamlHashAfter"`
	CreatedAt      time.Time `json:"createdAt"`
}

func registerStorageWorkbenchV3Routes(router *gin.RouterGroup, clusters *service.ClusterService, db *gorm.DB, ops *service.ResourceOperationService) {
	h := NewStorageWorkbenchV3Handler(clusters, db, ops)
	group := router.Group("/clusters/:id/storage/v3")
	group.GET("/capabilities", h.GetCapabilities)
	group.GET("/operations/:operationId/verification-context", h.GetOperationVerification)
	group.GET("/action-policies", h.GetPolicies)
	group.PUT("/action-policies", h.UpdatePolicy)
	group.POST("/policy-instances/:instanceId/retire", h.RetirePolicyInstance)
	group.POST("/plans", h.CreatePlan)
	group.GET("/plans/:planId", h.GetPlan)
	group.POST("/operations", h.SubmitPlan)
	group.GET("/volumes", h.GetVolumes)
	group.GET("/csi/:resource", h.GetCSI)
	group.GET("/snapshots", h.GetSnapshots)
	group.GET("/snapshot-classes", h.GetSnapshotClasses)
	group.POST("/snapshot-uses/:operationId/reconcile", h.ReconcileSnapshotUse)
	group.POST("/snapshot-uses/:operationId/release", h.ReleaseSnapshotUse)
	group.GET("/classes", h.GetClasses)
	group.GET("/resources/:kind/:name", h.GetDetail)
	group.GET("/resource-identities/:kind/:name", h.GetResourceIdentity)
	group.GET("/resources/:kind/:name/relations", h.GetDetail)
	group.GET("/resources/:kind/:name/events", h.GetEvents)
	group.GET("/resources/:kind/:name/usage-history", h.GetUsageHistory)
	group.GET("/resources/:kind/:name/changes", h.GetChanges)
}

func (h *StorageWorkbenchV3Handler) GetCSI(c *gin.Context) {
	kind, ok := service.StorageCSIResourceKind(c.Param("resource"))
	if !ok {
		c.JSON(400, gin.H{"code": 400, "message": "CSI 类型不在允许列表"})
		return
	}
	cluster, _, k, ok := h.base.clientsetForRequest(c)
	if !ok {
		return
	}
	page, e1 := strconv.Atoi(c.DefaultQuery("page", "1"))
	size, e2 := strconv.Atoi(c.DefaultQuery("pageSize", "20"))
	if e1 != nil || e2 != nil || page < 1 || page > 1000 || size < 1 || size > 100 {
		c.JSON(400, gin.H{"code": 400, "message": "无效分页"})
		return
	}
	result, err := service.ReadStorageCSIInventory(c.Request.Context(), k, cluster, kind, c.Query("namespace"), page, size)
	if err != nil {
		storageV3Error(c, err)
		return
	}
	c.JSON(200, gin.H{"code": 0, "data": result})
}

func (h *StorageWorkbenchV3Handler) GetSnapshots(c *gin.Context) {
	h.getSnapshotInventory(c, "VolumeSnapshot")
}
func (h *StorageWorkbenchV3Handler) GetSnapshotClasses(c *gin.Context) {
	h.getSnapshotInventory(c, "VolumeSnapshotClass")
}
func (h *StorageWorkbenchV3Handler) getSnapshotInventory(c *gin.Context, kind string) {
	cluster, _, k, ok := h.base.clientsetForRequest(c)
	if !ok {
		return
	}
	page, e1 := strconv.Atoi(c.DefaultQuery("page", "1"))
	size, e2 := strconv.Atoi(c.DefaultQuery("pageSize", "20"))
	if e1 != nil || e2 != nil || page < 1 || page > 1000 || size < 1 || size > 100 {
		c.JSON(400, gin.H{"code": 400, "message": "无效分页"})
		return
	}
	ns := c.Query("namespace")
	if kind == "VolumeSnapshotClass" && ns != "" {
		c.JSON(400, gin.H{"code": 400, "message": "快照类是集群级资源"})
		return
	}
	result, err := service.ReadStorageSnapshotInventory(c.Request.Context(), k, cluster, kind, ns, page, size)
	if err != nil {
		storageV3Error(c, err)
		return
	}
	c.JSON(200, gin.H{"code": 0, "data": result})
}

func (h *StorageWorkbenchV3Handler) GetResourceIdentity(c *gin.Context) {
	cluster, _, k, ok := h.base.clientsetForRequest(c)
	if !ok {
		return
	}
	ref, err := service.ReadStorageResourceIdentity(c.Request.Context(), k, cluster, c.Param("kind"), c.Query("namespace"), c.Param("name"))
	if err != nil {
		storageV3Error(c, err)
		return
	}
	c.JSON(200, gin.H{"code": 0, "data": gin.H{"ref": ref, "identityMode": "current_resolved", "historicalIdentityVerified": false}})
}
