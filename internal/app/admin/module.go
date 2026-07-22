package admin

import (
	"context"
	"fmt"
	"os"
	"strings"

	adminapi "github.com/yuWorm/fba-go-admin/internal/app/admin/api"
	adminmigration "github.com/yuWorm/fba-go-admin/internal/app/admin/migration"
	"github.com/yuWorm/fba-go-admin/internal/app/admin/repo"
	"github.com/yuWorm/fba-go-admin/internal/app/admin/service"
	coreauth "github.com/yuWorm/fba-go/core/auth"
	"github.com/yuWorm/fba-go/core/config"
	"github.com/yuWorm/fba-go/core/db"
	"github.com/yuWorm/fba-go/core/plugin"
	"github.com/yuWorm/fba-go/core/realtime"
)

func FBAPlugin() plugin.Module {
	return Module{}
}

type Module struct{}

func (Module) Meta() plugin.Meta {
	return plugin.Meta{
		ID:                "admin",
		Name:              "Admin Plugin",
		Version:           "0.1.0",
		AutoInjectDefault: true,
	}
}

func (Module) Register(ctx plugin.Context) error {
	repository := repo.Repository(repo.NewMemoryRepository(repo.SeedData()))
	var injectedRepository repo.Repository
	var provider db.Provider
	if ctx.Container().Resolve(&injectedRepository) && injectedRepository != nil {
		repository = injectedRepository
	} else if ctx.Container().Resolve(&provider) && provider != nil && provider.Write() != nil {
		repository = repo.NewGORMRepository(provider)
		if err := ctx.Migration(adminmigration.AutoMigrate(provider)); err != nil {
			return err
		}
		if err := ctx.Migration(adminmigration.PasswordSecurityMigration(provider)); err != nil {
			return err
		}
		if err := ctx.Migration(adminmigration.InitialData(provider)); err != nil {
			return err
		}
		if err := ctx.Migration(adminmigration.UserDeletedDefaultMigration(provider)); err != nil {
			return err
		}
		if err := ctx.Migration(adminmigration.SessionSecurityMigration(provider)); err != nil {
			return err
		}
		if err := ctx.Migration(adminmigration.ReadPermissionMigration(provider)); err != nil {
			return err
		}
		if err := ctx.Migration(adminmigration.TwoFactorMigration(provider)); err != nil {
			return err
		}
		if err := ctx.Migration(adminmigration.SQLiteMenuParityMigration(provider)); err != nil {
			return err
		}
	}
	var redisClient service.RedisClient
	_ = ctx.Container().Resolve(&redisClient)
	var onlineStore realtime.OnlineStore
	var tokenService coreauth.TokenService
	hasTokenService := ctx.Container().Resolve(&tokenService) && tokenService != nil
	if err := validateAdminAuthOptions(ctx.Config().Auth, !hasTokenService); err != nil {
		return fmt.Errorf("admin authentication configuration: %w", err)
	}
	if !hasTokenService {
		tokenService = coreauth.NewJWTService(ctx.Config().Auth)
		if err := ctx.Provide(func() coreauth.TokenService {
			return tokenService
		}); err != nil {
			return err
		}
	}
	_ = ctx.Container().Resolve(&onlineStore)
	var locationResolver service.IPLocationResolver
	_ = ctx.Container().Resolve(&locationResolver)
	if err := ctx.Provide(func() repo.Repository {
		return repository
	}); err != nil {
		return err
	}
	if err := ctx.Command(bootstrapAdminCommand(repository, ctx.Config().Auth.AdminBootstrapPassword)); err != nil {
		return err
	}
	if err := ctx.Command(setAdminPasswordCommand(
		repository,
		deferredAdminConfigProvider{resolver: ctx.Container()},
		os.Stdin,
	)); err != nil {
		return err
	}

	handler := adminapi.NewHandlerWithAdminOptions(repository, adminapi.HandlerOptions{
		Config:                    ctx.Config(),
		ConfigProvider:            deferredAdminConfigProvider{resolver: ctx.Container()},
		Redis:                     redisClient,
		Online:                    onlineStore,
		IPLocationResolver:        locationResolver,
		FileUploadBackendResolver: ctx.Container(),
		TokenService:              tokenService,
	})
	if err := ctx.Provide(func() plugin.Authenticator {
		return handler
	}); err != nil {
		return err
	}
	if err := ctx.Provide(func() realtime.AccessSessionValidator {
		return handler
	}); err != nil {
		return err
	}

	apiBasePath := ctx.Config().App.APIBasePath
	return plugin.RegisterRoutes(ctx,
		adminapi.WithOperationLogging(handler, apiBasePath, adminapi.AuthRoutes(handler)),
		adminapi.WithOperationLogging(handler, apiBasePath, adminapi.UserRoutes(handler)),
		adminapi.WithOperationLogging(handler, apiBasePath, adminapi.RoleRoutes(handler)),
		adminapi.WithOperationLogging(handler, apiBasePath, adminapi.MenuRoutes(handler)),
		adminapi.WithOperationLogging(handler, apiBasePath, adminapi.DeptRoutes(handler)),
		adminapi.WithOperationLogging(handler, apiBasePath, adminapi.DataRuleRoutes(handler)),
		adminapi.WithOperationLogging(handler, apiBasePath, adminapi.DataScopeRoutes(handler)),
		adminapi.WithOperationLogging(handler, apiBasePath, adminapi.FileRoutes(handler)),
		adminapi.WithOperationLogging(handler, apiBasePath, adminapi.PluginRoutes(handler)),
		adminapi.WithOperationLogging(handler, apiBasePath, adminapi.LogRoutes(handler)),
		adminapi.WithOperationLogging(handler, apiBasePath, adminapi.MonitorRoutes(handler)),
	)
}

type adminConfigProviderResolver interface {
	Resolve(any) bool
}

type deferredAdminConfigProvider struct {
	resolver adminConfigProviderResolver
}

func (p deferredAdminConfigProvider) LoginConfig(ctx context.Context) (service.LoginConfig, error) {
	return p.current().LoginConfig(ctx)
}

func (p deferredAdminConfigProvider) UserSecurityConfig(ctx context.Context) (service.UserSecurityConfig, error) {
	return p.current().UserSecurityConfig(ctx)
}

func (p deferredAdminConfigProvider) current() service.AdminConfigProvider {
	var provider service.AdminConfigProvider
	if p.resolver != nil && p.resolver.Resolve(&provider) && provider != nil {
		return provider
	}
	// The config plugin may register after admin because it extends admin routes.
	// Until then, admin must keep the same static defaults as the Python runtime.
	return service.DefaultAdminConfigProvider{}
}

func validateAdminAuthOptions(options config.AuthOptions, requireJWT bool) error {
	encryptionKey := options.TOTPEncryptionKey
	if encryptionKey == "" {
		encryptionKey = options.JWTSecret
	}
	if len([]byte(encryptionKey)) < 32 {
		return fmt.Errorf("TOTP encryption key must contain at least 32 bytes")
	}
	if !requireJWT {
		return nil
	}
	if len([]byte(options.JWTSecret)) < 32 {
		return fmt.Errorf("JWT secret must contain at least 32 bytes")
	}
	if strings.TrimSpace(options.JWTIssuer) == "" {
		return fmt.Errorf("JWT issuer is required")
	}
	return nil
}
