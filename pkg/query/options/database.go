package options

// CreateDatabase holds the options of CreateDatabase.
type CreateDatabase struct {
	// IfNotExists succeeds without a change when the database is already there.
	IfNotExists bool
}

// DropDatabase holds the options of DropDatabase.
type DropDatabase struct {
	// IfExists succeeds without a change when there is no such database.
	IfExists bool

	// Force ends the connections other sessions have to the database. Without it
	// PostgreSQL and MSSQL wait some seconds for them, then refuse. It changes nothing
	// on MySQL, which waits for the open transactions that used its tables, nor on
	// SQLite, which drops a file in use.
	Force bool
}
