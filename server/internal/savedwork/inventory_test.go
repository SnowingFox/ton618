package savedwork

import (
	"bytes"
	"compress/gzip"
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/SnowingFox/ton618/server/internal/cloudsync"
)

// agent is a sandbox's agent as the server reaches it. change can spoil an answer.
func agent(t *testing.T, change func(q cloudsync.Request, r *cloudsync.Response)) (cloudsync.Call, *[]string) {
	t.Helper()
	ep, asked := &cloudsync.Endpoint{ListWork: WriteInventory}, &[]string{}
	t.Cleanup(ep.CloseAll)
	return func(ctx context.Context, q cloudsync.Request) (cloudsync.Response, error) {
		*asked = append(*asked, q.Action)
		r, err := ep.Handle(ctx, q, true)
		if err == nil && change != nil {
			change(q, &r)
		}
		return r, err
	}, asked
}

func TestTheServerGetsWhatTheAgentFound(t *testing.T) {
	r := newRepo(t)
	put(t, r.dir, "notes 10:30.md", "x")
	put(t, r.dir, "r/.env", "A=1")
	put(t, r.dir, "big.bin", strings.Repeat("0123456789", 100))
	want, err := TakeInventory(context.Background(), r.dir)
	if err != nil {
		t.Fatal(err)
	}
	call, asked := agent(t, nil)
	got, err := FetchInventory(context.Background(), call, r.dir)
	if err != nil || !got.Same(want) || len(got.Doubts()) != 0 || len(got.Files.Secret) != 1 || len(got.Git.Clones) != 1 {
		t.Fatalf("%+v, %v", got, err)
	}
	if n := len(*asked); (*asked)[n-1] != "close" {
		t.Errorf("the transfer stays open: %q", *asked)
	}
	put(t, r.dir, "r/a.txt", "two\n")
	if again, err := FetchInventory(context.Background(), call, r.dir); err != nil || again.Same(want) {
		t.Errorf("a change is not seen, %v", err)
	}
}

func TestAListThatIsNotWhole(t *testing.T) {
	for name, change := range map[string]func(q cloudsync.Request, r *cloudsync.Response){
		"another byte": func(q cloudsync.Request, r *cloudsync.Response) {
			if q.Action == "read" {
				r.Data[len(r.Data)/2] ^= 1
			}
		},
		"one byte more than it said": func(q cloudsync.Request, r *cloudsync.Response) {
			if q.Action == "pack" {
				r.Size--
			}
		},
		"another checksum": func(_ cloudsync.Request, r *cloudsync.Response) { r.ArchiveSHA256 = strings.Repeat("0", 64) },
		"no more bytes": func(q cloudsync.Request, r *cloudsync.Response) {
			if q.Action == "read" {
				r.Data = nil
			}
		},
		"more bytes than it said": func(q cloudsync.Request, r *cloudsync.Response) {
			if q.Action == "read" {
				r.Data = append(r.Data, 'x')
			}
		},
		"nothing at all": func(q cloudsync.Request, r *cloudsync.Response) { r.Size, r.ArchiveSHA256 = 0, "" },
	} {
		t.Run(name, func(t *testing.T) {
			dir := t.TempDir()
			put(t, dir, "a.txt", "x")
			call, _ := agent(t, change)
			if got, err := FetchInventory(context.Background(), call, dir); err == nil {
				t.Errorf("taken: %+v", got)
			}
		})
	}
	call, _ := agent(t, func(_ cloudsync.Request, r *cloudsync.Response) { r.Size = maxListWire + 1 })
	if _, err := FetchInventory(context.Background(), call, t.TempDir()); !errors.Is(err, ErrListTooLarge) {
		t.Errorf("too large: %v", err)
	}
	if _, err := FetchInventory(context.Background(), call, filepath.Join(t.TempDir(), "gone")); err == nil {
		t.Error("a missing workspace has a list")
	}
}

// Whoever controls the sandbox controls the list.
func TestAListIsNotTrusted(t *testing.T) {
	sum := strings.Repeat("ab", 32)
	good := Entry{Path: "a", Kind: KindFile, Mode: 0o644, Size: 1, SHA256: sum}
	pack := func(v any) *bytes.Buffer {
		var b bytes.Buffer
		z := gzip.NewWriter(&b)
		must(t, json.NewEncoder(z).Encode(v))
		must(t, z.Close())
		return &b
	}
	with := func(entries ...Entry) Inventory {
		return Inventory{Version: inventoryVersion, Files: FileList{Entries: entries}}
	}
	if _, err := readInventory(pack(with(good)), 1000); err != nil {
		t.Fatalf("a good one: %v", err)
	}
	for name, inv := range map[string]Inventory{
		"out of the workspace":                       with(Entry{Path: "../a", Kind: KindFile, SHA256: sum}),
		"an absolute path":                           with(Entry{Path: "/etc/passwd", Kind: KindFile, SHA256: sum}),
		"the same path twice":                        with(good, good),
		"not in order":                               with(Entry{Path: "b", Kind: KindFolder}, good),
		"no hash":                                    with(Entry{Path: "a", Kind: KindFile}),
		"an unknown kind":                            with(Entry{Path: "a", Kind: "device"}),
		"a link to nothing":                          with(Entry{Path: "a", Kind: KindLink}),
		"a set-user-id bit":                          with(Entry{Path: "a", Kind: KindFolder, Mode: 0o4755}),
		"a repository outside":                       {Version: inventoryVersion, Files: FileList{Repositories: []string{"../r"}}},
		"a worktree outside":                         {Version: inventoryVersion, Git: GitState{Clones: []Clone{{Path: "r", Worktrees: []Worktree{{Path: "../w"}}}}}},
		"a repository without its Git state":         {Version: inventoryVersion, Files: FileList{Repositories: []string{"r"}}},
		"Git state of a repository that isn't there": {Version: inventoryVersion, Git: GitState{Clones: []Clone{{Path: "r", Worktrees: []Worktree{{Path: "r"}}}}}},
		"below a link":                               with(Entry{Path: "a", Kind: KindLink, Target: "/tmp"}, Entry{Path: "a/b", Kind: KindFolder}),
		"below nothing":                              with(Entry{Path: "a/b", Kind: KindFolder}),
		"in a .git folder":                           with(Entry{Path: ".Git", Kind: KindFolder}),
		"a branch that is an option": {Version: inventoryVersion, Files: FileList{Entries: []Entry{{Path: "r", Kind: KindFolder}}, Repositories: []string{"r"}}, Git: GitState{Clones: []Clone{{Path: "r", Format: "sha1",
			Refs: []Ref{{Name: "--exec=x", Object: strings.Repeat("ab", 20)}}, Worktrees: []Worktree{{Path: "r", Branch: "refs/heads/main"}}}}}},
		"a version from the future": {Version: inventoryVersion + 1},
	} {
		if _, err := readInventory(pack(inv), 1000); !errors.Is(err, errBadList) {
			t.Errorf("%s: %v", name, err)
		}
	}
	if _, err := readInventory(pack(Inventory{Version: 1, Files: FileList{Entries: []Entry{good}}}), 1000); !errors.Is(err, ErrOldAgent) {
		t.Errorf("a list from before the newest doubts: %v", err)
	}
	cut := pack(with(good)).Bytes()
	if _, err := readInventory(bytes.NewReader(cut[:len(cut)-4]), 1000); !errors.Is(err, errBadList) {
		t.Errorf("a cut one: %v", err)
	}
	if _, err := readInventory(pack(Inventory{Version: inventoryVersion, Files: FileList{Doubts: []string{strings.Repeat("x", 1000)}}}), 1000); !errors.Is(err, ErrListTooLarge) {
		t.Errorf("a bomb: %v", err)
	}
}

// An agent from before these lists, and a person's own device, list nothing.
func TestWhoListsNothing(t *testing.T) {
	t.Setenv("TMPDIR", t.TempDir())
	dir := t.TempDir()
	old := &cloudsync.Endpoint{}
	if _, err := FetchInventory(context.Background(), func(ctx context.Context, q cloudsync.Request) (cloudsync.Response, error) {
		return old.Handle(ctx, q, true)
	}, dir); !errors.Is(err, ErrOldAgent) {
		t.Errorf("an old agent: %v", err)
	}
	device := &cloudsync.Endpoint{ListWork: WriteInventory}
	if _, err := FetchInventory(context.Background(), func(ctx context.Context, q cloudsync.Request) (cloudsync.Response, error) {
		return device.Handle(ctx, q, false)
	}, dir); err == nil || errors.Is(err, ErrOldAgent) {
		t.Errorf("a device: %v", err)
	}
	if left, _ := filepath.Glob(filepath.Join(os.TempDir(), "work-list-*")); len(left) != 0 {
		t.Errorf("left over: %q", left)
	}
}

// The Git part of a list is looked at as closely as its paths.
func TestTheGitPartOfAListIsNotTrusted(t *testing.T) {
	object := strings.Repeat("ab", 20)
	good := func() Clone {
		return Clone{Path: "r", Format: "sha1", Refs: []Ref{{Name: "refs/heads/main", Object: object}}, Stashes: []Stash{{Object: object, Message: "x"}},
			Worktrees: []Worktree{{Path: "r", Head: object, Branch: "refs/heads/main", Staged: object}}}
	}
	if !good().wellFormed() {
		t.Fatal("a good one is refused")
	}
	for name, spoil := range map[string]func(c *Clone){
		"a branch outside of refs":           func(c *Clone) { c.Refs[0].Name = "heads/main" },
		"a branch with a way out":            func(c *Clone) { c.Refs[0].Name = "refs/../../config" },
		"a branch without an object":         func(c *Clone) { c.Refs[0].Object = "" },
		"an option for an object":            func(c *Clone) { c.Refs[0].Object = "--upload-pack=x" },
		"a stash without an object":          func(c *Clone) { c.Stashes[0].Object = "HEAD" },
		"a HEAD that is no object":           func(c *Clone) { c.Worktrees[0].Head = "main" },
		"no HEAD at all":                     func(c *Clone) { c.Worktrees[0].Head, c.Worktrees[0].Branch = "", "" },
		"a staged folder that is none":       func(c *Clone) { c.Worktrees[0].Staged = "--all" },
		"no staged folder":                   func(c *Clone) { c.Worktrees[0].Staged = "" },
		"a secret path without its content":  func(c *Clone) { c.Secret = []string{".env"} },
		"a content left out for no path":     func(c *Clone) { c.LeftOut = []string{object} },
		"an option for one that is left out": func(c *Clone) { c.Secret, c.LeftOut = []string{".env"}, []string{"--all"} },
		"a worktree outside":                 func(c *Clone) { c.Worktrees[0].Path = "/etc" },
		"a branch with a line end":           func(c *Clone) { c.Worktrees[0].Branch = "refs/heads/a\nb" },
		"an unknown format":                  func(c *Clone) { c.Format = "md5" },
		"the names of one that is left out":  func(c *Clone) { c.Doubtful = true },
		"a secret path of one that is left out": func(c *Clone) {
			*c = Clone{Path: "r", Doubtful: true, Worktrees: []Worktree{{Path: "r"}}, Secret: []string{".env"}}
		},
		"a name without a path of one that is left out": func(c *Clone) {
			*c = Clone{Path: "r", Doubtful: true, Worktrees: []Worktree{{Path: "r"}}, Pathless: []string{"refs/tags/x"}}
		},
		"a name without a path that is none": func(c *Clone) { c.Pathless = []string{"../x"} },
		"a HEAD of one that is left out": func(c *Clone) {
			*c = Clone{Path: "r", Doubtful: true, Worktrees: []Worktree{{Path: "r", Head: object}}}
		},
		"no worktree": func(c *Clone) { c.Worktrees = nil },
	} {
		c := good()
		if spoil(&c); c.wellFormed() {
			t.Errorf("taken: %s", name)
		}
	}
}
