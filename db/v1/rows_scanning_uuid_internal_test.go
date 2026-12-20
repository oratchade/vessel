//go:build test

package v1

import (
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
