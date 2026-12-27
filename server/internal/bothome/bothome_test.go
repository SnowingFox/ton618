package bothome

import (
	"bytes"
	"context"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/SnowingFox/ton618/server/internal/protocol"
	"github.com/SnowingFox/ton618/server/internal/target"
)

// fakeTarget runs ExecOnce scripts with sh under a temp $HOME and records every request,
// standing in for a local / SSH / Docker target.
type fakeTarget struct {
	home  string
	calls []target.ExecRequest
	fail  error
	bin   string // a folder of programs that come first
}

func newFakeTarget(t *testing.T) *fakeTarget {
	t.Helper()
	return &fakeTarget{home: t.TempDir()}
}

func (f *fakeTarget) Kind() string { return "local" }
func (f *fakeTarget) CheckHealth(context.Context) target.HealthStatus {
	return target.HealthStatus{Healthy: true}
}
func (f *fakeTarget) ExecOnce(ctx context.Context, req target.ExecRequest) (*target.ExecResult, error) {
	f.calls = append(f.calls, req)
	if f.fail != nil {
		return nil, f.fail
	}
	if !req.Shell {
		return nil, errors.New("fake target only runs shell scripts")
	}
	cmd := exec.CommandContext(ctx, "sh", "-c", req.Command)
	cmd.Dir = f.home
	cmd.Env = append(os.Environ(), "HOME="+f.home, "PATH="+f.bin+string(os.PathListSeparator)+os.Getenv("PATH"))
	var stdout, stderr bytes.Buffer
	cmd.Stdout, cmd.Stderr = &stdout, &stderr
	if len(req.Stdin) > 0 {
		cmd.Stdin = bytes.NewReader(req.Stdin)
	}
	err := cmd.Run()
	code := 0
	var exitErr *exec.ExitError
	if errors.As(err, &exitErr) {
		code = exitErr.ExitCode()
	} else if err != nil {
		return nil, err
	}
	return &target.ExecResult{Stdout: stdout.String(), Stderr: stderr.String(), ExitCode: code}, nil
}
func (f *fakeTarget) ExecStream(context.Context, target.ExecRequest) (*target.StreamProcess, error) {
	return nil, errors.New("unused")
}
func (f *fakeTarget) ProbeHarnesses(context.Context) map[protocol.HarnessID]protocol.HarnessProbeInfo {
	return nil
}
func (f *fakeTarget) ListFiles(context.Context, string, string, int) ([]string, error) {
	return nil, nil
}
func (f *fakeTarget) ListDirs(context.Context, string, int) ([]protocol.DirEntry, error) {
	return nil, nil
}
func (f *fakeTarget) ListBranches(context.Context, string) (*protocol.BranchList, error) {
	return nil, nil
}
func (f *fakeTarget) GitStatusAndDiff(context.Context, string) (*protocol.GitStatusAndDiff, error) {
	return nil, nil
}
func (f *fakeTarget) EnsureWorktree(context.Context, string, string) (string, error) { return "", nil }

func readFile(t *testing.T, p string) string {
	t.Helper()
	b, err := os.ReadFile(p)
	if err != nil {
		t.Fatalf("read %s: %v", p, err)
	}
	return string(b)
}

func TestEnsureSeedsOnceAndRegeneratesGeneratedFiles(t *testing.T) {
	ctx := context.Background()
	tgt := newFakeTarget(t)
	spec := Spec{ID: "1a2b3c4d-5e6f-7081-92a3-b4c5d6e7f809", Name: "Ops Bot", Description: "Watches deploys and CI.\nNever merges."}

	files, err := Ensure(ctx, tgt, spec)
	if err != nil {
		t.Fatalf("Ensure: %v", err)
	}
	wantDir := filepath.Join(tgt.home, ".ton618", "bots", "ops-bot-1a2b3c4d")
	if files.Dir != wantDir || !files.Created {
		t.Fatalf("dir=%q created=%v, want %q created", files.Dir, files.Created, wantDir)
	}
	if len(tgt.calls) != 1 {
		t.Fatalf("Ensure should cost one ExecOnce, got %d", len(tgt.calls))
	}
	wantSoul := "# Ops Bot\n\nWatches deploys and CI.\nNever merges.\n"
	if files.Soul != wantSoul || readFile(t, filepath.Join(wantDir, SoulFile)) != wantSoul {
		t.Fatalf("SOUL.md = %q, want %q", files.Soul, wantSoul)
	}
	if files.Memory != MemorySeed {
		t.Fatalf("MEMORY.md = %q", files.Memory)
	}
	if files.CrewRules != CrewRulesSeed || readFile(t, filepath.Join(wantDir, CrewRulesFile)) != CrewRulesSeed {
		t.Fatalf("CREW.md = %q, want %q", files.CrewRules, CrewRulesSeed)
	}
	if files.Notes != NotesSeed || readFile(t, filepath.Join(wantDir, NotesFile)) != NotesSeed {
		t.Fatalf("NOTES.md = %q, want %q", files.Notes, NotesSeed)
	}
	for _, sub := range []string{MemoryDir, ReportsDir, RendersDir} {
		if st, err := os.Stat(filepath.Join(wantDir, sub)); err != nil || !st.IsDir() {
			t.Fatalf("%s/ missing: %v", sub, err)
		}
	}
	if got := readFile(t, filepath.Join(wantDir, ClaudeFile)); got != ClaudeMD {
		t.Fatalf("CLAUDE.md = %q", got)
	}
	if got := readFile(t, filepath.Join(wantDir, AgentsFile)); got != AgentsMD("Ops Bot") {
		t.Fatalf("AGENTS.md = %q", got)
	}

	// The bot edits its soul, memory, crew rules, and notes; the owner's AGENTS.md edit is replaced.
	_ = os.WriteFile(filepath.Join(wantDir, SoulFile), []byte("# Ops\n\nMine now.\n"), 0o644)
	_ = os.WriteFile(filepath.Join(wantDir, MemoryFile), []byte("# Memory\n\n- 2026-12-10 likes tea\n"), 0o644)
	_ = os.WriteFile(filepath.Join(wantDir, CrewRulesFile), []byte("# Crew Rules\n\nAlways run tests.\n"), 0o644)
	_ = os.WriteFile(filepath.Join(wantDir, NotesFile), []byte("# Notes\n\nInvestigating latency.\n"), 0o644)
	_ = os.WriteFile(filepath.Join(wantDir, AgentsFile), []byte("hand edited"), 0o644)

	again, err := Ensure(ctx, tgt, Spec{
		ID:          spec.ID,
		Name:        "Ops Renamed",
		Dir:         files.Dir,
		Description: "ignored",
		CrewRules:   "ignored crew",
		Notes:       "ignored notes",
	})
	if err != nil {
		t.Fatalf("Ensure again: %v", err)
	}
	if again.Created || again.Dir != wantDir {
		t.Fatalf("second Ensure: dir=%q created=%v", again.Dir, again.Created)
	}
	if again.Soul != "# Ops\n\nMine now.\n" || again.Memory != "# Memory\n\n- 2026-12-10 likes tea\n" ||
		again.CrewRules != "# Crew Rules\n\nAlways run tests.\n" || again.Notes != "# Notes\n\nInvestigating latency.\n" {
		t.Fatalf("seeded files must never be overwritten: %+v", again)
	}
	if got := readFile(t, filepath.Join(wantDir, AgentsFile)); got != AgentsMD("Ops Renamed") {
		t.Fatalf("AGENTS.md not regenerated: %q", got)
	}
	if entries, _ := filepath.Glob(filepath.Join(wantDir, ".*tmp")); len(entries) != 0 {
		t.Fatalf("temp files left behind: %v", entries)
	}
}

func TestEnsureStarterSoulAndExplicitSoul(t *testing.T) {
	ctx := context.Background()
	tgt := newFakeTarget(t)
	files, err := Ensure(ctx, tgt, Spec{ID: "abcdef01-0000", Name: "Scout"})
	if err != nil {
		t.Fatalf("Ensure: %v", err)
	}
	if files.Soul != StarterSoul("Scout", "") || !IsStarterSoul(files.Soul) {
		t.Fatalf("expected starter soul, got %q", files.Soul)
	}

	soul := "# Scout\n\nIt's \"quoted\" $(not run) `nor this`\n"
	other, err := Ensure(ctx, tgt, Spec{ID: "99999999-0000", Name: "Scout", Soul: soul})
	if err != nil {
		t.Fatalf("Ensure explicit soul: %v", err)
	}
	if other.Soul != soul {
		t.Fatalf("explicit soul = %q", other.Soul)
	}
	if IsStarterSoul(other.Soul) {
		t.Fatal("a written soul is not the starter")
	}
}

func TestEnsureRejectsRelativeDirAndReportsExecFailures(t *testing.T) {
	ctx := context.Background()
	tgt := newFakeTarget(t)
	if _, err := Ensure(ctx, tgt, Spec{ID: "x", Name: "x", Dir: "relative/home"}); !errors.Is(err, ErrInvalidDir) {
		t.Fatalf("want ErrInvalidDir, got %v", err)
	}
	tgt.fail = errors.New("ssh: connection refused")
	if _, err := Ensure(ctx, tgt, Spec{ID: "x", Name: "x"}); err == nil || !strings.Contains(err.Error(), "connection refused") {
		t.Fatalf("want exec error, got %v", err)
	}
}

func TestReadWriteFileAndNotes(t *testing.T) {
	ctx := context.Background()
	tgt := newFakeTarget(t)
	files, err := Ensure(ctx, tgt, Spec{ID: "n0tes000", Name: "Notes"})
	if err != nil {
		t.Fatalf("Ensure: %v", err)
	}

	text := "# Notes\n\nline with 'quotes' and $HOME\n"
	if err := WriteFile(ctx, tgt, files.Dir, SoulFile, text); err != nil {
		t.Fatalf("WriteFile: %v", err)
	}
	if last := tgt.calls[len(tgt.calls)-1]; string(last.Stdin) != text {
		t.Fatalf("WriteFile should send the text on stdin, got %q", last.Stdin)
	}
	got, ok, err := ReadFile(ctx, tgt, files.Dir, SoulFile)
	if err != nil || !ok || got != text {
		t.Fatalf("ReadFile = %q ok=%v err=%v", got, ok, err)
	}
	if _, ok, err := ReadFile(ctx, tgt, files.Dir, "missing.md"); err != nil || ok {
		t.Fatalf("missing file: ok=%v err=%v", ok, err)
	}
	if err := WriteFile(ctx, tgt, files.Dir, SoulFile, ""); err != nil {
		t.Fatalf("WriteFile empty: %v", err)
	}
	if got, ok, _ := ReadFile(ctx, tgt, files.Dir, SoulFile); !ok || got != "" {
		t.Fatalf("empty write: %q ok=%v", got, ok)
	}
	if _, _, err := ReadFile(ctx, tgt, files.Dir, "../../etc/passwd"); err != nil {
		t.Fatalf("dot-dot is cleaned inside the home, got %v", err)
	}
	if p, _ := join(files.Dir, "../../etc/passwd"); p != files.Dir+"/etc/passwd" {
		t.Fatalf("join escaped the home: %q", p)
	}

	if notes, err := ListNotes(ctx, tgt, files.Dir); err != nil || len(notes) != 0 {
		t.Fatalf("empty notes: %v %v", notes, err)
	}
	mem := filepath.Join(files.Dir, MemoryDir)
	_ = os.MkdirAll(filepath.Join(mem, "journal"), 0o755)
	_ = os.WriteFile(filepath.Join(mem, "deploys.md"), []byte("# Deploys\nno trailing newline"), 0o644)
	_ = os.WriteFile(filepath.Join(mem, "journal", "2026-12.md"), []byte("- shipped\n"), 0o644)
	_ = os.WriteFile(filepath.Join(mem, "skip.txt"), []byte("not markdown"), 0o644)
	_ = os.WriteFile(filepath.Join(mem, "big.md"), bytes.Repeat([]byte("x"), maxNoteBytes+10), 0o644)

	notes, err := ListNotes(ctx, tgt, files.Dir)
	if err != nil {
		t.Fatalf("ListNotes: %v", err)
	}
	if len(notes) != 3 {
		t.Fatalf("want 3 notes, got %+v", notes)
	}
	if notes[0].Path != "memory/big.md" || !notes[0].Truncated || len(notes[0].Content) != maxNoteBytes || notes[0].Size != maxNoteBytes+10 {
		t.Fatalf("big note: path=%s truncated=%v len=%d size=%d", notes[0].Path, notes[0].Truncated, len(notes[0].Content), notes[0].Size)
	}
	if notes[1].Path != "memory/deploys.md" || notes[1].Content != "# Deploys\nno trailing newline" {
		t.Fatalf("deploys note: %+v", notes[1])
	}
	if notes[2].Path != "memory/journal/2026-12.md" || notes[2].Name != "2026-12.md" || notes[2].Content != "- shipped\n" {
		t.Fatalf("journal note: %+v", notes[2])
	}
}

func TestSlugAndFolderName(t *testing.T) {
	cases := map[string]string{
		"Ops Bot":          "ops-bot",
		"  Release  Cap! ": "release-cap",
		"运维":               "bot",
		"":                 "bot",
		"a/b\\c..d":        "a-b-c-d",
	}
	for in, want := range cases {
		if got := Slug(in); got != want {
			t.Errorf("Slug(%q) = %q, want %q", in, got, want)
		}
	}
	if got := FolderName("Ops", "1A2B3C4D-aaaa"); got != "ops-1a2b3c4d" {
		t.Fatalf("FolderName = %q", got)
	}
	if long := Slug(strings.Repeat("abc ", 30)); len(long) > 41 {
		t.Fatalf("slug too long: %q", long)
	}
}

func TestMemoryHelpers(t *testing.T) {
	mem := MemorySeed
	mem2, added := AddMemoryFact(mem, "  Owner prefers   short replies ", "2026-12-10")
	if !added || mem2 != MemorySeed+"\n- 2026-12-10 Owner prefers short replies\n" {
		t.Fatalf("first fact: %q", mem2)
	}
	mem3, added := AddMemoryFact(mem2, "- Deploys happen on Tuesdays", "2026-12-11")
	if !added || !strings.Contains(mem3, "One line per fact, newest first. Longer notes go in memory/<topic>.md.\n\n- 2026-12-11 Deploys happen on Tuesdays\n- 2026-12-10 Owner prefers short replies\n") {
		t.Fatalf("newest first: %q", mem3)
	}
	if same, added := AddMemoryFact(mem3, "Owner prefers short replies", "2026-12-12"); added || same != mem3 {
		t.Fatalf("duplicate fact must not be added: %q", same)
	}
	if same, added := AddMemoryFact(mem3, "   ", "2026-12-12"); added || same != mem3 {
		t.Fatal("blank fact must not be added")
	}
	fenced := "# Memory\n\n```\n- not a fact\n"
	if got, _ := AddMemoryFact(fenced, "real fact", "2026-12-10"); got != "# Memory\n\n- 2026-12-10 real fact\n```\n- not a fact\n" {
		t.Fatalf("fact inside an open fence must go above it: %q", got)
	}

	var lines []string
	for i := 0; i < MemoryLineCap+5; i++ {
		lines = append(lines, "- fact")
	}
	capped, omitted := CapMemory(strings.Join(lines, "\n") + "\n")
	if omitted != 5 || strings.Count(capped, "\n") != MemoryLineCap {
		t.Fatalf("CapMemory omitted=%d lines=%d", omitted, strings.Count(capped, "\n"))
	}
	if !strings.HasSuffix(capped, "(5 more lines in MEMORY.md not loaded)") {
		t.Fatalf("cap note missing: %q", capped[len(capped)-60:])
	}
	if got, omitted := CapMemory("one\ntwo\n"); got != "one\ntwo" || omitted != 0 {
		t.Fatalf("small memory: %q %d", got, omitted)
	}
	if n := CountMemoryLines("a\nb\n\n"); n != 2 {
		t.Fatalf("CountMemoryLines = %d", n)
	}

	if got := FenceQuoted("plain"); got != "<<<\nplain\n>>>" {
		t.Fatalf("FenceQuoted = %q", got)
	}
	if got := FenceQuoted("tries >>>> to escape"); got != "<<<<<\ntries >>>> to escape\n>>>>>" {
		t.Fatalf("FenceQuoted long run = %q", got)
	}
}

func TestValidateRelPathSecurity(t *testing.T) {
	validRead := []string{
		"SOUL.md",
		"CREW.md",
		"NOTES.md",
		"AGENTS.md",
		"CLAUDE.md",
		"memory/topic.md",
		"memory/notes.markdown",
		"reports/2026/audit.txt",
		"renders/arch.svg",
		"renders/view.html",
		"renders/view.htm",
		"reports/data.json",
		"reports/spec.yaml",
		"reports/spec.yml",
		"renders/UPPER.SVG",
	}
	for _, p := range validRead {
		got, err := ValidateRelPath(p, false)
		if err != nil || got != p {
			t.Errorf("ValidateRelPath(%q, false) = (%q, %v), want (%q, nil)", p, got, err, p)
		}
	}

	// Generated files are readable but blocked for writes.
	for _, ro := range []string{"AGENTS.md", "CLAUDE.md", "agents.md", "claude.md"} {
		if _, err := ValidateRelPath(ro, true); !errors.Is(err, ErrReadOnlyFile) {
			t.Errorf("ValidateRelPath(%q, true) = %v, want ErrReadOnlyFile", ro, err)
		}
	}

	invalid := []string{
		"",
		"   ",
		"/etc/passwd",
		"/SOUL.md",
		"../SOUL.md",
		"reports/../../etc/passwd.md",
		"reports/./audit.md",
		"reports//audit.md",
		"reports/",
		".env",
		".secret.md",
		".hidden/note.md",
		"reports/.hidden.md",
		"SOUL.md\x00.txt",
		"SOUL.md\n.txt",
		"reports\\audit.md",
		"script.sh",
		"archive.zip",
		"README",
	}
	for _, p := range invalid {
		if got, err := ValidateRelPath(p, false); err == nil {
			t.Errorf("ValidateRelPath(%q, false) = %q, want error", p, got)
		}
		if got, err := ValidateRelPath(p, true); err == nil {
			t.Errorf("ValidateRelPath(%q, true) = %q, want error", p, got)
		}
	}
}

func TestWorkspaceFilesListReadWriteAndSecurity(t *testing.T) {
	ctx := context.Background()
	tgt := newFakeTarget(t)
	files, err := Ensure(ctx, tgt, Spec{
		ID:        "w5files00",
		Name:      "Workspace Bot",
		CrewRules: "# Crew Rules\n\nCustom rules.\n",
		Notes:     "# Notes\n\nCustom notes.\n",
	})
	if err != nil {
		t.Fatalf("Ensure: %v", err)
	}
	if files.CrewRules != "# Crew Rules\n\nCustom rules.\n" || files.Notes != "# Notes\n\nCustom notes.\n" {
		t.Fatalf("custom seeds not applied: %+v", files)
	}

	// Write files into reports/ and renders/ via WriteWorkspaceFile.
	if err := WriteWorkspaceFile(ctx, tgt, files.Dir, "reports/2026/q1.md", "# Q1 Audit\nAll green.\n"); err != nil {
		t.Fatalf("WriteWorkspaceFile report: %v", err)
	}
	if err := WriteWorkspaceFile(ctx, tgt, files.Dir, "renders/arch.svg", "<svg><circle r=\"4\"/></svg>"); err != nil {
		t.Fatalf("WriteWorkspaceFile render: %v", err)
	}
	if err := WriteWorkspaceFile(ctx, tgt, files.Dir, "memory/release.md", "# Releases\n- Tuesday\n"); err != nil {
		t.Fatalf("WriteWorkspaceFile memory: %v", err)
	}
	if err := WriteWorkspaceFile(ctx, tgt, files.Dir, "reports/empty.txt", ""); err != nil {
		t.Fatalf("WriteWorkspaceFile empty: %v", err)
	}

	// Plant files that must be skipped by ListWorkspaceFiles: hidden, non-allowlisted, depth > 3, symlink.
	_ = os.WriteFile(filepath.Join(files.Dir, ".env"), []byte("SECRET=1\n"), 0o644)
	_ = os.MkdirAll(filepath.Join(files.Dir, ".hidden"), 0o755)
	_ = os.WriteFile(filepath.Join(files.Dir, ".hidden", "leak.md"), []byte("hidden"), 0o644)
	_ = os.WriteFile(filepath.Join(files.Dir, "reports", "binary.exe"), []byte("nope"), 0o644)
	_ = os.MkdirAll(filepath.Join(files.Dir, "reports", "a", "b", "c"), 0o755)
	_ = os.WriteFile(filepath.Join(files.Dir, "reports", "a", "b", "c", "deep.md"), []byte("too deep"), 0o644)
	_ = os.Symlink(filepath.Join(files.Dir, SoulFile), filepath.Join(files.Dir, "reports", "link.md"))

	listed, err := ListWorkspaceFiles(ctx, tgt, files.Dir)
	if err != nil {
		t.Fatalf("ListWorkspaceFiles: %v", err)
	}
	byPath := make(map[string]WorkspaceFile, len(listed))
	for _, f := range listed {
		byPath[f.Path] = f
	}
	wantCats := map[string]struct {
		cat      string
		editable bool
	}{
		"SOUL.md":            {"rule", true},
		"CREW.md":            {"rule", true},
		"MEMORY.md":          {"memory", true},
		"memory/release.md":  {"memory", true},
		"NOTES.md":           {"note", true},
		"reports/2026/q1.md": {"report", true},
		"reports/empty.txt":  {"report", true},
		"renders/arch.svg":   {"render", true},
		"AGENTS.md":          {"other", false},
		"CLAUDE.md":          {"other", false},
	}
	for p, want := range wantCats {
		got, ok := byPath[p]
		if !ok {
			t.Errorf("ListWorkspaceFiles missing %q; got %+v", p, listed)
			continue
		}
		if got.Category != want.cat || got.Editable != want.editable {
			t.Errorf("%s: category=%q editable=%v, want %q %v", p, got.Category, got.Editable, want.cat, want.editable)
		}
		if got.ModifiedAt == "" {
			t.Errorf("%s: expected non-empty ModifiedAt", p)
		}
	}
	for _, forbidden := range []string{".env", ".hidden/leak.md", "reports/binary.exe", "reports/a/b/c/deep.md", "reports/link.md"} {
		if _, ok := byPath[forbidden]; ok {
			t.Errorf("ListWorkspaceFiles should have skipped %q", forbidden)
		}
	}

	// ReadWorkspaceFile: regular, empty, missing, truncated (> 256 KB), symlink.
	body, sz, trunc, found, err := ReadWorkspaceFile(ctx, tgt, files.Dir, "reports/2026/q1.md")
	if err != nil || !found || trunc || sz != len("# Q1 Audit\nAll green.\n") || body != "# Q1 Audit\nAll green.\n" {
		t.Fatalf("ReadWorkspaceFile report = (%q, %d, %v, %v, %v)", body, sz, trunc, found, err)
	}
	body, sz, trunc, found, err = ReadWorkspaceFile(ctx, tgt, files.Dir, "reports/empty.txt")
	if err != nil || !found || trunc || sz != 0 || body != "" {
		t.Fatalf("ReadWorkspaceFile empty = (%q, %d, %v, %v, %v)", body, sz, trunc, found, err)
	}
	if _, _, _, found, err := ReadWorkspaceFile(ctx, tgt, files.Dir, "reports/missing.md"); err != nil || found {
		t.Fatalf("ReadWorkspaceFile missing: found=%v err=%v", found, err)
	}

	bigBytes := bytes.Repeat([]byte("a"), MaxWorkspaceFileBytes+128)
	_ = os.WriteFile(filepath.Join(files.Dir, "reports", "big.md"), bigBytes, 0o644)
	body, sz, trunc, found, err = ReadWorkspaceFile(ctx, tgt, files.Dir, "reports/big.md")
	if err != nil || !found || !trunc || sz != len(bigBytes) || len(body) != MaxWorkspaceFileBytes {
		t.Fatalf("ReadWorkspaceFile big: len=%d sz=%d trunc=%v found=%v err=%v", len(body), sz, trunc, found, err)
	}

	if _, _, _, _, err := ReadWorkspaceFile(ctx, tgt, files.Dir, "reports/link.md"); !errors.Is(err, ErrSymlinkRejected) {
		t.Fatalf("ReadWorkspaceFile symlink = %v, want ErrSymlinkRejected", err)
	}

	// WriteWorkspaceFile security: reject generated files, > 256 KB, symlinks, symlinked parent dirs.
	if err := WriteWorkspaceFile(ctx, tgt, files.Dir, AgentsFile, "nope"); !errors.Is(err, ErrReadOnlyFile) {
		t.Fatalf("WriteWorkspaceFile AGENTS.md = %v, want ErrReadOnlyFile", err)
	}
	if err := WriteWorkspaceFile(ctx, tgt, files.Dir, "reports/too-big.md", string(bigBytes)); !errors.Is(err, ErrFileTooLarge) {
		t.Fatalf("WriteWorkspaceFile too-big = %v, want ErrFileTooLarge", err)
	}
	if err := WriteWorkspaceFile(ctx, tgt, files.Dir, "reports/link.md", "overwrite"); !errors.Is(err, ErrSymlinkRejected) {
		t.Fatalf("WriteWorkspaceFile symlink = %v, want ErrSymlinkRejected", err)
	}
	_ = os.Symlink(filepath.Join(files.Dir, RendersDir), filepath.Join(files.Dir, "reports", "symdir"))
	if err := WriteWorkspaceFile(ctx, tgt, files.Dir, "reports/symdir/escape.md", "nope"); !errors.Is(err, ErrSymlinkRejected) {
		t.Fatalf("WriteWorkspaceFile symlink dir = %v, want ErrSymlinkRejected", err)
	}
}
