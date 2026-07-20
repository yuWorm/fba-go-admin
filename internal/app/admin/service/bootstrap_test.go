package service_test

import (
	"context"
	"testing"

	"github.com/yuWorm/fba-go-admin/internal/app/admin/dto"
	"github.com/yuWorm/fba-go-admin/internal/app/admin/repo"
	"github.com/yuWorm/fba-go-admin/internal/app/admin/service"
)

func TestBootstrapAdminRequiresStrongPasswordAndActivatesExactlyOnce(t *testing.T) {
	ctx := context.Background()
	repository := repo.NewMemoryRepository(repo.SeedData())

	if err := service.BootstrapAdmin(ctx, repository, "admin", "Short1!"); err == nil {
		t.Fatal("BootstrapAdmin() error = nil for a short password")
	}
	user, err := repository.GetUserByUsername(ctx, "admin")
	if err != nil {
		t.Fatalf("GetUserByUsername() error = %v", err)
	}
	if user.Status != 0 || user.Password != "!" {
		t.Fatalf("bootstrap user changed after rejected password: status=%d password=%q", user.Status, user.Password)
	}

	const password = "StrongBootstrap123!"
	if err := service.BootstrapAdmin(ctx, repository, "admin", password); err != nil {
		t.Fatalf("BootstrapAdmin() error = %v", err)
	}
	if err := service.BootstrapAdmin(ctx, repository, "admin", "AnotherStrong123!"); err == nil {
		t.Fatal("second BootstrapAdmin() error = nil")
	}

	authService := service.NewAuthServiceWithOptions(repository, service.AuthServiceOptions{
		Auth: testAuthOptions(),
		ConfigProvider: service.StaticAdminConfigProvider{
			Login: service.LoginConfig{CaptchaEnabled: false},
		},
	})
	if _, _, err := authService.Login(ctx, dto.AuthLoginParam{Username: "admin", Password: password}, service.RequestMetadata{}); err != nil {
		t.Fatalf("Login() after bootstrap error = %v", err)
	}
}
