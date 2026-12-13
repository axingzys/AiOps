package server

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"io"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestJavaDiagnosticVersionAfterInstrumentationLogs(t *testing.T) {
	for _, tc := range []struct {
		output, version string
		major           int
	}{
		{"Picked up JAVA_TOOL_OPTIONS: -javaagent:otel.jar\nVM warning\nagent starting\nagent configured\nresource warning\nopenjdk version \"17.0.19\" 2026-04-21\nOpenJDK Runtime Environment", "17.0.19", 17},
		{"java version \"1.8.0_402\"\nJava(TM) SE Runtime", "1.8.0_402", 8},
		{"openjdk 21.0.4 2024-07-16", "21.0.4", 21},
		{"[ERROR] java command unavailable", "", 0},
	} {
		version, major := javaDiagnosticVersion(tc.output)
		if version != tc.version || major != tc.major {
			t.Fatalf("version=%q major=%d", version, major)
		}
	}
}

func diagnosticProbeFixture() string {
	return "process_id=1\njava_path=/opt/java/openjdk/bin/java\nexec_uid=0\nprocess_uid=0\narchitecture=x86_64\nlibc=glibc\ntmp_writable=1\ntools_available=1\ndisk_free_kb=1048576\nmemory_limit=3221225472\nmemory_used=2147483648\n__JAVA_VERSION_BEGIN__\nopenjdk version \"17.0.19\"\n__JAVA_VERSION_END__\nnative_attach=0\n"
}

func TestJavaDiagnosticCapabilityAndPreflightFailures(t *testing.T) {
	bundle := &javaDiagnosticBundle{UnpackedBytes: 128 * 1024 * 1024, archiveBytes: 64 * 1024 * 1024}
	for _, tc := range []struct {
		name, old, replacement, code, mode string
		noBundle                           bool
	}{
		{name: "java17 JRE uses platform tools", mode: "platform_java17"},
		{name: "native JDK", old: "native_attach=0", replacement: "native_attach=1", mode: "container_jdk"},
		{name: "missing package", noBundle: true, code: "toolkit_unavailable"},
		{name: "read only tmp", old: "tmp_writable=1", replacement: "tmp_writable=0", code: "tmp_readonly"},
		{name: "uid mismatch", old: "exec_uid=0", replacement: "exec_uid=1000", code: "uid_mismatch"},
		{name: "attach disabled", old: "native_attach=0", replacement: "attach_disabled=1", code: "attach_disabled"},
		{name: "wrong architecture", old: "architecture=x86_64", replacement: "architecture=aarch64", code: "architecture_unsupported"},
		{name: "musl JRE", old: "libc=glibc", replacement: "libc=musl", code: "attach_unavailable"},
		{name: "unsupported JRE major", old: "17.0.19", replacement: "11.0.20", code: "attach_unavailable"},
		{name: "insufficient disk", old: "disk_free_kb=1048576", replacement: "disk_free_kb=1024", code: "disk_insufficient"},
		{name: "insufficient memory", old: "memory_used=2147483648", replacement: "memory_used=3200000000", code: "memory_insufficient"},
		{name: "reclaimable file cache permits reconnect", old: "memory_used=2147483648", replacement: "memory_used=3200000000\nmemory_inactive_file=536870912", mode: "platform_java17"},
		{name: "invalid cache cannot bypass memory protection", old: "memory_used=2147483648", replacement: "memory_used=3200000000\nmemory_inactive_file=9223372036854775807", code: "memory_insufficient"},
		{name: "missing checksum tools", old: "tools_available=1", replacement: "tools_available=0", code: "tools_missing"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			output := diagnosticProbeFixture()
			if tc.old != "" {
				output = strings.ReplaceAll(output, tc.old, tc.replacement)
			}
			pack := bundle
			if tc.noBundle {
				pack = nil
			}
			got := parseJavaDiagnosticProbe(output, pack)
			if !got.HasJava || got.ErrorCode != tc.code || (tc.code == "" && (!got.CanDiagnose || got.DiagnosticMode != tc.mode)) || (tc.code != "" && got.CanDiagnose) {
				t.Fatalf("unexpected capability: %+v", got)
			}
		})
	}
	if got := parseJavaDiagnosticProbe("process_missing=1\n", bundle); got.ErrorCode != "process_missing" || got.CanDiagnose {
		t.Fatalf("stale PID: %+v", got)
	}
	if got := parseJavaDiagnosticProbe("java_missing=1\n", bundle); got.HasJava || got.ErrorCode != "java_missing" {
		t.Fatalf("missing Java: %+v", got)
	}
	if got := parseJavaDiagnosticProbe("process_id=1\njava_path=/jre/bin/java\nmemory_insufficient=1\n", bundle); !got.HasJava || got.ErrorCode != "memory_insufficient" {
		t.Fatalf("resource preflight: %+v", got)
	}
}

func writeDiagnosticTestBundle(t *testing.T) string {
	t.Helper()
	dir := t.TempDir()
	archive := []byte("immutable-platform-package")
	sum := sha256.Sum256(archive)
	meta := javaDiagnosticBundle{SchemaVersion: 1, JavaMajor: 17, JavaVersion: "17.0.19", Architecture: "amd64", OS: "linux", Libc: "glibc", Archive: "java17-linux-amd64.tar.gz", SHA256: hex.EncodeToString(sum[:]), UnpackedBytes: 1024, ArthasVersion: "4.0.2"}
	raw, _ := json.Marshal(meta)
	if err := os.WriteFile(filepath.Join(dir, meta.Archive), archive, 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "java17-linux-amd64.json"), raw, 0600); err != nil {
		t.Fatal(err)
	}
	return dir
}

func TestJavaDiagnosticBundleRejectsCorruption(t *testing.T) {
	dir := writeDiagnosticTestBundle(t)
	if pack, err := (&ArthasHandler{toolkitDirectory: dir}).diagnosticBundle(); err != nil || pack == nil {
		t.Fatalf("valid package: %v", err)
	}
	if err := os.WriteFile(filepath.Join(dir, "java17-linux-amd64.tar.gz"), []byte("corrupt"), 0600); err != nil {
		t.Fatal(err)
	}
	if pack, err := (&ArthasHandler{toolkitDirectory: dir}).diagnosticBundle(); err == nil || pack != nil {
		t.Fatal("corrupt package accepted")
	}
}

func TestJavaDiagnosticHandshakeRequiresJVMResponse(t *testing.T) {
	for _, output := range []string{"downloaded arthas 4.0.2", "arthas version: 4.0.2\n[ERROR] Attach failed", "arthas-boot.jar version 4.0.2"} {
		if arthasHandshakeSucceeded(output, "4.0.2") {
			t.Fatalf("false successful connection: %q", output)
		}
	}
	if !arthasHandshakeSucceeded("[arthas@1]$ version\r\n\x1b[32m4.0.2\x1b[0m\r\n[arthas@1]$", "4.0.2") {
		t.Fatal("actual JVM version response rejected")
	}
}

func TestJavaDiagnosticContainerLockHonorsCancellation(t *testing.T) {
	h := &ArthasHandler{}
	unlock, err := h.diagnosticLock(context.Background(), 1, "ns", "pod", "container")
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if release, err := h.diagnosticLock(ctx, 1, "ns", "pod", "container"); err == nil {
		release()
		t.Fatal("busy container did not honor cancellation")
	}
	other, err := h.diagnosticLock(context.Background(), 1, "ns", "pod", "other")
	if err != nil {
		t.Fatal(err)
	}
	other()
	unlock()
	next, err := h.diagnosticLock(context.Background(), 1, "ns", "pod", "container")
	if err != nil {
		t.Fatal(err)
	}
	next()
}

func TestJavaDiagnosticShellQuoting(t *testing.T) {
	value := "ognl '@java.lang.System@getProperty(\"user.name\")' ; $(touch /tmp/should-not-run)"
	result, err := exec.Command("sh", "-c", "printf '%s' "+arthasShellQuote(value)).Output()
	if err != nil || string(result) != value {
		t.Fatalf("shell quoting changed command: %v", err)
	}
	for _, pid := range []string{"1; id", "$(id)", "-1", "01", "0", "2147483648"} {
		if validArthasPID(pid) {
			t.Fatalf("invalid pid accepted: %q", pid)
		}
	}
}

// Run only after building both the release images and the JRE fixture image.
// This exercises real Attach to a JRE with no jdk.attach, while preserving the
// target's injected Java agent, environment, PID and HTTP health identity.
func TestJavaDiagnosticJRE17Integration(t *testing.T) {
	image := os.Getenv("OPSHUB_DIAGNOSTIC_FIXTURE_IMAGE")
	directory := os.Getenv("OPSHUB_DIAGNOSTIC_BUNDLE_DIR")
	if image == "" || directory == "" {
		t.Skip("set the built fixture image and release bundle directory for Docker Attach integration")
	}
	docker := func(input io.Reader, args ...string) (string, error) {
		ctx, cancel := context.WithTimeout(context.Background(), 180*time.Second)
		defer cancel()
		cmd := exec.CommandContext(ctx, "docker", args...)
		cmd.Stdin = input
		out, err := cmd.CombinedOutput()
		return string(out), err
	}
	id, err := docker(nil, "run", "-d", "--memory=768m", "--cpus=1", image)
	if err != nil {
		t.Fatalf("start built fixture: %s %v", id, err)
	}
	id = strings.TrimSpace(id)
	t.Cleanup(func() { docker(nil, "rm", "-f", id) })
	ip, err := docker(nil, "inspect", "-f", "{{range .NetworkSettings.Networks}}{{.IPAddress}}{{end}}", id)
	if err != nil {
		t.Fatal(err)
	}
	healthURL := "http://" + strings.TrimSpace(ip) + ":8080/health"
	client := &http.Client{Timeout: 3 * time.Second, Transport: &http.Transport{Proxy: nil}}
	health := func() string {
		resp, err := client.Get(healthURL)
		if err != nil {
			return ""
		}
		defer resp.Body.Close()
		raw, _ := io.ReadAll(resp.Body)
		return string(raw)
	}
	before := ""
	for i := 0; i < 30; i++ {
		before = health()
		if strings.HasSuffix(before, ":kept") {
			break
		}
		time.Sleep(time.Second)
	}
	if before == "" || !strings.HasSuffix(before, ":kept") {
		t.Fatalf("fixture failed health: %s", before)
	}
	envBefore, _ := docker(nil, "exec", id, "sh", "-c", "cat /proc/1/environ")
	h := &ArthasHandler{toolkitDirectory: directory}
	pack, err := h.diagnosticBundle()
	if err != nil {
		t.Fatal(err)
	}
	out, err := docker(nil, "exec", id, "sh", "-c", javaDiagnosticProbeScript("1", pack))
	if err != nil {
		t.Fatalf("probe: %s %v", out, err)
	}
	result := parseJavaDiagnosticProbe(out, pack)
	if !result.HasJava || result.HasAttach || !result.CanDiagnose || result.JavaMajor != 17 || result.DiagnosticMode != "platform_java17" || strings.Contains(out, "startup log") {
		t.Fatalf("JRE detection: %+v\n%s", result, out)
	}
	file, err := os.Open(pack.archivePath)
	if err != nil {
		t.Fatal(err)
	}
	defer file.Close()
	out, err = docker(file, "exec", "-i", id, "sh", "-c", javaToolkitInstallScript(pack))
	if err != nil {
		t.Fatalf("prepare: %s %v", out, err)
	}
	out, err = docker(nil, append([]string{"exec", id}, h.buildArthasCommand("1", "version")...)...)
	if err != nil || !arthasHandshakeSucceeded(out, pack.ArthasVersion) {
		t.Fatalf("actual Attach/handshake failed: %s %v", out, err)
	}
	out, err = docker(nil, append([]string{"exec", id}, h.buildArthasCommand("1", "dashboard -n 1")...)...)
	if err != nil || len(parseDashboardOutput(out).Memory) == 0 {
		t.Fatalf("dashboard: %s %v", out, err)
	}
	out, err = docker(nil, append([]string{"exec", id}, h.buildArthasCommand("1", "thread -n 3")...)...)
	if err != nil || !strings.Contains(out, "java.lang.Thread") {
		t.Fatalf("thread: %s %v", out, err)
	}
	out, err = docker(nil, append([]string{"exec", id}, h.buildArthasCommand("999999", "version")...)...)
	if err == nil {
		t.Fatalf("stale PID command reported success: %s", out)
	}
	out, err = docker(nil, append([]string{"exec", id}, h.buildArthasCommand("1", "stop")...)...)
	if err != nil {
		t.Fatalf("stop diagnostic only: %s %v", out, err)
	}
	envAfter, _ := docker(nil, "exec", id, "sh", "-c", "cat /proc/1/environ")
	if envAfter != envBefore || health() != before {
		t.Fatal("target environment, instrumentation or application identity changed")
	}
	t.Log("real Java 17 JRE Attach, dashboard, thread, stop and unchanged application health/environment verified")
}
