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

package plugin

import (
	"fmt"
	"strings"
	"sync"
	"time"

	"github.com/gin-gonic/gin"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

// Plugin 插件接口
// 所有插件必须实现该接口
type Plugin interface {
	// 插件名
	Name() string

	// 插件描述
	Description() string

	// 插件版本
	Version() string

	// 插件作者
	Author() string

	// 启用插件
	// Initialize plugin resources, database tables, etc.
	Enable(db *gorm.DB) error

	// 关闭插件
	// Clean up plugin resources (note: won't delete database tables by default)
	Disable(db *gorm.DB) error

	// 注册插件路由到系统路由
	// Plugin can register its API routes here
	RegisterRoutes(router *gin.RouterGroup, db *gorm.DB)

	// GetMenus Get plugin menu configuration
	// Return menu items to be added to the system
	GetMenus() []MenuConfig
}

// MenuConfig Menu configuration
type MenuConfig struct {
	// Menu name
	Name string `json:"name"`

	// Menu path (frontend route)
	Path string `json:"path"`

	// Icon name
	Icon string `json:"icon"`

	// Sort order (smaller number comes first)
	Sort int `json:"sort"`

	// Hidden or not
	Hidden bool `json:"hidden"`

	// Parent menu path (if this is a submenu)
	ParentPath string `json:"parentPath"`

	// Permission seeds a hidden action when Path is empty and names its stable code.
	Permission string `json:"permission"`
}

// PluginState 插件状态数据模型
type PluginState struct {
	ID        uint      `gorm:"primarykey" json:"id"`
	Name      string    `gorm:"type:varchar(100);uniqueIndex;not null" json:"name"`
	Enabled   bool      `gorm:"default:false;not null" json:"enabled"`
	CreatedAt time.Time `json:"created_at"`
	UpdatedAt time.Time `json:"updated_at"`
}

// TableName 指定表名
func (PluginState) TableName() string {
	return "plugin_states"
}

// Manager Plugin manager
type Manager struct {
	plugins   map[string]Plugin
	db        *gorm.DB
	lifecycle sync.Mutex
	running   sync.Map
}

// NewManager Create plugin manager
func NewManager(db *gorm.DB) *Manager {
	mgr := &Manager{
		plugins: make(map[string]Plugin),
		db:      db,
	}

	// 自动迁移插件状态表
	_ = db.AutoMigrate(&PluginState{})

	return mgr
}

// Register stores the default for new installations and keeps an existing choice.
func (m *Manager) Register(p Plugin) error {
	name := p.Name()
	if _, exists := m.plugins[name]; exists {
		return fmt.Errorf("plugin %s already registered", name)
	}
	state := PluginState{Name: name, Enabled: true}
	if err := m.db.Clauses(clause.OnConflict{DoNothing: true}).Create(&state).Error; err != nil {
		return fmt.Errorf("initialize plugin %s state: %w", name, err)
	}
	m.plugins[name] = p
	return nil
}

// StartConfigured starts the plugin only when its saved state is enabled.
func (m *Manager) StartConfigured(name string) error {
	enabled, err := m.configuredEnabled(name)
	if err != nil {
		return err
	}
	if !enabled {
		p, ok := m.plugins[name]
		if !ok {
			return fmt.Errorf("plugin %s not found", name)
		}
		return m.db.Transaction(func(tx *gorm.DB) error {
			return syncPluginMenus(tx, name, p.GetMenus(), false)
		})
	}
	return m.Enable(name)
}

func (m *Manager) configuredEnabled(name string) (bool, error) {
	var state PluginState
	err := m.db.Where("name = ?", name).First(&state).Error
	return state.Enabled, err
}

// Enable starts the runtime before exposing its routes.
func (m *Manager) Enable(name string) error {
	m.lifecycle.Lock()
	defer m.lifecycle.Unlock()
	p, exists := m.plugins[name]
	if !exists {
		return fmt.Errorf("plugin %s not found", name)
	}
	_, wasRunning := m.running.Load(name)
	if !wasRunning {
		if err := p.Enable(m.db); err != nil {
			return err
		}
	}
	if err := m.db.Transaction(func(tx *gorm.DB) error {
		if err := syncPluginMenus(tx, name, p.GetMenus(), true); err != nil {
			return err
		}
		return tx.Model(&PluginState{}).Where("name = ?", name).Update("enabled", true).Error
	}); err != nil {
		if !wasRunning {
			if stopErr := p.Disable(m.db); stopErr != nil {
				return fmt.Errorf("enable plugin %s: %w (stop failed: %v)", name, err, stopErr)
			}
		}
		return err
	}
	m.running.Store(name, struct{}{})
	return nil
}

// Disable closes the routes before stopping workers and hides the navigation.
func (m *Manager) Disable(name string) error {
	m.lifecycle.Lock()
	defer m.lifecycle.Unlock()
	p, exists := m.plugins[name]
	if !exists {
		return fmt.Errorf("plugin %s not found", name)
	}
	if err := m.db.Transaction(func(tx *gorm.DB) error {
		if err := tx.Model(&PluginState{}).Where("name = ?", name).Update("enabled", false).Error; err != nil {
			return err
		}
		return syncPluginMenus(tx, name, p.GetMenus(), false)
	}); err != nil {
		return err
	}
	if _, running := m.running.Load(name); !running {
		return nil
	}
	if err := p.Disable(m.db); err != nil {
		return err
	}
	m.running.Delete(name)
	return nil
}

// IsEnabled requires a started runtime and a current persisted enable flag.
func (m *Manager) IsEnabled(name string) bool {
	if _, running := m.running.Load(name); !running {
		return false
	}
	enabled, err := m.configuredEnabled(name)
	return err == nil && enabled
}

// GetPlugin Get plugin
func (m *Manager) GetPlugin(name string) (Plugin, bool) {
	plugin, exists := m.plugins[name]
	return plugin, exists
}

// GetAllPlugins Get all plugins
func (m *Manager) GetAllPlugins() []Plugin {
	plugins := make([]Plugin, 0, len(m.plugins))
	for _, plugin := range m.plugins {
		plugins = append(plugins, plugin)
	}
	return plugins
}

// RegisterAllRoutes registers every plugin once, before the HTTP server starts.
func (m *Manager) RegisterAllRoutes(router *gin.RouterGroup) {
	for name, p := range m.plugins {
		group := router.Group("")
		group.Use(func(c *gin.Context) {
			if !m.IsEnabled(name) {
				c.AbortWithStatusJSON(503, gin.H{"code": 503, "message": "插件未启用"})
				return
			}
			c.Next()
		})
		p.RegisterRoutes(group, m.db)
	}
}

// GetAllMenus Get all plugin menu configurations
func (m *Manager) GetAllMenus() []MenuConfig {
	allMenus := make([]MenuConfig, 0)
	for _, plugin := range m.plugins {
		// 只有启用的插件才返回菜单
		if m.IsEnabled(plugin.Name()) {
			menus := plugin.GetMenus()
			allMenus = append(allMenus, menus...)
		}
	}
	return allMenus
}

// pluginSysMenu 插件菜单数据库模型（本地定义，避免循环引用）
type pluginSysMenu struct {
	ID        uint `gorm:"primarykey"`
	CreatedAt time.Time
	UpdatedAt time.Time
	DeletedAt gorm.DeletedAt `gorm:"index"`
	Name      string         `gorm:"type:varchar(50);not null;comment:菜单名称"`
	Code      string         `gorm:"type:varchar(50);uniqueIndex;comment:菜单编码"`
	Type      int            `gorm:"type:tinyint;not null;comment:类型 1:目录 2:菜单 3:按钮"`
	ParentID  uint           `gorm:"default:0;comment:父菜单ID"`
	Path      string         `gorm:"type:varchar(200);comment:路由路径"`
	Component string         `gorm:"type:varchar(200);comment:组件路径"`
	Icon      string         `gorm:"type:varchar(100);comment:图标"`
	Sort      int            `gorm:"type:int;default:0;comment:排序"`
	Visible   int            `gorm:"type:tinyint;default:1;comment:是否显示 1:显示 0:隐藏"`
	Status    int            `gorm:"type:tinyint;default:1;comment:状态 1:启用 0:禁用"`
}

func (pluginSysMenu) TableName() string {
	return "sys_menu"
}

// syncPluginMenus preserves existing row IDs so role grants survive a restart.
func syncPluginMenus(tx *gorm.DB, pluginName string, menus []MenuConfig, enabled bool) error {
	prefix := "_" + strings.ReplaceAll(pluginName, "-", "_")
	legacyPrefix := "_" + pluginName
	idsByPath := make(map[string]uint, len(menus))
	var ids []uint
	var createdMonitorOverviewID uint
	pending := append([]MenuConfig(nil), menus...)
	for len(pending) != 0 {
		var next []MenuConfig
		for _, menu := range pending {
			parentID := idsByPath[menu.ParentPath]
			if menu.ParentPath != "" && parentID == 0 {
				// Resolve external parents in the DB, but wait for parents declared by this plugin.
				declared := false
				for _, candidate := range menus {
					if candidate.Path == menu.ParentPath {
						declared = true
						break
					}
				}
				if declared {
					next = append(next, menu)
					continue
				}
				var parent pluginSysMenu
				if err := tx.Where("path = ?", menu.ParentPath).First(&parent).Error; err != nil {
					return fmt.Errorf("find parent menu %s: %w", menu.ParentPath, err)
				}
				parentID = parent.ID
			}
			menuType := 1
			code := prefix
			legacyCode := legacyPrefix
			switch {
			case menu.Permission != "" && menu.Path == "":
				menuType, code, legacyCode = 3, menu.Permission, ""
			case menu.ParentPath != "":
				menuType = 2
				code += pathToCode(menu.Path)
				legacyCode += pathToCode(menu.Path)
			}
			visible := 0
			if enabled && !menu.Hidden && menuType != 3 {
				visible = 1
			} else if !enabled && pluginName == "monitor" && menuType == 1 && menu.Path == "/monitor" {
				var coreChildren int64
				if err := tx.Table("sys_menu").
					Where("path IN ? AND status = 1 AND visible = 1 AND deleted_at IS NULL", []string{"/monitor/databases", "/monitor/network-devices"}).
					Count(&coreChildren).Error; err == nil && coreChildren > 0 {
					visible = 1
				}
			}
			id, created, err := upsertPluginMenu(tx, code, legacyCode, menu, menuType, visible, parentID)
			if err != nil {
				return fmt.Errorf("sync plugin menu %s: %w", code, err)
			}
			if created && pluginName == "monitor" && code == "_monitor_monitor_overview" {
				createdMonitorOverviewID = id
			}
			if menu.Path != "" {
				idsByPath[menu.Path] = id
			}
			ids = append(ids, id)
		}
		if len(next) == len(pending) {
			return fmt.Errorf("cyclic parent dependencies for plugin %s", pluginName)
		}
		pending = next
	}
	if createdMonitorOverviewID != 0 && idsByPath["/monitor"] != 0 {
		if err := inheritSiblingMonitorMenuGrants(tx, createdMonitorOverviewID, idsByPath["/monitor"]); err != nil {
			return fmt.Errorf("inherit monitor overview menu grants: %w", err)
		}
	}
	if len(ids) == 0 {
		return nil
	}
	var admin struct{ ID uint }
	err := tx.Table("sys_role").Select("id").Where("code = ? AND deleted_at IS NULL", "admin").First(&admin).Error
	if err == gorm.ErrRecordNotFound {
		return nil
	}
	if err != nil {
		return err
	}
	grants := make([]map[string]any, 0, len(ids))
	for _, id := range ids {
		grants = append(grants, map[string]any{"role_id": admin.ID, "menu_id": id})
	}
	roleID := clause.Column{Name: "role_id"}
	return tx.Table("sys_role_menu").Clauses(clause.OnConflict{
		DoUpdates: clause.Set{{Column: roleID, Value: roleID}},
	}).Create(grants).Error
}

func inheritSiblingMonitorMenuGrants(tx *gorm.DB, overviewMenuID, monitorParentID uint) error {
	if overviewMenuID == 0 || monitorParentID == 0 {
		return nil
	}
	var siblingIDs []uint
	if err := tx.Table("sys_menu").
		Where("parent_id = ? AND id <> ? AND deleted_at IS NULL", monitorParentID, overviewMenuID).
		Pluck("id", &siblingIDs).Error; err != nil {
		return err
	}
	if len(siblingIDs) == 0 {
		return nil
	}

	var roleIDs []uint
	if err := tx.Table("sys_role_menu").
		Distinct("role_id").
		Where("menu_id IN ?", siblingIDs).
		Pluck("role_id", &roleIDs).Error; err != nil {
		return err
	}
	if len(roleIDs) > 0 {
		grants := make([]map[string]any, 0, len(roleIDs))
		for _, rid := range roleIDs {
			if rid != 0 {
				grants = append(grants, map[string]any{"role_id": rid, "menu_id": overviewMenuID})
			}
		}
		if len(grants) > 0 {
			roleCol := clause.Column{Name: "role_id"}
			if err := tx.Table("sys_role_menu").Clauses(clause.OnConflict{
				DoUpdates: clause.Set{{Column: roleCol, Value: roleCol}},
			}).Create(grants).Error; err != nil {
				return err
			}
		}
	}

	if tx.Migrator().HasTable("sys_user_menu") {
		now := time.Now()
		type userGrantRow struct {
			UserID    uint
			ExpiresAt *time.Time
		}
		var rows []userGrantRow
		if err := tx.Table("sys_user_menu").
			Select("user_id, expires_at").
			Where("menu_id IN ? AND (expires_at IS NULL OR expires_at > ?)", siblingIDs, now).
			Find(&rows).Error; err != nil {
			return err
		}
		bestByUser := make(map[uint]*time.Time)
		seenUser := make(map[uint]bool)
		for _, r := range rows {
			if r.UserID == 0 {
				continue
			}
			if !seenUser[r.UserID] {
				seenUser[r.UserID] = true
				bestByUser[r.UserID] = r.ExpiresAt
				continue
			}
			cur := bestByUser[r.UserID]
			if cur == nil {
				continue
			}
			if r.ExpiresAt == nil || r.ExpiresAt.After(*cur) {
				bestByUser[r.UserID] = r.ExpiresAt
			}
		}
		for uid, exp := range bestByUser {
			var existing int64
			if err := tx.Table("sys_user_menu").
				Where("user_id = ? AND menu_id = ?", uid, overviewMenuID).
				Count(&existing).Error; err != nil {
				return err
			}
			if existing > 0 {
				continue
			}
			record := map[string]any{
				"user_id":    uid,
				"menu_id":    overviewMenuID,
				"expires_at": exp,
				"created_at": now,
				"updated_at": now,
			}
			if err := tx.Table("sys_user_menu").Create(record).Error; err != nil {
				return err
			}
		}
	}
	return nil
}

func upsertPluginMenu(tx *gorm.DB, code, legacyCode string, menu MenuConfig, menuType, visible int, parentID uint) (uint, bool, error) {
	var current pluginSysMenu
	err := tx.Unscoped().Where("code = ?", code).First(&current).Error
	if err == gorm.ErrRecordNotFound && legacyCode != "" && legacyCode != code {
		err = tx.Unscoped().Where("code = ?", legacyCode).First(&current).Error
	}
	fields := map[string]any{
		"name": menu.Name, "code": code, "type": menuType, "path": menu.Path,
		"icon": menu.Icon, "sort": menu.Sort, "visible": visible, "parent_id": parentID,
	}
	now := time.Now()
	fields["updated_at"] = now
	if err == gorm.ErrRecordNotFound {
		fields["status"] = 1
		fields["created_at"] = now
		update := clause.AssignmentColumns([]string{"name", "type", "path", "icon", "sort", "visible", "parent_id", "updated_at"})
		if err := tx.Table("sys_menu").Clauses(clause.OnConflict{
			Columns: []clause.Column{{Name: "code"}}, DoUpdates: update,
		}).Create(fields).Error; err != nil {
			return 0, false, err
		}
		err = tx.Unscoped().Where("code = ?", code).First(&current).Error
		return current.ID, true, err
	}
	if err != nil {
		return 0, false, err
	}
	if current.DeletedAt.Valid {
		fields["deleted_at"] = nil
	}
	err = tx.Unscoped().Model(&pluginSysMenu{}).Where("id = ?", current.ID).Updates(fields).Error
	return current.ID, false, err
}

// pathToCode 将路径转换为菜单code
// 例如: /task/execute -> _task_execute
func pathToCode(path string) string {
	// 移除开头的斜杠，然后将斜杠替换为下划线
	code := strings.TrimPrefix(path, "/")
	code = strings.ReplaceAll(code, "/", "_")
	code = strings.ReplaceAll(code, "-", "_")
	return "_" + code
}
