package service

import (
	"context"
	"fmt"
	"strconv"
	"strings"
	"time"

	"github.com/yuWorm/fba-go-admin/internal/app/admin/model"
	"github.com/yuWorm/fba-go-admin/internal/app/admin/repo"
	"github.com/yuWorm/fba-go/core/rbac"
)

// dataRulesForUser resolves the union of enabled scopes attached to filtering
// roles. A single enabled role that opts out of scope filtering grants
// unrestricted data access, matching the role contract used by the Python app.
func dataRulesForUser(ctx context.Context, repository repo.Repository, user *rbac.CurrentUser) ([]model.DataRule, bool, error) {
	if user == nil {
		return nil, false, nil
	}
	if user.IsSuperAdmin {
		return nil, true, nil
	}

	hasFilteringRole := false
	rules := make([]model.DataRule, 0)
	for _, role := range user.Roles {
		if !role.Enabled {
			continue
		}
		if !role.IsFilterScopes {
			return nil, true, nil
		}
		hasFilteringRole = true
		scopes, err := repository.RoleScopes(ctx, int(role.ID))
		if err != nil {
			return nil, false, err
		}
		for _, scope := range scopes {
			if scope.Status != 1 {
				continue
			}
			_, scopeRules, err := repository.DataScopeRules(ctx, scope.ID)
			if err != nil {
				return nil, false, err
			}
			rules = append(rules, scopeRules...)
		}
	}
	if !hasFilteringRole {
		return nil, false, nil
	}
	return rules, false, nil
}

func userDataPredicates(ctx context.Context, repository repo.Repository, user *rbac.CurrentUser) ([]repo.DataPredicate, bool, error) {
	rules, unrestricted, err := dataRulesForUser(ctx, repository, user)
	if err != nil || unrestricted {
		return nil, unrestricted, err
	}

	predicates := make([]repo.DataPredicate, 0, len(rules))
	now := time.Now()
	for _, rule := range rules {
		if rule.Model != "user" && rule.Model != "__ALL__" {
			continue
		}
		column := userPredicateColumn(rule.Column)
		if column == "" {
			return nil, false, fmt.Errorf("unsupported user data-scope column %q", rule.Column)
		}
		if rule.Expression < 0 || rule.Expression > 7 {
			return nil, false, fmt.Errorf("unsupported user data-scope expression %d", rule.Expression)
		}
		rawValues := []string{strings.TrimSpace(rule.Value)}
		if rule.Expression == 6 || rule.Expression == 7 {
			rawValues = strings.Split(rule.Value, ",")
		}
		values := make([]any, 0, len(rawValues))
		for _, raw := range rawValues {
			value, err := resolveUserPredicateValue(column, strings.TrimSpace(raw), user, now)
			if err != nil {
				return nil, false, err
			}
			values = append(values, value)
		}
		predicates = append(predicates, repo.DataPredicate{
			Column:     column,
			Expression: rule.Expression,
			Operator:   rule.Operator,
			Values:     values,
		})
	}
	// Filtering roles with no applicable predicate are denied rather than
	// silently widened to all rows after a typo or stale model definition.
	return predicates, false, nil
}

func userPredicateColumn(column string) string {
	switch column {
	case "__dept_id__":
		return "dept_id"
	case "id", "uuid", "dept_id", "username", "nickname", "status", "is_superuser", "is_staff", "is_multi_login", "join_time", "last_login_time":
		return column
	default:
		return ""
	}
}

func resolveUserPredicateValue(column string, raw string, user *rbac.CurrentUser, now time.Time) (any, error) {
	switch raw {
	case "${user_id}", "{{ user_id }}":
		return int(user.ID), nil
	case "${dept_id}", "{{ dept_id }}":
		if user.DeptID == nil {
			return nil, nil
		}
		return int(*user.DeptID), nil
	case "${now}", "{{ now }}":
		return now, nil
	}

	switch column {
	case "id", "dept_id", "status":
		value, err := strconv.Atoi(raw)
		if err != nil {
			return nil, fmt.Errorf("invalid numeric user data-scope value %q: %w", raw, err)
		}
		return value, nil
	case "is_superuser", "is_staff", "is_multi_login":
		value, err := strconv.ParseBool(raw)
		if err != nil {
			return nil, fmt.Errorf("invalid boolean user data-scope value %q: %w", raw, err)
		}
		return value, nil
	case "join_time", "last_login_time":
		value, err := time.Parse(time.RFC3339, raw)
		if err != nil {
			return nil, fmt.Errorf("invalid time user data-scope value %q: %w", raw, err)
		}
		return value, nil
	default:
		return raw, nil
	}
}
