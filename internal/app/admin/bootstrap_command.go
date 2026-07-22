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

type confirmedPasswordPrompt struct {
	name         string
	password     string
	confirmation string
}

var bootstrapPasswordPrompt = confirmedPasswordPrompt{
	name:         "bootstrap",
	password:     "Admin password: ",
	confirmation: "Confirm admin password: ",
}

var setPasswordPrompt = confirmedPasswordPrompt{
	name:         "new",
	password:     "New password: ",
	confirmation: "Confirm new password: ",
}

func readBootstrapPassword(input *os.File, output io.Writer) (string, error) {
	return readConfirmedPassword(input, output, bootstrapPasswordPrompt, term.ReadPassword)
}

func readSetPassword(input *os.File, output io.Writer) (string, error) {
	return readConfirmedPassword(input, output, setPasswordPrompt, term.ReadPassword)
}

func readConfirmedPassword(input *os.File, output io.Writer, prompts confirmedPasswordPrompt, readPassword terminalPasswordReader) (string, error) {
	// Terminals use no-echo reads, while redirected stdin accepts two lines for
	// secret-manager automation without exposing a password in process arguments.
	if term.IsTerminal(int(input.Fd())) {
		return readTerminalConfirmedPassword(input, output, prompts, readPassword)
	}

	scanner := bufio.NewScanner(input)
	scanner.Buffer(make([]byte, 128), 4096)
	if !scanner.Scan() {
		return "", fmt.Errorf("%s password is required on stdin", prompts.name)
	}
	password := scanner.Text()
	if !scanner.Scan() {
		return "", fmt.Errorf("%s password confirmation is required on stdin", prompts.name)
	}
	if err := scanner.Err(); err != nil {
		return "", fmt.Errorf("read %s password: %w", prompts.name, err)
	}
	if password != scanner.Text() {
		return "", fmt.Errorf("%s password confirmation does not match", prompts.name)
	}
	return password, nil
}

type terminalPasswordReader func(fd int) ([]byte, error)

func readTerminalBootstrapPassword(input *os.File, output io.Writer, readPassword terminalPasswordReader) (string, error) {
	return readTerminalConfirmedPassword(input, output, bootstrapPasswordPrompt, readPassword)
}

func readTerminalConfirmedPassword(input *os.File, output io.Writer, prompts confirmedPasswordPrompt, readPassword terminalPasswordReader) (string, error) {
	password, err := promptPassword(input, output, prompts.name, prompts.password, readPassword)
	if err != nil {
		return "", err
	}
	confirmation, err := promptPassword(input, output, prompts.name, prompts.confirmation, readPassword)
	if err != nil {
		return "", err
	}
	if password != confirmation {
		return "", fmt.Errorf("%s password confirmation does not match", prompts.name)
	}
	return password, nil
}

func promptPassword(input *os.File, output io.Writer, name string, prompt string, readPassword terminalPasswordReader) (string, error) {
	if _, err := fmt.Fprint(output, prompt); err != nil {
		return "", fmt.Errorf("write %s password prompt: %w", name, err)
	}
	password, readErr := readPassword(int(input.Fd()))
	if _, err := fmt.Fprintln(output); readErr == nil && err != nil {
		return "", fmt.Errorf("finish %s password prompt: %w", name, err)
	}
	if readErr != nil {
		return "", fmt.Errorf("read %s password: %w", name, readErr)
	}
	return string(password), nil
}
