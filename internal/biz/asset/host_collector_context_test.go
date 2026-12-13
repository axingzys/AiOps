package asset

import (
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"net"
	"testing"
	"time"

	"golang.org/x/crypto/ssh"
)

type inspectionContextCredentialRepo struct{ CredentialRepo }

func (r inspectionContextCredentialRepo) GetByIDDecrypted(context.Context, uint) (*Credential, error) {
	return &Credential{Type: "password", Password: "test"}, nil
}

func TestSSHHostCollectionClosesConnectionAtInspectionDeadline(t *testing.T) {
	_, key, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	signer, err := ssh.NewSignerFromKey(key)
	if err != nil {
		t.Fatal(err)
	}
	config := &ssh.ServerConfig{NoClientAuth: true}
	config.AddHostKey(signer)
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer listener.Close()
	serverDone := make(chan struct{})
	go func() {
		defer close(serverDone)
		conn, err := listener.Accept()
		if err != nil {
			return
		}
		defer conn.Close()
		_ = conn.SetDeadline(time.Now().Add(2 * time.Second))
		server, channels, requests, err := ssh.NewServerConn(conn, config)
		if err != nil {
			return
		}
		defer server.Close()
		go ssh.DiscardRequests(requests)
		for ch := range channels {
			channel, requests, err := ch.Accept()
			if err != nil {
				return
			}
			defer channel.Close()
			for range requests { // Leave collection commands blocked until canceled.
			}
		}
	}()
	ctx, cancel := context.WithTimeout(context.Background(), 150*time.Millisecond)
	defer cancel()
	uc := &HostUseCase{credentialRepo: inspectionContextCredentialRepo{}}
	collector := &sshHostCollector{useCase: uc}
	port := listener.Addr().(*net.TCPAddr).Port
	started := time.Now()
	_, err = collector.Collect(ctx, &Host{IP: "127.0.0.1", Port: port, SSHUser: "test", CredentialID: 1, ManagementMode: ManagementModeSSH})
	if err == nil || ctx.Err() != context.DeadlineExceeded {
		t.Fatalf("collection = %v; context = %v, want canceled collection", err, ctx.Err())
	}
	if time.Since(started) > time.Second {
		t.Fatal("collection waited for the server instead of the operation deadline")
	}
	select {
	case <-serverDone:
	case <-time.After(time.Second):
		t.Fatal("deadline did not close the SSH collection connection")
	}
}
