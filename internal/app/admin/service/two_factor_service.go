package service

import (
	"bytes"
	"context"
	"crypto/aes"
	"crypto/cipher"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	stderrors "errors"
	"fmt"
	"image/png"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/pquerna/otp"
	"github.com/pquerna/otp/hotp"
	"github.com/pquerna/otp/totp"
	"github.com/yuWorm/fba-go-admin/internal/app/admin/dto"
	"github.com/yuWorm/fba-go-admin/internal/app/admin/model"
	"github.com/yuWorm/fba-go-admin/internal/app/admin/repo"
	"github.com/yuWorm/fba-go/core/config"
	fbaerrors "github.com/yuWorm/fba-go/core/errors"
)

const (
	twoFactorPeriodSeconds   = 30
	twoFactorSetupTTL        = 10 * time.Minute
	twoFactorChallengeTTL    = 5 * time.Minute
	twoFactorMaxAttempts     = 5
	twoFactorSecretSizeBytes = 20
)

var errInvalidTwoFactorCiphertext = stderrors.New("invalid encrypted TOTP secret")

type twoFactorService struct {
	repo             repo.Repository
	aead             cipher.AEAD
	issuer           string
	now              func() time.Time
	configurationErr error
}

func newTwoFactorService(repository repo.Repository, authOptions config.AuthOptions, issuer string) *twoFactorService {
	keyMaterial := authOptions.TOTPEncryptionKey
	if keyMaterial == "" {
		keyMaterial = authOptions.JWTSecret
	}
	var configurationErr error
	if len([]byte(keyMaterial)) < 32 {
		configurationErr = fmt.Errorf("TOTP encryption key must contain at least 32 bytes")
	}
	// Domain separation prevents the derived AES key from being usable as a JWT
	// signing key even when deployments intentionally share the root secret.
	key := sha256.Sum256([]byte("fba-go-admin:totp-encryption:v1\x00" + keyMaterial))
	block, err := aes.NewCipher(key[:])
	if err != nil {
		panic(fmt.Sprintf("create TOTP AES cipher: %v", err))
	}
	aead, err := cipher.NewGCM(block)
	if err != nil {
		panic(fmt.Sprintf("create TOTP AES-GCM: %v", err))
	}
	issuer = strings.TrimSpace(issuer)
	if issuer == "" {
		issuer = "fba-admin"
	}
	return &twoFactorService{
		repo: repository, aead: aead, issuer: issuer, now: time.Now,
		configurationErr: configurationErr,
	}
}

func (s *twoFactorService) Status(ctx context.Context, userID int) (dto.TwoFactorStatus, error) {
	item, err := s.repo.GetUserTwoFactor(ctx, userID)
	if err != nil {
		if stderrors.Is(err, repo.ErrNotFound) {
			return dto.TwoFactorStatus{}, nil
		}
		return dto.TwoFactorStatus{}, err
	}
	return dto.TwoFactorStatus{Enabled: item.Enabled}, nil
}

func (s *twoFactorService) BeginSetup(ctx context.Context, user model.User) (dto.TwoFactorSetup, error) {
	if s.configurationErr != nil {
		return dto.TwoFactorSetup{}, s.configurationErr
	}
	key, err := totp.Generate(totp.GenerateOpts{
		Issuer:      s.issuer,
		AccountName: user.Username,
		Period:      twoFactorPeriodSeconds,
		SecretSize:  twoFactorSecretSizeBytes,
		Digits:      otp.DigitsSix,
		Algorithm:   otp.AlgorithmSHA1,
	})
	if err != nil {
		return dto.TwoFactorSetup{}, fmt.Errorf("generate TOTP secret: %w", err)
	}
	qrImage, err := key.Image(256, 256)
	if err != nil {
		return dto.TwoFactorSetup{}, fmt.Errorf("generate TOTP QR code: %w", err)
	}
	var qrPNG bytes.Buffer
	if err := png.Encode(&qrPNG, qrImage); err != nil {
		return dto.TwoFactorSetup{}, fmt.Errorf("encode TOTP QR code: %w", err)
	}
	ciphertext, err := s.encryptSecret(user.ID, key.Secret())
	if err != nil {
		return dto.TwoFactorSetup{}, err
	}
	now := s.now()
	expiresAt := now.Add(twoFactorSetupTTL)
	stored, err := s.repo.SavePendingUserTwoFactor(ctx, model.UserTwoFactor{
		UserID:           user.ID,
		SecretCiphertext: ciphertext,
		LastUsedStep:     -1,
		SetupExpiresAt:   &expiresAt,
	})
	if err != nil {
		return dto.TwoFactorSetup{}, err
	}
	if !stored {
		return dto.TwoFactorSetup{}, twoFactorConflict("双重认证已启用")
	}
	return dto.TwoFactorSetup{
		Secret:           key.Secret(),
		ProvisioningURI:  key.URL(),
		QRCodeImage:      "data:image/png;base64," + base64.StdEncoding.EncodeToString(qrPNG.Bytes()),
		ExpiresInSeconds: int(twoFactorSetupTTL.Seconds()),
	}, nil
}

func (s *twoFactorService) Confirm(ctx context.Context, userID int, code string) error {
	if s.configurationErr != nil {
		return s.configurationErr
	}
	item, err := s.repo.GetUserTwoFactor(ctx, userID)
	if err != nil {
		if stderrors.Is(err, repo.ErrNotFound) {
			return twoFactorBadRequest("请先发起双重认证绑定")
		}
		return err
	}
	if item.Enabled {
		return twoFactorConflict("双重认证已启用")
	}
	now := s.now()
	if item.SetupExpiresAt == nil || !item.SetupExpiresAt.After(now) {
		if err := s.repo.DeleteUserTwoFactor(ctx, userID); err != nil {
			return err
		}
		return twoFactorBadRequest("双重认证绑定已过期，请重新绑定")
	}
	secret, err := s.decryptSecret(userID, item.SecretCiphertext)
	if err != nil {
		return err
	}
	step, valid, err := matchingTOTPStep(secret, code, now)
	if err != nil {
		return err
	}
	if !valid {
		return twoFactorBadRequest("动态验证码错误")
	}
	enabled, err := s.repo.EnableUserTwoFactor(ctx, userID, item.SecretCiphertext, step, now)
	if err != nil {
		return err
	}
	if !enabled {
		return twoFactorConflict("双重认证绑定状态已失效，请重新绑定")
	}
	return nil
}

func (s *twoFactorService) Disable(ctx context.Context, userID int, code string) error {
	if s.configurationErr != nil {
		return s.configurationErr
	}
	item, err := s.repo.GetUserTwoFactor(ctx, userID)
	if err != nil {
		if stderrors.Is(err, repo.ErrNotFound) {
			return twoFactorConflict("双重认证未启用")
		}
		return err
	}
	if !item.Enabled {
		return twoFactorConflict("双重认证未启用")
	}
	secret, err := s.decryptSecret(userID, item.SecretCiphertext)
	if err != nil {
		return err
	}
	step, valid, err := matchingTOTPStep(secret, code, s.now())
	if err != nil {
		return err
	}
	if !valid {
		return authError("密码或动态验证码错误")
	}
	advanced, err := s.repo.AdvanceUserTwoFactorStep(ctx, userID, step)
	if err != nil {
		return err
	}
	if !advanced {
		return authError("密码或动态验证码错误")
	}
	return s.repo.DeleteUserTwoFactor(ctx, userID)
}

func (s *twoFactorService) Reset(ctx context.Context, userID int) error {
	return s.repo.DeleteUserTwoFactor(ctx, userID)
}

func (s *twoFactorService) Enabled(ctx context.Context, userID int) (bool, error) {
	status, err := s.Status(ctx, userID)
	return status.Enabled, err
}

func (s *twoFactorService) IssueChallenge(ctx context.Context, userID int) (string, time.Duration, bool, error) {
	enabled, err := s.Enabled(ctx, userID)
	if err != nil || !enabled {
		return "", 0, false, err
	}
	if s.configurationErr != nil {
		return "", 0, false, s.configurationErr
	}
	var tokenBytes [32]byte
	if _, err := rand.Read(tokenBytes[:]); err != nil {
		return "", 0, false, fmt.Errorf("generate two-factor challenge: %w", err)
	}
	token := base64.RawURLEncoding.EncodeToString(tokenBytes[:])
	now := s.now()
	expiresAt := now.Add(twoFactorChallengeTTL)
	created, err := s.repo.CreateUserTwoFactorChallenge(ctx, userID, hashTwoFactorChallenge(token), expiresAt)
	if err != nil {
		return "", 0, false, err
	}
	if !created {
		return "", 0, false, authError("双重认证状态已变更，请重新登录")
	}
	return token, twoFactorChallengeTTL, true, nil
}

func (s *twoFactorService) VerifyChallenge(ctx context.Context, challengeToken string, code string) (int, error) {
	challengeToken = strings.TrimSpace(challengeToken)
	decoded, err := base64.RawURLEncoding.DecodeString(challengeToken)
	if err != nil || len(decoded) != 32 {
		return 0, authError("动态验证码错误或登录验证已过期")
	}
	now := s.now()
	challengeHash := hashTwoFactorChallenge(challengeToken)
	item, err := s.repo.GetUserTwoFactorByChallenge(ctx, challengeHash, now)
	if err != nil {
		if stderrors.Is(err, repo.ErrNotFound) {
			return 0, authError("动态验证码错误或登录验证已过期")
		}
		return 0, err
	}
	if item.ChallengeAttempts >= twoFactorMaxAttempts {
		return item.UserID, authError("动态验证码错误或登录验证已过期")
	}
	if s.configurationErr != nil {
		return item.UserID, s.configurationErr
	}
	secret, err := s.decryptSecret(item.UserID, item.SecretCiphertext)
	if err != nil {
		return item.UserID, err
	}
	step, valid, err := matchingTOTPStep(secret, code, now)
	if err != nil {
		return item.UserID, err
	}
	if !valid {
		recordErr := s.repo.RecordUserTwoFactorChallengeFailure(ctx, challengeHash, now, twoFactorMaxAttempts)
		if recordErr != nil && !stderrors.Is(recordErr, repo.ErrNotFound) {
			return item.UserID, recordErr
		}
		return item.UserID, authError("动态验证码错误或登录验证已过期")
	}
	consumed, err := s.repo.ConsumeUserTwoFactorChallenge(
		ctx, item.UserID, challengeHash, step, now, twoFactorMaxAttempts,
	)
	if err != nil {
		return item.UserID, err
	}
	if !consumed {
		return item.UserID, authError("动态验证码错误或登录验证已过期")
	}
	return item.UserID, nil
}

func (s *twoFactorService) encryptSecret(userID int, secret string) (string, error) {
	nonceSize := s.aead.NonceSize()
	sealed := make([]byte, nonceSize, nonceSize+len(secret)+s.aead.Overhead())
	if _, err := rand.Read(sealed); err != nil {
		return "", fmt.Errorf("generate TOTP encryption nonce: %w", err)
	}
	sealed = s.aead.Seal(sealed, sealed, []byte(secret), twoFactorAAD(userID))
	return "v1." + base64.RawURLEncoding.EncodeToString(sealed), nil
}

func (s *twoFactorService) decryptSecret(userID int, ciphertext string) (string, error) {
	version, encoded, ok := strings.Cut(ciphertext, ".")
	if !ok || version != "v1" {
		return "", errInvalidTwoFactorCiphertext
	}
	sealed, err := base64.RawURLEncoding.DecodeString(encoded)
	if err != nil || len(sealed) < s.aead.NonceSize()+s.aead.Overhead() {
		return "", errInvalidTwoFactorCiphertext
	}
	nonce := sealed[:s.aead.NonceSize()]
	plaintext, err := s.aead.Open(nil, nonce, sealed[s.aead.NonceSize():], twoFactorAAD(userID))
	if err != nil {
		return "", fmt.Errorf("%w: %v", errInvalidTwoFactorCiphertext, err)
	}
	return string(plaintext), nil
}

func matchingTOTPStep(secret string, code string, now time.Time) (int64, bool, error) {
	code = strings.TrimSpace(code)
	if len(code) != 6 {
		return 0, false, nil
	}
	for _, digit := range code {
		if digit < '0' || digit > '9' {
			return 0, false, nil
		}
	}
	currentStep := now.Unix() / twoFactorPeriodSeconds
	for _, offset := range []int64{0, -1, 1} {
		step := currentStep + offset
		if step < 0 {
			continue
		}
		valid, err := hotp.ValidateCustom(code, uint64(step), secret, hotp.ValidateOpts{
			Digits:    otp.DigitsSix,
			Algorithm: otp.AlgorithmSHA1,
		})
		if err != nil {
			return 0, false, fmt.Errorf("validate TOTP code: %w", err)
		}
		if valid {
			return step, true, nil
		}
	}
	return 0, false, nil
}

func hashTwoFactorChallenge(token string) string {
	digest := sha256.Sum256([]byte(token))
	return hex.EncodeToString(digest[:])
}

func twoFactorAAD(userID int) []byte {
	return []byte("fba-go-admin:totp:v1:user:" + strconv.Itoa(userID))
}

func twoFactorBadRequest(message string) error {
	return fbaerrors.New(http.StatusBadRequest, http.StatusBadRequest, message, nil)
}

func twoFactorConflict(message string) error {
	return fbaerrors.New(http.StatusConflict, http.StatusConflict, message, nil)
}

func (s *AuthService) TwoFactorStatus(ctx context.Context, userID int) (dto.TwoFactorStatus, error) {
	return s.twoFactor.Status(ctx, userID)
}

func (s *AuthService) BeginTwoFactorSetup(ctx context.Context, userID int, password string) (dto.TwoFactorSetup, error) {
	user, err := s.repo.GetUser(ctx, userID)
	if err != nil {
		if stderrors.Is(err, repo.ErrNotFound) {
			return dto.TwoFactorSetup{}, authError("用户不存在")
		}
		return dto.TwoFactorSetup{}, err
	}
	verified, _, err := s.verifyUser(ctx, user.Username, password)
	if err != nil {
		return dto.TwoFactorSetup{}, err
	}
	return s.twoFactor.BeginSetup(ctx, verified)
}

func (s *AuthService) ConfirmTwoFactorSetup(ctx context.Context, userID int, code string) error {
	return s.twoFactor.Confirm(ctx, userID, code)
}

func (s *AuthService) DisableTwoFactor(ctx context.Context, userID int, password string, code string) error {
	user, err := s.repo.GetUser(ctx, userID)
	if err != nil {
		if stderrors.Is(err, repo.ErrNotFound) {
			return authError("用户不存在")
		}
		return err
	}
	if _, _, err := s.verifyUser(ctx, user.Username, password); err != nil {
		return err
	}
	return s.twoFactor.Disable(ctx, userID, code)
}

func (s *AuthService) ResetTwoFactor(ctx context.Context, userID int) error {
	if _, err := s.repo.GetUser(ctx, userID); err != nil {
		if stderrors.Is(err, repo.ErrNotFound) {
			return authError("用户不存在")
		}
		return err
	}
	return s.twoFactor.Reset(ctx, userID)
}

func (s *AuthService) CompleteTwoFactorLogin(
	ctx context.Context,
	param dto.TwoFactorLoginParam,
	meta RequestMetadata,
) (dto.LoginToken, string, error) {
	userID, err := s.twoFactor.VerifyChallenge(ctx, param.ChallengeToken, param.Code)
	if err != nil {
		var user model.User
		if userID > 0 {
			user, _ = s.repo.GetUser(ctx, userID)
		}
		s.recordLoginLog(ctx, user, user.Username, loginLogFail, err.Error(), meta)
		return dto.LoginToken{}, "", err
	}
	user, err := s.repo.GetUser(ctx, userID)
	if err != nil || user.Status != 1 {
		authErr := authError("用户已被锁定或不存在")
		s.recordLoginLog(ctx, user, user.Username, loginLogFail, authErr.Error(), meta)
		return dto.LoginToken{}, "", authErr
	}
	cfg, err := s.configProvider.UserSecurityConfig(ctx)
	if err != nil {
		return dto.LoginToken{}, "", err
	}
	passwordExpireDaysRemaining, err := passwordExpiryDaysRemaining(user.LastPasswordChangedTime, cfg)
	if err != nil {
		return dto.LoginToken{}, "", err
	}
	return s.completeLogin(ctx, user, passwordExpireDaysRemaining, meta, loginSuccessMsg)
}

func (s *AuthService) loginOrChallenge(
	ctx context.Context,
	user model.User,
	passwordExpireDaysRemaining *int,
	meta RequestMetadata,
	successMessage string,
) (dto.LoginToken, string, error) {
	challengeToken, ttl, required, err := s.twoFactor.IssueChallenge(ctx, user.ID)
	if err != nil {
		return dto.LoginToken{}, "", err
	}
	if required {
		return dto.LoginToken{
			TwoFactorRequired:           true,
			TwoFactorChallengeToken:     challengeToken,
			TwoFactorChallengeExpiresIn: int(ttl.Seconds()),
		}, "", nil
	}
	return s.completeLogin(ctx, user, passwordExpireDaysRemaining, meta, successMessage)
}

func (s *AuthService) completeLogin(
	ctx context.Context,
	user model.User,
	passwordExpireDaysRemaining *int,
	meta RequestMetadata,
	successMessage string,
) (dto.LoginToken, string, error) {
	user, err := s.updateUserLoginTime(ctx, user)
	if err != nil {
		return dto.LoginToken{}, "", err
	}
	sessionID, err := randomID()
	if err != nil {
		return dto.LoginToken{}, "", authError("令牌创建失败")
	}
	sessionUUID := "session-" + sessionID
	token, refresh, err := s.issueLoginToken(ctx, user, sessionUUID, passwordExpireDaysRemaining, meta)
	if err != nil {
		return dto.LoginToken{}, "", err
	}
	s.recordLoginLog(ctx, user, user.Username, loginLogSuccess, successMessage, meta)
	return token, refresh, nil
}
