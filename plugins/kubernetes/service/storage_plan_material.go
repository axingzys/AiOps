package service

import (
	"crypto/aes"
	"crypto/cipher"
	"crypto/rand"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"strings"
	"time"

	"github.com/ydcloud-dy/opshub/plugins/kubernetes/model"
)

var ErrStoragePlanRejected = errors.New("存储计划失效或目标已变化，请重新生成计划")
var ErrStoragePlanConsumed = errors.New("该计划已提交，请查看原任务")
var ErrStoragePlanKeyUnavailable = errors.New("存储变更需要配置 OPSHUB_STORAGE_PLAN_KEY（base64 编码的 32 字节密钥）")

type storagePlanMaterial struct {
	Request        StoragePlanRequest  `json:"request"`
	Object         json.RawMessage     `json:"object,omitempty"`
	Patch          json.RawMessage     `json:"patch,omitempty"`
	Sources        []model.ResourceRef `json:"sources"`
	OldRequest     string              `json:"oldRequest,omitempty"`
	TargetCapacity string              `json:"targetCapacity,omitempty"`
	BindingMode    string              `json:"bindingMode,omitempty"`
	Driver         string              `json:"driver,omitempty"`
	SourceContent  *model.ResourceRef  `json:"sourceContent,omitempty"`
	DeletionPolicy string              `json:"deletionPolicy,omitempty"`
}

func storagePlanKeys() map[string][]byte {
	out := map[string][]byte{}
	for _, name := range []string{"OPSHUB_STORAGE_PLAN_KEY", "OPSHUB_STORAGE_PLAN_PREVIOUS_KEY"} {
		raw, err := base64.StdEncoding.DecodeString(strings.TrimSpace(os.Getenv(name)))
		if err == nil && len(raw) == 32 {
			out[operationDigest(raw)[:16]] = raw
		}
	}
	return out
}
func storagePlanCurrentKey() ([]byte, string, error) {
	raw, e := base64.StdEncoding.DecodeString(strings.TrimSpace(os.Getenv("OPSHUB_STORAGE_PLAN_KEY")))
	if e != nil || len(raw) != 32 {
		return nil, "", ErrStoragePlanKeyUnavailable
	}
	return raw, operationDigest(raw)[:16], nil
}
func storagePlanAAD(p *model.StoragePlan) []byte {
	return []byte(fmt.Sprintf("opshub:storage-plan:v1:%s:%d:%d:%s:%s:%s:%s", p.ID, p.ActorID, p.ClusterID, p.Action, p.Hash, storagePlanExpiry(p).Format("2006-01-02T15:04:05.000Z"), operationDigest(p.PublicJSON)))
}
func sealStoragePlan(p *model.StoragePlan, m storagePlanMaterial, key []byte) ([]byte, error) {
	raw, e := json.Marshal(m)
	if e != nil || len(raw) > 64<<10 {
		return nil, ErrStoragePlanRejected
	}
	block, e := aes.NewCipher(key)
	if e != nil {
		return nil, e
	}
	gcm, e := cipher.NewGCM(block)
	if e != nil {
		return nil, e
	}
	nonce := make([]byte, gcm.NonceSize())
	if _, e = rand.Read(nonce); e != nil {
		return nil, e
	}
	return gcm.Seal(nonce, nonce, raw, storagePlanAAD(p)), nil
}
func openStoragePlan(p *model.StoragePlan) (storagePlanMaterial, error) {
	var m storagePlanMaterial
	key := storagePlanKeys()[p.KeyID]
	if len(key) != 32 {
		return m, ErrStoragePlanKeyUnavailable
	}
	block, e := aes.NewCipher(key)
	if e != nil {
		return m, e
	}
	gcm, e := cipher.NewGCM(block)
	if e != nil || len(p.EncryptedMaterial) <= gcm.NonceSize() {
		return m, ErrStoragePlanRejected
	}
	raw, e := gcm.Open(nil, p.EncryptedMaterial[:gcm.NonceSize()], p.EncryptedMaterial[gcm.NonceSize():], storagePlanAAD(p))
	if e != nil || len(raw) > 64<<10 {
		return m, ErrStoragePlanRejected
	}
	if json.Unmarshal(raw, &m) != nil || storagePlanHash(p, m) != p.Hash {
		return m, ErrStoragePlanRejected
	}
	return m, nil
}
func storagePlanHash(p *model.StoragePlan, m storagePlanMaterial) string {
	return operationDigest([]interface{}{p.ID, p.ActorID, p.ClusterID, p.Action, p.Target, storagePlanExpiry(p).Format("2006-01-02T15:04:05.000Z"), m})
}

// Absolute expiry is independent of the MySQL driver's local-time setting.
// The legacy fallback is only for plans created before this schema version.
func storagePlanExpiry(p *model.StoragePlan) time.Time {
	if p.ExpiresAtUnixMilli > 0 {
		return time.UnixMilli(p.ExpiresAtUnixMilli).UTC()
	}
	return p.ExpiresAt.UTC()
}
