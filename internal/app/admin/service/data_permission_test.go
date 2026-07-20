package service_test

import (
	"context"
	"testing"
	"time"

	"github.com/yuWorm/fba-go-admin/internal/app/admin/model"
	"github.com/yuWorm/fba-go-admin/internal/app/admin/repo"
	"github.com/yuWorm/fba-go-admin/internal/app/admin/service"
	"github.com/yuWorm/fba-go/core/rbac"
)

func TestUserServiceAppliesDataScopeBeforePaginationAndDetailAccess(t *testing.T) {
	seed := scopedUserSeed(model.DataRule{
		ID:         1,
		Name:       "self",
		Model:      "user",
		Column:     "id",
		Operator:   0,
		Expression: 0,
		Value:      "${user_id}",
	})
	svc := service.NewUserService(repo.NewMemoryRepository(seed))
	actor := scopedActor()

	page, err := svc.ListForUser(context.Background(), repo.UserFilter{}, 1, 20, "/users", actor)
	if err != nil {
		t.Fatalf("ListForUser() error = %v", err)
	}
	if page.Total != 1 || len(page.Items) != 1 || page.Items[0].ID != 1 {
		t.Fatalf("ListForUser() = total %d items %+v, want only user 1", page.Total, page.Items)
	}
	if _, err := svc.GetForUser(context.Background(), 2, actor); err == nil {
		t.Fatal("GetForUser(2) error = nil, want data-scope denial")
	}
}

func TestFilteringRoleWithoutApplicableRuleFailsClosed(t *testing.T) {
	seed := scopedUserSeed(model.DataRule{
		ID:         1,
		Name:       "department only",
		Model:      "dept",
		Column:     "id",
		Operator:   0,
		Expression: 0,
		Value:      "${dept_id}",
	})
	repository := repo.NewMemoryRepository(seed)
	userService := service.NewUserService(repository)
	deptService := service.NewDeptService(repository)
	actor := scopedActor()

	page, err := userService.ListForUser(context.Background(), repo.UserFilter{}, 1, 20, "/users", actor)
	if err != nil {
		t.Fatalf("ListForUser() error = %v", err)
	}
	if page.Total != 0 || len(page.Items) != 0 {
		t.Fatalf("ListForUser() = total %d items %+v, want fail-closed empty page", page.Total, page.Items)
	}
	if _, err := deptService.GetForUser(context.Background(), 2, actor); err == nil {
		t.Fatal("GetForUser(2) error = nil, want department scope denial")
	}
}

func scopedUserSeed(rule model.DataRule) model.Seed {
	created := time.Date(2026, time.January, 1, 0, 0, 0, 0, time.UTC)
	dept1, dept2 := 1, 2
	return model.Seed{
		Users: []model.User{
			{ID: 1, UUID: "user-1", Username: "one", Nickname: "One", DeptID: &dept1, Status: 1, JoinTime: created},
			{ID: 2, UUID: "user-2", Username: "two", Nickname: "Two", DeptID: &dept2, Status: 1, JoinTime: created},
		},
		Roles:      []model.Role{{ID: 10, Name: "scoped", Status: 1, IsFilterScopes: true}},
		Depts:      []model.Dept{{ID: 1, Name: "One", Status: 1}, {ID: 2, Name: "Two", Status: 1}},
		DataRules:  []model.DataRule{rule},
		DataScopes: []model.DataScope{{ID: 1, Name: "scope", Status: 1}},
		UserRoles:  map[int][]int{1: {10}},
		RoleScopes: map[int][]int{10: {1}},
		ScopeRules: map[int][]int{1: {1}},
	}
}

func scopedActor() *rbac.CurrentUser {
	deptID := int64(1)
	return &rbac.CurrentUser{
		ID:       1,
		Username: "one",
		DeptID:   &deptID,
		Roles: []rbac.Role{{
			ID:             10,
			Enabled:        true,
			IsFilterScopes: true,
		}},
	}
}
