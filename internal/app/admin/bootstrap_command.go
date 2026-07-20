package admin

import (
	"bufio"
	"context"
	"fmt"
	"os"
	"strings"

	"github.com/yuWorm/fba-go-admin/internal/app/admin/repo"
	"github.com/yuWorm/fba-go-admin/internal/app/admin/service"
	"github.com/yuWorm/fba-go/core/command"
)

func bootstrapAdminCommand(repository repo.Repository) command.Command {
	return command.Command{
		Use:   "admin bootstrap",
		Short: "Activate the disabled bootstrap administrator",
		Run: func(ctx context.Context, runtime command.Runtime, args []string) error {
			if len(args) > 1 {
				return fmt.Errorf("usage: admin bootstrap [username]")
			}
			username := "admin"
			if len(args) == 1 && strings.TrimSpace(args[0]) != "" {
				username = strings.TrimSpace(args[0])
			}
			password, err := readBootstrapPassword()
			if err != nil {
				return err
			}
			if err := service.BootstrapAdmin(ctx, repository, username, password); err != nil {
				return err
			}
			_, err = fmt.Fprintf(runtime.Output(), "administrator %s activated; remove bootstrap secret input before starting the server\n", username)
			return err
		},
	}
}

func readBootstrapPassword() (string, error) {
	info, err := os.Stdin.Stat()
	if err != nil {
		return "", fmt.Errorf("inspect bootstrap password input: %w", err)
	}
	// Refuse an interactive terminal because bufio would echo the password.
	// Operators should redirect a protected two-line secret file or pipe input
	// from a secret manager; the password never appears in process arguments.
	if info.Mode()&os.ModeCharDevice != 0 {
		return "", fmt.Errorf("bootstrap password and confirmation must be supplied as two lines on non-terminal stdin")
	}
	scanner := bufio.NewScanner(os.Stdin)
	scanner.Buffer(make([]byte, 128), 4096)
	if !scanner.Scan() {
		return "", fmt.Errorf("bootstrap password is required on stdin")
	}
	password := scanner.Text()
	if !scanner.Scan() {
		return "", fmt.Errorf("bootstrap password confirmation is required on stdin")
	}
	if err := scanner.Err(); err != nil {
		return "", fmt.Errorf("read bootstrap password: %w", err)
	}
	if password != scanner.Text() {
		return "", fmt.Errorf("bootstrap password confirmation does not match")
	}
	return password, nil
}
