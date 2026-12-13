package asset

import (
	"context"
	"testing"

	"gorm.io/gorm"
)

type navigationGroupRepo struct {
	AssetGroupRepo
	groups []*AssetGroup
	counts map[uint]int
}

func (r navigationGroupRepo) GetAll(context.Context) ([]*AssetGroup, error) {
	return r.groups, nil
}

func (r navigationGroupRepo) CountHostsByGroup(context.Context, []uint) (map[uint]int, error) {
	return r.counts, nil
}

func TestAssetGroupNavigationPreservesAncestorsAndCountsOnlyVisibleHosts(t *testing.T) {
	repo := navigationGroupRepo{
		groups: []*AssetGroup{
			{Model: gorm.Model{ID: 1}, Name: "Parent"},
			{Model: gorm.Model{ID: 2}, Name: "Child", ParentID: 1},
			{Model: gorm.Model{ID: 3}, Name: "Other child", ParentID: 1},
			{Model: gorm.Model{ID: 4}, Name: "Empty"},
		},
		counts: map[uint]int{2: 1, 0: 2, 999: 1},
	}
	uc := NewAssetGroupUseCase(repo)

	navigation, err := uc.GetNavigation(context.Background(), []uint{7, 8, 9, 10}, false)
	if err != nil {
		t.Fatal(err)
	}
	if navigation.HostCount != 4 || navigation.UngroupedHostCount != 3 || len(navigation.Groups) != 1 {
		t.Fatalf("navigation = %+v", navigation)
	}
	parent := navigation.Groups[0]
	if parent.ID != 1 || parent.DirectHostCount != 0 || parent.HostCount != 1 || len(parent.Children) != 1 {
		t.Fatalf("parent = %+v", parent)
	}
	child := parent.Children[0]
	if child.ID != 2 || child.DirectHostCount != 1 || child.HostCount != 1 {
		t.Fatalf("child = %+v", child)
	}

	managed, err := uc.GetNavigation(context.Background(), []uint{7, 8, 9, 10}, true)
	if err != nil {
		t.Fatal(err)
	}
	if !managed.CanManageGroups || len(managed.Groups) != 2 || managed.Groups[1].HostCount != 0 {
		t.Fatalf("management navigation = %+v", managed)
	}
}
