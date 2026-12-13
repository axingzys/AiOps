package kubernetes

import (
	"github.com/ydcloud-dy/opshub/plugins/kubernetes/model"
	"gorm.io/gorm"
)

func migrateTerminalSessionTargets(db *gorm.DB) error {
	for _, field := range []string{"TargetType", "NodeName"} {
		if !db.Migrator().HasColumn(&model.TerminalSession{}, field) {
			if err := db.Migrator().AddColumn(&model.TerminalSession{}, field); err != nil {
				return err
			}
		}
	}
	return nil
}
