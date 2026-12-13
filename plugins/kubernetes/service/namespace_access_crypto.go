package service

import (
	"crypto/aes"
	"crypto/cipher"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"strings"

	"github.com/ydcloud-dy/opshub/plugins/kubernetes/model"
)

var ErrNamespaceAccessKey = errors.New("用户授权加密密钥不可用，请配置 OPSHUB_CREDENTIAL_KEYRING_FILE 或 OPSHUB_K8S_ACCESS_KEY")

type accessMaterial struct {
	PrivateKey  []byte `json:"privateKey"`
	CSR         []byte `json:"csr"`
	Certificate []byte `json:"certificate,omitempty"`
}

type accessEnvelope struct {
	Version int    `json:"v"`
	KeyID   string `json:"kid"`
	Data    []byte `json:"data"`
}

// Read the deployment's existing keyring. Never generate an ephemeral key or
// fall back to a compiled-in secret. Old key IDs remain usable after rotation.
func namespaceAccessKey(keyID string) (string, []byte, error) {
	if (keyID == "" || keyID == "environment") && os.Getenv("OPSHUB_K8S_ACCESS_KEY") != "" {
		key, err := base64.StdEncoding.Strict().DecodeString(strings.TrimSpace(os.Getenv("OPSHUB_K8S_ACCESS_KEY")))
		if err != nil || len(key) != 32 {
			return "", nil, ErrNamespaceAccessKey
		}
		return "environment", key, nil
	}
	paths := []string{"/run/secrets/opshub/credential-keyring.json", "/app/secrets/credential-keyring.json", "secrets/credential-keyring.json"}
	if path := os.Getenv("OPSHUB_CREDENTIAL_KEYRING_FILE"); path != "" {
		paths = []string{path}
	}
	for _, path := range paths {
		raw, err := os.ReadFile(path)
		if errors.Is(err, os.ErrNotExist) {
			continue
		}
		if err != nil {
			return "", nil, ErrNamespaceAccessKey
		}
		var ring struct {
			ActiveKeyID  string            `json:"activeKeyId"`
			Keys         map[string]string `json:"keys"`
			Fingerprints map[string]string `json:"keyFingerprints"`
		}
		if json.Unmarshal(raw, &ring) != nil {
			return "", nil, ErrNamespaceAccessKey
		}
		id := keyID
		if id == "" {
			id = ring.ActiveKeyID
		}
		key, err := base64.StdEncoding.Strict().DecodeString(ring.Keys[id])
		if err != nil || id == "" || len(key) != 32 {
			return "", nil, ErrNamespaceAccessKey
		}
		if fingerprint, ok := ring.Fingerprints[id]; ok {
			sum := sha256.Sum256(key)
			if fingerprint != base64.StdEncoding.EncodeToString(sum[:]) {
				return "", nil, ErrNamespaceAccessKey
			}
		}
		return id, key, nil
	}
	return "", nil, ErrNamespaceAccessKey
}

func accessMaterialAAD(g *model.NamespaceAccessGrant) []byte {
	return []byte(fmt.Sprintf("opshub:namespace-access:v1:%s:%d:%s:%s", g.ID, g.ClusterID, g.Username, g.Namespace))
}

func sealAccessMaterial(g *model.NamespaceAccessGrant, material accessMaterial) (string, error) {
	id, key, err := namespaceAccessKey("")
	if err != nil {
		return "", err
	}
	defer clear(key)
	block, err := aes.NewCipher(key)
	if err != nil {
		return "", ErrNamespaceAccessKey
	}
	aead, err := cipher.NewGCM(block)
	if err != nil {
		return "", ErrNamespaceAccessKey
	}
	nonce := make([]byte, aead.NonceSize())
	if _, err = rand.Read(nonce); err != nil {
		return "", err
	}
	plain, err := json.Marshal(material)
	if err != nil {
		return "", err
	}
	defer clear(plain)
	raw, err := json.Marshal(accessEnvelope{Version: 1, KeyID: id, Data: aead.Seal(nonce, nonce, plain, accessMaterialAAD(g))})
	return string(raw), err
}

func openAccessMaterial(g *model.NamespaceAccessGrant) (accessMaterial, error) {
	var material accessMaterial
	var envelope accessEnvelope
	if json.Unmarshal([]byte(g.CredentialCipher), &envelope) != nil || envelope.Version != 1 || envelope.KeyID == "" {
		return material, ErrNamespaceAccessKey
	}
	_, key, err := namespaceAccessKey(envelope.KeyID)
	if err != nil {
		return material, err
	}
	defer clear(key)
	block, err := aes.NewCipher(key)
	if err != nil {
		return material, ErrNamespaceAccessKey
	}
	aead, err := cipher.NewGCM(block)
	if err != nil || len(envelope.Data) < aead.NonceSize()+aead.Overhead() {
		return material, ErrNamespaceAccessKey
	}
	plain, err := aead.Open(nil, envelope.Data[:aead.NonceSize()], envelope.Data[aead.NonceSize():], accessMaterialAAD(g))
	if err != nil {
		return material, ErrNamespaceAccessKey
	}
	defer clear(plain)
	if json.Unmarshal(plain, &material) != nil || len(material.PrivateKey) == 0 || len(material.CSR) == 0 {
		return material, ErrNamespaceAccessKey
	}
	return material, nil
}
