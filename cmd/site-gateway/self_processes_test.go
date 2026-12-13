package main

import (
	"context"
	"encoding/json"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/ydcloud-dy/opshub/pkg/agentgateway"
	"github.com/ydcloud-dy/opshub/pkg/agentprocess"
)

func TestSanitizeSelfCommandRedactsSecrets(t *testing.T) {
	raw := "app.exe --token=secret123 --password topsecret --normal=ok"
	got := sanitizeSelfCommand(raw)
	if strings.Contains(got, "secret123") || strings.Contains(got, "topsecret") {
		t.Fatalf("secret leaked in %q", got)
	}
	if !strings.Contains(got, "--normal=ok") {
		t.Fatalf("non-secret flag dropped from %q", got)
	}
}

func TestCollectSelfListeningPortsFindsActiveListener(t *testing.T) {
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("net.Listen() error = %v", err)
	}
	defer ln.Close()
	port := ln.Addr().(*net.TCPAddr).Port

	ports := collectSelfListeningPorts(context.Background())
	if ports == nil {
		t.Fatal("collectSelfListeningPorts() returned nil slice")
	}
	found := false
	for _, item := range ports {
		if item.Port == port {
			found = true
			break
		}
	}
	if !found {
		t.Fatalf("listening port %d not found in %+v", port, ports)
	}
}

func TestGatewayExecuteSelfProcessSnapshot(t *testing.T) {
	var (
		mu         sync.Mutex
		lastResult agentgateway.Result
		called     bool
	)
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		defer mu.Unlock()
		called = true
		var parsed agentgateway.Result
		_ = json.NewDecoder(r.Body).Decode(&parsed)
		lastResult = parsed
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"code":0,"data":null}`))
	}))
	defer server.Close()
	upstream, _ := url.Parse(server.URL)

	gw := &gateway{
		identity: agentgateway.Identity{ID: 3, URL: "https://10.42.188.93:18443", Token: "tok"},
		upstream: upstream,
		http:     server.Client(),
	}
	gw.selfHostID.Store(102)

	// 1. Mismatched host ID is rejected without collecting.
	gw.execute(context.Background(), &agentgateway.Assignment{
		ID:       1,
		Lease:    "lease-1",
		Deadline: time.Now().Add(20 * time.Second),
		Action:   agentgateway.ActionSelfProcessSnapshot,
		HostID:   999,
		SiteURL:  gw.identity.URL,
	})
	mu.Lock()
	mismatchErr := lastResult.Error
	mu.Unlock()
	if !called || mismatchErr == "" {
		t.Fatalf("expected mismatch error, called=%v result=%+v", called, lastResult)
	}

	// 2. Matching self host ID collects a valid full process snapshot containing current PID.
	gw.execute(context.Background(), &agentgateway.Assignment{
		ID:       2,
		Lease:    "lease-2",
		Deadline: time.Now().Add(20 * time.Second),
		Action:   agentgateway.ActionSelfProcessSnapshot,
		HostID:   102,
		SiteURL:  gw.identity.URL,
	})
	mu.Lock()
	res := lastResult
	mu.Unlock()
	if res.Error != "" {
		t.Fatalf("unexpected error executing self process snapshot: %s", res.Error)
	}
	var snap agentprocess.Snapshot
	if err := json.Unmarshal(res.Snapshot, &snap); err != nil {
		t.Fatalf("unmarshal snapshot: %v", err)
	}
	if !snap.Valid(time.Now()) || len(snap.Items) == 0 {
		t.Fatalf("invalid snapshot: %+v", snap)
	}
	myPID := os.Getpid()
	foundSelf := false
	for _, item := range snap.Items {
		if item.PID == myPID {
			foundSelf = true
			break
		}
	}
	if !foundSelf {
		t.Fatalf("current test PID %d missing from snapshot (%d items)", myPID, len(snap.Items))
	}
}

func TestParseWindowsCIMTime(t *testing.T) {
	tests := []struct {
		name   string
		raw    string
		wantOK bool
		want   time.Time
	}{
		{
			name:   "china_utc_plus_8",
			raw:    "20261210110637.123456+480",
			wantOK: true,
			want:   time.Date(2026, 12, 10, 3, 6, 37, 123456000, time.UTC),
		},
		{
			name:   "negative_offset",
			raw:    "20261210060000.000000-300",
			wantOK: true,
			want:   time.Date(2026, 12, 10, 11, 0, 0, 0, time.UTC),
		},
		{
			name:   "half_hour_offset",
			raw:    "20261210103000.500000+330",
			wantOK: true,
			want:   time.Date(2026, 12, 10, 5, 0, 0, 500000000, time.UTC),
		},
		{name: "wildcard", raw: "**************.******+***", wantOK: false},
		{name: "empty", raw: "", wantOK: false},
		{name: "malformed", raw: "2026-12-10T11:06:37Z", wantOK: false},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			got, ok := parseWindowsCIMTime(tc.raw)
			if ok != tc.wantOK {
				t.Fatalf("parseWindowsCIMTime(%q) ok=%v, want %v (got=%d)", tc.raw, ok, tc.wantOK, got)
			}
			if tc.wantOK && got != tc.want.UnixMilli() {
				t.Fatalf("parseWindowsCIMTime(%q) = %d, want %d", tc.raw, got, tc.want.UnixMilli())
			}
		})
	}
}
