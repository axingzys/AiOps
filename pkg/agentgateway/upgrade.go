package agentgateway

import (
	"crypto/ed25519"
	"crypto/sha256"
	"crypto/x509"
	"encoding/hex"
	"encoding/json"
	"encoding/pem"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"regexp"
)

const (
	CurrentVersion              = "0.1.3"
	WindowsGatewayReleaseFile   = "opshub-site-gateway-windows-amd64-release.json"
	WindowsGatewayBinaryFile    = "opshub-site-gateway-windows-amd64.exe"
	WindowsGatewayInstallerFile = "opshub-site-gateway-windows-amd64-release.zip"
	GatewayUpgradeKeyFile       = "upgrade-public-key.pem"
	MaxGatewayBinarySize        = 128 << 20
	MaxUpgradeManifestSize      = 8192

	UpgradePending        = "pending"
	UpgradeDownloading    = "downloading"
	UpgradeSwitching      = "switching"
	UpgradeSucceeded      = "succeeded"
	UpgradeFailed         = "failed"
	UpgradeRolledBack     = "rolled_back"
	UpgradeRollbackFailed = "rollback_failed"
)

var gatewayVersionPattern = regexp.MustCompile(`^[a-zA-Z0-9][a-zA-Z0-9._-]{0,63}$`)
var sha256Pattern = regexp.MustCompile(`^[a-f0-9]{64}$`)

func ValidGatewayVersion(version string) bool { return gatewayVersionPattern.MatchString(version) }
func ValidGatewayDigest(digest string) bool   { return sha256Pattern.MatchString(digest) }

type GatewayRelease struct {
	Product         string `json:"product"`
	Protocol        int    `json:"protocol"`
	OS              string `json:"os"`
	Arch            string `json:"arch"`
	Version         string `json:"version"`
	Size            int64  `json:"size"`
	Digest          string `json:"sha256"`
	InstallerDigest string `json:"installerSha256,omitempty"`
}

type SignedGatewayRelease struct {
	Manifest  []byte `json:"manifest"`
	Signature []byte `json:"signature"`
}

func ParseGatewayReleaseKey(data []byte) (ed25519.PublicKey, string, error) {
	block, rest := pem.Decode(data)
	if block == nil || block.Type != "PUBLIC KEY" || len(rest) != 0 {
		return nil, "", errors.New("发布公钥格式无效")
	}
	raw, err := x509.ParsePKIXPublicKey(block.Bytes)
	key, ok := raw.(ed25519.PublicKey)
	if err != nil || !ok {
		return nil, "", errors.New("发布公钥必须为 Ed25519")
	}
	sum := sha256.Sum256(key)
	return key, hex.EncodeToString(sum[:]), nil
}

func (signed SignedGatewayRelease) Verify(key ed25519.PublicKey) (GatewayRelease, error) {
	var release GatewayRelease
	if len(signed.Manifest) > MaxUpgradeManifestSize || !ed25519.Verify(key, signed.Manifest, signed.Signature) {
		return release, errors.New("网关升级清单签名无效")
	}
	if err := json.Unmarshal(signed.Manifest, &release); err != nil ||
		release.Product != "opshub-site-gateway" || release.Protocol != 1 ||
		release.OS != "windows" || release.Arch != "amd64" ||
		!ValidGatewayVersion(release.Version) || !ValidGatewayDigest(release.Digest) ||
		(release.InstallerDigest != "" && !ValidGatewayDigest(release.InstallerDigest)) ||
		release.Size <= 0 || release.Size > MaxGatewayBinarySize {
		return GatewayRelease{}, errors.New("网关升级清单内容无效")
	}
	return release, nil
}

func ReadWindowsGatewayRelease(dir string) (GatewayRelease, SignedGatewayRelease, string, error) {
	var signed SignedGatewayRelease
	keyData, err := os.ReadFile(filepath.Join(dir, GatewayUpgradeKeyFile))
	if err != nil {
		return GatewayRelease{}, signed, "", err
	}
	key, fingerprint, err := ParseGatewayReleaseKey(keyData)
	if err != nil {
		return GatewayRelease{}, signed, "", err
	}
	raw, err := os.ReadFile(filepath.Join(dir, WindowsGatewayReleaseFile))
	if err != nil {
		return GatewayRelease{}, signed, "", err
	}
	if len(raw) > 2*MaxUpgradeManifestSize || json.Unmarshal(raw, &signed) != nil {
		return GatewayRelease{}, signed, "", errors.New("网关升级制品清单损坏")
	}
	release, err := signed.Verify(key)
	if err != nil {
		return GatewayRelease{}, signed, "", err
	}
	file, err := os.Stat(filepath.Join(dir, WindowsGatewayBinaryFile))
	if err != nil {
		return GatewayRelease{}, signed, "", err
	}
	if !file.Mode().IsRegular() || file.Size() != release.Size {
		return GatewayRelease{}, signed, "", fmt.Errorf("网关升级文件与清单大小不符")
	}
	return release, signed, fingerprint, nil
}

// OpenWindowsGatewayInstaller verifies the same file the caller will serve.
func OpenWindowsGatewayInstaller(dir string) (*os.File, GatewayRelease, error) {
	release, _, _, err := ReadWindowsGatewayRelease(dir)
	if err != nil {
		return nil, GatewayRelease{}, err
	}
	if release.InstallerDigest == "" {
		return nil, GatewayRelease{}, errors.New("发布清单缺少安装包校验值")
	}
	file, err := os.Open(filepath.Join(dir, WindowsGatewayInstallerFile))
	if err != nil {
		return nil, GatewayRelease{}, err
	}
	if err := checkWindowsGatewayInstaller(file, release.InstallerDigest); err != nil {
		file.Close()
		return nil, GatewayRelease{}, err
	}
	return file, release, nil
}

func checkWindowsGatewayInstaller(file *os.File, want string) error {
	info, err := file.Stat()
	if err != nil {
		return err
	}
	if !info.Mode().IsRegular() || info.Size() == 0 || info.Size() > 2*MaxGatewayBinarySize {
		return errors.New("网关安装包大小无效")
	}
	digest := sha256.New()
	if _, err := io.Copy(digest, file); err != nil {
		return err
	}
	if hex.EncodeToString(digest.Sum(nil)) != want {
		return errors.New("网关安装包与发布清单不匹配")
	}
	_, err = file.Seek(0, io.SeekStart)
	return err
}

type GatewayUpgradeClaim struct {
	Key string `json:"key"`
}

type GatewayUpgradeAssignment struct {
	ID            string               `json:"id"`
	FromVersion   string               `json:"fromVersion"`
	SignedRelease SignedGatewayRelease `json:"release"`
}

type GatewayUpgradeReport struct {
	Status  string `json:"status"`
	Message string `json:"message,omitempty"`
}

type GatewayUpgradeCheck struct {
	Ready bool `json:"ready"`
}
