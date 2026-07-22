package migration

import (
	"context"
	_ "embed"

	"github.com/yuWorm/fba-go-admin/internal/app/admin/model"
	"github.com/yuWorm/fba-go-admin/internal/app/admin/repo"
	appmigration "github.com/yuWorm/fba-go-admin/internal/app/migration"
	"github.com/yuWorm/fba-go/core/db"
	coremigration "github.com/yuWorm/fba-go/core/migration"
	"gorm.io/gorm"
)

//go:embed sql/mysql/0003_initial_data.sql
var mysqlInitialDataSQL string

//go:embed sql/postgresql/0003_initial_data.sql
var postgresqlInitialDataSQL string

//go:embed sql/sqlite/0003_initial_data.sql
var sqliteInitialDataSQL string

//go:embed sql/mysql/0004_user_deleted_default.sql
var mysqlUserDeletedDefaultSQL string

//go:embed sql/postgresql/0004_user_deleted_default.sql
var postgresqlUserDeletedDefaultSQL string

//go:embed sql/sqlite/0004_user_deleted_default.sql
var sqliteUserDeletedDefaultSQL string

//go:embed sql/sqlite/0008_menu_parity.sql
var sqliteMenuParitySQL string

func AutoMigrate(provider db.Provider) coremigration.Migration {
	return coremigration.Migration{
		Scope:    "plugin:admin",
		Version:  "0001",
		Name:     "admin core tables",
		Checksum: "go:auto-migrate:admin:0001",
		Up: func(ctx context.Context) error {
			return provider.Write().WithContext(ctx).AutoMigrate(
				&model.User{},
				&model.UserPasswordHistory{},
				&model.Role{},
				&model.Menu{},
				&model.Dept{},
				&model.DataRule{},
				&model.DataScope{},
				&model.Plugin{},
				&model.LoginLog{},
				&model.OperaLog{},
				&model.Session{},
				&repo.UserRole{},
				&repo.RoleMenu{},
				&repo.RoleDataScope{},
				&repo.DataScopeRule{},
				&repo.PluginState{},
			)
		},
	}
}

func InitialData(provider db.Provider) coremigration.Migration {
	return appmigration.SQLMigration(provider, appmigration.SQLMigrationOptions{
		Scope:    "plugin:admin",
		Version:  "0003",
		Name:     "admin initial data",
		Checksum: "sql:init-data:admin:0003",
		Scripts: appmigration.SQLScripts{
			MySQL:      mysqlInitialDataSQL,
			PostgreSQL: postgresqlInitialDataSQL,
			SQLite:     sqliteInitialDataSQL,
		},
	})
}

func UserDeletedDefaultMigration(provider db.Provider) coremigration.Migration {
	return appmigration.SQLMigration(provider, appmigration.SQLMigrationOptions{
		Scope:    "plugin:admin",
		Version:  "0004",
		Name:     "admin user deleted default",
		Checksum: "sql:user-deleted-default:admin:0004",
		Scripts: appmigration.SQLScripts{
			MySQL:      mysqlUserDeletedDefaultSQL,
			PostgreSQL: postgresqlUserDeletedDefaultSQL,
			SQLite:     sqliteUserDeletedDefaultSQL,
		},
	})
}

func PasswordSecurityMigration(provider db.Provider) coremigration.Migration {
	return coremigration.Migration{
		Scope:    "plugin:admin",
		Version:  "0002",
		Name:     "admin password security tables",
		Checksum: "go:auto-migrate:admin:0002-password-security",
		Up: func(ctx context.Context) error {
			return provider.Write().WithContext(ctx).AutoMigrate(
				&model.User{},
				&model.UserPasswordHistory{},
			)
		},
	}
}

// SessionSecurityMigration invalidates legacy bearer/refresh state and disables
// accounts whose passwords match credentials shipped by earlier starters.
// Existing users with independently changed password hashes are left untouched.
func SessionSecurityMigration(provider db.Provider) coremigration.Migration {
	return coremigration.Migration{
		Scope:    "plugin:admin",
		Version:  "0005",
		Name:     "admin session and bootstrap credential security",
		Checksum: "go:admin:0005-session-security",
		Up: func(ctx context.Context) error {
			database := provider.Write().WithContext(ctx)
			if err := database.AutoMigrate(&model.Session{}); err != nil {
				return err
			}
			return database.Transaction(func(tx *gorm.DB) error {
				if err := tx.Where("1 = 1").Delete(&model.Session{}).Error; err != nil {
					return err
				}
				legacyPasswords := []string{
					"",
					"$2b$12$8y2eNucX19VjmZ3tYhBLcOsBwy9w1IjBQE4SSqwMDL5bGQVp2wqS.",
					"$2b$12$BMiXsNQAgTx7aNc7kVgnwedXGyUxPEHRnJMFbiikbqHgVoT3y14Za",
				}
				return tx.Model(&model.User{}).
					Where("password IN ?", legacyPasswords).
					Updates(map[string]any{"password": "!", "status": 0}).Error
			})
		},
	}
}

// ReadPermissionMigration binds management read routes to their page menus for
// existing installations. Roles that already own a page retain read access;
// unrelated authenticated users no longer inherit it.
func ReadPermissionMigration(provider db.Provider) coremigration.Migration {
	return coremigration.Migration{
		Scope:    "plugin:admin",
		Version:  "0006",
		Name:     "admin management read permissions",
		Checksum: "go:admin:0006-read-permissions",
		Up: func(ctx context.Context) error {
			permissions := map[string]string{
				"SysUser":         "sys:user:view",
				"SysRole":         "sys:role:view",
				"SysMenu":         "sys:menu:view",
				"SysDept":         "sys:dept:view",
				"SysDataRule":     "data:rule:view",
				"SysDataScope":    "data:scope:view",
				"LoginLog":        "log:login:view",
				"OperaLog":        "log:opera:view",
				"PluginConfig":    "sys:config:view",
				"PluginDict":      "dict:type:view,dict:data:view",
				"PluginNotice":    "sys:notice:view",
				"SchedulerManage": "sys:task:view",
				"SchedulerRecord": "sys:task:view",
			}
			return provider.Write().WithContext(ctx).Transaction(func(tx *gorm.DB) error {
				for name, permission := range permissions {
					if err := tx.Model(&model.Menu{}).Where("name = ?", name).Update("perms", permission).Error; err != nil {
						return err
					}
				}
				return nil
			})
		},
	}
}

// TwoFactorMigration is deliberately separate from 0001: changing an already
// applied migration would not create the table on existing installations.
func TwoFactorMigration(provider db.Provider) coremigration.Migration {
	return coremigration.Migration{
		Scope:    "plugin:admin",
		Version:  "0007",
		Name:     "admin user TOTP authentication",
		Checksum: "go:admin:0007-user-totp",
		Up: func(ctx context.Context) error {
			return provider.Write().WithContext(ctx).AutoMigrate(&model.UserTwoFactor{})
		},
	}
}

// SQLiteMenuParityMigration restores the Admin-owned menu rows omitted by the
// original SQLite seed. Other dialects already received the complete menu tree.
func SQLiteMenuParityMigration(provider db.Provider) coremigration.Migration {
	return coremigration.Migration{
		Scope:    "plugin:admin",
		Version:  "0008",
		Name:     "admin SQLite menu parity",
		Checksum: "sql:admin:0008-sqlite-menu-parity",
		Up: func(ctx context.Context) error {
			if provider.Write().Dialector.Name() != "sqlite" {
				return nil
			}
			return appmigration.ExecuteSQL(ctx, provider, appmigration.SQLScripts{
				SQLite: sqliteMenuParitySQL,
			})
		},
	}
}
