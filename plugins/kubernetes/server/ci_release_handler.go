package server

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"regexp"
	"strings"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/ydcloud-dy/opshub/plugins/kubernetes/model"
	"github.com/ydcloud-dy/opshub/plugins/kubernetes/service"
	appsv1 "k8s.io/api/apps/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/client-go/kubernetes"
	"k8s.io/client-go/rest"
)

type ciSource struct {
	Commit     string `json:"commit"`
	BuildURL   string `json:"buildUrl"`
	Repository string `json:"repository"`
}
type ciReleaseRequest struct {
	Image                   string   `json:"image"`
	ExpectedResourceVersion string   `json:"expectedResourceVersion"`
	IdempotencyKey          string   `json:"idempotencyKey"`
	Source                  ciSource `json:"source"`
}
type ciReleasePayload struct {
	CredentialID string   `json:"credentialId"`
	Container    string   `json:"container"`
	Image        string   `json:"image"`
	Source       ciSource `json:"source"`
}

var ciImagePattern = regexp.MustCompile(`^[a-z0-9][a-z0-9./_:-]{0,400}@sha256:[a-f0-9]{64}$`)
var ciCommitPattern = regexp.MustCompile(`^[a-fA-F0-9]{7,64}$`)
var ciRepositoryPattern = regexp.MustCompile(`^[a-zA-Z0-9][a-zA-Z0-9._/-]{0,199}$`)

func validateCIRelease(req ciReleaseRequest) error {
	if !ciImagePattern.MatchString(req.Image) || strings.Contains(req.Image, "..") || req.ExpectedResourceVersion == "" || len(req.ExpectedResourceVersion) > 128 || req.IdempotencyKey == "" || len(req.IdempotencyKey) > 128 || !ciCommitPattern.MatchString(req.Source.Commit) || (req.Source.Repository != "" && !ciRepositoryPattern.MatchString(req.Source.Repository)) {
		return service.ErrResourceOperationInvalid
	}
	if req.Source.BuildURL != "" {
		u, err := url.Parse(req.Source.BuildURL)
		// Build links are evidence only, never fetched. No credentials/query/fragment.
		if err != nil || len(req.Source.BuildURL) > 1024 || u.Scheme != "https" || u.Hostname() == "" || u.User != nil || u.RawQuery != "" || u.Fragment != "" {
			return service.ErrResourceOperationInvalid
		}
	}
	return nil
}

func bindCIJSON(c *gin.Context, dst any) bool {
	c.Request.Body = http.MaxBytesReader(c.Writer, c.Request.Body, 16384)
	decoder := json.NewDecoder(c.Request.Body)
	decoder.DisallowUnknownFields()
	var raw json.RawMessage
	if err := decoder.Decode(&raw); err != nil || decodeResourceAction(raw, dst) != nil {
		c.JSON(400, gin.H{"code": 400, "message": "发布参数无效"})
		return false
	}
	var extra any
	if decoder.Decode(&extra) != io.EOF {
		c.JSON(400, gin.H{"code": 400, "message": "发布参数无效"})
		return false
	}
	return true
}

func RegisterCICredentialRoutes(router *gin.RouterGroup, ci *service.CIReleaseService) {
	group := router.Group("/ci-credentials")
	group.Use(func(c *gin.Context) {
		c.Header("Cache-Control", "no-store")
		ctx, cancel := context.WithTimeout(c.Request.Context(), 30*time.Second)
		defer cancel()
		c.Request = c.Request.WithContext(ctx)
		c.Next()
	})
	group.GET("", func(c *gin.Context) {
		actor, ok := GetCurrentUserID(c)
		if !ok {
			return
		}
		items, err := ci.List(c.Request.Context(), actor)
		if err != nil {
			writeResourceOperationError(c, err)
			return
		}
		c.JSON(200, gin.H{"code": 0, "data": gin.H{"items": items}})
	})
	group.POST("", func(c *gin.Context) {
		actor, ok := GetCurrentUserID(c)
		if !ok {
			return
		}
		var req service.CICredentialRequest
		if !bindCIJSON(c, &req) {
			return
		}
		cred, token, err := ci.Create(c.Request.Context(), actor, req)
		if err != nil {
			writeResourceOperationError(c, err)
			return
		}
		c.JSON(201, gin.H{"code": 0, "data": gin.H{"credential": cred, "token": token}})
	})
	group.DELETE("/:credentialId", func(c *gin.Context) {
		actor, ok := GetCurrentUserID(c)
		if !ok {
			return
		}
		if err := ci.Revoke(c.Request.Context(), actor, c.Param("credentialId")); err != nil {
			writeResourceOperationError(c, err)
			return
		}
		c.JSON(200, gin.H{"code": 0, "message": "发布凭证已吊销"})
	})
}

// These routes use a scoped credential, never platform JWT/cookie authentication.
// The caller mounts them only under /api/v1/public and checks plugin state.
func RegisterCIPublicRoutes(router *gin.RouterGroup, ci *service.CIReleaseService, operations *service.ResourceOperationService, enabled func() bool) {
	group := router.Group("/kubernetes/ci")
	group.Use(func(c *gin.Context) {
		c.Header("Cache-Control", "no-store")
		ctx, cancel := context.WithTimeout(c.Request.Context(), 30*time.Second)
		defer cancel()
		c.Request = c.Request.WithContext(ctx)
		if operations == nil || enabled == nil || !enabled() {
			c.AbortWithStatusJSON(503, gin.H{"code": 503, "message": "发布服务未启用"})
			return
		}
		auth := c.GetHeader("Authorization")
		if !strings.HasPrefix(auth, "Bearer ") || len(c.Request.URL.RawQuery) > 0 {
			c.AbortWithStatusJSON(401, gin.H{"code": 401, "message": "需要有效发布凭证"})
			return
		}
		cred, err := ci.Authenticate(c.Request.Context(), strings.TrimPrefix(auth, "Bearer "))
		if err != nil {
			c.AbortWithStatusJSON(401, gin.H{"code": 401, "message": "发布凭证无效、已过期、已吊销或目标权限已失效"})
			return
		}
		c.Set("ci_credential", cred)
		c.Set("user_id", cred.ActorID)
		c.Next()
	})
	group.GET("/target", func(c *gin.Context) {
		cred := c.MustGet("ci_credential").(*model.CIReleaseCredential)
		target, image, err := ci.CurrentTarget(c.Request.Context(), cred)
		if err != nil {
			writeCIReleaseError(c, err)
			return
		}
		c.JSON(200, gin.H{"code": 0, "data": gin.H{"target": target, "container": cred.Container, "image": image}})
	})
	group.POST("/releases", func(c *gin.Context) {
		cred := c.MustGet("ci_credential").(*model.CIReleaseCredential)
		var req ciReleaseRequest
		if !bindCIJSON(c, &req) {
			return
		}
		if validateCIRelease(req) != nil {
			writeResourceOperationError(c, service.ErrResourceOperationInvalid)
			return
		}
		target := cred.Target
		target.ResourceVersion = req.ExpectedResourceVersion
		payload, _ := json.Marshal(ciReleasePayload{cred.ID, cred.Container, req.Image, req.Source})
		hash := sha256.Sum256([]byte(cred.ID + "\x00" + req.IdempotencyKey))
		op, err := operations.Submit(c.Request.Context(), service.ResourceOperationRequest{ActorID: cred.ActorID, Kind: "ci-image-release", Target: target, IdempotencyKey: "ci:" + hex.EncodeToString(hash[:]), Payload: payload})
		if err != nil {
			writeCIReleaseError(c, err)
			return
		}
		c.JSON(202, gin.H{"code": 0, "data": op})
	})
	group.GET("/operations/:operationId", func(c *gin.Context) {
		cred := c.MustGet("ci_credential").(*model.CIReleaseCredential)
		op, err := operations.Get(c.Request.Context(), cred.ActorID, c.Param("operationId"))
		if err != nil {
			writeResourceOperationError(c, err)
			return
		}
		var payload ciReleasePayload
		if op.Kind != "ci-image-release" || json.Unmarshal(op.Payload, &payload) != nil || payload.CredentialID != cred.ID {
			c.JSON(404, gin.H{"code": 404, "message": "任务不存在"})
			return
		}
		c.JSON(200, gin.H{"code": 0, "data": op})
	})
}

func writeCIReleaseError(c *gin.Context, err error) {
	if errors.Is(err, errResourceActionTargetChanged) {
		c.JSON(409, gin.H{"code": 409, "message": "目标已变化；请获取当前资源版本后重新提交"})
		return
	}
	if errors.Is(err, service.ErrCICredentialDenied) {
		c.JSON(401, gin.H{"code": 401, "message": "发布凭证已失效"})
		return
	}
	writeResourceOperationError(c, err)
}

type ciReleaseExecutor struct {
	clusters *service.ClusterService
	ci       *service.CIReleaseService
}

func RegisterCIReleaseExecutor(ops *service.ResourceOperationService, clusters *service.ClusterService, ci *service.CIReleaseService) error {
	return ops.Register("ci-image-release", service.ClusterGovernanceExecute, &ciReleaseExecutor{clusters, ci})
}
func (e *ciReleaseExecutor) Authorize(ctx context.Context, req service.ResourceOperationRequest) error {
	return e.ci.Authorize(ctx, req.ActorID, req.Target)
}
func (e *ciReleaseExecutor) Validate(ctx context.Context, req service.ResourceOperationRequest) error {
	var p ciReleasePayload
	if decodeResourceAction(req.Payload, &p) != nil {
		return service.ErrResourceOperationInvalid
	}
	if req.Target.APIGroup != "apps" || req.Target.Version != "v1" || req.Target.Resource != "deployments" || req.Target.Kind != "Deployment" || req.Target.UID == "" || validateCIRelease(ciReleaseRequest{Image: p.Image, ExpectedResourceVersion: req.Target.ResourceVersion, IdempotencyKey: req.IdempotencyKey, Source: p.Source}) != nil {
		return service.ErrResourceOperationInvalid
	}
	if err := e.ci.Check(ctx, p.CredentialID, req.ActorID, req.Target, p.Container); err != nil {
		return err
	}
	client, err := e.clusters.GetClientsetForUser(ctx, req.Target.ClusterID, req.ActorID)
	if err != nil {
		return service.ErrClusterAccessDenied
	}
	d, err := client.AppsV1().Deployments(req.Target.Namespace).Get(ctx, req.Target.Name, metav1.GetOptions{})
	if err != nil {
		return service.ErrResourceOperationInvalid
	}
	_, err = prepareCIImageUpdate(d, req.Target, p)
	return err
}

func prepareCIImageUpdate(d *appsv1.Deployment, target model.ResourceRef, p ciReleasePayload) (*appsv1.Deployment, error) {
	if d == nil || string(d.UID) != target.UID || d.ResourceVersion != target.ResourceVersion || d.DeletionTimestamp != nil || d.Spec.Paused {
		return nil, errResourceActionTargetChanged
	}
	// Do not compete with an installed GitOps reconciler.
	for k := range d.Labels {
		if strings.HasPrefix(k, "argocd.argoproj.io/") || strings.HasPrefix(k, "kustomize.toolkit.fluxcd.io/") || strings.HasPrefix(k, "helm.toolkit.fluxcd.io/") {
			return nil, service.ErrResourceOperationInvalid
		}
	}
	if d.Annotations["argocd.argoproj.io/tracking-id"] != "" {
		return nil, service.ErrResourceOperationInvalid
	}
	copy := d.DeepCopy()
	found := false
	for i := range copy.Spec.Template.Spec.Containers {
		if copy.Spec.Template.Spec.Containers[i].Name == p.Container {
			copy.Spec.Template.Spec.Containers[i].Image = p.Image
			found = true
		}
	}
	if !found {
		return nil, service.ErrResourceOperationInvalid
	}
	return copy, nil
}

func (e *ciReleaseExecutor) Execute(ctx context.Context, x *service.ResourceOperationExecution) (json.RawMessage, error) {
	var p ciReleasePayload
	if decodeResourceAction(x.Payload, &p) != nil {
		return nil, service.ResourceOperationSafeFailure("INVALID_PAYLOAD", "发布参数无效")
	}
	check := func(ctx context.Context) error {
		if err := x.Check(ctx); err != nil {
			return err
		}
		return e.ci.Check(ctx, p.CredentialID, x.Operation.ActorID, x.Target, p.Container)
	}
	if err := check(ctx); err != nil {
		return nil, service.ResourceOperationSafeFailure("CREDENTIAL_CHANGED", "发布凭证或授权已失效")
	}
	config, err := e.clusters.GetRESTConfigForUser(ctx, x.Target.ClusterID, x.Operation.ActorID)
	if err != nil {
		return nil, service.ResourceOperationSafeFailure("AUTHORIZATION_CHANGED", "目标授权已失效")
	}
	config = rest.CopyConfig(config)
	config.Timeout = 15 * time.Second
	previous := config.WrapTransport
	config.WrapTransport = func(next http.RoundTripper) http.RoundTripper {
		if previous != nil {
			next = previous(next)
		}
		return resourceActionTransport{next: next, check: check}
	}
	client, err := kubernetes.NewForConfig(config)
	if err != nil {
		return nil, service.ResourceOperationSafeFailure("CLIENT_UNAVAILABLE", "无法建立连接")
	}
	d, err := client.AppsV1().Deployments(x.Target.Namespace).Get(ctx, x.Target.Name, metav1.GetOptions{})
	if err != nil {
		return nil, service.ResourceOperationSafeFailure("TARGET_UNAVAILABLE", "无法读取目标")
	}
	update, err := prepareCIImageUpdate(d, x.Target, p)
	if err != nil {
		return nil, service.ResourceOperationSafeFailure("TARGET_CHANGED", "目标或版本已变化，请核实后重试")
	}
	if err = x.Emit(ctx, "preflight", "正在验证镜像更新及 admission 规则"); err != nil {
		return nil, err
	}
	if _, err = client.AppsV1().Deployments(x.Target.Namespace).Update(ctx, update, metav1.UpdateOptions{DryRun: []string{metav1.DryRunAll}}); err != nil {
		return nil, service.ResourceOperationSafeFailure("PREFLIGHT_REJECTED", "镜像更新预检查未通过")
	}
	if err = x.Emit(ctx, "submitting", "正在提交目标容器的镜像更新"); err != nil {
		return nil, err
	}
	submitted, err := client.AppsV1().Deployments(x.Target.Namespace).Update(ctx, update, metav1.UpdateOptions{})
	if err != nil {
		return nil, fmt.Errorf("镜像更新结果待核实")
	}
	result := map[string]any{"submitted": true, "healthy": false, "uid": submitted.UID, "generation": submitted.Generation, "container": p.Container, "image": p.Image, "source": p.Source, "sourceVerified": false}
	encoded := func() json.RawMessage { data, _ := json.Marshal(result); return data }
	if err = x.Emit(ctx, "verifying", "镜像已提交，正在核验新一代副本；构建来源由流水线声明"); err != nil {
		return encoded(), err
	}
	waitCtx, cancel := context.WithTimeout(ctx, 5*time.Minute)
	defer cancel()
	tick := time.NewTicker(2 * time.Second)
	defer tick.Stop()
	for {
		live, err := client.AppsV1().Deployments(x.Target.Namespace).Get(waitCtx, x.Target.Name, metav1.GetOptions{})
		if err != nil {
			return encoded(), fmt.Errorf("无法确认发布健康状态")
		}
		healthy, err := ciDeploymentHealthy(live, submitted)
		if err != nil {
			return encoded(), err
		}
		if healthy {
			result["healthy"] = true
			return encoded(), nil
		}
		select {
		case <-waitCtx.Done():
			return encoded(), fmt.Errorf("健康核验超时或已取消；已提交的镜像不会自动撤销")
		case <-tick.C:
		}
	}
}

func ciDeploymentHealthy(live, submitted *appsv1.Deployment) (bool, error) {
	if live.UID != submitted.UID || live.Generation != submitted.Generation || live.DeletionTimestamp != nil {
		return false, fmt.Errorf("核验期间目标身份或代数变化")
	}
	if live.Status.ObservedGeneration < submitted.Generation {
		return false, nil
	}
	for _, c := range live.Status.Conditions {
		if c.Type == appsv1.DeploymentProgressing && c.Status == "False" {
			return false, fmt.Errorf("Deployment 发布失败")
		}
	}
	desired := int32(1)
	if live.Spec.Replicas != nil {
		desired = *live.Spec.Replicas
	}
	return live.Status.UpdatedReplicas == desired && live.Status.Replicas == desired && live.Status.ReadyReplicas == desired && live.Status.AvailableReplicas == desired, nil
}
