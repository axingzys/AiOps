package sshclient

import (
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"errors"
	"net"
	"strconv"
	"testing"
	"time"

	"golang.org/x/crypto/ssh"
)

func TestNewClientContextCancelsStalledHandshake(t *testing.T) {
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer listener.Close()
	done := make(chan struct{})
	go func() {
		defer close(done)
		conn, err := listener.Accept()
		if err == nil {
			defer conn.Close()
			buffer := make([]byte, 1024)
			for {
				if _, err := conn.Read(buffer); err != nil {
					return
				}
			}
		}
	}()
	host, portText, _ := net.SplitHostPort(listener.Addr().String())
	port, _ := strconv.Atoi(portText)
	ctx, cancel := context.WithTimeout(context.Background(), 100*time.Millisecond)
	defer cancel()
	_, err = NewClientContext(ctx, host, port, "test", "test", nil, "")
	if !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("stalled handshake error=%v", err)
	}
	select {
	case <-done:
	case <-time.After(time.Second):
		t.Fatal("canceled handshake leaked connection")
	}
}

func TestNewClientFromConnClosesOwnedTransport(t *testing.T) {
	for _, invalidCredential := range []bool{true, false} {
		t.Run(strconv.FormatBool(invalidCredential), func(t *testing.T) {
			client, peer := net.Pipe()
			defer peer.Close()
			closed := make(chan struct{})
			go func() {
				defer close(closed)
				var buffer [256]byte
				for {
					if _, err := peer.Read(buffer[:]); err != nil {
						return
					}
				}
			}()
			ctx, cancel := context.WithTimeout(context.Background(), 100*time.Millisecond)
			defer cancel()
			var key []byte
			if invalidCredential {
				key = []byte("invalid key")
			}
			_, err := NewClientFromConnContext(ctx, client, "192.0.2.95", 11122, "test", "test", key, "", ssh.InsecureIgnoreHostKey())
			if err == nil || (!invalidCredential && !errors.Is(err, context.DeadlineExceeded)) {
				t.Fatalf("unexpected owned transport error=%v", err)
			}
			select {
			case <-closed:
			case <-time.After(time.Second):
				t.Fatal("owned stream leaked after handshake failure")
			}
		})
	}
}

func TestExecuteWithContextCancelsStalledSessionRequest(t *testing.T) {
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
	done := make(chan struct{})
	go func() {
		defer close(done)
		conn, err := listener.Accept()
		if err != nil {
			return
		}
		defer conn.Close()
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
			for range requests { /* Intentionally never acknowledge exec. */
			}
		}
	}()
	host, portText, _ := net.SplitHostPort(listener.Addr().String())
	port, _ := strconv.Atoi(portText)
	client, err := NewClientContext(context.Background(), host, port, "test", "test", nil, "")
	if err != nil {
		t.Fatal(err)
	}
	defer client.Close()
	_, err = client.ExecuteWithContext(context.Background(), "ignored", 100*time.Millisecond)
	if !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("stalled command error=%v", err)
	}
	select {
	case <-done:
	case <-time.After(time.Second):
		t.Fatal("canceled session leaked connection")
	}
}
