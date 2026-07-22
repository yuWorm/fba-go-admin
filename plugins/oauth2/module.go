package oauth2

import (
	adminrepo "github.com/yuWorm/fba-go-admin/internal/app/admin/repo"
	adminservice "github.com/yuWorm/fba-go-admin/internal/app/admin/service"
	oauth2api "github.com/yuWorm/fba-go-admin/plugins/oauth2/api"
	oauth2migration "github.com/yuWorm/fba-go-admin/plugins/oauth2/migration"
	"github.com/yuWorm/fba-go-admin/plugins/oauth2/repo"
	"github.com/yuWorm/fba-go-admin/plugins/oauth2/service"
	coreauth "github.com/yuWorm/fba-go/core/auth"
	"github.com/yuWorm/fba-go/core/db"
	"github.com/yuWorm/fba-go/core/plugin"
	"strings"
)

func FBAPlugin() plugin.Module {
	return Module{}
}

type Module struct{}

func (Module) Meta() plugin.Meta {
	return plugin.Meta{
		ID:                "oauth2",
		Name:              "OAuth2 Plugin",
		Version:           "0.0.11",
		Description:       "支持 GitHub、Google 等社交平台登录",
		Author:            "wu-clan",
		Tags:              []string{"auth"},
		DependsOn:         []plugin.Dependency{{ID: "admin", Optional: true}},
		AutoInjectDefault: true,
	}
}

func (Module) Register(ctx plugin.Context) error {
	settings := service.DefaultSettings()
	repository := repo.Repository(repo.NewMemoryRepository(repo.SeedData()))
	var injectedRepository repo.Repository
	if ctx.Container().Resolve(&injectedRepository) && injectedRepository != nil {
		repository = injectedRepository
	} else {
		var provider db.Provider
		if ctx.Container().Resolve(&provider) && provider != nil && provider.Write() != nil {
			repository = repo.NewGORMRepository(provider)
			if err := ctx.Migration(oauth2migration.AutoMigrate(provider)); err != nil {
				return err
			}
			if err := ctx.Migration(oauth2migration.InitialData(provider)); err != nil {
				return err
			}
		}
	}

	adminRepository := adminrepo.Repository(adminrepo.NewMemoryRepository(adminrepo.SeedData()))
	var injectedAdminRepository adminrepo.Repository
	if ctx.Container().Resolve(&injectedAdminRepository) && injectedAdminRepository != nil {
		adminRepository = injectedAdminRepository
	}
	var redisClient adminservice.RedisClient
	_ = ctx.Container().Resolve(&redisClient)
	var tokenService coreauth.TokenService
	_ = ctx.Container().Resolve(&tokenService)
	var configProvider adminservice.AdminConfigProvider
	_ = ctx.Container().Resolve(&configProvider)
	// OAuth-issued sessions must use the same signer and refresh-token store as
	// the Admin runtime; constructing a default AuthService produces unusable tokens.
	authService := adminservice.NewAuthServiceWithOptions(adminRepository, adminservice.AuthServiceOptions{
		ConfigProvider:  configProvider,
		Redis:           redisClient,
		RedisKeyPrefix:  ctx.Config().Redis.KeyPrefix,
		Auth:            ctx.Config().Auth,
		TokenService:    tokenService,
		TwoFactorIssuer: ctx.Config().App.Name,
	})
	var locationResolver adminservice.IPLocationResolver
	_ = ctx.Container().Resolve(&locationResolver)
	stateStore := service.StateStore(service.NewMemoryStateStore())
	var injectedStateStore service.StateStore
	if ctx.Container().Resolve(&injectedStateStore) && injectedStateStore != nil {
		stateStore = injectedStateStore
	} else if redisClient != nil {
		stateStore = service.NewRedisStateStore(redisClient, settings.StateRedisPrefix)
	}
	// Provider injection keeps tests and private OAuth implementations off the
	// production network path while defaults remain the built-in providers.
	var providers map[string]service.Provider
	_ = ctx.Container().Resolve(&providers)

	svc := service.New(service.Options{
		Repository: repository,
		AdminRepo:  adminRepository,
		StateStore: stateStore,
		Providers:  providers,
		Auth:       authService,
		Settings:   settings,
	})
	return plugin.RegisterRoutes(ctx, oauth2api.Routes(oauth2api.NewHandlerWithOptions(svc, oauth2api.HandlerOptions{
		IPLocationResolver: locationResolver,
		SecureCookies:      !strings.EqualFold(ctx.Config().WithDefaults().App.Environment, "dev"),
	})))
}
