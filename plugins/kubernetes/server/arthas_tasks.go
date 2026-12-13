package server

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/gin-gonic/gin"
	rbacservice "github.com/ydcloud-dy/opshub/internal/service/rbac"
	"github.com/ydcloud-dy/opshub/plugins/kubernetes/service"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/client-go/kubernetes"
	"k8s.io/client-go/tools/remotecommand"
)

type arthasTaskSpec struct {
	Kind          string   `json:"kind"`
	ClassPattern  string   `json:"classPattern"`
	MethodPattern string   `json:"methodPattern"`
	Condition     string   `json:"condition"`
	Expression    string   `json:"expression"`
	WatchPoints   []string `json:"watchPoints"`
	MaxCount      int      `json:"maxCount"`
	ExpandLevel   int      `json:"expandLevel"`
	SizeLimit     bool     `json:"sizeLimit"`
	SkipJDKMethod bool     `json:"skipJDKMethod"`
	Interval      int      `json:"interval"`
	MaxCycles     int      `json:"maxCycles"`
}
type arthasTarget struct {
	Cluster                                uint
	User                                   uint
	Namespace, Pod, Container, PID, PodUID string
}
type arthasTaskEvent struct {
	Type    string `json:"type"`
	Content string `json:"content,omitempty"`
	Code    string `json:"code,omitempty"`
	TaskID  string `json:"taskId,omitempty"`
}
type arthasTask struct {
	owner    uint
	stop     chan struct{}
	done     chan struct{}
	once     sync.Once
	mu       sync.Mutex
	terminal string
}

func (t *arthasTask) requestStop()         { t.once.Do(func() { close(t.stop) }) }
func (t *arthasTask) finish(status string) { t.mu.Lock(); t.terminal = status; t.mu.Unlock() }

var taskIDPattern = regexp.MustCompile(`^[a-zA-Z0-9_-]{16,80}$`)
var arthasClassPattern = regexp.MustCompile(`^[a-zA-Z0-9_.$*?]{4,240}$`)
var arthasMethodPattern = regexp.MustCompile(`^[a-zA-Z0-9_$*?<>]{1,160}$`)

func arthasExpression(value string) (string, error) {
	if len(value) > 2048 || strings.ContainsAny(value, "\r\n\x00;") {
		return "", fmt.Errorf("表达式过长或包含不支持的控制字符")
	}
	return `"` + strings.NewReplacer(`\`, `\\`, `"`, `\"`).Replace(value) + `"`, nil
}
func buildArthasTaskCommand(s arthasTaskSpec) (string, error) {
	if !arthasClassPattern.MatchString(s.ClassPattern) || strings.Trim(s.ClassPattern, "*?") == "" || !arthasMethodPattern.MatchString(s.MethodPattern) {
		return "", fmt.Errorf("请输入有效的类名和方法名")
	}
	if s.MaxCount < 1 || s.MaxCount > 100 {
		return "", fmt.Errorf("执行次数须为 1–100")
	}
	cond, e := arthasExpression(s.Condition)
	if e != nil {
		return "", e
	}
	cmd := s.Kind + " " + s.ClassPattern + " " + s.MethodPattern
	switch s.Kind {
	case "trace":
		if s.Condition != "" {
			cmd += " " + cond
		}
		cmd += fmt.Sprintf(" -n %d -m 1 --skipJDKMethod %t", s.MaxCount, s.SkipJDKMethod)
	case "watch":
		expr := s.Expression
		if expr == "" {
			expr = "{params,returnObj,throwExp}"
		}
		quoted, e := arthasExpression(expr)
		if e != nil {
			return "", e
		}
		cmd += " " + quoted
		if s.Condition != "" {
			cmd += " " + cond
		}
		if s.ExpandLevel < 1 || s.ExpandLevel > 4 || len(s.WatchPoints) == 0 {
			return "", fmt.Errorf("展开层级须为 1–4，并至少选择一个监测点")
		}
		for _, p := range s.WatchPoints {
			if p != "-b" && p != "-s" && p != "-e" && p != "-f" {
				return "", fmt.Errorf("监测点无效")
			}
			cmd += " " + p
		}
		size := 1048576
		if s.SizeLimit {
			size = 65536
		}
		cmd += fmt.Sprintf(" -n %d -m 1 -x %d -M %d", s.MaxCount, s.ExpandLevel, size)
	case "monitor":
		if s.Interval < 1 || s.Interval > 60 || s.MaxCycles < 1 || s.MaxCycles > 100 {
			return "", fmt.Errorf("统计周期须为 1–60 秒，周期数须为 1–100")
		}
		if s.Condition != "" {
			cmd += " " + cond
		}
		cmd += fmt.Sprintf(" -c %d -n %d -m 1", s.Interval, s.MaxCycles)
	default:
		return "", fmt.Errorf("不支持的诊断类型")
	}
	return cmd, nil
}
func (h *ArthasHandler) registerTask(id string, user uint) (*arthasTask, error) {
	if !taskIDPattern.MatchString(id) {
		return nil, fmt.Errorf("任务标识无效")
	}
	t := &arthasTask{owner: user, stop: make(chan struct{}), done: make(chan struct{})}
	_, loaded := h.tasks.LoadOrStore(id, t)
	if loaded {
		return nil, fmt.Errorf("任务标识已使用，请重新发起")
	}
	return t, nil
}
func (h *ArthasHandler) releaseTask(id string, t *arthasTask) {
	close(t.done)
	time.AfterFunc(time.Minute, func() { h.tasks.CompareAndDelete(id, t) })
}
func (h *ArthasHandler) StopArthasTask(c *gin.Context) {
	user, ok := c.Get("user_id")
	if !ok {
		c.JSON(401, gin.H{"code": 401, "message": "未授权"})
		return
	}
	v, ok := h.tasks.Load(c.Param("taskId"))
	if !ok {
		c.JSON(404, gin.H{"code": 404, "message": "任务已结束或尚未启动"})
		return
	}
	t := v.(*arthasTask)
	if t.owner != user.(uint) {
		c.JSON(403, gin.H{"code": 403, "message": "无权停止此任务"})
		return
	}
	t.requestStop()
	select {
	case <-t.done:
		c.JSON(200, gin.H{"code": 0, "data": gin.H{"stopped": true}})
	case <-time.After(12 * time.Second):
		c.JSON(504, gin.H{"code": 504, "message": "停止确认超时，请查看原任务状态"})
	}
}
func readArthasTarget(c *gin.Context) (arthasTarget, error) {
	var t arthasTarget
	user, ok := c.Get("user_id")
	if !ok {
		return t, fmt.Errorf("未授权")
	}
	cid, e := strconv.ParseUint(c.Query("clusterId"), 10, 32)
	t = arthasTarget{Cluster: uint(cid), User: user.(uint), Namespace: c.Query("namespace"), Pod: c.Query("pod"), Container: c.Query("container"), PID: c.Query("processId"), PodUID: c.Query("podUid")}
	if e != nil || cid == 0 || t.Namespace == "" || t.Pod == "" || t.Container == "" || t.PID == "" || !validArthasPID(t.PID) {
		return t, fmt.Errorf("请选择有效的集群、容器和 Java 进程")
	}
	return t, nil
}

// Checks /proc and cgroup without starting another JVM. Stops bypass this
// admission check and use the command session already owned by the task.
func arthasTaskPreflight(pid string) string {
	return strings.ReplaceAll(arthasTargetScript(pid), "echo 'process_missing=1'; exit 0", "echo '[ERROR] 目标 Java 进程已退出或不匹配' >&2; exit 1") + `
set -eu
[ "$(uname -m)" = "x86_64" ] || { echo "[ERROR] 命令客户端暂不支持此架构" >&2; exit 1; }
[ "$(awk '/^Uid:/ {print $2}' "/proc/$TARGET_PID/status")" = "$(id -u)" ] || { echo '[ERROR] 诊断身份与目标进程不一致' >&2; exit 1; }
limit=0; used=0; inactive=0
if [ -r /sys/fs/cgroup/memory.max ]; then
 read -r limit < /sys/fs/cgroup/memory.max; read -r used < /sys/fs/cgroup/memory.current
 inactive=$(awk '$1=="inactive_file" {print $2}' /sys/fs/cgroup/memory.stat)
elif [ -r /sys/fs/cgroup/memory/memory.limit_in_bytes ]; then
 read -r limit < /sys/fs/cgroup/memory/memory.limit_in_bytes; read -r used < /sys/fs/cgroup/memory/memory.usage_in_bytes
 inactive=$(awk '$1=="total_inactive_file" {print $2}' /sys/fs/cgroup/memory/memory.stat)
fi
case "$limit:$used" in *[!0-9:]*|:|*:) ;; *)
 ws=$used
 case "$inactive" in ''|*[!0-9]*) ;; *) if [ "$inactive" -gt 0 ] && [ "$inactive" -lt "$used" ]; then ws=$((used-inactive)); fi ;; esac
 if [ "$limit" -gt 0 ] && [ "$limit" -lt 1152921504606846976 ] && [ $((limit-ws)) -lt 201326592 ]; then echo '[ERROR] 容器可用内存不足 192 MiB，已阻止新诊断任务；可继续停止已有任务' >&2; exit 1; fi ;;
esac
echo 'admitted=1'
`
}
func (h *ArthasHandler) commandClient() (string, string, error) {
	dir := h.toolkitDirectory
	if dir == "" {
		dir = os.Getenv("OPSHUB_JAVA17_DIAGNOSTICS_DIR")
	}
	if dir == "" {
		dir = "/app/diagnostic-bundles"
	}
	path := filepath.Join(dir, "arthas-client-linux-amd64")
	want, e := os.ReadFile(path + ".sha256")
	if e != nil {
		return "", "", fmt.Errorf("平台命令客户端未配置")
	}
	f, e := os.Open(path)
	if e != nil {
		return "", "", fmt.Errorf("平台命令客户端不可读")
	}
	defer f.Close()
	sum := sha256.New()
	n, e := io.Copy(sum, f)
	digest := hex.EncodeToString(sum.Sum(nil))
	if e != nil || n < 1 || n > 16<<20 || len(strings.Fields(string(want))) != 1 || strings.TrimSpace(string(want)) != digest {
		return "", "", fmt.Errorf("平台命令客户端校验失败")
	}
	return path, digest, nil
}
func clientDestination(digest string) string {
	return `"/tmp/.opshub-arthas-client-$(id -u)/` + digest[:16] + `/client"`
}
func clientInstallScript(digest string) string {
	return `set -eu
umask 077
ROOT="/tmp/.opshub-arthas-client-$(id -u)"
[ ! -L "$ROOT" ] || exit 1
mkdir -p "$ROOT"
[ "$(stat -c %u "$ROOT")" = "$(id -u)" ] || exit 1
chmod 700 "$ROOT"
DEST="${ROOT}/` + digest[:16] + `"
[ ! -L "$DEST" ] || exit 1
mkdir -p "$DEST"; chmod 700 "$DEST"
TMP=$(mktemp "$DEST/.client.XXXXXXXX")
trap 'rm -f "$TMP"' EXIT HUP INT TERM
cat > "$TMP"
echo '` + digest + `  '"$TMP" | sha256sum -c - >/dev/null
chmod 700 "$TMP"; mv -f "$TMP" "$DEST/client"
`
}
func (h *ArthasHandler) prepareArthasTask(ctx context.Context, t arthasTarget) (string, error) {
	client, e := h.clusterService.GetClientsetForUser(ctx, t.Cluster, t.User)
	if e != nil {
		return "", fmt.Errorf("无法访问所选集群")
	}
	pod, e := client.CoreV1().Pods(t.Namespace).Get(ctx, t.Pod, metav1.GetOptions{})
	if e != nil || (t.PodUID != "" && string(pod.UID) != t.PodUID) {
		return "", fmt.Errorf("所选 Pod 已变化，请重新选择")
	}
	found := false
	for _, c := range pod.Spec.Containers {
		if c.Name == t.Container {
			found = true
		}
	}
	if !found {
		return "", fmt.Errorf("所选容器不可用")
	}
	output, e := h.execCommand(ctx, t.Cluster, t.User, t.Namespace, t.Pod, t.Container, []string{"sh", "-c", arthasTaskPreflight(t.PID)})
	if e != nil {
		return "", arthasReadableError(output + e.Error())
	}
	local, digest, e := h.commandClient()
	if e != nil {
		return "", e
	}
	dest := clientDestination(digest)
	check := `if [ -f ` + dest + ` ] && [ ! -L ` + dest + ` ] && [ "$(sha256sum ` + dest + ` | cut -d' ' -f1)" = '` + digest + `' ]; then echo 'ready=1'; fi`
	output, e = h.execCommand(ctx, t.Cluster, t.User, t.Namespace, t.Pod, t.Container, []string{"sh", "-c", check})
	if e != nil {
		return "", fmt.Errorf("检查命令客户端失败")
	}
	if !strings.Contains(output, "ready=1") {
		f, e := os.Open(local)
		if e != nil {
			return "", e
		}
		defer f.Close()
		if _, e = h.execCommandInput(ctx, t.Cluster, t.User, t.Namespace, t.Pod, t.Container, []string{"sh", "-c", clientInstallScript(digest)}, f); e != nil {
			return "", fmt.Errorf("准备命令客户端失败，请检查临时目录与校验工具")
		}
	}
	current, e := client.CoreV1().Pods(t.Namespace).Get(ctx, t.Pod, metav1.GetOptions{})
	if e != nil || current.UID != pod.UID {
		return "", fmt.Errorf("诊断准备期间 Pod 已变化，请重新选择")
	}
	return dest, nil
}
func arthasReadableError(raw string) error {
	clean := arthasANSISequence.ReplaceAllString(raw, "")
	if strings.Contains(clean, "Affect(class count: 0") || strings.Contains(clean, "No class or method is affected") {
		return fmt.Errorf("未匹配到类或方法，请确认完整类名、方法名和类加载状态")
	}
	if strings.Contains(clean, "watch failed") {
		return fmt.Errorf("方法监测表达式或条件无效，请核对属性名和 OGNL 表达式")
	}
	for _, key := range []string{"容器可用内存不足", "目标 Java 进程", "诊断身份", "No access to perf events", "Perf events unavailable", "requires a value", "Object size exceeds", "已有采样任务", "未匹配", "平台命令客户端", "命令客户端暂不支持", "Arthas 连接", "Arthas 会话", "读取 Arthas", "停止确认失败", "未生成", "等待前一个", "Pod 已变化", "所选容器", "检查命令客户端", "准备命令客户端", "未确认开始", "采样目录", "采样结果", "目标 JVM", "诊断输出", "诊断连接结束"} {
		if p := strings.Index(clean, key); p >= 0 {
			s := strings.TrimSpace(strings.SplitN(clean[p:], "\n", 2)[0])
			if strings.Contains(s, "perf events") {
				s = "CPU 采样事件不可用或权限不足，请选择 Wall Clock 采样或由管理员核对 perf 权限"
			}
			if len(s) > 400 {
				s = s[:400]
			}
			return fmt.Errorf("%s", s)
		}
	}
	return fmt.Errorf("诊断执行失败，请检查 Pod 状态、进程身份和命令参数")
}

type arthasJSONWriter struct {
	mu     sync.Mutex
	buffer []byte
	emit   func(arthasTaskEvent)
}

func (w *arthasJSONWriter) Write(p []byte) (int, error) {
	w.mu.Lock()
	defer w.mu.Unlock()
	w.buffer = append(w.buffer, p...)
	if len(w.buffer) > 32<<20 {
		return 0, fmt.Errorf("诊断输出超过上限")
	}
	for {
		index := bytes.IndexByte(w.buffer, '\n')
		if index < 0 {
			break
		}
		line := w.buffer[:index]
		var ev arthasTaskEvent
		if json.Unmarshal(line, &ev) == nil && ev.Type != "" {
			w.emit(ev)
		}
		w.buffer = w.buffer[index+1:]
	}
	return len(p), nil
}
func (h *ArthasHandler) streamArthasClient(ctx context.Context, t arthasTarget, command []string, input io.Reader, out io.Writer) error {
	cfg, e := h.clusterService.GetRESTConfigForUser(ctx, t.Cluster, t.User)
	if e != nil {
		return e
	}
	base, e := url.Parse(cfg.Host)
	if e != nil {
		return e
	}
	q := url.Values{"container": {t.Container}, "stdin": {"true"}, "stdout": {"true"}, "stderr": {"true"}, "tty": {"false"}}
	for _, s := range command {
		q.Add("command", s)
	}
	u := &url.URL{Scheme: base.Scheme, Host: base.Host, Path: fmt.Sprintf("/api/v1/namespaces/%s/pods/%s/exec", t.Namespace, t.Pod), RawQuery: q.Encode()}
	executor, e := remotecommand.NewSPDYExecutor(cfg, "POST", u)
	if e != nil {
		return e
	}
	var stderr bytes.Buffer
	return executor.StreamWithContext(ctx, remotecommand.StreamOptions{Stdin: input, Stdout: out, Stderr: &stderr})
}
func (h *ArthasHandler) runArthasTask(requestCtx context.Context, t arthasTarget, id string, task *arthasTask, args []string, emit func(arthasTaskEvent)) {
	h.runArthasTaskUsing(requestCtx, t, id, task, args, emit, h)
}

// The task runtime separates Kubernetes transport from task lifetime. Both the
// real exec stream and integration fixtures use this same cancellation path.
type arthasTaskRuntime interface {
	prepareArthasTask(context.Context, arthasTarget) (string, error)
	streamArthasClient(context.Context, arthasTarget, []string, io.Reader, io.Writer) error
}

func (h *ArthasHandler) runArthasTaskUsing(requestCtx context.Context, t arthasTarget, id string, task *arthasTask, args []string, emit func(arthasTaskEvent), runtime arthasTaskRuntime) {
	defer h.releaseTask(id, task)
	var stdinWriter *io.PipeWriter
	send := func(ev arthasTaskEvent) {
		ev.TaskID = id
		if ev.Type == "failed" {
			ev.Content = arthasReadableError(ev.Content).Error()
		}
		if ev.Type == "completed" || ev.Type == "failed" || ev.Type == "stopped" {
			task.finish(ev.Type)
			if stdinWriter != nil {
				_ = stdinWriter.Close()
			}
		}
		emit(ev)
	}
	setupCtx, cancel := context.WithTimeout(requestCtx, 25*time.Second)
	defer cancel()
	go func() {
		select {
		case <-task.stop:
			cancel()
		case <-setupCtx.Done():
		}
	}()
	unlock, e := h.diagnosticLock(setupCtx, t.Cluster, t.Namespace, t.Pod, t.Container)
	if e != nil {
		select {
		case <-task.stop:
			send(arthasTaskEvent{Type: "stopped", Content: "诊断启动已取消"})
		default:
			send(arthasTaskEvent{Type: "failed", Content: "等待前一个诊断任务结束超时"})
		}
		return
	}
	defer unlock()
	lockedSetupCtx := context.WithValue(setupCtx, javaDiagnosticLockHeld{}, true)
	dest, e := runtime.prepareArthasTask(lockedSetupCtx, t)
	if e != nil {
		select {
		case <-task.stop:
			send(arthasTaskEvent{Type: "stopped", Content: "诊断启动已取消"})
		default:
			send(arthasTaskEvent{Type: "failed", Content: e.Error()})
		}
		return
	}
	select {
	case <-task.stop:
		send(arthasTaskEvent{Type: "stopped", Content: "诊断启动已取消"})
		return
	default:
	}
	transport, cancelTransport := context.WithTimeout(context.WithoutCancel(requestCtx), 210*time.Second)
	defer cancelTransport()
	reader, writer := io.Pipe()
	stdinWriter = writer
	defer reader.Close()
	defer writer.Close()
	finished := make(chan struct{})
	defer close(finished)
	go func() {
		select {
		case <-task.stop:
		case <-requestCtx.Done():
			cancelTransport()
		case <-finished:
			return
		}
		_, _ = io.WriteString(writer, "{\"type\":\"stop\"}\n")
	}()
	pid, _ := strconv.Atoi(t.PID)
	allArgs := []string{"--pid", t.PID, "--port", strconv.Itoa(3658 + pid%100)}
	allArgs = append(allArgs, args...)
	script := "exec " + dest
	for _, a := range allArgs {
		script += " " + arthasShellQuote(a)
	}
	out := &arthasJSONWriter{emit: send}
	e = runtime.streamArthasClient(transport, t, []string{"sh", "-c", script}, reader, out)
	task.mu.Lock()
	terminal := task.terminal
	task.mu.Unlock()
	if terminal == "" {
		if e != nil {
			send(arthasTaskEvent{Type: "failed", Content: e.Error()})
		} else {
			send(arthasTaskEvent{Type: "failed", Content: "诊断连接结束，但未收到任务完成确认"})
		}
	}
}

func (h *ArthasHandler) checkArthasPodExecAccess(ctx context.Context, t arthasTarget) error {
	cfg, err := h.clusterService.GetRESTConfigForUser(ctx, t.Cluster, t.User)
	if err != nil {
		return err
	}
	client, err := kubernetes.NewForConfig(cfg)
	if err != nil {
		return err
	}
	allowed, err := service.UserCanResource(ctx, client, "create", "", "pods/exec", t.Namespace, t.Pod)
	if err != nil {
		return err
	}
	if !allowed {
		return fmt.Errorf("缺少 Pod 执行诊断权限")
	}
	return nil
}

func (h *ArthasHandler) arthasTaskWebSocket(c *gin.Context) {
	t, e := readArthasTarget(c)
	if e != nil {
		c.JSON(400, gin.H{"code": 400, "message": e.Error()})
		return
	}
	var validateActor func(context.Context) error
	if h.validateTerminalSession != nil {
		claims := rbacservice.GetSessionClaims(c)
		if claims == nil || t.User == 0 || claims.UserID != t.User {
			c.JSON(401, gin.H{"code": 401, "message": "登录会话无效"})
			return
		}
		session := *claims
		validateActor = func(ctx context.Context) error { return h.validateTerminalSession(ctx, &session) }
		initialCtx, cancelInitial := context.WithTimeout(c.Request.Context(), 5*time.Second)
		err := validateActor(initialCtx)
		cancelInitial()
		if err != nil {
			c.JSON(401, gin.H{"code": 401, "message": "登录会话已失效"})
			return
		}
	}
	if e = h.checkArthasPodExecAccess(c.Request.Context(), t); e != nil {
		c.JSON(403, gin.H{"code": 403, "message": "无法访问所选集群或目标 Pod"})
		return
	}
	id := c.Query("taskId")
	task, e := h.registerTask(id, t.User)
	if e != nil {
		c.JSON(400, gin.H{"code": 400, "message": e.Error()})
		return
	}
	conn, e := upgrader.Upgrade(c.Writer, c.Request, nil)
	if e != nil {
		h.tasks.Delete(id)
		return
	}
	defer conn.Close()
	conn.SetReadLimit(16384)
	var writeMu sync.Mutex
	send := func(ev arthasTaskEvent) {
		writeMu.Lock()
		defer writeMu.Unlock()
		_ = conn.SetWriteDeadline(time.Now().Add(5 * time.Second))
		_ = conn.WriteJSON(ev)
	}
	ctx, cancel := context.WithTimeout(c.Request.Context(), 205*time.Second)
	defer cancel()
	recheck := func(reviewCtx context.Context) error {
		if validateActor != nil {
			if err := validateActor(reviewCtx); err != nil {
				return err
			}
		}
		return h.checkArthasPodExecAccess(reviewCtx, t)
	}
	go monitorTerminalAccess(ctx, recheck, func() {
		task.requestStop()
		cancel()
		_ = conn.Close()
	})
	initial := make(chan arthasTaskSpec, 1)
	go func() {
		for {
			var msg struct {
				Type string         `json:"type"`
				Spec arthasTaskSpec `json:"spec"`
			}
			if conn.ReadJSON(&msg) != nil {
				task.requestStop()
				return
			}
			if msg.Type == "stop" {
				task.requestStop()
				return
			}
			if msg.Type == "command" {
				select {
				case initial <- msg.Spec:
				default:
				}
			}
		}
	}()
	var spec arthasTaskSpec
	select {
	case spec = <-initial:
	case <-task.stop:
		send(arthasTaskEvent{Type: "stopped", Content: "诊断启动已取消", TaskID: id})
		h.releaseTask(id, task)
		return
	case <-ctx.Done():
		h.releaseTask(id, task)
		return
	}
	command, e := buildArthasTaskCommand(spec)
	if e != nil {
		send(arthasTaskEvent{Type: "failed", Content: e.Error(), TaskID: id})
		h.releaseTask(id, task)
		return
	}
	send(arthasTaskEvent{Type: "starting", Content: "正在检查资源并启动诊断", TaskID: id})
	h.runArthasTask(ctx, t, id, task, []string{"--mode", spec.Kind, "--command", command, "--duration", "180"}, send)
}
func (h *ArthasHandler) generateArthasProfile(c *gin.Context) {
	t, e := readArthasTarget(c)
	if e != nil {
		c.JSON(400, gin.H{"code": 400, "message": e.Error()})
		return
	}
	duration, e := strconv.Atoi(c.DefaultQuery("duration", "30"))
	ev := c.DefaultQuery("event", "cpu")
	if e != nil || duration < 1 || duration > 120 || (ev != "cpu" && ev != "wall" && ev != "alloc" && ev != "lock") || c.Query("threadId") != "" {
		c.JSON(400, gin.H{"code": 400, "message": "采样时长须为 1–120 秒；当前支持按线程分组，不支持指定线程 ID"})
		return
	}
	id := c.Query("taskId")
	task, e := h.registerTask(id, t.User)
	if e != nil {
		c.JSON(400, gin.H{"code": 400, "message": e.Error()})
		return
	}
	output := id + ".html"
	args := []string{"--mode", "profiler", "--event", ev, "--duration", strconv.Itoa(duration), "--output", output}
	if c.Query("includeThreads") == "true" {
		args = append(args, "--threads")
	}
	var html, failed, status string
	h.runArthasTask(c.Request.Context(), t, id, task, args, func(ev arthasTaskEvent) {
		switch ev.Type {
		case "result":
			html = ev.Content
		case "failed":
			failed = ev.Content
		case "completed", "stopped":
			status = ev.Type
		}
	})
	if failed != "" {
		c.JSON(409, gin.H{"code": 409, "message": failed})
		return
	}
	if html == "" {
		c.JSON(409, gin.H{"code": 409, "message": "采样已停止，未生成结果"})
		return
	}
	c.JSON(200, gin.H{"code": 0, "data": html, "status": status})
}
