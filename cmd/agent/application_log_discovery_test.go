//go:build linux

package main

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"testing"

	"github.com/ydcloud-dy/opshub/pkg/agentlogs"
)

func TestDiscoverApplicationLogsNestedAndLegacy(t *testing.T) {
	root, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	writeLog := func(dir string) {
		t.Helper()
		if err := os.MkdirAll(dir, 0755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(dir, "log_error.log"), []byte("sample\n"), 0600); err != nil {
			t.Fatal(err)
		}
	}
	link := func(target, name string) {
		t.Helper()
		if err := os.Symlink(target, name); err != nil {
			t.Fatal(err)
		}
	}
	for i := 1; i <= 14; i++ {
		writeLog(filepath.Join(root, fmt.Sprintf("twms-service-%02d", i), "package", "logs"))
	}
	writeLog(filepath.Join(root, "twms-legacy", "logs"))
	writeLog(filepath.Join(root, "other-service", "package", "logs"))
	first := filepath.Join(root, "twms-service-01", "package")
	link(filepath.Join(root, "twms-service-01"), filepath.Join(root, "twms-service-link"))
	if err := os.MkdirAll(filepath.Join(root, "twms-package-link"), 0755); err != nil {
		t.Fatal(err)
	}
	link(first, filepath.Join(root, "twms-package-link", "package"))
	if err := os.MkdirAll(filepath.Join(root, "twms-logs-link", "package"), 0755); err != nil {
		t.Fatal(err)
	}
	link(filepath.Join(first, "logs"), filepath.Join(root, "twms-logs-link", "package", "logs"))
	link(filepath.Join(first, "logs", "log_error.log"), filepath.Join(first, "logs", "log_link.log"))

	for _, tc := range []struct {
		subdir string
		count  int
		first  string
	}{{"logs", 1, "twms-legacy"}, {"package/logs", 14, "twms-service-01"}} {
		t.Run(tc.subdir, func(t *testing.T) {
			request := agentlogs.DiscoveryRequest{Root: root + "/", ServicePattern: "twms-*", LogSubdir: tc.subdir}
			result := discoverApplicationLogs(context.Background(), request)
			if result.Error != "" || len(result.Candidates) != tc.count {
				t.Fatalf("unexpected result: error=%q, candidates=%d", result.Error, len(result.Candidates))
			}
			if result.Candidates[0].Application != tc.first {
				t.Fatalf("unexpected first service: %s", result.Candidates[0].Application)
			}
			for _, row := range result.Candidates {
				if row.Directory != filepath.Join(root, row.Application, tc.subdir) || row.Error != "" || row.Profile != "java" || len(row.Files) != 1 || row.Files[0].Name != "log_error.log" {
					t.Errorf("unexpected candidate: %+v", row)
				}
			}
		})
	}
}
