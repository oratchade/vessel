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
| Joined UPDATE | `UPDATE ... JOIN` | `UPDATE ... FROM` | `UPDATE ... FROM` | `UPDATE ... FROM` |
| Joined DELETE | `DELETE t FROM ... JOIN` | `DELETE ... USING` | Unsupported | `DELETE ... FROM` |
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
| Latest per group (window + filter) | Raw SQL until subqueries (#54) | Raw SQL until subqueries (#54) | Raw SQL until subqueries (#54) | Raw SQL until subqueries (#54) |
| Typed scanning | `ScanAll` / `ScanOne` | `ScanAll` / `ScanOne` | `ScanAll` / `ScanOne` | `ScanAll` / `ScanOne` |
| Transaction options | `Begin`/`WithTransaction` options | `Begin`/`WithTransaction` options | `Begin`/`WithTransaction` options | `Begin`/`WithTransaction` options |
| Savepoints | `SAVEPOINT` helpers | `SAVEPOINT` helpers | `SAVEPOINT` helpers | `SAVE TRANSACTION`; release unsupported |

## Portable Defaults

- Prefer condition helpers such as `Equal`, `In`, `IsNull`, `IsNotNull`, and
  `ILike` for dynamic values.
- Prefer `Column` and `ColumnAs` for identifiers, and `ColumnExpr` with
  `condition.Compare`/`Param` over raw SQL for computed values.
- Use `ColumnRaw`, `ColumnRawAs`, `HavingRaw`, `RawExpr`, `QueryRaw`, and
  `Exec` only for trusted SQL fragments.
- Use app-generated IDs plus `InsertAndFetch` for portable create-and-fetch
  flows.
- Pass `TransactionOptions` to `Begin` or `WithTransaction` when isolation
  level or read-only behavior matters.

## Explicitly Not Portable

- PostgreSQL arrays and `ANY`.
- PostgreSQL/Timescale `DISTINCT ON`.
- Database-specific casts such as `ip_address::text`.
- Row-returning mutation execution (`ExecReturning`): PostgreSQL `RETURNING`
  and MSSQL `OUTPUT` only.
- MSSQL upsert via `MERGE`.
