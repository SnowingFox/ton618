package turn

import (
	"context"
	"strings"
	"testing"

	"github.com/SnowingFox/ton618/server/internal/target"
)

func TestProjectFoldersBrief(t *testing.T) {
	if got := ProjectFoldersBrief("web", "/w/web", false, false, nil); got != "" {
		t.Fatalf("single-folder brief = %q", got)
	}
	got := ProjectFoldersBrief("web", "/w/web", true, false, []extraFolder{
		{Name: "api", Path: "/w/api"},
		{Name: "docs", Recorded: "~/docs"},
	})
	for _, want := range []string{
		"## Project folders",
		"This project has 3 folders: web (primary, cwd), api, docs.",
		"- web (primary, your working directory, an isolated worktree): `/w/web`",
		"- api: `/w/api`",
		"- Not on this machine: docs.",
		"not worktrees",
	} {
		if !strings.Contains(got, want) {
			t.Fatalf("brief missing %q:\n%s", want, got)
		}
	}
	set := projectFolderSet{Extras: []extraFolder{{Name: "api", Path: "/w/api"}, {Name: "docs"}}}
	if d := set.Dirs(); len(d) != 1 || d[0] != "/w/api" {
		t.Fatalf("dirs = %v", d)
	}
}

// resolveExtraFolders asks the machine once and keeps only folders that are there.
type folderExecTarget struct {
	target.ExecutionTarget
	stdout string
	calls  int
}

func (f *folderExecTarget) ExecOnce(_ context.Context, _ target.ExecRequest) (*target.ExecResult, error) {
	f.calls++
	return &target.ExecResult{ExitCode: 0, Stdout: f.stdout}, nil
}

func TestResolveExtraFolders(t *testing.T) {
	folders := []extraFolder{{Name: "api", Recorded: "~/api"}, {Name: "gone", Recorded: "/w/gone"}, {Name: "elsewhere"}}
	ex := &folderExecTarget{stdout: "/home/me/api\n\n"}
	resolveExtraFolders(context.Background(), ex, folders)
	if ex.calls != 1 || folders[0].Path != "/home/me/api" || folders[1].Path != "" || folders[2].Path != "" {
		t.Fatalf("calls=%d folders=%+v", ex.calls, folders)
	}
	// Without a machine: absolute recorded paths are kept as is.
	offline := []extraFolder{{Name: "api", Recorded: "/w/api"}, {Name: "rel", Recorded: "~/rel"}}
	resolveExtraFolders(context.Background(), nil, offline)
	if offline[0].Path != "/w/api" || offline[1].Path != "" {
		t.Fatalf("offline = %+v", offline)
	}
}

// A thread that started before api was made primary still works in web: web is named as the
// working directory and is not passed again as an extra root.
func TestDropWorkingDirAfterPrimarySwap(t *testing.T) {
	set := projectFolderSet{PrimaryName: "api", PrimaryPath: "/w/web/"}
	extras := dropWorkingDir(&set, []extraFolder{{Name: "web", Path: "/w/web"}, {Name: "docs", Path: "/w/docs"}})
	if set.PrimaryName != "web" || !set.CwdNotPrimary || len(extras) != 1 || extras[0].Name != "docs" {
		t.Fatalf("set=%+v extras=%+v", set, extras)
	}
	if b := ProjectFoldersBrief(set.PrimaryName, set.PrimaryPath, false, true, extras); !strings.Contains(b, "web (cwd), docs") ||
		!strings.Contains(b, "- web (your working directory): `/w/web/`") {
		t.Fatalf("brief after swap:\n%s", b)
	}
}
