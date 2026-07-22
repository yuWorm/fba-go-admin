package admin

import (
	"bytes"
	"context"
	"io"
	"os"
	"strings"
	"testing"

	"github.com/yuWorm/fba-go-admin/internal/app/admin/repo"
	coreauth "github.com/yuWorm/fba-go/core/auth"
	"github.com/yuWorm/fba-go/core/config"
	"github.com/yuWorm/fba-go/core/di"
)

func TestBootstrapAdminCommandUsesConfiguredPassword(t *testing.T) {
	const password = "Admin@Local2026!"
	repository := repo.NewMemoryRepository(repo.SeedData())
	runtime := &bootstrapCommandTestRuntime{}

	if err := bootstrapAdminCommand(repository, password).Run(context.Background(), runtime, nil); err != nil {
		t.Fatalf("bootstrap command error = %v", err)
	}
	user, err := repository.GetUserByUsername(context.Background(), "admin")
	if err != nil {
		t.Fatalf("GetUserByUsername(admin) error = %v", err)
	}
	if user.Status != 1 {
		t.Fatalf("admin status = %d, want active", user.Status)
	}
	if !coreauth.NewPasswordService(4).Verify(user.Password, password) {
		t.Fatal("configured bootstrap password was not stored")
	}
	if !strings.Contains(runtime.output.String(), "administrator admin activated") {
		t.Fatalf("command output = %q", runtime.output.String())
	}
}

func TestReadTerminalBootstrapPasswordPromptsAndConfirmsWithoutEcho(t *testing.T) {
	input, err := os.CreateTemp(t.TempDir(), "terminal-input")
	if err != nil {
		t.Fatalf("CreateTemp() error = %v", err)
	}
	defer input.Close()

	const password = "Prompt@Local2026!"
	answers := [][]byte{[]byte(password), []byte(password)}
	readPassword := func(int) ([]byte, error) {
		answer := answers[0]
		answers = answers[1:]
		return answer, nil
	}
	var output bytes.Buffer
	got, err := readTerminalBootstrapPassword(input, &output, readPassword)
	if err != nil {
		t.Fatalf("readTerminalBootstrapPassword() error = %v", err)
	}
	if got != password {
		t.Fatalf("password = %q, want configured input", got)
	}
	if want := "Admin password: \nConfirm admin password: \n"; output.String() != want {
		t.Fatalf("prompt output = %q, want %q", output.String(), want)
	}
	if strings.Contains(output.String(), password) {
		t.Fatal("terminal output echoed the password")
	}
}

func TestReadTerminalBootstrapPasswordRejectsMismatchedConfirmation(t *testing.T) {
	input, err := os.CreateTemp(t.TempDir(), "terminal-input")
	if err != nil {
		t.Fatalf("CreateTemp() error = %v", err)
	}
	defer input.Close()

	answers := [][]byte{[]byte("Prompt@Local2026!"), []byte("Different@Local2026!")}
	readPassword := func(int) ([]byte, error) {
		answer := answers[0]
		answers = answers[1:]
		return answer, nil
	}
	_, err = readTerminalBootstrapPassword(input, io.Discard, readPassword)
	if err == nil || !strings.Contains(err.Error(), "confirmation does not match") {
		t.Fatalf("mismatched confirmation error = %v", err)
	}
}

type bootstrapCommandTestRuntime struct {
	output bytes.Buffer
}

func (*bootstrapCommandTestRuntime) Container() *di.Container { return nil }
func (*bootstrapCommandTestRuntime) Config() config.Options   { return config.Options{} }
func (r *bootstrapCommandTestRuntime) Output() io.Writer      { return &r.output }
func (*bootstrapCommandTestRuntime) ErrorOutput() io.Writer   { return io.Discard }
