package service

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/ydcloud-dy/opshub/plugins/kubernetes/model"
)

type applicationExternalStub struct {
	resolve  func(model.ExternalAssetRef) model.ExternalAssetResolution
	evidence func(model.ExternalAssetRef, model.EvidenceWindow) []model.EvidenceSourceResult
}

func (f applicationExternalStub) Resolve(_ context.Context, _ uint, r model.ExternalAssetRef) (model.ExternalAssetResolution, error) {
	return f.resolve(r), nil
}
func (f applicationExternalStub) Evidence(_ context.Context, _ uint, r model.ExternalAssetRef, w model.EvidenceWindow) ([]model.EvidenceSourceResult, error) {
	if f.evidence == nil {
		return []model.EvidenceSourceResult{}, nil
	}
	return f.evidence(r, w), nil
}

type applicationKubernetesStub struct {
	resolve func(model.ResourceRef) model.ApplicationResourceResolution
}

func (f applicationKubernetesStub) Resolve(_ context.Context, _ uint, r model.ResourceRef) (model.ApplicationResourceResolution, error) {
	return f.resolve(r), nil
}
func (f applicationKubernetesStub) Evidence(context.Context, uint, model.ResourceRef, model.EvidenceWindow) ([]model.EvidenceSourceResult, error) {
	return []model.EvidenceSourceResult{}, nil
}

func TestApplicationNonreadyNeverRetainsIdentity(t *testing.T) {
	for _, status := range []string{"forbidden", "missing", "stale", "unavailable", "unknown"} {
		s := &ApplicationService{external: applicationExternalStub{resolve: func(ref model.ExternalAssetRef) model.ExternalAssetResolution {
			return model.ExternalAssetResolution{Status: status, Ref: ref, DisplayName: "private-host"}
		}}}
		view := s.resolveBinding(context.Background(), 1, model.ApplicationBinding{ID: "binding", Kind: "external", ExternalRef: &model.ExternalAssetRef{Kind: "host", ID: 7, Identity: "stable"}})
		encoded, _ := json.Marshal(view)
		if strings.Contains(string(encoded), "private-host") || strings.Contains(string(encoded), "stable") || view.ExternalRef != nil || view.VerifiedAt != nil {
			t.Fatalf("nonready leaked identity: %s", encoded)
		}
	}
	s := &ApplicationService{external: applicationExternalStub{resolve: func(ref model.ExternalAssetRef) model.ExternalAssetResolution {
		ref.Identity = "replacement"
		return model.ExternalAssetResolution{Status: "ready", Ref: ref, DisplayName: "new-host"}
	}}}
	view := s.resolveBinding(context.Background(), 1, model.ApplicationBinding{Kind: "external", ExternalRef: &model.ExternalAssetRef{Kind: "host", ID: 7, Identity: "original"}})
	if view.Status != "stale" || view.ExternalRef != nil || view.DisplayName != "" {
		t.Fatal("provider cannot silently replace bound identity")
	}
}

func TestApplicationWindowAndEvidenceLinksPreserveBoundaries(t *testing.T) {
	now := time.Now().UTC()
	window := model.EvidenceWindow{From: now.Add(-time.Hour), To: now}
	for _, w := range []model.EvidenceWindow{{From: now, To: now}, {From: now, To: now.Add(-time.Second)}, {From: now.Add(-25 * time.Hour), To: now}, {To: now}} {
		if ValidateEvidenceWindow(w) == nil {
			t.Fatal("invalid window accepted")
		}
	}
	if _, err := ParseEvidenceWindow("2026-10-03T09:00:00+08:00", "2026-10-03T10:00:00+08:00", now); err != nil {
		t.Fatal(err)
	}
	for _, path := range []string{"https://evil.test/", "//evil.test/", "/asset/hosts?next=https://evil.test", "/asset/hosts/../databases", "/asset/hosts/%2e%2e", "javascript:bad"} {
		if applicationEvidenceLink(&model.EvidenceLink{Path: path}, "app", "ctx", window) != nil {
			t.Fatal("unsafe navigation", path)
		}
	}
	link := applicationEvidenceLink(&model.EvidenceLink{Path: "/asset/databases", Query: map[string]string{"instanceId": "7", "redirect": "https://evil.test", "contextId": "forged"}}, "app", "ctx", window)
	if link == nil || link.Query["redirect"] != "" || link.Query["contextId"] != "ctx" || link.Query["evidenceFrom"] != window.From.Format(time.RFC3339Nano) {
		t.Fatal("deep link context was not fixed")
	}
	source := sanitizeApplicationSource(model.EvidenceSourceResult{Source: "logs", Status: "linked", Items: []model.EvidenceItem{{Title: "fabricated"}}, Link: &model.EvidenceLink{Path: "/kubernetes/logging"}}, "binding", "app", "ctx", window)
	if len(source.Items) != 0 || source.Status != "linked" {
		t.Fatal("linked entry must never become collected evidence")
	}
	source = sanitizeApplicationSource(model.EvidenceSourceResult{Source: "audit", Status: "forbidden", Items: []model.EvidenceItem{{Title: "private"}}, Link: link}, "binding", "app", "ctx", window)
	if len(source.Items) != 0 || source.Link != nil {
		t.Fatal("denied source leaked content")
	}
}

func TestApplicationBindingRequiresConfirmedIdentity(t *testing.T) {
	input := ApplicationBindingRequest{Kind: "external", ExternalRef: &model.ExternalAssetRef{Kind: "database", ID: 7}}
	if validateApplicationBinding(input, true) != nil || validateApplicationBinding(input, false) == nil {
		t.Fatal("empty external identity must only be previewable")
	}
	input.ExternalRef.Identity = "created-at-stamp"
	if validateApplicationBinding(input, false) != nil {
		t.Fatal("confirmed binding rejected")
	}
	input.ResourceRef = &model.ResourceRef{UID: "ambiguous"}
	if validateApplicationBinding(input, false) == nil {
		t.Fatal("ambiguous double target accepted")
	}
}

func TestApplicationLinksDoNotClaimUnsupportedMetricsOrLogContexts(t *testing.T) {
	ref := model.ResourceRef{ClusterID: 1, APIGroup: "apps", Version: "v1", Resource: "deployments", Kind: "Deployment", Namespace: "team", Name: "api", UID: "original"}
	sources := applicationKubernetesLinks(ref)
	if len(sources) != 4 || sources[0].Status != "linked" || sources[0].Link.Query["workloadName"] != "api" || sources[1].Source != "kubernetes.resource-details" || sources[2].Status != "unavailable" || sources[2].Link != nil || sources[3].Source != "kubernetes.tracing" || sources[3].Status != "linked" || sources[3].Link.Query["serviceName"] != "api" {
		t.Fatalf("entry links misrepresented source capability: %+v", sources)
	}
	podRef := model.ResourceRef{ClusterID: 1, APIGroup: "", Version: "v1", Resource: "pods", Kind: "Pod", Namespace: "team", Name: "api-0", UID: "pod-uid"}
	podSources := applicationKubernetesLinks(podRef)
	if len(podSources) != 5 || podSources[4].Source != "kubernetes.diagnosis" || podSources[4].Status != "linked" {
		t.Fatalf("pod diagnosis link missing: %+v", podSources)
	}
	ref.APIGroup = "private.test"
	sources = applicationKubernetesLinks(ref)
	if sources[0].Status != "unavailable" || sources[1].Status != "unavailable" || sources[3].Status != "unavailable" {
		t.Fatal("custom kind name mistaken for builtin log/resource/tracing target")
	}
	window := model.EvidenceWindow{From: time.Now().UTC().Add(-time.Hour), To: time.Now().UTC()}
	traceLink := applicationEvidenceLink(podSources[3].Link, "app", "ctx", window)
	if traceLink == nil || traceLink.Query["start"] != window.From.Format(time.RFC3339Nano) || traceLink.Query["serviceName"] != "api-0" {
		t.Fatalf("tracing deep link lost window context: %+v", traceLink)
	}
	if _, err := normalizeApplicationVisibility("shared"); err != nil {
		t.Fatal("shared visibility rejected", err)
	}
	if v, err := normalizeApplicationVisibility(""); err != nil || v != "private" {
		t.Fatal("default API visibility should preserve private compatibility", v, err)
	}
	if _, err := normalizeApplicationVisibility("world"); err == nil {
		t.Fatal("unknown visibility accepted")
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	calls := 0
	applicationParallel(ctx, 20, func(int) { calls++ })
	if calls != 0 {
		t.Fatal("canceled collection dispatched new sources")
	}
}

func TestApplicationMySQLPrivateCRUDIdentityAndTimelineRevocation(t *testing.T) {
	db := resourceOperationMySQLDB(t)
	if err := MigrateApplications(db); err != nil {
		t.Fatal(err)
	}
	if err := MigrateCustomResourceAudit(db); err != nil {
		t.Fatal(err)
	}
	const actor uint = 987654370
	const other uint = 987654371
	if err := db.Exec("INSERT INTO sys_user(id,status) VALUES (?,1),(?,1) ON DUPLICATE KEY UPDATE status=1,deleted_at=NULL", actor, other).Error; err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = db.Exec("DELETE FROM sys_user WHERE id IN (?,?)", actor, other).Error })
	var mode atomic.Int32
	identity := "creation-1"
	resolver := applicationExternalStub{resolve: func(ref model.ExternalAssetRef) model.ExternalAssetResolution {
		ref.Identity = identity
		status := "ready"
		if mode.Load() == 1 {
			status = "forbidden"
		}
		return model.ExternalAssetResolution{Status: status, Ref: ref, DisplayName: "private-db", VerifiedAt: time.Now().UTC()}
	}, evidence: func(model.ExternalAssetRef, model.EvidenceWindow) []model.EvidenceSourceResult {
		if mode.Load() == 2 {
			mode.Store(1)
		}
		return []model.EvidenceSourceResult{{Source: "database.audit", Status: "available", Items: []model.EvidenceItem{{ID: "audit-1", Title: "数据库操作记录"}}}}
	}}
	s := NewApplicationService(db, nil, nil, resolver)
	ctx := context.Background()
	app, err := s.Create(ctx, actor, ApplicationRequest{Name: "payments", Owner: "team-a", Environment: "test", BusinessSystem: "billing"})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		db.Where("application_id = ?", app.ID).Delete(&model.ApplicationBinding{})
		db.Where("application_id = ?", app.ID).Delete(&model.ApplicationNote{})
		db.Where("id = ?", app.ID).Delete(&model.Application{})
	})
	if _, err := s.Get(ctx, other, app.ID); !errors.Is(err, ErrApplicationNotFound) {
		t.Fatal("other actor read private app", err)
	}
	if _, err := s.Update(ctx, other, app.ID, ApplicationRequest{Name: "stolen"}); !errors.Is(err, ErrApplicationNotFound) {
		t.Fatal("other actor updated private app")
	}
	preview, err := s.PreviewBinding(ctx, actor, app.ID, ApplicationBindingRequest{Kind: "external", ExternalRef: &model.ExternalAssetRef{Kind: "database", ID: 42}})
	if err != nil || preview.ExternalRef.Identity != identity {
		t.Fatal("preview did not return stable identity", err)
	}
	request := ApplicationBindingRequest{Kind: "external", ExternalRef: preview.ExternalRef}
	identity = "creation-2"
	if _, err := s.Bind(ctx, actor, app.ID, request); err == nil {
		t.Fatal("recreation between preview and bind accepted")
	}
	identity = "creation-1"
	binding, err := s.Bind(ctx, actor, app.ID, request)
	if err != nil {
		t.Fatal(err)
	}
	duplicate, err := s.Bind(ctx, actor, app.ID, request)
	if err != nil || duplicate.BindingID != binding.BindingID {
		t.Fatal("duplicate binding created")
	}
	if _, err := s.AddNote(ctx, other, app.ID, ApplicationNoteRequest{Category: "fact", Text: "stolen"}); !errors.Is(err, ErrApplicationNotFound) {
		t.Fatal("foreign note accepted")
	}
	note, err := s.AddNote(ctx, actor, app.ID, ApplicationNoteRequest{Category: "assessment", Text: "用户判断：仍需验证"})
	if err != nil {
		t.Fatal(err)
	}
	window := model.EvidenceWindow{From: time.Now().Add(-time.Hour), To: time.Now().Add(time.Minute)}
	timeline, err := s.Timeline(ctx, actor, app.ID, window)
	if err != nil {
		t.Fatal(err)
	}
	if !timeline.NotesAreUserStatements || len(timeline.Notes) != 1 || len(timeline.Items) != 1 || timeline.Items[0].Title == note.Text {
		t.Fatal("user note mixed with automatic evidence")
	}
	mode.Store(2)
	timeline, err = s.Timeline(ctx, actor, app.ID, window)
	if err != nil {
		t.Fatal(err)
	}
	encoded, _ := json.Marshal(timeline)
	if len(timeline.Items) != 0 || timeline.Bindings[0].Status != "forbidden" || strings.Contains(string(encoded), "private-db") || strings.Contains(string(encoded), "creation-1") {
		t.Fatalf("mid-collection revoke leaked evidence: %s", encoded)
	}
	if err := s.Unbind(ctx, actor, app.ID, binding.BindingID); err != nil {
		t.Fatal("revoked target cannot be unbound locally", err)
	}
	if err := s.DeleteNote(ctx, actor, app.ID, note.ID); err != nil {
		t.Fatal(err)
	}
	if err := db.Exec("UPDATE sys_user SET status=0 WHERE id=?", actor).Error; err != nil {
		t.Fatal(err)
	}
	if _, _, err := s.List(ctx, actor); !errors.Is(err, ErrApplicationForbidden) {
		t.Fatal("disabled actor still allowed")
	}
	_ = db.Exec("UPDATE sys_user SET status=1 WHERE id=?", actor).Error
	if err := s.Delete(ctx, actor, app.ID); err != nil {
		t.Fatal(err)
	}
}

func TestApplicationMySQLEvidenceDoesNotJoinByNameOrOtherActor(t *testing.T) {
	db := resourceOperationMySQLDB(t)
	if err := MigrateCustomResourceAudit(db); err != nil {
		t.Fatal(err)
	}
	const actor uint = 987654372
	const cluster uint = 987654372
	for _, query := range []string{"INSERT INTO sys_user(id,status) VALUES (987654372,1) ON DUPLICATE KEY UPDATE status=1,deleted_at=NULL", "INSERT INTO sys_role(id,code,status) VALUES (987654372,'admin',1) ON DUPLICATE KEY UPDATE status=1,code='admin',deleted_at=NULL", "INSERT IGNORE INTO sys_user_role(user_id,role_id) VALUES(987654372,987654372)", "INSERT INTO k8s_clusters(id,is_deleted) VALUES(987654372,0) ON DUPLICATE KEY UPDATE is_deleted=0"} {
		if err := db.Exec(query).Error; err != nil {
			t.Fatal(err)
		}
	}
	t.Cleanup(func() {
		db.Exec("DELETE FROM sys_user_role WHERE user_id=?", actor)
		db.Exec("DELETE FROM sys_user WHERE id=?", actor)
		db.Exec("DELETE FROM sys_role WHERE id=?", actor)
		db.Exec("DELETE FROM k8s_clusters WHERE id=?", cluster)
	})
	ref := model.ResourceRef{ClusterID: cluster, APIGroup: "apps", Version: "v1", Resource: "deployments", Kind: "Deployment", Namespace: "demo", Name: "app", UID: uuid.NewString()}
	ops := NewResourceOperationService(db, nil)
	if err := ops.Register("application-test", ClusterGovernanceRead, operationTestExecutor{}); err != nil {
		t.Fatal(err)
	}
	s := NewApplicationService(db, nil, ops, nil)
	s.kubernetes = applicationKubernetesStub{resolve: func(r model.ResourceRef) model.ApplicationResourceResolution {
		return model.ApplicationResourceResolution{Status: "ready", Ref: r}
	}}
	var ids []string
	t.Cleanup(func() {
		db.Where("operation_id IN ?", ids).Delete(&model.ResourceOperationEvent{})
		db.Where("id IN ?", ids).Delete(&model.ResourceOperation{})
		db.Where("id IN ?", ids).Delete(&model.CustomResourceAudit{})
	})
	for i := 0; i < 3; i++ {
		target := ref
		who := actor
		if i == 1 {
			target.UID = "old-incarnation"
		}
		if i == 2 {
			who++
		}
		id := uuid.NewString()
		ids = append(ids, id)
		op := model.ResourceOperation{ID: id, ActorID: who, IdempotencyKey: id, RequestHash: id, Kind: "application-test", Target: target, TargetKey: operationTargetKey(target), Payload: json.RawMessage(`{"secret":"payload-canary"}`), Status: "Succeeded", Result: json.RawMessage(`{"secret":"result-canary"}`)}
		if err := db.Create(&op).Error; err != nil {
			t.Fatal(err)
		}
		if err := db.Create(&model.ResourceOperationEvent{OperationID: id, Sequence: 1, Type: "started", Message: "event-secret-canary"}).Error; err != nil {
			t.Fatal(err)
		}
		if err := db.Create(&model.CustomResourceAudit{ID: id, ActorID: who, TargetHash: operationDigest(target.Key()), Target: target, BeforeHash: "before", DesiredHash: "after", RequestDigest: "request", Status: "Submitted"}).Error; err != nil {
			t.Fatal(err)
		}
	}
	window := model.EvidenceWindow{From: time.Now().Add(-time.Hour), To: time.Now().Add(time.Minute)}
	operationSource := s.operationEvidence(context.Background(), actor, ref, window)
	auditSource := s.customResourceEvidence(context.Background(), actor, ref, window)
	if len(operationSource.Items) != 1 || len(auditSource.Items) != 1 {
		t.Fatalf("wrong identity correlation: ops=%+v cr=%+v", operationSource, auditSource)
	}
	if auditSource.Items[0].EventTime != nil || auditSource.Items[0].ReceivedAt == nil || auditSource.WarningCode != "current_status_of_records_created_in_window" {
		t.Fatal("current audit status represented as historical event result")
	}
	encoded, _ := json.Marshal([]model.EvidenceSourceResult{operationSource, auditSource})
	if strings.Contains(string(encoded), "canary") {
		t.Fatal("sensitive payload or raw event message included")
	}
}

func TestApplicationMySQLSharedCollaborationAndPerViewerRedaction(t *testing.T) {
	db := resourceOperationMySQLDB(t)
	if err := MigrateApplications(db); err != nil {
		t.Fatal(err)
	}
	const owner uint = 987654380
	const peer uint = 987654381
	if err := db.Exec("INSERT INTO sys_user(id,status) VALUES (?,1),(?,1) ON DUPLICATE KEY UPDATE status=1,deleted_at=NULL", owner, peer).Error; err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = db.Exec("DELETE FROM sys_user WHERE id IN (?,?)", owner, peer).Error })

	resolver := applicationExternalStub{resolve: func(ref model.ExternalAssetRef) model.ExternalAssetResolution {
		ref.Identity = "db-identity-shared"
		return model.ExternalAssetResolution{Status: "ready", Ref: ref, DisplayName: "shared-orders-db", VerifiedAt: time.Now().UTC()}
	}}
	// Per-actor resolver wrapper: owner is authorized on asset 99, peer is forbidden.
	perActor := perActorExternalStub{allowActor: owner, inner: resolver}
	s := NewApplicationService(db, nil, nil, perActor)
	ctx := context.Background()

	app, err := s.Create(ctx, owner, ApplicationRequest{Name: "order-center", Owner: "sre", Environment: "prod", BusinessSystem: "commerce", Visibility: "shared"})
	if err != nil || app.Visibility != "shared" || !app.CanManage {
		t.Fatalf("create shared app failed: app=%+v err=%v", app, err)
	}
	t.Cleanup(func() {
		db.Where("application_id = ?", app.ID).Delete(&model.ApplicationBinding{})
		db.Where("application_id = ?", app.ID).Delete(&model.ApplicationNote{})
		db.Where("id = ?", app.ID).Delete(&model.Application{})
	})

	if _, err := s.Bind(ctx, owner, app.ID, ApplicationBindingRequest{Kind: "external", ExternalRef: &model.ExternalAssetRef{Kind: "database", ID: 99, Identity: "db-identity-shared"}}); err != nil {
		t.Fatal(err)
	}

	peerView, err := s.Get(ctx, peer, app.ID)
	if err != nil || peerView.CanManage || peerView.CreatedByMe || peerView.BindingCount != 1 {
		t.Fatalf("peer view unexpected: %+v err=%v", peerView, err)
	}
	if _, err := s.Update(ctx, peer, app.ID, ApplicationRequest{Name: "hijack", Visibility: "shared"}); !errors.Is(err, ErrApplicationForbidden) {
		t.Fatalf("non-owner non-admin updated shared app: %v", err)
	}

	ownerNote, err := s.AddNote(ctx, owner, app.ID, ApplicationNoteRequest{Category: "fact", Text: "告警触发"})
	if err != nil {
		t.Fatal(err)
	}
	peerNote, err := s.AddNote(ctx, peer, app.ID, ApplicationNoteRequest{Category: "action", Text: "值班介入排查"})
	if err != nil {
		t.Fatal(err)
	}
	if err := s.DeleteNote(ctx, peer, app.ID, ownerNote.ID); !errors.Is(err, ErrApplicationForbidden) {
		t.Fatalf("peer deleted owner note: %v", err)
	}
	if err := s.DeleteNote(ctx, peer, app.ID, peerNote.ID); err != nil {
		t.Fatalf("peer could not delete own note: %v", err)
	}

	window := model.EvidenceWindow{From: time.Now().Add(-time.Hour), To: time.Now().Add(time.Minute)}
	peerTimeline, err := s.Timeline(ctx, peer, app.ID, window)
	if err != nil {
		t.Fatal(err)
	}
	raw, _ := json.Marshal(peerTimeline)
	if len(peerTimeline.Bindings) != 1 || peerTimeline.Bindings[0].Status != "forbidden" || strings.Contains(string(raw), "shared-orders-db") || strings.Contains(string(raw), "db-identity-shared") {
		t.Fatalf("shared app leaked owner-only asset identity to peer: %s", raw)
	}
}

type perActorExternalStub struct {
	allowActor uint
	inner      applicationExternalStub
}

func (p perActorExternalStub) Resolve(ctx context.Context, actor uint, r model.ExternalAssetRef) (model.ExternalAssetResolution, error) {
	if actor != p.allowActor {
		return model.ExternalAssetResolution{Status: "forbidden", VerifiedAt: time.Now().UTC()}, nil
	}
	return p.inner.Resolve(ctx, actor, r)
}

func (p perActorExternalStub) Evidence(ctx context.Context, actor uint, r model.ExternalAssetRef, w model.EvidenceWindow) ([]model.EvidenceSourceResult, error) {
	if actor != p.allowActor {
		return []model.EvidenceSourceResult{{Source: "database", Status: "forbidden"}}, nil
	}
	return p.inner.Evidence(ctx, actor, r, w)
}
