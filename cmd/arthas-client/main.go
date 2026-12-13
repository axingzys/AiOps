// arthas-client is the platform's bounded, loopback-only Arthas command relay.
// It never attaches to or terminates a business JVM. stdin accepts a single stop
// message; stdout is JSONL so transport chunks cannot be confused with events.
package main

import (
	"bufio"
	"context"
	"encoding/json"
	"flag"
	"fmt"
	"io"
	"net"
	"os"
	"os/signal"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"time"
	"unicode/utf8"
)

type event struct {
	Type    string `json:"type"`
	Content string `json:"content,omitempty"`
	Code    string `json:"code,omitempty"`
}
type emitter struct {
	mu sync.Mutex
	w  io.Writer
}

func (e *emitter) send(t, s, c string) {
	e.mu.Lock()
	defer e.mu.Unlock()
	_ = json.NewEncoder(e.w).Encode(event{t, s, c})
}

var ansi = regexp.MustCompile("\x1b\\[[0-?]*[ -/]*[@-~]|\x1b\\][^\x07]*(?:\x07)")
var affected = regexp.MustCompile(`Affect\(class count:\s*[1-9]\d*\s*,\s*method count:\s*[1-9]`)
var prompt = regexp.MustCompile(`\[arthas@[0-9]+\]\$\s*$`)

type console struct {
	conn net.Conn
}

// Decode Telnet negotiation, replying with a wide NAWS window. Keep state
// between TCP reads, including incomplete IAC/subnegotiation sequences.
type telnet struct {
	pending []byte
	conn    net.Conn
}

func (t *telnet) decode(p []byte) []byte {
	p = append(t.pending, p...)
	t.pending = nil
	out := []byte{}
	for i := 0; i < len(p); {
		if p[i] != 255 {
			if p[i] != 0 {
				out = append(out, p[i])
			}
			i++
			continue
		}
		if i+1 >= len(p) {
			t.pending = append([]byte{}, p[i:]...)
			break
		}
		op := p[i+1]
		if op == 255 {
			out = append(out, 255)
			i += 2
			continue
		}
		if op == 250 {
			j := i + 2
			for j+1 < len(p) && !(p[j] == 255 && p[j+1] == 240) {
				j++
			}
			if j+1 >= len(p) {
				t.pending = append([]byte{}, p[i:]...)
				break
			}
			i = j + 2
			continue
		}
		if op >= 251 && op <= 254 {
			if i+2 >= len(p) {
				t.pending = append([]byte{}, p[i:]...)
				break
			}
			option := p[i+2]
			if op == 253 {
				if option == 31 {
					_, _ = t.conn.Write([]byte{255, 251, 31, 255, 250, 31, 32, 0, 0, 50, 255, 240})
				} else {
					_, _ = t.conn.Write([]byte{255, 252, option})
				}
			} else if op == 251 {
				_, _ = t.conn.Write([]byte{255, 253, option})
			}
			i += 3
			continue
		}
		i += 2
	}
	return out
}
func (c *console) write(s string) error {
	_ = c.conn.SetWriteDeadline(time.Now().Add(2 * time.Second))
	_, e := io.WriteString(c.conn, s)
	return e
}
func (c *console) read(ctx context.Context, onChunk func(string)) (string, error) {
	t := telnet{conn: c.conn}
	var all strings.Builder
	b := make([]byte, 8192)
	var pendingText []byte
	for {
		if ctx.Err() != nil {
			return all.String(), ctx.Err()
		}
		_ = c.conn.SetReadDeadline(time.Now().Add(200 * time.Millisecond))
		n, err := c.conn.Read(b)
		if n > 0 {
			decoded := append(pendingText, t.decode(b[:n])...)
			end := 0
			for end < len(decoded) && utf8.FullRune(decoded[end:]) {
				_, size := utf8.DecodeRune(decoded[end:])
				end += size
			}
			pendingText = append([]byte(nil), decoded[end:]...)
			s := string(decoded[:end])
			all.WriteString(s)
			if all.Len() > 8<<20 {
				return all.String(), fmt.Errorf("诊断输出超过 8 MiB 上限")
			}
			if onChunk != nil {
				onChunk(s)
			}
			clean := ansi.ReplaceAllString(all.String(), "")
			if prompt.MatchString(clean) {
				return clean, nil
			}
		}
		if err != nil {
			if ne, ok := err.(net.Error); ok && ne.Timeout() {
				continue
			}
			return all.String(), err
		}
	}
}
func (c *console) command(ctx context.Context, s string, onChunk func(string)) (string, error) {
	if err := ctx.Err(); err != nil {
		return "", err
	}
	if e := c.write(s + " | plaintext\r\n"); e != nil {
		return "", e
	}
	return c.read(ctx, onChunk)
}
func failure(s string) string {
	clean := ansi.ReplaceAllString(s, "")
	for _, marker := range []string{"[ERROR]", "AsyncProfiler error:", "actionArg can not", "requires a value", "is required", "Enhance error", "watch failed", "Object size exceeds", "No class or method is affected", "Affect(class count: 0", "command not found", "Error during processing"} {
		if p := strings.Index(clean, marker); p >= 0 {
			line := strings.SplitN(clean[p:], "\n", 2)[0]
			if len(line) > 350 {
				line = line[:350]
			}
			return strings.TrimSpace(line)
		}
	}
	return ""
}
func wait(ctx context.Context, d time.Duration) error {
	timer := time.NewTimer(d)
	defer timer.Stop()
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-timer.C:
		return nil
	}
}
func run(ctx context.Context, port, pid int, mode, command, eventName, output string, duration int, threads bool, stdin io.Reader, stdout io.Writer) error {
	out := &emitter{w: stdout}
	conn, err := net.DialTimeout("tcp", fmt.Sprintf("127.0.0.1:%d", port), 3*time.Second)
	if err != nil {
		return fmt.Errorf("Arthas 连接不可用，请重新连接目标进程")
	}
	defer conn.Close()
	c := &console{conn: conn}
	hello, cancel := context.WithTimeout(ctx, 5*time.Second)
	_, err = c.read(hello, nil)
	cancel()
	if err != nil {
		return fmt.Errorf("读取 Arthas 会话失败")
	}
	// Verify the endpoint belongs to the selected PID before any enhancement.
	verify, cancel := context.WithTimeout(ctx, 5*time.Second)
	identity, err := c.command(verify, "jvm", nil)
	cancel()
	if err != nil || !regexp.MustCompile(`(?m)MACHINE-NAME\s+`+strconv.Itoa(pid)+`@`).MatchString(identity) {
		return fmt.Errorf("Arthas 会话与所选进程不匹配，请重新连接")
	}
	stop := make(chan struct{})
	var once sync.Once
	go func() {
		scanner := bufio.NewScanner(stdin)
		scanner.Buffer(make([]byte, 4096), 8192)
		for scanner.Scan() {
			var m struct {
				Type string `json:"type"`
			}
			if json.Unmarshal(scanner.Bytes(), &m) == nil && m.Type == "stop" {
				once.Do(func() { close(stop) })
				return
			}
		}
		once.Do(func() { close(stop) })
	}()
	// Profiler preparation has its own bounds; measure sampling from successful
	// start rather than from the beginning of the handshake.
	taskCtx, taskCancel := context.WithCancel(ctx)
	defer taskCancel()
	go func() {
		select {
		case <-stop:
			taskCancel()
		case <-taskCtx.Done():
		}
	}()
	if mode == "profiler" {
		if filepath.Base(output) != output || !regexp.MustCompile(`^[a-zA-Z0-9_-]{16,80}\.html$`).MatchString(output) {
			return fmt.Errorf("采样输出名称无效")
		}
		executable, e := os.Executable()
		if e != nil {
			return e
		}
		output = filepath.Join(filepath.Dir(executable), "results", output)
		check, cancel := context.WithTimeout(taskCtx, 5*time.Second)
		status, e := c.command(check, "profiler status", nil)
		cancel()
		if e != nil {
			return e
		}
		if !strings.Contains(status, "not active") {
			return fmt.Errorf("目标 JVM 已有采样任务，请结束原任务后重试")
		}
		if e = os.MkdirAll(filepath.Dir(output), 0700); e != nil {
			return fmt.Errorf("采样目录不可写")
		}
		_, e = os.Lstat(output)
		if e == nil {
			return fmt.Errorf("采样输出文件已存在")
		}
		defer os.Remove(output)
		start := "profiler start -e " + eventName + " --timeout " + strconv.Itoa(duration+10) + "s -f " + output
		if threads {
			start += " --threads"
		}
		if taskCtx.Err() != nil {
			out.send("stopped", "采样启动已取消", "")
			return nil
		}
		// Finish the bounded start acknowledgment even when Stop arrives here.
		// Otherwise an acknowledged native start can outlive its cancelled read.
		startCtx, cc := context.WithTimeout(context.WithoutCancel(taskCtx), 8*time.Second)
		result, e := c.command(startCtx, start, nil)
		cc()
		if e != nil {
			return e
		}
		if msg := failure(result); msg != "" {
			return fmt.Errorf("%s", msg)
		}
		if !strings.Contains(result, "Profiling started") {
			return fmt.Errorf("目标 JVM 未确认开始采样")
		}
		out.send("running", "采样已开始", "")
		// Only stop a profiler we successfully started. A native timeout is a second
		// safety net if the platform or relay disappears while sampling.
		_ = wait(taskCtx, time.Duration(duration)*time.Second)
		cleanup, cc := context.WithTimeout(context.Background(), 8*time.Second)
		result, e = c.command(cleanup, "profiler stop -f "+output, nil)
		cc()
		if e != nil {
			return fmt.Errorf("采样停止确认失败：%w", e)
		}
		if msg := failure(result); msg != "" && !strings.Contains(msg, "not started") {
			return fmt.Errorf("%s", msg)
		}
		file, e := os.Open(output)
		if e != nil {
			return fmt.Errorf("采样结果文件未生成")
		}
		defer file.Close()
		st, e := file.Stat()
		if e != nil || !st.Mode().IsRegular() || st.Size() > 8<<20 {
			return fmt.Errorf("采样结果文件无效或超过 8 MiB")
		}
		html, e := io.ReadAll(io.LimitReader(file, 8<<20))
		if e != nil || !strings.Contains(strings.ToLower(string(html)), "<html") {
			return fmt.Errorf("采样结果不是有效 HTML")
		}
		out.send("result", string(html), "")
		select {
		case <-stop:
			out.send("stopped", "采样已停止，已返回当前结果", "")
		default:
			out.send("completed", "采样完成", "")
		}
		return nil
	}
	methodCtx, methodCancel := context.WithTimeout(taskCtx, time.Duration(duration)*time.Second)
	defer methodCancel()
	running := false
	var seen strings.Builder
	result, e := c.command(methodCtx, command, func(s string) {
		out.send("output", s, "")
		if !running {
			seen.WriteString(s)
		}
		if !running && affected.MatchString(ansi.ReplaceAllString(seen.String(), "")) {
			running = true
			out.send("running", "诊断命令已开始", "")
		}
	})
	if e != nil {
		// Ctrl+C goes to Arthas over this same connection, not to the business JVM.
		_ = c.write("\x03")
		cleanup, cc := context.WithTimeout(context.Background(), 5*time.Second)
		_, cleanupErr := c.read(cleanup, nil)
		cc()
		if cleanupErr != nil {
			return fmt.Errorf("诊断停止确认失败，请查看任务状态")
		}
		if methodCtx.Err() == nil {
			return e
		}
		select {
		case <-stop:
			out.send("stopped", "诊断已停止", "")
		default:
			out.send("stopped", "达到诊断时限，已停止", "")
		}
		return nil
	}
	if e != nil {
		return e
	}
	if msg := failure(result); msg != "" {
		return fmt.Errorf("%s", msg)
	}
	if !running && strings.Contains(result, "Affect(class count:") {
		out.send("running", "诊断命令已开始", "")
	}
	out.send("completed", "诊断完成", "")
	return nil
}
func main() {
	port := flag.Int("port", 3659, "")
	pid := flag.Int("pid", 1, "")
	mode := flag.String("mode", "trace", "")
	command := flag.String("command", "", "")
	ev := flag.String("event", "wall", "")
	file := flag.String("output", "", "")
	duration := flag.Int("duration", 120, "")
	threads := flag.Bool("threads", false, "")
	flag.Parse()
	if *port < 1024 || *port > 65535 || *pid < 1 || *duration < 1 || *duration > 180 || !strings.Contains("|trace|watch|monitor|profiler|", "|"+*mode+"|") {
		(&emitter{w: os.Stdout}).send("failed", "诊断参数无效", "INVALID_ARGUMENT")
		os.Exit(1)
	}
	if *mode == "profiler" && (*file == "" || !strings.Contains("|cpu|wall|alloc|lock|", "|"+*ev+"|")) {
		(&emitter{w: os.Stdout}).send("failed", "采样参数无效", "INVALID_ARGUMENT")
		os.Exit(1)
	}
	ctx, cancel := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer cancel()
	if e := run(ctx, *port, *pid, *mode, *command, *ev, *file, *duration, *threads, os.Stdin, os.Stdout); e != nil {
		(&emitter{w: os.Stdout}).send("failed", e.Error(), "COMMAND_FAILED")
		os.Exit(1)
	}
}
