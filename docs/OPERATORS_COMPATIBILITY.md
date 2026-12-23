# Operators Compatibility

This guide describes the condition helpers and operators Vessel supports across
MySQL, PostgreSQL, SQLite, and MSSQL.

## Quick Reference

| Feature | Helper or operator | MySQL | PostgreSQL | SQLite | MSSQL |
| --- | --- | --- | --- | --- | --- |
| Equality | `Op("=")` | Yes | Yes | Yes | Yes |
| Inequality | `Op("!=")`, `Op("<>")` | Yes | Yes | Yes | Yes |
| Comparisons | `<`, `>`, `<=`, `>=` | Yes | Yes | Yes | Yes |
| Logical AND | `cdt.NewAnd` | Yes | Yes | Yes | Yes |
| Logical OR | `cdt.NewOr` | Yes | Yes | Yes | Yes |
| Logical NOT | `cdt.NewNot` | Yes | Yes | Yes | Yes |
| LIKE | `cdt.Like`, `Op("LIKE")` | Yes | Yes | Yes | Yes |
| NOT LIKE | `cdt.NotLike`, `Op("NOT LIKE")` | Yes | Yes | Yes | Yes |
| Case-insensitive LIKE | `cdt.ILike` | Yes | Yes | Yes | Yes |
| BETWEEN | `cdt.NewBetween` | Yes | Yes | Yes | Yes |
| IN | `cdt.In`, `NewIn` | Yes | Yes | Yes | Yes |
| NOT IN | `cdt.NotIn` | Yes | Yes | Yes | Yes |
| IS NULL | `cdt.IsNull`, `Op("IS NULL")` | Yes | Yes | Yes | Yes |
| IS NOT NULL | `cdt.IsNotNull`, `Op("IS NOT NULL")` | Yes | Yes | Yes | Yes |

Values are passed as driver parameters. Column names are rendered by the
dialect when the condition is used through Vessel's builders.

## Basic Expressions

```go
active := cdt.NewExpr().Column("status").Op("=").Value("active")
adult := cdt.NewExpr().Column("age").Op(">=").Value(18)
```

Generated placeholders depend on the dialect:

- MySQL, SQLite, MSSQL: `?`
- PostgreSQL: `$1`, `$2`, ...

## Logical Conditions

Use `And`, `Or`, and `Not` to compose conditions:

```go
cond := cdt.NewAnd().Conditions(
    cdt.NewExpr().Column("active").Op("=").Value(true),
    cdt.NewOr().Conditions(
        cdt.NewExpr().Column("role").Op("=").Value("admin"),
        cdt.NewExpr().Column("role").Op("=").Value("moderator"),
    ),
    cdt.NewNot().Condition(
        cdt.NewExpr().Column("banned").Op("=").Value(true),
    ),
)
```

The builder adds parentheses where needed to preserve operator precedence.

## Pattern Matching

```go
email := cdt.Like("email", "%@example.com")
notSpam := cdt.NotLike("email", "%@spam.example")
search := cdt.ILike("name", "%alice%")
```

`ILike` is intentionally portable: Vessel renders it as
`LOWER(column) LIKE LOWER(?)` for the built-in dialects. It does not use
PostgreSQL's native `ILIKE`, so the same condition can be used across
databases.

Plain `LIKE` case-sensitivity still depends on the database collation and
configuration.

## Ranges

Use `NewBetween` for range filters:

```go
price := cdt.NewBetween().Column("price").From(10).To(100)

created := cdt.NewBetween().
    Column("created_at").
    From(startTime).
    To(endTime)
```

`BETWEEN` is inclusive on both bounds.

## Sets

```go
status := cdt.In("status", "active", "pending", "review")
excluded := cdt.NotIn("category", "restricted", "discontinued")
```

`In` and `NotIn` require at least one value. For empty application slices,
decide at the application layer whether the condition should match nothing,
skip the filter, or return an error.

## NULL Checks

```go
visible := cdt.IsNull("deleted_at")
verified := cdt.IsNotNull("verified_at")
```

Do not use `Op("=").Value(nil)` for NULL checks. In SQL, `column = NULL` does
not behave like normal equality.

## Query Example

```go
cond := cdt.NewAnd().Conditions(
    cdt.NewExpr().Column("status").Op("=").Value("active"),
    cdt.In("role", "user", "moderator"),
    cdt.NewExpr().Column("created_at").Op(">").Value(thirtyDaysAgo),
    cdt.IsNotNull("email_verified"),
)

rows, err := database.GetRaw(
    ctx,
    "users",
    cdt.Cols("id", "email"),
    nil,
    cond,
    nil,
)
if err != nil {
    return err
}

users, err := db.ScanRowsTo[User](ctx, rows)
```

## UPDATE And DELETE

The same conditions work for mutation filters. The `DB` methods take joins
before the condition:

```go
_, err := database.Update(
    ctx,
    "users",
    map[string]any{"verified": true},
    nil,
    cdt.Like("email", "%@example.com"),
    nil,
)
```

```go
_, err := database.Delete(
    ctx,
    "sessions",
    nil,
    cdt.NewExpr().Column("expires_at").Op("<").Value(time.Now()),
    nil,
)
```

Fluent builders require `Where` for filtered mutation execution:

```go
_, err := db.NewFluentDB(database).
    Delete().
    From("sessions").
    Where(cdt.NewExpr().Column("expires_at").Op("<").Value(time.Now())).
    Exec(ctx)
```

## Expression Helpers

Each helper renders per database so all four return the same result, or fails
with `condition.ErrUnsupportedFeature` when the query is built. SQL clause
restrictions still apply. For example, use window functions
in a SELECT list or ORDER BY, and filter grouped values with HAVING.

| Need | Helpers | Notes |
| --- | --- | --- |
| Conditional values | `Case`, `Flag`, `CountIf`, `Coalesce`, `Greatest`, `Least` | `Greatest`/`Least` skip NULLs everywhere |
| Text | `Lower`, `Upper`, `Collate`, `Concat` | Unicode-aware on SQLite; `Concat` is NULL if any part is |
| Aggregates | `Sum`, `Min`, `Max`, `Avg`, `Count`, `CountDistinct`, `StringAgg` | `Avg` is a float |
| Dates | `Extract`, `Truncate`, `InZone`, `Now`, `AddInterval` | `InZone` is PostgreSQL only |
| JSON | `JSON`, `JSONText` | read scalars with `JSONText` |
| Numbers | `Sin`, `Cos`, `Radians`, `Asin`, `Sqrt`, `Power`, `Abs` | `Sqrt`/`Asin` are NULL out of domain; `Power` takes a whole exponent |
| NULL-safe equality | `NullSafeEq`, `NullSafeNotEq` | NULL equals NULL |
| Keyset pages | `RowLess`, `RowGreater`, and their `OrEqual` forms | keys NOT NULL, one direction |
| Window functions | `Over` with `RowNumber`, `Rank`, `Lag`, `Lead`, `FirstValue`, aggregates | ranking and offset need an ordered window |
| Types | `Cast`, `UUID` | |
| NULL placement | `options.OrderBy.Nulls`, `OrderByNulls` | `FIRST` or `LAST` |

Not offered yet, each to add when a caller needs it:

- **`Power` with a negative or fractional exponent.** The databases disagree on
  its domain errors (a negative base to a fractional power, zero to a negative
  one): PostgreSQL, MySQL and MSSQL fail the query, SQLite yields NULL or
  infinity. Making them agree means guarding both arguments.
- **Keysets sorted in mixed directions**, such as `created_at DESC, id ASC`.
  `RowLess` and `RowGreater` compare every column the same way; a mixed keyset
  needs the per-column expansion on every database.
- **NULL placement under `SELECT DISTINCT`.** MySQL (error 3065) and MSSQL
  (error 145) refuse the `CASE` sort key `Nulls` adds, as it is not in the
  select list. Vessel cannot build `SELECT DISTINCT` today; when it can, it
  must refuse `Nulls` there on those two.
- **`Increment`** (#64): `SET n = n + ?` is `cdt.Compare(cdt.Col("n"), "+", 1)`.
- **`InZone` outside PostgreSQL** (#113): MySQL's `CONVERT_TZ` is NULL unless
  the server's zone tables are loaded, SQLite has no zones, and MSSQL names
  zones its own way.

## Differences Vessel Cannot Even Out

Some differences come from a database's configuration, its storage or its
types, not from the SQL vessel writes. For each, what vessel does: renders the
same, refuses, or cannot help.

- **Versions.** Vessel supports PostgreSQL 15 and later, MySQL 8.0 and later,
  MSSQL 2022 and later, and SQLite through `modernc.org/sqlite` v1.64.0. It
  relies on what those have: window functions, `IS NOT DISTINCT FROM` on MSSQL,
  `DATETRUNC`. Older versions are not supported. CI runs the oldest of each; the
  integration tests also passed on PostgreSQL 18 and 19, MySQL 8.4 and 9.7, and
  MSSQL 2025 in December 2026.
- **Collation.** The test MySQL (`utf8mb4_0900_ai_ci`) and MSSQL (`..._CI_AS`)
  collations ignore case. Only the MySQL collation also ignores accents.
  `cdt.Compare(cdt.Col("email"), "=", "Ann@x.io")` matches `ann@x.io` on
  MySQL and MSSQL under those settings. Set the column collation to control
  how the database compares and orders text, or name one in the query with
  `cdt.Collate`. Its names belong to one database.
- **Case folding.** `Lower` and `Upper` fold columns and parameters in the
  database so identical inputs match. The result follows the database locale:
  PostgreSQL's C locale folds ASCII letters only, so fold
  `cdt.Collate(cdt.Col("name"), "und-x-icu")` there to match `École` with `école`.
  SQLite uses Vessel's registered Go functions for both. An SQLite index
  serving `Lower(col)` must be built on `vessel_lower(col)`.
- **Timestamp precision.** Microseconds on PostgreSQL and MySQL `DATETIME(6)`,
  100 ns on MSSQL `DATETIME2`, and text on SQLite. A time written on one and
  compared after a round trip on another can differ below the microsecond.
  Cannot help: truncate in the application, or compare with `Truncate`.
- **SQLite stores time as text.** Times compare as text, so only times in the
  layout vessel writes (UTC) compare correctly; a value written by another
  client in another layout does not. Vessel renders its own binds and casts in
  that layout. Bind a date as midnight UTC (`time.Date(y, m, d, 0, 0, 0, 0,
  time.UTC)`) so it compares with stored dates on every database.
- **Clock.** `Now()` is the database's current time in UTC on every database,
  with the precision above (milliseconds on SQLite). It is the transaction's
  start on PostgreSQL and the statement's time elsewhere. Cannot help.
- **UUIDs.** Vessel binds and scans canonical lowercase text. MSSQL returns a
  `uniqueidentifier` converted to text in upper case, so compare UUIDs as UUIDs,
  not as text; never bind one as `[]byte` on MSSQL, whose byte order differs. A
  column storing 16 raw bytes on MySQL or SQLite needs its own conversion.
  On PostgreSQL a `Case` or `Coalesce` of nothing but parameters is text: to
  compare it with a UUID column, or store it in one, write
  `Cast(UUID(id), TypeUUID)`. Inside a nested query vessel does that itself.
- **Raw SQL that reads the changed table.** MySQL refuses a statement that reads
  the table it changes (error 1093). Vessel rewrites its own subqueries, but not
  a `SELECT` written in raw SQL, which fails there. Use `Subquery()`.
- **A constant from an outer-joined query on MySQL.** A `LEFT JOIN` that finds
  nothing gives `NULL` in every column of the joined query. When such a column is
  a literal, a parameter or a scalar subquery, MySQL 8.0 and 9.7 can still see the
  constant inside `In`, `Exists` or `NotExists`, and match a row that has none.
  Selecting the column is correct. Cannot help: test a real column of the joined
  query there, or compare the constant directly.
- **Names that differ only in case.** Two results of a query in `FROM`, named `i`
  and `İ`, are refused on MySQL and MSSQL, and so is a `With` query `ROUTES` that
  reads a table `routes` next to a recursive one on every database, even where
  the server could tell them apart. Choose names that differ in more than case.
- **Parameter types on PostgreSQL.** Vessel supplies types for numeric,
  boolean and time parameters in conditional expressions. Use `Cast` to
  specify a different type explicitly.
- **Floats beside decimals.** A Go `float64` binds as a float, so
  `Coalesce(cdt.Col("price"), 0.5)`, or a `Case` mixing the two, returns a float
  and keeps about 15 digits of a decimal column. Bind the value as text to keep
  the decimal: `Coalesce(cdt.Col("price"), "0.5")`. SQLite has no exact decimal.
- **Integer casts.** `Cast` to `TypeInteger` or `TypeBigInt` rounds a fraction
  on PostgreSQL and MySQL and truncates it on SQLite and MSSQL: `1.9` is 2 or 1.
  Vessel leaves the cast alone, because truncating first refuses booleans on
  PostgreSQL and loses digits of large ids on MySQL. Cast whole numbers.
- **Sum's type.** An integer `Sum` can come back as a decimal on MySQL and
  overflows `INT` on MSSQL past 2^31, where the others widen it. Cast the
  argument to `TypeBigInt` when totals can be large.
- **NULL ordering.** PostgreSQL sorts NULL as larger than any value, the others
  as smaller. Set `OrderBy.Nulls` and vessel renders the same placement
  everywhere. Window and `StringAgg` keys place NULLs first in ascending
  order and last in descending order. PostgreSQL then cannot read a window's
  order from a plain index, even on a `NOT NULL` column, and sorts instead: for
  a large table, create the index with the same placement, `(t NULLS FIRST)`.
- **JSON on MSSQL.** `JSONText` reads scalars including strings longer than
  4000 characters. Its `OPENJSON` subquery requires a separate projection
  before grouping or aggregation. Vessel returns `ErrUnsupportedFeature`
  for those direct compositions. Objects and arrays are outside the scalar contract.
- **GROUP BY with bound values.** A GROUP BY entry repeating a select-list
  expression that binds values reuses its placeholders on PostgreSQL and MSSQL,
  is accepted on SQLite and refused on MySQL with `ErrUnsupportedFeature`
  ([FLUENTDB.md](./FLUENTDB.md#projections-group-by-and-having)). ORDER BY may
  repeat it too. HAVING may not: PostgreSQL and MSSQL see new placeholders and
  fail the query. Filter the rows with `Where` instead when you can.
- **Floating-point overflow.** SQLite yields infinity where the others fail
  the query. Cannot help.
- **Quoted literals on MySQL.** The few places vessel writes a literal (a
  `StringAgg` separator) hold it closed on a UTF-8 connection (`utf8mb4`, the
  default); in `gbk`, `big5` or `sjis` a backslash byte can end a multibyte
  character. Keep untrusted text out of them there.

## Raw SQL Boundary

The condition DSL does not model every vendor feature. Use raw SQL for database
specific syntax such as PostgreSQL arrays, `ANY`, `DISTINCT ON`, or
vendor-specific functions. Subqueries, `WITH` (recursive ones included), derived
tables, unions, lateral joins, lists of values and locks are in the builder:
see [FLUENTDB.md](./FLUENTDB.md#composition).

Raw SQL APIs are caller-owned and should only receive trusted or allowlisted
SQL:

- `DB.QueryRaw`, `DB.QueryRawFor`
- `DB.Exec`, `DB.ExecFor`
- `DB.CopyTo`
- `ColumnRaw`
- `ColumnRawAs`
- `HavingRaw`
- `condition.RawExpr`, and a condition's `ColumnRaw`

## See Also

- [FLUENTDB.md](./FLUENTDB.md)
- [PORTABILITY_MATRIX.md](./PORTABILITY_MATRIX.md)
- [ERROR_HANDLING.md](./ERROR_HANDLING.md)
