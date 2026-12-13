package opshublogging_test

import (
	"bytes"
	"crypto/sha256"
	"encoding/binary"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"testing"

	"github.com/ydcloud-dy/opshub/plugins/kubernetes/capability"
	"github.com/ydcloud-dy/opshub/plugins/kubernetes/lifecycle"
	"gopkg.in/yaml.v3"
	"helm.sh/helm/v3/pkg/chart"
	"helm.sh/helm/v3/pkg/chart/loader"
	"helm.sh/helm/v3/pkg/chartutil"
	"helm.sh/helm/v3/pkg/engine"
)

const (
	lokiChartVersion  = "18.12.1"
	lokiChartDigest   = "94c28b81733dd5610a42b86bfc114eba8fdd269184175a26e3b4eb467ac1ca06"
	alloyChartVersion = "1.12.1"
	alloyChartDigest  = "cdd1ec39f99c3c506d5b521156d72236ea143c089f50da6b64398f831734829c"
)

type packageSource struct {
	APIVersion string `yaml:"apiVersion"`
	Kind       string `yaml:"kind"`
	Metadata   struct {
		Key         string `yaml:"key"`
		DisplayName string `yaml:"displayName"`
	} `yaml:"metadata"`
	Spec struct {
		PackageKind        string `yaml:"packageKind"`
		DeliveryType       string `yaml:"deliveryType"`
		Category           string `yaml:"category"`
		UpstreamLock       string `yaml:"upstreamLock"`
		PromotionRequired  bool   `yaml:"promotionRequired"`
		DefaultReleaseName string `yaml:"defaultReleaseName"`
		DefaultNamespace   string `yaml:"defaultNamespace"`
		RetentionPolicy    struct {
			PVC        string `yaml:"pvc"`
			CRD        string `yaml:"crd"`
			Namespace  string `yaml:"namespace"`
			SharedRBAC string `yaml:"sharedRBAC"`
		} `yaml:"retentionPolicy"`
		Versions []struct {
			Version                  string `yaml:"version"`
			ChartPath                string `yaml:"chartPath"`
			ArtifactLock             string `yaml:"artifactLock"`
			ArtifactDigest           string `yaml:"artifactDigest"`
			KindProfile              string `yaml:"kindProfile"`
			ProductionValuesDocument string `yaml:"productionValuesDocument"`
			ProductionRenderProfile  string `yaml:"productionRenderProfile"`
			Verification             string `yaml:"verification"`
		} `yaml:"versions"`
	} `yaml:"spec"`
}

type upstreamLock struct {
	SchemaVersion   string `json:"schemaVersion"`
	PackageKey      string `json:"packageKey"`
	VerifiedAt      string `json:"verifiedAt"`
	ToolsLock       string `json:"toolsLock"`
	ProvenanceTrust struct {
		PublicKeyURL        string   `json:"publicKeyURL"`
		PublicKeySHA256     string   `json:"publicKeySha256"`
		HelmKeyringSHA256   string   `json:"helmKeyringSha256"`
		AllowedFingerprints []string `json:"allowedFingerprints"`
	} `json:"provenanceTrust"`
	Charts []struct {
		Name               string `json:"name"`
		Repository         string `json:"repository"`
		Version            string `json:"version"`
		AppVersion         string `json:"appVersion"`
		SourceRepository   string `json:"sourceRepository"`
		SourceCommit       string `json:"sourceCommit"`
		ArtifactURL        string `json:"artifactURL"`
		SHA256             string `json:"sha256"`
		ProvenanceURL      string `json:"provenanceURL"`
		ProvenanceSHA256   string `json:"provenanceSha256"`
		VerificationPolicy string `json:"verificationPolicy"`
	} `json:"charts"`
	Images []struct {
		Name                string `json:"name"`
		Reference           string `json:"reference"`
		PlatformIndexDigest string `json:"platformIndexDigest"`
	} `json:"images"`
	Promotion struct {
		Status              string `json:"status"`
		InternalOCIRequired bool   `json:"internalOCIRequired"`
		DigestPinRequired   bool   `json:"digestPinRequired"`
		SignatureRequired   bool   `json:"signatureRequired"`
		SBOMRequired        bool   `json:"sbomRequired"`
		CVEScanRequired     bool   `json:"cveScanRequired"`
	} `json:"promotion"`
}

type artifactLock struct {
	SchemaVersion           string `json:"schemaVersion"`
	PackageKey              string `json:"packageKey"`
	PackageVersion          string `json:"packageVersion"`
	ChartPath               string `json:"chartPath"`
	ArtifactDigestAlgorithm string `json:"artifactDigestAlgorithm"`
	ArtifactDigest          string `json:"artifactDigest"`
	Dependencies            []struct {
		Name       string `json:"name"`
		Version    string `json:"version"`
		Repository string `json:"repository"`
		SHA256     string `json:"sha256"`
	} `json:"dependencies"`
	Promotion struct {
		Status                    string  `json:"status"`
		PromotionInputDigest      string  `json:"promotionInputDigest"`
		InternalOCIArtifactDigest *string `json:"internalOCIArtifactDigest"`
		SignatureBundleDigest     *string `json:"signatureBundleDigest"`
	} `json:"promotion"`
}

func TestPackageVersionsHaveImmutableDependencyAndArtifactLocks(t *testing.T) {
	root := packageRoot(t)
	pack := readYAML[packageSource](t, filepath.Join(root, "package.yaml"))
	if pack.APIVersion != "capability.opshub.io/v2" || pack.Kind != "PackageSource" ||
		pack.Metadata.Key != "opshub-logging" || !pack.Spec.PromotionRequired {
		t.Fatalf("unsafe package metadata: %#v", pack)
	}
	if len(pack.Spec.Versions) != 2 {
		t.Fatalf("package versions = %d, want exactly 2", len(pack.Spec.Versions))
	}
	upstream := readJSON[upstreamLock](t, filepath.Join(root, "upstream.lock.json"))
	validateUpstreamLock(t, root, upstream)

	seenVersions := map[string]struct{}{}
	seenDigests := map[string]struct{}{}
	for _, version := range pack.Spec.Versions {
		if _, duplicate := seenVersions[version.Version]; duplicate {
			t.Fatalf("duplicate package version %q", version.Version)
		}
		seenVersions[version.Version] = struct{}{}
		for _, relative := range []string{
			version.ChartPath, version.ArtifactLock, version.KindProfile,
			version.ProductionValuesDocument, version.ProductionRenderProfile, version.Verification,
		} {
			if !safeRelativePath(relative) {
				t.Fatalf("unsafe package path %q", relative)
			}
			if _, err := os.Stat(filepath.Join(root, relative)); err != nil {
				t.Fatalf("package path %q: %v", relative, err)
			}
		}

		loaded, err := loader.LoadDir(filepath.Join(root, version.ChartPath))
		if err != nil {
			t.Fatalf("load chart %s: %v", version.Version, err)
		}
		if loaded.Metadata.Name != "opshub-logging" || loaded.Metadata.Version != version.Version {
			t.Fatalf("chart identity = %s/%s, want opshub-logging/%s", loaded.Metadata.Name, loaded.Metadata.Version, version.Version)
		}
		validateDependencies(t, loaded, upstream)
		if loaded.Lock == nil {
			t.Fatalf("chart %s has no Chart.lock", version.Version)
		}
		wantLockDigest := helmDependencyLockDigest(t, loaded.Metadata.Dependencies, loaded.Lock.Dependencies)
		if loaded.Lock.Digest != wantLockDigest {
			t.Fatalf("chart %s lock digest = %q, want %q", version.Version, loaded.Lock.Digest, wantLockDigest)
		}

		locked := readJSON[artifactLock](t, filepath.Join(root, version.ArtifactLock))
		if locked.SchemaVersion != "opshub-package-artifact-lock/v1" || locked.PackageKey != "opshub-logging" ||
			locked.PackageVersion != version.Version || locked.ChartPath != "chart" ||
			locked.ArtifactDigestAlgorithm != "sha256-canonical-chart-tree-v1" {
			t.Fatalf("invalid artifact lock for %s: %#v", version.Version, locked)
		}
		wantArtifactDigest := canonicalChartTreeDigest(t, filepath.Join(root, version.ChartPath))
		if locked.ArtifactDigest != wantArtifactDigest || version.ArtifactDigest != wantArtifactDigest {
			t.Fatalf("version %s artifact digest lock/package/want = %q/%q/%q", version.Version, locked.ArtifactDigest, version.ArtifactDigest, wantArtifactDigest)
		}
		if _, duplicate := seenDigests[wantArtifactDigest]; duplicate {
			t.Fatalf("wrapper versions unexpectedly share artifact digest %s", wantArtifactDigest)
		}
		seenDigests[wantArtifactDigest] = struct{}{}
		validateArtifactDependencies(t, locked, upstream)
		if locked.Promotion.Status != "not-promoted" || !strings.HasPrefix(locked.Promotion.PromotionInputDigest, "sha256:") ||
			!isSHA256(strings.TrimPrefix(locked.Promotion.PromotionInputDigest, "sha256:")) || locked.Promotion.InternalOCIArtifactDigest != nil ||
			locked.Promotion.SignatureBundleDigest != nil {
			t.Fatalf("fixture %s must not claim promotion: %#v", version.Version, locked.Promotion)
		}
	}
	if _, ok := seenVersions["0.1.0"]; !ok {
		t.Fatal("package version 0.1.0 missing")
	}
	if _, ok := seenVersions["0.2.0"]; !ok {
		t.Fatal("package version 0.2.0 missing")
	}
}

func TestKindProfilesAreMonolithicPersistentAndCollectedByAlloy(t *testing.T) {
	root := packageRoot(t)
	pack := readYAML[packageSource](t, filepath.Join(root, "package.yaml"))
	for _, version := range pack.Spec.Versions {
		t.Run(version.Version, func(t *testing.T) {
			chartPath := filepath.Join(root, version.ChartPath)
			loaded, err := loader.LoadDir(chartPath)
			if err != nil {
				t.Fatal(err)
			}
			values := mergedValues(t, filepath.Join(chartPath, "values.yaml"), filepath.Join(root, version.KindProfile))
			assertKindPolicy(t, values)
			if err := chartutil.ValidateAgainstSchema(loaded, values); err != nil {
				t.Fatalf("kind values schema: %v", err)
			}
			rendered, err := renderWrapper(loaded, values)
			if err != nil {
				t.Fatalf("render kind wrapper: %v", err)
			}
			marker := "opshub-logging-canary-v" + strings.TrimPrefix(version.Version, "0.")[:1]
			for _, required := range []string{
				"kind: Deployment", marker, "opshub.io/log-canary: \"true\"",
				"docker.io/library/busybox@sha256:73aaf090f3d85aa34ee199857f03fa3a95c8ede2ffd4cc2cdb5b94e566b11662",
			} {
				if !strings.Contains(rendered, required) {
					t.Fatalf("kind wrapper %s missing %q", version.Version, required)
				}
			}
			assertNoRenderedSecretOrHook(t, rendered)
			verification := string(readFile(t, filepath.Join(root, version.Verification)))
			if !strings.Contains(verification, marker) || !strings.Contains(verification, "/loki/api/v1/query_range") ||
				!strings.Contains(verification, "minimumEntries: 1") {
				t.Fatalf("verification contract for %s is incomplete", version.Version)
			}
		})
	}
}

func TestWrapperDefaultsFailClosedWithoutReviewedProfile(t *testing.T) {
	root := packageRoot(t)
	pack := readYAML[packageSource](t, filepath.Join(root, "package.yaml"))
	for _, version := range pack.Spec.Versions {
		t.Run(version.Version, func(t *testing.T) {
			loaded, err := loader.LoadDir(filepath.Join(root, version.ChartPath))
			if err != nil {
				t.Fatal(err)
			}
			values, err := chartutil.ReadValuesFile(filepath.Join(root, version.ChartPath, "values.yaml"))
			if err != nil {
				t.Fatal(err)
			}
			if _, err := renderWrapper(loaded, values.AsMap()); err == nil {
				t.Fatal("wrapper defaults rendered without choosing a reviewed profile")
			}
		})
	}
}

func TestProductionProfilesRequireCanonicalSecretRefAndRejectFilesystemOrMinIO(t *testing.T) {
	root := packageRoot(t)
	pack := readYAML[packageSource](t, filepath.Join(root, "package.yaml"))
	for _, version := range pack.Spec.Versions {
		t.Run(version.Version, func(t *testing.T) {
			chartPath := filepath.Join(root, version.ChartPath)
			loaded, err := loader.LoadDir(chartPath)
			if err != nil {
				t.Fatal(err)
			}
			uiSchemaRaw := readFile(t, filepath.Join(chartPath, "ui.schema.json"))
			valuesSchemaRaw := readFile(t, filepath.Join(chartPath, "values.schema.json"))
			uiSchema, err := lifecycle.ParseAndValidateUISchema(uiSchemaRaw, valuesSchemaRaw, lifecycle.UISchemaPolicy{
				AllowedSecretPurposes: map[string]struct{}{"s3-credentials": {}},
			})
			if err != nil {
				t.Fatalf("restricted ui schema: %v", err)
			}
			documentRaw := readFile(t, filepath.Join(root, version.ProductionValuesDocument))
			document, err := lifecycle.ParseAdvancedValuesYAML(documentRaw)
			if err != nil {
				t.Fatalf("production values document: %v", err)
			}
			refs, err := lifecycle.ValidateValuesDocument(document, uiSchema, capability.SecretScope{TenantUID: "demo-tenant"})
			if err != nil {
				t.Fatalf("production SecretRef: %v", err)
			}
			if ref, ok := refs["objectStorage"]; !ok || ref.Provider != capability.SecretProviderOpsHub || ref.Version != "1" {
				t.Fatalf("unexpected object storage SecretRef: %#v", refs)
			}
			withoutSecret := document
			withoutSecret.SecretRefs = map[string]string{}
			if _, err := lifecycle.ValidateValuesDocument(withoutSecret, uiSchema, capability.SecretScope{TenantUID: "demo-tenant"}); err == nil || !strings.Contains(err.Error(), "SECRET_BINDING_REQUIRED") {
				t.Fatalf("missing production SecretRef error = %v", err)
			}

			values := mergedValues(t, filepath.Join(chartPath, "values.yaml"), filepath.Join(root, version.ProductionRenderProfile))
			assertProductionPolicy(t, values)
			if err := chartutil.ValidateAgainstSchema(loaded, values); err != nil {
				t.Fatalf("production values schema: %v", err)
			}
			rendered, err := renderWrapper(loaded, values)
			if err != nil {
				t.Fatalf("render production wrapper: %v", err)
			}
			assertNoRenderedSecretOrHook(t, rendered)

			filesystem := deepCopyValues(t, values)
			mustMap(t, mustMap(t, filesystem, "loki"), "loki")["storage"] = map[string]interface{}{"type": "filesystem"}
			if _, err := renderWrapper(loaded, filesystem); err == nil || !strings.Contains(err.Error(), "PRODUCTION_FILESYSTEM_FORBIDDEN") {
				t.Fatalf("production filesystem error = %v", err)
			}
			minio := deepCopyValues(t, values)
			mustMap(t, mustMap(t, minio, "loki"), "minio")["enabled"] = true
			if _, err := renderWrapper(loaded, minio); err == nil ||
				(!strings.Contains(err.Error(), "BUILTIN_MINIO_FORBIDDEN") && !strings.Contains(err.Error(), "/loki/minio/enabled")) {
				t.Fatalf("production MinIO error = %v", err)
			}
			missingMapping := deepCopyValues(t, values)
			mustMap(t, mustMap(t, missingMapping, "opshub"), "objectStorage")["existingSecretName"] = ""
			if _, err := renderWrapper(loaded, missingMapping); err == nil || !strings.Contains(err.Error(), "PRODUCTION_OBJECT_STORAGE_SECRET_REF_REQUIRED") {
				t.Fatalf("production missing materialized SecretRef error = %v", err)
			}
			plainCredential := deepCopyValues(t, values)
			s3 := mustMap(t, mustMap(t, mustMap(t, plainCredential, "loki"), "loki"), "storage")
			mustMap(t, s3, "s3")["accessKeyId"] = "inline-credential"
			if _, err := renderWrapper(loaded, plainCredential); err == nil || !strings.Contains(err.Error(), "PRODUCTION_SECRET_MATERIAL_FORBIDDEN") {
				t.Fatalf("production plain credential error = %v", err)
			}
		})
	}
}

func TestPackageAssetsContainNoMutableImageOrPlainSecret(t *testing.T) {
	root := packageRoot(t)
	err := filepath.WalkDir(root, func(path string, entry fs.DirEntry, walkErr error) error {
		if walkErr != nil {
			return walkErr
		}
		if entry.IsDir() || strings.HasSuffix(entry.Name(), "_test.go") {
			return nil
		}
		contents := readFile(t, path)
		lower := strings.ToLower(string(contents))
		if strings.Contains(lower, ":latest") || strings.Contains(lower, "tag: latest") {
			return fmt.Errorf("mutable image tag in %s", path)
		}
		for _, forbidden := range []string{"AKIA", "BEGIN PRIVATE KEY", "rootPassword:", "secretKey: super", "password: super"} {
			if strings.Contains(string(contents), forbidden) {
				return fmt.Errorf("possible plain secret %q in %s", forbidden, path)
			}
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
}

func TestPackageVersionsRenderWithVerifiedUpstreamDependencies(t *testing.T) {
	cache := os.Getenv("OPSHUB_LOGGING_UPSTREAM_CACHE")
	if cache == "" {
		t.Skip("set OPSHUB_LOGGING_UPSTREAM_CACHE to a directory containing the locked chart archives")
	}
	root := packageRoot(t)
	pack := readYAML[packageSource](t, filepath.Join(root, "package.yaml"))
	upstream := readJSON[upstreamLock](t, filepath.Join(root, "upstream.lock.json"))
	for _, version := range pack.Spec.Versions {
		t.Run(version.Version, func(t *testing.T) {
			loaded, err := loader.LoadDir(filepath.Join(root, version.ChartPath))
			if err != nil {
				t.Fatal(err)
			}
			for _, source := range upstream.Charts {
				archivePath := filepath.Join(cache, source.Name+"-"+source.Version+".tgz")
				contents := readFile(t, archivePath)
				digest := sha256.Sum256(contents)
				if hex.EncodeToString(digest[:]) != source.SHA256 {
					t.Fatalf("%s archive digest does not match upstream lock", source.Name)
				}
				dependency, err := loader.LoadFile(archivePath)
				if err != nil {
					t.Fatalf("load %s dependency: %v", source.Name, err)
				}
				if dependency.Metadata.Name != source.Name || dependency.Metadata.Version != source.Version || dependency.Metadata.AppVersion != source.AppVersion {
					t.Fatalf("dependency identity %s/%s/%s differs from lock", dependency.Metadata.Name, dependency.Metadata.Version, dependency.Metadata.AppVersion)
				}
				loaded.AddDependency(dependency)
			}
			kindValues := mergedValues(t, filepath.Join(root, version.ChartPath, "values.yaml"), filepath.Join(root, version.KindProfile))
			if err := chartutil.ProcessDependencies(loaded, kindValues); err != nil {
				t.Fatalf("process dependencies: %v", err)
			}
			rendered, err := renderWrapper(loaded, kindValues)
			if err != nil {
				t.Fatalf("render full dependency tree: %v", err)
			}
			for _, required := range []string{
				"kind: StatefulSet", "kind: DaemonSet", "kind: Deployment", "fieldPath: spec.nodeName",
				"sha256:d70e4659623f3e109af669cae76fe2a5dd5be54e2298fe8aed380d982fbc2500",
				"sha256:b8ec653c44235fbe910879145dac3597d66b0aaecf60bcbbe82580767771a839",
			} {
				if !strings.Contains(rendered, required) {
					t.Fatalf("full render missing %q", required)
				}
			}
			assertRenderedImagesLocked(t, rendered)
			assertNoRenderedSecretOrHook(t, rendered)

			productionValues := mergedValues(t, filepath.Join(root, version.ChartPath, "values.yaml"), filepath.Join(root, version.ProductionRenderProfile))
			productionRendered, err := renderWrapper(loaded, productionValues)
			if err != nil {
				t.Fatalf("render full production dependency tree: %v", err)
			}
			for _, required := range []string{
				"opshub-sec-0f4f3c2b9a41", "${AWS_ACCESS_KEY_ID}", "${AWS_SECRET_ACCESS_KEY}",
			} {
				if !strings.Contains(productionRendered, required) {
					t.Fatalf("full production render missing redacted reference %q", required)
				}
			}
			assertNoRenderedSecretOrHook(t, productionRendered)
		})
	}
}

func validateUpstreamLock(t *testing.T, root string, locked upstreamLock) {
	t.Helper()
	if locked.SchemaVersion != "opshub-package-upstream-lock/v1" || locked.PackageKey != "opshub-logging" ||
		locked.VerifiedAt == "" || len(locked.Charts) != 2 || len(locked.Images) != 3 {
		t.Fatalf("invalid upstream lock: %#v", locked)
	}
	toolLockPath := filepath.Clean(filepath.Join(root, locked.ToolsLock))
	kubernetesRoot := filepath.Clean(filepath.Join(root, "../../.."))
	wantToolLockPath := filepath.Join(kubernetesRoot, "capability", "supply-chain-tools.lock.json")
	if toolLockPath != wantToolLockPath {
		t.Fatalf("tool lock path = %q, want %q", toolLockPath, wantToolLockPath)
	}
	if _, err := os.Stat(toolLockPath); err != nil {
		t.Fatalf("tool lock: %v", err)
	}
	if locked.Promotion.Status != "source-fixture-only" || !locked.Promotion.InternalOCIRequired ||
		!locked.Promotion.DigestPinRequired || !locked.Promotion.SignatureRequired ||
		!locked.Promotion.SBOMRequired || !locked.Promotion.CVEScanRequired {
		t.Fatalf("promotion policy is not fail closed: %#v", locked.Promotion)
	}
	if locked.ProvenanceTrust.PublicKeyURL != "https://grafana-community.github.io/helm-charts/pubkey.gpg" ||
		locked.ProvenanceTrust.PublicKeySHA256 != "8f095762cf0a92c904896590868b97fa80a9f70d04e01227dafc842251fc7a49" ||
		locked.ProvenanceTrust.HelmKeyringSHA256 != "6698c46afc606910b0dfc89ac5d902f2b8102181e5352e25cc15153b4572c865" ||
		len(locked.ProvenanceTrust.AllowedFingerprints) != 1 ||
		locked.ProvenanceTrust.AllowedFingerprints[0] != "84275654C470636BB88BDCD1C0EA64E52D7A0D41" {
		t.Fatalf("provenance trust root is not immutable: %#v", locked.ProvenanceTrust)
	}
	for _, item := range locked.Charts {
		if !isSHA256(item.SHA256) || len(item.SourceCommit) != 40 || strings.Contains(item.Version, "*") ||
			!strings.Contains(item.ArtifactURL, item.Version) {
			t.Fatalf("chart is not immutable: %#v", item)
		}
		switch item.Name {
		case "loki":
			if item.Version != lokiChartVersion || item.AppVersion != "3.7.7" || item.SHA256 != lokiChartDigest ||
				item.Repository != "https://grafana-community.github.io/helm-charts" ||
				!isSHA256(item.ProvenanceSHA256) || item.ProvenanceURL == "" ||
				item.VerificationPolicy != "sha256-and-helm-provenance" {
				t.Fatalf("invalid Loki lock: %#v", item)
			}
		case "alloy":
			if item.Version != alloyChartVersion || item.AppVersion != "v1.19.2" || item.SHA256 != alloyChartDigest ||
				item.Repository != "https://grafana.github.io/helm-charts" || item.ProvenanceURL != "" ||
				item.VerificationPolicy != "sha256-then-internal-signature-required" {
				t.Fatalf("invalid Alloy lock: %#v", item)
			}
		default:
			t.Fatalf("unknown chart in lock: %q", item.Name)
		}
	}
	for _, image := range locked.Images {
		if !strings.HasPrefix(image.Reference, "docker.io/") || !strings.Contains(image.Reference, ":") ||
			!strings.HasPrefix(image.PlatformIndexDigest, "sha256:") || !isSHA256(strings.TrimPrefix(image.PlatformIndexDigest, "sha256:")) {
			t.Fatalf("image is not pinned: %#v", image)
		}
	}
}

func validateDependencies(t *testing.T, loaded *chart.Chart, upstream upstreamLock) {
	t.Helper()
	if len(loaded.Metadata.Dependencies) != 2 {
		t.Fatalf("chart dependencies = %d, want 2", len(loaded.Metadata.Dependencies))
	}
	byName := map[string]*chart.Dependency{}
	for _, dependency := range loaded.Metadata.Dependencies {
		byName[dependency.Name] = dependency
		if dependency.Condition != dependency.Name+".enabled" || strings.ContainsAny(dependency.Version, "*^~<>") {
			t.Fatalf("dependency is not exact: %#v", dependency)
		}
	}
	for _, source := range upstream.Charts {
		dependency := byName[source.Name]
		if dependency == nil || dependency.Version != source.Version || dependency.Repository != source.Repository {
			t.Fatalf("dependency %s differs from upstream lock: %#v", source.Name, dependency)
		}
	}
}

func validateArtifactDependencies(t *testing.T, locked artifactLock, upstream upstreamLock) {
	t.Helper()
	if len(locked.Dependencies) != len(upstream.Charts) {
		t.Fatalf("artifact dependencies = %d", len(locked.Dependencies))
	}
	for _, dependency := range locked.Dependencies {
		found := false
		for _, source := range upstream.Charts {
			if dependency.Name == source.Name {
				found = dependency.Version == source.Version && dependency.Repository == source.Repository && dependency.SHA256 == source.SHA256
			}
		}
		if !found {
			t.Fatalf("artifact dependency does not match upstream lock: %#v", dependency)
		}
	}
}

func assertKindPolicy(t *testing.T, values map[string]interface{}) {
	t.Helper()
	opshub := mustMap(t, values, "opshub")
	loki := mustMap(t, values, "loki")
	innerLoki := mustMap(t, loki, "loki")
	singleBinary := mustMap(t, loki, "singleBinary")
	alloy := mustMap(t, values, "alloy")
	if opshub["profile"] != "kind" || mustMap(t, opshub, "objectStorage")["provider"] != "filesystem" ||
		loki["deploymentMode"] != "Monolithic" || integerValue(singleBinary["replicas"]) != 1 ||
		mustMap(t, loki, "minio")["enabled"] != false || mustMap(t, innerLoki, "storage")["type"] != "filesystem" ||
		mustMap(t, singleBinary, "persistence")["enabled"] != true ||
		mustMap(t, singleBinary, "persistence")["enableStatefulSetAutoDeletePVC"] != false ||
		mustMap(t, alloy, "controller")["type"] != "daemonset" {
		t.Fatalf("unsafe kind profile: %#v", values)
	}
	alloyConfig := mustMap(t, alloy, "alloy")
	if extraEnv, ok := alloyConfig["extraEnv"].([]interface{}); ok && len(extraEnv) != 0 {
		t.Fatalf("Alloy must use the upstream node identity environment without duplicates: %#v", extraEnv)
	}
	securityContext := mustMap(t, alloyConfig, "securityContext")
	if securityContext["runAsNonRoot"] != true || integerValue(securityContext["runAsUser"]) != 65534 ||
		integerValue(securityContext["runAsGroup"]) != 65534 {
		t.Fatalf("Alloy non-root identity is not pinned: %#v", securityContext)
	}
	configMap := mustMap(t, alloyConfig, "configMap")
	content, _ := configMap["content"].(string)
	for _, required := range []string{"spec.nodeName=", "loki.source.kubernetes", "loki.write", "/loki/api/v1/push"} {
		if !strings.Contains(content, required) {
			t.Fatalf("Alloy config missing %q", required)
		}
	}
	rbac := mustMap(t, alloy, "rbac")
	rules, ok := rbac["rules"].([]interface{})
	if !ok || len(rules) == 0 {
		t.Fatalf("Alloy RBAC rules are missing: %#v", rbac["rules"])
	}
	for _, rawRule := range rules {
		rule, ok := rawRule.(map[string]interface{})
		if !ok {
			t.Fatalf("Alloy RBAC rule is %T, want object", rawRule)
		}
		verbs, ok := rule["verbs"].([]interface{})
		if !ok {
			t.Fatalf("Alloy RBAC verbs are %T, want list", rule["verbs"])
		}
		for _, verb := range verbs {
			if verb != "get" && verb != "list" && verb != "watch" {
				t.Fatalf("Alloy RBAC contains write verb %q", verb)
			}
		}
	}
}

func assertProductionPolicy(t *testing.T, values map[string]interface{}) {
	t.Helper()
	opshub := mustMap(t, values, "opshub")
	storage := mustMap(t, opshub, "objectStorage")
	loki := mustMap(t, values, "loki")
	innerLoki := mustMap(t, loki, "loki")
	if opshub["profile"] != "production" || storage["provider"] != "s3" || storage["existingSecretName"] == "" ||
		mustMap(t, innerLoki, "storage")["type"] != "s3" || mustMap(t, loki, "minio")["enabled"] != false {
		t.Fatalf("unsafe production profile: %#v", values)
	}
	encoded, err := json.Marshal(values)
	if err != nil {
		t.Fatal(err)
	}
	for _, forbidden := range []string{"AKIA", "supersecret", "minio.enabled=true"} {
		if bytes.Contains(encoded, []byte(forbidden)) {
			t.Fatalf("plain secret or forbidden storage in production values: %s", forbidden)
		}
	}
	if !bytes.Contains(encoded, []byte("${AWS_ACCESS_KEY_ID}")) || !bytes.Contains(encoded, []byte("${AWS_SECRET_ACCESS_KEY}")) {
		t.Fatal("production object store must use environment references supplied by Secret materialization")
	}
}

func assertNoRenderedSecretOrHook(t *testing.T, rendered string) {
	t.Helper()
	for _, forbidden := range []string{"kind: Secret", "stringData:", "helm.sh/hook"} {
		if strings.Contains(rendered, forbidden) {
			t.Fatalf("wrapper rendered forbidden secret/hook field %q", forbidden)
		}
	}
}

func assertRenderedImagesLocked(t *testing.T, rendered string) {
	t.Helper()
	allowed := map[string]struct{}{
		"docker.io/grafana/loki@sha256:d70e4659623f3e109af669cae76fe2a5dd5be54e2298fe8aed380d982fbc2500":    {},
		"docker.io/grafana/alloy@sha256:b8ec653c44235fbe910879145dac3597d66b0aaecf60bcbbe82580767771a839":   {},
		"docker.io/library/busybox@sha256:73aaf090f3d85aa34ee199857f03fa3a95c8ede2ffd4cc2cdb5b94e566b11662": {},
	}
	seen := make(map[string]struct{}, len(allowed))
	for _, line := range strings.Split(rendered, "\n") {
		line = strings.TrimSpace(line)
		if !strings.HasPrefix(line, "image:") {
			continue
		}
		image := strings.Trim(strings.TrimSpace(strings.TrimPrefix(line, "image:")), "\"'")
		if image == "" {
			continue
		}
		if _, ok := allowed[image]; !ok {
			t.Errorf("rendered workload uses image outside the immutable package lock: %q", image)
			continue
		}
		seen[image] = struct{}{}
	}
	for image := range allowed {
		if _, ok := seen[image]; !ok {
			t.Errorf("locked image is missing from rendered workloads: %q", image)
		}
	}
}

func integerValue(value interface{}) int64 {
	switch typed := value.(type) {
	case int:
		return int64(typed)
	case int32:
		return int64(typed)
	case int64:
		return typed
	case float64:
		return int64(typed)
	case json.Number:
		parsed, _ := typed.Int64()
		return parsed
	default:
		return -1
	}
}

func renderWrapper(loaded *chart.Chart, values map[string]interface{}) (string, error) {
	renderValues, err := chartutil.ToRenderValues(loaded, values, chartutil.ReleaseOptions{
		Name: "opshub-logging", Namespace: "observability", Revision: 1, IsInstall: true,
	}, chartutil.DefaultCapabilities)
	if err != nil {
		return "", err
	}
	manifests, err := engine.Render(loaded, renderValues)
	if err != nil {
		return "", err
	}
	keys := make([]string, 0, len(manifests))
	for key := range manifests {
		keys = append(keys, key)
	}
	sort.Strings(keys)
	var output strings.Builder
	for _, key := range keys {
		output.WriteString(manifests[key])
		output.WriteByte('\n')
	}
	return output.String(), nil
}

func mergedValues(t *testing.T, defaultsPath, overridePath string) map[string]interface{} {
	t.Helper()
	defaults, err := chartutil.ReadValuesFile(defaultsPath)
	if err != nil {
		t.Fatal(err)
	}
	override, err := chartutil.ReadValuesFile(overridePath)
	if err != nil {
		t.Fatal(err)
	}
	return chartutil.CoalesceTables(override.AsMap(), defaults.AsMap())
}

func deepCopyValues(t *testing.T, values map[string]interface{}) map[string]interface{} {
	t.Helper()
	encoded, err := json.Marshal(values)
	if err != nil {
		t.Fatal(err)
	}
	var result map[string]interface{}
	decoder := json.NewDecoder(bytes.NewReader(encoded))
	decoder.UseNumber()
	if err := decoder.Decode(&result); err != nil {
		t.Fatal(err)
	}
	return result
}

func mustMap(t *testing.T, values map[string]interface{}, key string) map[string]interface{} {
	t.Helper()
	value, ok := values[key].(map[string]interface{})
	if !ok {
		t.Fatalf("%s is %T, want object", key, values[key])
	}
	return value
}

func helmDependencyLockDigest(t *testing.T, requested, locked []*chart.Dependency) string {
	t.Helper()
	encoded, err := json.Marshal([2][]*chart.Dependency{requested, locked})
	if err != nil {
		t.Fatal(err)
	}
	digest := sha256.Sum256(encoded)
	return "sha256:" + hex.EncodeToString(digest[:])
}

func canonicalChartTreeDigest(t *testing.T, root string) string {
	t.Helper()
	paths := make([]string, 0)
	if err := filepath.WalkDir(root, func(path string, entry fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if entry.Type()&os.ModeSymlink != 0 {
			return fmt.Errorf("chart contains symlink %s", path)
		}
		if entry.IsDir() {
			return nil
		}
		relative, err := filepath.Rel(root, path)
		if err != nil {
			return err
		}
		paths = append(paths, filepath.ToSlash(relative))
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	sort.Strings(paths)
	hasher := sha256.New()
	hasher.Write([]byte("sha256-canonical-chart-tree-v1\n"))
	for _, relative := range paths {
		contents := readFile(t, filepath.Join(root, filepath.FromSlash(relative)))
		var size [8]byte
		binary.BigEndian.PutUint64(size[:], uint64(len(contents)))
		hasher.Write([]byte(relative))
		hasher.Write([]byte{0})
		hasher.Write(size[:])
		hasher.Write(contents)
	}
	return "sha256:" + hex.EncodeToString(hasher.Sum(nil))
}

func safeRelativePath(value string) bool {
	if value == "" || filepath.IsAbs(value) || strings.Contains(value, "\\") {
		return false
	}
	cleaned := filepath.Clean(value)
	return cleaned != "." && cleaned != ".." && !strings.HasPrefix(cleaned, ".."+string(filepath.Separator))
}

func isSHA256(value string) bool {
	if len(value) != 64 {
		return false
	}
	_, err := hex.DecodeString(value)
	return err == nil
}

func packageRoot(t *testing.T) string {
	t.Helper()
	root, err := os.Getwd()
	if err != nil {
		t.Fatal(err)
	}
	return root
}

func readFile(t *testing.T, path string) []byte {
	t.Helper()
	value, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	return value
}

func readYAML[T any](t *testing.T, path string) T {
	t.Helper()
	var result T
	decoder := yaml.NewDecoder(bytes.NewReader(readFile(t, path)))
	decoder.KnownFields(true)
	if err := decoder.Decode(&result); err != nil {
		t.Fatalf("decode %s: %v", path, err)
	}
	var extra interface{}
	if err := decoder.Decode(&extra); !errors.Is(err, io.EOF) {
		t.Fatalf("%s contains more than one YAML document", path)
	}
	return result
}

func readJSON[T any](t *testing.T, path string) T {
	t.Helper()
	var result T
	decoder := json.NewDecoder(bytes.NewReader(readFile(t, path)))
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(&result); err != nil {
		t.Fatalf("decode %s: %v", path, err)
	}
	var extra interface{}
	if err := decoder.Decode(&extra); !errors.Is(err, io.EOF) {
		t.Fatalf("%s contains more than one JSON value", path)
	}
	return result
}
