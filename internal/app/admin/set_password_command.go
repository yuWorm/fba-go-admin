package admin

import (
	"context"
	"errors"
	"fmt"
	"os"
	"strings"

	"github.com/yuWorm/fba-go-admin/internal/app/admin/repo"
	"github.com/yuWorm/fba-go-admin/internal/app/admin/service"
	"github.com/yuWorm/fba-go/core/command"
)

func setAdminPasswordCommand(repository repo.Repository, configProvider service.AdminConfigProvider, input *os.File) command.Command {
	users := service.NewUserServiceWithOptions(repository, service.UserServiceOptions{
		ConfigProvider: configProvider,
	})
	return command.Command{
		Use:   "admin set-password",
		Short: "Set a user password and revoke active sessions",
		Long: "Set a user password after validating the configured password policy. " +
			"The optional username defaults to admin. The password is read twice from the terminal or redirected stdin " +
			"and is never accepted as a command argument.",
		Run: func(ctx context.Context, runtime command.Runtime, args []string) error {
			if len(args) > 1 {
				return fmt.Errorf("usage: admin set-password [username]")
			}
			username := "admin"
			if len(args) == 1 && strings.TrimSpace(args[0]) != "" {
				username = strings.TrimSpace(args[0])
			}
			if repository == nil {
				return fmt.Errorf("admin repository is required")
			}
			user, err := repository.GetUserByUsername(ctx, username)
			if err != nil {
				if errors.Is(err, repo.ErrNotFound) {
					return fmt.Errorf("user %q does not exist", username)
				}
				return fmt.Errorf("load user %q: %w", username, err)
			}
			if input == nil {
				return fmt.Errorf("password input is required")
			}
			password, err := readSetPassword(input, runtime.Output())
			if err != nil {
				return err
			}
			// Keep CLI resets on the same policy, password-history, and session
			// revocation path as privileged API resets.
			if err := users.ResetPassword(ctx, user.ID, password); err != nil {
				return fmt.Errorf("set password for user %q: %w", username, err)
			}
			_, err = fmt.Fprintf(runtime.Output(), "password updated for user %s; active sessions revoked\n", username)
			return err
		},
	}
}
