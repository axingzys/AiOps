package rbac

import (
	"context"
	"errors"
	"time"
)

// WatchSession runs until the transport closes or its authorization no longer holds.
// The caller checks authorization once before opening the transport.
func WatchSession(ctx context.Context, authorize func(context.Context) error, revoke func()) {
	ticker := time.NewTicker(5 * time.Second)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			check, cancel := context.WithTimeout(ctx, 3*time.Second)
			err := authorize(check)
			cancel()
			if err != nil && ctx.Err() == nil {
				revoke()
				return
			}
		}
	}
}

// CheckHostPermission reuses the same live asset policy as the HTTP route.
func (m *AuthMiddleware) CheckHostPermission(ctx context.Context, userID, hostID, operation uint) (bool, error) {
	if m == nil || m.assetPermissionRepo == nil {
		return false, errors.New("资产权限检查未初始化")
	}
	return m.assetPermissionRepo.CheckHostOperationPermission(ctx, userID, hostID, operation)
}
