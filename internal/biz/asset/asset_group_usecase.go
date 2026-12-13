// Copyright (c) 2026 DYCloud J.
//
// Permission is hereby granted, free of charge, to any person obtaining a copy of
// this software and associated documentation files (the "Software"), to deal in
// the Software without restriction, including without limitation the rights to
// use, copy, modify, merge, publish, distribute, sublicense, and/or sell copies of
// the Software, and to permit persons to whom the Software is furnished to do so,
// subject to the following conditions:
//
// The above copyright notice and this permission notice shall be included in all
// copies or substantial portions of the Software.
//
// THE SOFTWARE IS PROVIDED "AS IS", WITHOUT WARRANTY OF ANY KIND, EXPRESS OR
// IMPLIED, INCLUDING BUT NOT LIMITED TO THE WARRANTIES OF MERCHANTABILITY, FITNESS
// FOR A PARTICULAR PURPOSE AND NONINFRINGEMENT. IN NO EVENT SHALL THE AUTHORS OR
// COPYRIGHT HOLDERS BE LIABLE FOR ANY CLAIM, DAMAGES OR OTHER LIABILITY, WHETHER
// IN AN ACTION OF CONTRACT, TORT OR OTHERWISE, ARISING FROM, OUT OF OR IN
// CONNECTION WITH THE SOFTWARE OR THE USE OR OTHER DEALINGS IN THE SOFTWARE.

package asset

import (
	"context"
	"crypto/sha1"
	"encoding/hex"
	"errors"
	"fmt"
	"strings"
)

var (
	ErrInvalidAssetGroupParent = errors.New("上级分组不存在")
	ErrAssetGroupCycle         = errors.New("上级分组不能为自身或子分组")
	ErrAssetGroupNameEmpty     = errors.New("分组名称不能为空")
	ErrAssetGroupDuplicateName = errors.New("同一上级下已存在同名分组")
	ErrAssetGroupDuplicateCode = errors.New("分组编码已被使用")
	ErrAssetGroupHasChildren   = errors.New("该分组下包含子分组，请先移动或删除子分组")
	ErrAssetGroupHasHosts      = errors.New("该分组下仍有关联主机，请选择主机迁移方式后再删除")
	ErrInvalidTargetAssetGroup = errors.New("主机迁移目标分组不存在或无效")
)

type assetGroupAdvancedRepo interface {
	DeleteWithOptions(ctx context.Context, id uint, opts AssetGroupDeleteOptions) error
	ReorderSiblings(ctx context.Context, movedID, newParentID uint, orderedSiblingIDs []uint) error
}

type AssetGroupUseCase struct {
	groupRepo AssetGroupRepo
}

func NewAssetGroupUseCase(groupRepo AssetGroupRepo) *AssetGroupUseCase {
	return &AssetGroupUseCase{
		groupRepo: groupRepo,
	}
}

func (uc *AssetGroupUseCase) Create(ctx context.Context, group *AssetGroup) error {
	group.Name = strings.TrimSpace(group.Name)
	group.Code = strings.TrimSpace(group.Code)
	group.Category = NormalizeAssetGroupCategory(strings.ToLower(strings.TrimSpace(group.Category)))
	group.Description = strings.TrimSpace(group.Description)
	if group.Name == "" {
		return ErrAssetGroupNameEmpty
	}
	if group.Status == 0 {
		group.Status = 1
	}

	groups, err := uc.groupRepo.GetAll(ctx)
	if err != nil {
		return err
	}
	exists := make(map[uint]bool, len(groups))
	usedCodes := make(map[string]uint, len(groups))
	maxSiblingSort := -10
	for _, item := range groups {
		exists[item.ID] = true
		if code := strings.ToLower(strings.TrimSpace(item.Code)); code != "" {
			usedCodes[code] = item.ID
		}
		if item.ParentID == group.ParentID {
			if strings.EqualFold(strings.TrimSpace(item.Name), group.Name) {
				return ErrAssetGroupDuplicateName
			}
			if item.Sort > maxSiblingSort {
				maxSiblingSort = item.Sort
			}
		}
	}
	if group.ParentID != 0 && !exists[group.ParentID] {
		return ErrInvalidAssetGroupParent
	}
	if group.Code != "" {
		if _, taken := usedCodes[strings.ToLower(group.Code)]; taken {
			return ErrAssetGroupDuplicateCode
		}
	} else {
		group.Code = generateAssetGroupCode(group.Name, group.ParentID, usedCodes)
	}
	if group.Sort == 0 && maxSiblingSort >= 0 {
		group.Sort = maxSiblingSort + 10
	}
	return uc.groupRepo.Create(ctx, group)
}

func (uc *AssetGroupUseCase) Update(ctx context.Context, group *AssetGroup) error {
	if group.ID == 0 || group.ParentID == group.ID {
		return ErrAssetGroupCycle
	}
	group.Name = strings.TrimSpace(group.Name)
	group.Code = strings.TrimSpace(group.Code)
	rawCategory := strings.ToLower(strings.TrimSpace(group.Category))
	group.Description = strings.TrimSpace(group.Description)
	if group.Name == "" {
		return ErrAssetGroupNameEmpty
	}

	groups, err := uc.groupRepo.GetAll(ctx)
	if err != nil {
		return err
	}
	parents := make(map[uint]uint, len(groups))
	byID := make(map[uint]*AssetGroup, len(groups))
	usedCodes := make(map[string]uint, len(groups))
	for _, item := range groups {
		parents[item.ID] = item.ParentID
		byID[item.ID] = item
		if code := strings.ToLower(strings.TrimSpace(item.Code)); code != "" && item.ID != group.ID {
			usedCodes[code] = item.ID
		}
	}
	existing, ok := byID[group.ID]
	if !ok {
		return errors.New("分组不存在")
	}
	if group.ParentID != 0 {
		if _, parentOK := byID[group.ParentID]; !parentOK {
			return ErrInvalidAssetGroupParent
		}
		visited := map[uint]bool{group.ID: true}
		for cur := group.ParentID; cur != 0; cur = parents[cur] {
			if visited[cur] {
				return ErrAssetGroupCycle
			}
			visited[cur] = true
		}
	}
	for _, item := range groups {
		if item.ID != group.ID && item.ParentID == group.ParentID && strings.EqualFold(strings.TrimSpace(item.Name), group.Name) {
			return ErrAssetGroupDuplicateName
		}
	}
	if rawCategory == "" {
		group.Category = NormalizeAssetGroupCategory(strings.ToLower(strings.TrimSpace(existing.Category)))
	} else {
		group.Category = NormalizeAssetGroupCategory(rawCategory)
	}
	if group.Code == "" {
		group.Code = strings.TrimSpace(existing.Code)
		if group.Code == "" {
			group.Code = generateAssetGroupCode(group.Name, group.ParentID, usedCodes)
		}
	}
	if ownerID, taken := usedCodes[strings.ToLower(group.Code)]; taken && ownerID != group.ID {
		return ErrAssetGroupDuplicateCode
	}
	return uc.groupRepo.Update(ctx, group)
}

func (uc *AssetGroupUseCase) Reorder(ctx context.Context, req AssetGroupReorderRequest) error {
	if req.ID == 0 || req.ParentID == req.ID {
		return ErrAssetGroupCycle
	}
	groups, err := uc.groupRepo.GetAll(ctx)
	if err != nil {
		return err
	}
	parents := make(map[uint]uint, len(groups))
	byID := make(map[uint]*AssetGroup, len(groups))
	for _, item := range groups {
		parents[item.ID] = item.ParentID
		byID[item.ID] = item
	}
	moved, ok := byID[req.ID]
	if !ok {
		return errors.New("分组不存在")
	}
	if req.ParentID != 0 {
		if _, parentOK := byID[req.ParentID]; !parentOK {
			return ErrInvalidAssetGroupParent
		}
		visited := map[uint]bool{req.ID: true}
		for cur := req.ParentID; cur != 0; cur = parents[cur] {
			if visited[cur] {
				return ErrAssetGroupCycle
			}
			visited[cur] = true
		}
	}
	for _, item := range groups {
		if item.ID != req.ID && item.ParentID == req.ParentID && strings.EqualFold(strings.TrimSpace(item.Name), strings.TrimSpace(moved.Name)) {
			return ErrAssetGroupDuplicateName
		}
	}

	siblingSet := make(map[uint]bool)
	existingSiblings := make([]uint, 0)
	for _, item := range groups {
		if item.ParentID == req.ParentID || item.ID == req.ID {
			siblingSet[item.ID] = true
			if item.ID != req.ID {
				existingSiblings = append(existingSiblings, item.ID)
			}
		}
	}
	ordered := make([]uint, 0, len(siblingSet))
	seen := make(map[uint]bool, len(siblingSet))
	for _, id := range req.OrderedSiblingIDs {
		if siblingSet[id] && !seen[id] {
			ordered = append(ordered, id)
			seen[id] = true
		}
	}
	if !seen[req.ID] {
		ordered = append(ordered, req.ID)
		seen[req.ID] = true
	}
	for _, id := range existingSiblings {
		if !seen[id] {
			ordered = append(ordered, id)
			seen[id] = true
		}
	}

	if adv, ok := uc.groupRepo.(assetGroupAdvancedRepo); ok {
		return adv.ReorderSiblings(ctx, req.ID, req.ParentID, ordered)
	}
	for idx, id := range ordered {
		item := *byID[id]
		if id == req.ID {
			item.ParentID = req.ParentID
		}
		item.Sort = (idx + 1) * 10
		if err := uc.groupRepo.Update(ctx, &item); err != nil {
			return err
		}
	}
	return nil
}

func (uc *AssetGroupUseCase) Delete(ctx context.Context, id uint) error {
	return uc.DeleteWithOptions(ctx, id, AssetGroupDeleteOptions{})
}

func (uc *AssetGroupUseCase) DeleteWithOptions(ctx context.Context, id uint, opts AssetGroupDeleteOptions) error {
	if opts.RelocateHosts && opts.TargetGroupID == id {
		return ErrInvalidTargetAssetGroup
	}
	if adv, ok := uc.groupRepo.(assetGroupAdvancedRepo); ok {
		return adv.DeleteWithOptions(ctx, id, opts)
	}
	return uc.groupRepo.Delete(ctx, id)
}

func (uc *AssetGroupUseCase) GetByID(ctx context.Context, id uint) (*AssetGroup, error) {
	return uc.groupRepo.GetByID(ctx, id)
}

func (uc *AssetGroupUseCase) ExpandSubtreeIDs(ctx context.Context, groupID uint) ([]uint, error) {
	if groupID == 0 {
		return nil, nil
	}
	groups, err := uc.groupRepo.GetAll(ctx)
	if err != nil {
		return nil, err
	}
	node := findAssetGroup(buildAssetGroupTree(groups), groupID)
	if node == nil {
		return []uint{groupID}, nil
	}
	return collectAssetGroupIDs(nil, node), nil
}

func (uc *AssetGroupUseCase) GetNavigation(ctx context.Context, accessibleHostIDs []uint, canManageGroups bool) (*AssetGroupNavigationVO, error) {
	groups, err := uc.groupRepo.GetAll(ctx)
	if err != nil {
		return nil, err
	}
	counts, err := uc.groupRepo.CountHostsByGroup(ctx, accessibleHostIDs)
	if err != nil {
		return nil, err
	}

	navigation := &AssetGroupNavigationVO{
		Groups:          assetGroupNavigationNodes(buildAssetGroupTree(groups), counts, canManageGroups),
		CanManageGroups: canManageGroups,
	}
	for _, count := range counts {
		navigation.HostCount += count
	}
	navigation.UngroupedHostCount = navigation.HostCount
	for _, group := range navigation.Groups {
		navigation.UngroupedHostCount -= group.HostCount
	}
	return navigation, nil
}

// GetParentOptions 获取父级分组选项（用于级联选择器）
func (uc *AssetGroupUseCase) GetParentOptions(ctx context.Context) ([]*AssetGroupParentOptionVO, error) {
	groups, err := uc.groupRepo.GetAll(ctx)
	if err != nil {
		return nil, err
	}
	return buildParentOptions(buildAssetGroupTree(groups)), nil
}

func generateAssetGroupCode(name string, parentID uint, usedCodes map[string]uint) string {
	var slug strings.Builder
	lastDash := false
	for _, r := range strings.ToLower(strings.TrimSpace(name)) {
		switch {
		case (r >= 'a' && r <= 'z') || (r >= '0' && r <= '9'):
			slug.WriteRune(r)
			lastDash = false
		case (r == '-' || r == '_' || r == ' ' || r == '.') && slug.Len() > 0 && !lastDash:
			slug.WriteByte('-')
			lastDash = true
		}
	}
	base := strings.Trim(slug.String(), "-")
	if len(base) < 2 {
		sum := sha1.Sum([]byte(fmt.Sprintf("%d:%s", parentID, name)))
		base = "grp-" + hex.EncodeToString(sum[:4])
	}
	if len(base) > 40 {
		base = strings.Trim(base[:40], "-")
	}
	candidate := base
	for seq := 2; ; seq++ {
		if _, taken := usedCodes[strings.ToLower(candidate)]; !taken {
			return candidate
		}
		candidate = fmt.Sprintf("%s-%d", base, seq)
	}
}

// excelGroupResolver resolves a group cell from Excel by exact code, full slash
// path (e.g. "B机柜/192.168.169.81"), or unambiguous group name.
type excelGroupResolver struct {
	byCode      map[string]uint
	byLowerCode map[string]uint
	byPath      map[string]uint
	byName      map[string][]uint
}

func newExcelGroupResolver(groups []*AssetGroup) *excelGroupResolver {
	r := &excelGroupResolver{
		byCode:      make(map[string]uint, len(groups)),
		byLowerCode: make(map[string]uint, len(groups)),
		byPath:      make(map[string]uint, len(groups)),
		byName:      make(map[string][]uint, len(groups)),
	}
	for _, g := range groups {
		if g == nil {
			continue
		}
		if code := strings.TrimSpace(g.Code); code != "" {
			r.byCode[code] = g.ID
			r.byLowerCode[strings.ToLower(code)] = g.ID
		}
		if name := strings.ToLower(strings.TrimSpace(g.Name)); name != "" {
			r.byName[name] = append(r.byName[name], g.ID)
		}
	}
	var walk func(nodes []*AssetGroup, prefix string)
	walk = func(nodes []*AssetGroup, prefix string) {
		for _, node := range nodes {
			name := strings.TrimSpace(node.Name)
			full := name
			if prefix != "" {
				full = prefix + "/" + name
			}
			r.byPath[strings.ToLower(full)] = node.ID
			walk(node.Children, full)
		}
	}
	walk(buildAssetGroupTree(groups), "")
	return r
}

func (r *excelGroupResolver) Resolve(raw string) (uint, error) {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" {
		return 0, nil
	}
	if id, ok := r.byCode[trimmed]; ok {
		return id, nil
	}
	if id, ok := r.byLowerCode[strings.ToLower(trimmed)]; ok {
		return id, nil
	}
	if strings.Contains(trimmed, "/") {
		parts := strings.Split(trimmed, "/")
		cleaned := make([]string, 0, len(parts))
		for _, p := range parts {
			if s := strings.TrimSpace(p); s != "" {
				cleaned = append(cleaned, s)
			}
		}
		normalizedPath := strings.ToLower(strings.Join(cleaned, "/"))
		if id, ok := r.byPath[normalizedPath]; ok {
			return id, nil
		}
	}
	matches := r.byName[strings.ToLower(trimmed)]
	if len(matches) == 1 {
		return matches[0], nil
	}
	if len(matches) > 1 {
		return 0, fmt.Errorf("分组名称'%s'在多个上级分组下重复，请填写完整路径（如 父分组/%s）", trimmed, trimmed)
	}
	return 0, fmt.Errorf("分组'%s'不存在（可填写分组名称、父分组/子分组路径或分组编码）", trimmed)
}

func buildParentOptions(groups []*AssetGroup) []*AssetGroupParentOptionVO {
	options := make([]*AssetGroupParentOptionVO, 0, len(groups))
	for _, group := range groups {
		options = append(options, &AssetGroupParentOptionVO{
			ID:       group.ID,
			ParentID: group.ParentID,
			Label:    group.Name,
			Children: buildParentOptions(group.Children),
		})
	}
	return options
}

func assetGroupNavigationNodes(groups []*AssetGroup, counts map[uint]int, includeEmpty bool) []*AssetGroupInfoVO {
	nodes := make([]*AssetGroupInfoVO, 0, len(groups))
	for _, group := range groups {
		children := assetGroupNavigationNodes(group.Children, counts, includeEmpty)
		directCount := counts[group.ID]
		count := directCount
		for _, child := range children {
			count += child.HostCount
		}
		if count == 0 && !includeEmpty {
			continue
		}
		nodes = append(nodes, &AssetGroupInfoVO{
			ID:              group.ID,
			ParentID:        group.ParentID,
			Name:            group.Name,
			Code:            group.Code,
			Category:        NormalizeAssetGroupCategory(strings.ToLower(strings.TrimSpace(group.Category))),
			Description:     group.Description,
			Sort:            group.Sort,
			Status:          group.Status,
			HostCount:       count,
			DirectHostCount: directCount,
			CreateTime:      group.CreatedAt.Format("2006-01-02 15:04:05"),
			Children:        children,
		})
	}
	return nodes
}

// buildAssetGroupTree keeps the stored sort order. Disconnected groups remain
// discoverable at the root, and a legacy parent cycle is traversed only once.
func buildAssetGroupTree(groups []*AssetGroup) []*AssetGroup {
	children := make(map[uint][]*AssetGroup, len(groups))
	groupExists := make(map[uint]bool, len(groups))
	for _, group := range groups {
		groupExists[group.ID] = true
	}
	for _, group := range groups {
		parentID := group.ParentID
		if !groupExists[parentID] {
			parentID = 0
		}
		children[parentID] = append(children[parentID], group)
	}

	visited := make(map[uint]bool, len(groups))
	var attach func(group *AssetGroup, parentID uint) *AssetGroup
	attach = func(group *AssetGroup, parentID uint) *AssetGroup {
		visited[group.ID] = true
		node := *group
		node.ParentID = parentID
		node.Children = nil
		for _, child := range children[group.ID] {
			if !visited[child.ID] {
				node.Children = append(node.Children, attach(child, group.ID))
			}
		}
		return &node
	}

	var tree []*AssetGroup
	for _, group := range children[0] {
		tree = append(tree, attach(group, 0))
	}
	for _, group := range groups {
		if !visited[group.ID] {
			tree = append(tree, attach(group, 0))
		}
	}
	return tree
}

func findAssetGroup(groups []*AssetGroup, id uint) *AssetGroup {
	for _, group := range groups {
		if group.ID == id {
			return group
		}
		if child := findAssetGroup(group.Children, id); child != nil {
			return child
		}
	}
	return nil
}

func collectAssetGroupIDs(ids []uint, group *AssetGroup) []uint {
	ids = append(ids, group.ID)
	for _, child := range group.Children {
		ids = collectAssetGroupIDs(ids, child)
	}
	return ids
}
