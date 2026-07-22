package admin_test

import (
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/pquerna/otp/totp"
	adminrepo "github.com/yuWorm/fba-go-admin/internal/app/admin/repo"
)

func TestAdminTwoFactorHTTPBindingLoginAndRecoveryLifecycle(t *testing.T) {
	repository := adminrepo.NewMemoryRepository(activeAdminTestSeed(t, adminrepo.SeedData()))
	app := newAdminRuntimeAppWithRepository(t, repository)

	resp, body := requestJSON(t, app, http.MethodGet, "/api/v1/auth/2fa", "")
	assertErrorEnvelope(t, resp, body, http.StatusUnauthorized, "未认证")

	accessToken := loginForAccessToken(t, app, "admin", "admin")
	resp, body = requestJSONAuth(
		t, app, http.MethodPost, "/api/v1/auth/2fa/setup", `{"password":"admin"}`, accessToken,
	)
	assertStatusOK(t, resp)
	setup := assertEnvelopeMap(t, body)
	secret, ok := setup["secret"].(string)
	if !ok || secret == "" {
		t.Fatalf("setup secret = %v, want non-empty string", setup["secret"])
	}
	if uri, _ := setup["provisioning_uri"].(string); !strings.HasPrefix(uri, "otpauth://totp/") {
		t.Fatalf("provisioning_uri = %q, want otpauth TOTP URI", uri)
	}
	boundAt := time.Now()
	confirmCode, err := totp.GenerateCode(secret, boundAt)
	if err != nil {
		t.Fatalf("GenerateCode(confirm) error = %v", err)
	}
	resp, body = requestJSONAuth(
		t, app, http.MethodPost, "/api/v1/auth/2fa/confirm", `{"code":"`+confirmCode+`"}`, accessToken,
	)
	assertStatusOK(t, resp)

	resp, body = requestJSON(
		t, app, http.MethodPost, "/api/v1/auth/login",
		`{"username":"admin","password":"admin","uuid":"fixture-captcha","captcha":"1234"}`,
	)
	assertStatusOK(t, resp)
	challenge := assertEnvelopeMap(t, body)
	if challenge["two_factor_required"] != true {
		t.Fatalf("two_factor_required = %v, want true", challenge["two_factor_required"])
	}
	if _, exists := challenge["access_token"]; exists {
		t.Fatalf("challenge response unexpectedly contains access_token: %v", challenge)
	}
	challengeToken, ok := challenge["two_factor_challenge_token"].(string)
	if !ok || challengeToken == "" {
		t.Fatalf("challenge token = %v, want non-empty string", challenge["two_factor_challenge_token"])
	}
	if cookie := resp.Header.Get("Set-Cookie"); strings.Contains(cookie, "fba_refresh_token") {
		t.Fatalf("password stage issued refresh cookie: %q", cookie)
	}
	loginCode, err := totp.GenerateCode(secret, boundAt.Add(30*time.Second))
	if err != nil {
		t.Fatalf("GenerateCode(login) error = %v", err)
	}
	resp, body = requestJSON(
		t, app, http.MethodPost, "/api/v1/auth/login/2fa",
		`{"challenge_token":"`+challengeToken+`","code":"`+loginCode+`"}`,
	)
	assertStatusOK(t, resp)
	completed := assertEnvelopeMap(t, body)
	completedAccessToken, ok := completed["access_token"].(string)
	if !ok || completedAccessToken == "" {
		t.Fatalf("completed access_token = %v, want non-empty string", completed["access_token"])
	}
	requireCookie(t, resp.Header.Get("Set-Cookie"), "fba_refresh_token")

	replayResp, replayBody := requestRaw(
		t, app, http.MethodPost, "/api/v1/auth/login/2fa",
		`{"challenge_token":"`+challengeToken+`","code":"`+loginCode+`"}`,
	)
	if replayResp.StatusCode != http.StatusUnauthorized || !strings.Contains(replayBody, "动态验证码错误或登录验证已过期") {
		t.Fatalf("replayed login = status %d body %q, want 401 replay rejection", replayResp.StatusCode, replayBody)
	}

	resp, body = requestJSONAuth(t, app, http.MethodGet, "/api/v1/auth/2fa", "", completedAccessToken)
	assertStatusOK(t, resp)
	status := assertEnvelopeMap(t, body)
	if status["enabled"] != true {
		t.Fatalf("enabled = %v, want true", status["enabled"])
	}

	resp, body = requestJSONAuth(
		t, app, http.MethodDelete, "/api/v1/sys/users/1/2fa", "", completedAccessToken,
	)
	assertStatusOK(t, resp)
	resp, body = requestJSONAuth(t, app, http.MethodGet, "/api/v1/auth/2fa", "", completedAccessToken)
	assertStatusOK(t, resp)
	status = assertEnvelopeMap(t, body)
	if status["enabled"] != false {
		t.Fatalf("enabled after superuser recovery = %v, want false", status["enabled"])
	}
}
