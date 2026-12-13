package asset

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math"
	"net"
	"os/exec"
	"runtime"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"golang.org/x/crypto/ssh"
)

func terminalMonitorFixture(user, idle, recv, sent uint64, uptime float64) string {
	return fmt.Sprintf(`__OPSHUB_MONITOR_stat__
cpu %d 0 0 %d 0 0 0 0 99 0
cpu0 1 0 0 1 0 0 0 0
cpu1 1 0 0 1 0 0 0 0
__OPSHUB_MONITOR_load__
0.25 0.5 0.75 1/100 4
__OPSHUB_MONITOR_uptime__
%.2f 50.0
__OPSHUB_MONITOR_memory__
MemTotal: 1000 kB
MemFree: 100 kB
MemAvailable: 400 kB
Buffers: 50 kB
Cached: 200 kB
SReclaimable: 80 kB
Shmem: 20 kB
SwapTotal: 500 kB
SwapFree: 400 kB
__OPSHUB_MONITOR_network__
Inter-| Receive | Transmit
 face |bytes packets errs drop fifo frame compressed multicast|bytes packets errs drop fifo colls carrier compressed
eth0: %d 0 0 0 0 0 0 0 %d 0 0 0 0 0 0 0
__OPSHUB_MONITOR_hostname__
test-host
__OPSHUB_MONITOR_os__
"Debian GNU/Linux"
__OPSHUB_MONITOR_architecture__
x86_64
__OPSHUB_MONITOR_kernel__
6.1.0
__OPSHUB_MONITOR_disks__
Filesystem Type 1024-blocks Used Available Capacity Mounted on
/dev/vda1 ext4 1000 500 450 53%% /
/dev/vdb1 xfs 2000 1000 1000 50%% /data with spaces
tmpfs tmpfs 100 20 80 20%% /run
__OPSHUB_MONITOR_disk_status__
0
`, user, idle, uptime, recv, sent)
}

func TestTerminalMonitorCounterRatesAndMemoryMeaning(t *testing.T) {
	now := time.Now().UTC()
	first, counters, err := parseTerminalMonitorSample(terminalMonitorFixture(100, 900, 1000, 2000, 100), now, nil)
	if err != nil {
		t.Fatal(err)
	}
	if first.CPU.UsagePercent != nil || first.Network[0].ReceiveBytesPerSecond != nil {
		t.Fatal("first sample must not invent zero usage/rates")
	}
	if first.Memory.UsedBytes != 600*1024 || first.Memory.AvailableBytes != 400*1024 || first.Memory.CachedBytes != 260*1024 || first.Memory.SwapUsedBytes != 100*1024 {
		t.Fatalf("incorrect available/cached/swap semantics: %+v", first.Memory)
	}
	if len(first.Disks) != 2 || first.Disks[1].Mount != "/data with spaces" || first.Disks[0].UsagePercent != 53 {
		t.Fatalf("incorrect disk parsing: %+v", first.Disks)
	}
	// Receipt time includes a slow filesystem query; rates must use remote uptime.
	second, _, err := parseTerminalMonitorSample(terminalMonitorFixture(125, 975, 1300, 2600, 103), now.Add(5*time.Second), counters)
	if err != nil {
		t.Fatal(err)
	}
	if *second.CPU.UsagePercent != 25 || *second.Network[0].ReceiveBytesPerSecond != 100 || *second.Network[0].TransmitBytesPerSecond != 200 {
		t.Fatalf("incorrect delta metrics: %+v %+v", second.CPU, second.Network)
	}
	reset, _, err := parseTerminalMonitorSample(terminalMonitorFixture(1, 9, 10, 20, 1), now.Add(6*time.Second), counters)
	if err != nil {
		t.Fatal(err)
	}
	if reset.CPU.UsagePercent != nil || reset.Network[0].ReceiveBytesPerSecond != nil {
		t.Fatal("host reboot must reset baselines")
	}
}

func TestTerminalMonitorMissingUptimeRequiresNewNetworkBaseline(t *testing.T) {
	now := time.Now().UTC()
	_, previous, err := parseTerminalMonitorSample(terminalMonitorFixture(100, 900, 1000, 2000, 100), now, nil)
	if err != nil {
		t.Fatal(err)
	}
	missingUptime := strings.Replace(terminalMonitorFixture(125, 975, 1300, 2600, 103), "__OPSHUB_MONITOR_uptime__\n103.00 50.0\n", "__OPSHUB_MONITOR_uptime__\n", 1)
	missing, previous, err := parseTerminalMonitorSample(missingUptime, now.Add(3*time.Second), previous)
	if err != nil {
		t.Fatal(err)
	}
	if previous.uptimeValid || missing.Network[0].ReceiveBytesPerSecond != nil || missing.Network[0].TransmitBytesPerSecond != nil {
		t.Fatal("missing uptime must not be used to compute network rates")
	}
	if missing.CPU.UsagePercent == nil || *missing.CPU.UsagePercent != 25 {
		t.Fatal("missing uptime must not be mistaken for a reboot and invalidate valid CPU counters")
	}
	recovered, previous, err := parseTerminalMonitorSample(terminalMonitorFixture(150, 1050, 1600, 3200, 106), now.Add(6*time.Second), previous)
	if err != nil {
		t.Fatal(err)
	}
	if !previous.uptimeValid || recovered.Network[0].ReceiveBytesPerSecond != nil || recovered.Network[0].TransmitBytesPerSecond != nil {
		t.Fatal("first recovered uptime must establish a baseline instead of using uptime since boot as elapsed time")
	}
	stable, _, err := parseTerminalMonitorSample(terminalMonitorFixture(175, 1125, 1900, 3800, 109), now.Add(9*time.Second), previous)
	if err != nil {
		t.Fatal(err)
	}
	if stable.Network[0].ReceiveBytesPerSecond == nil || *stable.Network[0].ReceiveBytesPerSecond != 100 || stable.Network[0].TransmitBytesPerSecond == nil || *stable.Network[0].TransmitBytesPerSecond != 200 {
		t.Fatalf("network rates must resume after two valid uptime samples: %+v", stable.Network)
	}
}

func TestTerminalMonitorFullFilesystemDoesNotHideOtherDisks(t *testing.T) {
	data := strings.Replace(terminalMonitorFixture(100, 900, 1000, 2000, 100), "/dev/vda1 ext4 1000 500 450 53% /", "/dev/vda1 ext4 1000 1050 -50 106% /", 1)
	snapshot, _, err := parseTerminalMonitorSample(data, time.Now(), nil)
	if err != nil {
		t.Fatal(err)
	}
	if snapshot.Errors["disks"] != "" || len(snapshot.Disks) != 2 {
		t.Fatalf("full filesystem must remain visible alongside healthy mounts: %+v", snapshot)
	}
	full, healthy := snapshot.Disks[0], snapshot.Disks[1]
	if full.AvailableBytes != 0 || full.UsagePercent != 100 || full.UsedBytes != 1050*1024 || full.TotalBytes != 1000*1024 {
		t.Fatalf("full disk display must clamp only availability and percentage, preserving real capacities: %+v", full)
	}
	if healthy.AvailableBytes != 1000*1024 || healthy.UsagePercent != 50 {
		t.Fatalf("healthy mount changed: %+v", healthy)
	}
}

func TestTerminalMonitorMalformedSectionsRemainUnavailable(t *testing.T) {
	data := terminalMonitorFixture(100, 900, 1000, 2000, 100)
	data = strings.Replace(data, "0.25 0.5 0.75", "NaN 0.5 0.75", 1)
	data = strings.Replace(data, "MemTotal: 1000", "MemTotal: nope", 1)
	data = strings.Replace(data, "eth0: 1000", "eth0: -1", 1)
	data = strings.Replace(data, "__OPSHUB_MONITOR_disk_status__\n0", "__OPSHUB_MONITOR_disk_status__\n124", 1)
	snapshot, _, err := parseTerminalMonitorSample(data, time.Now(), nil)
	if err != nil {
		t.Fatal(err)
	}
	if snapshot.CPU != nil || snapshot.Memory != nil || len(snapshot.Network) != 0 || len(snapshot.Disks) != 0 || len(snapshot.Errors) != 4 {
		t.Fatalf("unavailable fields must not become zero-valued metrics: %+v", snapshot)
	}
	if _, _, err := parseTerminalMonitorSample("__OPSHUB_MONITOR_UNSUPPORTED__\n", time.Now(), nil); !errors.Is(err, errTerminalMonitorUnsupported) {
		t.Fatalf("unsupported platform: %v", err)
	}
	if _, _, err := parseTerminalMonitorSample(strings.Repeat("x", terminalMonitorOutputLimit+1), time.Now(), nil); !errors.Is(err, errTerminalMonitorOutputLimit) {
		t.Fatalf("output cap: %v", err)
	}
	if got := terminalMonitorCappedSum(math.MaxUint64, math.MaxUint64, 1); got != math.MaxUint64 {
		t.Fatal("overflow in capped counter addition")
	}
}

func TestTerminalMonitorCachesStaticAndDiskData(t *testing.T) {
	var commands []string
	c := &terminalMonitorCollector{execute: func(_ context.Context, command string) ([]byte, error) {
		commands = append(commands, command)
		data := terminalMonitorFixture(100, 900, 1000, 2000, 100)
		if len(commands) > 1 {
			data = strings.Split(data, "__OPSHUB_MONITOR_hostname__")[0]
		}
		return []byte(data), nil
	}}
	first, err := c.collect(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	second, err := c.collect(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(commands[0], "df -P") || strings.Contains(commands[1], "df -P") || strings.Contains(commands[1], "/etc/os-release") {
		t.Fatalf("unexpected collection cadence: %v", commands)
	}
	if second.System.Hostname != "test-host" || len(second.Disks) != 2 || !second.DisksSampledAt.Equal(*first.DisksSampledAt) {
		t.Fatalf("cached data lost: %+v", second)
	}
	c.diskAttempt = time.Now().Add(-31 * time.Second)
	if _, err := c.collect(context.Background()); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(commands[2], "df -P") {
		t.Fatal("disk data must refresh after 30 seconds")
	}
}

func TestTerminalMonitorIncompleteStaticInfoRetriesAndEmptyDisksStayArrays(t *testing.T) {
	var commands []string
	c := &terminalMonitorCollector{execute: func(_ context.Context, command string) ([]byte, error) {
		commands = append(commands, command)
		data := strings.Replace(terminalMonitorFixture(100, 900, 1000, 2000, 100), "__OPSHUB_MONITOR_hostname__\ntest-host", "__OPSHUB_MONITOR_hostname__\n", 1)
		data = strings.ReplaceAll(data, "/dev/vda1 ext4", "tmpfs tmpfs")
		data = strings.ReplaceAll(data, "/dev/vdb1 xfs", "tmpfs tmpfs")
		return []byte(data), nil
	}}
	first, err := c.collect(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if c.system != nil || first.Errors["system"] == "" || first.DisksSampledAt == nil || len(first.Disks) != 0 {
		t.Fatalf("unexpected incomplete/empty state: %+v", first)
	}
	second, err := c.collect(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(commands[1], "/etc/os-release") || strings.Contains(commands[1], "df -P") {
		t.Fatal("retry static fields without recollecting cached empty disks")
	}
	data, err := json.Marshal(second)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(data), `"disks":[]`) {
		t.Fatalf("known empty disks must be an empty array: %s", data)
	}
}

func TestTerminalMonitorLinuxReadOnlyScript(t *testing.T) {
	if runtime.GOOS != "linux" {
		t.Skip("Linux /proc smoke test")
	}
	if _, err := exec.LookPath("sh"); err != nil {
		t.Skip("POSIX shell unavailable")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	c := &terminalMonitorCollector{execute: func(ctx context.Context, command string) ([]byte, error) {
		return exec.CommandContext(ctx, "sh", "-c", command).Output()
	}}
	snapshot, err := c.collect(ctx)
	if err != nil {
		t.Fatal(err)
	}
	for _, section := range []string{"system", "cpu", "memory", "network"} {
		if message := snapshot.Errors[section]; message != "" {
			t.Fatalf("real read-only script failed for %s: %s", section, message)
		}
	}
	if snapshot.CPU == nil || snapshot.CPU.Cores == 0 || snapshot.Memory == nil || snapshot.Memory.TotalBytes == 0 || snapshot.System == nil || snapshot.System.UptimeSeconds == 0 {
		t.Fatal("real Linux metrics were not parsed")
	}
	t.Logf("read-only Linux sample: cores=%d, memory=%d bytes, interfaces=%d, local filesystems=%d", snapshot.CPU.Cores, snapshot.Memory.TotalBytes, len(snapshot.Network), len(snapshot.Disks))
}

func receiveTerminalMonitorEvent(t *testing.T, m *terminalMonitor) terminalMonitorEvent {
	t.Helper()
	select {
	case message := <-m.events:
		var event terminalMonitorEvent
		if err := json.Unmarshal(message.data, &event); err != nil {
			t.Fatal(err)
		}
		return event
	case <-time.After(time.Second):
		t.Fatal("monitor event timed out")
	}
	return terminalMonitorEvent{}
}

func TestTerminalMonitorSubscriptionFloodIsThrottledAndStopped(t *testing.T) {
	var calls atomic.Int32
	m := startTerminalMonitor(context.Background(), &terminalMonitorCollector{execute: func(context.Context, string) ([]byte, error) {
		calls.Add(1)
		return []byte(terminalMonitorFixture(100, 900, 1000, 2000, 100)), nil
	}}, 80*time.Millisecond)
	defer m.close()
	m.subscribe(true, "first")
	if event := receiveTerminalMonitorEvent(t, m); event.SubscriptionID != "first" {
		t.Fatal("missing subscription ID")
	}
	for i := 0; i < 200; i++ {
		m.subscribe(true, fmt.Sprint(i))
	}
	m.subscribe(true, "latest")
	if calls.Load() != 1 {
		t.Fatal("changing subscriptions bypassed the sample interval")
	}
	event := receiveTerminalMonitorEvent(t, m)
	if event.SubscriptionID != "latest" || event.Snapshot.CPU.UsagePercent != nil || calls.Load() != 2 {
		t.Fatalf("unexpected replacement sample: %+v calls=%d", event, calls.Load())
	}
	m.subscribe(false, "latest")
	select {
	case <-m.events:
		t.Fatal("disabled monitor emitted another sample")
	case <-time.After(100 * time.Millisecond):
	}
	if calls.Load() != 2 {
		t.Fatal("disabled monitor continued sampling")
	}
}

func TestTerminalMonitorUnsubscribeCancelsInflightSample(t *testing.T) {
	started, cancelled := make(chan struct{}), make(chan struct{})
	m := startTerminalMonitor(context.Background(), &terminalMonitorCollector{execute: func(ctx context.Context, _ string) ([]byte, error) {
		close(started)
		<-ctx.Done()
		close(cancelled)
		return nil, ctx.Err()
	}}, terminalMonitorInterval)
	defer m.close()
	m.subscribe(true, "active")
	<-started
	m.subscribe(false, "active")
	select {
	case <-cancelled:
	case <-time.After(time.Second):
		t.Fatal("unsubscribe did not cancel the pending exec")
	}
	select {
	case <-m.events:
		t.Fatal("cancelled sample leaked to the browser")
	case <-time.After(10 * time.Millisecond):
	}
}

// A real SSH transport exercises exec isolation and unresponsive channel opens.
func terminalMonitorTestSSH(t *testing.T, handle func(ssh.NewChannel)) *ssh.Client {
	t.Helper()
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	signer := terminalTestSigner(t)
	config := &ssh.ServerConfig{NoClientAuth: true}
	config.AddHostKey(signer)
	done := make(chan struct{})
	go func() {
		defer close(done)
		raw, err := listener.Accept()
		if err != nil {
			return
		}
		server, channels, requests, err := ssh.NewServerConn(raw, config)
		if err != nil {
			_ = raw.Close()
			return
		}
		defer server.Close()
		go ssh.DiscardRequests(requests)
		for channel := range channels {
			handle(channel)
		}
	}()
	client, err := ssh.Dial("tcp", listener.Addr().String(), &ssh.ClientConfig{User: "test", HostKeyCallback: ssh.FixedHostKey(signer.PublicKey()), Timeout: time.Second})
	if err != nil {
		listener.Close()
		t.Fatal(err)
	}
	t.Cleanup(func() {
		client.Close()
		listener.Close()
		select {
		case <-done:
		case <-time.After(time.Second):
			t.Error("SSH server did not stop")
		}
	})
	return client
}

func TestTerminalMonitorSSHExecTimeoutPreservesInteractiveConnection(t *testing.T) {
	var ptyRequests atomic.Int32
	client := terminalMonitorTestSSH(t, func(incoming ssh.NewChannel) {
		channel, requests, err := incoming.Accept()
		if err != nil {
			return
		}
		go func() {
			defer channel.Close()
			for req := range requests {
				if req.Type == "pty-req" {
					ptyRequests.Add(1)
				}
				if req.Type != "exec" {
					req.Reply(false, nil)
					continue
				}
				var command struct{ Command string }
				if ssh.Unmarshal(req.Payload, &command) != nil {
					req.Reply(false, nil)
					continue
				}
				req.Reply(true, nil)
				if command.Command == "hang" {
					continue
				}
				io.WriteString(channel, "interactive still works")
				channel.SendRequest("exit-status", false, ssh.Marshal(struct{ Status uint32 }{0}))
				return
			}
		}()
	})
	runner := &terminalMonitorSSHRunner{client: client, pending: make(chan struct{}, 1)}
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Millisecond)
	defer cancel()
	if _, err := runner.execute(ctx, "hang"); !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("wanted isolated monitor timeout, got %v", err)
	}
	session, err := client.NewSession()
	if err != nil {
		t.Fatalf("monitor closed the shared SSH transport: %v", err)
	}
	defer session.Close()
	output, err := session.Output("interactive")
	if err != nil || string(output) != "interactive still works" {
		t.Fatalf("SSH no longer usable: %q %v", output, err)
	}
	if ptyRequests.Load() != 0 {
		t.Fatal("monitor must not allocate a PTY")
	}
}

func TestTerminalMonitorPendingChannelOpenIsBoundedUntilSSHCloses(t *testing.T) {
	var attempts atomic.Int32
	client := terminalMonitorTestSSH(t, func(ssh.NewChannel) { attempts.Add(1) /* intentionally never reply */ })
	runner := &terminalMonitorSSHRunner{client: client, pending: make(chan struct{}, 1)}
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Millisecond)
	defer cancel()
	if _, err := runner.execute(ctx, "ignored"); !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("channel open did not time out: %v", err)
	}
	for i := 0; i < 100; i++ {
		if _, err := runner.execute(context.Background(), "ignored"); !errors.Is(err, errTerminalMonitorBusy) {
			t.Fatalf("unresponsive server allowed another worker: %v", err)
		}
	}
	if attempts.Load() != 1 {
		t.Fatalf("channel-open flood: %d", attempts.Load())
	}
	client.Close()
	deadline := time.After(time.Second)
	for len(runner.pending) != 0 {
		select {
		case <-deadline:
			t.Fatal("pending worker leaked after SSH disconnect")
		case <-time.After(time.Millisecond):
		}
	}
}

func TestTerminalMonitorOutputIsBounded(t *testing.T) {
	buffer := &terminalMonitorBoundedBuffer{limit: 5}
	if n, err := buffer.Write([]byte("12345678")); n != 5 || !errors.Is(err, errTerminalMonitorOutputLimit) || buffer.Len() != 5 {
		t.Fatalf("unbounded output: n=%d len=%d err=%v", n, buffer.Len(), err)
	}
	buffer = &terminalMonitorBoundedBuffer{limit: 5}
	if _, err := io.Copy(buffer, strings.NewReader("12345678")); !errors.Is(err, errTerminalMonitorOutputLimit) || buffer.Len() != 5 {
		t.Fatal("io.Copy bypassed the output cap")
	}
}

func TestTerminalMonitorSSHOutputLimit(t *testing.T) {
	client := terminalMonitorTestSSH(t, func(incoming ssh.NewChannel) {
		channel, requests, err := incoming.Accept()
		if err != nil {
			return
		}
		go func() {
			defer channel.Close()
			for req := range requests {
				if req.Type != "exec" {
					req.Reply(false, nil)
					continue
				}
				req.Reply(true, nil)
				io.WriteString(channel, strings.Repeat("x", terminalMonitorOutputLimit*2))
				channel.SendRequest("exit-status", false, ssh.Marshal(struct{ Status uint32 }{0}))
				return
			}
		}()
	})
	runner := &terminalMonitorSSHRunner{client: client, pending: make(chan struct{}, 1)}
	ctx, cancel := context.WithTimeout(context.Background(), time.Second)
	defer cancel()
	data, err := runner.execute(ctx, "oversized")
	if !errors.Is(err, errTerminalMonitorOutputLimit) || len(data) != terminalMonitorOutputLimit {
		t.Fatalf("SSH output not bounded: bytes=%d err=%v", len(data), err)
	}
}
