package server

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"strconv"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/gorilla/websocket"
	"github.com/ydcloud-dy/opshub/plugins/kubernetes/model"
	"github.com/ydcloud-dy/opshub/plugins/kubernetes/service"
	corev1 "k8s.io/api/core/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/types"
	"k8s.io/client-go/kubernetes"
	"k8s.io/client-go/rest"
	"k8s.io/client-go/tools/remotecommand"
)

const nodeShellManagedLabel = "opshub.ydcloud-dy.com/managed-by"
const nodeShellPurposeLabel = "opshub.ydcloud-dy.com/purpose"

// A privileged node shell is a cluster operation. A RoleBinding allowing Pod
// creation and exec in default must never authorize this entry point.
func authorizeNodeShellClient(ctx context.Context, client kubernetes.Interface, nodeName string, expectedUID types.UID) (*corev1.Node, error) {
	for _, check := range []struct{ verb, resource, name string }{
		{"get", "nodes", nodeName}, {"create", "pods", ""}, {"create", "pods/exec", ""},
	} {
		allowed, err := service.UserCanResource(ctx, client, check.verb, "", check.resource, "", check.name)
		if err != nil {
			return nil, err
		}
		if !allowed {
			return nil, service.ErrClusterAccessDenied
		}
	}
	node, err := client.CoreV1().Nodes().Get(ctx, nodeName, metav1.GetOptions{})
	if err != nil {
		return nil, err
	}
	if node.UID == "" || node.DeletionTimestamp != nil || (expectedUID != "" && node.UID != expectedUID) {
		return nil, errors.New("目标节点已变化或正在删除")
	}
	return node, nil
}

func (h *ResourceHandler) nodeShellTarget(ctx context.Context, clusterID, actor uint, nodeName string, expectedUID types.UID) (*kubernetes.Clientset, *rest.Config, *corev1.Node, error) {
	config, err := h.clusterService.GetRESTConfigForUser(ctx, clusterID, actor)
	if err != nil {
		return nil, nil, nil, err
	}
	client, err := kubernetes.NewForConfig(config)
	if err != nil {
		return nil, nil, nil, err
	}
	node, err := authorizeNodeShellClient(ctx, client, nodeName, expectedUID)
	if err != nil {
		return nil, nil, nil, err
	}
	return client, config, node, nil
}

func newNodeShellPod(nodeName string) *corev1.Pod {
	privileged, automount := true, false
	lifetime := int64(3600)
	return &corev1.Pod{
		ObjectMeta: metav1.ObjectMeta{GenerateName: "opshub-node-shell-", Namespace: "default", Labels: map[string]string{
			"app": "opshub-debug", "created-by": "opshub", nodeShellManagedLabel: "opshub", nodeShellPurposeLabel: "node-shell",
		}},
		Spec: corev1.PodSpec{NodeName: nodeName, HostPID: true, HostNetwork: true, RestartPolicy: corev1.RestartPolicyNever,
			AutomountServiceAccountToken: &automount, ActiveDeadlineSeconds: &lifetime,
			Containers:  []corev1.Container{{Name: "debug", Image: "swr.cn-north-4.myhuaweicloud.com/ddn-k8s/docker.io/nicolaka/netshoot:latest", Command: []string{"/bin/bash"}, Args: []string{"-c", "sleep 3600"}, Stdin: true, TTY: true, SecurityContext: &corev1.SecurityContext{Privileged: &privileged}}},
			Tolerations: []corev1.Toleration{{Operator: corev1.TolerationOpExists}},
		},
	}
}

func verifyNodeShellPod(expected, current *corev1.Pod) error {
	if expected == nil || current == nil || expected.UID == "" || current.UID != expected.UID || current.Name != expected.Name || current.Namespace != expected.Namespace || current.Spec.NodeName != expected.Spec.NodeName || current.Labels[nodeShellManagedLabel] != "opshub" || current.Labels[nodeShellPurposeLabel] != "node-shell" {
		return errors.New("节点调试 Pod 身份不匹配")
	}
	return nil
}

// Cleanup is narrowly privileged so revoking the actor does not leave a
// privileged Pod behind. It may only delete this operation's exact Pod UID.
func cleanupNodeShellPod(ctx context.Context, cleanupClient kubernetes.Interface, created *corev1.Pod) error {
	if created == nil || created.UID == "" || created.Namespace != "default" || created.Labels[nodeShellManagedLabel] != "opshub" || created.Labels[nodeShellPurposeLabel] != "node-shell" {
		return errors.New("节点调试 Pod 清理身份无效")
	}
	current, err := cleanupClient.CoreV1().Pods(created.Namespace).Get(ctx, created.Name, metav1.GetOptions{})
	if apierrors.IsNotFound(err) {
		return nil
	}
	if err != nil {
		return err
	}
	if err := verifyNodeShellPod(created, current); err != nil {
		return err
	}
	uid, version := current.UID, current.ResourceVersion
	grace := int64(0)
	err = cleanupClient.CoreV1().Pods(created.Namespace).Delete(ctx, created.Name, metav1.DeleteOptions{GracePeriodSeconds: &grace, Preconditions: &metav1.Preconditions{UID: &uid, ResourceVersion: &version}})
	if apierrors.IsNotFound(err) {
		return nil
	}
	return err
}

// NodeShellWebSocket creates and executes its temporary Pod using the actor's
// identity. The internal identity is used only for the UID-guarded cleanup.
func (h *ResourceHandler) NodeShellWebSocket(c *gin.Context) {
	nodeName := c.Param("nodeName")
	clusterID, err := strconv.ParseUint(c.Query("clusterId"), 10, 32)
	if nodeName == "" || err != nil || clusterID == 0 {
		c.JSON(400, gin.H{"code": 400, "message": "节点名称或集群 ID 无效"})
		return
	}
	actor, ok := GetCurrentUserID(c)
	if !ok {
		return
	}
	validateActor, ok := h.terminalSessionCheck(c, actor)
	if !ok {
		return
	}
	authorizeCtx, cancelAuthorize := context.WithTimeout(c.Request.Context(), 15*time.Second)
	client, config, node, err := h.nodeShellTarget(authorizeCtx, uint(clusterID), actor, nodeName, "")
	if err != nil {
		cancelAuthorize()
		// Do not upgrade a denied HTTP request into a terminal connection.
		c.JSON(http.StatusForbidden, gin.H{"code": 403, "message": "节点终端要求当前集群的全局 Pod 创建、exec 和目标节点读取权限"})
		return
	}
	cleanupClient, err := h.clusterService.GetCachedClientset(authorizeCtx, uint(clusterID))
	cancelAuthorize()
	if err != nil {
		c.JSON(503, gin.H{"code": 503, "message": "无法准备节点调试 Pod 清理连接，请稍后重试"})
		return
	}
	conn, err := upgrader.Upgrade(c.Writer, c.Request, nil)
	if err != nil {
		return
	}
	defer conn.Close()
	ctx, cancel := context.WithCancel(c.Request.Context())
	defer cancel()
	var created *corev1.Pod
	defer func() {
		if created == nil {
			return
		}
		cleanupCtx, cancelCleanup := context.WithTimeout(context.Background(), 15*time.Second)
		defer cancelCleanup()
		if err := cleanupNodeShellPod(cleanupCtx, cleanupClient, created); err != nil {
			_ = c.Error(fmt.Errorf("节点调试 Pod %s/%s 清理失败: %w", created.Namespace, created.Name, err))
		}
	}()
	session := model.TerminalSession{
		ClusterID: uint(clusterID), TargetType: model.TerminalTargetNode, NodeName: nodeName,
		ContainerName: "debug", UserID: actor, Username: c.GetString("username"),
	}
	recordCtx, cancelRecord := context.WithTimeout(ctx, 5*time.Second)
	recorder, err := h.startNodeShellRecording(recordCtx, &session,
		int(parseTerminalDimension(c.Query("cols"), 120)), int(parseTerminalDimension(c.Query("rows"), 30)))
	cancelRecord()
	if err != nil {
		_ = conn.WriteMessage(websocket.TextMessage, []byte("终端录制不可用，无法启动节点终端\r\n"))
		return
	}
	session.Status = model.SessionStatusFailed
	defer func() {
		if err := h.finishNodeShellRecording(&session, recorder); err != nil {
			_ = c.Error(fmt.Errorf("节点终端录制 %d 保存失败: %w", session.ID, err))
		}
	}()
	createCtx, cancelCreate := context.WithTimeout(ctx, 15*time.Second)
	defer cancelCreate()
	if err := validateActor(createCtx); err != nil {
		_ = conn.WriteMessage(websocket.TextMessage, []byte("登录会话已失效\r\n"))
		return
	}
	created, err = client.CoreV1().Pods("default").Create(createCtx, newNodeShellPod(nodeName), metav1.CreateOptions{})
	cancelCreate()
	if err != nil {
		created = nil
		_ = conn.WriteMessage(websocket.TextMessage, []byte("创建节点调试 Pod 失败，请检查集群权限和准入策略\r\n"))
		return
	}
	session.Namespace, session.PodName = created.Namespace, created.Name
	if err := verifyNodeShellPod(created, created); err != nil || created.Spec.NodeName != nodeName {
		_ = conn.WriteMessage(websocket.TextMessage, []byte("节点调试 Pod 身份无效\r\n"))
		return
	}

	input := make(chan []byte, 256)
	reader := &terminalInputReader{ctx: ctx, data: input}
	readDone := make(chan struct{})
	go func() {
		defer close(readDone)
		defer close(input)
		defer cancel()
		for {
			_, data, err := conn.ReadMessage()
			if err != nil {
				return
			}
			select {
			case input <- data:
			case <-ctx.Done():
				return
			}
		}
	}()
	// Always unblock the WebSocket reader before waiting for it to exit.
	defer func() { cancel(); _ = conn.Close(); <-readDone }()
	recheck := func(checkCtx context.Context) error {
		if err := validateActor(checkCtx); err != nil {
			return err
		}
		freshClient, _, _, err := h.nodeShellTarget(checkCtx, uint(clusterID), actor, nodeName, node.UID)
		if err != nil {
			return err
		}
		current, err := freshClient.CoreV1().Pods(created.Namespace).Get(checkCtx, created.Name, metav1.GetOptions{})
		if err != nil {
			return err
		}
		return verifyNodeShellPod(created, current)
	}
	go monitorTerminalAccess(ctx, recheck, func() { cancel(); _ = conn.Close() })
	_ = conn.WriteMessage(websocket.TextMessage, []byte("节点调试 Pod 已创建，正在等待启动...\r\n"))
	readyCtx, cancelReady := context.WithTimeout(ctx, 30*time.Second)
	err = h.waitForPodReady(readyCtx, client, created.Namespace, created.Name, conn)
	cancelReady()
	if err != nil {
		_ = conn.WriteMessage(websocket.TextMessage, []byte("节点调试 Pod 未能启动，连接已关闭\r\n"))
		return
	}
	finalReviewCtx, cancelFinalReview := context.WithTimeout(ctx, 5*time.Second)
	err = recheck(finalReviewCtx)
	cancelFinalReview()
	if err != nil {
		_ = conn.WriteMessage(websocket.TextMessage, []byte("节点权限或身份已变化，连接已关闭\r\n"))
		return
	}

	execURL := client.CoreV1().RESTClient().Post().Resource("pods").Namespace(created.Namespace).Name(created.Name).SubResource("exec").
		Param("container", "debug").Param("stdin", "true").Param("stdout", "true").Param("stderr", "true").Param("tty", "true").URL()
	query := execURL.Query()
	query.Add("command", "/bin/bash")
	query.Add("command", "-c")
	query.Add("command", "nsenter -t 1 -m -u -i -n -p -- /bin/bash || /bin/bash")
	execURL.RawQuery = query.Encode()
	executor, err := remotecommand.NewSPDYExecutor(config, "POST", execURL)
	if err != nil {
		_ = conn.WriteMessage(websocket.TextMessage, []byte("创建节点终端连接失败\r\n"))
		return
	}
	_ = conn.WriteMessage(websocket.TextMessage, []byte("已连接到节点 "+nodeName+"\r\n\r\n"))
	// The PTY output includes echoed commands. Raw keystrokes could expose
	// passwords typed in prompts that intentionally disable terminal echo.
	writer := &terminalOutputWriter{conn: conn, recorder: recorder, onRecordingFailed: func() {
		cancel()
		_ = conn.Close()
	}}
	err = executor.StreamWithContext(ctx, remotecommand.StreamOptions{Stdin: reader, Stdout: writer, Stderr: writer, Tty: true})
	if recordErr := writer.recordingError(); recordErr != nil {
		_ = c.Error(fmt.Errorf("节点终端录制 %d 写入失败: %w", session.ID, recordErr))
	} else if err == nil || errors.Is(err, context.Canceled) {
		session.Status = model.SessionStatusCompleted
	}
	if err != nil && ctx.Err() == nil {
		_ = conn.WriteMessage(websocket.TextMessage, []byte("节点终端已结束\r\n"))
	}
}
