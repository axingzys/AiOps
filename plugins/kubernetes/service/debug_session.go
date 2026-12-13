package service

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"os"
	"regexp"
	"strconv"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/ydcloud-dy/opshub/plugins/kubernetes/model"
	"gorm.io/gorm"
	authorizationv1 "k8s.io/api/authorization/v1"
	corev1 "k8s.io/api/core/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/util/validation"
	"k8s.io/client-go/kubernetes"
)

var (
	ErrDebugDisabled    = errors.New("调试容器未启用，请配置 OPSHUB_DEBUG_IMAGES 受控镜像列表")
	ErrDebugConflict    = errors.New("调试目标或请求已变化，请刷新 Pod 后重新申请")
	ErrDebugNotFound    = errors.New("调试会话不存在或不可访问")
	ErrDebugUnsupported = errors.New("目标不支持当前受限调试配置，或镜像未获批准")
	ErrDebugClosed      = errors.New("调试访问会话已关闭、到期或容器已结束")
)

const DebugSessionLifetime = 15 * time.Minute

type DebugImage struct {
	ID    string `json:"id"`
	Image string `json:"image"`
}
type DebugImageConfiguration struct {
	Enabled           bool         `json:"enabled"`
	Items             []DebugImage `json:"items"`
	MaxSessionSeconds int          `json:"maxSessionSeconds"`
	Warnings          []string     `json:"warnings"`
}

var debugImagePattern = regexp.MustCompile(`^[a-z0-9][a-z0-9._:/-]*@sha256:[a-f0-9]{64}$`)

func DebugImages() (DebugImageConfiguration, error) {
	result := DebugImageConfiguration{Items: []DebugImage{}, MaxSessionSeconds: 900, Warnings: debugSessionWarnings()}
	value := strings.TrimSpace(os.Getenv("OPSHUB_DEBUG_IMAGES"))
	if value == "" {
		return result, nil
	}
	if len(value) > 16<<10 {
		return result, ErrDebugDisabled
	}
	decoder := json.NewDecoder(strings.NewReader(value))
	decoder.DisallowUnknownFields()
	if decoder.Decode(&result.Items) != nil || decoder.Decode(new(interface{})) != io.EOF || len(result.Items) == 0 || len(result.Items) > 20 {
		return result, ErrDebugDisabled
	}
	seen := map[string]bool{}
	for _, image := range result.Items {
		if len(image.ID) > 32 || len(validation.IsDNS1123Label(image.ID)) != 0 || seen[image.ID] || len(image.Image) > 512 || !debugImagePattern.MatchString(image.Image) || strings.Contains(image.Image, "://") || strings.Contains(image.Image, "..") {
			return result, ErrDebugDisabled
		}
		seen[image.ID] = true
	}
	result.Enabled = true
	return result, nil
}

func debugSessionWarnings() []string {
	return []string{"固定非 root、禁止提权及附加权限；镜像必须提供 /bin/sh 和 sleep", "默认调试进程执行 900 秒等待，访问会话 15 分钟到期；进程实际结束由容器运行时决定", "镜像拉取失败或运行时不支持目标进程命名空间时不可连接", "关闭终端或会话不等于停止调试进程；临时容器记录不会被删除，平台不会为清理而删除业务 Pod"}
}

type DebugSessionRequest struct {
	Namespace       string `json:"namespace"`
	PodName         string `json:"podName"`
	PodUID          string `json:"podUid"`
	ResourceVersion string `json:"resourceVersion"`
	TargetContainer string `json:"targetContainer"`
	ImageID         string `json:"imageId"`
	IdempotencyKey  string `json:"idempotencyKey"`
}
type DebugTerminalTarget struct {
	Path  string            `json:"path"`
	Query map[string]string `json:"query"`
}
type DebugSessionView struct {
	model.DebugSession
	Terminal DebugTerminalTarget `json:"terminal"`
	Warnings []string            `json:"warnings"`
}

type DebugSessionService struct {
	db            *gorm.DB
	resolveClient func(context.Context, uint, uint) (kubernetes.Interface, error)
}

func NewDebugSessionService(db *gorm.DB, clusters *ClusterService) *DebugSessionService {
	return &DebugSessionService{db: db, resolveClient: func(ctx context.Context, cluster, actor uint) (kubernetes.Interface, error) {
		return clusters.GetClientsetForUser(ctx, cluster, actor)
	}}
}
func MigrateDebugSessions(db *gorm.DB) error { return db.AutoMigrate(&model.DebugSession{}) }

func debugSessionView(session model.DebugSession) *DebugSessionView {
	return &DebugSessionView{DebugSession: session, Terminal: DebugTerminalTarget{Path: "/plugins/kubernetes/shell/pods", Query: map[string]string{"clusterId": strconv.FormatUint(uint64(session.ClusterID), 10), "namespace": session.Namespace, "podName": session.PodName, "container": session.ContainerName, "podUid": session.PodUID, "debugSessionId": session.ID}}, Warnings: debugSessionWarnings()}
}

func validateDebugSessionRequest(request DebugSessionRequest) error {
	if len(validation.IsDNS1123Label(request.Namespace)) != 0 || len(validation.IsDNS1123Subdomain(request.PodName)) != 0 || len(validation.IsDNS1123Label(request.TargetContainer)) != 0 || request.PodUID == "" || len(request.PodUID) > 128 || request.ResourceVersion == "" || len(request.ResourceVersion) > 128 || strings.TrimSpace(request.IdempotencyKey) == "" || len(request.IdempotencyKey) > 128 {
		return ErrDebugConflict
	}
	return nil
}

func debugSessionDigest(cluster uint, request DebugSessionRequest) string {
	encoded, _ := json.Marshal(struct {
		Cluster uint
		Request DebugSessionRequest
	}{cluster, request})
	return helmContentDigest(encoded)
}

func authorizeDebugPod(ctx context.Context, client kubernetes.Interface, namespace, pod string, create bool) error {
	checks := []authorizationv1.ResourceAttributes{{Namespace: namespace, Resource: "pods", Name: pod, Verb: "get"}, {Namespace: namespace, Resource: "pods", Subresource: "exec", Name: pod, Verb: "create"}}
	if create {
		checks = append(checks, authorizationv1.ResourceAttributes{Namespace: namespace, Resource: "pods", Subresource: "ephemeralcontainers", Name: pod, Verb: "update"})
	}
	for _, attributes := range checks {
		review, err := client.AuthorizationV1().SelfSubjectAccessReviews().Create(ctx, &authorizationv1.SelfSubjectAccessReview{Spec: authorizationv1.SelfSubjectAccessReviewSpec{ResourceAttributes: &attributes}}, metav1.CreateOptions{})
		if err != nil || !review.Status.Allowed || review.Status.Denied || review.Status.EvaluationError != "" {
			return ErrClusterAccessDenied
		}
	}
	return nil
}

func validateDebugPod(pod *corev1.Pod, request DebugSessionRequest) error {
	if string(pod.UID) != request.PodUID || pod.ResourceVersion != request.ResourceVersion {
		return ErrDebugConflict
	}
	if pod.DeletionTimestamp != nil || pod.Status.Phase != corev1.PodRunning || pod.Spec.HostPID || pod.Spec.HostIPC || pod.Spec.HostNetwork || len(pod.Spec.EphemeralContainers) >= 16 {
		return ErrDebugUnsupported
	}
	found := false
	for _, container := range pod.Spec.Containers {
		if container.Name == request.TargetContainer {
			found = true
		}
	}
	if !found {
		return ErrDebugUnsupported
	}
	for _, status := range pod.Status.ContainerStatuses {
		if status.Name == request.TargetContainer && status.State.Running != nil {
			return nil
		}
	}
	return ErrDebugUnsupported
}

func plannedDebugPod(pod *corev1.Pod, session *model.DebugSession) *corev1.Pod {
	copy := pod.DeepCopy()
	uid, gid := int64(65532), int64(65532)
	nonRoot, privileged, escalation := true, false, false
	copy.Spec.EphemeralContainers = append(copy.Spec.EphemeralContainers, corev1.EphemeralContainer{EphemeralContainerCommon: corev1.EphemeralContainerCommon{Name: session.ContainerName, Image: session.Image, ImagePullPolicy: corev1.PullIfNotPresent, Command: []string{"/bin/sh", "-c", "exec sleep 900"}, SecurityContext: &corev1.SecurityContext{RunAsUser: &uid, RunAsGroup: &gid, RunAsNonRoot: &nonRoot, Privileged: &privileged, AllowPrivilegeEscalation: &escalation, Capabilities: &corev1.Capabilities{Drop: []corev1.Capability{"ALL"}}, SeccompProfile: &corev1.SeccompProfile{Type: corev1.SeccompProfileTypeRuntimeDefault}}}, TargetContainerName: session.TargetContainer})
	return copy
}

func debugSubresourceSupported(client kubernetes.Interface) bool {
	resources, err := client.Discovery().ServerResourcesForGroupVersion("v1")
	if err != nil {
		return false
	}
	for _, resource := range resources.APIResources {
		if resource.Name == "pods/ephemeralcontainers" {
			for _, verb := range resource.Verbs {
				if verb == "update" {
					return true
				}
			}
		}
	}
	return false
}

func (s *DebugSessionService) Create(ctx context.Context, actor, cluster uint, request DebugSessionRequest) (*DebugSessionView, error) {
	if actor == 0 || cluster == 0 {
		return nil, ErrClusterAccessDenied
	}
	if err := validateDebugSessionRequest(request); err != nil {
		return nil, err
	}
	digest := debugSessionDigest(cluster, request)
	var existing model.DebugSession
	err := s.db.WithContext(ctx).Where("actor_id = ? AND idempotency_key = ?", actor, request.IdempotencyKey).First(&existing).Error
	if err == nil {
		if existing.RequestDigest != digest {
			return nil, ErrDebugConflict
		}
		return s.Get(ctx, actor, cluster, existing.ID)
	}
	if !errors.Is(err, gorm.ErrRecordNotFound) {
		return nil, ErrDebugConflict
	}
	configuration, err := DebugImages()
	if err != nil || !configuration.Enabled {
		return nil, ErrDebugDisabled
	}
	image := ""
	for _, item := range configuration.Items {
		if item.ID == request.ImageID {
			image = item.Image
		}
	}
	if image == "" {
		return nil, ErrDebugUnsupported
	}
	client, err := s.resolveClient(ctx, cluster, actor)
	if err != nil {
		return nil, err
	}
	if err := authorizeDebugPod(ctx, client, request.Namespace, request.PodName, true); err != nil {
		return nil, err
	}
	if !debugSubresourceSupported(client) {
		return nil, ErrDebugUnsupported
	}
	pod, err := client.CoreV1().Pods(request.Namespace).Get(ctx, request.PodName, metav1.GetOptions{})
	if err != nil {
		return nil, debugAccessError(err)
	}
	if err := validateDebugPod(pod, request); err != nil {
		return nil, err
	}
	session := model.DebugSession{ID: uuid.NewString(), ActorID: actor, IdempotencyKey: request.IdempotencyKey, RequestDigest: digest, ClusterID: cluster, Namespace: request.Namespace, PodName: request.PodName, PodUID: request.PodUID, PodResourceVersion: request.ResourceVersion, TargetContainer: request.TargetContainer, Image: image, Status: "Creating", Reason: "已通过预检查，正在添加临时容器", ExpiresAt: time.Now().UTC().Add(DebugSessionLifetime)}
	session.ContainerName = "opshub-debug-" + strings.ReplaceAll(session.ID, "-", "")[:16]
	input := plannedDebugPod(pod, &session)
	if _, err := client.CoreV1().Pods(request.Namespace).UpdateEphemeralContainers(ctx, pod.Name, input, metav1.UpdateOptions{DryRun: []string{metav1.DryRunAll}}); err != nil {
		return nil, debugAccessError(err)
	}
	if err := s.db.WithContext(ctx).Create(&session).Error; err != nil {
		if s.db.WithContext(ctx).Where("actor_id = ? AND idempotency_key = ?", actor, request.IdempotencyKey).First(&existing).Error == nil && existing.RequestDigest == digest {
			return s.Get(ctx, actor, cluster, existing.ID)
		}
		return nil, ErrDebugConflict
	}
	// Resolve again immediately before the irreversible append. A revoked OpsHub
	// grant or changed Kubernetes role must not survive a lengthy preflight.
	client, err = s.resolveClient(ctx, cluster, actor)
	if err == nil {
		err = authorizeDebugPod(ctx, client, request.Namespace, request.PodName, true)
	}
	if err != nil {
		s.updateDebugStatus(ctx, &session, "Failed", "提交前授权已失效，未创建调试容器")
		return nil, err
	}
	saved, err := client.CoreV1().Pods(request.Namespace).UpdateEphemeralContainers(ctx, pod.Name, input, metav1.UpdateOptions{})
	if err != nil {
		status, reason := "NeedsAttention", "创建结果未确认，请刷新会话状态核实，不能据此认定容器未创建"
		if apierrors.IsConflict(err) {
			status, reason = "Failed", "Pod 版本已变化，未添加调试容器，请刷新 Pod 后重新申请"
		} else if apierrors.IsForbidden(err) || apierrors.IsUnauthorized(err) {
			status, reason = "Failed", "当前用户或准入策略拒绝添加调试容器"
		}
		s.updateDebugStatus(ctx, &session, status, reason)
		return debugSessionView(session), nil
	}
	projectDebugState(&session, saved)
	s.persistDebugState(ctx, &session)
	return debugSessionView(session), nil
}

func debugAccessError(err error) error {
	if apierrors.IsForbidden(err) || apierrors.IsUnauthorized(err) {
		return ErrClusterAccessDenied
	}
	if apierrors.IsConflict(err) || apierrors.IsNotFound(err) {
		return ErrDebugConflict
	}
	return ErrDebugUnsupported
}

func (s *DebugSessionService) load(ctx context.Context, actor, cluster uint, id string) (model.DebugSession, error) {
	var session model.DebugSession
	if _, err := uuid.Parse(id); err != nil {
		return session, ErrDebugNotFound
	}
	if err := s.db.WithContext(ctx).Where("id = ? AND actor_id = ? AND cluster_id = ?", id, actor, cluster).First(&session).Error; err != nil {
		return session, ErrDebugNotFound
	}
	return session, nil
}

func (s *DebugSessionService) Get(ctx context.Context, actor, cluster uint, id string) (*DebugSessionView, error) {
	session, err := s.load(ctx, actor, cluster, id)
	if err != nil {
		return nil, err
	}
	client, err := s.resolveClient(ctx, cluster, actor)
	if err != nil {
		return nil, err
	}
	if err := authorizeDebugPod(ctx, client, session.Namespace, session.PodName, false); err != nil {
		return nil, err
	}
	pod, err := client.CoreV1().Pods(session.Namespace).Get(ctx, session.PodName, metav1.GetOptions{})
	if apierrors.IsNotFound(err) {
		s.updateDebugStatus(ctx, &session, "TargetReplaced", "目标 Pod 已删除，不能沿用该调试会话")
		return debugSessionView(session), nil
	}
	if err != nil {
		return nil, debugAccessError(err)
	}
	projectDebugState(&session, pod)
	s.persistDebugState(ctx, &session)
	return debugSessionView(session), nil
}

func projectDebugState(session *model.DebugSession, pod *corev1.Pod) {
	if string(pod.UID) != session.PodUID {
		session.Status, session.Reason = "TargetReplaced", "目标 Pod 已被替换，不能沿用该调试会话"
		return
	}
	if session.ClosedAt != nil {
		session.Status, session.Reason = "Closed", "会话访问已关闭；调试进程和临时容器记录可能仍存在"
		return
	}
	if !session.ExpiresAt.After(time.Now()) {
		session.Status, session.Reason = "Expired", "访问已到期；临时容器记录不会被删除"
		return
	}
	present := false
	for _, container := range pod.Spec.EphemeralContainers {
		if container.Name == session.ContainerName {
			present = container.Image == session.Image && container.TargetContainerName == session.TargetContainer
		}
	}
	if !present {
		if session.Status != "Failed" {
			session.Status, session.Reason = "NeedsAttention", "尚未观察到匹配的临时容器，创建结果需要核实"
		}
		return
	}
	session.Status, session.Reason = "Waiting", "等待镜像拉取及运行时启动"
	for _, status := range pod.Status.EphemeralContainerStatuses {
		if status.Name != session.ContainerName {
			continue
		}
		switch {
		case status.State.Running != nil:
			session.Status, session.Reason = "Running", "调试容器已启动，可连接终端；目标进程可见性取决于容器运行时"
		case status.State.Terminated != nil:
			session.Status, session.Reason = "Terminated", "调试进程已经结束，临时容器记录保留"
			if status.State.Terminated.ExitCode != 0 {
				session.Status, session.Reason = "Failed", "调试进程异常结束（退出码 "+strconv.FormatInt(int64(status.State.Terminated.ExitCode), 10)+"），请核实镜像包含 /bin/sh 与 sleep 并支持非 root 运行"
			}
		case status.State.Waiting != nil:
			switch status.State.Waiting.Reason {
			case "ErrImagePull", "ImagePullBackOff", "InvalidImageName":
				session.Status, session.Reason = "Failed", "镜像拉取失败，请检查镜像地址、凭据和节点网络"
			case "CreateContainerConfigError", "CreateContainerError", "RunContainerError":
				session.Status, session.Reason = "Failed", "运行时无法启动受限调试容器，请核实镜像、非 root 配置及目标进程命名空间支持"
			}
		}
	}
}

func (s *DebugSessionService) persistDebugState(ctx context.Context, session *model.DebugSession) {
	_ = s.db.WithContext(ctx).Model(&model.DebugSession{}).Where("id = ? AND closed_at IS NULL", session.ID).Updates(map[string]interface{}{"status": session.Status, "reason": session.Reason}).Error
}
func (s *DebugSessionService) updateDebugStatus(ctx context.Context, session *model.DebugSession, status, reason string) {
	session.Status, session.Reason = status, reason
	s.persistDebugState(ctx, session)
}

func (s *DebugSessionService) Close(ctx context.Context, actor, cluster uint, id string) (*DebugSessionView, error) {
	session, err := s.load(ctx, actor, cluster, id)
	if err != nil {
		return nil, err
	}
	if _, err := s.resolveClient(ctx, cluster, actor); err != nil {
		return nil, err
	}
	now := time.Now().UTC()
	session.ClosedAt = &now
	session.Status, session.Reason = "Closed", "会话访问已关闭；不会删除业务 Pod、终止已有进程或删除临时容器记录"
	if err := s.db.WithContext(ctx).Model(&model.DebugSession{}).Where("id = ? AND actor_id = ?", id, actor).Updates(map[string]interface{}{"closed_at": now, "status": session.Status, "reason": session.Reason}).Error; err != nil {
		return nil, ErrDebugConflict
	}
	return debugSessionView(session), nil
}

func (s *DebugSessionService) AuthorizeTerminal(ctx context.Context, actor, cluster uint, id, namespace, podName, podUID, container string) (*DebugSessionView, error) {
	view, err := s.Get(ctx, actor, cluster, id)
	if err != nil {
		return nil, err
	}
	if view.Namespace != namespace || view.PodName != podName || view.PodUID != podUID || view.ContainerName != container {
		return nil, ErrDebugConflict
	}
	if view.Status != "Running" {
		return nil, ErrDebugClosed
	}
	configuration, err := DebugImages()
	if err != nil || !configuration.Enabled {
		return nil, ErrDebugDisabled
	}
	approved := false
	for _, image := range configuration.Items {
		if image.Image == view.Image {
			approved = true
		}
	}
	if !approved {
		return nil, ErrDebugUnsupported
	}
	return view, nil
}

func (s *DebugSessionService) RecordTerminal(ctx context.Context, actor uint, id string, terminalID uint) error {
	return s.db.WithContext(ctx).Model(&model.DebugSession{}).Where("id = ? AND actor_id = ?", id, actor).Update("terminal_session_id", terminalID).Error
}
