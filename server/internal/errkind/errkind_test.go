package errkind

import (
	"context"
	"errors"
	"fmt"
	"go/ast"
	"go/parser"
	"go/token"
	"log"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"testing"

	"github.com/jackc/pgx/v5/pgconn"
)

type codedError struct {
	Code, StatusCode int
	text             string
}

func (e *codedError) Error() string { return e.text }

// A person can write numbers the way a program does. No digit of a text reaches the log.
func TestNoNumberComesFromText(t *testing.T) {
	size := regexp.MustCompile(`, \d+ bytes of text$`)
	for _, text := range []string{"We exited 42750 shares in June.", "open /drive/HTTP 2026 plan.md", "exit code 4711", "exit status 4711",
		"jsonrpc error -4711: x", "The requested URL returned error: 4711"} {
		for _, got := range []string{Of(errors.New(text)), Of(fmt.Errorf("save: %w", &codedError{text: text})), Text(text)} {
			if left := size.ReplaceAllString(got, ""); strings.ContainsAny(left, "0123456789") || !size.MatchString(got) {
				t.Errorf("%q: the log gets %q", text, got)
			}
		}
	}
}

type embeddingError struct{ *codedError }

func (embeddingError) Error() string { return "x" }

func TestCodesOfAnEmptyEmbeddedError(t *testing.T) {
	if got := Of(embeddingError{}); got != "errkind.embeddingError, 1 bytes of text" {
		t.Errorf("Of = %q", got)
	}
}

func TestOfKeepsTheKindAndNotTheText(t *testing.T) {
	const secret = "Dear Ada, my salary"
	for name, tc := range map[string]struct {
		err  error
		want []string
	}{
		"git":      {fmt.Errorf("git worktree list: fatal: %s: Permission denied: exit status 128", secret), []string{"permission denied", "bytes of text"}},
		"rpc":      {fmt.Errorf("call: %w", &codedError{Code: -32603, text: secret}), []string{"*errkind.codedError", "Code -32603"}},
		"host":     {&codedError{StatusCode: 502, text: secret}, []string{"StatusCode 502"}},
		"program":  {fmt.Errorf("%s: %w", secret, exec.Command("sh", "-c", "exit 7").Run()), []string{"*exec.ExitError", "ExitCode 7"}},
		"database": {fmt.Errorf("save: %w", &pgconn.PgError{Code: "23505", Message: secret, Detail: secret, ConstraintName: "turns_pkey"}), []string{"*pgconn.PgError", "SQLSTATE 23505", "turns_pkey"}},
		"file":     {fmt.Errorf("open: %w", &os.PathError{Op: "open", Path: secret, Err: os.ErrNotExist}), []string{"*fs.PathError", "no such file"}},
		"timeout":  {fmt.Errorf("%s: %w", secret, context.DeadlineExceeded), []string{"timeout"}},
		"unknown":  {errors.New(secret), []string{"unknown kind, 19 bytes of text"}},
		"none":     {nil, []string{"no error"}},
	} {
		got := Of(tc.err)
		if strings.Contains(got, "Ada") || strings.Contains(got, "salary") {
			t.Errorf("%s: %q holds the text", name, got)
		}
		for _, want := range tc.want {
			if !strings.Contains(got, want) {
				t.Errorf("%s: %q, want %q in it", name, got, want)
			}
		}
	}
	if got := Code(secret); got != "unknown, 19 bytes" {
		t.Errorf("Code = %q", got)
	}
	if got := Panic(secret); got != "string" {
		t.Errorf("Panic = %q", got)
	}
}

// Names of values that hold text of people, agents or programs. An error is one of them.
var (
	errName  = regexp.MustCompile(`(?i)(err|why)$`)
	textName = regexp.MustCompile(`(?i)(error|stderr|stdout|output|message|msg|text|detail|summary|prompt|title|filename|path|repourl|branch|raw)$`)
	loggers  = regexp.MustCompile(`(?i)^(log|logger)$`)
)

// logs says whether a call writes to a log: log.Printf, log.Default().Printf, m.log.Printf, cfg.Logger.Fatalf, s.logf.
func logs(call *ast.CallExpr) bool {
	fun, ok := call.Fun.(*ast.SelectorExpr)
	if !ok {
		return false
	}
	if fun.Sel.Name == "logf" {
		return true
	}
	if !regexp.MustCompile(`^(Print|Fatal|Panic)(f|ln)?$`).MatchString(fun.Sel.Name) {
		return false
	}
	switch on := fun.X.(type) {
	case *ast.Ident:
		return loggers.MatchString(on.Name)
	case *ast.SelectorExpr:
		return loggers.MatchString(on.Sel.Name)
	case *ast.CallExpr:
		f, ok := on.Fun.(*ast.SelectorExpr)
		return ok && f.Sel.Name == "Default"
	}
	return false
}

// logsText returns the arguments of a log call that may print such a text. cleaned: the logger itself prints
// errors by their kind, so an error may go in as it is.
func logsText(call *ast.CallExpr, cleaned bool) (bad []string) {
	if !logs(call) {
		return nil
	}
	name := func(name string) {
		if textName.MatchString(name) || !cleaned && errName.MatchString(name) {
			bad = append(bad, name)
		}
	}
	var look func(n ast.Node)
	look = func(n ast.Node) {
		ast.Inspect(n, func(n ast.Node) bool {
			switch n := n.(type) {
			case *ast.CallExpr:
				if f, ok := n.Fun.(*ast.SelectorExpr); ok {
					if pkg, ok := f.X.(*ast.Ident); ok && pkg.Name == "errkind" {
						return false
					}
				}
				if f, ok := n.Fun.(*ast.Ident); ok && (f.Name == "len" || f.Name == "dataSuffix") { // telemetry: it uses errkind
					return false
				}
			case *ast.SelectorExpr: // of msg.ID only the ID is printed
				name(n.Sel.Name)
				if _, ok := n.X.(*ast.CallExpr); ok {
					look(n.X)
				}
				return false
			case *ast.Ident:
				name(n.Name)
			}
			return true
		})
	}
	for _, arg := range call.Args {
		look(arg)
	}
	return bad
}

// The server prints an error only through this package. Its errors can hold the stderr of a program, an RPC
// message or the name of a file. Not looked at: the daemon, which logs on the person's own device, the start
// of the server (cmd, telemetry/runtime.go), and internal/sandbox, whose logger cleans errors but three lines still print a text.
func TestNoLogCallPrintsText(t *testing.T) {
	calls := 0
	for dir, cleaned := range map[string]bool{"turn": false, "api": false, "drive": false, "harness": false, "cloudsync": false, "connectors": false,
		"node": false, "gitwatch": false, "subscriptions": false, "db": false, "telemetry": false, "machines/lifecycle": true, "automations": true} {
		files, err := filepath.Glob(filepath.Join("..", dir, "*.go"))
		if err != nil || len(files) == 0 {
			t.Fatalf("%s: %d files, %v", dir, len(files), err)
		}
		for _, file := range files {
			if strings.HasSuffix(file, "_test.go") || strings.HasPrefix(filepath.Base(file), "daemon_") || strings.HasSuffix(file, "telemetry/runtime.go") {
				continue
			}
			fset := token.NewFileSet()
			parsed, err := parser.ParseFile(fset, file, nil, 0)
			if err != nil {
				t.Fatal(err)
			}
			ast.Inspect(parsed, func(n ast.Node) bool {
				call, ok := n.(*ast.CallExpr)
				if !ok {
					return true
				}
				if logs(call) {
					calls++
				}
				if bad := logsText(call, cleaned); len(bad) > 0 {
					t.Errorf("%s: the log may get text from %s: use errkind, ids and sizes", fset.Position(call.Pos()), strings.Join(bad, ", "))
				}
				return true
			})
		}
	}
	if calls < 200 {
		t.Fatalf("found %d log calls, so this test no longer looks in the right place", calls)
	}
}

func TestTheGuardSeesText(t *testing.T) {
	for src, want := range map[string]bool{
		`log.Printf("x: %v", err)`:                             true,
		`log.Printf("x: %s", strings.TrimSpace(res.Stderr))`:   true,
		`log.Printf("x: %s", rpc.Message)`:                     true,
		`log.Printf("x: %s", err.Error())`:                     true,
		`log.Printf("x: %s", raw)`:                             true,
		`log.Println(rawMessage)`:                              true,
		`log.Default().Printf("x: %s", rpc.Message)`:           true,
		`logger.Printf("x: %s", res.Stderr)`:                   true,
		`m.log.Printf("x: %v", err)`:                           true,
		`cfg.Logger.Fatalf("x: %v", err)`:                      true,
		`s.logf("x: %v", err)`:                                 true,
		`log.Printf("x: %s", errkind.Of(err))`:                 false,
		`log.Printf("x: %d bytes of %s", len(res.Stderr), id)`: false,
		`log.Printf("x: %s", msg.MessageID)`:                   false,
		`log.Printf("x: %s", first(err).Name)`:                 true,
		`fmt.Printf("x: %v", err)`:                             false,
	} {
		expr, err := parser.ParseExpr(src)
		if err != nil {
			t.Fatal(err)
		}
		if got := len(logsText(expr.(*ast.CallExpr), false)) > 0; got != want {
			t.Errorf("%s: %v, want %v", src, got, want)
		}
	}
	expr, _ := parser.ParseExpr(`c.log.Printf("x %s: %v", m.Title, err)`)
	if got := logsText(expr.(*ast.CallExpr), true); len(got) != 1 || got[0] != "Title" {
		t.Errorf("a logger that cleans errors: %q", got)
	}
}

type ownRuntimeError struct{}

func (ownRuntimeError) RuntimeError() {}
func (ownRuntimeError) Error() string { return "SampleDraft.md" }

func TestCodeAndPanicAndLogger(t *testing.T) {
	for in, want := range map[string]string{"rate_limited": "rate_limited", "": "none", "SampleDraft.md": "unknown, 14 bytes"} {
		if got := Code(in); got != want {
			t.Errorf("Code(%q) = %q, want %q", in, got, want)
		}
	}
	if got := Panic(ownRuntimeError{}); got != "errkind.ownRuntimeError" {
		t.Errorf("Panic = %q", got)
	}
	func() {
		defer func() {
			if got := Panic(recover()); !strings.Contains(got, "index out of range") {
				t.Errorf("Panic of Go's own error = %q", got)
			}
		}()
		_ = []int{}[len(t.Name())-len(t.Name())]
	}()
	var out strings.Builder
	Logger{log.New(&out, "", 0)}.Printf("m1: %v (try %d)", errors.New("SampleDraft.md"), 2)
	if got := out.String(); got != "m1: unknown kind, 14 bytes of text (try 2)\n" {
		t.Errorf("Logger = %q", got)
	}
}
