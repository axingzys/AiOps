package service

import (
	"bytes"
	"compress/gzip"
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"time"

	helmtime "helm.sh/helm/v3/pkg/time"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/labels"
	"k8s.io/apimachinery/pkg/runtime/schema"
	"k8s.io/apimachinery/pkg/util/validation"
	k8syaml "k8s.io/apimachinery/pkg/util/yaml"
	"k8s.io/client-go/kubernetes"
)

const (
	helmReadonlyMaxRecords      = 2000
	helmReadonlyMaxDecoded      = 8 << 20
	helmReadonlyMaxEncoded      = 2 << 20
	helmReadonlyMaxTotalDecoded = 32 << 20
	helmReadonlyMaxTotalEncoded = 16 << 20
)

var (
	ErrHelmReleaseNotFound = errors.New("Helm Release 或指定修订不存在")
	ErrHelmReadLimit       = errors.New("Helm 记录超过读取上限，请指定更小的命名空间范围")
	ErrHelmRecordInvalid   = errors.New("Helm 存储记录无法安全解析，请检查 Release 存储")
)

type HelmReadonlyQuery struct {
	Namespace string
	Storage   string
	Name      string
	Revision  int
}

func (q *HelmReadonlyQuery) Validate() error {
	if q.Storage == "" {
		q.Storage = "secrets"
	}
	if q.Storage != "secrets" && q.Storage != "configmaps" {
		return errors.New("仅支持 secrets 或 configmaps Helm 存储")
	}
	if q.Namespace != "" && len(validation.IsDNS1123Label(q.Namespace)) != 0 {
		return errors.New("无效的命名空间")
	}
	if q.Name != "" && (len(q.Name) > 53 || len(validation.IsDNS1123Subdomain(q.Name)) != 0) {
		return errors.New("无效的 Helm Release 名称")
	}
	if q.Revision < 0 {
		return errors.New("修订号必须为正整数")
	}
	return nil
}

type HelmChartSummary struct {
	Name       string `json:"name"`
	Version    string `json:"version"`
	AppVersion string `json:"appVersion"`
}

type HelmReleaseSummary struct {
	Name          string           `json:"name"`
	Namespace     string           `json:"namespace"`
	Revision      int              `json:"revision"`
	Status        string           `json:"status"`
	Chart         HelmChartSummary `json:"chart"`
	FirstDeployed time.Time        `json:"firstDeployed"`
	LastDeployed  time.Time        `json:"lastDeployed"`
}

type HelmReleaseList struct {
	Items    []HelmReleaseSummary `json:"items"`
	Total    int                  `json:"total"`
	Storage  string               `json:"storage"`
	Warnings []string             `json:"warnings"`
}

type HelmRedactedContent struct {
	Redacted bool   `json:"redacted"`
	Present  bool   `json:"present"`
	Content  string `json:"content"`
}

type HelmResourceKindSummary struct {
	APIVersion string `json:"apiVersion"`
	Kind       string `json:"kind"`
	Count      int    `json:"count"`
}

type HelmManifestSummary struct {
	Redacted      bool                      `json:"redacted"`
	Present       bool                      `json:"present"`
	Resources     []HelmResourceKindSummary `json:"resources"`
	ResourceCount int                       `json:"resourceCount"`
}

type HelmReleaseDetail struct {
	Release   HelmReleaseSummary  `json:"release"`
	Storage   string              `json:"storage"`
	Values    HelmRedactedContent `json:"values"`
	Manifest  HelmManifestSummary `json:"manifest"`
	Notes     HelmRedactedContent `json:"notes"`
	HookCount int                 `json:"hookCount"`
	Warnings  []string            `json:"warnings"`
}

// The decoding DTO deliberately excludes Chart files, templates, labels,
// descriptions and arbitrary metadata from any response projection.
type helmStoredRelease struct {
	decodedSize int
	Name        string `json:"name"`
	Namespace   string `json:"namespace"`
	Version     int    `json:"version"`
	Info        *struct {
		FirstDeployed helmtime.Time `json:"first_deployed"`
		LastDeployed  helmtime.Time `json:"last_deployed"`
		Status        string        `json:"status"`
		Notes         string        `json:"notes"`
	} `json:"info"`
	Chart *struct {
		Metadata *struct {
			Name       string `json:"name"`
			Version    string `json:"version"`
			AppVersion string `json:"appVersion"`
		} `json:"metadata"`
	} `json:"chart"`
	Config   json.RawMessage   `json:"config"`
	Manifest string            `json:"manifest"`
	Hooks    []json.RawMessage `json:"hooks"`
}

type helmStorageRecord struct {
	meta    metav1.ObjectMeta
	encoded []byte
}

type HelmReadonlyService struct{}

func NewHelmReadonlyService() *HelmReadonlyService { return &HelmReadonlyService{} }

func (s *HelmReadonlyService) List(ctx context.Context, client kubernetes.Interface, query HelmReadonlyQuery) (*HelmReleaseList, error) {
	if err := query.Validate(); err != nil {
		return nil, err
	}
	records, err := readHelmStorageRecords(ctx, client, query)
	if err != nil {
		return nil, err
	}
	latest := map[string]*helmStoredRelease{}
	invalid := map[string]bool{}
	skipped := 0
	decodedBytes := 0
	for _, record := range records {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		release, err := decodeHelmReadonlyRecord(record)
		if err != nil {
			skipped++
			// Do not silently display an older revision as the latest when a
			// newer record for this Release is corrupt or inconsistent.
			invalid[record.meta.Namespace+"/"+record.meta.Labels["name"]] = true
			if suffix := strings.LastIndex(record.meta.Name, ".v"); strings.HasPrefix(record.meta.Name, "sh.helm.release.v1.") && suffix > len("sh.helm.release.v1.") {
				invalid[record.meta.Namespace+"/"+record.meta.Name[len("sh.helm.release.v1."):suffix]] = true
			}
			continue
		}
		decodedBytes += release.decodedSize
		if decodedBytes > helmReadonlyMaxTotalDecoded {
			return nil, ErrHelmReadLimit
		}
		key := release.Namespace + "/" + release.Name
		if current := latest[key]; current == nil || current.Version < release.Version {
			latest[key] = release
		}
	}
	result := &HelmReleaseList{Items: []HelmReleaseSummary{}, Storage: query.Storage, Warnings: []string{}}
	for key, release := range latest {
		if !invalid[key] {
			result.Items = append(result.Items, projectHelmRelease(release))
		}
	}
	sort.Slice(result.Items, func(i, j int) bool {
		if result.Items[i].Namespace != result.Items[j].Namespace {
			return result.Items[i].Namespace < result.Items[j].Namespace
		}
		return result.Items[i].Name < result.Items[j].Name
	})
	result.Total = len(result.Items)
	if skipped > 0 {
		result.Warnings = append(result.Warnings, fmt.Sprintf("发现 %d 条无法安全解析的记录；相关 Release 已隐藏，列表可能不完整", skipped))
	}
	return result, nil
}

func (s *HelmReadonlyService) History(ctx context.Context, client kubernetes.Interface, query HelmReadonlyQuery) (*HelmReleaseList, error) {
	releases, storage, err := loadHelmReleaseHistory(ctx, client, query)
	if err != nil {
		return nil, err
	}
	result := &HelmReleaseList{Items: []HelmReleaseSummary{}, Storage: storage, Warnings: []string{}}
	for _, release := range releases {
		result.Items = append(result.Items, projectHelmRelease(release))
	}
	result.Total = len(result.Items)
	return result, nil
}

func (s *HelmReadonlyService) Detail(ctx context.Context, client kubernetes.Interface, query HelmReadonlyQuery) (*HelmReleaseDetail, error) {
	releases, storage, err := loadHelmReleaseHistory(ctx, client, query)
	if err != nil {
		return nil, err
	}
	selected := releases[0]
	if query.Revision > 0 {
		selected = nil
		for _, release := range releases {
			if release.Version == query.Revision {
				selected = release
				break
			}
		}
		if selected == nil {
			return nil, ErrHelmReleaseNotFound
		}
	}
	resources, resourceCount, manifestErr := helmManifestKinds(selected.Manifest)
	result := &HelmReleaseDetail{
		Release: projectHelmRelease(selected), Storage: storage, HookCount: len(selected.Hooks), Warnings: []string{},
		Values:   HelmRedactedContent{Redacted: true, Present: len(selected.Config) > 0 && string(selected.Config) != "null" && string(selected.Config) != "{}", Content: "<redacted>"},
		Manifest: HelmManifestSummary{Redacted: true, Present: selected.Manifest != "", Resources: resources, ResourceCount: resourceCount},
		Notes:    HelmRedactedContent{Redacted: true, Present: selected.Info != nil && selected.Info.Notes != "", Content: "<redacted>"},
	}
	if manifestErr != nil {
		result.Warnings = append(result.Warnings, "Manifest 资源目录无法完整解析，正文保持隐藏")
	}
	return result, nil
}

func loadHelmReleaseHistory(ctx context.Context, client kubernetes.Interface, query HelmReadonlyQuery) ([]*helmStoredRelease, string, error) {
	if err := query.Validate(); err != nil {
		return nil, "", err
	}
	if query.Namespace == "" || query.Name == "" {
		return nil, "", errors.New("请指定命名空间和 Release 名称")
	}
	records, err := readHelmStorageRecords(ctx, client, query)
	if err != nil {
		return nil, "", err
	}
	releases := []*helmStoredRelease{}
	seen := map[int]bool{}
	decodedBytes := 0
	for _, record := range records {
		if err := ctx.Err(); err != nil {
			return nil, "", err
		}
		release, err := decodeHelmReadonlyRecord(record)
		if err != nil || release.Name != query.Name || release.Namespace != query.Namespace || seen[release.Version] {
			return nil, "", ErrHelmRecordInvalid
		}
		decodedBytes += release.decodedSize
		if decodedBytes > helmReadonlyMaxTotalDecoded {
			return nil, "", ErrHelmReadLimit
		}
		seen[release.Version] = true
		releases = append(releases, release)
	}
	if len(releases) == 0 {
		return nil, "", ErrHelmReleaseNotFound
	}
	sort.Slice(releases, func(i, j int) bool { return releases[i].Version > releases[j].Version })
	return releases, query.Storage, nil
}

func readHelmStorageRecords(ctx context.Context, client kubernetes.Interface, query HelmReadonlyQuery) ([]helmStorageRecord, error) {
	selector := labels.Set{"owner": "helm"}
	if query.Name != "" {
		selector["name"] = query.Name
	}
	options := metav1.ListOptions{LabelSelector: selector.AsSelector().String(), Limit: 200}
	records := []helmStorageRecord{}
	encodedBytes := 0
	for {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		if query.Storage == "configmaps" {
			page, err := client.CoreV1().ConfigMaps(query.Namespace).List(ctx, options)
			if err != nil {
				return nil, err
			}
			for _, item := range page.Items {
				encodedBytes += len(item.Data["release"])
				if encodedBytes > helmReadonlyMaxTotalEncoded {
					return nil, ErrHelmReadLimit
				}
				records = append(records, helmStorageRecord{meta: item.ObjectMeta, encoded: []byte(item.Data["release"])})
			}
			options.Continue = page.Continue
		} else {
			page, err := client.CoreV1().Secrets(query.Namespace).List(ctx, options)
			if err != nil {
				return nil, err
			}
			for _, item := range page.Items {
				encodedBytes += len(item.Data["release"])
				if encodedBytes > helmReadonlyMaxTotalEncoded {
					return nil, ErrHelmReadLimit
				}
				records = append(records, helmStorageRecord{meta: item.ObjectMeta, encoded: item.Data["release"]})
			}
			options.Continue = page.Continue
		}
		if len(records) > helmReadonlyMaxRecords || len(records) == helmReadonlyMaxRecords && options.Continue != "" {
			return nil, ErrHelmReadLimit
		}
		if options.Continue == "" {
			return records, nil
		}
	}
}

func decodeHelmReadonlyRecord(record helmStorageRecord) (*helmStoredRelease, error) {
	decoded, err := decodeHelmReadonlyPayload(record.encoded)
	if err != nil {
		return nil, err
	}
	var release helmStoredRelease
	if err := json.Unmarshal(decoded, &release); err != nil {
		return nil, ErrHelmRecordInvalid
	}
	release.decodedSize = len(decoded)
	identity := HelmReadonlyQuery{Namespace: release.Namespace, Name: release.Name}
	if identity.Validate() != nil || release.Namespace == "" || release.Name == "" || release.Version <= 0 ||
		record.meta.Namespace != release.Namespace || record.meta.Labels["owner"] != "helm" || record.meta.Labels["name"] != release.Name ||
		record.meta.Labels["version"] != strconv.Itoa(release.Version) || record.meta.Name != fmt.Sprintf("sh.helm.release.v1.%s.v%d", release.Name, release.Version) {
		return nil, ErrHelmRecordInvalid
	}
	return &release, nil
}

func decodeHelmReadonlyPayload(encoded []byte) ([]byte, error) {
	if len(encoded) == 0 || len(encoded) > helmReadonlyMaxEncoded {
		return nil, ErrHelmRecordInvalid
	}
	decoded, err := base64.StdEncoding.DecodeString(string(encoded))
	if err != nil {
		return nil, ErrHelmRecordInvalid
	}
	if len(decoded) >= 3 && bytes.Equal(decoded[:3], []byte{0x1f, 0x8b, 0x08}) {
		reader, err := gzip.NewReader(bytes.NewReader(decoded))
		if err != nil {
			return nil, ErrHelmRecordInvalid
		}
		decoded, err = io.ReadAll(io.LimitReader(reader, helmReadonlyMaxDecoded+1))
		reader.Close()
		if err != nil {
			return nil, ErrHelmRecordInvalid
		}
	}
	if len(decoded) > helmReadonlyMaxDecoded {
		return nil, ErrHelmRecordInvalid
	}
	return decoded, nil
}

func projectHelmRelease(release *helmStoredRelease) HelmReleaseSummary {
	result := HelmReleaseSummary{Name: release.Name, Namespace: release.Namespace, Revision: release.Version, Status: "unknown"}
	if release.Info != nil {
		switch release.Info.Status {
		case "deployed", "uninstalled", "superseded", "failed", "uninstalling", "pending-install", "pending-upgrade", "pending-rollback":
			result.Status = release.Info.Status
		}
		result.FirstDeployed, result.LastDeployed = release.Info.FirstDeployed.Time, release.Info.LastDeployed.Time
	}
	if release.Chart != nil && release.Chart.Metadata != nil {
		result.Chart = HelmChartSummary{Name: helmDisplayMetadata(release.Chart.Metadata.Name), Version: helmDisplayMetadata(release.Chart.Metadata.Version), AppVersion: helmDisplayMetadata(release.Chart.Metadata.AppVersion)}
	}
	return result
}

func helmDisplayMetadata(value string) string {
	if len(value) > 256 || strings.ContainsAny(value, "\r\n\x00") {
		return "<redacted>"
	}
	return value
}

var helmManifestKindPattern = regexp.MustCompile(`^[A-Za-z][A-Za-z0-9]*$`)

func helmManifestKinds(manifest string) ([]HelmResourceKindSummary, int, error) {
	resources := []HelmResourceKindSummary{}
	counts := map[string]int{}
	total := 0
	decoder := k8syaml.NewYAMLOrJSONDecoder(strings.NewReader(manifest), 4096)
	for {
		var document struct {
			APIVersion string `json:"apiVersion"`
			Kind       string `json:"kind"`
		}
		if err := decoder.Decode(&document); err != nil {
			if err == io.EOF {
				return resources, total, nil
			}
			return []HelmResourceKindSummary{}, 0, ErrHelmRecordInvalid
		}
		if document.APIVersion == "" && document.Kind == "" {
			continue
		}
		gv, parseErr := schema.ParseGroupVersion(document.APIVersion)
		if total >= 1000 || parseErr != nil || len(validation.IsDNS1035Label(gv.Version)) != 0 ||
			gv.Group != "" && len(validation.IsDNS1123Subdomain(gv.Group)) != 0 || !helmManifestKindPattern.MatchString(document.Kind) || len(document.Kind) > 128 {
			return []HelmResourceKindSummary{}, 0, ErrHelmRecordInvalid
		}
		key := document.APIVersion + "/" + document.Kind
		if index, ok := counts[key]; ok {
			resources[index].Count++
		} else {
			counts[key] = len(resources)
			resources = append(resources, HelmResourceKindSummary{APIVersion: document.APIVersion, Kind: document.Kind, Count: 1})
		}
		total++
	}
}
