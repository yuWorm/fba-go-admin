package admin

import (
	"bufio"
	"context"
	"fmt"
	"io"
	"os"
	"strings"

	"github.com/yuWorm/fba-go-admin/internal/app/admin/repo"
	"github.com/yuWorm/fba-go-admin/internal/app/admin/service"
	"github.com/yuWorm/fba-go/core/command"
	"golang.org/x/term"
)

func bootstrapAdminCommand(repository repo.Repository, configuredPassword string) command.Command {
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
			password := configuredPassword
			if password == "" {
				var err error
				password, err = readBootstrapPassword(os.Stdin, runtime.Output())
				if err != nil {
					return err
				}
			}
			if err := service.BootstrapAdmin(ctx, repository, username, password); err != nil {
				return err
			}
			_, err := fmt.Fprintf(runtime.Output(), "administrator %s activated; remove ADMIN_BOOTSTRAP_PASSWORD before starting the server\n", username)
			return err
		},
	}
}

func readBootstrapPassword(input *os.File, output io.Writer) (string, error) {
	// Terminals use no-echo reads for operator convenience without exposing the
	// password. Redirected stdin remains supported for secret-manager automation.
	if term.IsTerminal(int(input.Fd())) {
		return readTerminalBootstrapPassword(input, output, term.ReadPassword)
	}

	scanner := bufio.NewScanner(input)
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

type terminalPasswordReader func(fd int) ([]byte, error)

func readTerminalBootstrapPassword(input *os.File, output io.Writer, readPassword terminalPasswordReader) (string, error) {
	password, err := promptBootstrapPassword(input, output, "Admin password: ", readPassword)
	if err != nil {
		return "", err
	}
	confirmation, err := promptBootstrapPassword(input, output, "Confirm admin password: ", readPassword)
	if err != nil {
		return "", err
	}
	if password != confirmation {
		return "", fmt.Errorf("bootstrap password confirmation does not match")
	}
	return password, nil
}

func promptBootstrapPassword(input *os.File, output io.Writer, prompt string, readPassword terminalPasswordReader) (string, error) {
	if _, err := fmt.Fprint(output, prompt); err != nil {
		return "", fmt.Errorf("write bootstrap password prompt: %w", err)
	}
	password, readErr := readPassword(int(input.Fd()))
	if _, err := fmt.Fprintln(output); readErr == nil && err != nil {
		return "", fmt.Errorf("finish bootstrap password prompt: %w", err)
	}
	if readErr != nil {
		return "", fmt.Errorf("read bootstrap password: %w", readErr)
	}
	return string(password), nil
}
