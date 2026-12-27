package githost

import (
	"errors"
	"testing"
)

func TestParseURLAndHostDetection(t *testing.T) {
	tests := []struct {
		name     string
		raw      string
		wantKind HostKind
		wantHost string
		wantPath string
		wantOwn  string
		wantName string
		wantHTTP string
	}{
		{
			name:     "github https",
			raw:      "https://github.com/octocat/Hello-World.git",
			wantKind: HostGitHub,
			wantHost: "github.com",
			wantPath: "octocat/Hello-World",
			wantOwn:  "octocat",
			wantName: "Hello-World",
			wantHTTP: "https://github.com/octocat/Hello-World.git",
		},
		{
			name:     "github scp",
			raw:      "git@github.com:octocat/Hello-World.git",
			wantKind: HostGitHub,
			wantHost: "github.com",
			wantPath: "octocat/Hello-World",
			wantOwn:  "octocat",
			wantName: "Hello-World",
			wantHTTP: "https://github.com/octocat/Hello-World.git",
		},
		{
			name:     "gitlab.com nested subgroups https",
			raw:      "https://gitlab.com/gitlab-org/editor-extensions/gitlab-lsp.git",
			wantKind: HostGeneric,
			wantHost: "gitlab.com",
			wantPath: "gitlab-org/editor-extensions/gitlab-lsp",
			wantOwn:  "gitlab-org/editor-extensions",
			wantName: "gitlab-lsp",
			wantHTTP: "https://gitlab.com/gitlab-org/editor-extensions/gitlab-lsp.git",
		},
		{
			name:     "gitlab.com nested subgroups scp",
			raw:      "git@gitlab.com:acme/platform/core/service.git",
			wantKind: HostGeneric,
			wantHost: "gitlab.com",
			wantPath: "acme/platform/core/service",
			wantOwn:  "acme/platform/core",
			wantName: "service",
			wantHTTP: "https://gitlab.com/acme/platform/core/service.git",
		},
		{
			name:     "self-hosted gitlab subdomain with ssh port",
			raw:      "ssh://git@gitlab.example.org:2222/team/sub/repo.git",
			wantKind: HostGeneric,
			wantHost: "gitlab.example.org",
			wantPath: "team/sub/repo",
			wantOwn:  "team/sub",
			wantName: "repo",
			wantHTTP: "https://gitlab.example.org/team/sub/repo.git",
		},
		{
			name:     "self-hosted gitlab with custom https port",
			raw:      "https://gitlab.example.org:8443/team/repo",
			wantKind: HostGeneric,
			wantHost: "gitlab.example.org:8443",
			wantPath: "team/repo",
			wantOwn:  "team",
			wantName: "repo",
			wantHTTP: "https://gitlab.example.org:8443/team/repo.git",
		},
		{
			name:     "gitlab browser URL stripped at /-/tree/main",
			raw:      "https://gitlab.com/gitlab-org/gitlab-test/-/tree/master",
			wantKind: HostGeneric,
			wantHost: "gitlab.com",
			wantPath: "gitlab-org/gitlab-test",
			wantOwn:  "gitlab-org",
			wantName: "gitlab-test",
			wantHTTP: "https://gitlab.com/gitlab-org/gitlab-test.git",
		},
		{
			name:     "generic custom self-hosted host",
			raw:      "https://code.example.net/org/sub/app.git",
			wantKind: HostGeneric,
			wantHost: "code.example.net",
			wantPath: "org/sub/app",
			wantOwn:  "org/sub",
			wantName: "app",
			wantHTTP: "https://code.example.net/org/sub/app.git",
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			ref, err := ParseURL(tc.raw)
			if err != nil {
				t.Fatalf("ParseURL(%q) error: %v", tc.raw, err)
			}
			if ref.HostKind != tc.wantKind || ref.Host != tc.wantHost || ref.RepoPath != tc.wantPath ||
				ref.Owner != tc.wantOwn || ref.Name != tc.wantName || ref.HTTPSURL != tc.wantHTTP {
				t.Fatalf("ParseURL(%q) = %+v, want kind=%s host=%s path=%s own=%s name=%s https=%s",
					tc.raw, ref, tc.wantKind, tc.wantHost, tc.wantPath, tc.wantOwn, tc.wantName, tc.wantHTTP)
			}
		})
	}
}

func TestParseURLRejectsUnsafeInputs(t *testing.T) {
	bad := []string{
		"",
		"-u=evil",
		"file:///etc/passwd",
		"http://gitlab.com/org/repo.git",
		"ext::sh -c id",
		"https://user:secret@gitlab.com/org/repo.git",
		"https://oauth2@gitlab.com/org/repo.git",
		"https://gitlab.com/org/repo.git?foo=1",
		"https://gitlab.com/org/repo.git#frag",
		"https://gitlab.com/only-one-segment",
		"https://gitlab.com/org/../secret",
		"/local/path/to/repo",
		"https://github.com/a/b/c",
	}
	for _, raw := range bad {
		if ref, err := ParseURL(raw); err == nil {
			t.Errorf("ParseURL(%q) unexpectedly succeeded: %+v", raw, ref)
		} else if !errors.Is(err, ErrInvalidURL) {
			t.Errorf("ParseURL(%q) err = %v, want ErrInvalidURL", raw, err)
		}
	}
}

func TestParseChangeRequestURL(t *testing.T) {
	cases := []struct {
		raw      string
		wantOK   bool
		wantKind HostKind
		wantHost string
		wantRepo string
		wantNum  int
		wantType string
	}{
		{
			raw:      "https://github.com/octocat/Hello-World/pull/42",
			wantOK:   true,
			wantKind: HostGitHub,
			wantHost: "github.com",
			wantRepo: "octocat/Hello-World",
			wantNum:  42,
			wantType: "pr",
		},
		{
			raw:      "https://gitlab.com/gitlab-org/gitlab-test/-/merge_requests/73",
			wantOK:   true,
			wantKind: HostGitLab,
			wantHost: "gitlab.com",
			wantRepo: "gitlab-org/gitlab-test",
			wantNum:  73,
			wantType: "mr",
		},
		{
			raw:      "https://code.example.org/group/sub/repo/-/merge_requests/19?view=diffs",
			wantOK:   true,
			wantKind: HostGitLab,
			wantHost: "code.example.org",
			wantRepo: "group/sub/repo",
			wantNum:  19,
			wantType: "mr",
		},
		{
			raw:      "https://gitlab.example.org/team/repo/merge_requests/7",
			wantOK:   true,
			wantKind: HostGitLab,
			wantHost: "gitlab.example.org",
			wantRepo: "team/repo",
			wantNum:  7,
			wantType: "mr",
		},
		{
			raw:    "https://example.com/not-a-pr",
			wantOK: false,
		},
	}
	for _, tc := range cases {
		got, ok := ParseChangeRequestURL(tc.raw)
		if ok != tc.wantOK {
			t.Errorf("ParseChangeRequestURL(%q) ok=%v, want %v", tc.raw, ok, tc.wantOK)
			continue
		}
		if !ok {
			continue
		}
		if got.HostKind != tc.wantKind || got.Host != tc.wantHost || got.RepoPath != tc.wantRepo ||
			got.Number != tc.wantNum || got.Kind != tc.wantType {
			t.Errorf("ParseChangeRequestURL(%q) = %+v, want kind=%s host=%s repo=%s num=%d type=%s",
				tc.raw, got, tc.wantKind, tc.wantHost, tc.wantRepo, tc.wantNum, tc.wantType)
		}
	}
}

func TestAddress(t *testing.T) {
	for raw, want := range map[string]string{
		"acme/web": "https://github.com/acme/web.git", "git@gitlab.example.com:team/app.git": "git@gitlab.example.com:team/app.git", " https://gitlab.com/a/b/c ": "https://gitlab.com/a/b/c", "": "",
	} {
		if got := Address(raw); got != want {
			t.Errorf("%q: %q, want %q", raw, got, want)
		}
	}
	if !SameRepository("git@gitlab.example.com:team/app.git", "https://gitlab.example.com/team/app") || SameRepository("acme/web", "https://github.com/acme/web") || SameRepository("", "") {
		t.Error("the same repository is told apart by its spelling")
	}
}
