package server

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"time"

	"github.com/gin-gonic/gin"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
)

type javaDiagnosticBundle struct {
	SchemaVersion int    `json:"schemaVersion"`
	JavaMajor     int    `json:"javaMajor"`
	JavaVersion   string `json:"javaVersion"`
	Architecture  string `json:"architecture"`
	OS            string `json:"os"`
	Libc          string `json:"libc"`
	Archive       string `json:"archive"`
	SHA256        string `json:"sha256"`
	UnpackedBytes int64  `json:"unpackedBytes"`
	ArthasVersion string `json:"arthasVersion"`
	archivePath   string
	archiveBytes  int64
}

type javaDiagnosticResult struct {
	HasJava          bool   `json:"hasJava"`
	HasArthas        bool   `json:"hasArthas"`
	JavaVersion      string `json:"javaVersion"`
	JavaMajor        int    `json:"javaMajor"`
	JavaPath         string `json:"javaPath"`
	ProcessID        string `json:"processId"`
	HasAttach        bool   `json:"hasAttach"`
	ToolkitAvailable bool   `json:"toolkitAvailable"`
	CanDiagnose      bool   `json:"canDiagnose"`
	DiagnosticMode   string `json:"diagnosticMode"`
	Reason           string `json:"reason"`
	ErrorCode        string `json:"errorCode,omitempty"`
}

type javaDiagnosticLockHeld struct{}

var javaVersionPattern = regexp.MustCompile(`(?m)^(?:openjdk|java)(?: version)?\s+"?([0-9][0-9a-zA-Z._+\-]*)`)
var arthasANSISequence = regexp.MustCompile("\x1b\\[[0-?]*[ -/]*[@-~]")

func arthasHandshakeSucceeded(output, version string) bool {
	output = arthasANSISequence.ReplaceAllString(output, "")
	return !strings.Contains(output, "[ERROR]") && regexp.MustCompile(`(?m)^\s*`+regexp.QuoteMeta(version)+`\s*$`).MatchString(output)
}

func javaDiagnosticVersion(output string) (string, int) {
	match := javaVersionPattern.FindStringSubmatch(output)
	if len(match) != 2 {
		return "", 0
	}
	version := match[1]
	parts := strings.Split(version, ".")
	majorText := parts[0]
	if majorText == "1" && len(parts) > 1 {
		majorText = parts[1]
	}
	major, _ := strconv.Atoi(majorText)
	return version, major
}

func arthasShellQuote(value string) string {
	return "'" + strings.ReplaceAll(value, "'", "'\"'\"'") + "'"
}

func validArthasPID(pid string) bool {
	if pid == "" {
		return true
	}
	n, err := strconv.ParseUint(pid, 10, 31)
	return err == nil && n > 0 && strconv.FormatUint(n, 10) == pid
}

func (h *ArthasHandler) diagnosticBundle() (*javaDiagnosticBundle, error) {
	h.bundleOnce.Do(func() {
		directory := h.toolkitDirectory
		if directory == "" {
			directory = os.Getenv("OPSHUB_JAVA17_DIAGNOSTICS_DIR")
		}
		if directory == "" {
			directory = "/app/diagnostic-bundles"
		}
		raw, err := os.ReadFile(filepath.Join(directory, "java17-linux-amd64.json"))
		if err != nil {
			h.bundleError = fmt.Errorf("平台 Java 17 诊断工具包未配置")
			return
		}
		var bundle javaDiagnosticBundle
		if json.Unmarshal(raw, &bundle) != nil || bundle.SchemaVersion != 1 || bundle.JavaMajor != 17 || bundle.Architecture != "amd64" || bundle.OS != "linux" || bundle.Libc != "glibc" || bundle.Archive != "java17-linux-amd64.tar.gz" || bundle.ArthasVersion != "4.0.2" || bundle.UnpackedBytes < 1 || bundle.UnpackedBytes > 1024*1024*1024 {
			h.bundleError = fmt.Errorf("平台诊断工具包清单无效")
			return
		}
		digest, err := hex.DecodeString(bundle.SHA256)
		if err != nil || len(digest) != sha256.Size {
			h.bundleError = fmt.Errorf("平台诊断工具包校验值无效")
			return
		}
		bundle.archivePath = filepath.Join(directory, bundle.Archive)
		file, err := os.Open(bundle.archivePath)
		if err != nil {
			h.bundleError = fmt.Errorf("平台诊断工具包不可读")
			return
		}
		defer file.Close()
		stat, err := file.Stat()
		if err != nil || !stat.Mode().IsRegular() || stat.Size() <= 0 || stat.Size() > 256*1024*1024 {
			h.bundleError = fmt.Errorf("平台诊断工具包文件无效")
			return
		}
		hash := sha256.New()
		if _, err := io.Copy(hash, file); err != nil || hex.EncodeToString(hash.Sum(nil)) != bundle.SHA256 {
			h.bundleError = fmt.Errorf("平台诊断工具包完整性校验失败")
			return
		}
		bundle.archiveBytes = stat.Size()
		h.bundle = &bundle
	})
	return h.bundle, h.bundleError
}

func (h *ArthasHandler) diagnosticLock(ctx context.Context, cluster uint, namespace, pod, container string) (func(), error) {
	key := fmt.Sprintf("%d/%s/%s/%s", cluster, namespace, pod, container)
	value, _ := h.targetLocks.LoadOrStore(key, make(chan struct{}, 1))
	lock := value.(chan struct{})
	select {
	case lock <- struct{}{}:
		return func() { <-lock }, nil
	case <-ctx.Done():
		return nil, ctx.Err()
	}
}

func arthasTargetScript(pid string) string {
	if !validArthasPID(pid) {
		return "echo '[ERROR] 无效的 Java 进程 ID' >&2; exit 1\n"
	}
	return "TARGET_PID=" + arthasShellQuote(pid) + `
if [ -z "$TARGET_PID" ]; then
    for entry in /proc/[0-9]*/comm; do
        [ -r "$entry" ] || continue
        read -r name < "$entry"
        if [ "$name" = java ]; then
            TARGET_PID=${entry#/proc/}; TARGET_PID=${TARGET_PID%/comm}; break
        fi
    done
fi
if [ -n "$TARGET_PID" ] && [ ! -r "/proc/$TARGET_PID/comm" ]; then
    echo 'process_missing=1'; exit 0
fi
if [ -n "$TARGET_PID" ] && [ "$(cat "/proc/$TARGET_PID/comm")" != java ]; then
    echo 'process_missing=1'; exit 0
fi
`
}

// Unset inherited options only in this exec child. The target JVM, Pod spec,
// JAVA_HOME and its OpenTelemetry instrumentation are never changed.
const javaDiagnosticCleanEnvironment = `
unset JAVA_TOOL_OPTIONS JDK_JAVA_OPTIONS _JAVA_OPTIONS
`

func javaDiagnosticProbeScript(pid string, bundle *javaDiagnosticBundle) string {
	script := arthasTargetScript(pid) + `
echo "process_id=$TARGET_PID"
JAVA_BIN=""
if [ -n "$TARGET_PID" ]; then JAVA_BIN=$(readlink -f "/proc/$TARGET_PID/exe" 2>/dev/null); fi
if [ -z "$JAVA_BIN" ] || [ ! -x "$JAVA_BIN" ]; then
    if [ -n "$JAVA_HOME" ] && [ -x "$JAVA_HOME/bin/java" ]; then JAVA_BIN="$JAVA_HOME/bin/java";
    else JAVA_BIN=$(command -v java 2>/dev/null); fi
fi
if [ -z "$JAVA_BIN" ] || [ ! -x "$JAVA_BIN" ]; then echo 'java_missing=1'; exit 0; fi
echo "java_path=$JAVA_BIN"
UID_NOW=$(id -u); echo "exec_uid=$UID_NOW"
if [ -n "$TARGET_PID" ]; then
    awk '/^Uid:/ { print "process_uid=" $2 }' "/proc/$TARGET_PID/status" 2>/dev/null
    if tr '\000' '\n' < "/proc/$TARGET_PID/cmdline" | grep -Fxq -- '-XX:+DisableAttachMechanism'; then echo 'attach_disabled=1'; fi
fi
echo "architecture=$(uname -m)"
TOOLS_AVAILABLE=1
for tool in tar sha256sum stat mktemp readlink awk grep df; do
    command -v "$tool" >/dev/null 2>&1 || TOOLS_AVAILABLE=0
done
echo "tools_available=$TOOLS_AVAILABLE"
if [ -e /lib/ld-musl-x86_64.so.1 ] || [ -e /lib/ld-musl-aarch64.so.1 ]; then echo 'libc=musl'; else echo 'libc=glibc'; fi
if [ -w /tmp ]; then echo 'tmp_writable=1'; else echo 'tmp_writable=0'; fi
df -Pk /tmp 2>/dev/null | awk 'END { print "disk_free_kb=" $4 }'
limit=""; used=""; inactive=0
if [ -r /sys/fs/cgroup/memory.max ]; then
    read -r limit < /sys/fs/cgroup/memory.max; read -r used < /sys/fs/cgroup/memory.current
    inactive=$(awk '$1=="inactive_file" {print $2}' /sys/fs/cgroup/memory.stat 2>/dev/null)
elif [ -r /sys/fs/cgroup/memory/memory.limit_in_bytes ]; then
    read -r limit < /sys/fs/cgroup/memory/memory.limit_in_bytes; read -r used < /sys/fs/cgroup/memory/memory.usage_in_bytes
    inactive=$(awk '$1=="total_inactive_file" {print $2}' /sys/fs/cgroup/memory/memory.stat 2>/dev/null)
fi
echo "memory_limit=$limit"; echo "memory_used=$used"; echo "memory_inactive_file=$inactive"
case "$limit:$used" in *[!0-9:]*|:|*:) ;; *)
    working_set=$used
    case "$inactive" in ''|*[!0-9]*) ;; *)
        if [ "$inactive" -gt 0 ] && [ "$inactive" -lt "$used" ]; then working_set=$((used-inactive)); fi ;;
    esac
    if [ "$limit" -gt 0 ] && [ "$limit" -lt 1152921504606846976 ] && [ $((limit-working_set)) -lt 201326592 ]; then
        echo 'memory_insufficient=1'; exit 0
    fi ;;
esac
JAVA_DIR=$(dirname "$JAVA_BIN"); RUNTIME_HOME=$(dirname "$JAVA_DIR")
` + javaDiagnosticCleanEnvironment + `
echo '__JAVA_VERSION_BEGIN__'
"$JAVA_BIN" -Xms16m -Xmx64m -XX:+UseSerialGC -version 2>&1
echo '__JAVA_VERSION_END__'
if [ -f "$RUNTIME_HOME/lib/tools.jar" ] || [ -f "$RUNTIME_HOME/../lib/tools.jar" ]; then
    echo 'native_attach=1'
elif "$JAVA_BIN" -Xms16m -Xmx64m -XX:+UseSerialGC --list-modules 2>/dev/null | grep -q '^jdk.attach@'; then
    echo 'native_attach=1'
else echo 'native_attach=0'; fi
`
	if bundle != nil {
		script += fmt.Sprintf(`
TOOLKIT_HOME="/tmp/.opshub-java-diagnostics-$UID_NOW/%s"
if [ ! -L "$TOOLKIT_HOME" ] && [ -x "$TOOLKIT_HOME/runtime/bin/java" ] && [ -s "$TOOLKIT_HOME/arthas/arthas-boot.jar" ] && [ "$(cat "$TOOLKIT_HOME/.verified" 2>/dev/null)" = %s ]; then echo 'toolkit_ready=1'; fi
`, bundle.SHA256[:16], arthasShellQuote(bundle.SHA256))
	}
	return script
}

func parseJavaDiagnosticProbe(output string, bundle *javaDiagnosticBundle) javaDiagnosticResult {
	result := javaDiagnosticResult{ToolkitAvailable: bundle != nil}
	values := map[string]string{}
	for _, line := range strings.Split(output, "\n") {
		if key, value, ok := strings.Cut(strings.TrimSpace(line), "="); ok {
			values[key] = value
		}
	}
	if values["process_missing"] == "1" {
		result.Reason, result.ErrorCode = "选中的 Java 进程已退出，请重新选择进程", "process_missing"
		return result
	}
	result.ProcessID, result.JavaPath = values["process_id"], values["java_path"]
	start := strings.Index(output, "__JAVA_VERSION_BEGIN__\n")
	end := strings.Index(output, "__JAVA_VERSION_END__")
	if start >= 0 && end > start {
		result.JavaVersion, result.JavaMajor = javaDiagnosticVersion(output[start+len("__JAVA_VERSION_BEGIN__\n") : end])
	}
	result.HasJava = result.JavaPath != "" && (result.JavaMajor > 0 || result.ProcessID != "")
	result.HasAttach = values["native_attach"] == "1"
	result.HasArthas = values["toolkit_ready"] == "1"
	fail := func(code, reason string) javaDiagnosticResult {
		result.ErrorCode, result.Reason = code, reason
		return result
	}
	if !result.HasJava {
		return fail("java_missing", "未找到 Java 运行环境或 Java 进程")
	}
	if result.ProcessID == "" {
		return fail("process_missing", "检测到 Java 运行环境，但没有可诊断的 Java 进程")
	}
	if values["memory_insufficient"] == "1" {
		return fail("memory_insufficient", "容器剩余内存不足 192 MiB，请释放资源后连接诊断")
	}
	if result.JavaMajor == 0 {
		return fail("version_unavailable", "已发现 Java 进程，但无法读取 Java 版本，请检查运行环境与资源余量")
	}
	if values["attach_disabled"] == "1" {
		return fail("attach_disabled", "目标 JVM 已通过 DisableAttachMechanism 禁用 Attach")
	}
	if values["exec_uid"] == "" || values["exec_uid"] != values["process_uid"] {
		return fail("uid_mismatch", "诊断执行身份与目标 Java 进程不一致，无法安全连接")
	}
	if bundle == nil {
		return fail("toolkit_unavailable", "平台 Java 17 诊断工具包不可用，请检查平台镜像")
	}
	if values["architecture"] != "x86_64" && values["architecture"] != "amd64" {
		return fail("architecture_unsupported", "当前平台诊断工具包支持 Linux amd64，目标架构尚未适配")
	}
	if result.HasAttach {
		result.DiagnosticMode = "container_jdk"
	} else if result.JavaMajor == 17 && values["libc"] == "glibc" {
		result.DiagnosticMode = "platform_java17"
	} else {
		return fail("attach_unavailable", "已检测到 Java，但容器缺少 Attach 能力；平台工具包当前适配 Java 17 glibc 运行时")
	}
	if values["tmp_writable"] != "1" {
		return fail("tmp_readonly", "容器 /tmp 不可写，无法准备诊断工具包")
	}
	if values["tools_available"] != "1" {
		return fail("tools_missing", "容器缺少 tar、sha256sum 等工具，无法校验并准备平台诊断工具包")
	}
	freeKB, _ := strconv.ParseInt(values["disk_free_kb"], 10, 64)
	required := int64(16 * 1024 * 1024)
	if !result.HasArthas {
		required += bundle.UnpackedBytes + bundle.archiveBytes
	}
	if freeKB*1024 < required {
		return fail("disk_insufficient", "容器临时磁盘空间不足，无法准备诊断工具包")
	}
	limit, _ := strconv.ParseInt(values["memory_limit"], 10, 64)
	used, _ := strconv.ParseInt(values["memory_used"], 10, 64)
	// Match the Kubernetes/cAdvisor working-set convention: inactive file pages
	// are reclaimable; anonymous memory and shmem remain part of the budget.
	inactive, _ := strconv.ParseInt(values["memory_inactive_file"], 10, 64)
	if inactive > 0 && inactive < used {
		used -= inactive
	}
	if limit > 0 && limit < 1<<60 && used > 0 && limit-used < 192*1024*1024 {
		return fail("memory_insufficient", "容器剩余内存不足 192 MiB，请释放资源后连接诊断")
	}
	result.CanDiagnose = true
	if result.DiagnosticMode == "platform_java17" {
		result.Reason = "已检测到 Java 17 JRE，将使用平台诊断工具包连接"
	} else {
		result.Reason = "Java 和容器 Attach 能力已就绪"
	}
	return result
}

func (h *ArthasHandler) probeJava(ctx context.Context, cluster, user uint, namespace, pod, container, pid string) (javaDiagnosticResult, error) {
	if !validArthasPID(pid) {
		return javaDiagnosticResult{}, fmt.Errorf("无效的 Java 进程 ID")
	}
	bundle, _ := h.diagnosticBundle()
	output, err := h.execCommand(ctx, cluster, user, namespace, pod, container, []string{"sh", "-c", javaDiagnosticProbeScript(pid, bundle)})
	if err != nil {
		return javaDiagnosticResult{}, fmt.Errorf("Java 环境检查执行失败，请检查 Pod 状态和容器执行权限")
	}
	return parseJavaDiagnosticProbe(output, bundle), nil
}

func javaToolkitInstallScript(bundle *javaDiagnosticBundle) string {
	return fmt.Sprintf(`
set -eu
umask 077
ROOT="/tmp/.opshub-java-diagnostics-$(id -u)"
if [ -L "$ROOT" ]; then echo '[ERROR] 诊断目录不可用' >&2; exit 1; fi
mkdir -p "$ROOT"
if [ "$(stat -c %%u "$ROOT")" != "$(id -u)" ]; then echo '[ERROR] 诊断目录所属身份不匹配' >&2; exit 1; fi
chmod 700 "$ROOT"
DEST="$ROOT/%s"
if [ -L "$DEST" ]; then echo '[ERROR] 诊断目录不可用' >&2; exit 1; fi
STAGE=$(mktemp -d "$ROOT/install.XXXXXXXX")
trap 'rm -rf "$STAGE"' EXIT HUP INT TERM
cat > "$STAGE/bundle.tar.gz"
echo '%s  '"$STAGE/bundle.tar.gz" | sha256sum -c - >/dev/null
mkdir "$STAGE/content"
tar -xzf "$STAGE/bundle.tar.gz" -C "$STAGE/content"
(cd "$STAGE/content" && sha256sum -c SHA256SUMS >/dev/null)
printf '%%s' %s > "$STAGE/content/.verified"
if [ -d "$DEST" ]; then
    if [ "$(cat "$DEST/.verified" 2>/dev/null)" != %s ]; then echo '[ERROR] 已有诊断目录校验不一致' >&2; exit 1; fi
else mv "$STAGE/content" "$DEST"; fi
echo 'toolkit_prepared=1'
`, bundle.SHA256[:16], bundle.SHA256, arthasShellQuote(bundle.SHA256), arthasShellQuote(bundle.SHA256))
}

func (h *ArthasHandler) arthasRuntimeScript(pid string) string {
	bundle, err := h.diagnosticBundle()
	if err != nil {
		return "echo '[ERROR] 平台诊断工具包不可用，请检查平台镜像' >&2; exit 1\n"
	}
	targetScript := strings.ReplaceAll(arthasTargetScript(pid), "echo 'process_missing=1'; exit 0", "echo '[ERROR] 目标 Java 进程已退出或不匹配' >&2; exit 1")
	return targetScript + javaDiagnosticCleanEnvironment + fmt.Sprintf(`
if [ -z "$TARGET_PID" ] || [ ! -r "/proc/$TARGET_PID/comm" ]; then echo '[ERROR] 目标 Java 进程不存在' >&2; exit 1; fi
if [ "$(awk '/^Uid:/ {print $2}' "/proc/$TARGET_PID/status")" != "$(id -u)" ]; then echo '[ERROR] 诊断执行身份与目标进程不一致' >&2; exit 1; fi
TOOLKIT_HOME="/tmp/.opshub-java-diagnostics-$(id -u)/%s"
if [ -L "$TOOLKIT_HOME" ] || [ "$(cat "$TOOLKIT_HOME/.verified" 2>/dev/null)" != %s ]; then echo '[ERROR] 诊断工具尚未准备，请重新连接' >&2; exit 1; fi
ARTHAS_HOME="$TOOLKIT_HOME/arthas"
ARTHAS_BOOT_JAR="$ARTHAS_HOME/arthas-boot.jar"
JAVA_BIN="$TOOLKIT_HOME/runtime/bin/java"
TARGET_JAVA=$(readlink -f "/proc/$TARGET_PID/exe" 2>/dev/null)
if [ -n "$TARGET_JAVA" ]; then
    TARGET_HOME=$(dirname "$(dirname "$TARGET_JAVA")")
    if [ -f "$TARGET_HOME/lib/tools.jar" ] || [ -f "$TARGET_HOME/../lib/tools.jar" ]; then
        JAVA_BIN="$TARGET_JAVA"
    elif "$TARGET_JAVA" -Xms16m -Xmx64m -XX:+UseSerialGC --list-modules 2>/dev/null | grep -q '^jdk.attach@'; then
        JAVA_BIN="$TARGET_JAVA"
    fi
fi
if [ ! -x "$JAVA_BIN" ] || [ ! -s "$ARTHAS_BOOT_JAR" ]; then echo '[ERROR] 诊断工具不完整，请重新连接' >&2; exit 1; fi
BASE_PORT=$((3658 + (TARGET_PID %% 100)))
arthas_run() {
    "$JAVA_BIN" -Xms16m -Xmx96m -XX:+UseSerialGC -jar "$ARTHAS_BOOT_JAR" --arthas-home "$ARTHAS_HOME" --target-ip 127.0.0.1 --telnet-port "$BASE_PORT" --http-port -1 "$TARGET_PID" -c "$1"
}
`, bundle.SHA256[:16], arthasShellQuote(bundle.SHA256))
}

// Connect prepares the offline tools and performs an actual JVM handshake.
// No business-image change, rollout or target-JVM option change is needed.
func (h *ArthasHandler) connectArthas(c *gin.Context) {
	var req struct {
		ClusterID uint   `json:"clusterId" binding:"required"`
		Namespace string `json:"namespace" binding:"required"`
		Pod       string `json:"pod" binding:"required"`
		Container string `json:"container" binding:"required"`
		ProcessID string `json:"processId" binding:"required"`
		PodUID    string `json:"podUid"`
	}
	if c.ShouldBindJSON(&req) != nil || !validArthasPID(req.ProcessID) {
		c.JSON(400, gin.H{"code": 400, "message": "请选择有效的目标 Java 进程"})
		return
	}
	user, exists := c.Get("user_id")
	if !exists {
		c.JSON(401, gin.H{"code": 401, "message": "未授权"})
		return
	}
	ctx, cancel := context.WithTimeout(c.Request.Context(), 180*time.Second)
	defer cancel()
	unlock, err := h.diagnosticLock(ctx, req.ClusterID, req.Namespace, req.Pod, req.Container)
	if err != nil {
		c.JSON(408, gin.H{"code": 408, "message": "等待当前诊断操作超时"})
		return
	}
	defer unlock()
	ctx = context.WithValue(ctx, javaDiagnosticLockHeld{}, true)
	client, err := h.clusterService.GetClientsetForUser(ctx, req.ClusterID, user.(uint))
	if err != nil {
		c.JSON(403, gin.H{"code": 403, "message": "无法访问所选集群"})
		return
	}
	target, err := client.CoreV1().Pods(req.Namespace).Get(ctx, req.Pod, metav1.GetOptions{})
	if err != nil || (req.PodUID != "" && string(target.UID) != req.PodUID) {
		c.JSON(409, gin.H{"code": 409, "message": "所选 Pod 已变化或无法读取，请重新选择"})
		return
	}
	uid := target.UID
	probe, err := h.probeJava(ctx, req.ClusterID, user.(uint), req.Namespace, req.Pod, req.Container, req.ProcessID)
	if err != nil || !probe.CanDiagnose {
		reason := probe.Reason
		if err != nil {
			reason = err.Error()
		}
		c.JSON(400, gin.H{"code": 400, "message": reason, "data": probe})
		return
	}
	bundle, err := h.diagnosticBundle()
	if err != nil {
		c.JSON(500, gin.H{"code": 500, "message": err.Error()})
		return
	}
	current, err := client.CoreV1().Pods(req.Namespace).Get(ctx, req.Pod, metav1.GetOptions{})
	if err != nil || current.UID != uid {
		c.JSON(409, gin.H{"code": 409, "message": "诊断准备期间 Pod 已变化，请重新选择"})
		return
	}
	if !probe.HasArthas {
		file, openErr := os.Open(bundle.archivePath)
		if openErr != nil {
			c.JSON(500, gin.H{"code": 500, "message": "平台诊断工具包不可读"})
			return
		}
		defer file.Close()
		_, err = h.execCommandInput(ctx, req.ClusterID, user.(uint), req.Namespace, req.Pod, req.Container, []string{"sh", "-c", javaToolkitInstallScript(bundle)}, file)
		if err != nil {
			c.JSON(500, gin.H{"code": 500, "message": "诊断工具包准备失败，请检查临时空间、tar 和 sha256sum 工具"})
			return
		}
	}
	current, err = client.CoreV1().Pods(req.Namespace).Get(ctx, req.Pod, metav1.GetOptions{})
	if err != nil || current.UID != uid {
		c.JSON(409, gin.H{"code": 409, "message": "工具准备期间 Pod 已变化，请重新选择"})
		return
	}
	output, err := h.execCommand(ctx, req.ClusterID, user.(uint), req.Namespace, req.Pod, req.Container, h.buildArthasCommand(req.ProcessID, "version"))
	if err != nil || !arthasHandshakeSucceeded(output, bundle.ArthasVersion) {
		c.JSON(500, gin.H{"code": 500, "message": "工具包已准备，但连接目标 JVM 失败；请检查进程身份、Attach 设置和资源余量"})
		return
	}
	probe.HasArthas = true
	c.JSON(200, gin.H{"code": 0, "data": gin.H{"connected": true, "processId": req.ProcessID, "javaVersion": probe.JavaVersion, "diagnosticMode": probe.DiagnosticMode, "arthasVersion": bundle.ArthasVersion}})
}
