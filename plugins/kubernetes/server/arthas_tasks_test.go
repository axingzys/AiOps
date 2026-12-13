package server

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/gin-gonic/gin"
)

func TestArthasTaskCommands(t *testing.T) {
	base := arthasTaskSpec{Kind: "trace", ClassPattern: "DiagnosticFixture", MethodPattern: "safeProbe", MaxCount: 2}
	for _, skip := range []bool{false, true} {
		base.SkipJDKMethod = skip
		cmd, err := buildArthasTaskCommand(base)
		if err != nil || !strings.Contains(cmd, fmt.Sprintf("--skipJDKMethod %t", skip)) {
			t.Fatalf("trace: %s %v", cmd, err)
		}
	}
	base.Kind = "watch"
	base.WatchPoints = []string{"-s"}
	base.ExpandLevel = 2
	base.SizeLimit = true
	base.Expression = "{params,returnObj,#cost}"
	cmd, err := buildArthasTaskCommand(base)
	if err != nil || !strings.Contains(cmd, "-M 65536") || !strings.Contains(cmd, `"{params,returnObj,#cost}"`) {
		t.Fatalf("watch: %s %v", cmd, err)
	}
	base.SizeLimit = false
	cmd, err = buildArthasTaskCommand(base)
	if err != nil || !strings.Contains(cmd, "-M 1048576") {
		t.Fatal(cmd, err)
	}
	base.Kind = "monitor"
	base.Interval = 1
	base.MaxCycles = 2
	cmd, err = buildArthasTaskCommand(base)
	if err != nil || !strings.Contains(cmd, "-c 1 -n 2 -m 1") {
		t.Fatal(cmd, err)
	}
	for _, mutate := range []func(*arthasTaskSpec){func(s *arthasTaskSpec) { s.ClassPattern = "*" }, func(s *arthasTaskSpec) { s.MethodPattern = "x;stop" }, func(s *arthasTaskSpec) { s.Condition = "true\nstop" }, func(s *arthasTaskSpec) { s.Interval = 0 }, func(s *arthasTaskSpec) { s.MaxCount = 1000 }} {
		s := base
		mutate(&s)
		if cmd, err := buildArthasTaskCommand(s); err == nil {
			t.Fatalf("invalid accepted %s", cmd)
		}
	}
}
func TestArthasClientChecksumAndStreamFraming(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "arthas-client-linux-amd64")
	os.WriteFile(path, []byte("binary"), 0700)
	os.WriteFile(path+".sha256", nil, 0600)
	h := &ArthasHandler{toolkitDirectory: dir}
	if _, _, err := h.commandClient(); err == nil {
		t.Fatal("empty checksum accepted")
	}
	sum := sha256.Sum256([]byte("binary"))
	os.WriteFile(path+".sha256", []byte(hex.EncodeToString(sum[:])+"\n"), 0600)
	if _, _, err := h.commandClient(); err != nil {
		t.Fatal(err)
	}
	var events []arthasTaskEvent
	w := &arthasJSONWriter{emit: func(e arthasTaskEvent) { events = append(events, e) }}
	raw := []byte("{\"type\":\"output\",\"content\":\"中文\\nline\"}\n{\"type\":\"completed\"}\n")
	for _, b := range raw {
		if _, err := w.Write([]byte{b}); err != nil {
			t.Fatal(err)
		}
	}
	if len(events) != 2 || events[0].Content != "中文\nline" || events[1].Type != "completed" {
		t.Fatal(events)
	}
}
func TestArthasStopOwnershipAndCompletion(t *testing.T) {
	gin.SetMode(gin.TestMode)
	h := &ArthasHandler{}
	id := strings.Repeat("b", 32)
	task, _ := h.registerTask(id, 1)
	request := func(user uint) *httptest.ResponseRecorder {
		w := httptest.NewRecorder()
		c, _ := gin.CreateTestContext(w)
		c.Set("user_id", user)
		c.Params = gin.Params{{Key: "taskId", Value: id}}
		h.StopArthasTask(c)
		return w
	}
	if request(2).Code != 403 {
		t.Fatal("cross-user stop allowed")
	}
	select {
	case <-task.stop:
		t.Fatal("forbidden request stopped task")
	default:
	}
	go func() { <-task.stop; h.releaseTask(id, task) }()
	if w := request(1); w.Code != 200 {
		t.Fatal(w.Body.String())
	}
	if _, err := h.registerTask(id, 1); err == nil {
		t.Fatal("task ID reused")
	}
}

type stoppedRuntime struct{ entered chan struct{} }

func (r stoppedRuntime) prepareArthasTask(ctx context.Context, t arthasTarget) (string, error) {
	return "/client", nil
}
func (r stoppedRuntime) streamArthasClient(ctx context.Context, t arthasTarget, cmd []string, in io.Reader, out io.Writer) error {
	io.WriteString(out, "{\"type\":\"running\"}\n")
	close(r.entered)
	b := make([]byte, 256)
	n, e := in.Read(b)
	if e != nil {
		return e
	}
	if !strings.Contains(string(b[:n]), "stop") {
		return fmt.Errorf("missing stop")
	}
	_, e = io.WriteString(out, "{\"type\":\"stopped\"}\n")
	return e
}
func TestArthasTaskDisconnectCleansUpWithoutCancelledTransport(t *testing.T) {
	h := &ArthasHandler{}
	id := strings.Repeat("c", 32)
	task, _ := h.registerTask(id, 1)
	ctx, cancel := context.WithCancel(context.Background())
	runtime := stoppedRuntime{make(chan struct{})}
	var mu sync.Mutex
	var states []string
	finished := make(chan struct{})
	go func() {
		defer close(finished)
		h.runArthasTaskUsing(ctx, arthasTarget{Cluster: 1, User: 1, Namespace: "n", Pod: "p", Container: "c", PID: "1"}, id, task, nil, func(e arthasTaskEvent) { mu.Lock(); states = append(states, e.Type); mu.Unlock() }, runtime)
	}()
	<-runtime.entered
	cancel()
	select {
	case <-finished:
	case <-time.After(3 * time.Second):
		t.Fatal("disconnect did not clean up")
	}
	mu.Lock()
	defer mu.Unlock()
	if strings.Join(states, ",") != "running,stopped" {
		t.Fatal(states)
	}
	select {
	case <-task.done:
	default:
		t.Fatal("task not completed")
	}
}

// Runs against the actual release client/toolkit in an isolated full Java SE
// JRE with an injected agent. No business workloads or cluster specs are touched.
func TestArthasFourTasksIntegration(t *testing.T) {
	image, dir := os.Getenv("OPSHUB_DIAGNOSTIC_FIXTURE_IMAGE"), os.Getenv("OPSHUB_DIAGNOSTIC_BUNDLE_DIR")
	if image == "" || dir == "" {
		t.Skip("built release and JRE fixture required")
	}
	docker := func(input io.Reader, args ...string) (string, error) {
		ctx, cc := context.WithTimeout(context.Background(), 60*time.Second)
		defer cc()
		cmd := exec.CommandContext(ctx, "docker", args...)
		cmd.Stdin = input
		b, e := cmd.CombinedOutput()
		return string(b), e
	}
	id, e := docker(nil, "run", "-d", "--memory=768m", "--cpus=1", image)
	if e != nil {
		t.Fatal(id, e)
	}
	id = strings.TrimSpace(id)
	defer docker(nil, "rm", "-f", id)
	for i := 0; i < 30; i++ {
		out, _ := docker(nil, "exec", id, "sh", "-c", "grep -q ':1F90 ' /proc/net/tcp6 && echo ready")
		if strings.Contains(out, "ready") {
			break
		}
		time.Sleep(200 * time.Millisecond)
	}
	before, _ := docker(nil, "exec", id, "cat", "/proc/1/environ")
	h := &ArthasHandler{toolkitDirectory: dir}
	pack, e := h.diagnosticBundle()
	if e != nil {
		t.Fatal(e)
	}
	f, e := os.Open(pack.archivePath)
	if e != nil {
		t.Fatal(e)
	}
	out, e := docker(f, "exec", "-i", id, "sh", "-c", javaToolkitInstallScript(pack))
	f.Close()
	if e != nil {
		t.Fatal(out, e)
	}
	out, e = docker(nil, append([]string{"exec", id}, h.buildArthasCommand("1", "version")...)...)
	if e != nil || !arthasHandshakeSucceeded(out, "4.0.2") {
		t.Fatal(out, e)
	}
	local, digest, e := h.commandClient()
	if e != nil {
		t.Fatal(e)
	}
	f, _ = os.Open(local)
	out, e = docker(f, "exec", "-i", id, "sh", "-c", clientInstallScript(digest))
	f.Close()
	if e != nil {
		t.Fatal(out, e)
	}
	out, e = docker(nil, "exec", id, "sh", "-c", arthasTaskPreflight("1"))
	if e != nil || !strings.Contains(out, "admitted=1") {
		t.Fatal(out, e)
	}
	runtime := dockerArthasRuntime{id: id, digest: digest}
	run := func(name string, args []string, stop bool) []arthasTaskEvent {
		t.Helper()
		tid := fmt.Sprintf("integration_%s_%d", name, time.Now().UnixNano())
		task, _ := h.registerTask(tid, 1)
		var events []arthasTaskEvent
		h.runArthasTaskUsing(context.Background(), arthasTarget{Cluster: 1, User: 1, Namespace: "n", Pod: id, Container: "app", PID: "1"}, tid, task, args, func(ev arthasTaskEvent) {
			events = append(events, ev)
			if stop && ev.Type == "running" {
				task.requestStop()
			}
		}, runtime)
		if len(events) == 0 {
			t.Fatal("no events")
		}
		return events
	}
	for _, kind := range []string{"trace", "watch", "monitor"} {
		spec := arthasTaskSpec{Kind: kind, ClassPattern: "DiagnosticFixture", MethodPattern: "safeProbe", MaxCount: 1, SkipJDKMethod: true, Expression: "{params,returnObj,#cost}", ExpandLevel: 2, WatchPoints: []string{"-s"}, SizeLimit: true, Interval: 1, MaxCycles: 1}
		cmd, e := buildArthasTaskCommand(spec)
		if e != nil {
			t.Fatal(e)
		}
		for _, stop := range []bool{false, true} {
			taskCommand := cmd
			if stop {
				taskCommand = strings.Replace(cmd, "-n 1", "-n 100", 1)
			}
			events := run(kind, []string{"--mode", kind, "--command", taskCommand, "--duration", "10"}, stop)
			raw, _ := json.Marshal(events)
			want := "completed"
			if stop {
				want = "stopped"
			}
			if events[len(events)-1].Type != want {
				t.Fatalf("%s stop=%t %s", kind, stop, raw)
			}
			if !stop {
				combined := ""
				for _, ev := range events {
					if ev.Type == "output" {
						combined += ev.Content
					}
				}
				if !strings.Contains(combined, "safeProbe") {
					t.Fatalf("%s missing method %s", kind, combined)
				}
				if kind == "watch" && !strings.Contains(combined, strings.Repeat("x", 512)) {
					t.Fatal("watch truncated 512-byte result")
				}
				if kind == "monitor" {
					if !strings.Contains(combined, "DiagnosticFixture") || !strings.Contains(combined, "0.00%") {
						t.Fatal(combined)
					}
				}
			}
		}
	}
	idle := run("idle", []string{"--mode", "trace", "--command", "trace DiagnosticFixture idleProbe -n 100 --skipJDKMethod true", "--duration", "1"}, false)
	if idle[len(idle)-1].Type != "stopped" {
		t.Fatalf("idle timeout not cleaned up: %+v", idle)
	}
	for _, cmd := range []string{"trace DiagnosticFixture safeProbe --skipJDKMethod", `watch DiagnosticFixture safeProbe "nosuchproperty" -n 1 -x 1`, "trace MissingFixture noSuchMethod -n 1 --skipJDKMethod true"} {
		events := run("invalid", []string{"--mode", "trace", "--command", cmd, "--duration", "10"}, false)
		if events[len(events)-1].Type != "failed" {
			t.Fatalf("semantic error succeeded: %s %+v", cmd, events)
		}
	}
	for _, stop := range []bool{false, true} {
		events := run("wall", []string{"--mode", "profiler", "--event", "wall", "--output", strings.Repeat("a", 32) + ".html", "--duration", "2"}, stop)
		last := events[len(events)-1]
		want := "completed"
		if stop {
			want = "stopped"
		}
		if last.Type != want {
			t.Fatalf("wall: %+v", events)
		}
		html := ""
		for _, ev := range events {
			if ev.Type == "result" {
				html = ev.Content
			}
		}
		if !strings.Contains(html, "<html") || len(html) < 3000 {
			t.Fatal("real HTML missing")
		}
	}
	// CPU may be available on a privileged test host; either a real result or a
	// useful permission error is acceptable, never a false completed state.
	events := run("cpu", []string{"--mode", "profiler", "--event", "cpu", "--output", strings.Repeat("d", 32) + ".html", "--duration", "1"}, false)
	if last := events[len(events)-1]; last.Type != "completed" && (last.Type != "failed" || !strings.Contains(last.Content, "权限")) {
		t.Fatalf("cpu: %+v", events)
	}
	after, _ := docker(nil, "exec", id, "cat", "/proc/1/environ")
	if before != after {
		t.Fatal("target injected environment changed")
	}
	out, e = docker(nil, "exec", id, "sh", "-c", "kill -0 1 && grep -q ':1F90 ' /proc/net/tcp6 && echo healthy")
	if e != nil || !strings.Contains(out, "healthy") {
		t.Fatal("business fixture was restarted or stopped", out, e)
	}
	t.Log("trace/watch/monitor complete+stop, semantic errors, wall HTML+stop, CPU permission handling and unchanged business PID/environment verified")
}

type dockerArthasRuntime struct{ id, digest string }

func (r dockerArthasRuntime) prepareArthasTask(context.Context, arthasTarget) (string, error) {
	return clientDestination(r.digest), nil
}
func (r dockerArthasRuntime) streamArthasClient(ctx context.Context, t arthasTarget, command []string, input io.Reader, output io.Writer) error {
	cmd := exec.CommandContext(ctx, "docker", append([]string{"exec", "-i", r.id}, command...)...)
	cmd.Stdin = input
	cmd.Stdout = output
	var stderr strings.Builder
	cmd.Stderr = &stderr
	return cmd.Run()
}
