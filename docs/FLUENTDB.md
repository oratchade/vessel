# FluentDB

This guide covers Vessel's fluent query API as it exists today. It is written
for service code: every example uses the current method names and keeps raw SQL
boundaries explicit.

For dialect support, see [PORTABILITY_MATRIX.md](./PORTABILITY_MATRIX.md).

## Overview

Create a fluent wrapper with `db.NewFluentDB(database)`. The wrapper can be
backed by either a `db.DB` or a `db.Tx`.

```go
import db "tounilab.com/vessel/db/v1"

fdb := db.NewFluentDB(database)
```

Builders mutate their own builder state and return the same builder for
chaining. They execute only when a terminal method is called, such as `Get`,
`GetRaw`, `Exec`, `Upsert`, `UpdateAll`, or `DeleteAll`.

## SELECT

`Select` takes the table first and optional columns after it. If columns are
omitted, Vessel selects `*`.

```go
import cdt "tounilab.com/vessel/pkg/query/condition"

rows, err := fdb.
    Select("users", "id", "name", "email").
    Where(cdt.NewExpr().Column("active").Op("=").Value(true)).
    OrderByAsc("name").
    Limit(50).
    Get(ctx)
```

`Get` materializes rows as `[]map[string]any`. For streaming or typed scanning,
use `GetRaw` and pass the returned `*RowsAdapter` to `ScanRowsTo`, `ScanAll`,
or `ScanOne`.

```go
type User struct {
    ID    int
    Name  string
    Email string
}

rawRows, err := fdb.
    Select("users", "id", "name", "email").
    Where(cdt.NewExpr().Column("active").Op("=").Value(true)).
    GetRaw(ctx)
if err != nil {
    return err
}

users, err := db.ScanRowsTo[User](ctx, rawRows)
```

`ScanRowsTo` closes the rows adapter after scanning.

## Conditions

Use `pkg/query/condition` for parameterized predicates:

```go
cond := cdt.NewAnd().Conditions(
    cdt.NewExpr().Column("active").Op("=").Value(true),
    cdt.NewOr().Conditions(
        cdt.In("status", "paid", "pending"),
        cdt.IsNull("reviewed_at"),
    ),
)
```

Values are passed as driver parameters. Do not build condition values into SQL
strings.

Useful helpers include:

- `cdt.In`, `cdt.NotIn`
- `cdt.IsNull`, `cdt.IsNotNull`
- `cdt.Like`, `cdt.NotLike`
- `cdt.ILike`, rendered portably as `LOWER(column) LIKE LOWER(?)`
- `cdt.NewBetween().Column("price").From(10).To(100)`
- `cdt.NewNot().Condition(cond)`

A dot separates a column from its table (`orders.id`). A table's name is one
name, dots included: for a table of another schema, such as
`information_schema.columns`, use `QueryRaw`.

## Joins

Column-to-column joins are represented with `cdt.Join` and `cdt.JoinCdts`.
`JoinOn`/`InnerJoinOn`/`LeftJoinOn` take any condition as the `ON` predicate,
bound values included, not a raw string.

```go
rows, err := fdb.
    Select("orders", "orders.id", "orders.total", "users.email").
    Join(cdt.Join{
        Type:  "INNER",
        Table: "users",
        Conditions: cdt.JoinCdts{
            {Left: "user_id", Right: "id"},
        },
    }).
    Where(cdt.NewExpr().Column("orders.status").Op("=").Value("paid")).
    Get(ctx)
```

When you need aliases, set the alias on the join:

```go
rows, err := fdb.
    Select("orders", "orders.id", "u.email").
    Join(cdt.Join{
        Type:  "INNER",
        Table: "users",
        Alias: "u",
        Conditions: cdt.JoinCdts{
            {Left: "user_id", Right: "id"},
        },
    }).
    Get(ctx)
```

With `JoinOn`, a filter on the joined table stays in the `ON`, so a left join
keeps the rows without a match:

```go
rows, err := fdb.
    Select("orders", "o.id", "u.email").As("o").
    LeftJoinOn("users", "u", cdt.NewAnd().Conditions(
        cdt.Compare(cdt.Col("u.id"), "=", cdt.Col("o.user_id")),
        cdt.Compare(cdt.Col("u.status"), "=", "active"),
    )).
    Get(ctx)
```

`Update` and `Delete` take the same joins. An `UPDATE` cannot keep unmatched
rows on PostgreSQL and SQLite, nor a `DELETE` on PostgreSQL, so an outer join is
refused there. To join a query, see [Composition](#composition).

## Projections, GROUP BY, and HAVING

Column names passed to `Select`, `Column`, `ColumnAs`, `GroupBy`, `OrderBy`,
`Returning` and the conditions' `Column` are identifiers: `name`,
`table.name` or `table.*`, quoted part by part. Text holding whitespace,
parentheses, commas or semicolons is refused with an error, never passed
through as SQL. Anything else is an expression:

| Need | Use |
| --- | --- |
| A column | `cdt.Col("orders.total")` (what the string methods build) |
| A bound value | `cdt.Param(v)` |
| An operator over expressions | `cdt.Compare(left, op, right)`: a right side that is not an expression is bound, and a compound side is parenthesised |
| An alias | `cdt.As(expr, "alias")` |
| Trusted raw SQL | `cdt.RawExpr("COUNT(*)")` |

`ColumnExpr`, `GroupByExpr` and `OrderByExpr` take any expression; its
arguments are bound in statement order (select list, joins, WHERE, GROUP BY,
HAVING, ORDER BY, LIMIT).

A GROUP BY entry may repeat a select-list expression that binds values, such
as `cdt.Compare(cdt.Col("km"), "+", cdt.Param(100))`. The database must see
the same expression in both places, and two placeholders are two expressions
to it. On PostgreSQL and MSSQL the entry reuses the select list's numbered
placeholders (`$1`, `@p1`). A matching ORDER BY key reuses them too.
SQLite accepts separate placeholders. MySQL compares two
`?` as different expressions under `only_full_group_by`, so vessel refuses the
query with `ErrUnsupportedFeature` rather than letting MySQL fail it. On MySQL,
group by the expression's columns, or write its fixed part into the SQL.

```go
rows, err := fdb.
    Select("orders").
    Column("user_id").
    ColumnRawAs("COUNT(*)", "order_count").
    ColumnExpr(cdt.Compare(cdt.Col("total"), "*", cdt.Param(1.2)), "gross").
    GroupBy("user_id").
    Having(cdt.NewExpr().ColumnRaw("COUNT(*)").Op(">").Value(5)).
    OrderByExpr(cdt.RawExpr("MAX(total)"), "DESC").
    Get(ctx)
```

`ColumnRaw`, `ColumnRawAs`, `RawExpr` and a condition's `ColumnRaw` are
trusted-raw escape hatches. Only pass allowlisted SQL fragments controlled by
the application. User values should still go through `cdt.Param` or
parameterized conditions.

`Having` and `HavingRaw` both add to HAVING: each part is parenthesised and
ANDed in call order. Treat `HavingRaw` as an audited raw SQL boundary.

A RETURNING entry cannot carry arguments, and MSSQL's OUTPUT takes plain
columns only (another expression is `ErrUnsupportedFeature`).

## Composition

A SELECT can be a part of another statement. `Subquery()` freezes the builder as
it is, so changing the builder later does not change the query; every method
below takes the result. The placeholders are numbered and the arguments ordered
for the whole statement.

Give the main table a name with `As` when a subquery refers to it:

```go
open := fdb.Select("stops", "s.id").As("s").
    Where(cdt.Compare(cdt.Col("s.route_id"), "=", cdt.Col("r.id"))).
    Subquery()

rows, err := fdb.
    Select("routes", "r.id").As("r").
    Where(cdt.Exists(open)).
    Get(ctx)
```

| Need | Use |
| --- | --- |
| Rows that have, or lack, a match | `cdt.Exists(q)`, `cdt.NotExists(q)` |
| A column among a query's rows | `cdt.In("id", q)`, `cdt.NotIn("id", q)` |
| One value | the query itself, in `ColumnExpr`, `Set`, `Values`, `Compare` |
| A named query | `With("name", q)`, then `Select("name", ...)` or a join on it |
| A tree or a chain | `WithRecursive(db.Recursive(name, columns, anchor, step))` |
| To filter, order or group a query's rows | `fdb.SelectFrom(q, "alias", columns...)` |
| To join a query's rows | `JoinSubquery(q, "alias", on)`; `LeftJoinSubquery` on a SELECT |
| A query run for each row | `JoinLateral(q, "alias")`, `LeftJoinLateral` (not on SQLite) |
| Rows from a list of values | `cdt.ValuesTable(columns, rows)`, wherever a query goes |
| Several SELECTs as one | `db.UnionAll(a, b)`, `db.Union(a, b)` |
| To insert a query's rows | `Insert().Into(t).Columns(...).FromSelect(q)` |

`NOT IN` over a query that returns a NULL matches no row, in every database:
prefer `NotExists`.

The first row of each group, on every database:

```go
newest := cdt.NewWindow().PartitionBy(cdt.Col("asset_id")).OrderBy(cdt.Col("fixed_at"), "DESC")
ranked := fdb.
    Select("fixes", "asset_id", "speed").
    ColumnExpr(cdt.Over(cdt.RowNumber(), newest), "place").
    Subquery()

rows, err := fdb.
    SelectFrom(ranked, "f", "asset_id", "speed").
    Where(cdt.Compare(cdt.Col("place"), "=", 1)).
    Get(ctx)
```

One statement that changes many rows, each to its own value:

```go
totals := cdt.ValuesTable([]string{"id", "total"}, [][]any{{id1, 10}, {id2, 20}})

result, err := fdb.
    Update("routes").As("r").
    Set("total", cdt.Col("t.total")).
    JoinSubquery(totals, "t", cdt.Compare(cdt.Col("t.id"), "=", cdt.Col("r.id"))).
    Where(cdt.IsNull("r.closed_at")).
    Exec(ctx)
```

- A subquery in an `UPDATE`, `DELETE` or `INSERT` may read the table being
  changed, and sees its rows as they were before the statement.
- MSSQL takes `With` on the outermost statement only.
- A column selected from a query needs a name: give an expression its alias.
- What a database cannot do is refused with `condition.ErrUnsupportedFeature`
  before anything runs. See [PORTABILITY_MATRIX.md](./PORTABILITY_MATRIX.md).

## Count Helpers

`SelectBuilder.Count(ctx)` runs a count query and returns `int64`.

```go
n, err := fdb.
    Select("users").
    Where(cdt.NewExpr().Column("active").Op("=").Value(true)).
    Count(ctx)
```

For streaming access to the count row, use `CountRaw(ctx, alias...)`. To preview
the generated count SQL, use `CountQuery(alias...)`.

## INSERT

Single-row insert:

```go
result, err := fdb.
    Insert().
    Into("users").
    Set("id", userID).
    Set("email", email).
    Set("active", true).
    Exec(ctx)
```

Bulk insert uses `ValuesBulk`:

```go
result, err := fdb.
    Insert().
    Into("users").
    ValuesBulk([]map[string]any{
        {"id": id1, "email": "a@example.com"},
        {"id": id2, "email": "b@example.com"},
    }).
    Exec(ctx)
```

A bulk insert takes its columns from the first row, so give every row the same
ones. To insert the rows of a query, see [Composition](#composition).

## InsertAndFetch

`InsertAndFetch` inserts one row and fetches it by an application-provided key.
It returns a `map[string]any`.

```go
user, err := fdb.
    Insert().
    Into("users").
    Set("id", userID).
    Set("email", email).
    InsertAndFetch(ctx, "id", "id", "email")
```

The insert and follow-up select are separate statements unless the builder is
bound to a transaction with `WithTx`. For atomic create-and-fetch workflows, run
it inside `WithTransaction`.

On a manager, the row is read from the read-write entry it was inserted on: another
may not have it yet, or may have a different row under that key.

## UPDATE

`Update` takes the table name. `Exec` requires a `Where` condition. Use
`UpdateAll` only when an unfiltered update is intentional.

```go
result, err := fdb.
    Update("users").
    Set("last_seen", time.Now()).
    Where(cdt.NewExpr().Column("id").Op("=").Value(userID)).
    Exec(ctx)
```

Values passed to `Set` are parameterized. To have the database evaluate an
expression instead, wrap trusted SQL in `v1.RawExpr`. It renders inline in
`Set`, `SetMap`, `Values`, `ValuesBulk`, `DoUpdateSet`, and condition `Expr`
values:

```go
result, err := fdb.
    Update("idempotency_records").
    Set("completed_at", v1.RawExpr("NOW()")).
    Set("seen_count", v1.RawExpr("seen_count + 1")).
    Where(cdt.NewExpr().Column("expires_at").Op(">").Value(v1.RawExpr("NOW()"))).
    Exec(ctx)
```

`RawExpr` is caller-owned SQL that is neither quoted nor parameterized: pass
only trusted, allowlisted syntax, never user input. It keeps time comparisons
on the database clock (`NOW()` rather than an app-side `time.Now()`) and makes
counters atomic. In `DoUpdateSet` on PostgreSQL, qualify existing-row columns
with the table name (`counters.n + 1`), because `excluded` makes bare names
ambiguous.

## DELETE

`Delete().Exec(ctx)` requires a `Where` condition. Use `DeleteAll` only when an
unfiltered delete is intentional.

```go
result, err := fdb.
    Delete().
    From("sessions").
    Where(cdt.NewExpr().Column("expired_at").Op("<").Value(time.Now())).
    Exec(ctx)
```

## UPSERT

Upsert is configured on `InsertBuilder` with `OnConflict` and either
`DoUpdate`, `DoUpdateSet`, or `DoNothing`. Use `ValuesBulk` with the same
conflict methods for bulk upsert.

```go
result, err := fdb.
    Insert().
    Into("users").
    Set("id", userID).
    Set("email", email).
    OnConflict("id").
    DoUpdate("email").
    Upsert(ctx)
```

```go
result, err := fdb.
    Insert().
    Into("users").
    ValuesBulk([]map[string]any{
        {"id": id1, "email": "a@example.com"},
        {"id": id2, "email": "b@example.com"},
    }).
    OnConflict("id").
    DoUpdate("email").
    Upserts(ctx)
```

Dialect behavior:

- PostgreSQL and SQLite render `ON CONFLICT`.
- MySQL renders `ON DUPLICATE KEY UPDATE`.
- MSSQL returns an explicit unsupported error.

`cdt.Incoming("col")` is the value the insert tried to store, for an update that
combines both rows, such as a counter:

```go
result, err := fdb.
    Insert().
    Into("counters").
    Set("name", name).
    Set("n", 1).
    OnConflict("name").
    DoUpdateSet(map[string]any{
        "n": cdt.Compare(cdt.Col("counters.n"), "+", cdt.Incoming("n")),
    }).
    Upsert(ctx)
```

### Conflict predicates

`TargetWhere` adds a predicate to the conflict target. PostgreSQL and SQLite
need it to pick a partial unique index, such as uniqueness among rows that
aren't soft-deleted:

```go
result, err := fdb.
    Insert().
    Into("relationships").
    Set("source_id", sourceID).
    Set("target_id", targetID).
    Set("label", label).
    OnConflict("source_id", "target_id").
    TargetWhere(cdt.IsNull("deleted_at")).
    DoUpdate("label").
    Upsert(ctx)
// ON CONFLICT ("source_id", "target_id") WHERE "deleted_at" IS NULL DO UPDATE ...
```

`UpdateWhere` makes `DO UPDATE` conditional. When the predicate is false the
conflicting row is left unchanged and `RowsAffected` is `0`. The next example
inserts a new claim, takes over an expired one, and otherwise does nothing:

```go
result, err := fdb.
    Insert().
    Into("idempotency_records").
    Set("scope_key", key).
    Set("owner", owner).
    Set("expires_at", expiresAt).
    OnConflict("scope_key").
    DoUpdateSet(map[string]any{"owner": owner, "expires_at": expiresAt}).
    UpdateWhere(cdt.NewExpr().Column("idempotency_records.expires_at").Op("<=").Value(now)).
    Upsert(ctx)
// ... DO UPDATE SET ... WHERE "idempotency_records"."expires_at" <= $6
```

- Qualify columns in `UpdateWhere` with the table name. PostgreSQL treats
  unqualified names as ambiguous there, because both the existing row and
  `excluded` are in scope.
- Both predicates are optional and independent, the call order doesn't
  matter, and they apply to `Upserts` too. Bind values follow statement
  order: insert values, target predicate, update values, update predicate.
- `UpdateWhere` requires `DoUpdate` or `DoUpdateSet`. `TargetWhere` also
  works with `DoNothing`.
- On SQLite, `TargetWhere` can't bind values. SQLite can't match a bound
  value against a partial index's predicate, so `active = ?` never matches an
  index declared `WHERE active = 1`, and the builder returns an error instead.
  Use a predicate without bound values, such as `IS NULL`. PostgreSQL accepts
  bound values here.
- MySQL returns an explicit error for either predicate, because
  `ON DUPLICATE KEY UPDATE` supports neither.

## RETURNING / OUTPUT

`Returning` adds PostgreSQL `RETURNING` or MSSQL `OUTPUT` columns to a
mutation. `Query`, `InsertQuery`, `UpdateQuery`, `DeleteQuery`, `UpsertQuery`,
and `UpsertsQuery` preview the SQL; MySQL and SQLite leave the clause out of
the preview.

```go
sql, args, err := fdb.
    Update("users").
    Set("active", false).
    Where(cdt.NewExpr().Column("last_seen").Op("<").Value(cutoff)).
    Returning("id", "email").
    Query()
```

To execute the mutation and read the returned rows in one statement, call
`ExecReturning` on the insert, update, or delete builder. It works for upserts
and with `WithTx`, and returns `*RowsAdapter`. `ScanAll`, `ScanOne`, and
`ScanRowsTo` close the rows; otherwise close them yourself.

```go
rows, err := fdb.
    Insert().
    Into("routes").
    Values(data).
    Returning("id", "created_at").
    ExecReturning(ctx)
if err != nil {
    return err
}
created, err := db.ScanOne[Route](ctx, rows)
```

- `ReturningExpr(expr, alias)` adds a computed value, as in
  `ReturningExpr(cdt.Coalesce(cdt.Col("note"), "none"), "note")`. PostgreSQL
  only; MSSQL's `OUTPUT` takes plain columns.
- `ExecReturning` requires `Returning` columns. `Exec`, `Upsert`, and the other
  `ExecResult` methods still reject `Returning`.
- As with `Exec`, update and delete require `Where`.
- In a joined update or delete, a column without a table name is the changed
  table's.
- MySQL and SQLite return an unsupported error without executing the
  statement. MSSQL upserts remain unsupported.
- The builder's `DBActions` must implement `ReturningExecutor`. The built-in
  drivers, their transactions, and `DBManager` do. A custom adapter adds
  `ExecReturning(ctx, query, args...)` and must run the statement on a writable
  connection.

## Transactions

Create the fluent wrapper from the transaction or attach a transaction with
`WithTx`.

```go
err := database.WithTransaction(ctx, func(tx db.Tx) error {
    ftx := db.NewFluentDB(tx)

    if _, err := ftx.Insert().
        Into("orders").
        Set("id", orderID).
        Set("user_id", userID).
        Exec(ctx); err != nil {
        return err
    }

    _, err := ftx.Insert().
        Into("order_items").
        Set("order_id", orderID).
        Set("sku", sku).
        Exec(ctx)
    return err
})
```

`WithTransaction` commits on nil return and rolls back on error or panic. Do
not call `Commit` or `Rollback` manually inside the callback.

### Locks

`ForUpdate` and `ForShare` keep the rows a SELECT reads from other transactions
until this one ends. `SkipLocked` leaves out rows others hold, and `NoWait` fails
with `dberror.ErrLockNotAvailable` instead of waiting. Several workers can take
jobs from one table without meeting:

```go
next := ftx.Select("jobs", "id").
    Where(cdt.IsNull("started_at")).
    OrderByAsc("id").
    Limit(10).
    ForUpdate().SkipLocked().
    Subquery()

_, err := ftx.Update("jobs").As("j").
    Set("started_at", cdt.Now()).
    JoinSubquery(next, "n", cdt.Compare(cdt.Col("n.id"), "=", cdt.Col("j.id"))).
    Where(cdt.IsNull("j.started_at")).
    Exec(ctx)
```

On MySQL and MSSQL, index the columns such a query filters and orders by: without
one they lock every row they read. SQLite has one writer at a time and needs no row
lock.

`tx.LockNamed(ctx, "purge:"+tenantID)` waits for a name of your choosing and holds
it until the transaction ends, for work that has no row to lock.
`tx.TryLockNamed` returns false if another transaction holds the name. MySQL
serializes named lock requests on one transaction. A queued request can still
return when its context expires.

On SQLite named locks do nothing: `LockNamed` returns at once, and `TryLockNamed` is
always true, even when another transaction asked for the same name. Don't rely on
either to keep two processes from doing the same work there. Write a row first
instead: only one transaction can write at a time.

## What the Database Holds

```go
exists, err := database.TableExists(ctx, "companies")
columns, err := database.Columns(ctx, "assets") // Name, Type, Nullable, in order
exists, err = database.DatabaseExists(ctx, "tenant_42")
```

Give a name as the database stores it: PostgreSQL folds an unquoted `CREATE TABLE
Companies` to `companies`. Tables and views of the connection's own schema count,
temporary ones do not, and a missing table has no columns rather than an error.
MySQL and MSSQL list only what the user may use. PostgreSQL lists every table, so a
missing `GRANT` does not show here: query `information_schema.columns` to find one.
`Type` is the database's own name for
the type, so compare it per dialect.

On SQLite a database is a file beside the connection's own, with its extension. If that has
none, a name ending in `-journal`, `-wal` or `-shm` is refused: SQLite gives those
names to files of its own. A new file is readable by its owner only.
Use a private folder and close SQLite connections before dropping a database.
Reserve its journal, WAL and shared index names for SQLite. Drop checks nonempty
side files for SQLite headers before deleting anything. Empty files and cleared
headers can be legitimate journals. Keep other processes from renaming files
during the operation.

## Creating and Dropping Databases

```go
err := database.CreateDatabase(ctx, "tenant_42", &options.CreateDatabase{IfNotExists: true})

err = database.DropDatabase(ctx, "tenant_42", &options.DropDatabase{IfExists: true, Force: true})
```

These run on the server of the connection, or of the manager's read-write entry, and
do not connect to the new database: open it with a config of its own, then apply its
schema with `migrate/v1`. A name is 1 to 63 letters, digits, `_` and `-`; anything
else is refused before any SQL is sent. They are on `DB` and not on `Tx`, because
PostgreSQL refuses both in a transaction.

Dropping deletes everything in the database. The connection's own is always refused.
Without `Force`, PostgreSQL and MSSQL refuse a database that others are connected to,
after waiting some seconds for them. With it, MSSQL can still take about 5 seconds
while an application keeps reconnecting. Vessel serializes forced drops of the
same name with a session application lock in `master`. It closes the dedicated
session after the attempt to release the lock and its deadlock priority.

## SQL for One Database

Some statements exist on one database only: an extension's functions, a maintenance
command. `QueryRawFor` and `ExecFor` take one statement per database and refuse to
run where there is none, instead of failing on a syntax error:

```go
_, err := database.ExecFor(ctx, db.RawBy{
    cdt.DialectPostgres: "SELECT drop_chunks($1::regclass, older_than => $2::timestamptz)",
}, "events", cutoff)
if errors.Is(err, dberror.ErrUnsupportedDialect) {
    // This database has no chunks. Nothing was sent.
}
```

The arguments are the same for every statement, so number the placeholders in each
as its database does (`$1`, `?`, `@p1`). `database.Dialect()` returns the key in use.

## Streaming an Export

`CopyTo` runs a PostgreSQL `COPY ... TO STDOUT` and streams its output, whatever its
size, in the database's own format: `COPY ... FROM` loads it back unchanged. In a
transaction it sees that transaction's rows, locks and settings:

```go
err := database.WithTransaction(ctx, func(tx db.Tx) error {
    if _, err := tx.Exec(ctx, "SET LOCAL TIME ZONE 'UTC'"); err != nil {
        return err
    }
    rows, err := tx.CopyTo(ctx, file,
        "COPY (SELECT * FROM events_2025) TO STDOUT WITH (FORMAT csv, HEADER true)")
    if err != nil {
        return err
    }
    log.Printf("archived %d rows", rows)
    return nil
})
```

The statement is raw SQL and takes no parameters: quote identifiers yourself and
keep values from outside out of it. If the writer fails, the copy stops, its error
is returned and the output is incomplete. Roll back the transaction. If cancellation
fails or the server keeps sending beyond five seconds or 64 MiB after the error,
the connection is discarded and rollback may also report an error. The writer
must implement its own timeout if its Write method can block.
MySQL, SQLite and MSSQL return `dberror.ErrUnsupported`.

## Production Practices

- Put timeouts or deadlines on contexts passed to fluent terminal methods.
- Use `GetRaw` plus typed scanning for larger result sets so cleanup is explicit
  and memory use is bounded.
- Treat `ColumnRaw`, `ColumnRawAs`, `HavingRaw`, `cdt.RawExpr`, `DB.QueryRaw`,
  and `DB.Exec` as review-required raw SQL boundaries.
- Prefer `WithTransaction` for request-scoped writes. Use manual `Begin` only
  when a transaction must cross function boundaries.
- Use `Query()`/`InsertQuery()`/`UpdateQuery()`/`DeleteQuery()` in tests to lock
  down generated SQL for important queries.
- Avoid relying on unordered `Limit`. Always pair pagination with a stable
  `OrderBy`.

## See Also

- [PORTABILITY_MATRIX.md](./PORTABILITY_MATRIX.md)
- [ERROR_HANDLING.md](./ERROR_HANDLING.md)
- [RESOURCE_POOLING.md](./RESOURCE_POOLING.md)
