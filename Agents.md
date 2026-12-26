# Agents.md — Vessel Database Library

**Project:** Vessel — multi-database SQL toolkit for Go services  
**Language:** Go 1.27.5+  
**Current version:** v0.6.0  
**Last updated:** 2026-12-23

Instructions for AI agents and automation working on this repository.
Human contributors should read [CONTRIBUTING.md](CONTRIBUTING.md); this file
condenses the facts an agent needs to work correctly without re-deriving them.

---

## What Vessel Is

A layered SQL toolkit that sits between raw `database/sql` and a full ORM:
fluent query builders, dialect-aware SQL generation, typed row scanning,
transactions with savepoints, OpenTelemetry tracing, retry helpers, and an
optional manager for read/write routing across multiple databases.

Layering (dependencies flow left to right, never back):

```text
condition DSL → query builder → SQL dialect → driver (MySQL/Postgres/SQLite/MSSQL)
```

Supported dialects: MySQL, PostgreSQL (pgx), SQLite (modernc, pure Go), MSSQL.
New features must work on all four or return an explicit "unsupported" error —
never emit silently broken SQL.

---

## Project Structure

```text
vessel/
├── db/v1/                  # Public driver API
│   ├── db.go               # DB/Tx interfaces, NewDB factory
│   ├── mysql.go, postgres.go, sqlite.go, mssql.go   # Configs + driver impls
│   ├── fluentDB.go         # Fluent builders (Select/Insert/Update/Delete)
│   ├── rows_scanning.go    # Typed scanning (ScanRowsTo, ScanAll, ScanOne)
│   ├── row_adapter.go      # Streaming row access; rows_pool.go = pooling
│   ├── logging.go          # SafeLogger, error classification, sanitizers
│   ├── logger.go           # db.Logger interface; logger_adapters.go
│   ├── transaction.go      # WithTransaction, panic-safe rollback
│   └── dberror/            # Sentinel errors + per-driver error mappers
├── internal/pkg/
│   ├── builder/            # SQL query builder (per-dialect files)
│   ├── sqldialect/         # Dialect quoting/placeholders/capabilities
│   ├── operator/, otel/
├── pkg/
│   ├── query/condition/    # Typed expressions and conditions (Col, Param, Compare,
│   │                       #   Cast, Case, aggregates, windows, Expr, And, Or, In…)
│   ├── query/options/      # QueryOptions (OrderBy, Limit, Returning…)
│   ├── query/definition/   # Driver-name constants
│   └── retry/              # Backoff strategies (fixed/linear/exponential…)
├── manager/v1/             # DBManager: routing, workers, health, batching
│   └── config/             # Manager YAML/JSON/TOML config + validation
├── migrate/v1/             # Versioned SQL migrations through goose
├── tests/                  # Integration tests (build tag: integration)
├── examples/               # Runnable examples
└── docs/                   # Guides (see table at the bottom)
```

---

## Build, Test, Lint

**Unit tests are gated behind the `test` build tag.** A plain `go test ./...`
reports "no test files" — this is the single most common agent mistake here.

```bash
make test                        # unit tests (adds -tags=test)
go test -tags test -race ./...   # equivalent, explicit
make coverage                    # unit tests + coverage report
make lint                        # golangci-lint (40+ linters)
make fmt-check                   # gofumpt verification (stricter than gofmt)

# Integration tests (build tag: integration; SQLite needs no containers)
make integration-test-sqlite
make integration-test-all        # requires Docker (MySQL/Postgres/MSSQL)
DB_TYPE=mysql go test -tags=integration ./tests -run TestIntegration
```

A pre-commit hook runs golangci-lint; commits with lint findings are rejected.
Fix findings rather than suppressing them — staticcheck suggestions
(De Morgan simplifications, `strconv` over `fmt.Sprintf`, etc.) are enforced.

---

## Conventions

**Commits** — `<type>: <Capitalized description>` with types
`feat fix refactor docs test chore perf ci`. Body explains *why*.
One logical change per commit; refactors separate from behavior changes.
Breaking changes use `refactor!:`/`feat!:` and a `BREAKING CHANGE:` footer.

**Changelog** — every user-visible change adds an entry under `## [Unreleased]`
in [CHANGELOG.md](CHANGELOG.md) (Keep a Changelog format) in the same commit.

**TDD** — for bug fixes, write the failing regression test first (RED), then
fix (GREEN). New code targets 80% coverage. Table-driven tests with `t.Run`
subtests; mocks are generated with gomock (`make mocks`).

**API stability** — exported API changes are breaking. Prefer additive
changes; when something must break, migrate all examples/tests in the same
commit and document the migration in the changelog.

---

## Current API Facts

Signatures agents get wrong when trained on older code. The typed-expression
entries are new in v0.6.0.

- `db.NewFluentDB(db)` takes **one** argument (the old `(db, ctx)` form is
  gone; `ctx` goes to terminal calls like `Get(ctx)`).
- `DBManager.QueryWithRetry(ctx, cfg, fn)` — `fn` is
  `func(ctx context.Context, attempt int) ([]map[string]any, error)`.
  `MultiEntryQuery` and `QueryWithCustomRetry` **no longer exist**; pass a
  custom strategy via `QueryWithRetryConfig{Strategy: …}`.
- `SafeLogger.Debug(msg string)` — single message, no variadic strings.
- Manager config is validated fail-fast: every entry needs a unique `name`
  and a `type` of `readonly`/`readwrite`; violations error at load.
- Dialect capabilities come from the `sqldialect.CapabilityProvider`
  interface (`Capabilities()`); dialect identity is checked by **type**,
  never by inspecting `fmt.Sprintf("%T", …)` strings.
- `ORDER BY` directions are validated at the SQL-generation layer:
  only `ASC`/`DESC` (case-insensitive, empty = `ASC`).
- **`condition.Expression` is the one contract for anything that yields or
  compares a value:** `ToSQL(dialect, paramBase) (string, []any, error)`. Every
  condition is one. Table names and target columns stay plain strings.
- **The select list is `[]condition.Expression`** in `DB.Get`, `GetRaw`,
  `GetQuery` and their `DBManager` forms: `condition.Cols("id", "name")` where
  a `[]string` went. `QueryOptions.GroupBy` and `Returning` take the same, and
  `OrderBy.Column` is now `OrderBy.Expr`.
- **Column names are strict.** `Select`, `Column`, `GroupBy`, `OrderBy` and a
  condition's `Column` refuse whitespace, parentheses, commas and semicolons.
  Use `ColumnExpr`, `GroupByExpr` or `OrderByExpr` with a typed expression, or
  `ColumnRaw`/`ColumnRawAs` for trusted SQL.
- **An expression given as a value renders in place** in `Set`, `Values`, `In`,
  `Between` and `Compare`; `condition.Param(v)` always binds.
- `QueryOptions.Having` (the raw string) and `condition.MockCondition` **no
  longer exist**: set `HavingCondition`, and fake a condition with your own
  `ToSQL` or `RawExpr`.
- **A query inside a statement is a `condition.Query`**, made with
  `SelectBuilder.Subquery()` (a frozen copy) or `condition.ValuesTable`. `Exists`,
  `In`, `Set`, `With`, `SelectFrom`, `JoinSubquery`, `JoinLateral`, `UnionAll` and
  `FromSelect` take one: do not reach for `RawExpr` to write a subquery.
- **`v1.Tx` has `LockNamed` and `TryLockNamed`**; row locks are `ForUpdate`,
  `ForShare`, `SkipLocked` and `NoWait` on a SELECT inside a transaction.
- **What a database cannot do at all is `dberror.ErrUnsupported`** (`CopyTo` outside
  PostgreSQL); an expression or clause it cannot render stays
  `condition.ErrUnsupportedFeature`.
- **SQL that only some databases have goes through `QueryRawFor`/`ExecFor`** with a
  `v1.RawBy` keyed by `condition.DialectPostgres` and the others (`"mssql"`, not the
  driver name `"sqlserver"`). `db.Dialect()` returns the same names.
- **Catalog questions have methods:** `TableExists` and `Columns` on `DB`, `Tx` and
  the manager, `DatabaseExists` on `DB` and the manager. Do not query
  `information_schema` by hand. `CreateDatabase` and `DropDatabase` sit beside them.
- Times are UTC on every database: sessions, stored values and values read back.

---

## Task Recipes

### Bug fix

1. Reproduce with a failing test in the affected package (RED).
2. Fix; run `make test && make lint`.
3. Changelog entry + one commit. Update docs if behavior changed.

### New query feature (e.g., a new option)

1. Add the field to `pkg/query/options/`.
2. Add fluent methods in `db/v1/fluentDB.go` (return the builder for chaining).
3. Generate SQL in `internal/pkg/sqldialect/sql_dialect.go`
   (`supportedOptions`); handle per-dialect syntax (MSSQL OFFSET/FETCH…).
4. If a dialect can't support it, return an error wrapping
   `condition.ErrUnsupportedFeature` when the query is built — check via
   `Capabilities()`, and extend the `Capabilities` struct if needed.
5. Test across all four dialects; update `docs/PORTABILITY_MATRIX.md`.

### New expression (function, aggregate, window, …)

1. Implement `ToSQL` in `pkg/query/condition/`, picking the form from
   `dialect.Name()`. The result must be the same on all four databases, or
   `ErrUnsupportedFeature`; an unknown dialect name is refused too.
2. Number placeholders from `paramBase` and return arguments in the order the
   placeholders appear: a later part starts at `paramBase+len(args)`.
3. PostgreSQL cannot infer the type of a parameter that stands alone in a
   function. Go through the package's helpers (`standaloneParam`, `Cast`)
   instead of emitting a bare placeholder.
4. Test the rendering per dialect, then the executed result on all four
   databases with NULL, numeric, text and time parameters: most bugs here
   render plausible SQL that one database refuses or reads differently.
5. Update `docs/OPERATORS_COMPATIBILITY.md` and `docs/PORTABILITY_MATRIX.md`.

### New statement part (a clause that can hold a query)

1. Render it in `internal/pkg/builder/`: `writer.part` numbers the placeholders
   and keeps the arguments in the order of the text. Never search or replace in
   rendered SQL.
2. What rendering depends on beyond the dialect (inside a mutation, in an
   aggregate, the table being changed) goes in `internal/pkg/scope.Scope`,
   carried by the dialect: `cdt.WithScope` to set it, `cdt.ScopeOf` to read it.
3. Test it in every place a query goes (condition, value, FROM, JOIN, WITH,
   union, INSERT source, mutation), with a bound value before and after it.
4. Run it on the four databases. The helpers are `onEveryDatabase`, `fillTable`
   and `read` in `db/v1/composition_integration_test.go`.

### New operator

1. Define in `internal/pkg/operator/`; map per dialect in
   `internal/pkg/sqldialect/`.
2. Expose in `pkg/query/condition/`; test; update
   `docs/OPERATORS_COMPATIBILITY.md`.

### New dialect (rare)

Follow the four existing pairs: config+driver in `db/v1/`, dialect in
`internal/pkg/sqldialect/` (must implement `CapabilityProvider`), builder
support in `internal/pkg/builder/`, error mapper in `db/v1/dberror/`,
integration tests in `tests/`.

---

## Pitfalls (learned the hard way — do not reintroduce)

- **Never `fmt.Errorf("…: %w", err)` outside an `if err != nil` branch.**
  Wrapping nil produces a *non-nil* error (`%!w(<nil>)`). This shipped as a
  real bug in the retry helpers.
- **Never use `reflect.Value.Convert` to turn integers into strings.**
  `int64(65) → "A"` (rune conversion), not `"65"`. Numeric→string scanning
  formats decimal text explicitly (`rows_scanning.go`).
- **Field-map precedence follows `encoding/json`:** shallower (outer) struct
  fields shadow embedded ones; same-depth collisions are dropped as ambiguous.
- **Error classification is typed-first:** check `dberror` sentinels with
  `errors.Is`/`errors.As` before any message-substring matching, and keep
  substring needles narrow (a bare `"invalid"` or `"near"` misclassifies).
- **Identifiers vs values:** values are always parameterized through dialect
  placeholders; identifiers go through `QuoteIdentifier`. Raw helpers
  (`ColumnRaw`, `HavingRaw`, `RawExpr`, raw queries) are caller-owned escape hatches —
  never route user input into them.
- **Compile regexes at package init**, not per call, in hot paths.
- **Don't detect types by their printed names** (`%T` + `strings.Contains`);
  use type switches or an interface method.

---

## Release Process

Releases are tag-driven via `.github/workflows/release.yml`:

1. Retitle `## [Unreleased]` to `## [X.Y.Z] - YYYY-MM-DD` in CHANGELOG.md
   (the workflow fails without a matching section).
2. Merge to `main`, then tag: `git tag -a vX.Y.Z && git push origin vX.Y.Z`.
3. The workflow validates (lint, coverage, SQLite integration), packages a
   source archive, creates the GitHub Release from the changelog section,
   and warms the module proxy.

Breaking changes require at least a minor bump while on v0.x.

---

## Documentation Map

| File | Purpose |
| --- | --- |
| `README.md` | Overview, quick start |
| `CONTRIBUTING.md` | Human contributor guide, test/lint workflow |
| `CHANGELOG.md` | Version history (Keep a Changelog) |
| `docs/ARCHITECTURE.md` | Layering and design notes |
| `docs/SPECIFICATION.md` | What the v0.x public API is expected to do today |
| `docs/FLUENTDB.md` | Fluent builder guide |
| `docs/DB_MANAGER.md` | Manager routing, workers, config |
| `docs/CONFIGURATION.md` / `docs/ENVIRONMENT_VARIABLES.md` | Config reference |
| `docs/ERROR_HANDLING.md` | Sentinel errors, classification |
| `docs/LOGGING.md` / `docs/OBSERVABILITY.md` | Logger adapters, OTel |
| `docs/OPERATORS_COMPATIBILITY.md` / `docs/PORTABILITY_MATRIX.md` | Dialect support tables |
| `docs/RESOURCE_POOLING.md` | RowsAdapter pooling (public feature) |
| `docs/SQL_NULL_TYPES.md` | Null handling in typed scanning |
| `docs/PLUGINS.md` | Custom driver registry |
| `docs/MIGRATIONS.md` | Versioned SQL migrations (`migrate/v1`, goose) |
| `docs/LINTING.md` | Markdown/doc linting tooling |

Update the relevant doc in the same commit as a behavior change — stale
examples in doc comments count as documentation too (`go vet` won't catch
them; reviewers must).
