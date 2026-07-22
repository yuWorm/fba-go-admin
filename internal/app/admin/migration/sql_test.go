package migration_test

import (
	"context"
	"os"
	"strings"
	"testing"

	"github.com/glebarez/sqlite"
	adminmigration "github.com/yuWorm/fba-go-admin/internal/app/admin/migration"
	"github.com/yuWorm/fba-go-admin/internal/app/admin/model"
	"github.com/yuWorm/fba-go-admin/internal/app/admin/repo"
	"github.com/yuWorm/fba-go/core/db"
	"gorm.io/gorm"
)

func TestInitialDataSQLIncludesUserDeletedColumn(t *testing.T) {
	for _, path := range []string{
		"sql/mysql/0003_initial_data.sql",
		"sql/postgresql/0003_initial_data.sql",
	} {
		data, err := os.ReadFile(path)
		if err != nil {
			t.Fatalf("ReadFile(%s) error = %v", path, err)
		}
		sql := strings.ToLower(string(data))
		if !strings.Contains(sql, "insert into sys_user") || !strings.Contains(sql, "deleted, join_time") {
			t.Fatalf("%s sys_user insert does not include deleted before join_time", path)
		}
	}
}

func TestSQLiteMenuParityMigrationBackfillsCoreMenus(t *testing.T) {
	database, err := gorm.Open(sqlite.Open("file:"+t.Name()+"?mode=memory&cache=shared"), &gorm.Config{})
	if err != nil {
		t.Fatalf("gorm.Open() error = %v", err)
	}
	provider := db.NewGORMProvider(database, nil)
	ctx := context.Background()
	for _, step := range []struct {
		name string
		run  func(context.Context) error
	}{
		{name: "auto migrate", run: adminmigration.AutoMigrate(provider).Up},
		{name: "initial data", run: adminmigration.InitialData(provider).Up},
	} {
		if err := step.run(ctx); err != nil {
			t.Fatalf("%s error = %v", step.name, err)
		}
	}

	menus, err := repo.NewGORMRepository(provider).SidebarMenus(ctx)
	if err != nil {
		t.Fatalf("SidebarMenus() before parity migration error = %v", err)
	}
	if hasMenu(menus, "SysDept") {
		t.Fatal("SQLite initial data unexpectedly contains SysDept; reproduction no longer covers the incomplete seed")
	}

	parity := adminmigration.SQLiteMenuParityMigration(provider)
	if err := parity.Up(ctx); err != nil {
		t.Fatalf("SQLiteMenuParityMigration() error = %v", err)
	}
	menus, err = repo.NewGORMRepository(provider).SidebarMenus(ctx)
	if err != nil {
		t.Fatalf("SidebarMenus() after parity migration error = %v", err)
	}
	for _, name := range []string{
		"SysDept",
		"SysRole",
		"SysMenu",
		"SysDataPermission",
		"SysDataScope",
		"SysDataRule",
		"SysPlugin",
		"Log",
		"LoginLog",
		"OperaLog",
		"Monitor",
		"Online",
		"Redis",
		"Server",
		"Project",
		"Document",
		"Github",
		"Apifox",
	} {
		if !hasMenu(menus, name) {
			t.Errorf("SidebarMenus() missing %q after parity migration", name)
		}
	}

	var count int64
	if err := database.Model(&model.Menu{}).Count(&count).Error; err != nil {
		t.Fatalf("count menus error = %v", err)
	}
	if count != 47 {
		t.Fatalf("menu count after parity migration = %d, want 47 Admin-owned rows", count)
	}
	// The task plugin creates scheduler menus on SQLite, so this migration must
	// not preempt its ownership or create duplicate sidebar entries.
	if hasMenu(menus, "Scheduler") {
		t.Fatal("SQLite menu parity migration unexpectedly created task plugin menus")
	}
}

func hasMenu(menus []model.Menu, name string) bool {
	for _, menu := range menus {
		if menu.Name == name {
			return true
		}
	}
	return false
}
