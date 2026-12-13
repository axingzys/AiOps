package server

import (
	"io"
	"net/netip"
	"os"
	"path/filepath"
	"testing"
)

func TestLogURLImportAcceptsOnlyPublicAddresses(t *testing.T) {
	for _, value := range []string{"127.0.0.1", "10.10.0.1", "169.254.0.1", "100.64.0.1", "::1", "::ffff:192.168.1.1", "fd00::1", "2001:db8::1", "fe80::1%test"} {
		if isPublicLogImportAddress(netip.MustParseAddr(value)) {
			t.Fatalf("non-public address %s was allowed", value)
		}
	}
	for _, value := range []string{"1.1.1.1", "2606:4700:4700::1111"} {
		if !isPublicLogImportAddress(netip.MustParseAddr(value)) {
			t.Fatalf("public address %s was rejected", value)
		}
	}
}

func TestServerLogImportConfinesFileOpen(t *testing.T) {
	root := t.TempDir()
	outside := filepath.Join(t.TempDir(), "outside.log")
	content := "test import fixture"
	for _, file := range []string{filepath.Join(root, "inside.log"), outside} {
		if err := os.WriteFile(file, []byte(content), 0600); err != nil {
			t.Fatal(err)
		}
	}
	file, err := openServerLogImport(root, filepath.Join(root, "inside.log"))
	if err != nil {
		t.Fatal(err)
	}
	defer file.Close()
	data, err := io.ReadAll(file)
	if err != nil || string(data) != content {
		t.Fatalf("unexpected contents: %q, %v", data, err)
	}
	link := filepath.Join(root, "link.log")
	if err := os.Symlink(outside, link); err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{outside, root, link} {
		if opened, err := openServerLogImport(root, name); err == nil {
			_ = opened.Close()
			t.Fatalf("opened a path outside the approved file scope: %s", name)
		}
	}
}
