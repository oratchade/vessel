//go:build integration

package v1_test

import (
	"context"
	"fmt"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"

	v1 "tounilab.com/vessel/db/v1"
)

// onEveryDatabase runs fn against each database of the matrix.
func onEveryDatabase(t *testing.T, fn func(t *testing.T, db v1.DB, driver string)) {
	t.Helper()
	for _, testDB := range fluentMatrixDatabases() {
		t.Run(testDB.name, func(t *testing.T) {
			db := connectFluentMatrixDB(t, testDB)
			t.Cleanup(func() { _ = db.Close() })
			fn(t, db, testDB.driver)
		})
	}
}

// fillTable creates table with the given column definitions and rows, written
// as SQL value lists, and drops it when the test ends.
func fillTable(t *testing.T, db v1.DB, table, columns string, rows ...string) {
	t.Helper()
	ctx := context.Background()
	_, _ = db.Exec(ctx, "DROP TABLE IF EXISTS "+table)
	_, err := db.Exec(ctx, "CREATE TABLE "+table+" ("+columns+")")
	require.NoError(t, err)
	t.Cleanup(func() { _, _ = db.Exec(context.Background(), "DROP TABLE "+table) })
	if len(rows) > 0 {
		_, err = db.Exec(ctx, "INSERT INTO "+table+" VALUES "+strings.Join(rows, ", "))
		require.NoError(t, err)
	}
}

// read runs q and returns each row as "a|b|c", with NULL for a missing value.
func read(t *testing.T, q *v1.SelectBuilder, columns ...string) []string {
	t.Helper()
	rows, err := q.Get(context.Background())
	require.NoError(t, err)
	return flatten(rows, columns...)
}

func flatten(rows []map[string]any, columns ...string) []string {
	out := make([]string, len(rows))
	for i, row := range rows {
		cells := make([]string, len(columns))
		for j, column := range columns {
			switch value := row[column].(type) {
			case nil:
				cells[j] = "NULL"
			case []byte:
				cells[j] = string(value)
			default:
				cells[j] = fmt.Sprint(value)
			}
		}
		out[i] = strings.Join(cells, "|")
	}
	return out
}
