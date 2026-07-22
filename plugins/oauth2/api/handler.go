package api

import (
	"net/url"
	"strconv"
	"strings"
	"time"

	"github.com/gofiber/fiber/v3"
	adminservice "github.com/yuWorm/fba-go-admin/internal/app/admin/service"
	"github.com/yuWorm/fba-go-admin/plugins/oauth2/service"
	"github.com/yuWorm/fba-go/core/plugin"
	"github.com/yuWorm/fba-go/core/rbac"
	"github.com/yuWorm/fba-go/core/response"
)

const (
	refreshCookieName          = "fba_refresh_token"
	refreshCookieMaxAgeSeconds = 60 * 60 * 24 * 7
)

type Handler struct {
	service       *service.Service
	location      adminservice.IPLocationResolver
	secureCookies bool
}

func NewHandler(svc *service.Service) Handler {
	return NewHandlerWithOptions(svc, HandlerOptions{})
}

type HandlerOptions struct {
	IPLocationResolver adminservice.IPLocationResolver
	SecureCookies      bool
}

func NewHandlerWithOptions(svc *service.Service, opts HandlerOptions) Handler {
	if svc == nil {
		svc = service.New(service.Options{})
	}
	return Handler{service: svc, location: opts.IPLocationResolver, secureCookies: opts.SecureCookies}
}

func (h Handler) GetGithubAuthURL(c fiber.Ctx) error {
	return h.authURL(c, service.SourceGithub)
}

func (h Handler) GetGoogleAuthURL(c fiber.Ctx) error {
	return h.authURL(c, service.SourceGoogle)
}

func (h Handler) authURL(c fiber.Ctx, source string) error {
	authURL, err := h.service.LoginAuthURL(c.RequestCtx(), source)
	if err != nil {
		return err
	}
	return c.JSON(response.Success(authURL))
}

func (h Handler) GithubCallback(c fiber.Ctx) error {
	return h.callback(c, service.SourceGithub)
}

func (h Handler) GoogleCallback(c fiber.Ctx) error {
	return h.callback(c, service.SourceGoogle)
}

func (h Handler) callback(c fiber.Ctx, source string) error {
	result, err := h.service.Callback(c.RequestCtx(), source, c.Query("code"), c.Query("state"), requestMetadata(c, h.location))
	if err != nil {
		return err
	}
	if result.Binding {
		return c.Redirect().Status(fiber.StatusFound).To(h.service.Settings().FrontendBindingRedirectURI)
	}
	if result.TwoFactorRequired {
		redirectURL, err := twoFactorRedirectURL(
			h.service.Settings().FrontendLoginRedirectURI,
			result.TwoFactorChallengeToken,
			result.TwoFactorChallengeExpiresIn,
		)
		if err != nil {
			return err
		}
		return c.Redirect().Status(fiber.StatusFound).To(redirectURL)
	}
	h.setRefreshCookie(c, result.Refresh)
	redirectURL, err := loginRedirectURL(h.service.Settings().FrontendLoginRedirectURI, result.AccessToken, result.SessionUUID)
	if err != nil {
		return err
	}
	return c.Redirect().Status(fiber.StatusFound).To(redirectURL)
}

func (h Handler) GetBindings(c fiber.Ctx) error {
	bindings, err := h.service.Bindings(c.RequestCtx(), currentUserID(c))
	if err != nil {
		return err
	}
	return c.JSON(response.Success(bindings))
}

func (h Handler) GetBindingAuthURL(c fiber.Ctx) error {
	authURL, err := h.service.BindingAuthURL(c.RequestCtx(), currentUserID(c), c.Query("source"))
	if err != nil {
		return err
	}
	return c.JSON(response.Success(authURL))
}

func (h Handler) Unbind(c fiber.Ctx) error {
	if err := h.service.Unbind(c.RequestCtx(), currentUserID(c), c.Query("source")); err != nil {
		return err
	}
	return c.JSON(response.Success[any](nil))
}

func loginRedirectURL(base string, accessToken string, sessionUUID string) (string, error) {
	parsed, err := url.Parse(base)
	if err != nil {
		return "", err
	}
	query := parsed.Query()
	query.Set("access_token", accessToken)
	query.Set("session_uuid", sessionUUID)
	parsed.RawQuery = query.Encode()
	return parsed.String(), nil
}

func twoFactorRedirectURL(base string, challengeToken string, expiresIn int) (string, error) {
	parsed, err := url.Parse(base)
	if err != nil {
		return "", err
	}
	query := parsed.Query()
	query.Set("two_factor_required", "true")
	query.Set("two_factor_challenge_token", challengeToken)
	query.Set("two_factor_challenge_expires_in", strconv.Itoa(expiresIn))
	parsed.RawQuery = query.Encode()
	return parsed.String(), nil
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

func requestMetadata(c fiber.Ctx, resolver adminservice.IPLocationResolver) adminservice.RequestMetadata {
	return adminservice.NewRequestMetadataWithResolver(c.RequestCtx(), clientIP(c), c.Get("User-Agent"), resolver)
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

func currentUserID(c fiber.Ctx) int {
	user, ok := c.Locals(plugin.CurrentUserLocalKey).(*rbac.CurrentUser)
	if !ok || user == nil || user.ID <= 0 {
		return 0
	}
	return int(user.ID)
}

func optionalString(value string) *string {
	if value == "" {
		return nil
	}
	return &value
}
