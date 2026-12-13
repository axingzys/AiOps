package server

import (
	"reflect"
	"testing"
)

func TestRetiredDatabaseReplicaPermissionsAreDisabled(t *testing.T) {
	const parentID = uint(42)
	wantCodes := map[string]struct{}{
		"database:replica:incident-guide": {},
		"database:replica:pause-apply":    {},
		"database:replica:resume-apply":   {},
	}

	permissions := retiredDatabaseReplicaPermissions(parentID)
	if len(permissions) != len(wantCodes) {
		t.Fatalf("retired permissions count = %d, want %d", len(permissions), len(wantCodes))
	}
	for _, permission := range permissions {
		if _, ok := wantCodes[permission.Code]; !ok {
			t.Errorf("unexpected retired permission %q", permission.Code)
		}
		if permission.ParentID != parentID {
			t.Errorf("permission %q parent ID = %d, want %d", permission.Code, permission.ParentID, parentID)
		}
		if permission.Status != 0 || permission.Visible != 0 {
			t.Errorf("permission %q status/visible = %d/%d, want 0/0", permission.Code, permission.Status, permission.Visible)
		}
	}

	if next := retiredDatabaseReplicaPermissions(parentID); !reflect.DeepEqual(permissions, next) {
		t.Fatal("retired permission definitions are not stable across repeated initialization")
	}
}
