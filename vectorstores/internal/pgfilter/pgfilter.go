// Package pgfilter builds metadata filters for Cloud SQL and AlloyDB.
package pgfilter

import (
	"encoding/json"
	"fmt"
	"maps"
	"math"
	"slices"
	"strings"

	"github.com/jackc/pgx/v5"
)

// Where returns a WHERE clause and its arguments, reserving $1 for the limit.
// Configured columns take precedence over top-level keys in the JSON column.
func Where(filters any, columns []string, jsonColumn string, limit int) (string, []any, error) {
	args := []any{limit}
	switch f := filters.(type) {
	case nil:
		return "", args, nil
	case string:
		if strings.TrimSpace(f) == "" {
			return "", args, nil
		}
		// The legacy string form is a trusted SQL predicate.
		return "WHERE " + f, args, nil
	case map[string]any:
		if len(f) == 0 {
			return "", args, nil
		}
		var conditions []string
		for _, key := range slices.Sorted(maps.Keys(f)) {
			value := f[key]
			if !isScalar(value) {
				return "", nil, fmt.Errorf("unsupported filter value for %q: %T", key, value)
			}
			if i := slices.Index(columns, key); i >= 0 {
				column := pgx.Identifier{columns[i]}.Sanitize()
				conditions = append(conditions, fmt.Sprintf("%s = $%d", column, len(args)+1))
				args = append(args, value)
				continue
			}
			if jsonColumn == "" {
				return "", nil, fmt.Errorf("no metadata column for filter %q", key)
			}
			// Compare JSON values, so the number 7 and the string "7" differ.
			data, err := json.Marshal(value)
			if err != nil {
				return "", nil, fmt.Errorf("encode filter %q: %w", key, err)
			}
			column := pgx.Identifier{jsonColumn}.Sanitize()
			conditions = append(conditions, fmt.Sprintf("(%s::jsonb -> $%d::text) = $%d::jsonb", column, len(args)+1, len(args)+2))
			args = append(args, key, json.RawMessage(data))
		}
		return "WHERE " + strings.Join(conditions, " AND "), args, nil
	default:
		return "", nil, fmt.Errorf("unsupported filter type %T", filters)
	}
}

func isScalar(value any) bool {
	switch v := value.(type) {
	case string, bool, int, int8, int16, int32, int64, uint, uint8, uint16, uint32, uint64:
		return true
	case float32:
		return isScalar(float64(v))
	case float64:
		return !math.IsNaN(v) && !math.IsInf(v, 0)
	}
	return false
}

// Metadata returns the expression to scan as JSON, even without a JSON column.
func Metadata(column string) string {
	if column == "" {
		return "'{}'::text"
	}
	return "COALESCE(" + pgx.Identifier{column}.Sanitize() + "::text, '{}')"
}
