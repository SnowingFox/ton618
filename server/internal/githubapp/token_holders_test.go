package githubapp

import (
	"go/ast"
	"go/parser"
	"go/token"
	"io/fs"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

// Person.send is the only code that puts a person's GitHub token on a request, and Credential the only
// way one leaves this package. A token that is handed around as a string goes stale: whoever holds it
// doesn't see the one it was replaced with. This test keeps it that way.
func TestOnlyPersonHoldsAPersonsToken(t *testing.T) {
	// The App's own requests: its JWT and installation tokens.
	app := []string{"install_requests.go", "integration.go", "platform.go", "jwt.go"}
	// Release downloads of ton618 itself, with an operator's token.
	releases := []string{"internal/api/handlers_updates.go", "internal/selfupdate/release.go"}
	handsOut := []string{"Credential", "InstallationToken"}

	root := filepath.Join("..", "..")
	files := 0
	err := filepath.WalkDir(root, func(path string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() || !strings.HasSuffix(path, ".go") || strings.HasSuffix(path, "_test.go") || strings.Contains(path, "githubstub") {
			return err
		}
		files++
		rel, _ := filepath.Rel(root, path)
		rel = filepath.ToSlash(rel)
		here := strings.HasPrefix(rel, "internal/githubapp/")
		fset := token.NewFileSet()
		file, err := parser.ParseFile(fset, path, nil, 0)
		if err != nil {
			return err
		}
		bad := func(n ast.Node, why string) { t.Errorf("%s:%d: %s", rel, fset.Position(n.Pos()).Line, why) }
		asksGitHub, authorizes := ast.Node(nil), false
		ast.Inspect(file, func(n ast.Node) bool {
			switch n := n.(type) {
			case *ast.BasicLit:
				if strings.Contains(n.Value, "api.github.com") {
					asksGitHub = n
				}
				authorizes = authorizes || n.Value == `"Authorization"`
			case *ast.CallExpr:
				name := ""
				switch f := n.Fun.(type) {
				case *ast.Ident:
					name = f.Name
				case *ast.SelectorExpr:
					name = f.Sel.Name
				}
				switch {
				case !here:
				case name == "bearer" && filepath.Base(rel) != "person.go":
					bad(n, "a person's token is sent by Person.send only")
				case name == "appBearer" && !slices.Contains(app, filepath.Base(rel)):
					bad(n, "appBearer is for the App's own requests; ask GitHub for a person through Person")
				}
			case *ast.FuncDecl:
				if !here || !n.Name.IsExported() {
					return true
				}
				for _, p := range n.Type.Params.List {
					for _, id := range p.Names {
						if strings.Contains(strings.ToLower(id.Name), "token") && !slices.Contains(app, filepath.Base(rel)) {
							bad(n, n.Name.Name+" takes a token; make it a method of Person")
						}
					}
				}
				if n.Type.Results != nil {
					for _, r := range n.Type.Results.List {
						if id, ok := r.Type.(*ast.Ident); ok && id.Name == "Token" && !slices.Contains(handsOut, n.Name.Name) {
							bad(n, n.Name.Name+" gives a token away; git gets one from Person.Credential")
						}
					}
				}
			}
			return true
		})
		if asksGitHub != nil && authorizes && !here && !slices.Contains(releases, rel) {
			bad(asksGitHub, "asks GitHub with a token of its own; use githubapp.Person")
		}
		return nil
	})
	if err != nil || files < 100 {
		t.Fatalf("read %d files: %v", files, err)
	}
}
