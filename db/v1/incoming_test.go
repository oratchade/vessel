//go:build test

package v1_test

import (
	"testing"

	"github.com/stretchr/testify/assert"

	v1 "tounilab.com/vessel/db/v1"
	cdt "tounilab.com/vessel/pkg/query/condition"
)

func TestIncomingSQL(t *testing.T) {
	hits := map[string]any{"hits": cdt.Compare(cdt.Col("c.hits"), "+", cdt.Incoming("hits"))}
	upsert := func(db *v1.FluentDB) *v1.InsertBuilder {
		return db.Insert().Into("c").Values(map[string]any{"id": 1, "hits": 2}).OnConflict("id").DoUpdateSet(hits)
	}
	_, _, err := upsert(rendererFor("mssql")).Query()
	assert.ErrorContains(t, err, "MSSQL upsert is not supported")

	mysql, args, err := upsert(rendererFor("mysql")).Query()
	assert.NoError(t, err)
	assert.Equal(t, "INSERT INTO `c` (`hits`, `id`) VALUES (?, ?) "+
		"ON DUPLICATE KEY UPDATE `hits` = `c`.`hits` + VALUES(`hits`);", mysql)
	assert.Equal(t, []any{2, 1}, args)

	newer := cdt.Compare(cdt.Incoming("hits"), ">", 5)
	postgres, args, err := upsert(rendererFor("postgres")).UpdateWhere(newer).Query()
	assert.NoError(t, err)
	assert.Equal(t, `INSERT INTO "c" ("hits", "id") VALUES ($1, $2) ON CONFLICT ("id") `+
		`DO UPDATE SET "hits" = "c"."hits" + excluded."hits" WHERE excluded."hits" > $3;`, postgres)
	assert.Equal(t, []any{2, 1, 5}, args)
}

// Outside an upsert's update there is no incoming row, and a name that is
// not a plain column is refused.
func TestIncomingIsRefusedElsewhere(t *testing.T) {
	db := rendererFor("postgres")
	row := map[string]any{"id": 1}
	newer := cdt.Compare(cdt.Incoming("id"), ">", 5)
	for name, q := range map[string]querier{
		"select":       db.Select("c").Where(newer),
		"update":       db.Update("c").Set("id", cdt.Incoming("id")),
		"insert":       db.Insert().Into("c").Values(map[string]any{"id": cdt.Incoming("id")}),
		"target where": db.Insert().Into("c").Values(row).OnConflict("id").TargetWhere(newer).DoUpdate("id"),
	} {
		_, _, err := q.Query()
		assert.ErrorContains(t, err, "only in the update of an upsert", name)
	}
	for _, column := range []string{"", "c.id", "*", "id, 1", "MAX(id)"} {
		_, _, err := db.Insert().Into("c").Values(row).OnConflict("id").
			DoUpdateSet(map[string]any{"id": cdt.Incoming(column)}).Query()
		assert.Error(t, err, column)
	}
}
