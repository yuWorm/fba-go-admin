package oauth2_test

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
	"time"

	"github.com/gofiber/fiber/v3"
	"github.com/pquerna/otp/totp"
	adminplugin "github.com/yuWorm/fba-go-admin/internal/app/admin"
	adminrepo "github.com/yuWorm/fba-go-admin/internal/app/admin/repo"
	adminservice "github.com/yuWorm/fba-go-admin/internal/app/admin/service"
	oauth2plugin "github.com/yuWorm/fba-go-admin/plugins/oauth2"
	oauth2model "github.com/yuWorm/fba-go-admin/plugins/oauth2/model"
	"github.com/yuWorm/fba-go-admin/plugins/oauth2/repo"
	"github.com/yuWorm/fba-go-admin/plugins/oauth2/service"
	"github.com/yuWorm/fba-go/core/config"
	"github.com/yuWorm/fba-go/core/db"
	"github.com/yuWorm/fba-go/core/di"
	"github.com/yuWorm/fba-go/core/middleware"
	"github.com/yuWorm/fba-go/core/plugin"
	"gorm.io/gorm"
)

func TestOAuth2PluginRegistersPythonCompatibleRoutes(t *testing.T) {
	ctx := plugin.NewContext(plugin.ContextOptions{})

	if err := oauth2plugin.FBAPlugin().Register(ctx); err != nil {
		t.Fatalf("Register() error = %v", err)
	}

	got := make(map[string]plugin.Route)
	for _, route := range ctx.Routes() {
		got[route.Method+" "+route.Path] = route
	}
	want := map[string]bool{
		"GET /oauth2/github":          false,
		"GET /oauth2/github/callback": false,
		"GET /oauth2/google":          false,
		"GET /oauth2/google/callback": false,
		"GET /oauth2/me/bindings":     true,
		"GET /oauth2/me/binding":      true,
		"DELETE /oauth2/me/unbinding": true,
	}
	if len(got) != len(want) {
		t.Fatalf("registered route count = %d, want %d; routes = %v", len(got), len(want), routeKeys(got))
	}
	for key, authRequired := range want {
		route, ok := got[key]
		if !ok {
			t.Fatalf("route %s not registered; registered routes: %v", key, routeKeys(got))
		}
		if route.AuthRequired != authRequired {
			t.Fatalf("%s AuthRequired = %v, want %v", key, route.AuthRequired, authRequired)
		}
	}
}

func TestOAuth2PluginRegistersMigrationWhenDBProviderExists(t *testing.T) {
	container := di.New()
	if err := container.Provide(func() db.Provider {
		return db.NewGORMProvider(&gorm.DB{}, nil)
	}); err != nil {
		t.Fatalf("Provide(db.Provider) error = %v", err)
	}
	ctx := plugin.NewContext(plugin.ContextOptions{Container: container})

	if err := oauth2plugin.FBAPlugin().Register(ctx); err != nil {
		t.Fatalf("Register() error = %v", err)
	}

	migrations := ctx.Migrations()
	if len(migrations) != 2 {
		t.Fatalf("migrations = %d, want 2", len(migrations))
	}
	if migrations[0].Scope != "plugin:oauth2" {
		t.Fatalf("migration scope = %q, want plugin:oauth2", migrations[0].Scope)
	}
	if migrations[1].Version != "2026060302" {
		t.Fatalf("init migration version = %q, want 2026060302", migrations[1].Version)
	}
}

func TestOAuth2AuthURLBindingCallbackAndUnbindingMatchPython(t *testing.T) {
	stateStore := service.NewMemoryStateStore()
	app := newOAuth2App(t, stateStore)

	resp, body := requestJSON(t, app, http.MethodGet, "/api/v1/oauth2/github", "", "")
	assertStatus(t, resp, http.StatusOK)
	githubURL := envelopeString(t, body)
	githubState := queryParam(t, githubURL, "state")
	if githubState == "" {
		t.Fatalf("github auth url missing state: %s", githubURL)
	}
	payload, ok := stateStore.Peek(githubState)
	if !ok || payload.Type != service.AuthTypeLogin {
		t.Fatalf("github state payload = %+v, ok=%v; want login", payload, ok)
	}

	token := loginAdmin(t, app)
	resp, body = requestJSON(t, app, http.MethodGet, "/api/v1/oauth2/me/bindings", "", token)
	assertStatus(t, resp, http.StatusOK)
	if items := envelopeSlice(t, body); len(items) != 0 {
		t.Fatalf("initial bindings = %v, want empty", items)
	}

	resp, body = requestJSON(t, app, http.MethodGet, "/api/v1/oauth2/me/binding?source=Google", "", token)
	assertStatus(t, resp, http.StatusOK)
	googleURL := envelopeString(t, body)
	googleState := queryParam(t, googleURL, "state")
	payload, ok = stateStore.Peek(googleState)
	if !ok || payload.Type != service.AuthTypeBinding || payload.UserID != 1 {
		t.Fatalf("google binding state payload = %+v, ok=%v; want binding user 1", payload, ok)
	}

	resp, raw := requestRaw(t, app, http.MethodGet, "/api/v1/oauth2/google/callback?code=fixture-code&state="+googleState, "", "")
	if resp.StatusCode != http.StatusFound {
		t.Fatalf("binding callback status = %d, want 302; body=%s", resp.StatusCode, raw)
	}
	if location := resp.Header.Get("Location"); location != "http://localhost:5173/profile" {
		t.Fatalf("binding callback location = %q, want profile", location)
	}

	resp, body = requestJSON(t, app, http.MethodGet, "/api/v1/oauth2/me/bindings", "", token)
	assertStatus(t, resp, http.StatusOK)
	bindings := envelopeSlice(t, body)
	if len(bindings) != 1 || bindings[0] != service.SourceGoogle {
		t.Fatalf("bindings = %v, want [Google]", bindings)
	}

	resp, body = requestJSON(t, app, http.MethodDelete, "/api/v1/oauth2/me/unbinding?source=Google", "", token)
	assertStatus(t, resp, http.StatusOK)
	if body["data"] != nil {
		t.Fatalf("unbinding data = %v, want nil", body["data"])
	}
}

func TestOAuth2LoginCallbackIssuesAdminCompatibleToken(t *testing.T) {
	stateStore := service.NewMemoryStateStore()
	app := newOAuth2App(t, stateStore)

	_, body := requestJSON(t, app, http.MethodGet, "/api/v1/oauth2/github", "", "")
	state := queryParam(t, envelopeString(t, body), "state")
	resp, raw := requestRaw(t, app, http.MethodGet, "https://example.test/api/v1/oauth2/github/callback?code=fixture-code&state="+state, "", "")
	if resp.StatusCode != http.StatusFound {
		t.Fatalf("login callback status = %d, want 302; body=%s", resp.StatusCode, raw)
	}
	refreshCookie := strings.ToLower(resp.Header.Get("Set-Cookie"))
	for _, attribute := range []string{"httponly", "samesite=lax", "secure"} {
		if !strings.Contains(refreshCookie, attribute) {
			t.Fatalf("OAuth refresh cookie missing %s: %s", attribute, refreshCookie)
		}
	}
	location := resp.Header.Get("Location")
	if !strings.HasPrefix(location, "http://localhost:5173/oauth2/callback?") {
		t.Fatalf("login callback location = %q, want frontend callback", location)
	}
	accessToken := queryParam(t, location, "access_token")
	sessionUUID := queryParam(t, location, "session_uuid")
	if accessToken == "" || sessionUUID == "" {
		t.Fatalf("login callback location missing token/session: %s", location)
	}

	resp, body = requestJSON(t, app, http.MethodGet, "/api/v1/sys/users/me", "", accessToken)
	assertStatus(t, resp, http.StatusOK)
	current := envelopeMap(t, body)
	if current["username"] != "fixture_github" {
		t.Fatalf("current user username = %v, want fixture_github", current["username"])
	}
}

func TestOAuth2LoginRequiresTOTPBeforeIssuingAdminSession(t *testing.T) {
	ctx := context.Background()
	adminRepository := adminrepo.NewMemoryRepository(adminrepo.SeedData())
	if err := adminservice.BootstrapAdmin(ctx, adminRepository, "admin", "OAuth2Admin123!"); err != nil {
		t.Fatalf("BootstrapAdmin() error = %v", err)
	}
	authService := adminservice.NewAuthServiceWithOptions(adminRepository, adminservice.AuthServiceOptions{
		ConfigProvider: adminservice.StaticAdminConfigProvider{
			Login: adminservice.LoginConfig{CaptchaEnabled: false},
		},
		Auth: config.AuthOptions{
			JWTSecret:         "0123456789abcdef0123456789abcdef",
			JWTIssuer:         "oauth2-two-factor-test",
			TOTPEncryptionKey: "abcdef0123456789abcdef0123456789",
		},
		TwoFactorIssuer: "OAuth2 TOTP Test",
	})
	setup, err := authService.BeginTwoFactorSetup(ctx, 1, "OAuth2Admin123!")
	if err != nil {
		t.Fatalf("BeginTwoFactorSetup() error = %v", err)
	}
	code, err := totp.GenerateCode(setup.Secret, time.Now())
	if err != nil {
		t.Fatalf("GenerateCode() error = %v", err)
	}
	if err := authService.ConfirmTwoFactorSetup(ctx, 1, code); err != nil {
		t.Fatalf("ConfirmTwoFactorSetup() error = %v", err)
	}

	socialRepository := repo.NewMemoryRepository([]oauth2model.UserSocial{{
		ID: 1, SID: "fixture-github-id", Source: service.SourceGithub, UserID: 1,
	}})
	stateStore := service.NewMemoryStateStore()
	const state = "oauth2-two-factor-state"
	if err := stateStore.Set(ctx, state, service.StatePayload{Type: service.AuthTypeLogin}, time.Minute); err != nil {
		t.Fatalf("StateStore.Set() error = %v", err)
	}
	oauthService := service.New(service.Options{
		Repository: socialRepository,
		AdminRepo:  adminRepository,
		Auth:       authService,
		StateStore: stateStore,
		Providers: map[string]service.Provider{
			service.SourceGithub: fixtureOAuthProvider{user: service.ProviderUser{
				ID: "fixture-github-id", Username: "admin",
			}},
		},
	})
	sessionsBefore, err := adminRepository.ListSessions(ctx, adminrepo.SessionFilter{})
	if err != nil {
		t.Fatalf("ListSessions(before callback) error = %v", err)
	}
	result, err := oauthService.Callback(
		ctx, service.SourceGithub, "fixture-code", state, adminservice.RequestMetadata{},
	)
	if err != nil {
		t.Fatalf("Callback() error = %v", err)
	}
	if !result.TwoFactorRequired || result.TwoFactorChallengeToken == "" ||
		result.TwoFactorChallengeExpiresIn <= 0 || result.AccessToken != "" ||
		result.SessionUUID != "" || result.Refresh != "" {
		t.Fatalf("Callback() = %+v, want TOTP challenge without session credentials", result)
	}
	sessionsAfter, err := adminRepository.ListSessions(ctx, adminrepo.SessionFilter{})
	if err != nil {
		t.Fatalf("ListSessions(after callback) error = %v", err)
	}
	if len(sessionsAfter) != len(sessionsBefore) {
		t.Fatalf("sessions after OAuth password stage = %d, want unchanged %d", len(sessionsAfter), len(sessionsBefore))
	}
}

func TestOAuth2CallbackConsumesStateBeforeProviderRequest(t *testing.T) {
	stateStore := service.NewMemoryStateStore()
	providerErr := errors.New("provider rejected code")
	provider := &recordingOAuthProvider{err: providerErr}
	svc := service.New(service.Options{
		StateStore: stateStore,
		Providers:  map[string]service.Provider{service.SourceGithub: provider},
	})

	if _, err := svc.Callback(context.Background(), service.SourceGithub, "code", "missing", adminservice.RequestMetadata{}); err == nil {
		t.Fatal("Callback(missing state) error = nil")
	}
	if provider.calls != 0 {
		t.Fatalf("provider calls for missing state = %d, want 0", provider.calls)
	}

	if err := stateStore.Set(context.Background(), "single-use", service.StatePayload{Type: service.AuthTypeLogin}, time.Minute); err != nil {
		t.Fatalf("stateStore.Set() error = %v", err)
	}
	if _, err := svc.Callback(context.Background(), service.SourceGithub, "code", "single-use", adminservice.RequestMetadata{}); !errors.Is(err, providerErr) {
		t.Fatalf("Callback(provider failure) error = %v, want provider error", err)
	}
	if _, ok := stateStore.Peek("single-use"); ok {
		t.Fatal("OAuth state survived a provider callback attempt")
	}
}

func TestAdminSeedMarksOAuth2AndUnsupportedCodeGenerator(t *testing.T) {
	seed := adminrepo.SeedData()
	plugins := make(map[string]bool)
	var codeGeneratorDescription string
	for _, item := range seed.Plugins {
		plugins[item.ID] = item.Enabled
		if item.ID == "code_generator" {
			codeGeneratorDescription = item.Description
		}
	}
	if !plugins["oauth2"] {
		t.Fatal("oauth2 plugin is missing or disabled in admin seed")
	}
	if plugins["code_generator"] {
		t.Fatal("code_generator plugin should be present but disabled")
	}
	if !strings.Contains(codeGeneratorDescription, "Go 版本不实现") {
		t.Fatalf("code_generator description = %q, want unsupported marker", codeGeneratorDescription)
	}
}

func newOAuth2App(t *testing.T, stateStore service.StateStore) *fiber.App {
	t.Helper()
	app := fiber.New(fiber.Config{ErrorHandler: middleware.ErrorHandler})
	container := di.New()
	adminRepository := adminrepo.NewMemoryRepository(adminrepo.SeedData())
	if err := adminservice.BootstrapAdmin(context.Background(), adminRepository, "admin", "OAuth2Admin123!"); err != nil {
		t.Fatalf("BootstrapAdmin() error = %v", err)
	}
	socialRepository := repo.NewMemoryRepository(repo.SeedData())
	if err := container.Provide(func() adminrepo.Repository {
		return adminRepository
	}); err != nil {
		t.Fatalf("Provide(admin repo) error = %v", err)
	}
	if err := container.Provide(func() repo.Repository {
		return socialRepository
	}); err != nil {
		t.Fatalf("Provide(oauth2 repo) error = %v", err)
	}
	adminConfigProvider := adminservice.StaticAdminConfigProvider{
		Login: adminservice.LoginConfig{CaptchaEnabled: false},
	}
	if err := container.Provide(func() adminservice.AdminConfigProvider {
		return adminConfigProvider
	}); err != nil {
		t.Fatalf("Provide(admin config provider) error = %v", err)
	}
	providers := map[string]service.Provider{
		service.SourceGithub: fixtureOAuthProvider{user: service.ProviderUser{
			ID: "fixture-github-id", Username: "fixture_github", Nickname: "Fixture GitHub",
		}},
		service.SourceGoogle: fixtureOAuthProvider{user: service.ProviderUser{
			ID: "fixture-google-id", Username: "fixture_google", Nickname: "Fixture Google",
		}},
	}
	if err := container.Provide(func() map[string]service.Provider { return providers }); err != nil {
		t.Fatalf("Provide(OAuth2 providers) error = %v", err)
	}

	if stateStore != nil {
		if err := container.Provide(func() service.StateStore {
			return stateStore
		}); err != nil {
			t.Fatalf("Provide(state store) error = %v", err)
		}
	}
	ctx := plugin.NewContext(plugin.ContextOptions{
		Container: container,
		APIGroup:  app.Group("/api/v1"),
		Config: config.Options{
			App: config.AppOptions{Environment: "prod"},
			Auth: config.AuthOptions{
				JWTSecret: "0123456789abcdef0123456789abcdef",
				JWTIssuer: "oauth2-test",
			},
		},
	})
	if err := adminplugin.FBAPlugin().Register(ctx); err != nil {
		t.Fatalf("admin Register() error = %v", err)
	}
	if err := oauth2plugin.FBAPlugin().Register(ctx); err != nil {
		t.Fatalf("oauth2 Register() error = %v", err)
	}
	plugin.MountRoutes(ctx.APIGroup(), ctx.Routes(), plugin.WithContainer(ctx.Container()))
	return app
}

func loginAdmin(t *testing.T, app *fiber.App) string {
	t.Helper()
	_, body := requestJSON(t, app, http.MethodPost, "/api/v1/auth/login", `{"username":"admin","password":"OAuth2Admin123!","uuid":"fixture-captcha","captcha":"1234"}`, "")
	data := envelopeMap(t, body)
	token, ok := data["access_token"].(string)
	if !ok || token == "" {
		t.Fatalf("login access_token = %v, want non-empty", data["access_token"])
	}
	return token
}

func requestJSON(t *testing.T, app *fiber.App, method string, path string, body string, token string) (*http.Response, map[string]any) {
	t.Helper()
	resp, raw := requestRaw(t, app, method, path, body, token)
	defer resp.Body.Close()
	var decoded map[string]any
	if err := json.Unmarshal(raw, &decoded); err != nil {
		t.Fatalf("decode %s %s response: %v; body=%s", method, path, err, string(raw))
	}
	return resp, decoded
}

func requestRaw(t *testing.T, app *fiber.App, method string, path string, body string, token string) (*http.Response, []byte) {
	t.Helper()
	var reqBody io.Reader
	if body != "" {
		reqBody = strings.NewReader(body)
	}
	req := httptest.NewRequest(method, path, reqBody)
	if body != "" {
		req.Header.Set("Content-Type", "application/json")
	}
	if token != "" {
		req.Header.Set("Authorization", "Bearer "+token)
	}
	resp, err := app.Test(req)
	if err != nil {
		t.Fatalf("%s %s error = %v", method, path, err)
	}
	raw, err := io.ReadAll(resp.Body)
	if err != nil {
		t.Fatalf("read %s %s response: %v", method, path, err)
	}
	return resp, raw
}

type fixtureOAuthProvider struct {
	user service.ProviderUser
}

func (p fixtureOAuthProvider) AuthorizationURL(state string, _ string) (string, error) {
	values := url.Values{"state": []string{state}}
	return "https://example.invalid/oauth?" + values.Encode(), nil
}

func (p fixtureOAuthProvider) UserInfo(context.Context, string, string) (service.ProviderUser, error) {
	return p.user, nil
}

type recordingOAuthProvider struct {
	calls int
	err   error
}

func (p *recordingOAuthProvider) AuthorizationURL(state string, _ string) (string, error) {
	return "https://example.invalid/oauth?state=" + url.QueryEscape(state), nil
}

func (p *recordingOAuthProvider) UserInfo(context.Context, string, string) (service.ProviderUser, error) {
	p.calls++
	return service.ProviderUser{}, p.err
}

func assertStatus(t *testing.T, resp *http.Response, want int) {
	t.Helper()
	if resp.StatusCode != want {
		t.Fatalf("status = %d, want %d", resp.StatusCode, want)
	}
}

func envelopeString(t *testing.T, body map[string]any) string {
	t.Helper()
	value, ok := body["data"].(string)
	if !ok || value == "" {
		t.Fatalf("response data = %v, want string", body["data"])
	}
	return value
}

func envelopeMap(t *testing.T, body map[string]any) map[string]any {
	t.Helper()
	value, ok := body["data"].(map[string]any)
	if !ok {
		t.Fatalf("response data = %T %v, want object", body["data"], body["data"])
	}
	return value
}

func envelopeSlice(t *testing.T, body map[string]any) []any {
	t.Helper()
	value, ok := body["data"].([]any)
	if !ok {
		t.Fatalf("response data = %T %v, want slice", body["data"], body["data"])
	}
	return value
}

func queryParam(t *testing.T, rawURL string, key string) string {
	t.Helper()
	parsed, err := url.Parse(rawURL)
	if err != nil {
		t.Fatalf("parse url %q: %v", rawURL, err)
	}
	return parsed.Query().Get(key)
}

func routeKeys(routes map[string]plugin.Route) []string {
	keys := make([]string, 0, len(routes))
	for key := range routes {
		keys = append(keys, key)
	}
	return keys
}
