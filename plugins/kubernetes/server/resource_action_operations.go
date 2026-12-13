package server

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/ydcloud-dy/opshub/plugins/kubernetes/model"
	"github.com/ydcloud-dy/opshub/plugins/kubernetes/service"
	authorizationv1 "k8s.io/api/authorization/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/types"
	"k8s.io/client-go/kubernetes"
	"k8s.io/client-go/rest"
	"strconv"
)

var errResourceActionTargetChanged = errors.New("目标已变化，请刷新后提交")

type resourceActionExecutor struct {
	clusters *service.ClusterService
	kind     string
}

func RegisterResourceActionExecutors(operations *service.ResourceOperationService, clusters *service.ClusterService) error {
	for _, kind := range []string{"node-drain", "deployment-rollback"} {
		if err := operations.Register(kind, service.ClusterGovernanceExecute, &resourceActionExecutor{clusters: clusters, kind: kind}); err != nil {
			return err
		}
	}
	return nil
}

func decodeResourceAction(payload json.RawMessage, destination interface{}) error {
	decoder := json.NewDecoder(bytes.NewReader(payload))
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(destination); err != nil {
		return service.ErrResourceOperationInvalid
	}
	var extra interface{}
	if decoder.Decode(&extra) != io.EOF {
		return service.ErrResourceOperationInvalid
	}
	return nil
}

func (e *resourceActionExecutor) Authorize(ctx context.Context, req service.ResourceOperationRequest) error {
	client, err := e.clusters.GetClientsetForUser(ctx, req.Target.ClusterID, req.ActorID)
	if err != nil {
		return err
	}
	accesses := []authorizationv1.ResourceAttributes{}
	if e.kind == "node-drain" {
		accesses = []authorizationv1.ResourceAttributes{{Verb: "get", Resource: "nodes", Name: req.Target.Name}, {Verb: "update", Resource: "nodes", Name: req.Target.Name}, {Verb: "list", Resource: "pods"}, {Verb: "create", Resource: "pods", Subresource: "eviction"}}
	} else {
		accesses = []authorizationv1.ResourceAttributes{{Namespace: req.Target.Namespace, Verb: "get", Group: "apps", Resource: "deployments", Name: req.Target.Name}, {Namespace: req.Target.Namespace, Verb: "update", Group: "apps", Resource: "deployments", Name: req.Target.Name}, {Namespace: req.Target.Namespace, Verb: "list", Group: "apps", Resource: "replicasets"}}
	}
	for _, access := range accesses {
		review, err := client.AuthorizationV1().SelfSubjectAccessReviews().Create(ctx, &authorizationv1.SelfSubjectAccessReview{Spec: authorizationv1.SelfSubjectAccessReviewSpec{ResourceAttributes: &access}}, metav1.CreateOptions{})
		if err != nil || !review.Status.Allowed {
			return service.ErrClusterAccessDenied
		}
	}
	return nil
}

func validateResourceActionRequest(kind string, req service.ResourceOperationRequest) error {
	target := req.Target
	if target.UID == "" || target.ResourceVersion == "" || target.Version != "v1" {
		return service.ErrResourceOperationInvalid
	}
	if kind == "node-drain" {
		if target.Resource != "nodes" || target.Kind != "Node" || target.APIGroup != "" || target.Namespace != "" {
			return service.ErrResourceOperationInvalid
		}
		var options NodeDrainOptions
		if err := decodeResourceAction(req.Payload, &options); err != nil {
			return err
		}
		_, err := options.settings()
		return err
	}
	if target.Resource != "deployments" || target.Kind != "Deployment" || target.APIGroup != "apps" || target.Namespace == "" {
		return service.ErrResourceOperationInvalid
	}
	var payload struct {
		Revision string `json:"revision"`
	}
	if err := decodeResourceAction(req.Payload, &payload); err != nil {
		return err
	}
	return validateDeploymentRevision(payload.Revision)
}

func (e *resourceActionExecutor) Validate(ctx context.Context, req service.ResourceOperationRequest) error {
	if err := validateResourceActionRequest(e.kind, req); err != nil {
		return err
	}
	client, err := e.clusters.GetClientsetForUser(ctx, req.Target.ClusterID, req.ActorID)
	if err != nil {
		return err
	}
	var object metav1.Object
	if e.kind == "node-drain" {
		object, err = client.CoreV1().Nodes().Get(ctx, req.Target.Name, metav1.GetOptions{})
	} else {
		object, err = client.AppsV1().Deployments(req.Target.Namespace).Get(ctx, req.Target.Name, metav1.GetOptions{})
	}
	if err != nil {
		return fmt.Errorf("无法读取操作目标")
	}
	if string(object.GetUID()) != req.Target.UID || object.GetResourceVersion() != req.Target.ResourceVersion {
		return errResourceActionTargetChanged
	}
	return nil
}

type resourceActionTransport struct {
	next  http.RoundTripper
	check func(context.Context) error
}

func (t resourceActionTransport) RoundTrip(req *http.Request) (*http.Response, error) {
	if err := t.check(req.Context()); err != nil {
		return nil, err
	}
	return t.next.RoundTrip(req)
}

func (e *resourceActionExecutor) Execute(ctx context.Context, execution *service.ResourceOperationExecution) (json.RawMessage, error) {
	target := execution.Target
	config, err := e.clusters.GetRESTConfigForUser(ctx, target.ClusterID, execution.Operation.ActorID)
	if err != nil {
		return nil, service.ResourceOperationSafeFailure("AUTHORIZATION_CHANGED", "当前操作授权已失效")
	}
	config = rest.CopyConfig(config)
	previous := config.WrapTransport
	config.WrapTransport = func(next http.RoundTripper) http.RoundTripper {
		if previous != nil {
			next = previous(next)
		}
		return resourceActionTransport{next: next, check: execution.Check}
	}
	client, err := kubernetes.NewForConfig(config)
	if err != nil {
		return nil, service.ResourceOperationSafeFailure("CLIENT_UNAVAILABLE", "无法建立当前用户连接")
	}
	if err := execution.Check(ctx); err != nil {
		return nil, service.ResourceOperationSafeFailure("AUTHORIZATION_CHANGED", "执行前授权或任务状态已变化")
	}
	if e.kind == "node-drain" {
		var options NodeDrainOptions
		if decodeResourceAction(execution.Payload, &options) != nil {
			return nil, service.ResourceOperationSafeFailure("INVALID_PAYLOAD", "排空参数无效")
		}
		settings, settingsErr := options.settings()
		if settingsErr != nil {
			return nil, service.ResourceOperationSafeFailure("INVALID_PAYLOAD", "排空参数无效")
		}
		settings.expectedUID, settings.expectedVersion = types.UID(target.UID), target.ResourceVersion
		node, err := client.CoreV1().Nodes().Get(ctx, target.Name, metav1.GetOptions{})
		if err != nil || string(node.UID) != target.UID || node.ResourceVersion != target.ResourceVersion {
			return nil, service.ResourceOperationSafeFailure("TARGET_CHANGED", "节点已变化，请刷新后提交")
		}
		runCtx, cancel := context.WithTimeout(ctx, settings.timeout)
		defer cancel()
		if err := execution.Emit(ctx, "preflight", "正在预检查节点及驱逐约束"); err != nil {
			return nil, err
		}
		result := drainNode(runCtx, client, target.Name, settings)
		// Persist metadata and structured outcomes only, not admission error text.
		result.Message = "排空未全部完成，需核实节点状态"
		if result.Success {
			result.Message = "排空完成；保持不可调度，未验证业务副本健康"
		}
		for i := range result.Pods {
			result.Pods[i].Message = "Pod 处理状态：" + result.Pods[i].Status
		}
		encoded, _ := json.Marshal(result)
		if !result.Success {
			return encoded, fmt.Errorf("排空未完成；节点调度状态及驱逐结果需要核实")
		}
		return encoded, nil
	}
	var payload struct {
		Revision string `json:"revision"`
	}
	if decodeResourceAction(execution.Payload, &payload) != nil {
		return nil, service.ResourceOperationSafeFailure("INVALID_PAYLOAD", "回滚参数无效")
	}
	if err := execution.Emit(ctx, "submitting", "正在提交 Deployment 版本回滚"); err != nil {
		return nil, err
	}
	deployment, err := submitDeploymentRollback(ctx, client, target.Namespace, target.Name, payload.Revision, types.UID(target.UID), target.ResourceVersion)
	if err != nil {
		return nil, fmt.Errorf("回滚提交失败或结果不确定，请核实 Deployment")
	}
	if err := execution.Emit(ctx, "verifying", "已提交，正在核验 Deployment 新一代副本状态"); err != nil {
		return nil, err
	}
	waitCtx, cancel := context.WithTimeout(ctx, 5*time.Minute)
	defer cancel()
	tick := time.NewTicker(2 * time.Second)
	defer tick.Stop()
	for {
		live, err := client.AppsV1().Deployments(target.Namespace).Get(waitCtx, target.Name, metav1.GetOptions{})
		if err != nil {
			return nil, fmt.Errorf("无法确认 Deployment 回滚后的健康状态")
		}
		if live.UID != deployment.UID || live.Generation != deployment.Generation {
			return nil, fmt.Errorf("核验期间 Deployment 身份或期望版本发生变化")
		}
		desired := int32(1)
		if live.Spec.Replicas != nil {
			desired = *live.Spec.Replicas
		}
		for _, condition := range live.Status.Conditions {
			if live.Status.ObservedGeneration >= deployment.Generation && condition.Type == "Progressing" && condition.Status == "False" {
				return nil, fmt.Errorf("Deployment 发布未完成，请检查副本和事件")
			}
		}
		if live.Status.ObservedGeneration >= deployment.Generation && live.Status.UpdatedReplicas == desired && live.Status.Replicas == desired && live.Status.AvailableReplicas == desired && live.Status.ReadyReplicas == desired {
			return json.Marshal(map[string]interface{}{"submitted": true, "healthy": true, "uid": live.UID, "generation": live.Generation, "revision": payload.Revision})
		}
		select {
		case <-waitCtx.Done():
			return nil, fmt.Errorf("Deployment 健康核验超时或取消，不代表回滚已撤销")
		case <-tick.C:
		}
	}
}

func registerResourceActionRoutes(router *gin.RouterGroup, operations *service.ResourceOperationService) {
	router.POST("/clusters/:id/resource-actions", func(c *gin.Context) {
		actor, ok := GetCurrentUserID(c)
		if !ok {
			return
		}
		id, err := strconv.ParseUint(c.Param("id"), 10, 32)
		if err != nil || id == 0 {
			c.JSON(400, gin.H{"code": 400, "message": "无效集群"})
			return
		}
		var body struct {
			Action         string            `json:"action"`
			Target         model.ResourceRef `json:"target"`
			Parameters     json.RawMessage   `json:"parameters"`
			IdempotencyKey string            `json:"idempotencyKey"`
		}
		c.Request.Body = http.MaxBytesReader(c.Writer, c.Request.Body, 32768)
		if err := c.ShouldBindJSON(&body); err != nil || (body.Action != "node-drain" && body.Action != "deployment-rollback") || body.Target.ClusterID != uint(id) {
			c.JSON(400, gin.H{"code": 400, "message": "操作或目标参数无效"})
			return
		}
		request := service.ResourceOperationRequest{ActorID: actor, Kind: body.Action, Target: body.Target, Payload: body.Parameters, IdempotencyKey: body.IdempotencyKey}
		if err := validateResourceActionRequest(body.Action, request); err != nil {
			c.JSON(400, gin.H{"code": 400, "message": "请提供完整目标身份和有效操作参数"})
			return
		}
		op, err := operations.Submit(c.Request.Context(), request)
		if err != nil {
			if errors.Is(err, errResourceActionTargetChanged) {
				c.JSON(409, gin.H{"code": 409, "message": errResourceActionTargetChanged.Error()})
				return
			}
			writeResourceOperationError(c, err)
			return
		}
		c.JSON(http.StatusAccepted, gin.H{"code": 0, "message": "任务已提交，可在任务记录中继续跟踪", "data": op})
	})
}
