package service

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/DATA-DOG/go-sqlmock"
	"github.com/ydcloud-dy/opshub/plugins/kubernetes/model"
	"k8s.io/client-go/rest"
)

func helmTestArchive(t *testing.T, files map[string]string) []byte {
	t.Helper()
	var output bytes.Buffer
	gzipWriter := gzip.NewWriter(&output)
	tarWriter := tar.NewWriter(gzipWriter)
	defaults := map[string]string{"sample/Chart.yaml": "apiVersion: v2\nname: sample\nversion: 1.0.0\n", "sample/values.yaml": "message: first\nport: 80\n"}
	for name, data := range files {
		defaults[name] = data
	}
	for name, data := range defaults {
		if err := tarWriter.WriteHeader(&tar.Header{Name: name, Typeflag: tar.TypeReg, Mode: 0600, Size: int64(len(data))}); err != nil {
			t.Fatal(err)
		}
		if _, err := tarWriter.Write([]byte(data)); err != nil {
			t.Fatal(err)
		}
	}
	if err := tarWriter.Close(); err != nil {
		t.Fatal(err)
	}
	if err := gzipWriter.Close(); err != nil {
		t.Fatal(err)
	}
	return output.Bytes()
}

func TestHelmPlanEncryptionBindsIdentityAndPreview(t *testing.T) {
	key := bytes.Repeat([]byte{7}, 32)
	plan := model.HelmReleasePlan{ID: "plan", ActorID: 2, ClusterID: 3, Namespace: "demo", ReleaseName: "app", Action: "install", Digest: "digest", PublicJSON: `{"redacted":true}`, ExpiresAt: time.Now().UTC().Truncate(time.Second)}
	material := helmPlanMaterial{ChartArchive: []byte("private-chart"), ChartDigest: helmContentDigest([]byte("private-chart")), Values: map[string]interface{}{"any-key": "sentinel-password"}}
	ciphertext, err := sealHelmPlanMaterial(key, &plan, material)
	if err != nil {
		t.Fatal(err)
	}
	if bytes.Contains(ciphertext, []byte("sentinel-password")) || bytes.Contains(ciphertext, []byte("private-chart")) {
		t.Fatal("plaintext leaked")
	}
	plan.EncryptedMaterial = ciphertext
	if _, err := openHelmPlanMaterial(key, &plan); err != nil {
		t.Fatal(err)
	}
	second, err := sealHelmPlanMaterial(key, &plan, material)
	if err != nil || bytes.Equal(second, ciphertext) {
		t.Fatal("nonce must be fresh")
	}
	for name, tamper := range map[string]func(*model.HelmReleasePlan){"actor": func(p *model.HelmReleasePlan) { p.ActorID++ }, "namespace": func(p *model.HelmReleasePlan) { p.Namespace = "elsewhere" }, "digest": func(p *model.HelmReleasePlan) { p.Digest = "changed" }, "preview": func(p *model.HelmReleasePlan) { p.PublicJSON = `{"redacted":false}` }, "expiry": func(p *model.HelmReleasePlan) { p.ExpiresAt = p.ExpiresAt.Add(time.Second) }} {
		t.Run(name, func(t *testing.T) {
			p := plan
			tamper(&p)
			if _, err := openHelmPlanMaterial(key, &p); !errors.Is(err, ErrHelmPlanRejected) {
				t.Fatalf("accepted tampered plan: %v", err)
			}
		})
	}
}

func TestHelmPlanChartAndRequestBoundaries(t *testing.T) {
	good := helmTestArchive(t, map[string]string{"sample/templates/config.yaml": "apiVersion: v1\nkind: ConfigMap\nmetadata:\n  name: sample\n"})
	if _, err := loadControlledHelmChart(good); err != nil {
		t.Fatal(err)
	}
	for name, files := range map[string]map[string]string{"lookup": {"sample/templates/bad.yaml": `{{ lookup "v1" "Secret" "default" "x" }}`}, "tpl": {"sample/templates/bad.yaml": `{{ tpl .Values.message . }}`}, "hook": {"sample/templates/bad.yaml": "helm.sh/hook: pre-install"}, "crd": {"sample/crds/type.yaml": "kind: CustomResourceDefinition"}, "traversal": {"../../escape": "x"}, "nestedArchive": {"sample/charts/dep.tgz": "x"}, "remoteDependency": {"sample/Chart.yaml": "apiVersion: v2\nname: sample\nversion: 1.0.0\ndependencies:\n- name: dep\n  version: 1.0.0\n  repository: https://example.com/charts\n"}} {
		t.Run(name, func(t *testing.T) {
			if _, err := loadControlledHelmChart(helmTestArchive(t, files)); !errors.Is(err, ErrHelmChartUnsupported) {
				t.Fatalf("accepted unsupported archive: %v", err)
			}
		})
	}
	request := HelmPlanRequest{Action: "install", Namespace: "demo", ReleaseName: "app", ChartArchive: base64.StdEncoding.EncodeToString(good), ValuesYAML: "key: first\nkey: second"}
	if _, _, err := validateHelmPlanRequest(&request); err == nil {
		t.Fatal("accepted duplicate values")
	}
	request.ValuesYAML = "secret: hidden"
	if _, values, err := validateHelmPlanRequest(&request); err != nil || values["secret"] != "hidden" || request.TimeoutSeconds != 300 {
		t.Fatalf("invalid valid request: %v", err)
	}
	request.Action = "rollback"
	request.TargetRevision = 1
	if _, _, err := validateHelmPlanRequest(&request); err == nil {
		t.Fatal("rollback accepted override chart/values")
	}
}

func TestHelmPlanManifestRejectsScopeAndUnsupportedKinds(t *testing.T) {
	for _, manifest := range []string{"apiVersion: v1\nkind: Namespace\nmetadata:\n  name: other", "apiVersion: v1\nkind: Secret\nmetadata:\n  name: secret\n  namespace: other", "apiVersion: sample.io/v1\nkind: Widget\nmetadata:\n  name: widget", "apiVersion: v1\nkind: ConfigMap\nmetadata:\n  name: kept\n  annotations:\n    helm.sh/resource-policy: keep"} {
		if _, _, err := decodeHelmPlanManifest(manifest, "demo", "app"); !errors.Is(err, ErrHelmChartUnsupported) {
			t.Fatalf("accepted unsupported manifest: %v", err)
		}
	}
	objects, _, err := decodeHelmPlanManifest("apiVersion: v1\nkind: Secret\nmetadata:\n  name: valid\nstringData:\n  any: hidden", "demo", "app")
	if err != nil {
		t.Fatal(err)
	}
	for _, object := range objects {
		if object.GetNamespace() != "demo" || object.GetAnnotations()["meta.helm.sh/release-name"] != "app" {
			t.Fatal("ownership not pinned")
		}
	}
}

type helmTestTransport func(*http.Request) (*http.Response, error)

func (f helmTestTransport) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }
func helmTestResponse(body string) *http.Response {
	return &http.Response{StatusCode: 200, Header: make(http.Header), Body: io.NopCloser(strings.NewReader(body))}
}

func TestHelmPlanTransportEnforcesCASLeaseAndTarget(t *testing.T) {
	plan := &model.HelmReleasePlan{Namespace: "demo", ReleaseName: "app"}
	object := helmPlanObject{Version: "v1", Resource: "configmaps", Namespace: "demo", Name: "cfg", Exists: true, UID: "uid-original", ResourceVersion: "7", Change: "update"}
	checks, writes := 0, 0
	allow := true
	guard := newHelmPlanTransportGuard(context.Background(), plan, helmPlanMaterial{Objects: []helmPlanObject{object}}, func(context.Context) error {
		checks++
		if !allow {
			return errors.New("revoked")
		}
		return nil
	})
	transport := helmGuardedRoundTripper{guard: guard, base: helmTestTransport(func(r *http.Request) (*http.Response, error) {
		writes++
		var input map[string]interface{}
		if err := json.NewDecoder(r.Body).Decode(&input); err != nil {
			t.Fatal(err)
		}
		metadata := input["metadata"].(map[string]interface{})
		if metadata["uid"] != "uid-original" || metadata["resourceVersion"] != "7" {
			t.Fatal("CAS missing")
		}
		return helmTestResponse(`{"metadata":{"uid":"uid-original","resourceVersion":"8"}}`), nil
	})}
	request, _ := http.NewRequest(http.MethodPatch, "https://cluster/api/v1/namespaces/demo/configmaps/cfg", strings.NewReader(`{"data":{"key":"new"}}`))
	if _, err := transport.RoundTrip(request); err != nil {
		t.Fatal(err)
	}
	if checks != 1 || writes != 1 || guard.targets[object.key()].ResourceVersion != "8" || !guard.attemptedMutation() {
		t.Fatal("guard did not advance its baseline")
	}
	for _, path := range []string{"/api/v1/namespaces/demo/configmaps/other", "/api/v1/namespaces/other/configmaps/cfg", "/api/v1/namespaces/demo/configmaps/cfg/status"} {
		request, _ := http.NewRequest(http.MethodPatch, "https://cluster"+path, strings.NewReader(`{}`))
		if _, err := transport.RoundTrip(request); err == nil {
			t.Fatal("out-of-plan write accepted")
		}
	}
	allow = false
	request, _ = http.NewRequest(http.MethodPatch, "https://cluster/api/v1/namespaces/demo/configmaps/cfg", strings.NewReader(`{}`))
	if _, err := transport.RoundTrip(request); err == nil || writes != 1 {
		t.Fatal("revoked lease wrote")
	}
}

func TestHelmPlanReadOnlyTransportRejectsMutationAndCrossNamespaceDryRun(t *testing.T) {
	calls := 0
	transport := helmReadOnlyRoundTripper{ctx: context.Background(), namespace: "demo", base: helmTestTransport(func(*http.Request) (*http.Response, error) { calls++; return helmTestResponse(`{}`), nil })}
	for _, path := range []string{"/api/v1/namespaces/demo/secrets", "/api/v1/namespaces/other/secrets?dryRun=All", "/api/v1/namespaces?dryRun=All"} {
		request, _ := http.NewRequest(http.MethodPost, "https://cluster"+path, strings.NewReader(`{}`))
		if _, err := transport.RoundTrip(request); err == nil {
			t.Fatal("unsafe preflight write accepted")
		}
	}
	request, _ := http.NewRequest(http.MethodPost, "https://cluster/api/v1/namespaces/demo/secrets?dryRun=All", strings.NewReader(`{}`))
	if _, err := transport.RoundTrip(request); err != nil || calls != 1 {
		t.Fatal("dry-run rejected")
	}
}

func TestHelmPlanTransportRejectsChangedSecretList(t *testing.T) {
	plan := &model.HelmReleasePlan{Namespace: "demo", ReleaseName: "app"}
	material := helmPlanMaterial{Baseline: helmPlanBaseline{Revision: 1, StorageName: "sh.helm.release.v1.app.v1", UID: "original", ResourceVersion: "1"}}
	guard := newHelmPlanTransportGuard(context.Background(), plan, material, func(context.Context) error { return nil })
	transport := helmGuardedRoundTripper{guard: guard, base: helmTestTransport(func(*http.Request) (*http.Response, error) {
		return helmTestResponse(`{"items":[{"metadata":{"name":"sh.helm.release.v1.app.v1","uid":"replaced","resourceVersion":"99"}}]}`), nil
	})}
	request, _ := http.NewRequest(http.MethodGet, "https://cluster/api/v1/namespaces/demo/secrets?labelSelector=owner%3Dhelm", nil)
	if _, err := transport.RoundTrip(request); !errors.Is(err, ErrHelmPlanRejected) || !guard.failedRequest() {
		t.Fatal("changed pinned SecretList accepted or error not retained")
	}
}

func TestHelmPlanQueuedMutationRechecksLeaseAfterLock(t *testing.T) {
	plan := &model.HelmReleasePlan{Namespace: "demo", ReleaseName: "app"}
	material := helmPlanMaterial{Objects: []helmPlanObject{{Version: "v1", Resource: "configmaps", Namespace: "demo", Name: "a", UID: "a", ResourceVersion: "1", Exists: true, Change: "update"}, {Version: "v1", Resource: "configmaps", Namespace: "demo", Name: "b", UID: "b", ResourceVersion: "1", Exists: true, Change: "update"}}}
	var revoked atomic.Bool
	var writes atomic.Int32
	entered, release := make(chan struct{}), make(chan struct{})
	guard := newHelmPlanTransportGuard(context.Background(), plan, material, func(context.Context) error {
		if revoked.Load() {
			return errors.New("revoked")
		}
		return nil
	})
	transport := helmGuardedRoundTripper{guard: guard, base: helmTestTransport(func(*http.Request) (*http.Response, error) {
		if writes.Add(1) == 1 {
			close(entered)
			<-release
		}
		return helmTestResponse(`{"metadata":{"uid":"a","resourceVersion":"2"}}`), nil
	})}
	done := make(chan error, 2)
	invoke := func(name string) {
		req, _ := http.NewRequest(http.MethodPatch, "https://cluster/api/v1/namespaces/demo/configmaps/"+name, strings.NewReader(`{"data":{"key":"value"}}`))
		_, err := transport.RoundTrip(req)
		done <- err
	}
	go invoke("a")
	select {
	case <-entered:
	case <-time.After(time.Second):
		t.Fatal("write never started")
	}
	go invoke("b")
	revoked.Store(true)
	close(release)
	failures := 0
	for i := 0; i < 2; i++ {
		select {
		case err := <-done:
			if err != nil {
				failures++
			}
		case <-time.After(time.Second):
			t.Fatal("write deadlocked")
		}
	}
	if writes.Load() != 1 || failures != 1 || !guard.failedRequest() {
		t.Fatal("queued write escaped lease revocation")
	}
}

type helmPlanFakeRuntime struct {
	authCalls, recheckCalls int
	authErr                 error
}

func (r *helmPlanFakeRuntime) Prepare(_ context.Context, _ *rest.Config, _ HelmPlanRequest, archive []byte, values map[string]interface{}) (helmPlanMaterial, HelmChartSummary, error) {
	return helmPlanMaterial{ChartArchive: archive, ChartDigest: helmContentDigest(archive), Values: values, Objects: []helmPlanObject{}}, HelmChartSummary{Name: "sample", Version: "1.0.0"}, nil
}
func (r *helmPlanFakeRuntime) Authorize(context.Context, *rest.Config, string, helmPlanMaterial) error {
	r.authCalls++
	return r.authErr
}
func (r *helmPlanFakeRuntime) Recheck(context.Context, *rest.Config, *model.HelmReleasePlan, helmPlanMaterial) error {
	r.recheckCalls++
	return nil
}
func (r *helmPlanFakeRuntime) Execute(context.Context, *rest.Config, *model.HelmReleasePlan, helmPlanMaterial, func(context.Context) error) (json.RawMessage, error) {
	return nil, nil
}

func TestHelmPlanExpiredHistoryStillRequiresCurrentAuthority(t *testing.T) {
	key := bytes.Repeat([]byte{9}, 32)
	t.Setenv("OPSHUB_HELM_PLAN_KEY", base64.StdEncoding.EncodeToString(key))
	plan := model.HelmReleasePlan{ID: "ead60888-6682-452a-973e-62152349401e", ActorID: 7, ClusterID: 8, Namespace: "demo", ReleaseName: "app", Action: "install", Digest: "digest", PublicJSON: `{"digest":"digest","redacted":true}`, ExpiresAt: time.Now().Add(-time.Minute).Truncate(time.Second), SubmissionKey: "previous"}
	material := helmPlanMaterial{ChartArchive: []byte("chart"), ChartDigest: helmContentDigest([]byte("chart"))}
	var err error
	plan.EncryptedMaterial, err = sealHelmPlanMaterial(key, &plan, material)
	if err != nil {
		t.Fatal(err)
	}
	db, mock := governanceAccessDB(t)
	runtime := &helmPlanFakeRuntime{}
	service := &HelmPlanService{db: db, runtime: runtime, resolveConfig: func(_ context.Context, cluster, actor uint) (*rest.Config, error) {
		if actor != 7 || cluster != 8 {
			t.Fatal("wrong actor binding")
		}
		return &rest.Config{}, nil
	}}
	expectLoad := func() {
		mock.ExpectQuery("SELECT .* FROM `k8s_helm_release_plans` WHERE id = ").WithArgs(plan.ID, uint(7), uint(8), 1).WillReturnRows(sqlmock.NewRows([]string{"id", "actor_id", "cluster_id", "namespace", "release_name", "action", "digest", "encrypted_material", "public_json", "submission_key", "expires_at"}).AddRow(plan.ID, plan.ActorID, plan.ClusterID, plan.Namespace, plan.ReleaseName, plan.Action, plan.Digest, plan.EncryptedMaterial, plan.PublicJSON, plan.SubmissionKey, plan.ExpiresAt))
	}
	ref, _ := json.Marshal(helmOperationPlanReference{plan.ID, plan.Digest})
	request := ResourceOperationRequest{ActorID: 7, Kind: "helm.install", Target: model.ResourceRef{ClusterID: 8, APIGroup: "helm.sh", Version: "v3", Resource: "releases", Kind: "HelmRelease", Namespace: "demo", Name: "app"}, IdempotencyKey: "previous", Payload: ref}
	executor := &helmOperationExecutor{plans: service}
	expectLoad()
	if err := executor.Authorize(context.Background(), request); err != nil {
		t.Fatalf("expired historical operation hidden: %v", err)
	}
	expectLoad()
	if err := executor.Validate(context.Background(), request); !errors.Is(err, ErrHelmPlanRejected) || runtime.recheckCalls != 0 {
		t.Fatal("expired plan executable")
	}
	runtime.authErr = ErrClusterAccessDenied
	expectLoad()
	if err := executor.Authorize(context.Background(), request); !errors.Is(err, ErrClusterAccessDenied) {
		t.Fatal("revoked user still authorized")
	}
	request.Payload = json.RawMessage(`{"planId":"id","planDigest":"digest","values":{"secret":"hidden"}}`)
	if err := executor.Authorize(context.Background(), request); !errors.Is(err, ErrHelmPlanRejected) {
		t.Fatal("operation payload accepted secret or unknown keys")
	}
}

func TestHelmPlanMySQLEncryptedPersistenceAndSingleSubmission(t *testing.T) {
	db := resourceOperationMySQLDB(t)
	if err := MigrateHelmReleasePlans(db); err != nil {
		t.Fatal(err)
	}
	t.Setenv("OPSHUB_HELM_PLAN_KEY", base64.StdEncoding.EncodeToString(bytes.Repeat([]byte{4}, 32)))
	runtime := &helmPlanFakeRuntime{}
	s := &HelmPlanService{db: db, runtime: runtime, resolveConfig: func(context.Context, uint, uint) (*rest.Config, error) { return &rest.Config{}, nil }}
	archive := helmTestArchive(t, map[string]string{})
	preview, err := s.Create(context.Background(), 987654330, 987654330, HelmPlanRequest{Action: "install", Namespace: "demo", ReleaseName: "app", ChartArchive: base64.StdEncoding.EncodeToString(archive), ValuesYAML: "arbitraryPrivateKey: hidden-database-sentinel"})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = db.Where("id = ?", preview.ID).Delete(&model.HelmReleasePlan{}).Error })
	var stored model.HelmReleasePlan
	if err := db.First(&stored, "id = ?", preview.ID).Error; err != nil {
		t.Fatal(err)
	}
	if strings.Contains(stored.PublicJSON, "arbitraryPrivateKey") || bytes.Contains(stored.EncryptedMaterial, []byte("hidden-database-sentinel")) {
		t.Fatal("plan persisted sensitive plaintext")
	}
	if _, err := s.Get(context.Background(), 987654330, 987654330, preview.ID); err != nil {
		t.Fatalf("DB encryption roundtrip failed: %v", err)
	}
	if _, err := s.Get(context.Background(), 987654331, 987654330, preview.ID); !errors.Is(err, ErrHelmPlanRejected) {
		t.Fatal("cross-actor plan read allowed")
	}
	input, err := s.Submission(context.Background(), 987654330, 987654330, HelmPlanSubmission{PlanID: preview.ID, PlanDigest: preview.Digest, IdempotencyKey: "first"})
	if err != nil {
		t.Fatal(err)
	}
	executor := &helmOperationExecutor{plans: s}
	if err := executor.Validate(context.Background(), input); err != nil {
		t.Fatal(err)
	}
	if err := executor.Validate(context.Background(), input); err != nil {
		t.Fatalf("same-key retry failed: %v", err)
	}
	input.IdempotencyKey = "second"
	if err := executor.Validate(context.Background(), input); !errors.Is(err, ErrHelmPlanRejected) {
		t.Fatal("same plan reused under different operation")
	}
	if err := db.Model(&stored).Update("public_json", `{"digest":"`+preview.Digest+`","redacted":false}`).Error; err != nil {
		t.Fatal(err)
	}
	if _, err := s.Get(context.Background(), 987654330, 987654330, preview.ID); !errors.Is(err, ErrHelmPlanRejected) {
		t.Fatal("tampered DB preview accepted")
	}
}
