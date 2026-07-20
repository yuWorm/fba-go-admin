package repo

import (
	"fmt"
	"strconv"
	"strings"
	"time"

	"github.com/yuWorm/fba-go-admin/internal/app/admin/model"
)

func userDataPredicateClause(predicates []DataPredicate) (string, []any) {
	andClauses := make([]string, 0, len(predicates))
	orClauses := make([]string, 0, len(predicates))
	andArgs := make([]any, 0, len(predicates))
	orArgs := make([]any, 0, len(predicates))
	for _, predicate := range predicates {
		clause, values, ok := sqlDataPredicate(predicate)
		if !ok {
			// Invalid or empty predicates never widen access.
			clause = "1 = 0"
			values = nil
		}
		if predicate.Operator == 1 {
			orClauses = append(orClauses, clause)
			orArgs = append(orArgs, values...)
		} else {
			andClauses = append(andClauses, clause)
			andArgs = append(andArgs, values...)
		}
	}

	branches := make([]string, 0, len(orClauses)+1)
	if len(andClauses) > 0 {
		branches = append(branches, "("+strings.Join(andClauses, " AND ")+")")
	}
	branches = append(branches, orClauses...)
	if len(branches) == 0 {
		return "1 = 0", nil
	}
	return "(" + strings.Join(branches, " OR ") + ")", append(andArgs, orArgs...)
}

func sqlDataPredicate(predicate DataPredicate) (string, []any, bool) {
	column := userDataColumn(predicate.Column)
	if column == "" || len(predicate.Values) == 0 {
		return "", nil, false
	}
	value := predicate.Values[0]
	switch predicate.Expression {
	case 0:
		if value == nil {
			return column + " IS NULL", nil, true
		}
		return column + " = ?", []any{value}, true
	case 1:
		if value == nil {
			return column + " IS NOT NULL", nil, true
		}
		return column + " <> ?", []any{value}, true
	case 2:
		return column + " > ?", []any{value}, true
	case 3:
		return column + " >= ?", []any{value}, true
	case 4:
		return column + " < ?", []any{value}, true
	case 5:
		return column + " <= ?", []any{value}, true
	case 6:
		return column + " IN ?", []any{predicate.Values}, true
	case 7:
		return column + " NOT IN ?", []any{predicate.Values}, true
	default:
		return "", nil, false
	}
}

func MatchesUserDataPredicates(item model.User, predicates []DataPredicate) bool {
	andMatched := false
	andOK := true
	for _, predicate := range predicates {
		matched := matchesUserDataPredicate(item, predicate)
		if predicate.Operator == 1 {
			if matched {
				return true
			}
			continue
		}
		andMatched = true
		andOK = andOK && matched
	}
	return andMatched && andOK
}

func matchesUserDataPredicate(item model.User, predicate DataPredicate) bool {
	left, ok := userDataValue(item, predicate.Column)
	if !ok || len(predicate.Values) == 0 {
		return false
	}
	compare := func(right any) int { return compareDataValues(left, right) }
	switch predicate.Expression {
	case 0:
		return compare(predicate.Values[0]) == 0
	case 1:
		return compare(predicate.Values[0]) != 0
	case 2:
		return compare(predicate.Values[0]) > 0
	case 3:
		return compare(predicate.Values[0]) >= 0
	case 4:
		return compare(predicate.Values[0]) < 0
	case 5:
		return compare(predicate.Values[0]) <= 0
	case 6:
		for _, value := range predicate.Values {
			if compare(value) == 0 {
				return true
			}
		}
		return false
	case 7:
		for _, value := range predicate.Values {
			if compare(value) == 0 {
				return false
			}
		}
		return true
	default:
		return false
	}
}

func userDataColumn(column string) string {
	switch column {
	case "id", "uuid", "dept_id", "username", "nickname", "status", "is_superuser", "is_staff", "is_multi_login", "join_time", "last_login_time":
		return column
	default:
		return ""
	}
}

func userDataValue(item model.User, column string) (any, bool) {
	switch userDataColumn(column) {
	case "id":
		return item.ID, true
	case "uuid":
		return item.UUID, true
	case "dept_id":
		if item.DeptID == nil {
			return nil, true
		}
		return *item.DeptID, true
	case "username":
		return item.Username, true
	case "nickname":
		return item.Nickname, true
	case "status":
		return item.Status, true
	case "is_superuser":
		return item.IsSuperuser, true
	case "is_staff":
		return item.IsStaff, true
	case "is_multi_login":
		return item.IsMultiLogin, true
	case "join_time":
		return item.JoinTime, true
	case "last_login_time":
		if item.LastLoginTime == nil {
			return nil, true
		}
		return *item.LastLoginTime, true
	default:
		return nil, false
	}
}

func compareDataValues(left any, right any) int {
	if left == nil || right == nil {
		switch {
		case left == nil && right == nil:
			return 0
		case left == nil:
			return -1
		default:
			return 1
		}
	}
	if leftTime, ok := left.(time.Time); ok {
		rightTime, rightOK := right.(time.Time)
		if !rightOK {
			return strings.Compare(leftTime.Format(time.RFC3339Nano), fmt.Sprint(right))
		}
		switch {
		case leftTime.Before(rightTime):
			return -1
		case leftTime.After(rightTime):
			return 1
		default:
			return 0
		}
	}
	if leftNumber, ok := dataNumber(left); ok {
		if rightNumber, rightOK := dataNumber(right); rightOK {
			switch {
			case leftNumber < rightNumber:
				return -1
			case leftNumber > rightNumber:
				return 1
			default:
				return 0
			}
		}
	}
	return strings.Compare(fmt.Sprint(left), fmt.Sprint(right))
}

func dataNumber(value any) (float64, bool) {
	switch item := value.(type) {
	case int:
		return float64(item), true
	case int64:
		return float64(item), true
	case float64:
		return item, true
	case bool:
		if item {
			return 1, true
		}
		return 0, true
	case string:
		number, err := strconv.ParseFloat(item, 64)
		return number, err == nil
	default:
		return 0, false
	}
}
