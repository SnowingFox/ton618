package config

import (
	"errors"
	"fmt"
	"strings"
)

// TestDatabaseEnv names the only variable Go tests read to find a database (TON-193). Tests
// never fall back to DATABASE_URL or DefaultDatabaseURL: both point at the live local server's
// database, and a test run there migrates it to the branch's schema and leaves fixture rows.
const TestDatabaseEnv = "TON618_TEST_DATABASE_URL"

// CheckTestDatabaseURL refuses a DSN a test must not use: empty, DefaultDatabaseURL, a URL
// whose database name can't be read, the live `ton618` database, or any database whose name
// does not contain "test" (test databases are named ton618_test_*).
func CheckTestDatabaseURL(dsn string) error {
	dsn = strings.TrimSpace(dsn)
	if dsn == "" {
		return fmt.Errorf("%s is empty", TestDatabaseEnv)
	}
	if dsn == DefaultDatabaseURL || stripQuery(dsn) == stripQuery(DefaultDatabaseURL) {
		return errors.New("the test database is DefaultDatabaseURL, the live local database")
	}
	name := DatabaseName(dsn)
	switch {
	case name == "":
		return errors.New("the test database URL names no database")
	case name == LiveDatabaseName:
		return fmt.Errorf("the test database is the live %q database", LiveDatabaseName)
	case !strings.Contains(strings.ToLower(name), "test"):
		return fmt.Errorf("the test database %q is not a test database (test databases are named ton618_test_*)", name)
	}
	return nil
}

func stripQuery(dsn string) string {
	if i := strings.IndexByte(dsn, '?'); i >= 0 {
		return dsn[:i]
	}
	return dsn
}
