package repository

import (
	"bytes"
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

	"gorm.io/gorm"
)

const (
	legacyKubeConfigEncryptionKey = "opshub-k8s-encrypt-key-32bytes!!"
	kubeConfigEnvelopePrefixV2    = "k8s:enc:v2:"
	kubeConfigEnvelopePrefixV1    = "k8s:enc:v1:"
)

type kubeConfigEnvelopeV2 struct {
	KeyID      string `json:"key_id"`
	Nonce      string `json:"nonce"`
	Ciphertext string `json:"ciphertext"`
}

type credentialKeyringWire struct {
	ActiveKeyID     string            `json:"activeKeyId"`
	Keys            map[string]string `json:"keys"`
	KeyFingerprints map[string]string `json:"keyFingerprints"`
}

func loadKubeConfigKeyring() (string, map[string][]byte) {
	if rawEnv := strings.TrimSpace(os.Getenv("OPSHUB_K8S_KUBECONFIG_KEY")); rawEnv != "" {
		if decoded, err := base64.StdEncoding.DecodeString(rawEnv); err == nil && len(decoded) == 32 {
			return "env", map[string][]byte{"env": decoded}
		}
		if len(rawEnv) == 32 {
			return "env", map[string][]byte{"env": []byte(rawEnv)}
		}
	}
	candidates := []string{
		os.Getenv("OPSHUB_CREDENTIAL_KEYRING_FILE"),
		"/run/secrets/opshub/credential-keyring.json",
		"/app/secrets/credential-keyring.json",
		"secrets/credential-keyring.json",
	}
	for _, path := range candidates {
		path = strings.TrimSpace(path)
		if path == "" {
			continue
		}
		data, err := os.ReadFile(path)
		if err != nil {
			continue
		}
		var wire credentialKeyringWire
		if json.Unmarshal(data, &wire) != nil || len(wire.Keys) == 0 {
			continue
		}
		keys := make(map[string][]byte, len(wire.Keys))
		for id, encoded := range wire.Keys {
			key, decErr := base64.StdEncoding.Strict().DecodeString(encoded)
			if decErr != nil || len(key) != 32 {
				continue
			}
			if fp, ok := wire.KeyFingerprints[id]; ok {
				fpBytes, fpErr := base64.StdEncoding.Strict().DecodeString(fp)
				sum := sha256.Sum256(key)
				if fpErr != nil || len(fpBytes) != sha256.Size || !bytes.Equal(fpBytes, sum[:]) {
					continue
				}
			}
			keys[id] = key
		}
		activeID := strings.TrimSpace(wire.ActiveKeyID)
		if activeID != "" && len(keys[activeID]) == 32 {
			return activeID, keys
		}
	}
	return "", nil
}

// EncryptKubeConfig encrypts cluster kubeconfig using the active external keyring
// (when available) with a random GCM nonce, or a random-nonce v1 fallback.
func EncryptKubeConfig(plainText string) (string, error) {
	if plainText == "" {
		return "", nil
	}
	if activeID, keys := loadKubeConfigKeyring(); activeID != "" {
		key := keys[activeID]
		block, err := aes.NewCipher(key)
		if err != nil {
			return "", err
		}
		gcm, err := cipher.NewGCM(block)
		if err != nil {
			return "", err
		}
		nonce := make([]byte, gcm.NonceSize())
		if _, err := rand.Read(nonce); err != nil {
			return "", fmt.Errorf("generate kubeconfig nonce: %w", err)
		}
		aad := []byte("opshub:k8s_cluster:kube_config:v2:key_id=" + activeID)
		sealed := gcm.Seal(nil, nonce, []byte(plainText), aad)
		raw, err := json.Marshal(kubeConfigEnvelopeV2{
			KeyID:      activeID,
			Nonce:      base64.RawURLEncoding.EncodeToString(nonce),
			Ciphertext: base64.RawURLEncoding.EncodeToString(sealed),
		})
		if err != nil {
			return "", err
		}
		return kubeConfigEnvelopePrefixV2 + string(raw), nil
	}

	block, err := aes.NewCipher([]byte(legacyKubeConfigEncryptionKey))
	if err != nil {
		return "", err
	}
	gcm, err := cipher.NewGCM(block)
	if err != nil {
		return "", err
	}
	nonce := make([]byte, gcm.NonceSize())
	if _, err := rand.Read(nonce); err != nil {
		return "", fmt.Errorf("generate kubeconfig nonce: %w", err)
	}
	sealed := gcm.Seal(nonce, nonce, []byte(plainText), nil)
	return kubeConfigEnvelopePrefixV1 + base64.StdEncoding.EncodeToString(sealed), nil
}

// DecryptKubeConfig decrypts v2 keyring envelopes, v1 random-nonce envelopes, and
// legacy base64 kubeconfig ciphertexts.
func DecryptKubeConfig(cipherText string) (string, error) {
	if strings.HasPrefix(cipherText, kubeConfigEnvelopePrefixV2) {
		var env kubeConfigEnvelopeV2
		if err := json.Unmarshal([]byte(strings.TrimPrefix(cipherText, kubeConfigEnvelopePrefixV2)), &env); err != nil {
			return "", fmt.Errorf("invalid kubeconfig v2 envelope: %w", err)
		}
		_, keys := loadKubeConfigKeyring()
		key := keys[env.KeyID]
		if len(key) != 32 {
			return "", errors.New("kubeconfig encryption key unavailable")
		}
		nonce, err := base64.RawURLEncoding.DecodeString(env.Nonce)
		if err != nil {
			return "", err
		}
		sealed, err := base64.RawURLEncoding.DecodeString(env.Ciphertext)
		if err != nil {
			return "", err
		}
		block, err := aes.NewCipher(key)
		if err != nil {
			return "", err
		}
		gcm, err := cipher.NewGCM(block)
		if err != nil {
			return "", err
		}
		if len(nonce) != gcm.NonceSize() {
			return "", errors.New("invalid kubeconfig nonce size")
		}
		aad := []byte("opshub:k8s_cluster:kube_config:v2:key_id=" + env.KeyID)
		plain, err := gcm.Open(nil, nonce, sealed, aad)
		if err != nil {
			return "", err
		}
		return string(plain), nil
	}

	legacyPayload := strings.TrimPrefix(cipherText, kubeConfigEnvelopePrefixV1)
	raw, err := base64.StdEncoding.DecodeString(legacyPayload)
	if err != nil {
		return "", err
	}
	block, err := aes.NewCipher([]byte(legacyKubeConfigEncryptionKey))
	if err != nil {
		return "", err
	}
	gcm, err := cipher.NewGCM(block)
	if err != nil {
		return "", err
	}
	nonceSize := gcm.NonceSize()
	if len(raw) < nonceSize {
		return "", errors.New("ciphertext too short")
	}
	nonce, body := raw[:nonceSize], raw[nonceSize:]
	plain, err := gcm.Open(nil, nonce, body, nil)
	if err != nil {
		return "", err
	}
	return string(plain), nil
}

// MigrateClusterKubeConfigs upgrades legacy/zero-nonce k8s_clusters.kube_config
// rows to random-nonce v2 (or v1 fallback) envelopes in-place.
func MigrateClusterKubeConfigs(db *gorm.DB) error {
	if db == nil || !db.Migrator().HasTable("k8s_clusters") {
		return nil
	}
	activeID, _ := loadKubeConfigKeyring()
	var rows []struct {
		ID         uint
		KubeConfig string
	}
	if err := db.Table("k8s_clusters").Select("id, kube_config").Where("LENGTH(kube_config) > 0").Find(&rows).Error; err != nil {
		return err
	}
	for _, row := range rows {
		stored := strings.TrimSpace(row.KubeConfig)
		if stored == "" {
			continue
		}
		if activeID != "" && strings.HasPrefix(stored, kubeConfigEnvelopePrefixV2) {
			continue
		}
		if activeID == "" && strings.HasPrefix(stored, kubeConfigEnvelopePrefixV1) {
			continue
		}
		plain, err := DecryptKubeConfig(stored)
		if err != nil {
			if strings.Contains(stored, "apiVersion:") && strings.Contains(stored, "clusters:") {
				plain = stored
			} else {
				continue
			}
		}
		reencrypted, err := EncryptKubeConfig(plain)
		if err != nil {
			return err
		}
		if err := db.Table("k8s_clusters").Where("id = ?", row.ID).UpdateColumn("kube_config", reencrypted).Error; err != nil {
			return err
		}
	}
	return nil
}
