package asset

import (
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"fmt"
	"io"
	"net"
	"strconv"
	"strings"
	"testing"
	"time"

	"golang.org/x/crypto/ssh"
	"gorm.io/gorm"
)

func TestAgentDeployStopsWhenSSHCallbackFails(t *testing.T) {
	const healthURL = "http://opshub.example.test/health"
	port, commands := agentPreflightSSHServer(t)
	host := &Host{IP: "127.0.0.1", OSType: OSTypeLinux, Port: port, SSHUser: "fixture", CredentialID: 1}
	host.ID = 12
	jobs := &fakeAgentLifecycleJobRepo{}
	agents := &fakeAgentLifecycleAgentRepo{agents: map[uint]*AssetAgent{}}
	uc := &AgentUseCase{
		hostRepo: &capabilityHostRepo{host: host}, jobRepo: jobs, agentRepo: agents,
		credentialRepo: &explicitAgentCredentialRepo{credentials: map[uint]*Credential{
			1: {Protocol: "ssh", Type: "password", Password: "fixture-password"},
		}},
	}

	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	job, err := uc.deployOne(ctx, host.ID, 1, strings.TrimSuffix(healthURL, "/health"), true)
	want := fmt.Sprintf("主机 %s 访问 %s 失败，请检查主机到 OpsHub 的网络连通性", host.IP, healthURL)
	if err == nil || job == nil || job.Status != AgentJobStatusFailed || job.Stage != agentDeployPreflightStage || job.Progress != 0 || job.Error != want {
		t.Fatalf("preflight result = %+v, err = %v", job, err)
	}
	if got := agents.agents[host.ID]; got.Status != AgentStatusError || got.LastError != want || got.InstallStage != agentDeployPreflightStage {
		t.Fatalf("Agent record = %+v", got)
	}
	select {
	case got := <-commands:
		if !strings.Contains(got, "curl ") || !strings.Contains(got, healthURL) || strings.Contains(got, "/install.sh") {
			t.Fatalf("unexpected first remote command: %q", got)
		}
	default:
		t.Fatal("the preflight never reached the remote shell")
	}
	select {
	case got := <-commands:
		t.Fatalf("unexpected command after the failed callback: %q", got)
	default:
	}
}

func TestAgentDeployRejectsInvalidWindowsCallbackBeforeLookingUpCredentials(t *testing.T) {
	host := &Host{Model: gorm.Model{ID: 12}, IP: "192.0.2.250", OSType: OSTypeWindows}
	agents := &fakeAgentLifecycleAgentRepo{agents: map[uint]*AssetAgent{}}
	uc := &AgentUseCase{hostRepo: &capabilityHostRepo{host: host}, jobRepo: &fakeAgentLifecycleJobRepo{}, agentRepo: agents}
	job, err := uc.deployOne(context.Background(), host.ID, 1, "http://user:fixture-password@opshub.example.test", true)
	if err == nil || job == nil || job.Status != AgentJobStatusFailed || job.Stage != agentDeployPreflightStage ||
		job.Error != "主机 192.0.2.250 的 OpsHub 回连地址无效" {
		t.Fatalf("preflight result = %+v, err = %v", job, err)
	}
}

func agentPreflightSSHServer(t *testing.T) (int, <-chan string) {
	t.Helper()
	_, privateKey, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	signer, err := ssh.NewSignerFromKey(privateKey)
	if err != nil {
		t.Fatal(err)
	}
	cfg := &ssh.ServerConfig{
		PasswordCallback: func(ssh.ConnMetadata, []byte) (*ssh.Permissions, error) { return nil, nil },
	}
	cfg.AddHostKey(signer)
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = listener.Close() })
	_, portText, err := net.SplitHostPort(listener.Addr().String())
	if err != nil {
		t.Fatal(err)
	}
	port, err := strconv.Atoi(portText)
	if err != nil {
		t.Fatal(err)
	}
	commands := make(chan string, 4)
	go func() {
		raw, err := listener.Accept()
		if err != nil {
			return
		}
		defer raw.Close()
		_, channels, requests, err := ssh.NewServerConn(raw, cfg)
		if err != nil {
			return
		}
		go ssh.DiscardRequests(requests)
		for request := range channels {
			channel, requests, err := request.Accept()
			if err != nil {
				return
			}
			for req := range requests {
				var payload struct{ Command string }
				_ = ssh.Unmarshal(req.Payload, &payload)
				commands <- payload.Command
				_ = req.Reply(true, nil)
				_, _ = io.WriteString(channel.Stderr(), "opaque remote network diagnostics")
				_, _ = channel.SendRequest("exit-status", false, ssh.Marshal(struct{ Status uint32 }{22}))
				break
			}
			_ = channel.Close()
		}
	}()
	return port, commands
}
