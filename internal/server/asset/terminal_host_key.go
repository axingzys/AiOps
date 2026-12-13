package asset

import (
	"context"
	"encoding/base64"
	"errors"
	"fmt"
	"net"
	"time"

	"github.com/gorilla/websocket"
	assetbiz "github.com/ydcloud-dy/opshub/internal/biz/asset"
	"golang.org/x/crypto/ssh"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

type terminalStatus struct {
	DirectoryTracking   bool   `json:"directoryTracking,omitempty"`
	Type                string `json:"type"`
	Status              string `json:"status"`
	SiteGateway         string `json:"siteGateway,omitempty"`
	Message             string `json:"message,omitempty"`
	Fingerprint         string `json:"fingerprint,omitempty"`
	PreviousFingerprint string `json:"previousFingerprint,omitempty"`
	Address             string `json:"address,omitempty"`
	PreviousAddress     string `json:"previousAddress,omitempty"`
}

func writeTerminalStatus(conn *websocket.Conn, status terminalStatus) error {
	status.Type = "status"
	_ = conn.SetWriteDeadline(time.Now().Add(terminalWSWriteTimeout))
	return conn.WriteJSON(status)
}

type terminalHostKeyStore interface {
	Load(context.Context, uint) (*assetbiz.TerminalHostKey, error)
	Trust(context.Context, *assetbiz.TerminalHostKey, *assetbiz.TerminalHostKey) error
}

type terminalDBHostKeyStore struct{ db *gorm.DB }

func (s terminalDBHostKeyStore) Load(ctx context.Context, hostID uint) (*assetbiz.TerminalHostKey, error) {
	var key assetbiz.TerminalHostKey
	err := s.db.WithContext(ctx).First(&key, "host_id = ?", hostID).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return nil, nil
	}
	return &key, err
}

// Compare-and-swap protects against two windows confirming different keys at
// the same time. A stale confirmation must never silently replace a newer pin.
func (s terminalDBHostKeyStore) Trust(ctx context.Context, next, previous *assetbiz.TerminalHostKey) error {
	db := s.db.WithContext(ctx)
	if previous == nil {
		if err := db.Clauses(clause.OnConflict{DoNothing: true}).Create(next).Error; err != nil {
			return err
		}
	} else {
		result := db.Model(&assetbiz.TerminalHostKey{}).
			Where("host_id = ? AND BINARY public_key = ? AND BINARY address = ?", next.HostID, previous.PublicKey, previous.Address).
			Updates(map[string]any{"address": next.Address, "public_key": next.PublicKey,
				"fingerprint": next.Fingerprint, "trusted_by": next.TrustedBy, "updated_at": time.Now()})
		if result.Error != nil {
			return result.Error
		}
	}
	stored, err := s.Load(ctx, next.HostID)
	if err != nil {
		return err
	}
	if stored == nil || stored.PublicKey != next.PublicKey || stored.Address != next.Address {
		return errors.New("主机指纹已被其他会话更新，请重新连接并核对")
	}
	return nil
}

type terminalHostKeyApproval func(terminalStatus) error

func terminalHostKeyCallback(ctx context.Context, store terminalHostKeyStore, hostID, userID uint, address string, approve terminalHostKeyApproval) ssh.HostKeyCallback {
	return func(_ string, _ net.Addr, key ssh.PublicKey) error {
		previous, err := store.Load(ctx, hostID)
		if err != nil {
			return fmt.Errorf("读取主机指纹失败: %w", err)
		}
		next := &assetbiz.TerminalHostKey{HostID: hostID, Address: address,
			PublicKey:   base64.StdEncoding.EncodeToString(key.Marshal()),
			Fingerprint: ssh.FingerprintSHA256(key), TrustedBy: userID}
		if previous != nil && previous.PublicKey == next.PublicKey && previous.Address == next.Address {
			return nil
		}
		challenge := terminalStatus{Status: "host_key", Fingerprint: next.Fingerprint, Address: address}
		if previous != nil {
			challenge.PreviousFingerprint = previous.Fingerprint
			challenge.PreviousAddress = previous.Address
		}
		if approve == nil {
			return errors.New("需要核对 SSH 主机指纹，请刷新 Web 终端后重试")
		}
		if err := approve(challenge); err != nil {
			return err
		}
		if err := ctx.Err(); err != nil {
			return err
		}
		if err := store.Trust(ctx, next, previous); err != nil {
			return fmt.Errorf("保存主机指纹失败: %w", err)
		}
		return nil
	}
}

// Called before the regular terminal reader/writer starts, so there is still
// exactly one WebSocket reader and one writer during host-key confirmation.
func approveTerminalHostKey(conn *websocket.Conn, challenge terminalStatus) error {
	if err := writeTerminalStatus(conn, challenge); err != nil {
		return err
	}
	_ = conn.SetReadDeadline(time.Now().Add(90 * time.Second))
	conn.SetReadLimit(4096)
	defer conn.SetReadLimit(0)
	var reply struct {
		Type        string `json:"type"`
		Fingerprint string `json:"fingerprint"`
		Accept      bool   `json:"accept"`
	}
	if err := conn.ReadJSON(&reply); err != nil {
		return fmt.Errorf("主机指纹确认已取消或超时: %w", err)
	}
	if reply.Type != "host_key_response" || !reply.Accept || reply.Fingerprint != challenge.Fingerprint {
		return errors.New("SSH 主机指纹未获确认，已停止连接")
	}
	return nil
}

// Bound both dialing and SSH negotiation. Temporarily extend the deadline
// while the user verifies a fingerprint; normal SSH negotiation stays bounded.
func dialTerminalSSH(ctx context.Context, address string, config *ssh.ClientConfig) (*ssh.Client, error) {
	conn, err := (&net.Dialer{Timeout: 10 * time.Second}).DialContext(ctx, "tcp", address)
	if err != nil {
		return nil, err
	}
	return terminalSSHClient(ctx, conn, address, config)
}

func terminalSSHClient(ctx context.Context, conn net.Conn, address string, config *ssh.ClientConfig) (*ssh.Client, error) {
	stop := context.AfterFunc(ctx, func() { _ = conn.Close() })
	defer stop()
	_ = conn.SetDeadline(time.Now().Add(15 * time.Second))
	cfg := *config
	cfg.HostKeyCallback = func(hostname string, remote net.Addr, key ssh.PublicKey) error {
		_ = conn.SetDeadline(time.Now().Add(110 * time.Second))
		err := config.HostKeyCallback(hostname, remote, key)
		_ = conn.SetDeadline(time.Now().Add(15 * time.Second))
		return err
	}
	sshConn, channels, requests, err := ssh.NewClientConn(conn, address, &cfg)
	if err != nil {
		_ = conn.Close()
		return nil, err
	}
	_ = conn.SetDeadline(time.Time{})
	return ssh.NewClient(sshConn, channels, requests), nil
}
