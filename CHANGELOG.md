# Changelog

All notable changes to Vessel are documented in this file.

The format is based on [Keep a Changelog](https://keepachangelog.com/en/1.1.0/),
and this project follows [Semantic Versioning](https://semver.org/spec/v2.0.0.html).

## [Unreleased]

### Added

- **`CreateDatabase` and `DropDatabase`** (#69) on `DB` and the manager. The name is
  1 to 63 letters, digits, `_` and `-`, checked before anything is sent, and quoted.
  `Force` drops a PostgreSQL or MSSQL database that others are connected to. The
  connection's own database is always refused, and on SQLite so is a file that is no
  SQLite database. **Breaking** for a type of your own that implements `DB`: it needs
  the two methods.
- **What a database holds** (#68). `TableExists` and `Columns` on `DB`, `Tx` and the
  manager give the same answers on all four databases, apart from the types' own
  names. `DatabaseExists` on `DB` and the manager looks for another database on the
  server, or for a file beside its own on SQLite. **Breaking** for a type of your own
  that implements `DB` or `Tx`: it needs the methods.
- **Raw SQL by dialect** (#71). `QueryRawFor` and `ExecFor` on `DB`, `Tx` and the
  manager take a `v1.RawBy` with one statement per database, and return the new
  `dberror.ErrUnsupportedDialect`, without sending anything, when there is none for
  this one. `Dialect()` names the database's SQL. **Breaking** for a type of your own
  that implements `DB` or `Tx`: it needs the three methods.
- **`CopyTo`** (#75) on `DB` and `Tx` streams a PostgreSQL `COPY ... TO STDOUT` into
  an `io.Writer`, in the transaction that locked or wrote the rows when called on a
  `Tx`. The other databases have no such statement and return an error wrapping the
  new `dberror.ErrUnsupported`. **Breaking** for a type of your own that implements
  `DB` or `Tx`: it needs the method.

### Fixed

- PostgreSQL `CopyTo` stops handing buffered rows to the writer on cancellation
  and reports a canceled copy even if the server already sent the result (#75).

- Config decode errors no longer retain the source file in their error chain
  when no environment values were substituted (#78).

- A config path with a symbolic link before `..` opens the file the filesystem means,
  and a name that starts with two dots, such as `..data.yaml`, is no longer refused (#78).

- **The manager reads a config file from an absolute path** (#78), such as one mounted
  at `/etc/app/database.yaml`, which used to be an error. A relative path still cannot
  leave the working directory with `..`, and a file with another extension than `.yaml`,
  `.yml`, `.json` or `.toml` is now refused before it is opened.

- MSSQL forced drops serialize the access change, drop and recovery across
  callers using a dedicated session and a per-name application lock (#69).

- A refused MSSQL forced drop reopens the database from a new session when its own is
  lost, instead of leaving it in `SINGLE_USER` (#69).

- Failed concurrent MSSQL force drops no longer restore a temporary
  `SINGLE_USER` state after another caller has reopened the database (#69).

- The manager’s default timeout includes waiting for read queue capacity on
  `QueryRawFor` and other synchronous raw reads. Returned rows keep their
  caller’s context (#71).

- The manager checks the dialect of every eligible `RawBy` entry, including
  databases behind wrappers of the same Go type (#71).

- Driver error mapping ignores embedded quotes in object names and input values,
  and SQLite check constraint names no longer masquerade as timeouts (#69).

- PostgreSQL `Columns` follows nested domains to find inherited `NOT NULL`
  constraints (#68).

- A panicking `CopyTo` writer now lets pgx finish cancellation before the panic
  propagates, so the transaction can roll back (#75).

- PostgreSQL `CopyTo` limits the drain after a write error to five seconds even
  if the server acknowledges cancellation and continues running (#75).

- SQLite `DatabaseExists`, `CreateDatabase` and `DropDatabase` no longer end the locks
  this process holds on the database they look at, which let another process write
  during a transaction (#68, #69).

- SQLite `DropDatabase` checks journal, WAL and shared index files before
  removing them so a matching suffix cannot erase another database (#69).

- SQLite `DatabaseExists` and `CreateDatabase` with `IfNotExists` reject links,
  directories and unrelated nonempty files (#68, #69).

- PostgreSQL validates the database name before the interrupted-drop check
  with `IfNotExists` (#69).

- PostgreSQL `Columns` and `TableExists` compare the complete lookup name even
  when it exceeds the identifier limit (#68).

- SQLite database operations use the connection's actual folder even when a table
  is named `pragma_database_list` (#69).

- A MySQL, PostgreSQL or MSSQL error whose code Vessel does not map no longer takes
  its kind from digits or words in a name the message quotes: dropping a missing
  MySQL database called `tenant_1062` was reported as `dberror.ErrDuplicateKey`.

## [0.6.0] - 2026-12-23

### Upgrading from 0.5.2

The compiler finds the changed signatures. These change without an error, so look
for them first; each is described below.

- A JSON string keeps its quotes in a text field on PostgreSQL: a stored `"open"`
  read `open` before. Look for `json` and `jsonb` columns read into a `string`.
- Times are written and compared in UTC. Rewrite the times SQLite stored as text,
  those MySQL stored with `loc=Local`, and those MSSQL stored in a `DATETIME2` or
  `DATETIME` from a value that was not in UTC. Bind a date as midnight UTC.
- A second `HavingRaw` adds to the first, which it used to replace.
- An `UPDATE` on MySQL computes every value from the row as it was.

### Fixed

- Reading an integer from text or a JSON number now reports overflow instead
  of silently wrapping the value in a narrower integer field.
- **A PostgreSQL `json` or `jsonb` column reads as it is stored.** `ScanRowsTo`
  got it already decoded by the driver: a `string` field read `map[id:1]`, a
  `json.RawMessage` had `9007199254740993` rounded and `"open"` without its
  quotes, all without an error. A text field or a Scanner now gets the document's
  text, and numbers reach integer fields digit for digit. **Breaking:** a JSON
  string keeps its quotes in a text field or a Scanner, `sql.NullInt32` and
  `sql.Null[T]` included, and a number with a fraction no longer fits an integer
  field (`5.0` still does, but not in a Scanner). `Get`, which returns maps,
  decodes as before.
- A type made from a string, a number or a slice that has its own `UnmarshalJSON`
  or `UnmarshalText` now decodes a PostgreSQL `json` or `jsonb` column with it.
  It was ignored, so a check in it never ran. **Breaking:** what the type refuses
  is now an error, a number for a type with only `UnmarshalText` included.
- `InsertAndFetch` on a manager reads the row from the read-write entry it was
  inserted on. With replicas or several such entries it could miss the row, or
  return a different one under the same key.
- An insert the manager merged with others no longer fails them when the database
  cannot run the merged statement: each then runs on its own.
- A column in `Returning` is the changed table's when the statement joins others.
  PostgreSQL refused it as ambiguous when a joined table had one of that name.
  **Breaking:** qualify a joined table's column there, as in `s.points`.
- Every refusal of what a database cannot do matches `condition.ErrUnsupportedFeature`:
  an MSSQL upsert, `ORDER BY`/`LIMIT` on a mutation, conflict predicates and
  `ExecReturning` on MySQL and SQLite did not.
- **An MSSQL transaction whose context ends is rolled back.** The driver gave up on
  its rollback, and the pool kept the connection with the transaction open and
  its locks held until something used that connection again.
- A read maps every database error to its `dberror` sentinel. `Get`, `GetRaw`,
  `GetByID` and `GetByIDRaw` on PostgreSQL mapped none, and on every database an
  error that came with the rows, such as a statement timeout, was not mapped.
- An `UPDATE` or upsert on MySQL computes every value from the row as it was,
  like the other databases. MySQL assigns from left to right, so a value could
  read a column the same statement had just changed, in raw SQL too. Two columns
  assigned from each other's old values are refused with `ErrUnsupportedFeature` there.
- **Breaking:** an outer join in a joined `UPDATE` (PostgreSQL, SQLite) or
  `DELETE` (PostgreSQL) is refused with `ErrUnsupportedFeature`. It ran as an
  inner join and left out the rows without a match.
- A joined `UPDATE` can set a column the joined table also has on MySQL, which
  refused it as ambiguous.
- **A condition with `OR` no longer escapes a join.** A joined `UPDATE`
  (PostgreSQL, SQLite) or `DELETE` (PostgreSQL) changed rows that did not match
  the join, up to the whole table, and a `SELECT` join combining `Conditions`
  with an `On` holding `OR` paired unrelated rows on every database.
- A join on columns of the same name runs on MSSQL, which has no `USING`.
- RIGHT and FULL joins run on SQLite, a FULL join is refused on MySQL and an
  unknown join type is refused everywhere: SQLite joined the wrong table, and
  both dropped a join type they did not know.
- A PostgreSQL `NUMERIC` scans into number and text fields. `ScanRowsTo`
  returned an error for a `float64`, and `{1999 -2 false finite true}` with no
  error for a `string`.
- Wrapped dialects keep their mutation syntax.
- AND, OR and NOT reject a missing child during SQL generation.
- **A backslash can no longer end a quoted literal** on a UTF-8 connection
  (MySQL's `utf8mb4`, the default). `QuoteString` doubled only
  single quotes, but MySQL reads a backslash as an escape, as PostgreSQL does with
  `standard_conforming_strings` off, so a value holding `\'` ended the literal and
  the rest ran as SQL. MySQL now doubles backslashes, and PostgreSQL writes a value
  holding one as `E'...'`; SQLite, which shared MySQL's quoting, keeps quotes-only.
  No query vessel builds passed untrusted text through it. On MySQL with a
  multibyte `Charset` such as `gbk`, `big5` or `sjis`, where a backslash byte can
  end a character, it can still be escaped: keep untrusted text out of it there.
- **A PostgreSQL `uuid` scans into a field with its own `Scan` method**
  (`uuid.UUID`, `uuid.NullUUID`, `pgtype.UUID`), and a `uuid[]` into a slice of
  them. It failed with "invalid UUID length: 59".
- **An MSSQL `UNIQUEIDENTIFIER` reads as the UUID it holds**, in `ScanRowsTo` and a
  direct `Scan`: lowercase text in a string, the right value in a `uuid.UUID`. A
  string got SQL Server's 16 raw bytes and a `uuid.UUID` a byte-swapped UUID, both
  without an error.
- **A time stored as text scans into a `time.Time` field**, as it already did into
  `sql.NullTime`: RFC 3339 or SQLite's stored layout. SQLite returns a computed
  time (a cast, a date function) as text, which failed with a JSON error.
- **MSSQL stores a `time.Time` as its instant** in a `DATETIME2` or `DATETIME`
  column. go-mssqldb sends it as `DATETIMEOFFSET`, and SQL Server drops the offset
  on storing, so 11:00 in Paris was stored as 11:00 UTC. Times are now sent in UTC,
  as a `time.Time`, a pointer, a `sql.NullTime`, a `sql.Null[time.Time]` or inside
  `sql.Named`. A `driver.Valuer` of your own that yields a time is not seen: send
  it in UTC.
- A PostgreSQL `uuid` reads into a string ten times faster.

### Added

- **`cdt.Collate(expr, name)`** reads text under a named collation, which decides how
  it is compared, sorted and folded: `Lower(Collate(Col("name"), "und-x-icu"))` folds
  every letter in a PostgreSQL database whose locale is C, where `Lower` alone folds
  ASCII only.
- **`NewFluentDB` takes a `DBManager`.** The manager now returns the statement a
  builder describes (`InsertQuery`, `UpdateQuery` and the others) and has
  `Explain`, so `Returning(...).ExecReturning` runs on it; an application needed
  an adapter that could not build the statement.
- **`ReturningExpr(expr, alias)`** on the insert, update and delete builders returns
  a computed value for each changed row, with bound values. PostgreSQL only; MSSQL
  refuses it with `ErrUnsupportedFeature`. `QueryOptions.Returning` binds values too.
- **`JoinLateral` and `LeftJoinLateral`** (#116): a query run for each row, such as the
  latest event of each member. `APPLY` on MSSQL; SQLite has none.
- **`cdt.ValuesTable`** (#114) turns lists of values into rows to join, insert or select
  from, in place of PostgreSQL's `unnest`.
- **`v1.UnionAll` and `v1.Union`** (#59) combine SELECTs into one that is filtered,
  ordered and limited as a whole.
- **A query as a table** (#67): `SelectFrom(q, alias)`, `JoinSubquery` and
  `LeftJoinSubquery`, also in an `UPDATE` or `DELETE`.
- A joined `DELETE` runs on SQLite (#67), which refused it.
- The `On` of a join can compare with a bound value, in a `SELECT`, `UPDATE` or
  `DELETE` (#67). It was refused.
- **`INSERT ... SELECT`** (#58): `Insert().Into(t).Columns(...).FromSelect(q)`, with
  `OnConflict` and `Returning` where the database has them.
- **Named locks** (#61). `Tx.LockNamed` waits for a name of your choosing and holds it
  until the transaction ends, and `TryLockNamed` does not wait. **Breaking** for a
  type of your own that implements `Tx`: it needs the two methods.
- **Row locks** (#56). `ForUpdate` and `ForShare` keep the rows a SELECT reads from
  other transactions, `SkipLocked` leaves out rows others hold and `NoWait` fails
  with the new `dberror.ErrLockNotAvailable`. They need `WithTx`, or a place in a
  statement that changes rows. On MSSQL a lock always reaches the row, not just an
  index entry; SQLite has no row locks and needs none. Locking a `With` name, a
  grouped query or an aggregate is `ErrUnsupportedFeature` everywhere.
- **`With` and `WithRecursive`** (#57) name queries the SELECT reads like tables,
  such as a window function to filter on (#60) or, through `Recursive`, a tree.
  MSSQL recurses 1000 levels, as MySQL does, instead of 100, and takes them only
  on the outermost statement.
- **Subqueries** (#54). `SelectBuilder.Subquery()` freezes a SELECT for use inside
  another statement: `condition.Exists` and `NotExists`, `In` and `NotIn` over a
  query, or as a value or a selected column. It can refer to the row around it by
  alias. In an UPDATE, DELETE, INSERT or upsert it can read the table being
  changed, and always sees the rows as they were: vessel writes the statement so
  that MySQL accepts it (error 1093) and so that MySQL and SQLite read before they
  change anything. Where they cannot, such as a bulk upsert, it is
  `ErrUnsupportedFeature`.
- **`condition.Incoming(col)`** (#112) is the row an upsert tried to insert, for
  `DoUpdateSet` and `UpdateWhere`: add to a counter, keep the newer value, or
  take over an expired lease without raw SQL. It is an error anywhere else.
- **Table aliases** (#55). `As("r")` on the SELECT, UPDATE and DELETE builders,
  or `QueryOptions.Alias`, names the main table, so a table can be joined to
  itself and a subquery can name the row around it. `Count` keeps the alias.

- **Typed expressions** (#119). `condition.Expression` is the one contract for
  anything that yields or compares a value: `ToSQL(dialect, paramBase)`, rendering
  per dialect with its own arguments. Constructors: `Col`, `Cols`, `Param`, `As`
  and `Compare`; `RawExpr` and every condition are expressions too. A value that
  is an expression renders in place in `Set`, `Values` and an upsert's
  `UpdateValues`, so `attempts + ?` binds its own argument. On PostgreSQL a bare
  `Param` in the select list or a function has the type of its Go value, `BYTEA`
  for bytes. A `time.Duration`, and a type of its own that yields a time, such as
  `pgtype.Date`, get none: name the one you mean with `Cast`.
- **FluentDB:** `ColumnExpr`, `GroupByExpr` and `OrderByExpr` take any expression,
  and a condition's `ColumnRaw` puts raw SQL on its left side. Arguments are bound
  in statement order: select list, joins, WHERE, GROUP BY, HAVING, ORDER BY, LIMIT.
  A GROUP BY entry that repeats a selected expression binding values reuses the
  select list's placeholders on PostgreSQL and MSSQL, which otherwise refuse the
  query as not grouped. MySQL compares two `?` as different expressions, so there
  it is `ErrUnsupportedFeature`; SQLite accepts separate placeholders.
- **`ErrUnsupportedFeature`**, for an expression a dialect cannot express.
- **`condition.UUID(s)`** (#66) binds a UUID as canonical lowercase text, whatever
  case it arrives in. A malformed one fails with `ErrInvalidUUID` when the query is
  built, without repeating the value, so a handler can answer 400 or 404 instead of
  the database's type error.
- **`condition.Cast(expr, type)`** (#66) renders `CAST(expr AS <type>)` in each
  database's own name for text, integer, bigint, float, boolean, timestamp and uuid.
  A type a database has no cast target for is `ErrUnsupportedFeature`, never an
  approximation: boolean on MySQL and SQLite, which would turn `'true'` into 0.
  Cast the parameter, not the column, so the column's index still serves. A
  timestamp is the instant in UTC everywhere: text or a value carrying an offset is
  moved to UTC, never read as wall clock; SQLite keeps milliseconds.
- **`condition.Now()` and `condition.AddInterval(expr, d)`** (#63): the database's
  clock in UTC, and a time moved by a whole number of seconds, bound. A day is 24
  hours everywhere. On SQLite both render the stored text layout, to millisecond
  precision, so `Compare(Col("expires_at"), ">", Now())` works on all four
  databases. On PostgreSQL `now()` is the transaction's start time.
- **`condition.Case()`, `Flag`, `CountIf`, `Coalesce`, `Greatest` and `Least`**
  (#64), the same result on every database. `Greatest` and `Least` skip NULLs
  everywhere (MySQL and SQLite would yield NULL). `CountIf(c)` is 0 over no rows.
  `Flag(c)` is 1 where `c` holds and 0 otherwise, a sort key MSSQL accepts where
  it refuses a condition.
- **`condition.Lower`, `Upper` and `Concat`** (#64). `Lower` and `Upper` fold
  beyond ASCII everywhere: SQLite's own functions fold ASCII only, so there they
  call `vessel_lower` and `vessel_upper`, which vessel registers once per process
  for the SQLite connections it opens. An index serving them on SQLite is built on
  `vessel_lower(col)`, and only a connection with the functions registered can
  then write that table. `Concat` is NULL when any value is NULL, as `||` is,
  including on MSSQL, whose `CONCAT` treats NULL as empty. Bind text in `Concat`.
- **`condition.Sum`, `Min`, `Max`, `Avg`, `CountDistinct` and `StringAgg`**
  (#111). `Avg` is a float everywhere (MSSQL truncates an integer mean).
  `StringAgg(expr, sep).OrderBy(expr, dir)` joins the values that are not NULL, in
  order, as text, and is NULL over no rows; the separator is written into the SQL
  and may not hold a backslash or control character. A sum's type still follows
  each database: decimal on MySQL, and MSSQL's `SUM` over `INT` overflows past
  2^31.
- **`condition.Extract`, `Truncate` and `InZone`** (#113). `Extract` reads the
  year, month, day, hour, minute, whole second, ISO day of week (1 Monday to 7
  Sunday, whatever MSSQL's `SET DATEFIRST` says) or epoch seconds as a float; parts
  and units are written into the SQL, never bound, so they group on every
  database. `Truncate` cuts to the start of a minute, hour, day, month or year and
  stays a time, on SQLite in the stored text layout. `InZone(expr, "Europe/Paris")`
  is the zone's wall clock, the same for a `timestamp` and a `timestamptz` column,
  on PostgreSQL only: elsewhere it is `ErrUnsupportedFeature`. A POSIX string such
  as `UTC+3` is refused, since PostgreSQL would read it as UTC-3.
- **`condition.JSON(v)` and `JSONText(doc, path...)`** (#62). `JSON` binds a value
  marshaled with `encoding/json`, typed as `jsonb` on PostgreSQL and `JSON` on
  MySQL, so it compares as JSON. `JSONText` reads a path of keys and `int` indexes
  as text: a string as itself, a number or boolean as its JSON text, NULL for a
  JSON null or a missing path, on every database (MySQL would read a JSON null as
  `'null'`, SQLite a boolean as 1), a key named `null` included. Read scalars with
  it. An object or array is NULL on MSSQL.
- **`condition.NullSafeEq(left, right)` and `NullSafeNotEq`** (#65): equality
  that holds NULL equal to NULL, where `=` is never true beside one. Rendered as
  `IS NOT DISTINCT FROM` on PostgreSQL and MSSQL, `<=>` on MySQL and `IS` on
  SQLite; a nil value binds NULL.
- **`condition.Sin`, `Cos`, `Radians`, `Asin`, `Sqrt`, `Power` and `Abs`** (#117),
  enough for a haversine distance on every database. Arguments are cast to a
  float, as MSSQL keeps an integer's type (`RADIANS(180)` is 3 there). `Sqrt` and
  `Asin` are NULL outside their domain everywhere, where PostgreSQL and MSSQL
  would fail the query. `Power` takes a whole, non-negative exponent only: the
  databases disagree on the domain errors of the others.
- **`options.OrderBy.Nulls` and `SelectBuilder.OrderByNulls`** (#28) place NULLs
  `FIRST` or `LAST` the same way on every database, whose own placements differ
  (PostgreSQL sorts NULL last ascending, the others first). Native on PostgreSQL
  and SQLite; MySQL and MSSQL get a `CASE WHEN (key) IS NULL` sort key before the
  key, which is therefore rendered and bound twice. Empty keeps today's output.
- **`condition.RowLess`, `RowGreater`, `RowLessOrEqual` and `RowGreaterOrEqual`**
  (#115): the row-value comparison `(a, b) < (x, y)` for keyset pages. Native on
  PostgreSQL, MySQL and SQLite, expanded on MSSQL to `a < x OR (a = x AND b < y)`.
  Keyset columns must be NOT NULL, and share one direction.
- **`condition.Over(fn, window)`** (#60) with `RowNumber`, `Rank`, `Lag`, `Lead`,
  `FirstValue`, the aggregates and the new `Count`, over a `NewWindow()` with
  `PartitionBy` and `OrderBy`. The ranking and offset functions need the window
  ordered, as MSSQL requires; `CountDistinct` and `StringAgg` are refused.
  To keep each partition's first row, number the rows in a `With` query or a
  `SelectFrom` and filter on the number.

### Changed (breaking)

- **`SQLDialect` gains `Name()`**, so an expression can pick its rendering per
  dialect: an implementation outside vessel must add it.
- **Column names are strict** (#70). A name given to `Select`, `Column`,
  `ColumnAs`, `GroupBy`, `OrderBy`, `Returning` or a condition's `Column` (`Expr`,
  `In`, `Between`, `Like`, `ILike`, `IsNull`) is an identifier: text holding
  whitespace, parentheses, commas or semicolons is refused with an error. It used
  to pass through unquoted when shaped like a function call, and `"name AS alias"`
  was split. Migrate `Column("COUNT(*)")` to `ColumnRaw("COUNT(*)")`,
  `"COUNT(*) AS total"` to `ColumnRawAs("COUNT(*)", "total")` and
  `"name AS alias"` to `ColumnAs("name", "alias")`.
- **The select list is `[]condition.Expression`** in `DB.Get`, `GetRaw`,
  `GetQuery`, `DBManager.Get`, `GetRaw`, their async forms and `QueryData.Columns`:
  pass `condition.Cols("id", "name")` where a `[]string` went.
- **`QueryOptions`:** `OrderBy.Column` becomes `OrderBy.Expr`, and `GroupBy` and
  `Returning` are `[]condition.Expression` (`condition.Cols(...)`). MSSQL's
  `OUTPUT` takes plain columns only: another expression there is
  `ErrUnsupportedFeature`.
- **`In` and `Between` render an expression value in place**, as `Expr.Value` does:
  `In("name", RawExpr("upper('bob')"))` is `"name" IN (upper('bob'))`. A `RawExpr`
  there used to be bound as its text, matching nothing.
- **`HavingRaw` adds to HAVING** like `Having`: each part is parenthesised and
  ANDed in call order. A second `HavingRaw` used to replace the first, and a raw
  `a OR b` bound its `OR` to the condition after it.
- **SQLite stores a `time.Time` as UTC text**, `2026-12-20 10:00:00.5+00:00`: the
  DSN always sets `_time_format=sqlite` and `_timezone=UTC`, and times read back
  are in UTC. The driver's default, `time.Time.String()`, carried the value's zone
  and Go's monotonic reading (`… -0500 EST m=+0.01`), so stored times compared as
  text out of time order. Rows written before keep the old text: rewrite them, for
  example by reading and writing each time column back through vessel.
- **PostgreSQL and MySQL sessions run in UTC**, whatever the server or host is set
  to: the PostgreSQL DSN sets `timezone=UTC`, the MySQL DSN `loc=UTC` and
  `time_zone='+00:00'`. `MysqlConfig.Loc` is removed. With `loc=Local` or a
  `SYSTEM` session zone, Go's times and the database's clock (`NOW()`,
  `CURRENT_TIMESTAMP`) disagreed by the zone's offset; a `DATETIME` column written
  with `loc=Local` holds local wall-clock times, to rewrite in UTC.
- **MySQL sessions raise `group_concat_max_len` to 4294967295**: the default cuts
  every `GROUP_CONCAT` result at 1024 bytes without an error.
- **Bind a date as midnight UTC.** With times sent in UTC on MySQL, MSSQL and
  SQLite, a `DATE` column takes the UTC calendar day: midnight in a zone east of UTC
  (`time.Date(2026, 12, 20, 0, 0, 0, 0, time.Local)` in Paris) is 23:00 UTC the day
  before, and lands there. Pass `time.Date(y, m, d, 0, 0, 0, 0, time.UTC)`.
  PostgreSQL takes the value's own calendar day either way.

### Changed

- **Requires Go 1.27.5**, the latest release; `go.mod` moves from 1.26.0, so a module
  that depends on vessel needs Go 1.27.5 or later. CI reads the version from `go.mod`,
  and the linter pin moves to golangci-lint v2.16.0: v2.11.4 cannot read Go 1.27's
  export data.
- **`make fmt-check` checks formatting.** It handed gofumpt import paths and ignored
  the failure, so it passed on any tree; it now fails on any file gofumpt would change.

### Removed

- **`QueryOptions.Having`**, the raw HAVING string: set `HavingCondition`, with
  `condition.RawExpr` for trusted raw SQL.
- **`condition.MockCondition`** (build tag `mocks`): `Condition` is now an alias of
  `Expression`, for which mockgen generates nothing. A test needing a fake condition
  implements `ToSQL` on its own type, or uses `condition.RawExpr`.

## [0.5.2] - 2026-10-22

### Security

- **No password in an error from `NewDB`, the `*CfgToDB` functions or the migrator**
  (#96). The manager redacted every password from its setup errors (#86), but these
  returned a driver's error as written, and one that quotes the connection string, as
  go-mssqldb's `url.Error` did, carried the password out; `errors.As` reached it too.
  Each now redacts the config's password from the message and cuts the chain, keeping
  only a context error, an errno and the migrator's own sentinels (`ErrNoMigrations`,
  `ErrMySQLParseTime`, `ErrUnsupportedDriver`). The migrator opens its connection
  lazily, so `Up`, `Status`, `Version` and `Close` redact theirs too. A plugin's config
  is redacted of its `Password` field, if it has one.

## [0.5.1] - 2026-10-18

### Added

- **`MSSQLConfig.Validate`** refuses a host the SQL Server driver cannot reach or would
  read as another address, naming the host only: a named instance or a link-local zone
  at an IPv6 address, or any host the driver's parser does not give back as configured.
  Opening a manager and `migrate.New` call it, so `migrate.New` refuses such a host
  where it used to return a migrator that failed at `Up`.

### Fixed

- **An IPv6 host may be written bare or in brackets.** The PostgreSQL and MySQL DSNs
  joined host and port with a bare colon, so `fd00::5` and its port read as one invalid
  address, and the SQL Server DSN, which bracketed the host, turned `[fd00::5]` into
  `[[fd00::5]]`. Each now brackets an IPv6 address, given either way, beside its port.
  Any other host is passed as written, as before for PostgreSQL and MySQL. For SQL
  Server, a host its driver would not read back as written, such as `[::1`,
  `0:0:0:0:0:0:0` or `srv host`, is refused naming only the host: it connected to
  another address (on Go 1.27, `0:0:0:0:0:0:0` reached `[::1]:1433`), or failed on a
  driver parse error that quoted the whole DSN, password included, outside the manager.
- **An SQL Server named instance at an IPv6 address is refused, saying why.** The driver
  cannot find one there in either spelling, and failed on its own parse, Browser or
  lookup error; give the instance's port instead. A link-local IPv6 address with its zone
  (`fe80::1%eth0`) is refused for SQL Server too, since its driver dials without the
  zone, which only a link-local address needs; PostgreSQL and MySQL keep it.

## [0.5.0] - 2026-10-17

### Fixed

- **A substituted config value can no longer change how the file parses (#85).**
  `${VAR}` was expanded in the file's raw text before parsing, so a value was pasted in
  as syntax: a password beginning with `*` was read as a YAML alias, one with `"` broke
  a JSON or TOML string, and the manager failed to start with a valid credential. Each
  placeholder now stands as a number while the file parses, and values go into the
  parsed data, where the format's own library escapes them:
  - in any string, a value is text, exactly as it is;
  - unquoted in YAML, or as a whole bare value in JSON and TOML, it is typed as if
    written there, so ports and durations still decode;
  - in a key, it is one key.

  **Load and validation errors never carry a substituted value.** A decoder error at a
  YAML line or a JSON or TOML key holding one names the placeholder instead
  (`entries.postgres.port: the value of ${DB_PORT} is not valid here`): decoders quote
  part of a value they reject, YAML up to its first seven characters. Other errors have
  each value replaced with `[REDACTED]`. **From setup on, the passwords are redacted**,
  wherever each came from and with or without an EnvOption: from setup errors and from
  every line the manager, its entries and their drivers log for as long as it runs,
  while the user, host and database stay readable. A redacted error is new, not a wrapper, since a TOML decode
  error kept the expanded source and the PostgreSQL driver's parse error keeps the
  connection string.

  Behaviour changes:

  - **A value escaped or quoted for the file now arrives with its escapes or quotes.**
    Expanded as text, a value was read by the file's syntax, so a `\"` in a
    double-quoted string, a doubled quote in a YAML single-quoted one, or a value
    JSON-encoded to survive the file lost its escapes. A value now goes in as it is: drop
    such workarounds when upgrading.
  - **A default is a value too**, redacted from load errors like one from the
    environment. Escapes in it are no longer read (`"${X:a\tb}"` gives a
    backslash and a `t`), and it cannot hold syntax, such as a quote that opens a string
    for the next placeholder.
  - **In JSON and TOML, placeholders glued to other text outside quotes fail the load**
    (`54${P}`, `${A}${B}`): quote them. In YAML that text is a plain scalar, typed as
    a whole.
  - **A value can no longer inject structure.** A value expanding to `[a, b]` is that
    text, a string; outside quotes, a value that is not a JSON number, boolean or null,
    or a TOML integer or boolean, is a string, which a numeric field rejects; a key from the
    environment is one key, so a dot in it no longer reaches into another table.
  - **A placeholder the file's syntax reads part of fails the load**, naming it: inside
    an escape (`"\u${X}"`, `"\x${X}"`), or in a number written around it (`${X}.5` in
    TOML). Expanded as text, the value built the escape or the number.
  - **A value or a default that is not valid UTF-8 fails the load**, naming its
    variable, instead of reaching the database with its bytes replaced.
  - A YAML alias must repeat its anchor's placeholder as written (`&${A}` … `*${A}`), and
    a placeholder in a YAML tag fails the load.
  - In JSON and TOML, two keys equal but for case, which the decoder matches to one
    field, now fail the load once any EnvOption is set, rather than the last one
    written winning. So does a JSON key written twice in one object, where two objects
    under one key were merged and the last of two values won.
  - A non-empty value that YAML would read as null, such as `null` or `~`, now arrives
    as that string rather than empty.
  - A placeholder in a comment is no longer expanded.
  - The validation error for an unknown entry type no longer quotes the type it got.
  - A failure to create or ping an entry's database is logged once per level by the
    setup that called it, redacted, instead of also by the entry itself.
  - `errors.Is` and `errors.As` on a setup error, and once anything was substituted on a
    load or validation error, reach only an errno or a context error, not the driver's or
    decoder's own error, which can hold a password the driver read itself (`PGPASSWORD`).
    **This applies without an EnvOption too**, as does the redaction of passwords from
    setup errors and logs.

- **An MSSQL named instance written as the host (`srv\INSTANCE`) reaches the driver
  (#89).** The backslash went into the URL's host, escaped, which the driver rejects; the
  instance now goes in the path, where the driver reads it. The driver then finds the
  instance's port through SQL Server Browser (UDP 1434), so the configured `port` is not
  sent with an instance: to connect on a fixed port, write the host without it.
- **An MSSQL host given as an IPv6 address (`fd00::5`) connects.** It went beside its port
  unbracketed, so the driver could not tell the host from the port.
- **An MSSQL entry without `encrypt` connects, encrypted (#88).** The connection string
  wrote it empty, which the driver rejects. Unset now means `true`: the whole session is
  encrypted, a server without encryption is refused, and its certificate is verified
  unless `trust_server_cert` is set, as a self-signed one needs. The driver's own
  default would encrypt at most the login, and none of it when the server answers that
  it has no encryption; write `false` or `disable` to choose less.
- **An MSSQL user, password or database holding URL syntax reaches the server as
  given.** The connection string pasted them in unescaped: `%41` in a password arrived
  as `A`, and `@`, `/` or `%` could make it fail to parse with an error quoting part of
  the password.

## [0.4.0] - 2026-10-12

### Changed

- **Behaviour change: a caller's context now governs the query, not only the wait (#82).**
  Queued queries ran with the worker's own context, so a cancelled or expired caller only
  stopped waiting: the statement ran on, a write the caller gave up on could still commit,
  and against a stalled database every abandoned query held a worker until the TCP
  connection died. A query now runs in a context that ends when its caller's ends, when a
  synchronous caller stops waiting (the 30 s default included), or when the manager shuts
  down; a query whose caller gave up while it was queued is answered with an error and not
  run. Raw rows (`GetRaw`, `GetByIDRaw`, `QueryRaw`, `ExecReturning`) keep that context
  alive until they are closed, through the new `db.RowsAdapter.OnClose`. Batched inserts
  keep the worker's context, since one batch carries several callers' rows.
  Transactions already used the caller's context and are unchanged. **To keep work running
  after its caller's context ends, detach it with `context.WithoutCancel`.** Async callers'
  contexts now bound execution too.

### Added

- `db.RowsAdapter.OnClose(f)` registers a function to run once, after the rows are closed.
  Every function registered runs, last registered first, so a caller's hook never replaces
  the manager's own cleanup.

### Fixed

- A database that stops answering without closing its connection now turns its entry
  unhealthy (#81). The background health check pinged with no deadline, so a stalled
  server blocked the ping, no failure was ever counted, and `Ping` and `HealthStatus`
  reported the entry healthy for as long as the stall lasted. Each ping is now bounded
  by the entry's health interval: a slower ping counts as a failure, and the usual five
  in a row mark the entry unhealthy. The wait is bounded by the health check itself, so a
  driver that blocks past cancellation (go-mssqldb waits for the server to acknowledge it)
  cannot hold the check either, and a stuck ping is never joined by another.

## [0.3.0] - 2026-09-30

### Added

- `migrate/v1` applies versioned SQL migrations with goose (`github.com/pressly/goose/v3`
  v3.28.0). `New(cfg, fsys, opts...)` takes the same `DBConfig` as `db.NewDB` and
  opens a short-lived connection pool of its own, released by `Close`; no `*sql.DB`
  is exposed. `Up`, `Status` and `Version` return Vessel's own `Result` and `Status`
  types, so goose stays out of the public API. `WithVersionTable` renames the
  version table; `WithSlog` sends progress to a `*slog.Logger` with goose's structured
  fields, executed statements at Debug. Only the supplied file system runs:
  goose's process-wide registry of Go migrations is disabled, so a migration another
  component registers for a different database is never applied. Concurrent runs
  against one database are serialized on PostgreSQL (advisory lock) and MySQL
  (lock table); SQLite and MSSQL leave that to the caller. A MySQL configuration without `ParseTime` is refused with
  `ErrMySQLParseTime`, a plugin driver with `ErrUnsupportedDriver`. See
  `docs/MIGRATIONS.md`. (#72)

### Changed

- The README and the specification no longer list schema migrations among what
  Vessel does not do: `migrate/v1` runs migration files the caller writes. Schema
  generated from models remains out of scope.
- `golang.org/x/crypto` and `golang.org/x/text` are raised to the minimum
  versions goose requires.

## [0.2.1] - 2026-09-13

### Added

- `ExecReturning(ctx)` on `InsertBuilder`, `UpdateBuilder`, and
  `DeleteBuilder` executes a mutation configured with `Returning` as a single
  statement and returns the rows as `*RowsAdapter` (PostgreSQL `RETURNING`,
  MSSQL `OUTPUT`). It covers upserts and honors `WithTx`, removing the
  insert-then-select race of fetching by key. MySQL and SQLite return an
  explicit unsupported error without executing the statement. `Exec` still
  rejects `Returning`. Errors reported while reading the returned rows, such
  as a duplicate key, map to `dberror` sentinels like the rest of the driver
  API. (#26)
- `ReturningExecutor`, an optional extension of `DBActions` implemented by the
  built-in drivers and by `DBManager`. Custom `DBActions` implementations opt in
  by adding `ExecReturning(ctx, query, args...)`; the builders return a clear
  error when it is missing. Existing interfaces are unchanged.
- `DBManager.ExecReturning` and `DBManager.ExecReturningAsync` run a
  row-returning mutation on a read-write entry (never a read-only replica) and
  return `*db.RowsAdapter`, via the new `ReqExecReturning` request type. These
  requests are never coalesced by insert batching. If a synchronous
  `ExecReturning` caller cancels or times out, rows that arrive afterwards are
  closed so their connection returns to the pool.
- `DBManager.WithTransaction(ctx, entryName, fn, opts...)` runs a callback
  inside a transaction on a named `readwrite` entry. Every statement issued
  through the callback's `db.Tx`, including `SELECT ... FOR UPDATE`, runs on
  the transaction's connection and bypasses worker queues and read/write
  routing, so multi-statement atomicity and row-lock serialisation are
  available to DBManager users. New sentinel errors `ErrEntryNotFound`,
  `ErrEntryReadOnly`, and `ErrEntryUnhealthy` report entries that cannot host
  a transaction.
- `RawExpr` (`db/v1.RawExpr`, an alias of `pkg/query/condition.RawExpr`)
  marks a trusted SQL expression such as `NOW()` or `counter + 1` in a value
  position. It renders inline instead of binding a parameter in `Set`,
  `SetMap`, `Values`, `ValuesBulk`, `DoUpdateSet`, and `condition.Expr`
  values, with placeholder numbering kept contiguous around it. Same trust
  contract as `ColumnRaw`: trusted or allowlisted SQL only, never user input.
  Empty raw expressions return an error, and `InsertAndFetch` rejects a
  `RawExpr` key value because it cannot fetch the row back by it (#29).
- Upsert conflict predicates: `InsertBuilder.TargetWhere(cond)` renders
  `ON CONFLICT (cols) WHERE <cond>` so upserts can target partial unique
  indexes (the soft-delete uniqueness pattern), and
  `InsertBuilder.UpdateWhere(cond)` renders `DO UPDATE SET ... WHERE <cond>`
  for conditional updates such as expired-claim takeover. Both map to the new
  `options.UpsertOptions.TargetWhere` and `UpdateWhere` fields, work for
  single and bulk upserts on PostgreSQL and SQLite, and return an explicit
  error on MySQL (`ON DUPLICATE KEY UPDATE` supports neither) and when
  `UpdateWhere` is combined with `DoNothing`. On SQLite, a `TargetWhere`
  that binds values returns an error, because SQLite can't match a bound
  value against a partial index predicate. Upserts without predicates render
  unchanged SQL.

### Fixed

- PostgreSQL `UpsertQuery`/`UpsertsQuery` with `Returning` rendered
  `RETURNING` before `ON CONFLICT`, which is invalid SQL. `RETURNING` is now
  rendered after the conflict clause.
- `DBManager.GetRaw`, `GetByIDRaw`, and `QueryRaw` now close rows that arrive
  after a synchronous caller cancels or times out, so their connection returns
  to the pool. Previously each such call left a connection checked out.

## [0.2.0] - 2026-07-08

### Removed

- Removed the scratch working documents `CODE_QUALITY_IMPROVEMENTS.md` and
  `INTEGRATION_TESTS_SETUP.md` from the repository root. Integration test
  setup is covered by `CONTRIBUTING.md` and
  `docs/ENVIRONMENT_VARIABLES.md`.
- Removed the stale developer document `RELEASES.md` (a parallel release
  record that stopped at 0.1.1; release contents live in `CHANGELOG.md`,
  the process in `CONTRIBUTING.md` and the release workflow).
- Removed the unused `RetryMetricsCollector` and `QueryRetryMetrics` types
  from `manager/v1`. They were never wired into any retry path
  (`RecordAttempt` was never called) and had no callers, tests, or docs.
- **Breaking:** removed `DBManager.MultiEntryQuery`,
  `DBManager.QueryWithCustomRetry`, and the `MultiEntryQueryFunc` type.
  Both were near-duplicates of `QueryWithRetry`, which now covers their
  use cases: its callback receives the 1-indexed attempt number
  (`RetryableQueryFunc`), and a custom strategy is passed via
  `QueryWithRetryConfig{Strategy: ...}`. This also removes a bug where
  `MultiEntryQuery` returned a nil error on failure when no logger was
  configured.

### Changed

- Updated indirect dependencies (`golang.org/x/*`, `modernc.org/libc`).
- Rewrote `Agents.md` from scratch: accurate project structure and test
  commands (including the `test` build-tag gotcha), current v0.2.0 API
  facts, task recipes, the release process, and a pitfalls section
  distilled from the bugs fixed in this release. The previous version was
  last updated 2026-03-15 and had drifted from the code.
- Corrected stale documentation: `NewFluentDB` doc examples showed a
  removed two-argument form, `GetByID`/`Query` doc comments described
  wrong return types, `CONTRIBUTING.md` now notes that unit tests require
  the `test` build tag, and the manager guide documents the fail-fast
  config validation.
- Hoisted per-call regular-expression compilation out of hot paths: the
  projection alias pattern in the query builder was compiled once per
  column per query, and the table-name pattern in `SanitizeTableName`
  once per logged query. Both are now compiled once at package init.
- **Breaking:** `DBManager.QueryWithRetry` callbacks now receive the
  1-indexed attempt number: the parameter type changed from
  `func(context.Context) ([]map[string]any, error)` to
  `RetryableQueryFunc`. Existing callbacks compile after adding an
  ignored `_ int` parameter.
- `NewFluentDB` now declares its parameter as the exported `DBActions`
  interface (the query-capable subset shared by `DB` and `Tx`) instead of
  an equivalent anonymous interface literal, removing a type assertion
  that could never fail and giving the public API a documented named
  type. Call sites are unaffected.
- The MySQL DSN builder formats `parseTime` with `strconv.FormatBool`
  instead of `fmt.Sprintf("%t", ...)`. Identical output, idiomatic form.
- Dialect detection in the SQL builder now uses type identity (type
  switches on the concrete dialect types) instead of matching the printed
  type name with `strings.Contains(fmt.Sprintf("%T", d), "MySQL")`. The
  duplicated name-sniffing capability fallback in `CapabilitiesFor` was
  deleted; all built-in dialects implement `CapabilityProvider`, and
  custom dialects that don't now report no capabilities instead of
  capabilities guessed from their type name.
- `GenerateTransactionID` now discards the `crypto/rand.Read` error
  explicitly (`_, _ =`). The call cannot fail on supported Go versions;
  the explicit discard documents that and satisfies errcheck.
- Simplified `SafeLogger.Debug` from `Debug(msg ...string)` to
  `Debug(msg string)`. It no longer logs a fixed `"database debug"`
  message with the caller's text buried in a field; the caller's message
  is now the log message. All callers already passed a single string.

### Fixed

- `Postgres.Commit` and `Postgres.Rollback` now pass the span-derived
  context to the pgx commit/rollback call and to the safe logger, matching
  every other traced method on the driver. Previously they discarded the
  context returned by the tracer, so those operations and their log events
  were not correlated with the span.
- Fixed `QueryWithRetry` and `ExecWithRetry` returning a non-nil error on
  success: the success path wrapped a nil error with `%w`, so every
  successful call reported `query with retry failed: %!w(<nil>)`. Both
  helpers now return a nil error when the operation succeeds.
- Fixed typed scanning (`ScanRowsTo`, `ScanAll`, `ScanOne`) silently
  corrupting numeric columns scanned into `string` struct fields: the
  reflect conversion fast path turned integers into their Unicode code
  point (`int64(65)` became `"A"`). Numeric values are now formatted as
  decimal text (`"65"`).
- Fixed embedded-struct column mapping so a field declared on the outer
  struct shadows a same-named field promoted from an embedded struct,
  matching `encoding/json` depth semantics. Previously the embedded field
  silently won, scanning the column into the wrong field. Same-depth
  collisions between embedded structs are now dropped as ambiguous
  instead of resolving by declaration order.
- Fixed the database manager silencing all driver-level logging: each
  `DBEntry` constructed its `db.DB` with a `nil` logger, so slow-query
  warnings, query errors, and transaction lifecycle events were dropped
  for databases accessed through the manager. The manager's logger is now
  passed through to the driver.
- `ORDER BY` directions are now validated at the SQL-generation layer for
  every entry point: anything other than `ASC`/`DESC` (case-insensitive,
  empty defaults to `ASC`) returns an error instead of being concatenated
  raw into the generated SQL. Previously only the fluent API validated
  directions; direct `DB`/manager calls with hand-built query options
  bypassed the check.
- Manager configuration is now validated fail-fast: entries must have a
  name, a `type` of `readonly` or `readwrite`, and names must be unique.
  Previously an entry with a missing or misspelled type was silently
  dropped at startup, and duplicate names silently overwrote earlier
  entries. Configs that omitted `type` must now set it explicitly.
- `ClassifyError` now prefers typed detection (the `dberror` sentinels
  attached by the drivers' error mappers, and `context.Canceled`) over
  message substring matching, and the string fallbacks were narrowed:
  a bare `near` no longer classifies as a syntax error, a bare `invalid`
  no longer classifies as a validation error, MySQL's `SQL syntax`
  message is now recognized, and a duplicated `connection refused`
  needle was removed.
- `SelectBuilder.Count` now accepts every `COUNT(*)` return type drivers
  produce — including `string`/`[]byte` from text protocols and unsigned
  integers — by reusing the shared numeric coercion helper. Previously
  only `int64`/`int`/`int32`/`float64` were handled and other types
  errored.

## [0.1.3] - 2026-06-18

### Added

- Added manager-level `Upsert` and `UpsertAsync` APIs, including write-worker
  dispatch and coverage for direct execution and insert-batching interaction.
- Added bulk upsert support through `Upserts`, `UpsertsQuery`, fluent
  `InsertBuilder.Upserts`, and manager `Upserts`/`UpsertsAsync`.

### Changed

- Simplified repeated manager write enqueue and synchronous mutation response
  handling while preserving existing public method signatures and behavior.
- Documented manager upsert usage and clarified that `PingAsync` returns an
  immediate error rather than a response channel.

### Fixed

- Removed a stale manager test double with outdated `db.DB` method signatures.
- Corrected manager `Update` and `Delete` examples to match the current
  argument order.
- Preserved pgxpool defaults for omitted PostgreSQL pool settings and made the
  PostgreSQL integration readiness check deterministic.

## [0.1.2] - 2026-06-13

### Fixed

- Scan SQL array columns (e.g. `uuid[]`, `text[]`, `int[]`) into Go slice fields.
  pgx/v5 delivers arrays as `[]interface{}` carrying the driver's native per-element
  type (UUIDs arrive as `[16]byte`); the previous JSON fallback could not map those
  elements onto the destination's element type and failed with errors such as
  `cannot unmarshal array into Go value of type string`. Slice fields are now
  populated element-by-element, reusing the existing scalar/pointer/Scanner rules
  (including the `[16]byte`→UUID-string reformat). Byte slices (`[]byte`) and
  JSON-array strings continue to use the JSON path.

## [0.1.1] - 2026-05-27

### Changed

- Renamed the module and all public documentation to Vessel.
- Updated public import paths to `tounilab.com/vessel`.
- Renamed integration strict-mode environment variable to
  `VESSEL_INTEGRATION_STRICT`.
- Refreshed package documentation, examples, and release automation metadata for
  the Vessel module path.

### Removed

- Removed remaining previous-name references from the Vessel repository with no backward
  compatibility aliases.

## [0.1.0] - 2026-05-23

### Added

- Core `db/v1.DB` interface for context-aware database access:
  - `Get`, `GetRaw`, `GetByID`, `GetByIDRaw`
  - `Insert`, `Inserts`, `Update`, `Delete`, `Exec`
  - `Upsert`
  - query preview methods
  - `Begin`, `WithTransaction`, health checks, pool stats, and close support
- Core `db/v1.Tx` interface for transaction-scoped operations:
  - read, write, upsert, and query preview operations
  - `Savepoint`, `RollbackToSavepoint`, and `ReleaseSavepoint`
  - `Commit` and `Rollback`
- Built-in database support:
  - MySQL
  - PostgreSQL
  - SQLite through the pure-Go `modernc.org/sqlite` driver
  - Microsoft SQL Server
- Fluent query builders:
  - `SelectBuilder`
  - `InsertBuilder`
  - `UpdateBuilder`
  - `DeleteBuilder`
- SQL preview for all fluent builders.
- Parameterized condition DSL with:
  - equality and comparison operators
  - grouped `AND` / `OR` / `NOT`
  - `IN` / `NOT IN`
  - `IS NULL` / `IS NOT NULL`
  - portable case-insensitive search through `ILike`
  - `BETWEEN`
- Projection helpers:
  - `Column`
  - `ColumnAs`
  - `ColumnRaw`
  - `ColumnRawAs`
- Grouped select helpers:
  - `GroupBy`
  - parameterized `Having`
  - trusted raw `HavingRaw`
  - `Count`
  - `CountRaw`
  - `CountQuery`
- Join support with aliases, equality predicates, and additional `JoinOn`
  conditions.
- Dialect-specific SQL generation for:
  - joined `SELECT`
  - joined `UPDATE`
  - joined `DELETE`
  - select pagination
  - mutation `ORDER BY` / `LIMIT` where supported
  - mutation returning/output query preview
- Upsert support:
  - MySQL `ON DUPLICATE KEY UPDATE`
  - PostgreSQL `ON CONFLICT`
  - SQLite `ON CONFLICT`
  - explicit unsupported errors for MSSQL
- Portable create-and-fetch helper through `InsertAndFetch`.
- Typed row scanning:
  - `ScanRowsTo`
  - `ScanAll`
  - `ScanOne`
  - `db` and `json` tag mapping
  - `sql.Null*` support
  - custom scanner support
- Streaming row access through `RowsAdapter`.
- RowsAdapter pooling and managed adapter helpers.
- Transaction options:
  - isolation level
  - read-only transactions
  - variadic options on `Begin` and `WithTransaction`
- Transaction panic handling:
  - callback errors roll back
  - callback panics roll back and return non-nil errors with stack details
  - rollback and commit failures are surfaced
- Transaction savepoints on `Tx`.
- Driver error mapping to Vessel sentinel errors for duplicate key, foreign key,
  syntax, timeout, connection, and cancellation scenarios.
- Explicit mutation returning/output execution rejection to avoid silently
  discarding returned rows.
- OpenTelemetry tracing integration.
- Logger adapters for standard and structured loggers.
- Plugin registry for custom database drivers.
- Plugin conformance helper for validating driver factories.
- Manager package for operational database routing:
  - lifecycle management
  - read/write workers
  - health checks
  - priority selection
  - async APIs
  - opt-in insert batching
  - batching-aware compatible insert routing
- Retry package with fixed, exponential, linear, jitter, and random strategies.
- Docker-backed integration test harness for MySQL, PostgreSQL, SQLite, and
  MSSQL.
- Documentation:
  - README
  - integration setup guide
  - error handling guide
  - manager guide
  - resource pooling guide
  - SQL null type guide
  - portability matrix
  - architecture and specification references
- Benchmarks for query building and typed scanning entry points.

### Dialect Notes

- MySQL supports non-joined mutation `ORDER BY` / `LIMIT`.
- PostgreSQL supports mutation `RETURNING` in query preview.
- MSSQL supports mutation `OUTPUT` in query preview and requires `ORDER BY` for
  offset/fetch pagination.
- SQLite uses the driver name `sqlite` and the pure-Go `modernc.org/sqlite`
  implementation.
- Mutation returning/output execution is intentionally unsupported because
  mutation execution returns `ExecResult`, not rows.
- Raw SQL helpers are explicit caller-owned escape hatches. Values should stay
  parameterized through conditions or raw query arguments.

### Security

- Values are parameterized by default.
- Identifiers are quoted per dialect.
- Identifier quote delimiters are escaped.
- Unsupported SQL operators and unsupported dialect options return explicit
  errors.
- Raw projections, raw HAVING clauses, raw queries, and raw exec statements must
  use trusted or allowlisted SQL.

### Testing

- Unit tests cover builders, dialects, conditions, query options, fluent APIs,
  transactions, row scanning, manager lifecycle, batching, retry behavior, and
  plugin conformance.
- Race test targets cover manager, DB, query, internal builder/dialect, and retry
  packages.
- Integration tests cover regular DB and FluentDB flows against SQLite and the
  Docker-backed MySQL/PostgreSQL/MSSQL matrix.
