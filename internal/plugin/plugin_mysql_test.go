package plugin

import (
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"

	"github.com/gin-gonic/gin"
	driver "github.com/go-sql-driver/mysql"
	"gorm.io/driver/mysql"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"
)

type lifecycleTestPlugin struct {
	starts int
	stops  int
	calls  int
}

func (p *lifecycleTestPlugin) Name() string        { return "lifecycle-test" }
func (p *lifecycleTestPlugin) Description() string { return "test plugin" }
func (p *lifecycleTestPlugin) Version() string     { return "1" }
func (p *lifecycleTestPlugin) Author() string      { return "test" }
func (p *lifecycleTestPlugin) Enable(*gorm.DB) error {
	p.starts++
	return nil
}
func (p *lifecycleTestPlugin) Disable(*gorm.DB) error {
	p.stops++
	return nil
}
func (p *lifecycleTestPlugin) RegisterRoutes(r *gin.RouterGroup, _ *gorm.DB) {
	r.GET("/lifecycle-test", func(c *gin.Context) {
		p.calls++
		c.Status(http.StatusNoContent)
	})
}
func (p *lifecycleTestPlugin) GetMenus() []MenuConfig {
	return []MenuConfig{
		{Name: "Operation", ParentPath: "/lifecycle-test/page", Permission: "lifecycle:run"},
		{Name: "Page", Path: "/lifecycle-test/page", ParentPath: "/lifecycle-test"},
		{Name: "Plugin", Path: "/lifecycle-test"},
	}
}

func TestMySQLPluginKeepsMenuAndGrantOnRestartAndEnableTransition(t *testing.T) {
	dsn := os.Getenv("OPSHUB_PLUGIN_TEST_DSN")
	if dsn == "" {
		t.Skip("OPSHUB_PLUGIN_TEST_DSN is not configured")
	}
	cfg, err := driver.ParseDSN(dsn)
	if err != nil || !strings.HasPrefix(cfg.DBName, "opshub_plugin_test_") {
		t.Fatal("plugin integration tests require a disposable opshub_plugin_test_ database")
	}
	db, err := gorm.Open(mysql.Open(dsn), &gorm.Config{Logger: logger.Default.LogMode(logger.Silent)})
	if err != nil {
		t.Fatal(err)
	}
	connection, err := db.DB()
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = connection.Close() })
	for _, statement := range []string{
		"CREATE TABLE sys_role (id int unsigned PRIMARY KEY, code varchar(50), deleted_at datetime NULL)",
		"CREATE TABLE sys_role_menu (role_id int unsigned NOT NULL, menu_id int unsigned NOT NULL, PRIMARY KEY(role_id,menu_id))",
		"INSERT INTO sys_role (id, code) VALUES (1, 'admin'), (2, 'reader')",
	} {
		if err := db.Exec(statement).Error; err != nil {
			t.Fatal(err)
		}
	}
	if err := db.AutoMigrate(&pluginSysMenu{}); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = db.Migrator().DropTable("sys_role_menu", "sys_role", &pluginSysMenu{}, &PluginState{}) })

	start := func(p *lifecycleTestPlugin) (*Manager, *gin.Engine) {
		t.Helper()
		manager := NewManager(db)
		if err := manager.Register(p); err != nil {
			t.Fatal(err)
		}
		if err := manager.StartConfigured(p.Name()); err != nil {
			t.Fatal(err)
		}
		r := gin.New()
		manager.RegisterAllRoutes(r.Group("/plugins"))
		return manager, r
	}
	p := &lifecycleTestPlugin{}
	m, r := start(p)
	readMenu := func(code string) pluginSysMenu {
		t.Helper()
		var menu pluginSysMenu
		if err := db.Where("code = ?", code).First(&menu).Error; err != nil {
			t.Fatal(err)
		}
		return menu
	}
	page := readMenu("_lifecycle_test_lifecycle_test_page")
	action := readMenu("lifecycle:run")
	if action.ParentID != page.ID || action.Visible != 0 || action.Type != 3 {
		t.Fatalf("invalid hidden action: %+v", action)
	}
	for _, id := range []uint{page.ID, action.ID} {
		if err := db.Exec("INSERT INTO sys_role_menu(role_id,menu_id) VALUES (2,?)", id).Error; err != nil {
			t.Fatal(err)
		}
	}
	call := func(r *gin.Engine, want int) {
		t.Helper()
		response := httptest.NewRecorder()
		r.ServeHTTP(response, httptest.NewRequest(http.MethodGet, "/plugins/lifecycle-test", nil))
		if response.Code != want {
			t.Fatalf("route status %d, want %d", response.Code, want)
		}
	}
	assertGrant := func() {
		t.Helper()
		if readMenu(page.Code).ID != page.ID || readMenu(action.Code).ID != action.ID {
			t.Fatal("plugin synchronization replaced a menu ID")
		}
		var count int64
		if err := db.Table("sys_role_menu").Where("role_id = 2 AND menu_id IN ?", []uint{page.ID, action.ID}).Count(&count).Error; err != nil || count != 2 {
			t.Fatalf("existing role grants=%d, error=%v", count, err)
		}
	}
	call(r, http.StatusNoContent)
	if err := m.Disable(p.Name()); err != nil {
		t.Fatal(err)
	}
	call(r, http.StatusServiceUnavailable)
	if p.calls != 1 || p.stops != 1 || readMenu(page.Code).Visible != 0 {
		t.Fatal("disable must hide navigation and stop routes before reaching the handler")
	}
	assertGrant()

	restarted := &lifecycleTestPlugin{}
	m, r = start(restarted)
	call(r, http.StatusServiceUnavailable)
	if restarted.starts != 0 || restarted.calls != 0 {
		t.Fatal("a persisted disabled plugin started or was reachable after restart")
	}
	if err := m.Enable(restarted.Name()); err != nil {
		t.Fatal(err)
	}
	call(r, http.StatusNoContent)
	if restarted.starts != 1 || restarted.calls != 1 || readMenu(page.Code).Visible != 1 {
		t.Fatal("enable must activate the same pre-registered route and navigation")
	}
	assertGrant()
}
