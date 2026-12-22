package main

import (
	"bytes"
	"context"
	"fmt"
	"net"
	"net/http"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/SnowingFox/ton618/server/internal/db"
	"github.com/SnowingFox/ton618/server/internal/protocol"
	"github.com/SnowingFox/ton618/server/internal/testdb"
)

// These tests start the real server as a process: the test binary runs main() when this variable is
// set. Inside a test binary db.Open refuses the live database, so even a broken guard can't reach it.
const runServerMainEnv = "TON618_TEST_RUN_SERVER_MAIN"

func TestMain(m *testing.M) {
	if os.Getenv(runServerMainEnv) == "1" {
		main()
		return
	}
	os.Exit(m.Run())
}

// serverRig is a database, a home folder and an address of its own. Starting a server ends every
// running turn in its database, so it must never be the one other tests share.
type serverRig struct {
	t    *testing.T
	dsn  string
	home string
	dir  string // hand-over sockets; short, a socket path may have 104 characters
}

func newServerRig(t *testing.T) *serverRig {
	t.Helper()
	shared := testdb.DSN(t)
	u, err := url.Parse(shared)
	if err != nil {
		t.Fatal(err)
	}
	name := fmt.Sprintf("ton618_test_start_%s", strings.ReplaceAll(uuid.NewString()[:13], "-", "_"))
	u.Path = "/" + name
	dsn := u.String()
	ctx := context.Background()
	if created, err := db.CreateDatabaseIfMissing(ctx, dsn); err != nil || !created {
		t.Fatalf("create %s: created=%v err=%v", name, created, err)
	}
	dir, err := os.MkdirTemp("/tmp", "t618-start-")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		_ = os.RemoveAll(dir)
		conn, err := pgx.Connect(ctx, shared)
		if err != nil {
			t.Errorf("drop %s: %v", name, err)
			return
		}
		defer func() { _ = conn.Close(ctx) }()
		for _, n := range []string{name, name + "_telemetry"} {
			if _, err := conn.Exec(ctx, "DROP DATABASE IF EXISTS "+pgx.Identifier{n}.Sanitize()+" WITH (FORCE)"); err != nil {
				t.Errorf("drop %s: %v", n, err)
			}
		}
	})
	return &serverRig{t: t, dsn: dsn, home: t.TempDir(), dir: dir}
}

func freeAddr(t *testing.T) string {
	t.Helper()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = ln.Close() }()
	return ln.Addr().String()
}

type serverProcess struct {
	t    *testing.T
	cmd  *exec.Cmd
	addr string
	out  string // the file with its output
	done chan struct{}
}

func (r *serverRig) start(addr, dsn string, args ...string) *serverProcess {
	r.t.Helper()
	exe, err := os.Executable()
	if err != nil {
		r.t.Fatal(err)
	}
	// A file and not a pipe: a successor writes to it too, after this process ended.
	out, err := os.CreateTemp(r.dir, "server-*.log")
	if err != nil {
		r.t.Fatal(err)
	}
	defer func() { _ = out.Close() }()
	p := &serverProcess{t: r.t, addr: addr, out: out.Name(), done: make(chan struct{}), cmd: exec.Command(exe, args...)}
	p.cmd.Env = []string{
		runServerMainEnv + "=1", "HOME=" + r.home, "PATH=/usr/bin:/bin", "TMPDIR=" + r.dir, "TON618_HOTRELOAD_DIR=" + r.dir,
		"TON618_ADDR=" + addr, "TON618_LOCAL_TRUST=loopback", "TON618_EMBEDDED_LOCAL_NODE=false",
	}
	if dsn != "" {
		p.cmd.Env = append(p.cmd.Env, "DATABASE_URL="+dsn)
	}
	p.cmd.Stdout, p.cmd.Stderr = out, out
	if err := p.cmd.Start(); err != nil {
		r.t.Fatal(err)
	}
	go func() { _ = p.cmd.Wait(); close(p.done) }()
	r.t.Cleanup(p.stop)
	return p
}

func (p *serverProcess) output() string {
	b, _ := os.ReadFile(p.out)
	return string(b)
}

func (p *serverProcess) stop() {
	_ = p.cmd.Process.Signal(syscall.SIGTERM)
	select {
	case <-p.done:
	case <-time.After(20 * time.Second):
		_ = p.cmd.Process.Kill()
		<-p.done
	}
}

// ends waits for the process to end by itself and returns its exit code and output.
func (p *serverProcess) ends() (int, string) {
	p.t.Helper()
	select {
	case <-p.done:
	case <-time.After(30 * time.Second):
		p.stop()
		p.t.Fatalf("the server kept running:\n%s", p.output())
	}
	return p.cmd.ProcessState.ExitCode(), p.output()
}

func (p *serverProcess) serves() {
	p.t.Helper()
	deadline := time.Now().Add(60 * time.Second)
	for time.Now().Before(deadline) {
		if healthPID(p.addr) != "" {
			return
		}
		select {
		case <-p.done:
			p.t.Fatalf("the server ended:\n%s", p.output())
		case <-time.After(50 * time.Millisecond):
		}
	}
	p.t.Fatal("the server did not start in time")
}

// healthPID is the pid a server reports in /api/health, "" when nobody answers.
func healthPID(addr string) string {
	client := http.Client{Timeout: 2 * time.Second}
	res, err := client.Get("http://" + addr + "/api/health")
	if err != nil {
		return ""
	}
	defer func() { _ = res.Body.Close() }()
	var body bytes.Buffer
	_, _ = body.ReadFrom(res.Body)
	_, rest, ok := strings.Cut(body.String(), `"pid":`)
	if !ok {
		return ""
	}
	return rest[:strings.IndexAny(rest, ",}")]
}

func (r *serverRig) store() *db.DB {
	r.t.Helper()
	store, err := db.Open(context.Background(), r.dsn)
	if err != nil {
		r.t.Fatal(err)
	}
	r.t.Cleanup(store.Close)
	return store
}

// runningTurn stores a turn the way a live server does while its agent works.
func (r *serverRig) runningTurn(store *db.DB) string {
	r.t.Helper()
	ctx := context.Background()
	th, err := store.CreateThread(ctx, protocol.Thread{WorkspaceID: db.DefaultWorkspaceID, Title: "work", TargetID: db.DefaultLocalTargetID, Status: protocol.ThreadStatusRunning})
	if err != nil {
		r.t.Fatal(err)
	}
	turn, err := store.CreateTurn(ctx, protocol.TurnRecord{ID: uuid.NewString(), ThreadID: th.ID, UserMessage: "go", Status: protocol.TurnStatusRunning})
	if err != nil {
		r.t.Fatal(err)
	}
	return turn.ID
}

func (r *serverRig) wantTurn(store *db.DB, id string, want protocol.TurnStatus) {
	r.t.Helper()
	turn, err := store.GetTurn(context.Background(), id)
	if err != nil {
		r.t.Fatal(err)
	}
	if turn.Status != want {
		r.t.Fatalf("turn is %s (%s), want %s", turn.Status, turn.ErrorCode, want)
	}
}

// untouched fails when a process that must not start wrote to the database or the home folder.
func (r *serverRig) untouched() {
	r.t.Helper()
	conn, err := pgx.Connect(context.Background(), r.dsn)
	if err != nil {
		r.t.Fatal(err)
	}
	defer func() { _ = conn.Close(context.Background()) }()
	var tables int
	if err := conn.QueryRow(context.Background(), `SELECT count(*) FROM pg_tables WHERE schemaname = 'public'`).Scan(&tables); err != nil {
		r.t.Fatal(err)
	}
	if tables != 0 {
		r.t.Errorf("it created %d tables in the database", tables)
	}
	if entries, _ := os.ReadDir(r.home); len(entries) != 0 {
		r.t.Errorf("it wrote %v to the home folder", entries)
	}
}

// Asking the server for help once started it for real, on the live database.
func TestHelpAndUnknownArgumentsStartNothing(t *testing.T) {
	r := newServerRig(t)
	for _, tc := range []struct {
		arg  string
		code int
		says string
	}{
		{"--help", 0, "usage: ton618-server"},
		{"-h", 0, "usage: ton618-server"},
		{"help", 0, "usage: ton618-server"},
		{"--port=1", 2, `unknown argument "--port=1"`},
		{"serve", 2, `unknown argument "serve"`},
		{"seal-secrets --help", 0, "usage: ton618-server"},
		{"unseal-secrets now", 2, `unknown argument "now"`},
	} {
		code, out := r.start(freeAddr(t), r.dsn, strings.Fields(tc.arg)...).ends()
		if code != tc.code || !strings.Contains(out, tc.says) {
			t.Errorf("%s: exit %d, want %d and %q:\n%s", tc.arg, code, tc.code, tc.says, out)
		}
	}
	r.untouched()
}

func TestNoServerWithoutADatabaseSetting(t *testing.T) {
	r := newServerRig(t)
	for _, args := range [][]string{nil, {"seal-secrets"}, {"password-user", "list"}} {
		code, out := r.start(freeAddr(t), "", args...).ends()
		if code == 0 || !strings.Contains(out, "DATABASE_URL is not set") {
			t.Errorf("%v: exit %d:\n%s", args, code, out)
		}
	}
	r.untouched()
}

// The address is taken first: a server that can't serve must not touch the database, nor the file
// that remembers the machine address of the server that does.
func TestNoServerOnATakenAddress(t *testing.T) {
	r := newServerRig(t)
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = ln.Close() }()
	code, out := r.start(ln.Addr().String(), r.dsn).ends()
	if code == 0 || !strings.Contains(out, "failed to bind") {
		t.Errorf("exit %d:\n%s", code, out)
	}
	r.untouched()
}

func TestSecondServerNeverEndsTheTurnsOfALiveOne(t *testing.T) {
	r := newServerRig(t)
	first := r.start(freeAddr(t), r.dsn)
	first.serves()
	store := r.store()
	waitFor(t, "the first server to lead", func() bool {
		holder, err := store.AdvisoryLockHolder(context.Background(), serverLockID)
		return err == nil && holder != nil
	})
	turn := r.runningTurn(store)
	addresses := filepath.Join(r.home, ".ton618", "machine-addr.json")
	before, err := os.ReadFile(addresses)
	if err != nil {
		t.Fatal(err)
	}

	code, out := r.start(freeAddr(t), r.dsn).ends()
	if code == 0 || !strings.Contains(out, "another ton618-server is using this database") {
		t.Errorf("exit %d:\n%s", code, out)
	}
	r.wantTurn(store, turn, protocol.TurnStatusRunning)
	if after, err := os.ReadFile(addresses); err != nil || !bytes.Equal(before, after) {
		t.Errorf("machine addresses changed (%v):\n%s\n%s", err, before, after)
	}

	// A hot reload is a second server too, and must keep working.
	old := healthPID(first.addr)
	if err := first.cmd.Process.Signal(syscall.SIGUSR2); err != nil {
		t.Fatal(err)
	}
	waitFor(t, "the successor", func() bool { pid := healthPID(first.addr); return pid != "" && pid != old })
	var successor int
	if _, err := fmt.Sscan(healthPID(first.addr), &successor); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = syscall.Kill(successor, syscall.SIGKILL) })

	// Killed without a goodbye: the next server starts and ends what was left over.
	turn = r.runningTurn(store)
	<-first.done
	if err := syscall.Kill(successor, syscall.SIGKILL); err != nil {
		t.Fatal(err)
	}
	r.start(freeAddr(t), r.dsn).serves()
	r.wantTurn(store, turn, protocol.TurnStatusCancelled)
}

// A live server is without its lock for some seconds after a reload or a database restart. A server
// that starts just then must not take its turns for left over.
func TestServerWithoutItsLockForAMomentKeepsItsTurns(t *testing.T) {
	r := newServerRig(t)
	store := r.store()
	ctx := context.Background()
	check := soleServer{patience: 200 * time.Millisecond, takeover: 2 * time.Second, dead: time.Minute}
	if err := check.check(ctx, store); err != nil {
		t.Fatalf("an empty database is free: %v", err)
	}
	if err := store.Migrate(ctx); err != nil {
		t.Fatal(err)
	}
	if err := store.SeedLocalDefaults(ctx); err != nil {
		t.Fatal(err)
	}
	r.runningTurn(store)
	conn, err := store.Pool().Acquire(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Release()
	locked := make(chan error, 1)
	time.AfterFunc(500*time.Millisecond, func() {
		_, err := conn.Exec(ctx, `SELECT pg_advisory_lock($1)`, serverLockID)
		locked <- err
	})
	checked := check.check(ctx, store)
	if err := <-locked; err != nil {
		t.Fatal(err)
	}
	if checked == nil || !strings.Contains(checked.Error(), "another ton618-server") {
		t.Fatalf("err = %v", checked)
	}

	// The host of a server is lost: the database keeps its lock, but nobody uses the connection.
	check.dead = time.Second
	time.Sleep(check.dead)
	if err := check.check(ctx, store); err != nil {
		t.Fatalf("a dead server still owns the database: %v", err)
	}
}

func waitFor(t *testing.T, what string, ok func() bool) {
	t.Helper()
	deadline := time.Now().Add(60 * time.Second)
	for !ok() {
		if time.Now().After(deadline) {
			t.Fatalf("timed out waiting for %s", what)
		}
		time.Sleep(50 * time.Millisecond)
	}
}
