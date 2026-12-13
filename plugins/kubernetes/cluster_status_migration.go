package kubernetes

import "gorm.io/gorm"

// The bootstrap schema can predate cluster soft-deletion and status caching.
func migrateClusterStatusCache(db *gorm.DB) error {
	for _, field := range []string{"IsDeleted", "NodeCount", "PodCount", "StatusSyncedAt"} {
		if !db.Migrator().HasColumn(&Cluster{}, field) {
			if err := db.Migrator().AddColumn(&Cluster{}, field); err != nil {
				return err
			}
		}
	}
	return nil
}
