package service

import (
	"bytes"
	"context"
	"encoding/base64"
	"errors"
	"image/png"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/pquerna/otp/totp"
	"github.com/yuWorm/fba-go-admin/internal/app/admin/dto"
	"github.com/yuWorm/fba-go-admin/internal/app/admin/model"
	"github.com/yuWorm/fba-go-admin/internal/app/admin/repo"
	coreauth "github.com/yuWorm/fba-go/core/auth"
	"github.com/yuWorm/fba-go/core/config"
)

type twoFactorTestClock struct {
	now time.Time
}

func (c *twoFactorTestClock) Now() time.Time {
	return c.now
}

func TestTwoFactorBindingEncryptsSecretAndRequiresSecondLoginStep(t *testing.T) {
	ctx := context.Background()
	authService, repository, clock := newTwoFactorTestAuth(t)

	if _, err := authService.BeginTwoFactorSetup(ctx, 1, "wrong-password"); err == nil {
		t.Fatal("BeginTwoFactorSetup(wrong password) error = nil")
	}
	setup, err := authService.BeginTwoFactorSetup(ctx, 1, "correct-password")
	if err != nil {
		t.Fatalf("BeginTwoFactorSetup() error = %v", err)
	}
	if setup.Secret == "" || !strings.HasPrefix(setup.ProvisioningURI, "otpauth://totp/") {
		t.Fatalf("setup = %+v, want secret and otpauth URI", setup)
	}
	const imagePrefix = "data:image/png;base64,"
	if !strings.HasPrefix(setup.QRCodeImage, imagePrefix) {
		t.Fatalf("QRCodeImage prefix missing: %q", setup.QRCodeImage)
	}
	imageBytes, err := base64.StdEncoding.DecodeString(strings.TrimPrefix(setup.QRCodeImage, imagePrefix))
	if err != nil {
		t.Fatalf("decode QR image: %v", err)
	}
	if _, err := png.Decode(bytes.NewReader(imageBytes)); err != nil {
		t.Fatalf("decode QR PNG: %v", err)
	}
	stored, err := repository.GetUserTwoFactor(ctx, 1)
	if err != nil {
		t.Fatalf("GetUserTwoFactor() error = %v", err)
	}
	if strings.Contains(stored.SecretCiphertext, setup.Secret) || !strings.HasPrefix(stored.SecretCiphertext, "v1.") {
		t.Fatalf("stored secret = %q, want versioned ciphertext without plaintext", stored.SecretCiphertext)
	}
	if _, err := authService.twoFactor.decryptSecret(2, stored.SecretCiphertext); err == nil {
		t.Fatal("ciphertext decrypted for a different user")
	}

	confirmCode := mustTOTPCode(t, setup.Secret, clock.now)
	if err := authService.ConfirmTwoFactorSetup(ctx, 1, confirmCode); err != nil {
		t.Fatalf("ConfirmTwoFactorSetup() error = %v", err)
	}
	status, err := authService.TwoFactorStatus(ctx, 1)
	if err != nil || !status.Enabled {
		t.Fatalf("TwoFactorStatus() = %+v, %v; want enabled", status, err)
	}
	if _, err := authService.BeginTwoFactorSetup(ctx, 1, "correct-password"); err == nil {
		t.Fatal("BeginTwoFactorSetup() replaced an enabled binding")
	}
	if _, err := authService.SwaggerLogin(ctx, "two-factor-user", "correct-password", RequestMetadata{}); err == nil {
		t.Fatal("SwaggerLogin() bypassed enabled two-factor authentication")
	}

	clock.now = clock.now.Add(twoFactorPeriodSeconds * time.Second)
	login, refresh, err := authService.Login(ctx, dto.AuthLoginParam{
		Username: "two-factor-user",
		Password: "correct-password",
	}, RequestMetadata{IP: "127.0.0.1"})
	if err != nil {
		t.Fatalf("Login() error = %v", err)
	}
	if !login.TwoFactorRequired || login.TwoFactorChallengeToken == "" || login.AccessToken != "" || refresh != "" {
		t.Fatalf("Login() = %+v, refresh %q; want challenge without session", login, refresh)
	}
	stored, err = repository.GetUserTwoFactor(ctx, 1)
	if err != nil {
		t.Fatalf("GetUserTwoFactor(challenge) error = %v", err)
	}
	if stored.ChallengeHash == nil || *stored.ChallengeHash == login.TwoFactorChallengeToken {
		t.Fatalf("challenge hash = %v, plaintext token must not be persisted", stored.ChallengeHash)
	}

	loginCode := mustTOTPCode(t, setup.Secret, clock.now)
	completed, refresh, err := authService.CompleteTwoFactorLogin(ctx, dto.TwoFactorLoginParam{
		ChallengeToken: login.TwoFactorChallengeToken,
		Code:           loginCode,
	}, RequestMetadata{IP: "127.0.0.1"})
	if err != nil {
		t.Fatalf("CompleteTwoFactorLogin() error = %v", err)
	}
	if completed.AccessToken == "" || completed.SessionUUID == "" || refresh == "" || completed.TwoFactorRequired {
		t.Fatalf("CompleteTwoFactorLogin() = %+v, refresh %q; want session", completed, refresh)
	}
	if _, _, err := authService.CompleteTwoFactorLogin(ctx, dto.TwoFactorLoginParam{
		ChallengeToken: login.TwoFactorChallengeToken,
		Code:           loginCode,
	}, RequestMetadata{}); err == nil {
		t.Fatal("replayed challenge completed a second login")
	}
	if err := authService.DisableTwoFactor(ctx, 1, "correct-password", loginCode); err == nil {
		t.Fatal("DisableTwoFactor(replayed code) error = nil")
	}
	clock.now = clock.now.Add(twoFactorPeriodSeconds * time.Second)
	if err := authService.DisableTwoFactor(ctx, 1, "correct-password", mustTOTPCode(t, setup.Secret, clock.now)); err != nil {
		t.Fatalf("DisableTwoFactor(next code) error = %v", err)
	}
	status, err = authService.TwoFactorStatus(ctx, 1)
	if err != nil || status.Enabled {
		t.Fatalf("TwoFactorStatus(after disable) = %+v, %v; want disabled", status, err)
	}
}

func TestTwoFactorChallengeLimitsAttemptsExpiryReplacementAndConcurrentUse(t *testing.T) {
	ctx := context.Background()
	authService, _, clock := newTwoFactorTestAuth(t)
	secret := enableTwoFactorForTest(t, authService, clock)

	clock.now = clock.now.Add(twoFactorPeriodSeconds * time.Second)
	limited := issueTwoFactorChallenge(t, authService)
	invalidCode := "000000"
	if invalidCode == mustTOTPCode(t, secret, clock.now) {
		invalidCode = "000001"
	}
	for attempt := 0; attempt < twoFactorMaxAttempts; attempt++ {
		if _, _, err := authService.CompleteTwoFactorLogin(ctx, dto.TwoFactorLoginParam{
			ChallengeToken: limited,
			Code:           invalidCode,
		}, RequestMetadata{}); err == nil {
			t.Fatalf("invalid attempt %d unexpectedly succeeded", attempt+1)
		}
	}
	if _, _, err := authService.CompleteTwoFactorLogin(ctx, dto.TwoFactorLoginParam{
		ChallengeToken: limited,
		Code:           mustTOTPCode(t, secret, clock.now),
	}, RequestMetadata{}); err == nil {
		t.Fatal("challenge succeeded after maximum invalid attempts")
	}

	clock.now = clock.now.Add(twoFactorPeriodSeconds * time.Second)
	expired := issueTwoFactorChallenge(t, authService)
	clock.now = clock.now.Add(twoFactorChallengeTTL + time.Second)
	if _, _, err := authService.CompleteTwoFactorLogin(ctx, dto.TwoFactorLoginParam{
		ChallengeToken: expired,
		Code:           mustTOTPCode(t, secret, clock.now),
	}, RequestMetadata{}); err == nil {
		t.Fatal("expired challenge unexpectedly succeeded")
	}

	clock.now = clock.now.Add(twoFactorPeriodSeconds * time.Second)
	replaced := issueTwoFactorChallenge(t, authService)
	active := issueTwoFactorChallenge(t, authService)
	code := mustTOTPCode(t, secret, clock.now)
	if _, _, err := authService.CompleteTwoFactorLogin(ctx, dto.TwoFactorLoginParam{
		ChallengeToken: replaced,
		Code:           code,
	}, RequestMetadata{}); err == nil {
		t.Fatal("replaced challenge unexpectedly succeeded")
	}
	if _, _, err := authService.CompleteTwoFactorLogin(ctx, dto.TwoFactorLoginParam{
		ChallengeToken: active,
		Code:           code,
	}, RequestMetadata{}); err != nil {
		t.Fatalf("active replacement challenge error = %v", err)
	}

	clock.now = clock.now.Add(twoFactorPeriodSeconds * time.Second)
	concurrent := issueTwoFactorChallenge(t, authService)
	code = mustTOTPCode(t, secret, clock.now)
	var successes atomic.Int32
	var wait sync.WaitGroup
	for range 16 {
		wait.Add(1)
		go func() {
			defer wait.Done()
			if _, _, err := authService.CompleteTwoFactorLogin(ctx, dto.TwoFactorLoginParam{
				ChallengeToken: concurrent,
				Code:           code,
			}, RequestMetadata{}); err == nil {
				successes.Add(1)
			}
		}()
	}
	wait.Wait()
	if successes.Load() != 1 {
		t.Fatalf("concurrent challenge successes = %d, want 1", successes.Load())
	}
}

func TestTwoFactorSetupExpiresBeforeConfirmation(t *testing.T) {
	ctx := context.Background()
	authService, repository, clock := newTwoFactorTestAuth(t)
	setup, err := authService.BeginTwoFactorSetup(ctx, 1, "correct-password")
	if err != nil {
		t.Fatalf("BeginTwoFactorSetup() error = %v", err)
	}
	clock.now = clock.now.Add(twoFactorSetupTTL + time.Second)
	if err := authService.ConfirmTwoFactorSetup(ctx, 1, mustTOTPCode(t, setup.Secret, clock.now)); err == nil {
		t.Fatal("expired setup unexpectedly confirmed")
	}
	if _, err := repository.GetUserTwoFactor(ctx, 1); err == nil {
		t.Fatal("expired pending setup was not removed")
	}
}

func TestPasswordChangeInvalidatesPendingTwoFactorChallenge(t *testing.T) {
	ctx := context.Background()
	authService, repository, clock := newTwoFactorTestAuth(t)
	setup, err := authService.BeginTwoFactorSetup(ctx, 1, "correct-password")
	if err != nil {
		t.Fatalf("BeginTwoFactorSetup() error = %v", err)
	}
	if err := authService.ConfirmTwoFactorSetup(ctx, 1, mustTOTPCode(t, setup.Secret, clock.now)); err != nil {
		t.Fatalf("ConfirmTwoFactorSetup() error = %v", err)
	}
	clock.now = clock.now.Add(twoFactorPeriodSeconds * time.Second)
	challenge, _, required, err := authService.twoFactor.IssueChallenge(ctx, 1)
	if err != nil || !required {
		t.Fatalf("IssueChallenge() = %q, %v, %v", challenge, required, err)
	}
	if err := repository.ResetUserPassword(ctx, 1, "replacement-hash"); err != nil {
		t.Fatalf("ResetUserPassword() error = %v", err)
	}
	if _, err := repository.GetUserTwoFactorByChallenge(
		ctx, hashTwoFactorChallenge(challenge), clock.now,
	); !errors.Is(err, repo.ErrNotFound) {
		t.Fatalf("GetUserTwoFactorByChallenge() error = %v, want not found", err)
	}
	item, err := repository.GetUserTwoFactor(ctx, 1)
	if err != nil || !item.Enabled {
		t.Fatalf("two-factor binding after password change = %+v, %v; want enabled", item, err)
	}
}

func TestTwoFactorSetupRejectsWeakEncryptionKey(t *testing.T) {
	service := newTwoFactorService(
		repo.NewMemoryRepository(model.Seed{}),
		config.AuthOptions{JWTSecret: "short"},
		"test",
	)
	if _, err := service.BeginSetup(context.Background(), model.User{ID: 1, Username: "user"}); err == nil ||
		!strings.Contains(err.Error(), "at least 32 bytes") {
		t.Fatalf("BeginSetup() error = %v, want weak-key rejection", err)
	}
}

func newTwoFactorTestAuth(t *testing.T) (*AuthService, *repo.MemoryRepository, *twoFactorTestClock) {
	t.Helper()
	passwordHash, err := coreauth.NewPasswordService(4).Hash("correct-password")
	if err != nil {
		t.Fatalf("Hash() error = %v", err)
	}
	changedAt := time.Now()
	repository := repo.NewMemoryRepository(model.Seed{Users: []model.User{{
		ID:                      1,
		UUID:                    "two-factor-user-uuid",
		Username:                "two-factor-user",
		Nickname:                "Two Factor User",
		Password:                passwordHash,
		Status:                  1,
		IsMultiLogin:            true,
		JoinTime:                changedAt,
		LastPasswordChangedTime: &changedAt,
	}}})
	authOptions := config.AuthOptions{
		JWTSecret:         "0123456789abcdef0123456789abcdef",
		JWTIssuer:         "two-factor-test",
		AccessTokenTTL:    time.Hour,
		RefreshTokenTTL:   24 * time.Hour,
		TOTPEncryptionKey: "abcdef0123456789abcdef0123456789",
	}
	authService := NewAuthServiceWithOptions(repository, AuthServiceOptions{
		ConfigProvider: StaticAdminConfigProvider{
			Login: LoginConfig{CaptchaEnabled: false},
			UserSecurity: UserSecurityConfig{
				LockThreshold:  5,
				LockDuration:   5 * time.Minute,
				PasswordExpiry: 365,
			},
		},
		Auth:            authOptions,
		TwoFactorIssuer: "FBA Go Test",
	})
	clock := &twoFactorTestClock{now: time.Unix(1_800_000_005, 0).UTC()}
	authService.twoFactor.now = clock.Now
	return authService, repository, clock
}

func enableTwoFactorForTest(t *testing.T, authService *AuthService, clock *twoFactorTestClock) string {
	t.Helper()
	setup, err := authService.BeginTwoFactorSetup(context.Background(), 1, "correct-password")
	if err != nil {
		t.Fatalf("BeginTwoFactorSetup() error = %v", err)
	}
	if err := authService.ConfirmTwoFactorSetup(
		context.Background(), 1, mustTOTPCode(t, setup.Secret, clock.now),
	); err != nil {
		t.Fatalf("ConfirmTwoFactorSetup() error = %v", err)
	}
	return setup.Secret
}

func issueTwoFactorChallenge(t *testing.T, authService *AuthService) string {
	t.Helper()
	login, refresh, err := authService.Login(context.Background(), dto.AuthLoginParam{
		Username: "two-factor-user",
		Password: "correct-password",
	}, RequestMetadata{})
	if err != nil {
		t.Fatalf("Login() error = %v", err)
	}
	if !login.TwoFactorRequired || login.TwoFactorChallengeToken == "" || refresh != "" {
		t.Fatalf("Login() = %+v, refresh %q; want TOTP challenge", login, refresh)
	}
	return login.TwoFactorChallengeToken
}

func mustTOTPCode(t *testing.T, secret string, at time.Time) string {
	t.Helper()
	code, err := totp.GenerateCode(secret, at)
	if err != nil {
		t.Fatalf("GenerateCode() error = %v", err)
	}
	return code
}
