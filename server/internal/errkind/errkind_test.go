package errkind

import (
	"context"
	"errors"
	"fmt"
	"go/ast"
	"go/parser"
	"go/token"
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
	if got := Code(secret); got != "19 bytes" {
		t.Errorf("Code = %q", got)
	}
	if got := Panic(secret); got != "string" {
		t.Errorf("Panic = %q", got)
	}
}

// Names of values that hold text of people, agents or programs. An error is one of them.
var textName = regexp.MustCompile(`(?i)(err|error|why|stderr|stdout|output|message|msg|text|detail|summary|prompt|title|filename|path|repourl)$`)

// logsText returns the arguments of a log call that may print such a text.
func logsText(call *ast.CallExpr) (bad []string) {
	fun, ok := call.Fun.(*ast.SelectorExpr)
	if !ok || !strings.HasPrefix(fun.Sel.Name, "Print") && !strings.HasPrefix(fun.Sel.Name, "Fatal") {
		return nil
	}
	if on, ok := fun.X.(*ast.Ident); !ok || on.Name != "log" {
		return nil
	}
	for _, arg := range call.Args {
		ast.Inspect(arg, func(n ast.Node) bool {
			switch n := n.(type) {
			case *ast.CallExpr:
				if f, ok := n.Fun.(*ast.SelectorExpr); ok {
					if pkg, ok := f.X.(*ast.Ident); ok && pkg.Name == "errkind" {
						return false
					}
				}
				if f, ok := n.Fun.(*ast.Ident); ok && f.Name == "len" {
					return false
				}
			case *ast.SelectorExpr:
				if textName.MatchString(n.Sel.Name) {
					bad = append(bad, n.Sel.Name)
				}
			case *ast.Ident:
				if textName.MatchString(n.Name) {
					bad = append(bad, n.Name)
				}
			}
			return true
		})
	}
	return bad
}

// The packages that handle turns print an error only through this package. Their errors can hold the stderr
// of a program, an RPC message or the name of a file.
func TestNoLogCallPrintsText(t *testing.T) {
	calls := 0
	for _, dir := range []string{"turn", "api", "drive", "harness", "cloudsync"} {
		files, err := filepath.Glob(filepath.Join("..", dir, "*.go"))
		if err != nil || len(files) == 0 {
			t.Fatalf("%s: %d files, %v", dir, len(files), err)
		}
		for _, file := range files {
			if strings.HasSuffix(file, "_test.go") {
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
				if f, ok := call.Fun.(*ast.SelectorExpr); ok && strings.HasPrefix(f.Sel.Name, "Print") {
					calls++
				}
				if bad := logsText(call); len(bad) > 0 {
					t.Errorf("%s: the log may get text from %s: use errkind, ids and sizes", fset.Position(call.Pos()), strings.Join(bad, ", "))
				}
				return true
			})
		}
	}
	if calls < 100 {
		t.Fatalf("found %d log calls, so this test no longer looks in the right place", calls)
	}
}

func TestTheGuardSeesText(t *testing.T) {
	for src, want := range map[string]bool{
		`log.Printf("x: %v", err)`:                             true,
		`log.Printf("x: %s", strings.TrimSpace(res.Stderr))`:   true,
		`log.Printf("x: %s", rpc.Message)`:                     true,
		`log.Printf("x: %s", err.Error())`:                     true,
		`log.Println(rawMessage)`:                              true,
		`log.Printf("x: %s", errkind.Of(err))`:                 false,
		`log.Printf("x: %d bytes of %s", len(res.Stderr), id)`: false,
	} {
		expr, err := parser.ParseExpr(src)
		if err != nil {
			t.Fatal(err)
		}
		if got := len(logsText(expr.(*ast.CallExpr))) > 0; got != want {
			t.Errorf("%s: %v, want %v", src, got, want)
		}
	}
}
