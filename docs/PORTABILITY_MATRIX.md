# Vessel Portability Matrix

Vessel is portable-first for common SQL and explicit about dialect-specific
behavior. Values are parameterized; identifiers and raw SQL fragments remain
caller-owned inputs and should be trusted or allowlisted.

| Feature | MySQL | PostgreSQL | SQLite | MSSQL |
| --- | --- | --- | --- | --- |
| SELECT builder | Yes | Yes | Yes | Yes |
| WHERE conditions | Yes | Yes | Yes | Yes |
| Parameterized HAVING | Yes | Yes | Yes | Yes |
| Raw HAVING | Yes, trusted SQL | Yes, trusted SQL | Yes, trusted SQL | Yes, trusted SQL |
| Projection aliases | Yes | Yes | Yes | Yes |
| Raw projections | Yes, trusted SQL | Yes, trusted SQL | Yes, trusted SQL | Yes, trusted SQL |
| Raw value expressions (`RawExpr`) | Yes, trusted SQL | Yes, trusted SQL | Yes, trusted SQL | Yes, trusted SQL |
| Joins | Yes | Yes | Yes | Yes |
| Outer join in an UPDATE | Yes | Unsupported, clear error | Unsupported, clear error | Yes |
| Outer join in a DELETE | Yes | Unsupported, clear error | Yes | Yes |
| FULL join | Unsupported, clear error | Yes | Yes | Yes |
| Joined UPDATE | `UPDATE ... JOIN` | `UPDATE ... FROM` | `UPDATE ... FROM` | `UPDATE ... FROM` |
| Joined DELETE | `DELETE t FROM ... JOIN` | `DELETE ... USING` | `_rowid_ IN (SELECT ... JOIN)`, not on a `WITHOUT ROWID` table | `DELETE ... FROM` |
| SELECT limit/offset | `LIMIT/OFFSET` | `LIMIT/OFFSET` | `LIMIT/OFFSET` | `OFFSET/FETCH`, requires `ORDER BY` |
| Mutation order/limit | UPDATE/DELETE without joins | Explicit unsupported errors | Explicit unsupported errors unless supported by runtime build | Explicit unsupported errors |
| INSERT returning preview | Ignored | `RETURNING` | Ignored | `OUTPUT inserted...` |
| UPDATE returning preview | Ignored | `RETURNING` | Ignored | `OUTPUT inserted...` |
| DELETE returning preview | Ignored | `RETURNING` | Ignored | `OUTPUT deleted...` |
| Returning execution (`ExecReturning`) | Unsupported, clear error | `RETURNING` | Unsupported, clear error | `OUTPUT inserted/deleted...`; upsert unsupported |
| Upsert do update | `ON DUPLICATE KEY UPDATE` | `ON CONFLICT DO UPDATE` | `ON CONFLICT DO UPDATE` | Unsupported, clear error |
| Upsert do nothing | no-op duplicate-key update | `ON CONFLICT DO NOTHING` | `ON CONFLICT DO NOTHING` | Unsupported, clear error |
| Upsert conflict target predicate (`TargetWhere`) | Unsupported, clear error | `ON CONFLICT (cols) WHERE ...` | `ON CONFLICT (cols) WHERE ...` without bound values; bound values return a clear error | Unsupported, clear error |
| Upsert conditional update (`UpdateWhere`) | Unsupported, clear error | `DO UPDATE SET ... WHERE ...` | `DO UPDATE SET ... WHERE ...` | Unsupported, clear error |
| Case-insensitive search | `LOWER(col) LIKE LOWER(?)` | `LOWER(col) LIKE LOWER(?)` | `LOWER(col) LIKE LOWER(?)` | `LOWER(col) LIKE LOWER(?)` |
| Array membership | Expand values with `IN` | Expand values with `IN`; use raw SQL for `ANY` | Expand values with `IN` | Expand values with `IN` |
| Window functions (`Over`) | Yes | Yes | Yes | Yes, ordered window required for ranking and offset |
| Latest per group (`RowNumber` + `SelectFrom` or `With`) | Yes | Yes | Yes | Yes |
| Subqueries (`Exists`, `In`, a value) | Yes | Yes | Yes | Yes, not in an aggregate or a grouping key |
| Subquery reading the table being changed | Yes, except with a join, `ORDER BY`/`LIMIT`, several rows, or an upsert that also refers to its row | Yes | Yes, not in a multi-row upsert | Yes |
| Query in FROM or JOIN (`SelectFrom`, `JoinSubquery`) | Yes | Yes | Yes | Yes, every column named |
| `With`, `WithRecursive` | Yes, 1000 levels | Yes | Yes | Outermost statement only, 1000 levels |
| `UnionAll`, `Union` | Yes | Yes | Yes | Yes |
| `INSERT ... SELECT` (`FromSelect`) | Yes | Yes | Yes | Yes, no upsert |
| `ValuesTable` | `VALUES ROW(...)`, 65,535 parameters | `VALUES`, 65,535 parameters | `VALUES`, 32,766 parameters | `VALUES`, 2,098 parameters |
| Lateral join (`JoinLateral`) | `JOIN LATERAL` | `JOIN LATERAL` | Unsupported, clear error | `CROSS APPLY` / `OUTER APPLY` |
| `Incoming` (upsert) | Yes | `excluded` | `excluded` | Unsupported, clear error |
| Row locks (`ForUpdate`, `ForShare`) | Yes | Yes | No-op: one writer at a time | `XLOCK` / `REPEATABLEREAD` table hints |
| Named locks (`LockNamed`) | `GET_LOCK` | Advisory lock | No-op: `TryLockNamed` is always true | `sp_getapplock` |
| Tables and columns (`TableExists`, `Columns`) | Current database, what the user may use | Current schema whatever the user's rights, materialized views too | Main database, names in any case | Current schema, what the user may use |
| Databases (`DatabaseExists`) | What the user may use | Yes | Files beside its own | Yes |
| `CreateDatabase`, `DropDatabase` | Yes; a drop waits for open transactions | Yes; `Force` is `WITH (FORCE)` | Creates and removes a file; not in memory | Yes; `Force` is `SINGLE_USER WITH ROLLBACK IMMEDIATE` |
| Streamed export (`CopyTo`) | Unsupported, clear error | `COPY ... TO STDOUT` | Unsupported, clear error | Unsupported, clear error |
| Typed scanning | `ScanAll` / `ScanOne` | `ScanAll` / `ScanOne` | `ScanAll` / `ScanOne` | `ScanAll` / `ScanOne` |
| Transaction options | `Begin`/`WithTransaction` options | `Begin`/`WithTransaction` options | `Begin`/`WithTransaction` options | `Begin`/`WithTransaction` options |
| Savepoints | `SAVEPOINT` helpers | `SAVEPOINT` helpers | `SAVEPOINT` helpers | `SAVE TRANSACTION`; release unsupported |

## Portable Defaults

- Prefer condition helpers such as `Equal`, `In`, `IsNull`, `IsNotNull`, and
  `ILike` for dynamic values.
- Prefer `Column` and `ColumnAs` for identifiers, and `ColumnExpr` with
  `condition.Compare`/`Param` over raw SQL for computed values.
- Use `ColumnRaw`, `ColumnRawAs`, `HavingRaw`, `RawExpr`, `QueryRaw`, `Exec`,
  and `CopyTo` only for trusted SQL fragments.
- Run a statement written for some databases only with `QueryRawFor` or `ExecFor`,
  which refuse it on the others, instead of `QueryRaw` or `Exec`.
- Use app-generated IDs plus `InsertAndFetch` for portable create-and-fetch
  flows.
- Pass `TransactionOptions` to `Begin` or `WithTransaction` when isolation
  level or read-only behavior matters.

## Explicitly Not Portable

- PostgreSQL arrays and `ANY`.
- PostgreSQL/Timescale `DISTINCT ON`.
- PostgreSQL `COPY` (`CopyTo`). There is no CSV written by vessel instead: it would
  not load back with `COPY ... FROM` as the database's own output does.
- Database-specific casts such as `ip_address::text`.
- Row-returning mutation execution (`ExecReturning`): PostgreSQL `RETURNING`
  and MSSQL `OUTPUT` only.
- MSSQL upsert via `MERGE`.
