//go:build integration

package v1_test

import (
	"context"
	"database/sql"
	"fmt"
	"strings"
	"testing"

	"github.com/google/uuid"
	"github.com/stretchr/testify/require"

	v1 "tounilab.com/vessel/db/v1"
	cdt "tounilab.com/vessel/pkg/query/condition"
)

// roundTripUUID has distinct bytes in every group, so a byte-order mistake
// reads back as a different UUID.
const roundTripUUID = "6f9619ff-8b86-d011-b42d-00c04fc964ff"

// uuidColumnType is each database's UUID storage: native where it exists,
// canonical text elsewhere.
var uuidColumnType = map[string]string{
	"postgres":  "UUID",
	"sqlserver": "UNIQUEIDENTIFIER",
	"mysql":     "CHAR(36)",
	"sqlite":    "TEXT",
}

type uuidRow struct {
	ID       string         `db:"id"`
	Ptr      *string        `db:"ptr"`
	Null     sql.NullString `db:"nul"`
	Google   uuid.UUID      `db:"google"`
	Nullable uuid.NullUUID  `db:"nullable"`
}

// A UUID written through a string parameter reads back as the same canonical
// lowercase text into every destination, through ScanRowsTo and through a
// direct Scan, on every database.
func TestUUIDRoundTripAcrossDatabases(t *testing.T) {
	for _, testDB := range fluentMatrixDatabases() {
		t.Run(testDB.name, func(t *testing.T) {
			db := connectFluentMatrixDB(t, testDB)
			defer db.Close()
			ctx := context.Background()
			table := "vessel_uuid_roundtrip"
			typ := uuidColumnType[testDB.driver]

			_, _ = db.Exec(ctx, "DROP TABLE IF EXISTS "+table)
			_, err := db.Exec(ctx, fmt.Sprintf(
				"CREATE TABLE %s (id %s NOT NULL, ptr %s NULL, nul %s NULL, google %s NOT NULL, nullable %s NULL)",
				table, typ, typ, typ, typ, typ))
			require.NoError(t, err)
			t.Cleanup(func() { _, _ = db.Exec(context.Background(), "DROP TABLE "+table) })

			_, err = db.Insert(ctx, table, map[string]any{
				"id": roundTripUUID, "ptr": roundTripUUID, "nul": nil, "google": roundTripUUID, "nullable": nil,
			}, nil)
			require.NoError(t, err)

			rows, err := db.QueryRaw(ctx, "SELECT id, ptr, nul, google, nullable FROM "+table)
			require.NoError(t, err)
			got, err := v1.ScanRowsTo[uuidRow](ctx, rows)
			require.NoError(t, err)
			require.Len(t, got, 1)
			require.Equal(t, roundTripUUID, got[0].ID)
			require.NotNil(t, got[0].Ptr)
			require.Equal(t, roundTripUUID, *got[0].Ptr)
			require.False(t, got[0].Null.Valid)
			require.Equal(t, roundTripUUID, got[0].Google.String())
			require.False(t, got[0].Nullable.Valid)

			direct, err := db.QueryRaw(ctx, "SELECT id, google FROM "+table)
			require.NoError(t, err)
			require.True(t, direct.Next())
			var s string
			var g uuid.UUID
			require.NoError(t, direct.Scan(&s, &g))
			require.NoError(t, direct.Close()) // an open SQLite reader blocks the DELETE below
			require.Equal(t, roundTripUUID, s)
			require.Equal(t, roundTripUUID, g.String())

			// An uppercase id from a client finds the row stored in lowercase.
			found, err := v1.NewFluentDB(db).Select(table, "id").
				Where(cdt.Compare(cdt.Col("id"), "=", cdt.UUID(strings.ToUpper(roundTripUUID)))).
				Get(ctx)
			require.NoError(t, err)
			require.Len(t, found, 1)

			// The safe ways to write a UUID store the same value everywhere:
			// a uuid.UUID (bound as text by its Value method) and UUID(s).
			// Raw bytes are not among them: SQL Server stores 16 bytes in its
			// own order, so a []byte UUID would land as a different one.
			_, err = db.Exec(ctx, "DELETE FROM "+table)
			require.NoError(t, err)
			for _, id := range []any{uuid.MustParse(roundTripUUID), cdt.UUID(strings.ToUpper(roundTripUUID))} {
				_, err = db.Insert(ctx, table, map[string]any{"id": id, "google": id}, nil)
				require.NoError(t, err)
			}
			rows, err = db.QueryRaw(ctx, "SELECT id, google FROM "+table)
			require.NoError(t, err)
			written, err := v1.ScanRowsTo[uuidRow](ctx, rows)
			require.NoError(t, err)
			require.Len(t, written, 2)
			for _, w := range written {
				require.Equal(t, roundTripUUID, w.ID)
				require.Equal(t, roundTripUUID, w.Google.String())
			}
		})
	}
}
