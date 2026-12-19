package testdb_test

import (
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"runtime"
	"strings"
	"testing"

	"github.com/SnowingFox/ton618/server/internal/config"
	"github.com/SnowingFox/ton618/server/internal/testdb"
)

// fakeTB records Skip / Fatal and stops the calling goroutine the way testing.T does.
type fakeTB struct {
	testing.TB
	skipped, failed bool
	msg             string
}

func (f *fakeTB) Helper() {}
func (f *fakeTB) Skip(args ...any) {
	f.skipped, f.msg = true, strings.TrimSpace(sprint(args...))
	runtime.Goexit()
}
func (f *fakeTB) Skipf(format string, args ...any) { f.Skip(sprintf(format, args...)) }
func (f *fakeTB) Fatal(args ...any) {
	f.failed, f.msg = true, strings.TrimSpace(sprint(args...))
	runtime.Goexit()
}
func (f *fakeTB) Fatalf(format string, args ...any) { f.Fatal(sprintf(format, args...)) }

// run calls fn on a fresh goroutine (Skip/Fatal end it) and returns its result.
func run(fn func(testing.TB) string) (*fakeTB, string) {
	f := &fakeTB{}
	var got string
	done := make(chan struct{})
	go func() {
		defer close(done)
		got = fn(f)
	}()
	<-done
	return f, got
}

func TestDSNSkipsWhenUnsetAndIgnoresDatabaseURL(t *testing.T) {
	t.Setenv(config.TestDatabaseEnv, "")
	t.Setenv("DATABASE_URL", "postgres://ton618:ton618@127.0.0.1:5438/ton618_test_from_database_url")
	f, got := run(testdb.DSN)
	if !f.skipped || f.failed || got != "" || !strings.Contains(f.msg, config.TestDatabaseEnv) {
		t.Fatalf("unset %s: skipped=%v failed=%v got=%q msg=%q", config.TestDatabaseEnv, f.skipped, f.failed, got, f.msg)
	}
}

func TestDSNRefusesLiveDatabase(t *testing.T) {
	for _, dsn := range []string{
		config.DefaultDatabaseURL,
		"postgres://ton618:ton618@127.0.0.1:5438/ton618",
		"postgres://ton618:ton618@127.0.0.1:5438/ton618_dev?sslmode=disable",
	} {
		t.Setenv(config.TestDatabaseEnv, dsn)
		for name, fn := range map[string]func(testing.TB) string{"DSN": testdb.DSN, "TelemetryDSN": testdb.TelemetryDSN} {
			f, got := run(fn)
			if !f.failed || f.skipped || got != "" {
				t.Fatalf("%s with %q: failed=%v skipped=%v got=%q", name, dsn, f.failed, f.skipped, got)
			}
		}
	}
}

func TestDSNAcceptsTestDatabase(t *testing.T) {
	const dsn = "postgres://ton618:ton618@127.0.0.1:5438/ton618_test_ok?sslmode=disable"
	t.Setenv(config.TestDatabaseEnv, "  "+dsn+"\n")
	if f, got := run(testdb.DSN); f.failed || f.skipped || got != dsn {
		t.Fatalf("DSN: failed=%v skipped=%v got=%q msg=%q", f.failed, f.skipped, got, f.msg)
	}
	want := "postgres://ton618:ton618@127.0.0.1:5438/ton618_test_ok_telemetry?sslmode=disable"
	if f, got := run(testdb.TelemetryDSN); f.failed || f.skipped || got != want {
		t.Fatalf("TelemetryDSN: failed=%v skipped=%v got=%q msg=%q", f.failed, f.skipped, got, f.msg)
	}
}

// TestNoTestReadsTheLiveDatabaseURL keeps the TON-193 rule from regressing: a Go test finds its
// database through testdb.DSN only. Reading DATABASE_URL / GALAXIA_TELEMETRY_DATABASE_URL (or its pre-rename TON618_ name) or falling
// back to config.DefaultDatabaseURL is how test runs used to land on the live local database.
func TestNoTestReadsTheLiveDatabaseURL(t *testing.T) {
	root, err := filepath.Abs("../..") // server/
	if err != nil {
		t.Fatal(err)
	}
	banned := regexp.MustCompile(`Getenv\("(DATABASE_URL|GALAXIA_TELEMETRY_DATABASE_URL|TON618_TELEMETRY_DATABASE_URL|TON618_TEST_DATABASE_URL|GALAXIA_TEST_DATABASE_URL)"\)|LookupEnv\("(DATABASE_URL|GALAXIA_TELEMETRY_DATABASE_URL|TON618_TELEMETRY_DATABASE_URL)"\)|config\.DefaultDatabaseURL`)
	allowed := map[string]bool{
		"internal/config":                true, // config's own tests set env and compare constants; they never open a database
		"internal/target/local_test.go":  true, // asserts DATABASE_URL is scrubbed from child processes
		"internal/testdb/testdb_test.go": true, // this file
		"internal/db/open_guard_test.go": true, // proves db.Open refuses DefaultDatabaseURL
	}
	var offenders []string
	err = filepath.WalkDir(root, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.IsDir() {
			if name := d.Name(); name == "node_modules" || name == "bin" || strings.HasPrefix(name, ".") {
				return filepath.SkipDir
			}
			return nil
		}
		if !strings.HasSuffix(path, "_test.go") {
			return nil
		}
		rel, _ := filepath.Rel(root, path)
		rel = filepath.ToSlash(rel)
		if allowed[rel] || allowed[filepath.ToSlash(filepath.Dir(rel))] {
			return nil
		}
		b, err := os.ReadFile(path)
		if err != nil {
			return err
		}
		if banned.Match(b) {
			offenders = append(offenders, rel)
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	if len(offenders) > 0 {
		t.Fatalf("these tests read a live database URL; use testdb.DSN(t) (TON618_TEST_DATABASE_URL only):\n  %s", strings.Join(offenders, "\n  "))
	}
}

func sprint(args ...any) string                 { return fmt.Sprint(args...) }
func sprintf(format string, args ...any) string { return fmt.Sprintf(format, args...) }
