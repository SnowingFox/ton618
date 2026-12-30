package agent37

import (
	"context"
	"errors"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/SnowingFox/ton618/server/internal/sandbox"
	"github.com/SnowingFox/ton618/server/internal/sandbox/providers/agent37/agent37test"
)

const buildName = "ton618-acme-web_app-abcdefghij0123456789:main"

func TestSnapshotLife(t *testing.T) {
	d, s, _ := newDriver(t)
	c := create(t, d, "sbx_1-1")
	ref, _, err := d.CreateSnapshot(ctx, meta, c, sandbox.SnapshotSpec{Name: buildName, Description: "ton618 s1"})
	if err != nil || ref.Ref != "ton618-acme-web-app-abcdefghij0123456789" || ref.SizeBytes != 1000 || ref.Ref != d.SnapshotRefFor(buildName) {
		t.Fatalf("snapshot: %+v %v", ref, err)
	}
	if b := s.Calls("POST", "/snapshot")[0].Body; b["mode"] != "filesystem" || b["description"] != "ton618 s1" {
		t.Errorf("asked for %v", b)
	}
	start := func(ref string, size sandbox.Size, key string) (map[string]any, error) {
		_, _, _, err := d.Create(ctx, meta, sandbox.CreateSpec{Key: key, Size: size, FromSnapshot: ref, Template: "agent37-base"})
		calls := s.Calls("POST", "/instances")
		return calls[len(calls)-1].Body, err
	}
	b, err := start(ref.Ref, small, "sbx_2-1")
	env, _ := b["env"].(map[string]any)
	if err != nil || b["template"] != ref.Ref || env["PATH"] != systemPath || env["AGENT37_MANAGED_TOKEN"] != "off" {
		t.Errorf("from the snapshot: %v, %v", b, err)
	}
	less := small
	less.DiskMB = 6144
	if _, err := start(ref.Ref, less, "sbx_3-1"); !errors.Is(err, sandbox.ErrSnapshot) || errors.Is(err, sandbox.ErrNotFound) {
		t.Errorf("a smaller disk: %v", err)
	}
	for range 2 { // a second time is fine
		if err := d.DeleteSnapshot(ctx, meta, ref.Ref); err != nil || len(s.Templates()) != 0 {
			t.Errorf("delete: %v, left %v", err, s.Templates())
		}
	}
	if _, err := start(ref.Ref, small, "sbx_4-1"); !errors.Is(err, sandbox.ErrNotFound) {
		t.Errorf("from a deleted one: %v", err)
	}
	if err := d.DeleteSnapshot(ctx, meta, "somebody-elses"); err == nil || slices.ContainsFunc(s.Calls("DELETE", ""), func(c agent37test.Call) bool { return strings.Contains(c.Path, "somebody") }) {
		t.Errorf("a template that isn't ours: %v", err)
	}
}

func TestSnapshotNames(t *testing.T) {
	d, _, _ := newDriver(t)
	long := "ton618-" + strings.Repeat("Very_Long.", 12) + ":x"
	for _, name := range []string{buildName, long, "1abc", "ton618-a--:b", "Ünïcode"} {
		if got := d.SnapshotRefFor(name); len(got) > 63 || len(got) < 2 || strings.Trim(got, "abcdefghijklmnopqrstuvwxyz0123456789-") != "" || !strings.HasPrefix(got, "ton618-") || strings.HasSuffix(got, "-") || got != d.SnapshotRefFor(got) {
			t.Errorf("%q gives %q", name, got)
		}
	}
}

// Its answer got lost: the same name again would be a second revision, which costs as much as the first.
func TestALostAnswerMakesNoSecondSnapshot(t *testing.T) {
	d, s, _ := newDriver(t)
	c := create(t, d, "sbx_1-1")
	lost := false
	s.After = func(c agent37test.Call) (int, string) {
		if strings.HasSuffix(c.Path, "/snapshot") && !lost {
			lost = true
			return 503, agent37test.Refusal("try_again")
		}
		return 0, ""
	}
	if ref, _, err := d.CreateSnapshot(ctx, meta, c, sandbox.SnapshotSpec{Name: buildName}); err != nil || ref.SizeBytes != 1000 || len(s.Calls("POST", "/snapshot")) != 1 {
		t.Errorf("%+v %v, asked %d times", ref, err, len(s.Calls("POST", "/snapshot")))
	}
}

func TestASnapshotThatFails(t *testing.T) {
	d, s, _ := newDriver(t)
	c := create(t, d, "sbx_1-1")
	name := d.SnapshotRefFor(buildName)
	s.After = func(c agent37test.Call) (int, string) {
		if strings.HasSuffix(c.Path, "/snapshot") {
			s.SetTemplate(name, "status", "failed")
		}
		return 0, ""
	}
	if _, _, err := d.CreateSnapshot(ctx, meta, c, sandbox.SnapshotSpec{Name: buildName}); err == nil || !strings.Contains(err.Error(), "could not be saved") {
		t.Errorf("failed: %v", err)
	}
	s.After = func(c agent37test.Call) (int, string) {
		if strings.Contains(c.Path, "/templates/") || strings.HasSuffix(c.Path, "/snapshot") {
			s.SetTemplate(name, "asked", 0)
			s.SetTemplate(name, "status", "saving")
		}
		return 0, ""
	}
	short, cancel := context.WithTimeout(ctx, 100*time.Millisecond)
	defer cancel()
	if _, _, err := d.CreateSnapshot(short, meta, c, sandbox.SnapshotSpec{Name: buildName}); err == nil {
		t.Error("it never got ready, and counts")
	}
	// Another server: this one may still answer the request that was given up.
	poor, empty, _ := newDriver(t)
	c = create(t, poor, "sbx_1-1")
	empty.Fail = func(agent37test.Call) (int, string) { return 402, agent37test.Refusal("insufficient_balance") }
	if _, _, err := poor.CreateSnapshot(ctx, meta, c, sandbox.SnapshotSpec{Name: buildName}); err == nil {
		t.Error("an empty wallet")
	}
}

// Its answer got lost, and their list doesn't have it yet (found by TH-2784). Only when it stays away it is asked for again.
func TestALostAnswerAndAListThatIsBehind(t *testing.T) {
	for _, tc := range []struct{ behind, made, posts int }{{3, 1, 1}, {appearLooks, 0, 2}} {
		d, s, _ := newDriver(t)
		c := create(t, d, "sbx_1-1")
		lost, looks := false, 0
		s.Fail = func(c agent37test.Call) (int, string) {
			switch {
			case strings.HasSuffix(c.Path, "/snapshot") && !lost && tc.made == 0: // it never got there
				lost = true
				return 503, agent37test.Refusal("try_again")
			case c.Method == "GET" && strings.Contains(c.Path, "/templates/") && lost && looks < tc.behind:
				looks++
				return 404, agent37test.Refusal("not_found")
			}
			return 0, ""
		}
		s.After = func(c agent37test.Call) (int, string) {
			if strings.HasSuffix(c.Path, "/snapshot") && !lost {
				lost = true
				return 503, agent37test.Refusal("try_again")
			}
			return 0, ""
		}
		ref, _, err := d.CreateSnapshot(ctx, meta, c, sandbox.SnapshotSpec{Name: buildName})
		if posts := len(s.Calls("POST", "/snapshot")); err != nil || ref.SizeBytes != 1000 || posts != tc.posts || looks != tc.behind {
			t.Errorf("%+v: %+v %v, asked %d times, looked %d times too early", tc, ref, err, posts, looks)
		}
	}
}
