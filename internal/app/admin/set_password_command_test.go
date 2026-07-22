package admin

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/yuWorm/fba-go-admin/internal/app/admin/model"
	"github.com/yuWorm/fba-go-admin/internal/app/admin/repo"
	"github.com/yuWorm/fba-go-admin/internal/app/admin/service"
	coreauth "github.com/yuWorm/fba-go/core/auth"
)

func TestSetAdminPasswordCommandUpdatesPasswordAndRevokesSessions(t *testing.T) {
	ctx := context.Background()
	repository := repo.NewMemoryRepository(repo.SeedData())
	const oldPassword = "OldAdmin@2026!"
	const newPassword = "NewAdmin@2027!"
	if err := service.BootstrapAdmin(ctx, repository, "admin", oldPassword); err != nil {
		t.Fatalf("BootstrapAdmin() error = %v", err)
	}
	if err := repository.UpsertSession(ctx, model.Session{
		ID:          1,
		SessionUUID: "active-session",
		Username:    "admin",
		ExpireTime:  time.Now().Add(time.Hour),
	}); err != nil {
		t.Fatalf("UpsertSession() error = %v", err)
	}

	input := passwordCommandInput(t, newPassword+"\n"+newPassword+"\n")
	runtime := &adminCommandTestRuntime{}
	command := setAdminPasswordCommand(repository, service.DefaultAdminConfigProvider{}, input)
	if err := command.Run(ctx, runtime, []string{"admin"}); err != nil {
		t.Fatalf("set-password command error = %v", err)
	}

	user, err := repository.GetUserByUsername(ctx, "admin")
	if err != nil {
		t.Fatalf("GetUserByUsername(admin) error = %v", err)
	}
	passwords := coreauth.NewPasswordService(4)
	if !passwords.Verify(user.Password, newPassword) {
		t.Fatal("new password was not stored")
	}
	if passwords.Verify(user.Password, oldPassword) {
		t.Fatal("old password still authenticates")
	}
	if _, err := repository.GetSession(ctx, user.ID, "active-session"); !errors.Is(err, repo.ErrNotFound) {
		t.Fatalf("GetSession(active-session) error = %v, want not found", err)
	}
	if !strings.Contains(runtime.output.String(), "password updated for user admin; active sessions revoked") {
		t.Fatalf("command output = %q", runtime.output.String())
	}
	if strings.Contains(runtime.output.String(), newPassword) {
		t.Fatal("command output exposed the password")
	}
}

func TestSetAdminPasswordCommandRejectsMismatchedConfirmation(t *testing.T) {
	ctx := context.Background()
	repository := repo.NewMemoryRepository(repo.SeedData())
	const oldPassword = "OldAdmin@2026!"
	if err := service.BootstrapAdmin(ctx, repository, "admin", oldPassword); err != nil {
		t.Fatalf("BootstrapAdmin() error = %v", err)
	}

	input := passwordCommandInput(t, "NewAdmin@2027!\nDifferent@2027!\n")
	command := setAdminPasswordCommand(repository, service.DefaultAdminConfigProvider{}, input)
	err := command.Run(ctx, &adminCommandTestRuntime{}, nil)
	if err == nil || !strings.Contains(err.Error(), "confirmation does not match") {
		t.Fatalf("mismatched confirmation error = %v", err)
	}

	user, err := repository.GetUserByUsername(ctx, "admin")
	if err != nil {
		t.Fatalf("GetUserByUsername(admin) error = %v", err)
	}
	if !coreauth.NewPasswordService(4).Verify(user.Password, oldPassword) {
		t.Fatal("mismatched confirmation changed the password")
	}
}

func TestSetAdminPasswordCommandRejectsUnknownUserBeforePrompt(t *testing.T) {
	repository := repo.NewMemoryRepository(repo.SeedData())
	command := setAdminPasswordCommand(repository, service.DefaultAdminConfigProvider{}, nil)
	err := command.Run(context.Background(), &adminCommandTestRuntime{}, []string{"missing"})
	if err == nil || !strings.Contains(err.Error(), `user "missing" does not exist`) {
		t.Fatalf("unknown user error = %v", err)
	}
}

func passwordCommandInput(t *testing.T, content string) *os.File {
	t.Helper()
	path := filepath.Join(t.TempDir(), "password-input")
	if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
		t.Fatalf("WriteFile(password input) error = %v", err)
	}
	input, err := os.Open(path)
	if err != nil {
		t.Fatalf("Open(password input) error = %v", err)
	}
	t.Cleanup(func() {
		_ = input.Close()
	})
	return input
}
