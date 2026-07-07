package migration_test

import (
	"context"
	"testing"

	"github.com/glebarez/sqlite"
	configmigration "github.com/yuWorm/fba-go-template/admin/internal/app/config/migration"
	"github.com/yuWorm/fba-go-template/admin/internal/app/config/model"
	"github.com/yuWorm/fba-go/core/db"
	"gorm.io/gorm"
)

func TestFixDeletedDefaultsBackfillsNullDeletedRows(t *testing.T) {
	provider := newSQLiteProvider(t)
	// 0003 exists for databases created by the old 0002 SQL, where sys_config
	// rows were inserted without deleted=0. Keep the fixture schema nullable so
	// the test exercises that upgrade path instead of the new model default.
	if err := provider.Write().Exec(`
		create table sys_config (
			id integer primary key,
			name text,
			type text,
			"key" text,
			value text,
			is_frontend boolean,
			deleted integer,
			created_time datetime
		)
	`).Error; err != nil {
		t.Fatalf("create legacy sys_config error = %v", err)
	}
	if err := provider.Write().Exec(`
		insert into sys_config (id, name, type, "key", value, is_frontend, deleted, created_time)
		values (1, '状态', 'USER_SECURITY', 'USER_SECURITY_CONFIG_STATUS', '1', false, null, '2025-06-26 20:29:06')
	`).Error; err != nil {
		t.Fatalf("insert fixture config error = %v", err)
	}

	if err := configmigration.FixDeletedDefaults(provider).Up(context.Background()); err != nil {
		t.Fatalf("FixDeletedDefaults().Up() error = %v", err)
	}

	var count int64
	if err := provider.Read().
		Model(&model.Config{}).
		Where("deleted = ? AND type = ?", 0, "USER_SECURITY").
		Count(&count).Error; err != nil {
		t.Fatalf("count fixed configs error = %v", err)
	}
	if count != 1 {
		t.Fatalf("fixed config count = %d, want 1", count)
	}
}

func newSQLiteProvider(t *testing.T) db.Provider {
	t.Helper()
	database, err := gorm.Open(sqlite.Open("file:"+t.Name()+"?mode=memory&cache=shared"), &gorm.Config{})
	if err != nil {
		t.Fatalf("gorm.Open() error = %v", err)
	}
	return db.NewGORMProvider(database, nil)
}
