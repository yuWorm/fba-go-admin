package service

import (
	"context"
	"fmt"
	"strings"
	"time"

	"github.com/yuWorm/fba-go-admin/internal/app/admin/repo"
)

// BootstrapAdmin activates a deliberately disabled bootstrap superuser exactly
// once. Requiring the sentinel password prevents this path from resetting an
// administrator that has already been provisioned.
func BootstrapAdmin(ctx context.Context, repository repo.Repository, username string, password string) error {
	if repository == nil {
		return fmt.Errorf("admin repository is required")
	}
	username = strings.TrimSpace(username)
	if username == "" {
		username = "admin"
	}
	user, err := repository.GetUserByUsername(ctx, username)
	if err != nil {
		return fmt.Errorf("load bootstrap administrator: %w", err)
	}
	if !user.IsSuperuser || user.Status != 0 || user.Password != "!" {
		return fmt.Errorf("administrator %q is not awaiting bootstrap", username)
	}
	bootstrapPolicy := defaultUserSecurityConfig()
	bootstrapPolicy.MinLength = 12
	bootstrapPolicy.RequireSpecialChar = true
	if err := validateNewPassword(ctx, repository, user.ID, password, bootstrapPolicy); err != nil {
		return err
	}
	passwordHash, err := hashPassword(password)
	if err != nil {
		return fmt.Errorf("hash bootstrap password: %w", err)
	}
	if err := repository.ActivateBootstrapAdmin(ctx, user.ID, passwordHash, time.Now()); err != nil {
		return fmt.Errorf("activate bootstrap administrator: %w", err)
	}
	return nil
}
