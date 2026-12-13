package rbac

import (
	"testing"

	"github.com/ydcloud-dy/opshub/internal/biz/rbac"
)

func TestUserMenuHidesRetiredMessageQueueRoutes(t *testing.T) {
	agents := &rbac.SysMenu{Code: "asset-agents", Path: "/asset/agents"}
	database := &rbac.SysMenu{Code: "asset_database", Path: "/asset/databases"}
	asset := &rbac.SysMenu{Code: "asset-management", Children: []*rbac.SysMenu{
		agents,
		{Code: "asset_message_queues", Children: []*rbac.SysMenu{{Code: "custom-mq-child"}}},
		database,
	}}
	menus := []*rbac.SysMenu{
		asset,
		{Code: "messagequeue:instance:view"},
		{Path: "/asset/message-queues/instances"},
	}
	got := withoutRetiredMessageQueueMenus(menus)
	if len(got) != 1 || got[0] != asset {
		t.Fatalf("expected only the asset menu, got %v", got)
	}
	if len(asset.Children) != 2 || asset.Children[0] != agents || asset.Children[1] != database {
		t.Fatalf("expected Agent and database menus in order, got %v", asset.Children)
	}
}
