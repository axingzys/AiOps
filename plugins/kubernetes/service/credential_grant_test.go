package service

import (
	"context"
	"errors"
	"testing"

	"github.com/DATA-DOG/go-sqlmock"
)

func TestSelfIssuedClusterCredentialsRequireApprovedMembership(t *testing.T) {
	for _, count := range []int{0, 1} {
		db, mock := governanceAccessDB(t)
		expectGovernancePrincipal(mock, 17, false)
		mock.ExpectQuery("SELECT count.*FROM .*k8s_clusters.*EXISTS .*k8s_user_role_bindings").
			WithArgs(uint(3), uint(17)).
			WillReturnRows(sqlmock.NewRows([]string{"count"}).AddRow(count))
		err := NewClusterService(db).CanIssueUserKubeConfig(context.Background(), 3, 17)
		if count == 0 && !errors.Is(err, ErrClusterAccessDenied) {
			t.Fatalf("missing member grant should deny issuance, got %v", err)
		}
		if count == 1 && err != nil {
			t.Fatalf("approved first-time member should pass without a credential: %v", err)
		}
	}
}
