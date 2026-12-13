package resources

import (
	"crypto/sha256"
	"embed"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"path"
	"sort"
	"strings"
)

//go:embed grafana-dashboards/*.json
var grafanaDashboardFS embed.FS

type GrafanaDashboardTemplate struct {
	Key      string
	FileName string
	UID      string
	Slug     string
	Title    string
	Hash     string
	JSON     []byte
}

var grafanaDashboardSlugs = map[string]string{
	"opshub-k8s-cluster-overview": "k8s-cluster-overview",
	"opshub-k8s-node-detail":      "k8s-node-detail",
	"opshub-k8s-pod-detail":       "k8s-pod-detail",
	"opshub-k8s-workload-detail":  "k8s-workload-detail",
}

func ListGrafanaDashboardTemplates() ([]GrafanaDashboardTemplate, error) {
	entries, err := grafanaDashboardFS.ReadDir("grafana-dashboards")
	if err != nil {
		return nil, err
	}
	templates := make([]GrafanaDashboardTemplate, 0, len(entries))
	for _, entry := range entries {
		if entry.IsDir() || !strings.HasSuffix(entry.Name(), ".json") {
			continue
		}
		fileName := path.Join("grafana-dashboards", entry.Name())
		raw, err := grafanaDashboardFS.ReadFile(fileName)
		if err != nil {
			return nil, err
		}
		var dashboard struct {
			UID   string `json:"uid"`
			Title string `json:"title"`
		}
		if err := json.Unmarshal(raw, &dashboard); err != nil {
			return nil, fmt.Errorf("解析 Grafana Dashboard 模板 %s 失败: %w", fileName, err)
		}
		key := strings.TrimSuffix(entry.Name(), ".json")
		hash := sha256.Sum256(raw)
		templates = append(templates, GrafanaDashboardTemplate{
			Key:      key,
			FileName: fileName,
			UID:      dashboard.UID,
			Slug:     firstNonEmpty(grafanaDashboardSlugs[key], key),
			Title:    dashboard.Title,
			Hash:     "sha256:" + hex.EncodeToString(hash[:]),
			JSON:     raw,
		})
	}
	sort.Slice(templates, func(i, j int) bool {
		return templates[i].Key < templates[j].Key
	})
	return templates, nil
}

func firstNonEmpty(values ...string) string {
	for _, value := range values {
		if strings.TrimSpace(value) != "" {
			return value
		}
	}
	return ""
}
