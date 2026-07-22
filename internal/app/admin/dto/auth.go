package dto

type AuthLoginParam struct {
	Username string `json:"username"`
	Password string `json:"password"`
	UUID     string `json:"uuid"`
	Captcha  string `json:"captcha"`
}

type CaptchaDetail struct {
	IsEnabled     bool   `json:"is_enabled"`
	ExpireSeconds int    `json:"expire_seconds"`
	UUID          string `json:"uuid"`
	Image         string `json:"image"`
}

type SwaggerToken struct {
	AccessToken string     `json:"access_token"`
	TokenType   string     `json:"token_type"`
	User        UserDetail `json:"user"`
}

type AccessTokenBase struct {
	AccessToken           string `json:"access_token,omitempty"`
	AccessTokenExpireTime string `json:"access_token_expire_time,omitempty"`
	SessionUUID           string `json:"session_uuid,omitempty"`
}

type LoginToken struct {
	AccessTokenBase
	PasswordExpireDaysRemaining *int        `json:"password_expire_days_remaining"`
	User                        *UserDetail `json:"user,omitempty"`
	TwoFactorRequired           bool        `json:"two_factor_required,omitempty"`
	TwoFactorChallengeToken     string      `json:"two_factor_challenge_token,omitempty"`
	TwoFactorChallengeExpiresIn int         `json:"two_factor_challenge_expires_in,omitempty"`
}

type TwoFactorLoginParam struct {
	ChallengeToken string `json:"challenge_token"`
	Code           string `json:"code"`
}

type TwoFactorSetupParam struct {
	Password string `json:"password"`
}

type TwoFactorConfirmParam struct {
	Code string `json:"code"`
}

type TwoFactorDisableParam struct {
	Password string `json:"password"`
	Code     string `json:"code"`
}

type TwoFactorStatus struct {
	Enabled bool `json:"enabled"`
}

type TwoFactorSetup struct {
	Secret           string `json:"secret"`
	ProvisioningURI  string `json:"provisioning_uri"`
	QRCodeImage      string `json:"qr_code_image"`
	ExpiresInSeconds int    `json:"expires_in_seconds"`
}
