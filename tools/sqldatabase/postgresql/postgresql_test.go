package postgresql

import (
	"context"
	"database/sql"
	"database/sql/driver"
	"errors"
	"io"
	"sync/atomic"
	"testing"

	"github.com/stretchr/testify/require"
)

func TestQueryIterationErrors(t *testing.T) {
	t.Parallel()

	errMidStream := errors.New("connection reset mid-stream")

	tests := []struct {
		name        string
		rows        [][]driver.Value
		nextErr     error
		wantCols    []string
		wantResults [][]string
		wantErr     error
	}{
		{
			name:    "iteration error after first row",
			rows:    [][]driver.Value{{"1", "alpha"}},
			nextErr: errMidStream,
			wantErr: errMidStream,
		},
		{
			name:    "iteration error on first row",
			nextErr: errMidStream,
			wantErr: errMidStream,
		},
		{
			name:    "context canceled during iteration",
			rows:    [][]driver.Value{{"1", "alpha"}},
			nextErr: context.Canceled,
			wantErr: context.Canceled,
		},
		{
			name:        "success with nullable value",
			rows:        [][]driver.Value{{"1", "alpha"}, {"2", nil}},
			wantCols:    []string{"id", "name"},
			wantResults: [][]string{{"1", "alpha"}, {"2", ""}},
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			stub := &stubRows{
				cols:    []string{"id", "name"},
				rows:    tc.rows,
				nextErr: tc.nextErr,
			}
			db := sql.OpenDB(&stubConnector{rows: stub})
			t.Cleanup(func() {
				_ = db.Close()
			})

			engine := PostgreSQL{db: db}
			cols, results, err := engine.Query(context.Background(), "SELECT id, name FROM items")
			if tc.wantErr != nil {
				require.ErrorIs(t, err, tc.wantErr)
				require.Nil(t, cols)
				require.Nil(t, results)
			} else {
				require.NoError(t, err)
				require.Equal(t, tc.wantCols, cols)
				require.Equal(t, tc.wantResults, results)
			}
			require.True(t, stub.closed.Load(), "rows must be closed")
		})
	}
}

type stubConnector struct {
	rows *stubRows
}

func (c *stubConnector) Connect(context.Context) (driver.Conn, error) {
	return &stubConn{rows: c.rows}, nil
}

func (c *stubConnector) Driver() driver.Driver { return nil }

type stubConn struct {
	rows *stubRows
}

func (c *stubConn) Prepare(string) (driver.Stmt, error) { return nil, errors.New("unsupported") }
func (c *stubConn) Close() error                        { return nil }
func (c *stubConn) Begin() (driver.Tx, error)           { return nil, errors.New("unsupported") }

func (c *stubConn) QueryContext(context.Context, string, []driver.NamedValue) (driver.Rows, error) {
	return c.rows, nil
}

type stubRows struct {
	cols    []string
	rows    [][]driver.Value
	idx     int
	nextErr error
	closed  atomic.Bool
}

func (r *stubRows) Columns() []string { return r.cols }

func (r *stubRows) Close() error {
	r.closed.Store(true)
	return nil
}

func (r *stubRows) Next(dest []driver.Value) error {
	if r.idx < len(r.rows) {
		copy(dest, r.rows[r.idx])
		r.idx++
		return nil
	}
	if r.nextErr != nil {
		return r.nextErr
	}
	return io.EOF
}
