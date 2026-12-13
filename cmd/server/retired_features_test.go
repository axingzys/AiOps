package server

import (
	"reflect"
	"testing"

	"github.com/ydcloud-dy/opshub/internal/biz/rbac"
	"gorm.io/gorm"
)

func TestRetiredFeatureMenusPreserveMessageQueueRecordsAndOtherDiagnostics(t *testing.T) {
	menus := []rbac.SysMenu{
		{Model: gorm.Model{ID: 1}, Path: "/kubernetes"},
		{Model: gorm.Model{ID: 2}, ParentID: 1, Path: "/kubernetes/addons"},
		{Model: gorm.Model{ID: 3}, ParentID: 2, Code: "custom-addon-permission"},
		{Model: gorm.Model{ID: 4}, ParentID: 3, Code: "nested-addon-permission"},
		{Model: gorm.Model{ID: 5}, Code: "ai_diagnostics"},
		{Model: gorm.Model{ID: 6}, ParentID: 5, Path: "/ai/analysis-history"},
		{Model: gorm.Model{ID: 7}, Code: "ai:analyze"},
		{Model: gorm.Model{ID: 8}, Path: "/ai/incidents"},
		{Model: gorm.Model{ID: 9}, Path: "/kubernetes/addons/monitoring"},
		{Model: gorm.Model{ID: 10}, ParentID: 1, Path: "/kubernetes/application-diagnosis"},
		{Model: gorm.Model{ID: 11}, ParentID: 1, Path: "/kubernetes/cluster-inspection"},
		{Model: gorm.Model{ID: 12}, ParentID: 1, Path: "/kubernetes/logging"},
		{Model: gorm.Model{ID: 13}, Code: "database:diagnosis"},
		{Model: gorm.Model{ID: 14}, Path: "/airflow"},
		{Model: gorm.Model{ID: 15}, Code: "asset_message_queues", Path: "/asset/message-queues"},
		{Model: gorm.Model{ID: 16}, ParentID: 15, Code: "messagequeue:instance:view"},
		{Model: gorm.Model{ID: 17}, ParentID: 16, Code: "custom-mq-child"},
		{Model: gorm.Model{ID: 18}, Code: "messagequeue:audit:view"},
		{Model: gorm.Model{ID: 19}, Path: "/asset/message-queues/instances"},
	}
	want := []uint{2, 3, 4, 5, 6, 7, 8, 9}
	if got := retiredFeatureMenuIDs(menus); !reflect.DeepEqual(got, want) {
		t.Fatalf("retired menus = %v, want %v", got, want)
	}
	var remaining []rbac.SysMenu
	for _, menu := range menus {
		if menu.ID == 1 || menu.ID >= 10 {
			remaining = append(remaining, menu)
		}
	}
	if got := retiredFeatureMenuIDs(remaining); len(got) != 0 {
		t.Fatalf("repeated cleanup selected remaining menus: %v", got)
	}
}
