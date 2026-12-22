//go:build test

package sqldialect

import (
	"testing"

	"github.com/stretchr/testify/require"

	"tounilab.com/vessel/pkg/query/condition"
	"tounilab.com/vessel/pkg/query/options"
)

type unknownDialect struct{ MySQLDialect }

func (unknownDialect) Name() string { return "unknown" }

func TestNullPlacementRefusesUnknownDialect(t *testing.T) {
	order := options.OrderBy{Expr: condition.Col("a"), Nulls: "FIRST"}
	_, _, err := orderKey(unknownDialect{}, order, "ASC", 1)
	require.ErrorIs(t, err, condition.ErrUnsupportedFeature)
}
