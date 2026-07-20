package service

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/base64"
	"encoding/hex"
	stderrors "errors"
	"fmt"
	"net/http"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/mojocn/base64Captcha"
	"github.com/redis/go-redis/v9"
	"github.com/yuWorm/fba-go-admin/internal/app/admin/dto"
	"github.com/yuWorm/fba-go-admin/internal/app/admin/model"
	"github.com/yuWorm/fba-go-admin/internal/app/admin/repo"
	coreauth "github.com/yuWorm/fba-go/core/auth"
	"github.com/yuWorm/fba-go/core/config"
	fbaerrors "github.com/yuWorm/fba-go/core/errors"
	"github.com/yuWorm/fba-go/core/rbac"
	"github.com/yuWorm/fba-go/core/redisx"
)

const (
	defaultAccessTokenTTL  = 2 * time.Hour
	defaultRefreshTokenTTL = 7 * 24 * time.Hour
	loginLogFail           = 0
	loginLogSuccess        = 1
	loginSuccessMsg        = "登录成功"
	oauth2LoginSuccessMsg  = "OAuth2 登录成功"
)

type RequestMetadata struct {
	IP        string
	Country   *string
	Region    *string
	City      *string
	UserAgent *string
	Browser   *string
	OS        *string
	Device    *string
}

type AuthService struct {
	repo            repo.Repository
	tokenService    coreauth.TokenService
	refreshTokenTTL time.Duration
	configProvider  AdminConfigProvider
	redis           RedisClient
	keys            redisx.Keys
	mu              sync.Mutex
	captchas        map[string]string
	loginFailures   map[int]int
	userLocks       map[int]time.Time
}

type AuthServiceOptions struct {
	ConfigProvider AdminConfigProvider
	Redis          RedisClient
	RedisKeyPrefix string
	Auth           config.AuthOptions
	TokenService   coreauth.TokenService
}

func NewAuthService(repository repo.Repository) *AuthService {
	return NewAuthServiceWithOptions(repository, AuthServiceOptions{})
}

func NewAuthServiceWithOptions(repository repo.Repository, opts AuthServiceOptions) *AuthService {
	if repository == nil {
		repository = repo.NewMemoryRepository(repo.SeedData())
	}
	tokenService := opts.TokenService
	if tokenService == nil {
		if opts.Auth.AccessTokenTTL <= 0 {
			opts.Auth.AccessTokenTTL = defaultAccessTokenTTL
		}
		tokenService = coreauth.NewJWTService(opts.Auth)
	}
	refreshTTL := opts.Auth.RefreshTokenTTL
	if refreshTTL <= 0 {
		refreshTTL = defaultRefreshTokenTTL
	}
	return &AuthService{
		repo:            repository,
		tokenService:    tokenService,
		refreshTokenTTL: refreshTTL,
		configProvider:  adminConfigProvider(opts.ConfigProvider),
		redis:           opts.Redis,
		keys:            redisx.NewKeys(opts.RedisKeyPrefix),
		captchas:        map[string]string{},
		loginFailures:   map[int]int{},
		userLocks:       map[int]time.Time{},
	}
}

func (s *AuthService) Captcha(ctx context.Context) (dto.CaptchaDetail, error) {
	cfg, err := s.configProvider.LoginConfig(ctx)
	if err != nil {
		return dto.CaptchaDetail{}, err
	}
	image, code, err := newGraphicCaptcha()
	if err != nil {
		return dto.CaptchaDetail{}, err
	}
	id, err := randomID()
	if err != nil {
		return dto.CaptchaDetail{}, authError("验证码创建失败")
	}
	uuid := "captcha-" + id
	if s.redis != nil {
		if err := s.redis.Set(ctx, s.keys.LoginCaptcha(uuid), code, cfg.CaptchaExpire).Err(); err != nil {
			return dto.CaptchaDetail{}, err
		}
	} else {
		s.mu.Lock()
		s.captchas[uuid] = code
		s.mu.Unlock()
	}
	return dto.CaptchaDetail{
		IsEnabled:     cfg.CaptchaEnabled,
		ExpireSeconds: int(cfg.CaptchaExpire.Seconds()),
		UUID:          uuid,
		Image:         image,
	}, nil
}

func newGraphicCaptcha() (string, string, error) {
	driver := base64Captcha.NewDriverDigit(80, 240, 4, 0.7, 80)
	_, content, code := driver.GenerateIdQuestionAnswer()
	item, err := driver.DrawCaptcha(content)
	if err != nil {
		return "", "", err
	}
	image := rawCaptchaBase64(item.EncodeB64string())
	if image == "" || code == "" {
		return "", "", authError("验证码创建失败")
	}
	return image, code, nil
}

func rawCaptchaBase64(image string) string {
	// base64Captcha returns a data URI, while the frontend adds that prefix
	// itself. Keep only the base64 payload to match the Python API contract.
	if _, raw, ok := strings.Cut(image, ","); ok {
		return raw
	}
	return image
}

func (s *AuthService) Login(ctx context.Context, param dto.AuthLoginParam, meta RequestMetadata) (dto.LoginToken, string, error) {
	param.Username = strings.TrimSpace(param.Username)
	if param.Username == "" || param.Password == "" {
		err := authError("用户名或密码有误")
		s.recordLoginLog(ctx, model.User{}, param.Username, loginLogFail, err.Error(), meta)
		return dto.LoginToken{}, "", err
	}
	if err := s.verifyCaptcha(ctx, param.UUID, param.Captcha); err != nil {
		s.recordLoginLog(ctx, model.User{}, param.Username, loginLogFail, err.Error(), meta)
		return dto.LoginToken{}, "", err
	}
	user, passwordExpireDaysRemaining, err := s.verifyUser(ctx, param.Username, param.Password)
	if err != nil {
		s.recordLoginLog(ctx, model.User{}, param.Username, loginLogFail, err.Error(), meta)
		return dto.LoginToken{}, "", err
	}
	user, err = s.updateUserLoginTime(ctx, user)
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
	s.recordLoginLog(ctx, user, param.Username, loginLogSuccess, loginSuccessMsg, meta)
	return token, refresh, nil
}

func (s *AuthService) SwaggerLogin(ctx context.Context, username string, password string, meta RequestMetadata) (dto.SwaggerToken, error) {
	username = strings.TrimSpace(username)
	user, _, err := s.verifyUser(ctx, username, password)
	if err != nil {
		s.recordLoginLog(ctx, model.User{}, username, loginLogFail, err.Error(), meta)
		return dto.SwaggerToken{}, err
	}
	user, err = s.updateUserLoginTime(ctx, user)
	if err != nil {
		return dto.SwaggerToken{}, err
	}
	sessionID, err := randomID()
	if err != nil {
		return dto.SwaggerToken{}, authError("令牌创建失败")
	}
	sessionUUID := "session-" + sessionID
	accessToken, expiresAt, err := s.issueAccessToken(ctx, user.ID, sessionUUID)
	if err != nil {
		return dto.SwaggerToken{}, err
	}
	if err := s.clearOtherSessions(ctx, user, sessionUUID); err != nil {
		return dto.SwaggerToken{}, err
	}
	if err := s.upsertSession(ctx, newSession(user, sessionUUID, accessToken, expiresAt, meta, nil, nil)); err != nil {
		return dto.SwaggerToken{}, err
	}
	s.recordLoginLog(ctx, user, username, loginLogSuccess, loginSuccessMsg, meta)
	return dto.SwaggerToken{
		AccessToken: accessToken,
		TokenType:   "Bearer",
		User:        dto.UserFromModel(user),
	}, nil
}

func (s *AuthService) OAuth2Login(ctx context.Context, user model.User, meta RequestMetadata) (dto.LoginToken, string, error) {
	if user.Status != 1 {
		return dto.LoginToken{}, "", authError("用户已被锁定, 请联系统管理员")
	}
	user, err := s.updateUserLoginTime(ctx, user)
	if err != nil {
		return dto.LoginToken{}, "", err
	}
	sessionID, err := randomID()
	if err != nil {
		return dto.LoginToken{}, "", authError("令牌创建失败")
	}
	sessionUUID := "session-" + sessionID
	token, refresh, err := s.issueLoginToken(ctx, user, sessionUUID, nil, meta)
	if err != nil {
		return dto.LoginToken{}, "", err
	}
	s.recordLoginLog(ctx, user, user.Username, loginLogSuccess, oauth2LoginSuccessMsg, meta)
	return token, refresh, nil
}

func (s *AuthService) Refresh(ctx context.Context, refreshToken string, meta RequestMetadata) (dto.AccessTokenBase, string, error) {
	refreshToken = strings.TrimSpace(refreshToken)
	if refreshToken == "" {
		return dto.AccessTokenBase{}, "", refreshRequestError("Refresh Token 已过期，请重新登录")
	}
	refreshHash := hashRefreshToken(refreshToken)
	session, err := s.repo.GetSessionByRefreshTokenHash(ctx, refreshHash)
	if err != nil {
		if stderrors.Is(err, repo.ErrNotFound) {
			return dto.AccessTokenBase{}, "", refreshRequestError("Refresh Token 已过期，请重新登录")
		}
		return dto.AccessTokenBase{}, "", err
	}
	now := time.Now()
	if session.RefreshExpireTime == nil || !session.RefreshExpireTime.After(now) {
		return dto.AccessTokenBase{}, "", refreshRequestError("Refresh Token 已过期，请重新登录")
	}
	user, err := s.repo.GetUser(ctx, session.ID)
	if err != nil {
		if stderrors.Is(err, repo.ErrNotFound) {
			return dto.AccessTokenBase{}, "", refreshNotFoundError("用户不存在", err)
		}
		return dto.AccessTokenBase{}, "", err
	}
	if user.Status != 1 {
		return dto.AccessTokenBase{}, "", refreshForbiddenError("用户已被锁定, 请联系统管理员")
	}
	if err := s.ensureRefreshSessionAllowed(ctx, user, session.SessionUUID); err != nil {
		return dto.AccessTokenBase{}, "", err
	}
	sessionID, err := randomID()
	if err != nil {
		return dto.AccessTokenBase{}, "", authError("令牌创建失败")
	}
	newSessionUUID := "session-" + sessionID
	access, expiresAt, err := s.issueAccessToken(ctx, user.ID, newSessionUUID)
	if err != nil {
		return dto.AccessTokenBase{}, "", err
	}
	newRefresh, newRefreshHash, refreshExpiresAt, err := issueRefreshToken(s.refreshTokenTTL)
	if err != nil {
		return dto.AccessTokenBase{}, "", err
	}
	replacement := newSession(user, newSessionUUID, access, expiresAt, meta, &newRefreshHash, &refreshExpiresAt)
	if err := s.repo.RotateRefreshSession(ctx, refreshHash, now, replacement); err != nil {
		if stderrors.Is(err, repo.ErrNotFound) {
			return dto.AccessTokenBase{}, "", refreshRequestError("Refresh Token 已失效，请重新登录")
		}
		return dto.AccessTokenBase{}, "", err
	}
	return dto.AccessTokenBase{
		AccessToken:           access,
		AccessTokenExpireTime: expiresAt.Format(dto.TimeLayout),
		SessionUUID:           newSessionUUID,
	}, newRefresh, nil
}

func (s *AuthService) Logout(ctx context.Context, authorization string) error {
	userID, sessionUUID, _, ok, _ := s.parseBearerAccessToken(authorization)
	if !ok {
		return nil
	}
	return s.repo.DeleteSession(ctx, userID, sessionUUID)
}

func (s *AuthService) AccessSessionUUID(authorization string) string {
	_, sessionUUID, _, ok, _ := s.parseBearerAccessToken(authorization)
	if !ok {
		return ""
	}
	return sessionUUID
}

func (s *AuthService) Authenticate(ctx context.Context, authorization string) (*rbac.CurrentUser, error) {
	userID, sessionUUID, accessToken, ok, parseErr := s.parseBearerAccessToken(authorization)
	if !ok {
		if stderrors.Is(parseErr, coreauth.ErrAccessTokenExpired) {
			return nil, authError("Token 已过期")
		}
		return nil, authError(accessTokenFailureMessage(authorization))
	}
	if err := s.validateAccessSession(ctx, userID, sessionUUID, accessToken); err != nil {
		return nil, err
	}
	user, err := s.repo.GetUser(ctx, userID)
	if err != nil {
		if stderrors.Is(err, repo.ErrNotFound) {
			return nil, authError("Token 无效")
		}
		return nil, authError("未认证")
	}
	if user.Status != 1 {
		return nil, authForbiddenError("用户已被锁定，请联系系统管理员")
	}
	if err := s.ensureUserDeptAllowed(ctx, user); err != nil {
		return nil, err
	}
	roles, err := s.currentUserRoles(ctx, user.ID)
	if err != nil {
		return nil, err
	}
	if err := ensureUserRolesAllowed(roles); err != nil {
		return nil, err
	}
	var deptID *int64
	if user.DeptID != nil {
		value := int64(*user.DeptID)
		deptID = &value
	}
	return &rbac.CurrentUser{
		ID:           int64(user.ID),
		Username:     user.Username,
		DeptID:       deptID,
		IsSuperAdmin: user.IsSuperuser,
		IsStaff:      user.IsStaff,
		Roles:        roles,
	}, nil
}

// ValidateRealtimeSession is the server-side half of the Socket.IO handshake.
// JWT verification alone is insufficient because logout and refresh revoke the
// persisted session before the signed token's expiry.
func (s *AuthService) ValidateRealtimeSession(ctx context.Context, userID int64, sessionUUID string, accessToken string) error {
	if userID <= 0 || int64(int(userID)) != userID {
		return authError("Token 无效")
	}
	return s.validateAccessSession(ctx, int(userID), sessionUUID, accessToken)
}

func (s *AuthService) validateAccessSession(ctx context.Context, userID int, sessionUUID string, accessToken string) error {
	session, err := s.repo.GetSession(ctx, userID, sessionUUID)
	if err != nil {
		if stderrors.Is(err, repo.ErrNotFound) {
			// Python stores access tokens in Redis; a missing token key after JWT
			// validation means the token has expired or was removed from the store.
			return authError("Token 已过期")
		}
		return authError("未认证")
	}
	if session.Status != 1 {
		return authError("Token 已失效")
	}
	if !session.ExpireTime.IsZero() && time.Now().After(session.ExpireTime) {
		return authError("Token 已过期")
	}
	// Persisted sessions created by the current runtime always contain the exact
	// JWT. Requiring a match prevents a separately signed token from borrowing
	// an existing session_uuid.
	if session.AccessToken == "" || subtle.ConstantTimeCompare([]byte(session.AccessToken), []byte(accessToken)) != 1 {
		return authError("Token 已失效")
	}
	return nil
}

func (s *AuthService) Codes(ctx context.Context, user *rbac.CurrentUser) ([]string, error) {
	if user == nil {
		return nil, authError("未认证")
	}
	if !user.IsSuperAdmin {
		return permissionsFromCurrentUser(user), nil
	}
	menus, err := s.repo.ListMenus(ctx, repo.MenuFilter{})
	if err != nil {
		return nil, err
	}
	return permissionsFromMenus(menus), nil
}

func permissionsFromCurrentUser(user *rbac.CurrentUser) []string {
	seen := map[string]struct{}{}
	codes := make([]string, 0)
	for _, role := range user.Roles {
		if !role.Enabled {
			continue
		}
		for _, code := range role.Permissions {
			code = strings.TrimSpace(code)
			if code == "" {
				continue
			}
			if _, ok := seen[code]; ok {
				continue
			}
			seen[code] = struct{}{}
			codes = append(codes, code)
		}
	}
	return codes
}

func (s *AuthService) ensureUserDeptAllowed(ctx context.Context, user model.User) error {
	if user.DeptID == nil {
		return nil
	}
	// Python get_current_user rejects tokens when the user's department is
	// deleted or locked; keep that as an authentication-time guard here.
	dept, err := s.repo.GetDept(ctx, *user.DeptID)
	if err != nil {
		if stderrors.Is(err, repo.ErrNotFound) {
			return authForbiddenError("用户所属部门不存在或已被删除，请联系系统管理员")
		}
		return err
	}
	if dept.Status != 1 {
		return authForbiddenError("用户所属部门已被锁定，请联系系统管理员")
	}
	return nil
}

func ensureUserRolesAllowed(roles []rbac.Role) error {
	if len(roles) == 0 {
		return nil
	}
	// Python get_current_user treats a user whose assigned roles are all locked
	// as an authentication failure before route-level RBAC checks run.
	for _, role := range roles {
		if role.Enabled {
			return nil
		}
	}
	return authForbiddenError("用户所属角色已被锁定，请联系系统管理员")
}

func (s *AuthService) issueLoginToken(ctx context.Context, user model.User, sessionUUID string, passwordExpireDaysRemaining *int, meta RequestMetadata) (dto.LoginToken, string, error) {
	access, expiresAt, err := s.issueAccessToken(ctx, user.ID, sessionUUID)
	if err != nil {
		return dto.LoginToken{}, "", err
	}
	refresh, refreshHash, refreshExpiresAt, err := issueRefreshToken(s.refreshTokenTTL)
	if err != nil {
		return dto.LoginToken{}, "", err
	}
	if err := s.clearOtherSessions(ctx, user, sessionUUID); err != nil {
		return dto.LoginToken{}, "", err
	}
	if err := s.upsertSession(ctx, newSession(user, sessionUUID, access, expiresAt, meta, &refreshHash, &refreshExpiresAt)); err != nil {
		return dto.LoginToken{}, "", err
	}
	return dto.LoginToken{
		AccessTokenBase: dto.AccessTokenBase{
			AccessToken:           access,
			AccessTokenExpireTime: expiresAt.Format(dto.TimeLayout),
			SessionUUID:           sessionUUID,
		},
		PasswordExpireDaysRemaining: passwordExpireDaysRemaining,
		User:                        dto.UserFromModel(user),
	}, refresh, nil
}

func (s *AuthService) upsertSession(ctx context.Context, session model.Session) error {
	return s.repo.UpsertSession(ctx, session)
}

func newSession(
	user model.User,
	sessionUUID string,
	accessToken string,
	expiresAt time.Time,
	meta RequestMetadata,
	refreshTokenHash *string,
	refreshExpiresAt *time.Time,
) model.Session {
	ip := meta.IP
	if ip == "" {
		ip = "127.0.0.1"
	}
	return model.Session{
		ID:                user.ID,
		SessionUUID:       sessionUUID,
		AccessToken:       accessToken,
		RefreshTokenHash:  refreshTokenHash,
		RefreshExpireTime: refreshExpiresAt,
		Username:          user.Username,
		Nickname:          user.Nickname,
		IP:                ip,
		OS:                metadataString(meta.OS, unknownClientValue),
		Browser:           metadataString(meta.Browser, unknownClientValue),
		Device:            metadataString(meta.Device, unknownClientValue),
		Status:            user.Status,
		LastLoginTime:     sessionLastLoginTime(user),
		ExpireTime:        expiresAt,
	}
}

func (s *AuthService) updateUserLoginTime(ctx context.Context, user model.User) (model.User, error) {
	loginTime := time.Now()
	if err := s.repo.UpdateUserLoginTime(ctx, user.ID, loginTime); err != nil {
		return model.User{}, err
	}
	user.LastLoginTime = &loginTime
	return user, nil
}

func sessionLastLoginTime(user model.User) string {
	if user.LastLoginTime != nil {
		return user.LastLoginTime.Format(dto.TimeLayout)
	}
	return time.Now().Format(dto.TimeLayout)
}

func (s *AuthService) issueAccessToken(ctx context.Context, userID int, sessionUUID string) (string, time.Time, error) {
	token, err := s.tokenService.CreateAccessToken(ctx, int64(userID), sessionUUID, nil)
	if err != nil {
		return "", time.Time{}, authError("令牌创建失败")
	}
	return token.Token, token.ExpiresAt, nil
}

func (s *AuthService) recordLoginLog(ctx context.Context, user model.User, username string, status int, msg string, meta RequestMetadata) {
	userUUID := user.UUID
	if userUUID == "" {
		id, err := randomID()
		if err != nil {
			return
		}
		userUUID = "login-log-" + id
	}
	ip := meta.IP
	if ip == "" {
		ip = "127.0.0.1"
	}
	now := time.Now()
	// Python creates login logs in a background task and catches its own failures,
	// so log persistence is intentionally best-effort and must not alter login responses.
	_ = s.repo.CreateLoginLog(ctx, model.LoginLog{
		UserUUID:    userUUID,
		Username:    username,
		Status:      status,
		IP:          ip,
		Country:     meta.Country,
		Region:      meta.Region,
		City:        meta.City,
		UserAgent:   meta.UserAgent,
		Browser:     meta.Browser,
		OS:          meta.OS,
		Device:      meta.Device,
		Msg:         msg,
		LoginTime:   now,
		CreatedTime: now,
	})
}

func (s *AuthService) ensureRefreshSessionAllowed(ctx context.Context, user model.User, sessionUUID string) error {
	if user.IsMultiLogin {
		return nil
	}
	// Python rejects refresh when TOKEN_REDIS_PREFIX contains another session
	// for a single-login user. The Go compatibility store models that as sessions.
	sessions, err := s.repo.ListSessions(ctx, repo.SessionFilter{Username: user.Username})
	if err != nil {
		return err
	}
	for _, session := range sessions {
		if session.ID == user.ID && session.SessionUUID != sessionUUID {
			return refreshForbiddenError("此用户已在异地登录，请重新登录并及时修改密码")
		}
	}
	return nil
}

func (s *AuthService) clearOtherSessions(ctx context.Context, user model.User, sessionUUID string) error {
	if user.IsMultiLogin {
		return nil
	}
	// create_access_token/create_refresh_token delete old Redis keys when
	// multi_login is false; remove stale sessions before storing the new one.
	sessions, err := s.repo.ListSessions(ctx, repo.SessionFilter{Username: user.Username})
	if err != nil {
		return err
	}
	for _, session := range sessions {
		if session.ID != user.ID || session.SessionUUID == sessionUUID {
			continue
		}
		if err := s.repo.DeleteSession(ctx, session.ID, session.SessionUUID); err != nil {
			return err
		}
	}
	return nil
}

func (s *AuthService) verifyUser(ctx context.Context, username string, password string) (model.User, *int, error) {
	user, err := s.repo.GetUserByUsername(ctx, username)
	if err != nil {
		return model.User{}, nil, authError("用户名或密码有误")
	}
	if user.Status != 1 {
		return model.User{}, nil, authError("用户已被锁定, 请联系统管理员")
	}
	cfg, err := s.configProvider.UserSecurityConfig(ctx)
	if err != nil {
		return model.User{}, nil, err
	}
	if err := s.checkLoginLock(ctx, user.ID, cfg); err != nil {
		return model.User{}, nil, err
	}
	if !passwordMatches(user, password) {
		if err := s.recordLoginFailure(ctx, user.ID, cfg); err != nil {
			return model.User{}, nil, err
		}
		return model.User{}, nil, authError("用户名或密码有误")
	}
	passwordExpireDaysRemaining, err := passwordExpiryDaysRemaining(user.LastPasswordChangedTime, cfg)
	if err != nil {
		return model.User{}, nil, err
	}
	if err := s.resetLoginFailure(ctx, user.ID); err != nil {
		return model.User{}, nil, err
	}
	return user, passwordExpireDaysRemaining, nil
}

func passwordMatches(user model.User, password string) bool {
	return passwordMatchesStored(user.Password, password)
}

func (s *AuthService) checkLoginLock(ctx context.Context, userID int, cfg UserSecurityConfig) error {
	if cfg.LockThreshold == 0 {
		return nil
	}
	if s.redis != nil {
		raw, err := s.redis.Get(ctx, s.keys.UserLock(int64(userID))).Result()
		if err == redis.Nil {
			return nil
		}
		if err != nil {
			return err
		}
		lockedUntil, err := time.Parse(time.RFC3339Nano, raw)
		if err != nil {
			return authError("账号已被锁定，请稍后重试")
		}
		return loginLockError(lockedUntil)
	}

	s.mu.Lock()
	defer s.mu.Unlock()

	lockedUntil, ok := s.userLocks[userID]
	if !ok {
		return nil
	}
	now := time.Now()
	if !lockedUntil.After(now) {
		delete(s.userLocks, userID)
		delete(s.loginFailures, userID)
		return nil
	}
	return loginLockError(lockedUntil)
}

func (s *AuthService) recordLoginFailure(ctx context.Context, userID int, cfg UserSecurityConfig) error {
	if cfg.LockThreshold == 0 {
		return nil
	}
	if s.redis != nil {
		failureKey := s.keys.LoginFailure(int64(userID))
		count, err := s.redis.Incr(ctx, failureKey).Result()
		if err != nil {
			return err
		}
		if cfg.LockDuration > 0 {
			if err := s.redis.Expire(ctx, failureKey, cfg.LockDuration).Err(); err != nil {
				return err
			}
		}
		if int(count) < cfg.LockThreshold {
			return nil
		}
		lockedUntil := time.Now().Add(cfg.LockDuration)
		if err := s.redis.Set(ctx, s.keys.UserLock(int64(userID)), lockedUntil.Format(time.RFC3339Nano), cfg.LockDuration).Err(); err != nil {
			return err
		}
		if err := s.redis.Del(ctx, failureKey).Err(); err != nil {
			return err
		}
		return authError("登录失败次数过多，账号已被锁定")
	}

	s.mu.Lock()
	defer s.mu.Unlock()

	s.loginFailures[userID]++
	if s.loginFailures[userID] < cfg.LockThreshold {
		return nil
	}
	s.userLocks[userID] = time.Now().Add(cfg.LockDuration)
	delete(s.loginFailures, userID)
	return authError("登录失败次数过多，账号已被锁定")
}

func (s *AuthService) resetLoginFailure(ctx context.Context, userID int) error {
	if s.redis != nil {
		return s.redis.Del(ctx, s.keys.LoginFailure(int64(userID)), s.keys.UserLock(int64(userID))).Err()
	}
	s.mu.Lock()
	defer s.mu.Unlock()

	delete(s.loginFailures, userID)
	delete(s.userLocks, userID)
	return nil
}

func (s *AuthService) verifyCaptcha(ctx context.Context, uuid string, captcha string) error {
	cfg, err := s.configProvider.LoginConfig(ctx)
	if err != nil {
		return err
	}
	if !cfg.CaptchaEnabled {
		return nil
	}
	if uuid == "" || captcha == "" {
		return authError("验证码无效")
	}
	if s.redis != nil {
		code, err := s.redis.Get(ctx, s.keys.LoginCaptcha(uuid)).Result()
		if err == redis.Nil {
			return authError("验证码已过期")
		}
		if err != nil {
			return err
		}
		if !strings.EqualFold(code, captcha) {
			return authError("验证码错误")
		}
		return s.redis.Del(ctx, s.keys.LoginCaptcha(uuid)).Err()
	}
	s.mu.Lock()
	code, ok := s.captchas[uuid]
	if !ok {
		s.mu.Unlock()
		return authError("验证码已过期")
	}
	if !strings.EqualFold(code, captcha) {
		// Keep invalid attempts retryable; the Python service consumes captchas only after a successful match.
		s.mu.Unlock()
		return authError("验证码错误")
	}
	delete(s.captchas, uuid)
	s.mu.Unlock()
	return nil
}

func loginLockError(lockedUntil time.Time) error {
	now := time.Now()
	if !lockedUntil.After(now) {
		return nil
	}
	remaining := lockedUntil.Sub(now)
	remainingMinutes := int((remaining + time.Minute - time.Nanosecond) / time.Minute)
	if remainingMinutes < 1 {
		remainingMinutes = 1
	}
	return authError(fmt.Sprintf("账号已被锁定，请在 %d 分钟后重试", remainingMinutes))
}

func issueRefreshToken(ttl time.Duration) (string, string, time.Time, error) {
	var tokenBytes [32]byte
	if _, err := rand.Read(tokenBytes[:]); err != nil {
		return "", "", time.Time{}, authError("令牌创建失败")
	}
	token := base64.RawURLEncoding.EncodeToString(tokenBytes[:])
	return token, hashRefreshToken(token), time.Now().Add(ttl), nil
}

func hashRefreshToken(token string) string {
	digest := sha256.Sum256([]byte(token))
	return hex.EncodeToString(digest[:])
}

func (s *AuthService) parseBearerAccessToken(header string) (int, string, string, bool, error) {
	token := strings.TrimSpace(header)
	if !strings.HasPrefix(strings.ToLower(token), "bearer ") {
		return 0, "", "", false, nil
	}
	token = strings.TrimSpace(token[7:])
	// Access tokens are JWTs in the Python service and must not fall back to
	// the compatibility refresh-token format; otherwise forged access:* strings
	// could authenticate whenever the referenced session exists.
	claims, err := s.tokenService.ParseAccessToken(token)
	if err == nil && claims.Subject != "" && claims.SessionUUID != "" {
		userID, err := strconv.Atoi(claims.Subject)
		if err == nil {
			return userID, claims.SessionUUID, token, true, nil
		}
	}
	return 0, "", "", false, err
}

func accessTokenFailureMessage(authorization string) string {
	// Python's HTTPBearer handles missing credentials before jwt_decode, while a
	// present but malformed token reaches jwt_decode and returns "Token 无效".
	if strings.TrimSpace(authorization) == "" {
		return "未认证"
	}
	return "Token 无效"
}

func (s *AuthService) currentUserRoles(ctx context.Context, userID int) ([]rbac.Role, error) {
	roles, err := s.repo.UserRoles(ctx, userID)
	if err != nil {
		return nil, err
	}
	out := make([]rbac.Role, 0, len(roles))
	for _, role := range roles {
		menus, err := s.repo.RoleMenus(ctx, role.ID)
		if err != nil {
			return nil, err
		}
		out = append(out, rbac.Role{
			ID:             int64(role.ID),
			Code:           role.Name,
			Enabled:        role.Status == 1,
			IsFilterScopes: role.IsFilterScopes,
			MenuCount:      len(menus),
			Permissions:    permissionsFromMenus(menus),
		})
	}
	return out, nil
}

func permissionsFromMenus(menus []model.Menu) []string {
	seen := map[string]struct{}{}
	permissions := make([]string, 0)
	for _, menu := range menus {
		if menu.Status != 1 || menu.Perms == nil || *menu.Perms == "" {
			continue
		}
		for _, permission := range strings.Split(*menu.Perms, ",") {
			permission = strings.TrimSpace(permission)
			if permission == "" {
				continue
			}
			if _, ok := seen[permission]; ok {
				continue
			}
			seen[permission] = struct{}{}
			permissions = append(permissions, permission)
		}
	}
	return permissions
}

func randomID() (string, error) {
	var buf [16]byte
	if _, err := rand.Read(buf[:]); err != nil {
		return "", err
	}
	return hex.EncodeToString(buf[:]), nil
}

func authError(message string) error {
	return fbaerrors.New(http.StatusUnauthorized, http.StatusUnauthorized, message, nil)
}

func authForbiddenError(message string) error {
	return fbaerrors.New(http.StatusForbidden, http.StatusForbidden, message, nil)
}

func refreshRequestError(message string) error {
	return fbaerrors.New(http.StatusBadRequest, http.StatusBadRequest, message, nil)
}

func refreshNotFoundError(message string, cause error) error {
	return fbaerrors.New(http.StatusNotFound, http.StatusNotFound, message, cause)
}

func refreshForbiddenError(message string) error {
	return fbaerrors.New(http.StatusForbidden, http.StatusForbidden, message, nil)
}
