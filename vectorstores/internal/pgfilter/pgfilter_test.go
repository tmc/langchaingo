package pgfilter

import (
	"encoding/json"
	"fmt"
	"maps"
	"math"
	"testing"

	"github.com/stretchr/testify/require"
)

func TestWhere(t *testing.T) {
	t.Parallel()
	columns := []string{"area", `owner"name`}
	for _, tt := range []struct {
		name   string
		filter any
		want   string
		args   []any
	}{
		{"nil", nil, "", []any{2}},
		{"typed nil", map[string]any(nil), "", []any{2}},
		{"empty map", map[string]any{}, "", []any{2}},
		{"empty string", "", "", []any{2}},
		{"blank", " \n\t", "", []any{2}},
		{"trusted SQL", ` "area" > 1500 `, `WHERE  "area" > 1500 `, []any{2}},
		{
			"mixed", map[string]any{"kind": "city", "area": 1800},
			`WHERE "area" = $2 AND ("props"::jsonb -> $3::text) = $4::jsonb`,
			[]any{2, 1800, "kind", json.RawMessage(`"city"`)},
		},
		{
			"literal keys", map[string]any{"zone.name": true, "owner's city": "O'Fallon", "Area": 7},
			`WHERE ("props"::jsonb -> $2::text) = $3::jsonb AND ("props"::jsonb -> $4::text) = $5::jsonb AND ("props"::jsonb -> $6::text) = $7::jsonb`,
			[]any{2, "Area", json.RawMessage("7"), "owner's city", json.RawMessage(`"O'Fallon"`), "zone.name", json.RawMessage("true")},
		},
		{
			"quoted column", map[string]any{`owner"name`: "O'Brien"},
			`WHERE "owner""name" = $2`, []any{2, "O'Brien"},
		},
	} {
		t.Run(tt.name, func(t *testing.T) {
			filter, _ := tt.filter.(map[string]any)
			before := maps.Clone(filter)
			where, args, err := Where(tt.filter, columns, "props", 2)
			require.NoError(t, err)
			require.Equal(t, tt.want, where)
			require.Equal(t, tt.args, args)
			require.Equal(t, before, filter)
		})
	}
}

func TestScalarValues(t *testing.T) {
	t.Parallel()
	for _, value := range []any{
		"7", false, int(-1), int8(-2), int16(-3), int32(-4), int64(math.MinInt64),
		uint(0), uint8(1), uint16(2), uint32(3), uint64(math.MaxUint64), float32(1.5), 2.75,
	} {
		t.Run(fmt.Sprintf("%T", value), func(t *testing.T) {
			filter := map[string]any{"value": value}
			where, args, err := Where(filter, []string{"value"}, "", 4)
			require.NoError(t, err)
			require.Equal(t, `WHERE "value" = $2`, where)
			require.Equal(t, []any{4, value}, args)

			where, args, err = Where(filter, nil, `my"data`, 4)
			require.NoError(t, err)
			require.Equal(t, `WHERE ("my""data"::jsonb -> $2::text) = $3::jsonb`, where)
			data, err := json.Marshal(value)
			require.NoError(t, err)
			require.Equal(t, []any{4, "value", json.RawMessage(data)}, args)
		})
	}
}

func TestInvalidFilters(t *testing.T) {
	t.Parallel()
	for _, filter := range []any{map[string]string{}, []string{}, 4, true} {
		_, _, err := Where(filter, nil, "props", 2)
		require.ErrorContains(t, err, fmt.Sprintf("%T", filter))
	}
	for _, value := range []any{
		nil, []int{1}, map[string]any{}, []byte("7"), struct{}{}, complex(1, 2),
		math.NaN(), math.Inf(1), math.Inf(-1), float32(math.NaN()), float32(math.Inf(1)),
	} {
		for _, key := range []string{"area", "kind"} {
			_, _, err := Where(map[string]any{key: value}, []string{"area"}, "props", 2)
			require.ErrorContains(t, err, key)
			require.ErrorContains(t, err, fmt.Sprintf("%T", value))
		}
	}
	_, _, err := Where(map[string]any{"area": 1200, "kind": "city"}, []string{"area"}, "", 2)
	require.ErrorContains(t, err, "kind")
}

func TestMetadata(t *testing.T) {
	t.Parallel()
	require.Equal(t, `'{}'::text`, Metadata(""))
	require.Equal(t, `COALESCE("my""data"::text, '{}')`, Metadata(`my"data`))
}
