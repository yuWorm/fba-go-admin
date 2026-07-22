package api

import (
	"context"
	"encoding/base64"
	"strings"
	"time"

	"github.com/gofiber/fiber/v3"
	"github.com/yuWorm/fba-go-admin/internal/app/admin/dto"
	"github.com/yuWorm/fba-go-admin/internal/app/admin/repo"
	"github.com/yuWorm/fba-go-admin/internal/app/admin/service"
	coreauth "github.com/yuWorm/fba-go/core/auth"
	"github.com/yuWorm/fba-go/core/config"
	"github.com/yuWorm/fba-go/core/rbac"
	"github.com/yuWorm/fba-go/core/realtime"
	"github.com/yuWorm/fba-go/core/response"
)

const refreshCookieName = "fba_refresh_token"
const refreshCookieMaxAgeSeconds = 60 * 60 * 24 * 7

type Handler struct {
	auth          *service.AuthService
	users         *service.UserService
	roles         *service.RoleService
	menus         *service.MenuService
	depts         *service.DeptService
	dataRules     *service.DataRuleService
	dataScopes    *service.DataScopeService
	plugins       *service.PluginService
	logs          *service.LogService
	files         *service.FileService
	monitors      *service.MonitorService
	location      service.IPLocationResolver
	secureCookies bool
}

type HandlerOptions struct {
	Config                    config.Options
	ConfigProvider            service.AdminConfigProvider
	TokenService              coreauth.TokenService
	Redis                     service.RedisClient
	Online                    realtime.OnlineStore
	IPLocationResolver        service.IPLocationResolver
	FileUploadBackendResolver service.FileUploadBackendResolver
}

func NewHandler() Handler {
	repository := repo.NewMemoryRepository(repo.SeedData())
	return NewHandlerWithRepository(repository)
}

func NewHandlerWithRepository(repository repo.Repository) Handler {
	return NewHandlerWithOptions(repository, config.Options{})
}

func NewHandlerWithOptions(repository repo.Repository, opts config.Options) Handler {
	return NewHandlerWithAdminOptions(repository, HandlerOptions{Config: opts})
}

func NewHandlerWithAdminOptions(repository repo.Repository, opts HandlerOptions) Handler {
	if repository == nil {
		repository = repo.NewMemoryRepository(repo.SeedData())
	}
	return Handler{
		auth: service.NewAuthServiceWithOptions(repository, service.AuthServiceOptions{
			ConfigProvider:  opts.ConfigProvider,
			Redis:           opts.Redis,
			RedisKeyPrefix:  opts.Config.Redis.KeyPrefix,
			Auth:            opts.Config.Auth,
			TokenService:    opts.TokenService,
			TwoFactorIssuer: opts.Config.App.Name,
		}),
		users: service.NewUserServiceWithOptions(repository, service.UserServiceOptions{
			ConfigProvider: opts.ConfigProvider,
			Redis:          opts.Redis,
		}),
		roles:         service.NewRoleService(repository),
		menus:         service.NewMenuService(repository),
		depts:         service.NewDeptService(repository),
		dataRules:     service.NewDataRuleService(repository),
		dataScopes:    service.NewDataScopeService(repository),
		plugins:       service.NewPluginServiceWithConfig(repository, opts.Config),
		logs:          service.NewLogService(repository),
		files:         service.NewFileServiceWithResolver(opts.FileUploadBackendResolver),
		monitors:      service.NewMonitorServiceWithRealtime(repository, opts.Redis, opts.Online),
		location:      opts.IPLocationResolver,
		secureCookies: !strings.EqualFold(opts.Config.WithDefaults().App.Environment, "dev"),
	}
}

func (h Handler) Captcha(c fiber.Ctx) error {
	captcha, err := h.auth.Captcha(c.RequestCtx())
	if err != nil {
		return err
	}
	return c.JSON(response.Success(captcha))
}

func (h Handler) Login(c fiber.Ctx) error {
	var param dto.AuthLoginParam
	if c.HasBody() {
		if err := c.Bind().Body(&param); err != nil {
			return err
		}
	}
	token, refresh, err := h.auth.Login(c.RequestCtx(), param, requestMetadataWithResolver(c, h.location))
	if err != nil {
		return err
	}
	h.setRefreshCookie(c, refresh)
	return c.JSON(response.Success(token))
}

func (h Handler) CompleteTwoFactorLogin(c fiber.Ctx) error {
	var param dto.TwoFactorLoginParam
	if err := c.Bind().Body(&param); err != nil {
		return err
	}
	token, refresh, err := h.auth.CompleteTwoFactorLogin(
		c.RequestCtx(), param, requestMetadataWithResolver(c, h.location),
	)
	if err != nil {
		return err
	}
	h.setRefreshCookie(c, refresh)
	return c.JSON(response.Success(token))
}

func (h Handler) TwoFactorStatus(c fiber.Ctx) error {
	status, err := h.auth.TwoFactorStatus(c.RequestCtx(), currentUserID(c))
	if err != nil {
		return err
	}
	return c.JSON(response.Success(status))
}

func (h Handler) BeginTwoFactorSetup(c fiber.Ctx) error {
	var param dto.TwoFactorSetupParam
	if err := c.Bind().Body(&param); err != nil {
		return err
	}
	setup, err := h.auth.BeginTwoFactorSetup(c.RequestCtx(), currentUserID(c), param.Password)
	if err != nil {
		return err
	}
	return c.JSON(response.Success(setup))
}

func (h Handler) ConfirmTwoFactorSetup(c fiber.Ctx) error {
	var param dto.TwoFactorConfirmParam
	if err := c.Bind().Body(&param); err != nil {
		return err
	}
	return mutationSuccess(c, h.auth.ConfirmTwoFactorSetup(c.RequestCtx(), currentUserID(c), param.Code))
}

func (h Handler) DisableTwoFactor(c fiber.Ctx) error {
	var param dto.TwoFactorDisableParam
	if err := c.Bind().Body(&param); err != nil {
		return err
	}
	return mutationSuccess(c, h.auth.DisableTwoFactor(c.RequestCtx(), currentUserID(c), param.Password, param.Code))
}

func (h Handler) LoginSwagger(c fiber.Ctx) error {
	username, password := swaggerCredentials(c)
	token, err := h.auth.SwaggerLogin(c.RequestCtx(), username, password, requestMetadataWithResolver(c, h.location))
	if err != nil {
		return err
	}
	return c.JSON(token)
}

func swaggerCredentials(c fiber.Ctx) (string, string) {
	authorization := strings.TrimSpace(c.Get("Authorization"))
	if scheme, encoded, ok := strings.Cut(authorization, " "); ok && strings.EqualFold(scheme, "Basic") {
		if decoded, err := base64.StdEncoding.DecodeString(strings.TrimSpace(encoded)); err == nil {
			if username, password, ok := strings.Cut(string(decoded), ":"); ok {
				return username, password
			}
		}
	}
	// User credentials in query strings leak through browser history, proxies,
	// access logs, and observability systems. Swagger login accepts Basic Auth only.
	return "", ""
}

func (h Handler) Refresh(c fiber.Ctx) error {
	token, refresh, err := h.auth.Refresh(c.RequestCtx(), c.Cookies(refreshCookieName), requestMetadataWithResolver(c, h.location))
	if err != nil {
		return err
	}
	h.setRefreshCookie(c, refresh)
	return c.JSON(response.Success(token))
}

func (h Handler) Logout(c fiber.Ctx) error {
	if err := h.auth.Logout(c.RequestCtx(), c.Get("Authorization")); err != nil {
		return err
	}
	h.clearRefreshCookie(c)
	return c.JSON(response.Success[any](nil))
}

func requestMetadata(c fiber.Ctx) service.RequestMetadata {
	return requestMetadataWithResolver(c, nil)
}

func requestMetadataWithResolver(c fiber.Ctx, resolver service.IPLocationResolver) service.RequestMetadata {
	return service.NewRequestMetadataWithResolver(c.RequestCtx(), clientIP(c), c.Get("User-Agent"), resolver)
}

func clientIP(c fiber.Ctx) string {
	if real := strings.TrimSpace(c.Get("X-Real-IP")); real != "" {
		return real
	}
	if forwarded := strings.TrimSpace(c.Get("X-Forwarded-For")); forwarded != "" {
		ip, _, _ := strings.Cut(forwarded, ",")
		return strings.TrimSpace(ip)
	}
	return c.IP()
}

func optionalString(value string) *string {
	value = strings.TrimSpace(value)
	if value == "" {
		return nil
	}
	return &value
}

func (h Handler) Codes(c fiber.Ctx) error {
	codes, err := h.auth.Codes(c.RequestCtx(), currentUser(c))
	if err != nil {
		return err
	}
	return c.JSON(response.Success(codes))
}

func (h Handler) Authenticate(c fiber.Ctx) (*rbac.CurrentUser, error) {
	return h.auth.Authenticate(c.RequestCtx(), c.Get("Authorization"))
}

func (h Handler) ValidateRealtimeSession(ctx context.Context, userID int64, sessionUUID string, accessToken string) error {
	return h.auth.ValidateRealtimeSession(ctx, userID, sessionUUID, accessToken)
}

func (h Handler) setRefreshCookie(c fiber.Ctx, value string) {
	if value == "" {
		return
	}
	c.Cookie(&fiber.Cookie{
		Name:     refreshCookieName,
		Value:    value,
		Path:     "/",
		HTTPOnly: true,
		SameSite: fiber.CookieSameSiteLaxMode,
		Secure:   h.secureCookies || strings.EqualFold(c.Protocol(), "https"),
		MaxAge:   refreshCookieMaxAgeSeconds,
		Expires:  time.Now().Add(7 * 24 * time.Hour),
	})
}

func (h Handler) clearRefreshCookie(c fiber.Ctx) {
	c.Cookie(&fiber.Cookie{
		Name:     refreshCookieName,
		Value:    "",
		Path:     "/",
		HTTPOnly: true,
		SameSite: fiber.CookieSameSiteLaxMode,
		Secure:   h.secureCookies || strings.EqualFold(c.Protocol(), "https"),
		MaxAge:   -1,
		Expires:  time.Unix(1, 0),
	})
}
