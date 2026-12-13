package server

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/DATA-DOG/go-sqlmock"
	"github.com/gin-gonic/gin"
	"gorm.io/gorm"
	authv1 "k8s.io/api/authorization/v1"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/client-go/kubernetes/fake"
	k8stesting "k8s.io/client-go/testing"

	k8smodel "github.com/ydcloud-dy/opshub/plugins/kubernetes/model"
	"github.com/ydcloud-dy/opshub/plugins/kubernetes/service"
)

func loggingScopedRequest(method, path, body string, scope *loggingAccessScope) (*gin.Context, *httptest.ResponseRecorder) {
	w := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(w)
	c.Params = gin.Params{{Key: "id", Value: "20"}, {Key: "shareId", Value: "shared-query"}}
	c.Set("user_id", uint(77))
	c.Request = httptest.NewRequest(method, path, strings.NewReader(body))
	c.Request.Header.Set("Content-Type", "application/json")
	if scope != nil {
		c.Request = c.Request.WithContext(context.WithValue(c.Request.Context(), loggingAccessContextKey{}, scope))
	}
	return c, w
}

func TestLoggingScopeRequiresPodAndLogPermissions(t *testing.T) {
	for _, tc := range []struct {
		name        string
		all         bool
		pods, logs  bool
		wantAllowed bool
	}{
		{"namespace logs", false, true, true, true},
		{"pod reader is not log reader", false, true, false, false},
		{"log subresource without resource list", false, false, true, false},
		{"cluster logs", true, true, true, true},
		{"cluster list alone", true, true, false, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			client := fake.NewSimpleClientset()
			client.PrependReactor("create", "selfsubjectaccessreviews", func(action k8stesting.Action) (bool, runtime.Object, error) {
				r := action.(k8stesting.CreateAction).GetObject().(*authv1.SelfSubjectAccessReview)
				a := r.Spec.ResourceAttributes
				if a == nil || a.Group != "" || (a.Namespace != "apps" && a.Namespace != "") {
					t.Fatalf("unexpected authorization request: %#v", a)
				}
				allowed := false
				if a.Resource == "pods" && a.Subresource == "" && a.Verb == "list" {
					allowed = tc.pods
				}
				if a.Resource == "pods" && a.Subresource == "log" && a.Verb == "get" {
					allowed = tc.logs
				}
				return true, &authv1.SelfSubjectAccessReview{Status: authv1.SubjectAccessReviewStatus{Allowed: allowed}}, nil
			})
			snapshot := &service.ResourceAccessSnapshot{AllNamespaces: tc.all, Namespaces: []string{"apps"}}
			scope, err := resolveLoggingScope(context.Background(), snapshot, client)
			if (err == nil) != tc.wantAllowed {
				t.Fatalf("scope %#v, error %v", scope, err)
			}
			if err == nil && (!scope.allows("apps") || scope.allows("payments") != tc.all) {
				t.Fatalf("unexpected scope %#v", scope)
			}
		})
	}
}

func TestLoggingScopeFailsClosedAndDoesNotCacheRevokedRules(t *testing.T) {
	client := fake.NewSimpleClientset()
	allowed := true
	var reviewError error
	client.PrependReactor("create", "selfsubjectaccessreviews", func(action k8stesting.Action) (bool, runtime.Object, error) {
		return true, &authv1.SelfSubjectAccessReview{Status: authv1.SubjectAccessReviewStatus{Allowed: allowed}}, reviewError
	})
	snapshot := &service.ResourceAccessSnapshot{Namespaces: []string{"apps"}}
	if _, err := resolveLoggingScope(context.Background(), snapshot, client); err != nil {
		t.Fatal(err)
	}
	allowed = false
	if _, err := resolveLoggingScope(context.Background(), snapshot, client); err == nil {
		t.Fatal("revoked permission remained effective")
	}
	allowed, reviewError = true, errors.New("authorization API unavailable")
	if _, err := resolveLoggingScope(context.Background(), snapshot, client); err == nil {
		t.Fatal("authorization failure was accepted")
	}
	if _, err := resolveLoggingScope(context.Background(), nil, client); err == nil {
		t.Fatal("missing grant was accepted")
	}
}

func TestLoggingHandlersRejectOtherNamespaceBeforeAccessingLokiOrDatabase(t *testing.T) {
	h := &AddonHandler{}
	handlers := map[string]gin.HandlerFunc{
		"query": h.QueryLoggingContext, "around": h.QueryLoggingContextAround, "histogram": h.QueryLoggingHistogram,
		"export": h.ExportLogging, "timeline": h.QueryLoggingTimeline,
		"tail": h.CreateLoggingTailSession, "grafana": h.GetLoggingGrafanaExploreLink,
	}
	for name, handler := range handlers {
		t.Run(name, func(t *testing.T) {
			for _, scope := range []*loggingAccessScope{nil, {Namespaces: []string{"apps"}}} {
				c, w := loggingScopedRequest("POST", "/", `{"scope":"namespace","namespace":"payments"}`, scope)
				handler(c)
				if w.Code != http.StatusForbidden {
					t.Fatalf("status %d: %s", w.Code, w.Body.String())
				}
			}
		})
	}
}

func TestLoggingNamespaceCandidatesNeverListUnauthorizedNamespaces(t *testing.T) {
	c, w := loggingScopedRequest("GET", "/?resource=namespace", "", &loggingAccessScope{Namespaces: []string{"apps", "billing"}})
	(&AddonHandler{}).GetLoggingResources(c)
	if w.Code != 200 || !strings.Contains(w.Body.String(), `"items":["apps","billing"]`) {
		t.Fatalf("candidates: %d %s", w.Code, w.Body.String())
	}
	for _, resource := range []string{"pod", "workload", "container"} {
		c, w = loggingScopedRequest("GET", "/?resource="+resource+"&namespace=payments&kind=Deployment&pod=api", "", &loggingAccessScope{Namespaces: []string{"apps"}})
		(&AddonHandler{}).GetLoggingResources(c)
		if w.Code != 403 {
			t.Fatalf("cross-namespace %s: %d", resource, w.Code)
		}
	}
}

func TestLoggingPlanRejectsMissingScopeAndRevokedNamespaceBeforeResourceLookup(t *testing.T) {
	for _, ctx := range []context.Context{
		context.Background(),
		context.WithValue(context.Background(), loggingAccessContextKey{}, &loggingAccessScope{Namespaces: []string{"apps"}}),
	} {
		_, err := (&AddonHandler{}).buildLoggingContextQuery(ctx, nil, defaultLoggingConfig(), loggingContextQueryRequest{Scope: "pod", Namespace: "payments", Pod: "deleted-pod"})
		if err == nil {
			t.Fatal("unauthorized historical resource accepted")
		}
	}
}

func TestLoggingRecordQueriesRestrictNamespaceBeforePagination(t *testing.T) {
	db, _, closeDB := newLoggingHistoryMockDatabase(t)
	defer closeDB()
	for _, tc := range []struct {
		name     string
		scope    *loggingAccessScope
		contains []string
	}{
		{"no context", nil, []string{"1 = 0"}},
		{"namespace", &loggingAccessScope{Namespaces: []string{"apps"}}, []string{"raw_log_ql", "namespace IN"}},
		{"cluster non-admin", &loggingAccessScope{AllNamespaces: true}, []string{"raw_log_ql"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			ctx := context.Background()
			if tc.scope != nil {
				ctx = context.WithValue(ctx, loggingAccessContextKey{}, tc.scope)
			}
			var records []k8smodel.LoggingQueryRecord
			query := db.Session(&gorm.Session{DryRun: true}).Scopes(loggingRecordScope(ctx)).Limit(20).Find(&records)
			for _, expected := range tc.contains {
				if !strings.Contains(query.Statement.SQL.String(), expected) {
					t.Fatalf("missing %s in %s", expected, query.Statement.SQL.String())
				}
			}
		})
	}
}

func TestLoggingHistoryAndSavedHandlersApplyCurrentNamespaceScope(t *testing.T) {
	for _, kind := range []string{"history", "saved", "share", "create-share", "save-existing"} {
		t.Run(kind, func(t *testing.T) {
			db, mock, closeDB := newLoggingHistoryMockDatabase(t)
			defer closeDB()
			mock.ExpectQuery("(?s)SELECT .*k8s_logging_query_records.*raw_log_ql.*namespace IN.*").WillReturnRows(sqlmock.NewRows([]string{"query_id"}))
			h := &AddonHandler{db: db}
			c, w := loggingScopedRequest("POST", "/", `{"queryId":"old-query","name":"stored"}`, &loggingAccessScope{Namespaces: []string{"apps"}})
			want := http.StatusOK
			switch kind {
			case "history":
				h.ListLoggingHistory(c)
			case "saved":
				h.ListLoggingSavedQueries(c)
			case "share":
				h.GetLoggingShare(c)
				want = http.StatusNotFound
			case "create-share":
				h.ShareLoggingQuery(c)
				want = http.StatusNotFound
			case "save-existing":
				h.SaveLoggingQuery(c)
				want = http.StatusNotFound
			}
			if w.Code != want {
				t.Fatalf("status %d: %s", w.Code, w.Body.String())
			}
			if err := mock.ExpectationsWereMet(); err != nil {
				t.Fatal(err)
			}
		})
	}
}

func TestNamespaceLoggingCannotOpenGrafanaExplore(t *testing.T) {
	c, w := loggingScopedRequest("POST", "/", `{"scope":"namespace","namespace":"apps"}`, &loggingAccessScope{Namespaces: []string{"apps"}})
	(&AddonHandler{}).GetLoggingGrafanaExploreLink(c)
	if w.Code != 200 || !strings.Contains(w.Body.String(), `"supported":false`) {
		t.Fatalf("namespace scope obtained external access: %d %s", w.Code, w.Body.String())
	}
}
