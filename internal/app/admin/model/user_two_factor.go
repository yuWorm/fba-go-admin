package model

import "time"

// UserTwoFactor stores only encrypted TOTP material. Challenge hashes are
// single-use login capabilities and are never persisted in plaintext.
type UserTwoFactor struct {
	UserID             int        `gorm:"column:user_id;primaryKey;autoIncrement:false"`
	SecretCiphertext   string     `gorm:"column:secret_ciphertext;size:1024;not null"`
	Enabled            bool       `gorm:"column:enabled;index;not null"`
	LastUsedStep       int64      `gorm:"column:last_used_step;not null;default:-1"`
	SetupExpiresAt     *time.Time `gorm:"column:setup_expires_at;index"`
	ChallengeHash      *string    `gorm:"column:challenge_hash;size:64;uniqueIndex"`
	ChallengeExpiresAt *time.Time `gorm:"column:challenge_expires_at;index"`
	ChallengeAttempts  int        `gorm:"column:challenge_attempts;not null;default:0"`
	CreatedTime        time.Time  `gorm:"column:created_time;autoCreateTime"`
	UpdatedTime        time.Time  `gorm:"column:updated_time;autoUpdateTime"`
}

func (UserTwoFactor) TableName() string {
	return "sys_user_two_factor"
}
