package main

import (
	"bufio"
	"bytes"
	"context"
	"fmt"
	"io"
	"net"
	"os"
	"strings"
	"testing"
	"time"
)

func TestTelnetFragmentedNegotiation(t *testing.T) {
	a, b := net.Pipe()
	defer a.Close()
	defer b.Close()
	var replies bytes.Buffer
	done := make(chan struct{})
	go func() { io.Copy(&replies, b); close(done) }()
	d := telnet{conn: a}
	var out []byte
	for _, v := range []byte{255, 253, 31, 'a', 255, 250, 24, 1, 255, 240, 'b', 0} {
		out = append(out, d.decode([]byte{v})...)
	}
	a.Close()
	<-done
	if string(out) != "ab" || !bytes.Contains(replies.Bytes(), []byte{255, 250, 31, 32, 0, 0, 50, 255, 240}) {
		t.Fatalf("text=%q negotiation=%x", out, replies.Bytes())
	}
}
func TestPromptAndSemanticFailure(t *testing.T) {
	for _, v := range []string{"The option 'skipJDKMethod' requires a value", "Affect(class count: 0 , method count: 0)", "watch failed, condition is invalid", "[ERROR] AsyncProfiler error: No access to perf events"} {
		if failure(v) == "" {
			t.Fatalf("false success %s", v)
		}
	}
	if failure("Affect(class count: 1 , method count: 1)\nts=... result=@String[ok]") != "" {
		t.Fatal("valid result rejected")
	}
	a, b := net.Pipe()
	defer a.Close()
	defer b.Close()
	go func() {
		for _, s := range []string{"value\r\n", "\xe4", "\xb8", "\xad", "\xe6", "\x96", "\x87", "\r\n\x1b[32m[arth", "as@1]$\x1b[0m "} {
			b.Write([]byte(s))
		}
	}()
	ctx, cancel := context.WithTimeout(context.Background(), time.Second)
	defer cancel()
	out, err := (&console{conn: a}).read(ctx, nil)
	if err != nil || !strings.Contains(out, "中文") {
		t.Fatal(out, err)
	}
}

// Stop can arrive after the start command was sent but before its prompt. The
// relay must consume that acknowledgment and stop its own native sampler.
func TestProfilerStopDuringStart(t *testing.T) {
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer listener.Close()
	reader, writer := io.Pipe()
	defer reader.Close()
	defer writer.Close()
	serverDone := make(chan error, 1)
	go func() {
		conn, e := listener.Accept()
		if e != nil {
			serverDone <- e
			return
		}
		defer conn.Close()
		conn.SetDeadline(time.Now().Add(5 * time.Second))
		io.WriteString(conn, "[arthas@1]$ ")
		scanner := bufio.NewScanner(conn)
		for scanner.Scan() {
			line := scanner.Text()
			switch {
			case strings.HasPrefix(line, "jvm"):
				io.WriteString(conn, "MACHINE-NAME 1@fixture\r\n[arthas@1]$ ")
			case strings.HasPrefix(line, "profiler status"):
				io.WriteString(conn, "Profiler is not active\r\n[arthas@1]$ ")
			case strings.HasPrefix(line, "profiler start"):
				io.WriteString(writer, "{\"type\":\"stop\"}\n")
				time.Sleep(30 * time.Millisecond)
				io.WriteString(conn, "Profiling started\r\n[arthas@1]$ ")
			case strings.HasPrefix(line, "profiler stop"):
				path := strings.Fields(line)[3]
				os.WriteFile(path, []byte("<html>samples: 1</html>"), 0600)
				io.WriteString(conn, "OK\r\n[arthas@1]$ ")
				serverDone <- nil
				return
			default:
				serverDone <- fmt.Errorf("unexpected command %s", line)
				return
			}
		}
		serverDone <- scanner.Err()
	}()
	var output bytes.Buffer
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	err = run(ctx, listener.Addr().(*net.TCPAddr).Port, 1, "profiler", "", "wall", strings.Repeat("f", 32)+".html", 2, false, reader, &output)
	if err != nil {
		t.Fatal(err, output.String())
	}
	if err = <-serverDone; err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(output.String(), `"type":"stopped"`) {
		t.Fatal(output.String())
	}
}
