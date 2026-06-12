package repo

import (
	"strings"
	"testing"

	"gorm.io/driver/mysql"
	"gorm.io/gorm"
)

func TestSetPluginChangedQuotesMySQLReservedKeyColumn(t *testing.T) {
	database, err := gorm.Open(mysql.New(mysql.Config{
		DSN:                       "gorm:gorm@tcp(127.0.0.1:9910)/gorm?charset=utf8&parseTime=True&loc=Local",
		SkipInitializeWithVersion: true,
	}), &gorm.Config{
		DisableAutomaticPing: true,
		DryRun:               true,
	})
	if err != nil {
		t.Fatalf("open dry-run mysql gorm: %v", err)
	}

	sql := database.ToSQL(func(tx *gorm.DB) *gorm.DB {
		return setPluginChangedQuery(tx, true)
	})
	if !strings.Contains(sql, "sys_plugin_state") {
		t.Fatalf("captured SQL = %q, want plugin state query", sql)
	}
	if strings.Contains(sql, "WHERE key =") {
		t.Fatalf("plugin state SQL uses unquoted reserved column: %s", sql)
	}
}
