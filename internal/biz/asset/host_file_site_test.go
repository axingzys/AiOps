package asset

import (
	"archive/zip"
	"bytes"
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"fmt"
	"io"
	"net"
	"os"
	"path/filepath"
	"strconv"
	"sync/atomic"
	"testing"
	"time"

	"github.com/pkg/sftp"
	"golang.org/x/crypto/ssh"
	"gorm.io/gorm"
)

type fileSiteGatewayRepo struct {
	AgentSiteGatewayRepo
	gateway *AgentSiteGateway
}

func (r fileSiteGatewayRepo) GetGateway(context.Context, uint) (*AgentSiteGateway, error) {
	return r.gateway, nil
}

func TestHostFilesThroughSiteGatewayAndDirectSSH(t *testing.T) {
	for _, viaSite := range []bool{true, false} {
		t.Run(fmt.Sprintf("site=%t", viaSite), func(t *testing.T) {
			address, key := serveFileFixture(t)
			ip, portText, _ := net.SplitHostPort(address)
			port, _ := strconv.Atoi(portText)
			host := &Host{Model: gorm.Model{ID: 101}, IP: ip, Port: port, SSHUser: "test", CredentialID: 1, OSType: OSTypeLinux}
			repo := &capabilityHostRepo{host: host}
			uc := &HostUseCase{hostRepo: repo, credentialRepo: inspectionContextCredentialRepo{}}
			var verified atomic.Int32
			if viaSite {
				// This target cannot reach the fixture directly. Only the site stream
				// broker can connect it, exercising the actual file routing boundary.
				host.IP, host.Port, host.AgentSiteGatewayID = "192.0.2.95", 11122, 3
				now, runtime := time.Now(), "file-site-runtime"
				gateway := &AgentSiteGateway{ID: 3, Name: "file-site", Enabled: true, LastSeenAt: &now, RuntimeHash: &runtime}
				agent := &AgentUseCase{hostRepo: repo, siteGatewayRepo: fileSiteGatewayRepo{gateway: gateway}}
				uc.SetAgentSiteGateway(agent)
				uc.SetSiteFileHostKeyCallback(func(_ context.Context, hostID uint, expectedAddress string) ssh.HostKeyCallback {
					return func(actualAddress string, _ net.Addr, actualKey ssh.PublicKey) error {
						if hostID != host.ID || expectedAddress != "192.0.2.95:11122" || actualAddress != expectedAddress || !bytes.Equal(actualKey.Marshal(), key.Marshal()) {
							return fmt.Errorf("unexpected site SSH identity")
						}
						verified.Add(1)
						return nil
					}
				})
				ctx, cancel := context.WithCancel(context.Background())
				t.Cleanup(cancel)
				go func() {
					ticker := time.NewTicker(time.Millisecond)
					defer ticker.Stop()
					for {
						select {
						case <-ctx.Done():
							return
						case <-ticker.C:
							assignment := agent.ClaimSiteTerminal(gateway)
							if assignment == nil {
								continue
							}
							_ = agent.AttachSiteStream(ctx, gateway, assignment.Lease, assignment.Action, func(openCtx context.Context, deadline time.Time) (net.Conn, error) {
								return (&net.Dialer{Deadline: deadline}).DialContext(openCtx, "tcp", address)
							})
						}
					}
				}()
			}
			ctx, cancel := context.WithTimeout(context.Background(), 8*time.Second)
			defer cancel()
			directory := t.TempDir()
			result, err := uc.UploadFile(ctx, host.ID, bytes.NewBufferString("site transfer\n"), directory, "fixture.txt", "error")
			if err != nil || result == nil || !result.Atomic {
				t.Fatalf("upload result=%+v err=%v", result, err)
			}
			entries, err := uc.ListFiles(ctx, host.ID, directory)
			if err != nil || len(entries) != 1 || entries[0].Name != "fixture.txt" {
				t.Fatalf("listing=%+v err=%v", entries, err)
			}
			var downloaded bytes.Buffer
			remotePath := filepath.Join(directory, "fixture.txt")
			if err := uc.DownloadFile(ctx, host.ID, remotePath, &downloaded); err != nil || downloaded.String() != "site transfer\n" {
				t.Fatalf("download=%q err=%v", downloaded.String(), err)
			}
			var archive bytes.Buffer
			if err := uc.DownloadFile(ctx, host.ID, directory, &archive); err != nil {
				t.Fatal(err)
			}
			reader, err := zip.NewReader(bytes.NewReader(archive.Bytes()), int64(archive.Len()))
			if err != nil || len(reader.File) != 1 {
				t.Fatalf("archive err=%v", err)
			}
			file, err := reader.File[0].Open()
			if err != nil {
				t.Fatal(err)
			}
			content, err := io.ReadAll(file)
			_ = file.Close()
			if err != nil || string(content) != downloaded.String() {
				t.Fatalf("archive content=%q err=%v", content, err)
			}
			if err := uc.DeleteFile(ctx, host.ID, remotePath); err != nil {
				t.Fatal(err)
			}
			if _, err := os.Stat(remotePath); !os.IsNotExist(err) {
				t.Fatalf("delete err=%v", err)
			}
			if _, err := uc.ListFiles(ctx, host.ID, remotePath); err == nil {
				t.Fatal("missing directory returned success")
			}
			if viaSite && verified.Load() != 6 {
				t.Fatalf("site host verification count=%d", verified.Load())
			}
		})
	}
}

func serveFileFixture(t *testing.T) (string, ssh.PublicKey) {
	t.Helper()
	_, privateKey, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	signer, err := ssh.NewSignerFromKey(privateKey)
	if err != nil {
		t.Fatal(err)
	}
	config := &ssh.ServerConfig{PasswordCallback: func(metadata ssh.ConnMetadata, password []byte) (*ssh.Permissions, error) {
		if metadata.User() != "test" || string(password) != "test" {
			return nil, fmt.Errorf("invalid fixture credential")
		}
		return nil, nil
	}}
	config.AddHostKey(signer)
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = listener.Close() })
	go func() {
		for {
			conn, err := listener.Accept()
			if err != nil {
				return
			}
			go func() {
				defer conn.Close()
				server, channels, requests, err := ssh.NewServerConn(conn, config)
				if err != nil {
					return
				}
				defer server.Close()
				go ssh.DiscardRequests(requests)
				for pending := range channels {
					channel, requests, err := pending.Accept()
					if err != nil {
						return
					}
					go func() {
						defer channel.Close()
						for request := range requests {
							var subsystem struct{ Name string }
							if request.Type != "subsystem" || ssh.Unmarshal(request.Payload, &subsystem) != nil || subsystem.Name != "sftp" {
								_ = request.Reply(false, nil)
								continue
							}
							_ = request.Reply(true, nil)
							filesystem, err := sftp.NewServer(channel)
							if err == nil {
								_ = filesystem.Serve()
								_ = filesystem.Close()
							}
							return
						}
					}()
				}
			}()
		}
	}()
	return listener.Addr().String(), signer.PublicKey()
}
