package server

import (
	"net/http"
	"testing"

	"github.com/DATA-DOG/go-sqlmock"
	"github.com/gin-gonic/gin"
)

func TestClusterCredentialEndpointsRequireCurrentPlatformAdministrator(t *testing.T) {
	for _, endpoint := range []string{"connection-test", "registered-config", "service-account-config", "revoke-any-credential"} {
		for _, principal := range []string{"anonymous", "disabled-account", "ordinary-member", "demoted-admin", "active-admin"} {
			t.Run(endpoint+"/"+principal, func(t *testing.T) {
				db, mock := governanceHandlerDB(t)
				// No cluster service is configured: denied callers must never reach
				// the registered kubeconfig or the administrator connection cache.
				h := &ClusterHandler{db: db}
				c, w := governanceHandlerContext(http.MethodPost, "")
				want := http.StatusForbidden
				if principal == "anonymous" {
					delete(c.Keys, "user_id")
					want = http.StatusUnauthorized
				} else {
					active := 1
					if principal == "disabled-account" {
						active = 0
					}
					mock.ExpectQuery("SELECT count.*FROM `sys_user`.*status = 1 AND deleted_at IS NULL").WithArgs(uint(77)).
						WillReturnRows(sqlmock.NewRows([]string{"count"}).AddRow(active))
					if active == 1 {
						admin := 0
						if principal == "active-admin" {
							admin = 1
							// A valid current admin reaches request validation; no real
							// cluster or credential needs to be touched in the test.
							c.Params = gin.Params{{Key: "id", Value: "invalid"}}
							want = http.StatusBadRequest
						}
						mock.ExpectQuery("SELECT count.*FROM sys_role AS roles.*roles.code = .*roles.status = 1 AND roles.deleted_at IS NULL").WithArgs(uint(77), "admin").
							WillReturnRows(sqlmock.NewRows([]string{"count"}).AddRow(admin))
					}
				}
				switch endpoint {
				case "connection-test":
					h.TestClusterConnection(c)
				case "registered-config":
					h.GetClusterConfig(c)
				case "service-account-config":
					h.GetServiceAccountKubeConfig(c)
				case "revoke-any-credential":
					h.RevokeCredentialFully(c)
				}
				if w.Code != want {
					t.Fatalf("status %d, want %d: %s", w.Code, want, w.Body.String())
				}
			})
		}
	}
}

func TestClusterCredentialSelfServiceUsesExactActiveOwnership(t *testing.T) {
	for _, tc := range []struct {
		name    string
		sa      string
		count   int
		allowed bool
	}{
		{"own active", "opshub-alice", 1, true},
		{"another user with matching prefix", "opshub-alice-admin", 0, false},
		{"revoked credential", "opshub-alice", 0, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			db, mock := governanceHandlerDB(t)
			c, w := governanceHandlerContext(http.MethodDelete, "")
			c.Set("username", "outdated-name")
			mock.ExpectQuery("SELECT username FROM `sys_user`.*status = 1 AND deleted_at IS NULL").WithArgs(uint(77), 1).
				WillReturnRows(sqlmock.NewRows([]string{"username"}).AddRow("alice"))
			mock.ExpectQuery("SELECT count.*FROM `k8s_user_kube_configs`.*cluster_id = .*user_id = .*is_active = 1 AND revoked_at IS NULL AND service_account <> ''.*service_account =").
				WithArgs(uint(20), uint(77), tc.sa).WillReturnRows(sqlmock.NewRows([]string{"count"}).AddRow(tc.count))
			actor, username, ok := (&ClusterHandler{db: db}).requireOwnClusterCredential(c, 20, tc.sa)
			if ok != tc.allowed {
				t.Fatalf("ownership = %v, response = %s", ok, w.Body.String())
			}
			if ok && (actor != 77 || username != "alice") {
				t.Fatal("stale JWT username selected a different identity")
			}
			if !ok && w.Code != http.StatusForbidden {
				t.Fatalf("unowned credential returned %d", w.Code)
			}
		})
	}
}
