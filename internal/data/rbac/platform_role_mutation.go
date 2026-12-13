package rbac

import (
	"context"

	"gorm.io/gorm"
)

// PlatformRoleMutation wraps a change to role membership or account status
// and updates the projected resource grants in the same SQL transaction.
type PlatformRoleMutation func(context.Context, uint, uint, func(*gorm.DB) error) error

func withPlatformRoleMutation(ctx context.Context, db *gorm.DB, sync PlatformRoleMutation, userID, roleID uint, mutate func(*gorm.DB) error) error {
	if sync != nil {
		return sync(ctx, userID, roleID, mutate)
	}
	return db.WithContext(ctx).Transaction(mutate)
}
