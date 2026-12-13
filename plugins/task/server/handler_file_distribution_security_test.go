package server

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"reflect"
	"strings"
	"testing"

	"github.com/gin-gonic/gin"
	rbacbiz "github.com/ydcloud-dy/opshub/internal/biz/rbac"
	rbacservice "github.com/ydcloud-dy/opshub/internal/service/rbac"
)

type fileDistributionPermissionRepoStub struct {
	rbacbiz.AssetPermissionRepo
	allowed map[uint]bool
	err     error
	calls   []uint
	userIDs []uint
	ops     []uint
}

func (r *fileDistributionPermissionRepoStub) CheckHostOperationPermission(_ context.Context, userID, hostID, operation uint) (bool, error) {
	r.calls = append(r.calls, hostID)
	r.userIDs = append(r.userIDs, userID)
	r.ops = append(r.ops, operation)
	if r.err != nil {
		return false, r.err
	}
	return r.allowed[hostID], nil
}

func newFileDistributionTestContext(userID uint) (*gin.Context, *httptest.ResponseRecorder) {
	recorder := httptest.NewRecorder()
	ctx, _ := gin.CreateTestContext(recorder)
	ctx.Request = httptest.NewRequest(http.MethodPost, "/", nil)
	if userID != 0 {
		ctx.Set(rbacservice.UserIdKey, userID)
	}
	return ctx, recorder
}

func TestAuthorizeFileDistributionHostsChecksEveryHostAndDeduplicates(t *testing.T) {
	gin.SetMode(gin.TestMode)
	repo := &fileDistributionPermissionRepoStub{allowed: map[uint]bool{11: true, 12: true}}
	handler := &Handler{assetPermissionRepo: repo}
	ctx, recorder := newFileDistributionTestContext(7)

	hostIDs, ok := handler.authorizeFileDistributionHosts(ctx, []uint{11, 11, 12})
	if !ok {
		t.Fatalf("authorization unexpectedly failed: status=%d body=%s", recorder.Code, recorder.Body.String())
	}
	if !reflect.DeepEqual(hostIDs, []uint{11, 12}) {
		t.Fatalf("unexpected normalized host IDs: %#v", hostIDs)
	}
	if !reflect.DeepEqual(repo.calls, []uint{11, 12}) {
		t.Fatalf("unexpected permission checks: %#v", repo.calls)
	}
	for index := range repo.calls {
		if repo.userIDs[index] != 7 || repo.ops[index] != rbacbiz.PermissionFile {
			t.Fatalf("unexpected check user=%d operation=%d", repo.userIDs[index], repo.ops[index])
		}
	}
}

func TestAuthorizeFileDistributionHostsRejectsUnauthorizedTarget(t *testing.T) {
	gin.SetMode(gin.TestMode)
	repo := &fileDistributionPermissionRepoStub{allowed: map[uint]bool{11: true, 12: false, 13: true}}
	handler := &Handler{assetPermissionRepo: repo}
	ctx, recorder := newFileDistributionTestContext(7)

	if _, ok := handler.authorizeFileDistributionHosts(ctx, []uint{11, 12, 13}); ok {
		t.Fatal("unauthorized target unexpectedly passed")
	}
	if !strings.Contains(recorder.Body.String(), `"code":403`) {
		t.Fatalf("expected business code 403, got status=%d: %s", recorder.Code, recorder.Body.String())
	}
	if !reflect.DeepEqual(repo.calls, []uint{11, 12}) {
		t.Fatalf("authorization did not fail closed at denied host: %#v", repo.calls)
	}
}

func TestAuthorizeFileDistributionHostsFailsClosed(t *testing.T) {
	gin.SetMode(gin.TestMode)

	missingUserHandler := &Handler{assetPermissionRepo: &fileDistributionPermissionRepoStub{allowed: map[uint]bool{11: true}}}
	ctx, recorder := newFileDistributionTestContext(0)
	if _, ok := missingUserHandler.authorizeFileDistributionHosts(ctx, []uint{11}); ok || !strings.Contains(recorder.Body.String(), `"code":401`) {
		t.Fatalf("missing user did not fail closed: status=%d body=%s", recorder.Code, recorder.Body.String())
	}

	repo := &fileDistributionPermissionRepoStub{err: errors.New("database unavailable")}
	handler := &Handler{assetPermissionRepo: repo}
	ctx, recorder = newFileDistributionTestContext(7)
	if _, ok := handler.authorizeFileDistributionHosts(ctx, []uint{11}); ok || !strings.Contains(recorder.Body.String(), `"code":500`) {
		t.Fatalf("permission backend error did not fail closed: status=%d body=%s", recorder.Code, recorder.Body.String())
	}
}

func TestSanitizeFileDistributionTargetPath(t *testing.T) {
	valid, err := sanitizeFileDistributionTargetPath(" /opt/apps/../releases ")
	if err != nil || valid != "/opt/releases" {
		t.Fatalf("unexpected sanitized target path %q, %v", valid, err)
	}
	for _, value := range []string{"", "tmp/releases", `C:\temp`, "/tmp/\x00bad"} {
		if _, err := sanitizeFileDistributionTargetPath(value); err == nil {
			t.Errorf("expected target path %q to be rejected", value)
		}
	}
}
