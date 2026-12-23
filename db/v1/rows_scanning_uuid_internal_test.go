//go:build test

package v1

import (
	"database/sql"
	"reflect"
	"testing"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgtype"
	"github.com/stretchr/testify/require"
)

// asymmetricUUID has distinct bytes in every group, so a byte-order mistake
// shows up as a different UUID rather than the same one.
const asymmetricUUID = "6f9619ff-8b86-d011-b42d-00c04fc964ff"

// pgx delivers a PostgreSQL uuid as [16]byte. A destination with its own
// Scan method receives the canonical text, as it would from a text column.
func TestScanPostgresUUIDIntoScanners(t *testing.T) {
	raw := [16]byte(uuid.MustParse(asymmetricUUID))

	var g uuid.UUID
	require.NoError(t, setFieldFromValue(reflect.ValueOf(&g).Elem(), raw))
	require.Equal(t, asymmetricUUID, g.String())

	var p pgtype.UUID
	require.NoError(t, setFieldFromValue(reflect.ValueOf(&p).Elem(), raw))
	require.True(t, p.Valid)
	require.Equal(t, raw, p.Bytes)

	var n uuid.NullUUID
	require.NoError(t, setFieldFromValue(reflect.ValueOf(&n).Elem(), raw))
	require.True(t, n.Valid)
	require.Equal(t, asymmetricUUID, n.UUID.String())

	// A uuid[] arrives as []any of [16]byte and converts element by element.
	var list []uuid.UUID
	require.NoError(t, setFieldFromValue(reflect.ValueOf(&list).Elem(), []any{raw}))
	require.Equal(t, []uuid.UUID{uuid.MustParse(asymmetricUUID)}, list)
}

// SQL Server's byte order for asymmetricUUID: the first three groups reversed.
var mssqlBytes = []byte{
	0xff, 0x19, 0x96, 0x6f, 0x86, 0x8b, 0x11, 0xd0,
	0xb4, 0x2d, 0x00, 0xc0, 0x4f, 0xc9, 0x64, 0xff,
}

// An MSSQL UNIQUEIDENTIFIER reaches every destination database/sql accepts
// as the same UUID a PostgreSQL uuid gives, and a NULL as database/sql would.
func TestMSSQLUUIDDestinations(t *testing.T) {
	want := uuid.MustParse(asymmetricUUID)

	var s string
	require.NoError(t, mssqlUUID{&s}.Scan(mssqlBytes))
	require.Equal(t, asymmetricUUID, s)

	var b []byte
	require.NoError(t, mssqlUUID{&b}.Scan(mssqlBytes))
	require.Equal(t, want[:], b)

	var a any
	require.NoError(t, mssqlUUID{&a}.Scan(mssqlBytes))
	require.Equal(t, [16]byte(want), a)

	var g uuid.UUID
	require.NoError(t, mssqlUUID{&g}.Scan(mssqlBytes))
	require.Equal(t, want, g)

	var ns sql.NullString
	require.NoError(t, mssqlUUID{&ns}.Scan(mssqlBytes))
	require.Equal(t, sql.NullString{String: asymmetricUUID, Valid: true}, ns)

	var ps *string
	require.NoError(t, mssqlUUID{&ps}.Scan(mssqlBytes))
	require.Equal(t, asymmetricUUID, *ps)

	// NULL: nil for pointers and interfaces, the Scanner's answer, an error
	// for a plain string, as database/sql gives.
	require.NoError(t, mssqlUUID{&ps}.Scan(nil))
	require.Nil(t, ps)
	a = "stale"
	require.NoError(t, mssqlUUID{&a}.Scan(nil))
	require.Nil(t, a)
	ns = sql.NullString{String: "stale", Valid: true}
	require.NoError(t, mssqlUUID{&ns}.Scan(nil))
	require.False(t, ns.Valid)
	require.ErrorContains(t, mssqlUUID{&s}.Scan(nil), "converting NULL to string is unsupported")
}

// A UUID read as [16]byte, from pgx or from an MSSQL UNIQUEIDENTIFIER, fills
// a []byte field with its 16 bytes in network order.
func TestScanUUIDIntoByteSliceField(t *testing.T) {
	want := uuid.MustParse(asymmetricUUID)
	var b []byte
	require.NoError(t, setFieldFromValue(reflect.ValueOf(&b).Elem(), [16]byte(want)))
	require.Equal(t, want[:], b)

	// The MSSQL path: the provider fills ScanRowsTo's *any, then the field.
	var cell any
	require.NoError(t, mssqlUUID{&cell}.Scan(mssqlBytes))
	b = nil
	require.NoError(t, setFieldFromValue(reflect.ValueOf(&b).Elem(), cell))
	require.Equal(t, want[:], b)
}

// Most rows hold several UUIDs, so reading one into a string allocates the
// string and nothing else.
func TestPostgresUUIDIntoStringIsCheap(t *testing.T) {
	raw := any([16]byte(uuid.MustParse(asymmetricUUID)))
	var id string
	field := reflect.ValueOf(&id).Elem()
	allocs := testing.AllocsPerRun(100, func() { _ = setFieldFromValue(field, raw) })
	require.Equal(t, asymmetricUUID, id)
	require.LessOrEqual(t, allocs, 1.0)
}
