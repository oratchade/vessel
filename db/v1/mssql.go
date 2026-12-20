package v1

import (
	"cmp"
	"context"
	"database/sql"
	"fmt"
	"net/url"
	"strconv"
	"strings"
	"time"

	// Import the MSSQL driver
	_ "github.com/denisenkom/go-mssqldb"
	"github.com/denisenkom/go-mssqldb/msdsn"
	"go.opentelemetry.io/otel/codes"
	semconv "go.opentelemetry.io/otel/semconv/v1.37.0"
	"go.opentelemetry.io/otel/trace"

	"tounilab.com/vessel/db/v1/dberror"
	"tounilab.com/vessel/internal/pkg/builder"
	oh "tounilab.com/vessel/internal/pkg/otel"
	"tounilab.com/vessel/internal/pkg/sqldialect"
	cdt "tounilab.com/vessel/pkg/query/condition"
	"tounilab.com/vessel/pkg/query/definition"
	"tounilab.com/vessel/pkg/query/options"
)

// MSSQLConfig holds configuration for connecting to a MSSQL database.
//
// Fields include authentication, network and timeout settings plus pool options.
//
//nolint:revive,tagalign
type MSSQLConfig struct {
	User              string        `json:"user" yaml:"user" toml:"user"`                                                                         // Username for authentication
	Password          string        `json:"password" yaml:"password" toml:"password"`                                                             // Password for authentication
	Host              string        `json:"host" yaml:"host" toml:"host"`                                                                         // Hostname or IP address
	Port              uint16        `json:"port" yaml:"port" toml:"port"`                                                                         // Port number
	Database          string        `json:"database" yaml:"database" toml:"database"`                                                             // Database name
	Encrypt           string        `json:"encrypt,omitempty" yaml:"encrypt,omitempty" toml:"encrypt,omitempty"`                                  // Encryption mode (disable, true, false)
	TrustServerCert   bool          `json:"trust_server_cert,omitempty" yaml:"trust_server_cert,omitempty" toml:"trust_server_cert,omitempty"`    // Trust server certificate
	ConnectionTimeout time.Duration `json:"connection_timeout,omitempty" yaml:"connection_timeout,omitempty" toml:"connection_timeout,omitempty"` // Connection timeout
	ReadTimeout       time.Duration `json:"read_timeout,omitempty" yaml:"read_timeout,omitempty" toml:"read_timeout,omitempty"`                   // Read timeout
	WriteTimeout      time.Duration `json:"write_timeout,omitempty" yaml:"write_timeout,omitempty" toml:"write_timeout,omitempty"`                // Write timeout
	MaxOpenConns      int           `json:"max_open_conns,omitempty" yaml:"max_open_conns,omitempty" toml:"max_open_conns,omitempty"`             // Maximum number of open connections
	MaxIdleConns      int           `json:"max_idle_conns,omitempty" yaml:"max_idle_conns,omitempty" toml:"max_idle_conns,omitempty"`             // Maximum number of idle connections
	ConnMaxLifetime   time.Duration `json:"conn_max_lifetime,omitempty" yaml:"conn_max_lifetime,omitempty" toml:"conn_max_lifetime,omitempty"`    // Maximum lifetime of a connection
}

// Driver returns the name of the database driver to use for this configuration.
//
// string: The name of the database driver to use for this configuration.
func (cfg MSSQLConfig) Driver() string {
	return definition.DriverMSSQL
}

// DSN returns the Data Source Name (DSN) for connecting to the MSSQL database.
//
// This DSN includes the following options:
//
//   - user: the username for authentication
//   - password: the password for authentication
//   - host: the hostname or IP address of the MSSQL server, or server\instance for a
//     named instance, whose port the driver then finds through SQL Server Browser
//   - port: the port number to use for the connection, not sent for a named instance
//   - database: the database name
//   - encrypt: the encryption mode (disable, true, false), true when unset
//   - trustservercertificate: whether to trust the server certificate
//   - connection timeout: the maximum time to wait for a connection to be established
//   - read timeout: the maximum time to wait for a read operation to complete
//   - write timeout: the maximum time to wait for a write operation to complete
//
// Each value is escaped, so a password holding URL syntax reaches the server as given.
func (cfg MSSQLConfig) DSN() string {
	query := url.Values{
		"database": {cfg.Database},
		// Unset means encryption required: the driver's own default encrypts at most
		// the login, and none of it when the server says it has no encryption (#88).
		"encrypt":                {cmp.Or(cfg.Encrypt, "true")},
		"trustservercertificate": {strconv.FormatBool(cfg.TrustServerCert)},
		"connection timeout":     {strconv.Itoa(int(cfg.ConnectionTimeout.Seconds()))},
		"read timeout":           {cfg.ReadTimeout.String()},
		"write timeout":          {cfg.WriteTimeout.String()},
	}
	host, instance := cfg.hostInstance()
	address := hostPort(host, int(cfg.Port))
	if instance != "" {
		// SQL Server Browser gives the instance's port; the driver calls a port given
		// beside an instance a misconfiguration, and builds its SPN from it.
		address = host
	}
	u := &url.URL{
		Scheme:   "sqlserver",
		User:     url.UserPassword(cfg.User, cfg.Password),
		Host:     address,
		Path:     instance,
		RawQuery: query.Encode(),
	}
	return u.String()
}

// MSSQL is a DB implementation for Microsoft SQL Server using database/sql.
type MSSQL struct {
	querier sqlQuerier // Underlying sql.DB connection pool

	queryBuilder builder.QueryBuilder // Query builder for constructing SQL queries
	errorMapper  dberror.ErrorMapper  // Error mapper for standardizing database errors
	safeLogger   *SafeLogger          // SafeLogger for automatic error classification and logging
}

// hostInstance splits Host into the server and a named instance, written
// server\instance; the driver takes the instance as the URL's path (#89).
func (cfg MSSQLConfig) hostInstance() (host, instance string) {
	host, instance, _ = strings.Cut(cfg.Host, `\`)
	return host, instance
}

// Validate refuses a host the SQL Server driver cannot reach, which it would fail on
// with an error naming neither cause, or worse, read as another address. At an IPv6
// address it cannot find a named instance, as it asks SQL Server Browser at host:1434
// joined without brackets, then looks the host up with them kept; and it dials a zoned
// address with the zone dropped, which only a link-local one needs: the loopback or a
// global address routes without it. Any other host must
// come back from the driver's own parser as the host, port and instance configured:
// otherwise it connected elsewhere (how much the URL parser accepts changes between Go
// releases) or failed on a parse error quoting the whole DSN, password included. The
// error names the host only. Opening a manager and migrate.New both call it.
func (cfg MSSQLConfig) Validate() error {
	host, instance := cfg.hostInstance()
	_, ip, ok := ipv6(host)
	switch {
	case ok && instance != "":
		return fmt.Errorf("MSSQL host %s: a named instance cannot be found at an IPv6 address; "+
			"give the instance's port instead", host)
	case ok && needsZone(ip):
		return fmt.Errorf("MSSQL host %s: the SQL Server driver dials an IPv6 address without its zone; "+
			"give an address that needs none", host)
	}
	return cfg.readsBack()
}

// readsBack checks that the driver reads cfg's address back as configured. It parses
// a DSN holding the address alone, so no credential can reach the error.
func (cfg MSSQLConfig) readsBack() error {
	if cfg.Host == "" {
		return nil // the driver's own default, localhost
	}
	host, instance := cfg.hostInstance()
	if addr, _, ok := ipv6(host); ok {
		host = addr
	}
	port := uint64(cfg.Port)
	if instance != "" {
		port = 0 // not sent beside an instance
	}
	parsed, _, err := msdsn.Parse(MSSQLConfig{Host: cfg.Host, Port: cfg.Port, Encrypt: "true"}.DSN())
	if err != nil || parsed.Host != host || parsed.Port != port || parsed.Instance != instance {
		return fmt.Errorf("MSSQL host %q: the SQL Server driver does not read it as written; "+
			"check its spelling", cfg.Host)
	}
	return nil
}

// newMSSQL initializes a new MSSQL connection using the provided config.
func newMSSQL(cfg MSSQLConfig, logger Logger) (*MSSQL, error) {
	if err := cfg.Validate(); err != nil {
		return nil, err
	}
	dsn := cfg.DSN()

	db, err := sql.Open("sqlserver", dsn)
	if err != nil {
		return nil, fmt.Errorf("failed to open MSSQL connection: %w", err)
	}

	db.SetMaxOpenConns(cfg.MaxOpenConns)
	db.SetMaxIdleConns(cfg.MaxIdleConns)
	db.SetConnMaxLifetime(cfg.ConnMaxLifetime)

	if err := db.Ping(); err != nil {
		return nil, fmt.Errorf("failed to ping MSSQL: %w", err)
	}

	return &MSSQL{
		querier:      db,
		queryBuilder: builder.NewMSSQLQueryBuilder(sqldialect.MSSQLDialect{}),
		errorMapper:  dberror.GetMapper(definition.DriverMSSQL),
		safeLogger:   NewSafeLogger(logger),
	}, nil
}

func mssqlCfgToDB(cfg DBConfig, logger Logger) (*MSSQL, error) {
	switch c := cfg.(type) {
	case MSSQLConfig:
		return newMSSQL(c, logger)
	case *MSSQLConfig:
		return newMSSQL(*c, logger)
	default:
		return nil, fmt.Errorf("unsupported mssql config type: %T", cfg)
	}
}

// MSSQLCfgToDB is an exported version of mssqlCfgToDB for use by plugin implementations.
// Plugin authors can use this to reuse the MSSQL driver implementation.
// The config type must be MSSQLConfig or *MSSQLConfig.
func MSSQLCfgToDB(cfg DBConfig, logger Logger) (DB, error) {
	db, err := mssqlCfgToDB(cfg, logger)
	if err != nil {
		return nil, redactConfigError(err, cfg)
	}
	return db, nil
}

func (m *MSSQL) PoolStats() (*PoolStatistics, error) {
	sqlDB, ok := m.querier.(*sql.DB)
	if !ok {
		return nil, fmt.Errorf("mssql.PoolStats: underlying db is not *sql.DB")
	}

	stats := sqlDB.Stats()
	return &PoolStatistics{
		OpenConnections:    stats.OpenConnections,
		InUse:              stats.InUse,
		Idle:               stats.Idle,
		MaxOpenConnections: stats.MaxOpenConnections,
		WaitCount:          stats.WaitCount,
		WaitDuration:       stats.WaitDuration,
		MaxIdleClosed:      stats.MaxIdleClosed,
		MaxIdleTimeClosed:  stats.MaxIdleTimeClosed,
		MaxLifetimeClosed:  stats.MaxLifetimeClosed,
	}, nil
}

//nolint:dupl
func (m *MSSQL) Ping(ctx context.Context) error {
	c, span := oh.UseTracer(ctx, "mssql.Ping",
		trace.WithSpanKind(trace.SpanKindClient),
		trace.WithAttributes(
			semconv.DBSystemNameMicrosoftSQLServer,
			semconv.DBOperationName("ping"),
		))
	defer span.End()
	sqlDB, ok := m.querier.(*sql.DB)
	if !ok {
		err := fmt.Errorf("mssql.Ping: underlying db is not *sql.DB")
		span.RecordError(err)
		span.SetStatus(codes.Error, err.Error())
		return err
	}
	err := sqlDB.PingContext(c)
	if err != nil {
		err := fmt.Errorf("mssql.Ping: failed to ping database: %w", err)
		span.RecordError(err)
		span.SetStatus(codes.Error, err.Error())
		m.safeLogger.Error(err)
		return err
	}
	span.SetStatus(codes.Ok, "ping successful")
	return nil
}

func (m *MSSQL) Begin(ctx context.Context, opts ...TransactionOptions) (Tx, error) {
	txOpts := firstTransactionOptions(opts)
	c, span := oh.UseTracer(ctx, "mssql.Begin",
		trace.WithSpanKind(trace.SpanKindClient),
		trace.WithAttributes(
			semconv.DBSystemNameMicrosoftSQLServer,
			semconv.DBOperationName("begin"),
		))
	defer span.End()
	sqlDB, ok := m.querier.(*sql.DB)
	if !ok {
		err := fmt.Errorf("mssql.Begin: underlying db is not *sql.DB")
		span.RecordError(err)
		span.SetStatus(codes.Error, err.Error())
		m.safeLogger.QueryError(c, "mssql", "begin", "", 0, err)
		return nil, err
	}
	t, err := sqlDB.BeginTx(c, &sql.TxOptions{Isolation: txOpts.Isolation, ReadOnly: txOpts.ReadOnly})
	if err != nil {
		err := fmt.Errorf("mssql.Begin: failed to begin transaction: %w", err)
		span.RecordError(err)
		span.SetStatus(codes.Error, err.Error())
		m.safeLogger.QueryError(c, "mssql", "begin", "", 0, err)
		return nil, err
	}

	span.SetStatus(codes.Ok, "transaction begun")
	m.safeLogger.TransactionSuccess(c, "mssql", "begin")
	return &MSSQL{
		querier: t,

		queryBuilder: m.queryBuilder,
		safeLogger:   m.safeLogger,
		errorMapper:  m.errorMapper,
	}, nil
}

func (m *MSSQL) GetQuery(
	table string,
	columns []cdt.Expression,
	joins []cdt.Join,
	conditions cdt.Condition,
	opts *options.QueryOptions,
) (string, []any, error) {
	o := dbOpts{
		builder:     m.queryBuilder,
		querier:     utcQuerier{m.querier},
		errorMapper: m.errorMapper,
	}
	return getQuery(table, columns, joins, conditions, opts, o)
}

func (m *MSSQL) Get(
	ctx context.Context,
	table string,
	columns []cdt.Expression,
	joins []cdt.Join,
	conditions cdt.Condition,
	opts *options.QueryOptions,
) ([]map[string]any, error) {
	startTime := time.Now()
	c, span := oh.UseTracer(ctx, "mssql.Get",
		trace.WithSpanKind(trace.SpanKindClient),
		trace.WithAttributes(
			semconv.DBSystemNameMicrosoftSQLServer,
			semconv.DBOperationName("select"),
			semconv.DBCollectionName(table),
		))
	defer span.End()
	o := dbOpts{
		builder:     m.queryBuilder,
		querier:     utcQuerier{m.querier},
		errorMapper: m.errorMapper,
	}
	results, err := get(c, table, columns, joins, conditions, opts, o)
	duration := time.Since(startTime)

	if err != nil {
		span.RecordError(err)
		span.SetStatus(codes.Error, err.Error())
		m.safeLogger.QueryError(c, "mssql", "select", table, duration, err)
		return results, err
	}

	span.SetStatus(codes.Ok, "get successful")
	m.safeLogger.QuerySuccess(c, "mssql", "select", table, duration, len(results))
	return results, nil
}

func (m *MSSQL) GetRaw(
	ctx context.Context,
	table string,
	columns []cdt.Expression,
	joins []cdt.Join,
	conditions cdt.Condition,
	opts *options.QueryOptions,
) (*RowsAdapter, error) {
	startTime := time.Now()
	c, span := oh.UseTracer(ctx, "mssql.GetRaw",
		trace.WithSpanKind(trace.SpanKindClient),
		trace.WithAttributes(
			semconv.DBSystemNameMicrosoftSQLServer,
			semconv.DBOperationName("select"),
			semconv.DBCollectionName(table),
		))
	defer span.End()
	o := dbOpts{
		builder:     m.queryBuilder,
		querier:     utcQuerier{m.querier},
		errorMapper: m.errorMapper,
	}
	results, err := getRaw(c, table, columns, joins, conditions, opts, o)
	duration := time.Since(startTime)

	if err != nil {
		span.RecordError(err)
		span.SetStatus(codes.Error, err.Error())
		m.safeLogger.QueryError(c, "mssql", "select", table, duration, err)
		return results, err
	}

	span.SetStatus(codes.Ok, "getRaw successful")
	m.safeLogger.QuerySuccess(c, "mssql", "select", table, duration, -1)
	return results, nil
}

func (m *MSSQL) GetByIDQuery(
	table string,
	id any,
	joins []cdt.Join,
	opts *options.QueryOptions,
) (string, []any, error) {
	o := dbOpts{
		builder:     m.queryBuilder,
		querier:     utcQuerier{m.querier},
		errorMapper: m.errorMapper,
	}
	return getByIDQuery(table, id, joins, opts, o)
}

func (m *MSSQL) GetByID(
	ctx context.Context,
	table string,
	id any,
	joins []cdt.Join,
	opts *options.QueryOptions,
) ([]map[string]any, error) {
	startTime := time.Now()
	c, span := oh.UseTracer(ctx, "mssql.GetByID",
		trace.WithSpanKind(trace.SpanKindClient),
		trace.WithAttributes(
			semconv.DBSystemNameMicrosoftSQLServer,
			semconv.DBOperationName("select"),
			semconv.DBCollectionName(table),
		))
	defer span.End()
	o := dbOpts{
		builder:     m.queryBuilder,
		querier:     utcQuerier{m.querier},
		errorMapper: m.errorMapper,
	}
	results, err := getByID(c, table, id, joins, opts, o)
	duration := time.Since(startTime)

	if err != nil {
		span.RecordError(err)
		span.SetStatus(codes.Error, err.Error())
		m.safeLogger.QueryError(c, "mssql", "select", table, duration, err)
		return results, err
	}

	span.SetStatus(codes.Ok, "getByID successful")
	m.safeLogger.QuerySuccess(c, "mssql", "select", table, duration, len(results))
	return results, nil
}

func (m *MSSQL) GetByIDRaw(
	ctx context.Context,
	table string,
	id any,
	joins []cdt.Join,
	opts *options.QueryOptions,
) (*RowsAdapter, error) {
	startTime := time.Now()
	c, span := oh.UseTracer(ctx, "mssql.GetByIDRaw",
		trace.WithSpanKind(trace.SpanKindClient),
		trace.WithAttributes(
			semconv.DBSystemNameMicrosoftSQLServer,
			semconv.DBOperationName("select"),
			semconv.DBCollectionName(table),
		))
	defer span.End()
	o := dbOpts{
		builder:     m.queryBuilder,
		querier:     utcQuerier{m.querier},
		errorMapper: m.errorMapper,
	}
	results, err := getByIDRaw(c, table, id, joins, opts, o)
	duration := time.Since(startTime)
	if err != nil {
		span.RecordError(err)
		span.SetStatus(codes.Error, err.Error())
		m.safeLogger.QueryError(c, "mssql", "select", table, duration, err)
		return results, err
	}

	span.SetStatus(codes.Ok, "getByIDRaw successful")
	m.safeLogger.QuerySuccess(c, "mssql", "select", table, duration, -1)
	return results, nil
}

func (m *MSSQL) InsertQuery(
	table string,
	data map[string]any,
	opts *options.QueryOptions,
) (string, []any, error) {
	o := dbOpts{
		builder:     m.queryBuilder,
		querier:     utcQuerier{m.querier},
		errorMapper: m.errorMapper,
	}
	return insertQuery(table, data, opts, o)
}

//nolint:dupl
func (m *MSSQL) Insert(
	ctx context.Context,
	table string,
	data map[string]any,
	opts *options.QueryOptions,
) (*ExecResult, error) {
	startTime := time.Now()
	c, span := oh.UseTracer(ctx, "mssql.Insert",
		trace.WithSpanKind(trace.SpanKindClient),
		trace.WithAttributes(
			semconv.DBSystemNameMicrosoftSQLServer,
			semconv.DBOperationName("insert"),
			semconv.DBCollectionName(table),
		))
	defer span.End()
	o := dbOpts{
		builder:     m.queryBuilder,
		querier:     utcQuerier{m.querier},
		errorMapper: m.errorMapper,
	}
	result, err := insert(c, table, data, opts, o)
	duration := time.Since(startTime)

	if err != nil {
		span.RecordError(err)
		span.SetStatus(codes.Error, err.Error())
		m.safeLogger.QueryError(c, "msql", "insert", table, duration, err)
		return result, err
	}

	span.SetStatus(codes.Ok, "insert successful")

	rowsAffected := int(0)
	if result != nil {
		rowsAffected = int(result.RowsAffected)
	}
	m.safeLogger.QuerySuccess(c, "mssql", "insert", table, duration, rowsAffected)
	return result, nil
}

func (m *MSSQL) InsertsQuery(
	table string,
	data []map[string]any,
	opts *options.QueryOptions,
) (string, []any, error) {
	o := dbOpts{
		builder:     m.queryBuilder,
		querier:     utcQuerier{m.querier},
		errorMapper: m.errorMapper,
	}
	return insertsQuery(table, data, opts, o)
}

//nolint:dupl
func (m *MSSQL) Inserts(
	ctx context.Context,
	table string,
	data []map[string]any,
	opts *options.QueryOptions,
) (*ExecResult, error) {
	startTime := time.Now()
	c, span := oh.UseTracer(ctx, "mssql.Inserts",
		trace.WithSpanKind(trace.SpanKindClient),
		trace.WithAttributes(
			semconv.DBSystemNameMicrosoftSQLServer,
			semconv.DBOperationName("insert"),
			semconv.DBCollectionName(table),
		))
	defer span.End()
	o := dbOpts{
		builder:     m.queryBuilder,
		querier:     utcQuerier{m.querier},
		errorMapper: m.errorMapper,
	}
	result, err := inserts(c, table, data, opts, o)
	duration := time.Since(startTime)

	if err != nil {
		span.RecordError(err)
		span.SetStatus(codes.Error, err.Error())
		m.safeLogger.QueryError(c, "mssql", "insert", table, duration, err)
		return result, err
	}

	span.SetStatus(codes.Ok, "inserts successful")

	rowsAffected := int(0)
	if result != nil {
		rowsAffected = int(result.RowsAffected)
	}
	m.safeLogger.QuerySuccess(c, "mssql", "insert", table, duration, rowsAffected)
	return result, nil
}

// UpsertQuery returns a clear unsupported error for MSSQL.
func (m *MSSQL) UpsertQuery(
	table string,
	data map[string]any,
	upsertOpts *options.UpsertOptions,
	opts *options.QueryOptions,
) (string, []any, error) {
	o := dbOpts{
		builder:     m.queryBuilder,
		querier:     utcQuerier{m.querier},
		errorMapper: m.errorMapper,
	}
	return upsertQuery(table, data, upsertOpts, opts, o)
}

// UpsertsQuery returns a clear unsupported error for MSSQL.
func (m *MSSQL) UpsertsQuery(
	table string,
	data []map[string]any,
	upsertOpts *options.UpsertOptions,
	opts *options.QueryOptions,
) (string, []any, error) {
	o := dbOpts{
		builder:     m.queryBuilder,
		querier:     utcQuerier{m.querier},
		errorMapper: m.errorMapper,
	}
	return upsertsQuery(table, data, upsertOpts, opts, o)
}

// Upsert returns a clear unsupported error for MSSQL.
//
//nolint:dupl
func (m *MSSQL) Upsert(
	ctx context.Context,
	table string,
	data map[string]any,
	upsertOpts *options.UpsertOptions,
	opts *options.QueryOptions,
) (*ExecResult, error) {
	startTime := time.Now()
	c, span := oh.UseTracer(ctx, "mssql.Upsert",
		trace.WithSpanKind(trace.SpanKindClient),
		trace.WithAttributes(
			semconv.DBSystemNameMicrosoftSQLServer,
			semconv.DBOperationName("upsert"),
			semconv.DBCollectionName(table),
		))
	defer span.End()
	o := dbOpts{
		builder:     m.queryBuilder,
		querier:     utcQuerier{m.querier},
		errorMapper: m.errorMapper,
	}
	result, err := upsert(c, table, data, upsertOpts, opts, o)
	duration := time.Since(startTime)
	if err != nil {
		span.RecordError(err)
		span.SetStatus(codes.Error, err.Error())
		m.safeLogger.QueryError(c, "mssql", "upsert", table, duration, err)
		return result, err
	}
	span.SetStatus(codes.Ok, "upsert successful")
	rowsAffected := int(0)
	if result != nil {
		rowsAffected = int(result.RowsAffected)
	}
	m.safeLogger.QuerySuccess(c, "mssql", "upsert", table, duration, rowsAffected)
	return result, nil
}

// Upserts returns a clear unsupported error for MSSQL.
//
//nolint:dupl
func (m *MSSQL) Upserts(
	ctx context.Context,
	table string,
	data []map[string]any,
	upsertOpts *options.UpsertOptions,
	opts *options.QueryOptions,
) (*ExecResult, error) {
	startTime := time.Now()
	c, span := oh.UseTracer(ctx, "mssql.Upserts",
		trace.WithSpanKind(trace.SpanKindClient),
		trace.WithAttributes(
			semconv.DBSystemNameMicrosoftSQLServer,
			semconv.DBOperationName("upsert"),
			semconv.DBCollectionName(table),
		))
	defer span.End()
	o := dbOpts{
		builder:     m.queryBuilder,
		querier:     utcQuerier{m.querier},
		errorMapper: m.errorMapper,
	}
	result, err := upserts(c, table, data, upsertOpts, opts, o)
	duration := time.Since(startTime)
	if err != nil {
		span.RecordError(err)
		span.SetStatus(codes.Error, err.Error())
		m.safeLogger.QueryError(c, "mssql", "upsert", table, duration, err)
		return result, err
	}
	span.SetStatus(codes.Ok, "upserts successful")
	rowsAffected := int(0)
	if result != nil {
		rowsAffected = int(result.RowsAffected)
	}
	m.safeLogger.QuerySuccess(c, "mssql", "upsert", table, duration, rowsAffected)
	return result, nil
}

func (m *MSSQL) UpdateQuery(
	table string,
	data map[string]any,
	joins []cdt.Join,
	conditions cdt.Condition,
	opts *options.QueryOptions,
) (string, []any, error) {
	o := dbOpts{
		builder:     m.queryBuilder,
		querier:     utcQuerier{m.querier},
		errorMapper: m.errorMapper,
	}
	return updateQuery(table, data, joins, conditions, opts, o)
}

func (m *MSSQL) Update(
	ctx context.Context,
	table string,
	data map[string]any,
	joins []cdt.Join,
	conditions cdt.Condition,
	opts *options.QueryOptions,
) (*ExecResult, error) {
	startTime := time.Now()
	c, span := oh.UseTracer(ctx, "mssql.Update",
		trace.WithSpanKind(trace.SpanKindClient),
		trace.WithAttributes(
			semconv.DBSystemNameMicrosoftSQLServer,
			semconv.DBOperationName("update"),
			semconv.DBCollectionName(table),
		))
	defer span.End()
	o := dbOpts{
		builder:     m.queryBuilder,
		querier:     utcQuerier{m.querier},
		errorMapper: m.errorMapper,
	}
	result, err := update(c, table, data, joins, conditions, opts, o)
	duration := time.Since(startTime)

	if err != nil {
		span.RecordError(err)
		span.SetStatus(codes.Error, err.Error())
		m.safeLogger.QueryError(c, "mssql", "update", table, duration, err)
		return result, err
	}

	span.SetStatus(codes.Ok, "update successful")

	rowsAffected := int(0)
	if result != nil {
		rowsAffected = int(result.RowsAffected)
	}
	m.safeLogger.QuerySuccess(c, "mssql", "update", table, duration, rowsAffected)
	return result, nil
}

func (m *MSSQL) DeleteQuery(
	table string,
	joins []cdt.Join,
	conditions cdt.Condition,
	opts *options.QueryOptions,
) (string, []any, error) {
	o := dbOpts{
		builder:     m.queryBuilder,
		querier:     utcQuerier{m.querier},
		errorMapper: m.errorMapper,
	}
	return deleteQuery(table, joins, conditions, opts, o)
}

//nolint:dupl
func (m *MSSQL) Delete(
	ctx context.Context,
	table string,
	joins []cdt.Join,
	conditions cdt.Condition,
	opts *options.QueryOptions,
) (*ExecResult, error) {
	startTime := time.Now()
	c, span := oh.UseTracer(ctx, "mssql.Delete",
		trace.WithSpanKind(trace.SpanKindClient),
		trace.WithAttributes(
			semconv.DBSystemNameMicrosoftSQLServer,
			semconv.DBOperationName("delete"),
			semconv.DBCollectionName(table),
		))
	defer span.End()
	o := dbOpts{
		builder:     m.queryBuilder,
		querier:     utcQuerier{m.querier},
		errorMapper: m.errorMapper,
	}
	result, err := delete(c, table, joins, conditions, opts, o)
	duration := time.Since(startTime)

	if err != nil {
		span.RecordError(err)
		span.SetStatus(codes.Error, err.Error())
		m.safeLogger.QueryError(c, "mssql", "delete", table, duration, err)
		return result, err
	}

	span.SetStatus(codes.Ok, "delete successful")

	rowsAffected := int(0)
	if result != nil {
		rowsAffected = int(result.RowsAffected)
	}
	m.safeLogger.QuerySuccess(c, "mssql", "delete", table, duration, rowsAffected)
	return result, nil
}

func (m *MSSQL) Query(
	ctx context.Context,
	query string,
	args ...any,
) ([]map[string]any, error) {
	startTime := time.Now()
	c, span := oh.UseTracer(ctx, "mssql.Query",
		trace.WithSpanKind(trace.SpanKindClient),
		trace.WithAttributes(
			semconv.DBSystemNameMicrosoftSQLServer,
			semconv.DBOperationName("query"),
		))
	defer span.End()
	rows, err := m.querier.QueryContext(c, query, utcTimes(args)...)
	if err != nil {
		err := fmt.Errorf("mssql.Query: failed to execute query: %w", m.errorMapper.MapError(err))
		span.RecordError(err)
		span.SetStatus(codes.Error, err.Error())
		m.safeLogger.Error(err)
		return nil, err
	}
	defer func() {
		if err := rows.Close(); err != nil {
			m.safeLogger.Error(fmt.Errorf("mssql.Query: failed to close rows: %w", err))
		}
	}()

	cols, err := rows.Columns()
	if err != nil {
		err := fmt.Errorf("mssql.Query: failed to get columns: %w", err)
		span.RecordError(err)
		span.SetStatus(codes.Error, err.Error())
		m.safeLogger.Error(err)
		return nil, err
	}

	results, err := scanRows(rows, cols)
	if err != nil {
		span.RecordError(err)
		span.SetStatus(codes.Error, err.Error())

		m.safeLogger.Error(fmt.Errorf("mssql.Query: failed to scan rows: %w", err))
		return results, err
	}

	duration := time.Since(startTime)
	span.SetStatus(codes.Ok, "query executed")
	m.safeLogger.QuerySuccess(c, "mssql", "query", "", duration, len(results))
	return results, nil
}

func (m *MSSQL) QueryRaw(ctx context.Context, query string, args ...any) (*RowsAdapter, error) {
	startTime := time.Now()
	c, span := oh.UseTracer(ctx, "mssql.QueryRaw",
		trace.WithSpanKind(trace.SpanKindClient),
		trace.WithAttributes(
			semconv.DBSystemNameMicrosoftSQLServer,
			semconv.DBOperationName("query"),
		))
	defer span.End()
	rows, err := m.querier.QueryContext(c, query, utcTimes(args)...)
	if err != nil {
		err := fmt.Errorf("mssql.QueryRaw: failed to execute query: %w", m.errorMapper.MapError(err))
		span.RecordError(err)
		span.SetStatus(codes.Error, err.Error())
		m.safeLogger.Error(err)
		return nil, err
	}

	ra, err := newRowsAdapter(rows)
	if err != nil {
		err := fmt.Errorf("mssql.QueryRaw: failed to create rows adapter: %w", err)
		span.RecordError(err)
		span.SetStatus(codes.Error, err.Error())
		m.safeLogger.Error(err)
		return nil, err
	}

	duration := time.Since(startTime)
	span.SetStatus(codes.Ok, "query executed")
	m.safeLogger.QuerySuccess(c, "mssql", "query", "", duration, -1)
	return ra, nil
}

func (m *MSSQL) Exec(
	ctx context.Context,
	query string,
	values ...any,
) (*ExecResult, error) {
	startTime := time.Now()
	c, span := oh.UseTracer(ctx, "mssql.Exec",
		trace.WithSpanKind(trace.SpanKindClient),
		trace.WithAttributes(
			semconv.DBSystemNameMicrosoftSQLServer,
			semconv.DBOperationName("exec"),
		))
	defer span.End()
	result, err := m.querier.ExecContext(c, query, utcTimes(values)...)
	if err != nil {
		err := fmt.Errorf("mssql.Exec: failed to execute query: %w", m.errorMapper.MapError(err))
		span.RecordError(err)
		span.SetStatus(codes.Error, err.Error())
		m.safeLogger.Error(err)
		return nil, err
	}

	execResult, err := fromSQLResult(result)
	if err != nil {
		span.RecordError(err)
		span.SetStatus(codes.Error, err.Error())
		m.safeLogger.Error(err)
		return nil, fmt.Errorf("mssql.Exec: %w", err)
	}
	duration := time.Since(startTime)

	span.SetStatus(codes.Ok, "exec completed")
	rowsAffected := int(0)
	if execResult != nil {
		rowsAffected = int(execResult.RowsAffected)
	}
	m.safeLogger.QuerySuccess(c, "mssql", "exec", "", duration, rowsAffected)
	return execResult, nil
}

// ExecReturning implements ReturningExecutor for mutations with an OUTPUT
// clause and streams the returned rows, mapping errors reported while reading them.
func (m *MSSQL) ExecReturning(ctx context.Context, query string, args ...any) (*RowsAdapter, error) {
	if err := rejectUnsupportedReturningExecution("mssql", sqldialect.MSSQLDialect{}); err != nil {
		return nil, err
	}
	rows, err := m.QueryRaw(ctx, query, args...)
	if err != nil {
		return nil, err
	}
	return mapRowErrors(rows, m.errorMapper), nil
}

func (m *MSSQL) Explain(
	ctx context.Context,
	query string,
	args ...any,
) (*RowsAdapter, error) {
	c, span := oh.UseTracer(ctx, "mssql.Explain",
		trace.WithSpanKind(trace.SpanKindClient),
		trace.WithAttributes(
			semconv.DBSystemNameMicrosoftSQLServer,
			semconv.DBOperationName("explain"),
		))
	defer span.End()
	explainQuery := "SET STATISTICS SHOWPLAN_TEXT ON; " + query + " SET STATISTICS SHOWPLAN_TEXT OFF;"
	rows, err := m.QueryRaw(c, explainQuery, args...)
	if err != nil {
		err := fmt.Errorf("mssql.Explain: failed to execute explain query: %w", err)
		span.RecordError(err)
		span.SetStatus(codes.Error, err.Error())
		m.safeLogger.Error(err)
		return nil, err
	}

	span.SetStatus(codes.Ok, "explain executed")
	m.safeLogger.Debug("mssql.Explain: explain query executed successfully")
	return rows, nil
}

//nolint:dupl
func (m *MSSQL) WithTransaction(ctx context.Context, fn func(tx Tx) error, opts ...TransactionOptions) error {
	c, span := oh.UseTracer(ctx, "mssql.WithTransaction",
		trace.WithSpanKind(trace.SpanKindClient),
		trace.WithAttributes(
			semconv.DBSystemNameMicrosoftSQLServer,
			semconv.DBOperationName("transaction"),
		))
	defer span.End()
	tx, err := m.Begin(c, opts...)
	if err != nil {
		err := fmt.Errorf("mssql.WithTransaction: failed to begin transaction: %w", err)
		span.RecordError(err)
		span.SetStatus(codes.Error, err.Error())
		return err
	}

	err = runTransaction(c, "mssql.WithTransaction", tx, fn)
	if err != nil {
		span.RecordError(err)
		span.SetStatus(codes.Error, err.Error())
		m.safeLogger.Error(err)
		return err
	}
	span.SetStatus(codes.Ok, "transaction committed")
	return nil
}

// Close closes the MSSQL database connection.
func (m *MSSQL) Close() error {
	if m.querier == nil {
		return nil
	}
	sqlDB, ok := m.querier.(*sql.DB)
	if !ok {
		return fmt.Errorf("mssql.Close: underlying db is not *sql.DB")
	}
	err := sqlDB.Close()
	if err != nil {
		return fmt.Errorf("mssql.Close: failed to close database: %w", err)
	}
	return nil
}

//nolint:dupl
func (m *MSSQL) Commit(ctx context.Context) error {
	startTime := time.Now()
	_, span := oh.UseTracer(ctx, "mssql.Commit",
		trace.WithSpanKind(trace.SpanKindClient),
		trace.WithAttributes(
			semconv.DBSystemNameMicrosoftSQLServer,
			semconv.DBOperationName("commit"),
		))
	defer span.End()
	sqlTX, ok := m.querier.(*sql.Tx)
	if !ok {
		err := fmt.Errorf("mssql.Commit: underlying db is not *sql.Tx")
		span.RecordError(err)
		span.SetStatus(codes.Error, err.Error())
		m.safeLogger.QueryError(ctx, "mssql", "commit", "", 0, err)
		return err
	}
	if err := sqlTX.Commit(); err != nil {
		duration := time.Since(startTime)
		err := fmt.Errorf("mssql.Commit: failed to commit transaction: %w", err)
		span.RecordError(err)
		span.SetStatus(codes.Error, err.Error())
		m.safeLogger.QueryError(ctx, "mssql", "commit", "", duration, err)
		return err
	}

	span.SetStatus(codes.Ok, "transaction committed")
	m.safeLogger.TransactionSuccess(ctx, "mssql", "commit")
	return nil
}

//nolint:dupl
func (m *MSSQL) Rollback(ctx context.Context) error {
	startTime := time.Now()
	_, span := oh.UseTracer(ctx, "mssql.Rollback",
		trace.WithSpanKind(trace.SpanKindClient),
		trace.WithAttributes(
			semconv.DBSystemNameMicrosoftSQLServer,
			semconv.DBOperationName("rollback"),
		))
	defer span.End()
	sqlTX, ok := m.querier.(*sql.Tx)
	if !ok {
		err := fmt.Errorf("mssql.Rollback: underlying db is not *sql.Tx")
		span.RecordError(err)
		span.SetStatus(codes.Error, err.Error())
		m.safeLogger.QueryError(ctx, "mssql", "rollback", "", 0, err)
		return err
	}
	if err := sqlTX.Rollback(); err != nil {
		duration := time.Since(startTime)
		err := fmt.Errorf("mssql.Rollback: failed to rollback transaction: %w", err)
		span.RecordError(err)
		span.SetStatus(codes.Error, err.Error())
		m.safeLogger.QueryError(ctx, "mssql", "rollback", "", duration, err)
		return err
	}

	span.SetStatus(codes.Ok, "transaction rolled back")
	m.safeLogger.TransactionSuccess(ctx, "mssql", "rollback")
	return nil
}

// Savepoint creates a transaction savepoint.
func (m *MSSQL) Savepoint(ctx context.Context, name string) error {
	return savepoint(ctx, m, name, true)
}

// RollbackToSavepoint rolls the transaction back to a savepoint.
func (m *MSSQL) RollbackToSavepoint(ctx context.Context, name string) error {
	return rollbackToSavepoint(ctx, m, name, true)
}

// ReleaseSavepoint returns an explicit unsupported error because SQL Server
// does not support releasing savepoints.
func (m *MSSQL) ReleaseSavepoint(ctx context.Context, name string) error {
	return releaseSavepoint(ctx, m, name, true)
}

// utcQuerier sends every time.Time argument in UTC, for the shared builders
// MSSQL hands its querier to; see utcTimes.
type utcQuerier struct{ q sqlQuerier }

func (u utcQuerier) ExecContext(ctx context.Context, query string, args ...any) (sql.Result, error) {
	res, err := u.q.ExecContext(ctx, query, utcTimes(args)...)
	if err != nil {
		return nil, fmt.Errorf("mssql: %w", err)
	}
	return res, nil
}

func (u utcQuerier) QueryContext(ctx context.Context, query string, args ...any) (*sql.Rows, error) {
	rows, err := u.q.QueryContext(ctx, query, utcTimes(args)...)
	if err != nil {
		return nil, fmt.Errorf("mssql: %w", err)
	}
	return rows, nil
}

func (u utcQuerier) QueryRowContext(ctx context.Context, query string, args ...any) *sql.Row {
	return u.q.QueryRowContext(ctx, query, utcTimes(args)...)
}

// utcTimes returns args with every time.Time in UTC. go-mssqldb sends a
// time.Time as DATETIMEOFFSET, and SQL Server drops the offset when it stores
// that in a DATETIME2 or DATETIME column, keeping the wall clock: 11:00 Paris
// was stored as 11:00 UTC. In UTC the dropped offset is +00:00, so the column
// holds the instant, as SYSUTCDATETIME() does.
func utcTimes(args []any) []any {
	var out []any
	for i, a := range args {
		utc, ok := utcTime(a)
		if !ok {
			continue
		}
		if out == nil {
			out = append([]any(nil), args...)
		}
		out[i] = utc
	}
	if out == nil {
		return args
	}
	return out
}

// utcTime is a in UTC when a holds a time, through a pointer, a named
// argument and the nullable forms; ok is false for anything else. A
// driver.Valuer wrapping a time is not seen: it is the caller's to send in UTC.
func utcTime(a any) (any, bool) {
	switch v := a.(type) {
	case *time.Time:
		if v != nil {
			return utcTime(*v)
		}
	case *sql.NullTime:
		if v != nil {
			return utcTime(*v)
		}
	case sql.NamedArg:
		if utc, ok := utcTime(v.Value); ok {
			v.Value = utc
			return v, true
		}
	default:
		return utcValue(a)
	}
	return nil, false
}

func utcValue(a any) (any, bool) {
	switch v := a.(type) {
	case time.Time:
		return v.UTC(), true
	case sql.NullTime:
		if v.Valid {
			return sql.NullTime{Time: v.Time.UTC(), Valid: true}, true
		}
	case sql.Null[time.Time]:
		if v.Valid {
			return sql.Null[time.Time]{V: v.V.UTC(), Valid: true}, true
		}
	}
	return nil, false
}
