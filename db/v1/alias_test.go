//go:build test

package v1_test

import (
	"testing"

	"github.com/stretchr/testify/assert"

	v1 "tounilab.com/vessel/db/v1"
	cdt "tounilab.com/vessel/pkg/query/condition"
	"tounilab.com/vessel/pkg/query/options"
)

func TestAliasSQL(t *testing.T) {
	where := cdt.Compare(cdt.Col("e.id"), ">", 2)
	manager := cdt.Join{Table: "staff", Alias: "m", Conditions: cdt.JoinCdts{{Left: "manager_id", Right: "id"}}}

	expectSQL(t, rendering{
		postgres: `SELECT "m"."name" FROM "staff" AS "e" INNER JOIN "staff" AS "m" ` +
			`ON "e"."manager_id" = "m"."id" WHERE "e"."id" > $1;`,
		mysql: "SELECT `m`.`name` FROM `staff` AS `e` INNER JOIN `staff` AS `m` " +
			"ON `e`.`manager_id` = `m`.`id` WHERE `e`.`id` > ?;",
		sqlite: "SELECT `m`.`name` FROM `staff` AS `e` INNER JOIN `staff` AS `m` " +
			"ON `e`.`manager_id` = `m`.`id` WHERE `e`.`id` > ?;",
		mssql: "SELECT [m].[name] FROM [staff] AS [e] INNER JOIN [staff] AS [m] " +
			"ON [e].[manager_id] = [m].[id] WHERE [e].[id] > @p1;",
	}, []any{2}, func(db *v1.FluentDB) querier {
		return db.Select("staff", "m.name").As("e").Join(manager).Where(where)
	})

	expectSQL(t, rendering{
		postgres: `UPDATE "staff" AS "e" SET "name" = $1 WHERE "e"."id" > $2 RETURNING "e"."id";`,
		mysql:    "UPDATE `staff` AS `e` SET `name` = ? WHERE `e`.`id` > ?;",
		sqlite:   "UPDATE `staff` AS `e` SET `name` = ? WHERE `e`.`id` > ?;",
		mssql:    "UPDATE [e] SET [name] = @p1 OUTPUT inserted.[id] FROM [staff] AS [e] WHERE [e].[id] > @p2;",
	}, []any{"ana", 2}, func(db *v1.FluentDB) querier {
		return db.Update("staff").As("e").Set("name", "ana").Where(where).Returning("e.id")
	})

	expectSQL(t, rendering{
		postgres: `DELETE FROM "staff" AS "e" WHERE "e"."id" > $1 RETURNING "e"."id";`,
		mysql:    "DELETE FROM `staff` AS `e` WHERE `e`.`id` > ?;",
		sqlite:   "DELETE FROM `staff` AS `e` WHERE `e`.`id` > ?;",
		mssql:    "DELETE [e] OUTPUT deleted.[id] FROM [staff] AS [e] WHERE [e].[id] > @p1;",
	}, []any{2}, func(db *v1.FluentDB) querier {
		return db.Delete().From("staff").As("e").Where(where).Returning("e.id")
	})

	expectSQL(t, rendering{
		postgres: `SELECT COUNT(*) AS "cnt" FROM "staff" AS "e" WHERE "e"."id" > $1;`,
		mysql:    "SELECT COUNT(*) AS `cnt` FROM `staff` AS `e` WHERE `e`.`id` > ?;",
		sqlite:   "SELECT COUNT(*) AS `cnt` FROM `staff` AS `e` WHERE `e`.`id` > ?;",
		mssql:    "SELECT COUNT(*) AS [cnt] FROM [staff] AS [e] WHERE [e].[id] > @p1;",
	}, []any{2}, func(db *v1.FluentDB) querier {
		return countOf{db.Select("staff").As("e").Where(where)}
	})
}

type countOf struct{ q *v1.SelectBuilder }

func (c countOf) Query() (string, []any, error) { return c.q.CountQuery() }

// An INSERT has nothing to alias, so the option is an error, not ignored.
func TestInsertRefusesAnAlias(t *testing.T) {
	aliased := &options.QueryOptions{Alias: "e"}
	db := sqlOnly{builder: rendererBuilder("postgres")}
	row := map[string]any{"id": 1}
	_, _, err := db.InsertQuery("staff", row, aliased)
	assert.ErrorContains(t, err, "Alias")
	_, _, err = db.UpsertsQuery("staff", []map[string]any{row}, &options.UpsertOptions{
		ConflictColumns: []string{"id"}, Action: options.UpsertDoNothing,
	}, aliased)
	assert.ErrorContains(t, err, "Alias")
}
