package service

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"crypto/aes"
	"crypto/cipher"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path"
	"regexp"
	"strings"

	"github.com/ydcloud-dy/opshub/plugins/kubernetes/model"
	"helm.sh/helm/v3/pkg/action"
	"helm.sh/helm/v3/pkg/chart"
	"helm.sh/helm/v3/pkg/chart/loader"
)

var (
	ErrHelmPlanKeyUnavailable = errors.New("Helm 变更需要配置 OPSHUB_HELM_PLAN_KEY（base64 编码的 32 字节密钥）")
	ErrHelmPlanRejected       = errors.New("Helm 计划校验失败或已失效，请重新生成计划")
	ErrHelmChartUnsupported   = errors.New("Chart 超出首版支持范围：请使用无 Hook/CRD/lookup/tpl 的完整本地 Chart")
)

const helmPlanMaxChart = 2 << 20

type helmPlanBaseline struct {
	Revision        int    `json:"revision"`
	UID             string `json:"uid"`
	ResourceVersion string `json:"resourceVersion"`
	StorageName     string `json:"storageName"`
}

type helmPlanObject struct {
	APIGroup        string `json:"apiGroup"`
	Version         string `json:"version"`
	Resource        string `json:"resource"`
	Kind            string `json:"kind"`
	Namespace       string `json:"namespace"`
	Name            string `json:"name"`
	UID             string `json:"uid"`
	ResourceVersion string `json:"resourceVersion"`
	Exists          bool   `json:"exists"`
	Change          string `json:"change"`
}

func (o helmPlanObject) key() string {
	return strings.Join([]string{o.APIGroup, o.Version, o.Resource, o.Namespace, o.Name}, "/")
}

type helmPlanMaterial struct {
	ChartArchive     []byte                 `json:"chartArchive"`
	ChartDigest      string                 `json:"chartDigest"`
	Values           map[string]interface{} `json:"values"`
	Manifest         string                 `json:"manifest"`
	ManifestDigest   string                 `json:"manifestDigest"`
	PreviousManifest string                 `json:"previousManifest"`
	Baseline         helmPlanBaseline       `json:"baseline"`
	RollbackBaseline helmPlanBaseline       `json:"rollbackBaseline"`
	TargetRevision   int                    `json:"targetRevision"`
	TimeoutSeconds   int                    `json:"timeoutSeconds"`
	Objects          []helmPlanObject       `json:"objects"`
}

func helmPlanKey() ([]byte, error) {
	key, err := base64.StdEncoding.DecodeString(strings.TrimSpace(os.Getenv("OPSHUB_HELM_PLAN_KEY")))
	if err != nil || len(key) != 32 {
		return nil, ErrHelmPlanKeyUnavailable
	}
	return key, nil
}

func helmPlanAAD(plan *model.HelmReleasePlan) []byte {
	return []byte(fmt.Sprintf("opshub:helm-plan:v1:%s:%d:%d:%s:%s:%s:%s:%s:%s", plan.ID, plan.ActorID, plan.ClusterID, plan.Namespace, plan.ReleaseName, plan.Action, plan.Digest, plan.ExpiresAt.UTC().Format("2006-01-02T15:04:05Z"), helmContentDigest([]byte(plan.PublicJSON))))
}

func sealHelmPlanMaterial(key []byte, plan *model.HelmReleasePlan, material helmPlanMaterial) ([]byte, error) {
	plaintext, err := json.Marshal(material)
	if err != nil {
		return nil, ErrHelmPlanRejected
	}
	block, err := aes.NewCipher(key)
	if err != nil {
		return nil, ErrHelmPlanKeyUnavailable
	}
	gcm, err := cipher.NewGCM(block)
	if err != nil {
		return nil, ErrHelmPlanKeyUnavailable
	}
	nonce := make([]byte, gcm.NonceSize())
	if _, err := io.ReadFull(rand.Reader, nonce); err != nil {
		return nil, err
	}
	return gcm.Seal(nonce, nonce, plaintext, helmPlanAAD(plan)), nil
}

func openHelmPlanMaterial(key []byte, plan *model.HelmReleasePlan) (helmPlanMaterial, error) {
	var material helmPlanMaterial
	block, err := aes.NewCipher(key)
	if err != nil {
		return material, ErrHelmPlanKeyUnavailable
	}
	gcm, err := cipher.NewGCM(block)
	if err != nil {
		return material, ErrHelmPlanKeyUnavailable
	}
	if len(plan.EncryptedMaterial) <= gcm.NonceSize() {
		return material, ErrHelmPlanRejected
	}
	plaintext, err := gcm.Open(nil, plan.EncryptedMaterial[:gcm.NonceSize()], plan.EncryptedMaterial[gcm.NonceSize():], helmPlanAAD(plan))
	if err != nil || len(plaintext) > 32<<20 {
		return material, ErrHelmPlanRejected
	}
	if err := json.Unmarshal(plaintext, &material); err != nil {
		return material, ErrHelmPlanRejected
	}
	if material.ChartDigest != helmContentDigest(material.ChartArchive) {
		return material, ErrHelmPlanRejected
	}
	return material, nil
}

func helmContentDigest(content []byte) string {
	digest := sha256.Sum256(content)
	return hex.EncodeToString(digest[:])
}

var helmUnsupportedTemplateFunction = regexp.MustCompile(`\b(lookup|tpl)\b`)

func loadControlledHelmChart(archive []byte) (*chart.Chart, error) {
	if len(archive) == 0 || len(archive) > helmPlanMaxChart {
		return nil, ErrHelmChartUnsupported
	}
	reader, err := gzip.NewReader(bytes.NewReader(archive))
	if err != nil {
		return nil, ErrHelmChartUnsupported
	}
	defer reader.Close()
	tarReader := tar.NewReader(io.LimitReader(reader, 8<<20+1))
	count, total := 0, int64(0)
	for {
		header, err := tarReader.Next()
		if err == io.EOF {
			break
		}
		if err != nil {
			return nil, ErrHelmChartUnsupported
		}
		clean := path.Clean(header.Name)
		if clean == ".." || strings.HasPrefix(clean, "../") || path.IsAbs(clean) || strings.Contains(header.Name, "\\") || header.Typeflag != tar.TypeReg && header.Typeflag != tar.TypeDir || header.Size < 0 {
			return nil, ErrHelmChartUnsupported
		}
		// Nested archives are not admitted until aggregate recursive expansion
		// limits can be enforced. Dependencies may be bundled as directories.
		if strings.HasSuffix(clean, ".tgz") || strings.HasSuffix(clean, ".tar.gz") {
			return nil, ErrHelmChartUnsupported
		}
		count++
		total += header.Size
		if count > 512 || total > 8<<20 {
			return nil, ErrHelmChartUnsupported
		}
	}
	loaded, err := loader.LoadArchive(bytes.NewReader(archive))
	if err != nil || loaded.Metadata == nil || loaded.Metadata.Type != "" && loaded.Metadata.Type != "application" {
		return nil, ErrHelmChartUnsupported
	}
	if err := actionCheckChartDependencies(loaded); err != nil {
		return nil, err
	}
	return loaded, nil
}

func actionCheckChartDependencies(ch *chart.Chart) error {
	if len(ch.CRDObjects()) != 0 {
		return ErrHelmChartUnsupported
	}
	for _, file := range ch.Templates {
		if helmUnsupportedTemplateFunction.Match(file.Data) || bytes.Contains(file.Data, []byte("helm.sh/hook")) {
			return ErrHelmChartUnsupported
		}
	}
	if ch.Metadata == nil {
		return ErrHelmChartUnsupported
	}
	if err := action.CheckDependencies(ch, ch.Metadata.Dependencies); err != nil {
		return ErrHelmChartUnsupported
	}
	// Dependencies must be supplied in the archive. No repository downloader is used.
	for _, dep := range ch.Metadata.Dependencies {
		found := false
		for _, bundled := range ch.Dependencies() {
			if bundled.Name() == dep.Name || dep.Alias != "" && bundled.Name() == dep.Alias {
				found = true
			}
		}
		if !found {
			return ErrHelmChartUnsupported
		}
	}
	for _, dep := range ch.Dependencies() {
		if err := actionCheckChartDependencies(dep); err != nil {
			return err
		}
	}
	return nil
}
