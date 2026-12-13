package main

import (
	"context"
	"crypto/ed25519"
	"crypto/sha256"
	"crypto/tls"
	"crypto/x509"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"net"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"time"

	"github.com/ydcloud-dy/opshub/pkg/agentgateway"
	"golang.org/x/sys/windows"
	"golang.org/x/sys/windows/svc"
	"golang.org/x/sys/windows/svc/eventlog"
	"golang.org/x/sys/windows/svc/mgr"
)

const (
	updaterMutex     = `Global\OpsHubSiteGatewayUpgrade`
	installedGateway = "opshub-site-gateway.exe"
	installedUpdater = "opshub-site-gateway-updater.exe"
	upgradeJournal   = "upgrade-state.json"
	upgradeCandidate = "upgrade-next.exe"
	upgradePrevious  = "upgrade-previous.exe"
)

type localGatewayUpgrade struct {
	ID       string `json:"id"`
	Previous string `json:"previousSha256"`
	Phase    string `json:"phase"`
	Message  string `json:"message,omitempty"`
}

type windowsGatewayUpdater struct {
	dir     string
	config  gatewayConfig
	service *mgr.Service
	client  *gateway
	key     ed25519.PublicKey
}

func runGatewayUpdater(options gatewayOptions) error {
	if runtime.GOARCH != "amd64" || !strings.EqualFold(options.configPath, defaultConfigPath()) ||
		options.enrollFile != "" || options.enrollOnly || options.checkOnly {
		return errors.New("在线更新器需要 Windows x64 和现有服务的配置")
	}
	dir := filepath.Dir(defaultConfigPath())
	executable, err := os.Executable()
	if err != nil || !strings.EqualFold(executable, filepath.Join(dir, installedUpdater)) {
		return errors.New("在线更新器必须从站点网关安装目录运行")
	}
	// Windows mutex ownership is assigned to the current thread.
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	name, err := windows.UTF16PtrFromString(updaterMutex)
	if err != nil {
		return err
	}
	mutex, err := windows.CreateMutex(nil, false, name)
	if err != nil && !errors.Is(err, windows.ERROR_ALREADY_EXISTS) {
		return err
	}
	defer windows.CloseHandle(mutex)
	wait, err := windows.WaitForSingleObject(mutex, 0)
	if err != nil {
		return err
	}
	if wait == uint32(windows.WAIT_TIMEOUT) {
		return nil
	}
	if wait != windows.WAIT_OBJECT_0 && wait != windows.WAIT_ABANDONED {
		return fmt.Errorf("无法锁定网关升级，Windows 状态 %d", wait)
	}
	defer windows.ReleaseMutex(mutex)
	if sink, err := eventlog.Open(serviceName); err == nil {
		defer sink.Close()
		previous := log.Writer()
		defer log.SetOutput(previous)
		log.SetOutput(gatewayEventWriter{sink})
	}
	if err := runWindowsGatewayUpdate(dir, options.configPath); err != nil {
		log.Printf("站点网关更新: %v", err)
		return err
	}
	return nil
}

func runWindowsGatewayUpdate(dir, configPath string) error {
	u := windowsGatewayUpdater{dir: dir}
	if err := readJSONFile(configPath, &u.config); err != nil {
		return fmt.Errorf("读取升级所需的站点网关配置: %w", err)
	}
	manager, err := mgr.Connect()
	if err != nil {
		return err
	}
	defer manager.Disconnect()
	u.service, err = manager.OpenService(serviceName)
	if err != nil {
		return err
	}
	defer u.service.Close()
	serviceConfig, err := u.service.Config()
	if err != nil {
		return err
	}
	expected := fmt.Sprintf(`"%s" --config "%s"`, u.path(installedGateway), configPath)
	if !strings.EqualFold(serviceConfig.BinaryPathName, expected) {
		return errors.New("Windows 服务路径与站点网关安装路径不匹配")
	}

	var journal localGatewayUpgrade
	err = readJSONFile(u.path(upgradeJournal), &journal)
	switch {
	case err == nil:
		if !validLocalUpgrade(journal) {
			return errors.New("站点网关本机升级记录无效")
		}
		if journal.Phase == agentgateway.UpgradeSwitching {
			journal.Message = "升级过程意外中断"
			if err := u.restore(&journal); err != nil {
				_ = u.notifyRestoreFailure(journal, err)
				return err
			}
		}
		if err := u.connect(); err != nil {
			return err
		}
		defer u.client.transport.CloseIdleConnections()
		return u.submitOutcome(journal)
	case !errors.Is(err, os.ErrNotExist):
		return err
	}

	status, err := u.service.Query()
	if err != nil || status.State != svc.Running {
		return err
	}
	if err := u.connect(); err != nil {
		return err
	}
	defer u.client.transport.CloseIdleConnections()
	return u.claimAndApply()
}

func validLocalUpgrade(journal localGatewayUpgrade) bool {
	id, err := base64.RawURLEncoding.DecodeString(journal.ID)
	if err != nil || len(id) != 32 {
		return false
	}
	switch journal.Phase {
	case agentgateway.UpgradeFailed:
		return true
	case agentgateway.UpgradeSwitching, agentgateway.UpgradeSucceeded, agentgateway.UpgradeRolledBack:
		return agentgateway.ValidGatewayDigest(journal.Previous)
	default:
		return false
	}
}

func (u *windowsGatewayUpdater) path(name string) string {
	return filepath.Join(u.dir, name)
}

func (u *windowsGatewayUpdater) connect() error {
	origin, err := agentgateway.NormalizeHTTPSOrigin(u.config.CentralURL)
	if err != nil {
		return err
	}
	upstream, err := url.Parse(origin)
	if err != nil {
		return err
	}
	var identity agentgateway.Identity
	site, err := agentgateway.NormalizeHTTPSOrigin(u.config.SiteURL)
	if err != nil {
		return err
	}
	if err := readJSONFile(u.config.IdentityFile, &identity); err != nil || identity.ID == 0 ||
		identity.Token == "" || identity.URL != site {
		return errors.New("现有登记身份与网关配置不匹配")
	}
	transport, err := centralTransport(u.config.CentralCAFile)
	if err != nil {
		return err
	}
	u.client = &gateway{upstream: upstream, identity: identity, transport: transport,
		http: &http.Client{Transport: transport, Timeout: 3 * time.Minute, CheckRedirect: refuseRedirect}}
	return nil
}

func (u *windowsGatewayUpdater) claimAndApply() error {
	raw, err := os.ReadFile(u.path(agentgateway.GatewayUpgradeKeyFile))
	if err != nil {
		return err
	}
	key, fingerprint, err := agentgateway.ParseGatewayReleaseKey(raw)
	if err != nil {
		return err
	}
	u.key = key
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	var task *agentgateway.GatewayUpgradeAssignment
	err = u.client.call(ctx, http.MethodPost, "/upgrade/claim", agentgateway.GatewayUpgradeClaim{Key: fingerprint}, &task)
	cancel()
	if err != nil || task == nil {
		return err
	}
	journal := localGatewayUpgrade{ID: task.ID, Phase: agentgateway.UpgradeFailed}
	if !validLocalUpgrade(journal) {
		return errors.New("平台返回的升级任务标识无效")
	}
	if err := u.stage(task, &journal); err != nil {
		journal.Message = err.Error()
		journal.Phase = agentgateway.UpgradeFailed
		if err := u.save(journal); err != nil {
			return err
		}
		return u.submitOutcome(journal)
	}

	if err := u.switchVersion(journal.ID); err != nil {
		journal.Message = err.Error()
		if restoreErr := u.restore(&journal); restoreErr != nil {
			_ = u.notifyRestoreFailure(journal, restoreErr)
			return restoreErr
		}
	} else {
		journal.Phase = agentgateway.UpgradeSucceeded
		if err := u.save(journal); err != nil {
			return err
		}
	}
	return u.submitOutcome(journal)
}

func (u *windowsGatewayUpdater) stage(task *agentgateway.GatewayUpgradeAssignment, journal *localGatewayUpgrade) error {
	release, err := task.SignedRelease.Verify(u.key)
	if err != nil {
		return err
	}
	if task.FromVersion == "" || release.Version == task.FromVersion {
		return errors.New("目标版本与现有版本冲突")
	}
	journal.Previous, err = gatewayFileDigest(u.path(installedGateway))
	if err != nil {
		return fmt.Errorf("无法读取当前程序: %w", err)
	}
	if journal.Previous == release.Digest {
		return errors.New("目标制品与现有程序相同")
	}
	if _, err := os.Stat(u.path(upgradePrevious)); !errors.Is(err, os.ErrNotExist) {
		return errors.New("本机仍保留待恢复的网关程序")
	}
	if err := u.download(task.ID, release); err != nil {
		return err
	}
	journal.Phase = agentgateway.UpgradeSwitching
	return u.save(*journal)
}

func (u *windowsGatewayUpdater) download(id string, release agentgateway.GatewayRelease) error {
	endpoint := u.client.upstream.String() + agentgateway.PublicPath + "/upgrade/" + id + "/package"
	req, err := http.NewRequest(http.MethodGet, endpoint, nil)
	if err != nil {
		return err
	}
	req.Header.Set("Authorization", "Bearer "+u.client.identity.Token)
	res, err := u.client.http.Do(req)
	if err != nil {
		return fmt.Errorf("从登记的 OpsCenter 下载升级制品失败: %w", err)
	}
	defer res.Body.Close()
	if res.StatusCode != http.StatusOK || res.ContentLength > release.Size {
		return fmt.Errorf("升级制品下载失败，HTTP %d", res.StatusCode)
	}

	path := u.path(upgradeCandidate)
	// A previous interrupted download was never eligible to be installed.
	if err := removeUpgradeFile(path); err != nil {
		return err
	}
	file, err := os.OpenFile(path, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0600)
	if err != nil {
		return err
	}
	digest := sha256.New()
	size, copyErr := io.Copy(io.MultiWriter(file, digest), io.LimitReader(res.Body, release.Size+1))
	syncErr := file.Sync()
	closeErr := file.Close()
	if err := errors.Join(copyErr, syncErr, closeErr); err != nil {
		return fmt.Errorf("保存升级制品: %w", err)
	}
	if size != release.Size || hex.EncodeToString(digest.Sum(nil)) != release.Digest {
		return errors.New("升级制品的大小或 SHA-256 校验失败")
	}
	return nil
}

func (u *windowsGatewayUpdater) switchVersion(id string) error {
	if _, err := u.report(id, agentgateway.UpgradeSwitching, ""); err != nil {
		return fmt.Errorf("无法进入停启阶段: %w", err)
	}
	if err := u.stopService(); err != nil {
		return fmt.Errorf("停止网关服务失败: %w", err)
	}
	if err := moveGatewayFile(u.path(installedGateway), u.path(upgradePrevious), false); err != nil {
		return fmt.Errorf("保留当前程序以供回退失败: %w", err)
	}
	if err := moveGatewayFile(u.path(upgradeCandidate), u.path(installedGateway), false); err != nil {
		return fmt.Errorf("切换网关程序失败: %w", err)
	}
	if err := u.startService(); err != nil {
		return fmt.Errorf("启动新网关服务失败: %w", err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 50*time.Second)
	defer cancel()
	return waitForUpgrade(ctx, func() (bool, error) {
		status, err := u.service.Query()
		if err != nil {
			return false, err
		}
		if status.State == svc.Stopped {
			return false, fmt.Errorf("新版网关服务退出，Windows 状态 %d", status.Win32ExitCode)
		}
		if status.State != svc.Running {
			return false, nil
		}
		result, err := u.report(id, "verify", "")
		return err == nil && result.Ready, nil
	}, "在规定时间内未收到新版网关心跳")
}

func (u *windowsGatewayUpdater) restore(journal *localGatewayUpgrade) error {
	previous := u.path(upgradePrevious)
	if oldDigest, err := gatewayFileDigest(previous); err == nil {
		if oldDigest != journal.Previous {
			return errors.New("回退程序与切换前校验值不一致")
		}
		if err := u.stopService(); err != nil {
			return fmt.Errorf("回退时停止网关服务失败: %w", err)
		}
		if err := moveGatewayFile(previous, u.path(installedGateway), true); err != nil {
			return fmt.Errorf("恢复原网关程序失败: %w", err)
		}
	} else if !errors.Is(err, os.ErrNotExist) {
		return err
	}
	digest, err := gatewayFileDigest(u.path(installedGateway))
	if err != nil || digest != journal.Previous {
		return errors.New("原网关程序缺失或校验失败")
	}
	if err := u.startService(); err != nil {
		return fmt.Errorf("启动原网关服务失败: %w", err)
	}
	if err := u.waitForLocalTLS(); err != nil {
		return err
	}
	journal.Phase = agentgateway.UpgradeRolledBack
	journal.Message += "，已恢复原版本"
	return u.save(*journal)
}

func (u *windowsGatewayUpdater) waitForLocalTLS() error {
	site, err := url.Parse(u.config.SiteURL)
	if err != nil {
		return err
	}
	raw, err := os.ReadFile(u.config.CertFile)
	if err != nil {
		return err
	}
	roots := x509.NewCertPool()
	if !roots.AppendCertsFromPEM(raw) {
		return errors.New("无法读取原网关服务的站点证书")
	}
	dialer := tls.Dialer{NetDialer: &net.Dialer{Timeout: 2 * time.Second},
		Config: &tls.Config{MinVersion: tls.VersionTLS12, ServerName: site.Hostname(), RootCAs: roots}}
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	return waitForUpgrade(ctx, func() (bool, error) {
		conn, err := dialer.DialContext(ctx, "tcp", u.config.Listen)
		if err != nil {
			return false, nil
		}
		conn.Close()
		return true, nil
	}, "原网关服务未恢复本机 HTTPS 监听")
}

func (u *windowsGatewayUpdater) stopService() error {
	ctx, cancel := context.WithTimeout(context.Background(), 45*time.Second)
	defer cancel()
	return waitForUpgrade(ctx, func() (bool, error) {
		status, err := u.service.Query()
		if err != nil || status.State == svc.Stopped {
			return err == nil, err
		}
		if status.State == svc.Running {
			_, err := u.service.Control(svc.Stop)
			if err != nil && !errors.Is(err, windows.ERROR_SERVICE_NOT_ACTIVE) &&
				!errors.Is(err, windows.ERROR_SERVICE_CANNOT_ACCEPT_CTRL) {
				return false, err
			}
		}
		return false, nil
	}, "等待 Windows 服务停止超时")
}

func (u *windowsGatewayUpdater) startService() error {
	status, err := u.service.Query()
	if err != nil {
		return err
	}
	if status.State == svc.Stopped {
		if err := u.service.Start(); err != nil && !errors.Is(err, windows.ERROR_SERVICE_ALREADY_RUNNING) {
			return err
		}
	}
	ctx, cancel := context.WithTimeout(context.Background(), 25*time.Second)
	defer cancel()
	return waitForUpgrade(ctx, func() (bool, error) {
		status, err = u.service.Query()
		if err != nil || status.State == svc.Running {
			return err == nil, err
		}
		if status.State == svc.Stopped {
			return false, fmt.Errorf("网关服务退出，Windows 状态 %d", status.Win32ExitCode)
		}
		return false, nil
	}, "等待 Windows 服务启动超时")
}

func waitForUpgrade(ctx context.Context, check func() (bool, error), timeout string) error {
	ticker := time.NewTicker(time.Second)
	defer ticker.Stop()
	for {
		if ready, err := check(); ready || err != nil {
			return err
		}
		select {
		case <-ctx.Done():
			return errors.New(timeout)
		case <-ticker.C:
		}
	}
}

func (u *windowsGatewayUpdater) save(journal localGatewayUpgrade) error {
	return writeUpgradeJournal(u.path(upgradeJournal), journal)
}

func (u *windowsGatewayUpdater) report(id, status, message string) (agentgateway.GatewayUpgradeCheck, error) {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	var value agentgateway.GatewayUpgradeCheck
	err := u.client.call(ctx, http.MethodPost, "/upgrade/"+id+"/report", agentgateway.GatewayUpgradeReport{
		Status: status, Message: message,
	}, &value)
	return value, err
}

func (u *windowsGatewayUpdater) notifyRestoreFailure(journal localGatewayUpgrade, failure error) error {
	if u.client == nil {
		if err := u.connect(); err != nil {
			return err
		}
		defer u.client.transport.CloseIdleConnections()
	}
	_, err := u.report(journal.ID, agentgateway.UpgradeRollbackFailed, journal.Message+"，"+failure.Error())
	return err
}

func (u *windowsGatewayUpdater) submitOutcome(journal localGatewayUpgrade) error {
	if journal.Phase != agentgateway.UpgradeFailed {
		if err := removeUpgradeFile(u.path(upgradePrevious)); err != nil {
			return err
		}
	}
	if err := removeUpgradeFile(u.path(upgradeCandidate)); err != nil {
		return err
	}
	if _, err := u.report(journal.ID, journal.Phase, journal.Message); err != nil {
		return err
	}
	log.Printf("站点网关升级任务 %s，%s %s", journal.ID, journal.Phase, journal.Message)
	return removeUpgradeFile(u.path(upgradeJournal))
}

func gatewayFileDigest(path string) (string, error) {
	file, err := os.Open(path)
	if err != nil {
		return "", err
	}
	defer file.Close()
	digest := sha256.New()
	if _, err := io.Copy(digest, file); err != nil {
		return "", err
	}
	return hex.EncodeToString(digest.Sum(nil)), nil
}

func writeUpgradeJournal(path string, journal localGatewayUpgrade) error {
	file, err := os.CreateTemp(filepath.Dir(path), "upgrade-state-*")
	if err != nil {
		return err
	}
	defer os.Remove(file.Name())
	writeErr := json.NewEncoder(file).Encode(journal)
	syncErr := file.Sync()
	closeErr := file.Close()
	if err := errors.Join(writeErr, syncErr, closeErr); err != nil {
		return err
	}
	return moveGatewayFile(file.Name(), path, true)
}

func moveGatewayFile(from, to string, replace bool) error {
	src, err := windows.UTF16PtrFromString(from)
	if err != nil {
		return err
	}
	dst, err := windows.UTF16PtrFromString(to)
	if err != nil {
		return err
	}
	flags := uint32(windows.MOVEFILE_WRITE_THROUGH)
	if replace {
		flags |= windows.MOVEFILE_REPLACE_EXISTING
	}
	return windows.MoveFileEx(src, dst, flags)
}

func removeUpgradeFile(path string) error {
	err := os.Remove(path)
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	return err
}
