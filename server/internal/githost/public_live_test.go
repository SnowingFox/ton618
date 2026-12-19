package githost

import (
	"context"
	"os"
	"testing"
	"time"
)

// TestPublicHostsLive exercises the GitLab provider and URL detector against public repositories
// on gitlab.com (including a nested subgroup repository) without any credentials.
// Opt-in via TON618_TEST_PUBLIC_GIT_HOSTS=1 so offline CI remains hermetic.
func TestPublicHostsLive(t *testing.T) {
	if os.Getenv("TON618_TEST_PUBLIC_GIT_HOSTS") != "1" {
		t.Skip("set TON618_TEST_PUBLIC_GIT_HOSTS=1 to run live public-host compatibility checks")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()

	reg := NewRegistry(RegistryOptions{})

	// 1. Public gitlab.com repo (standard 2-segment path)
	ref, prov, err := reg.Resolve(ctx, "https://gitlab.com/gitlab-org/gitlab-test.git", AuthContext{AllowAnonymous: true})
	if err != nil {
		t.Fatalf("Resolve gitlab-test: %v", err)
	}
	info, err := prov.RepoInfo(ctx, ref, AuthContext{AllowAnonymous: true})
	if err != nil {
		t.Fatalf("RepoInfo gitlab-test: %v", err)
	}
	if info.DefaultBranch == "" || info.Private {
		t.Fatalf("unexpected RepoInfo for gitlab-test: %+v", info)
	}
	mrs, err := prov.ListChangeRequests(ctx, ref, AuthContext{AllowAnonymous: true}, ListCROptions{State: "all", Limit: 3})
	if err != nil {
		t.Fatalf("ListChangeRequests gitlab-test: %v", err)
	}
	if len(mrs) == 0 {
		t.Fatalf("expected at least 1 public MR on gitlab-org/gitlab-test")
	}
	if mrs[0].Kind != "mr" || mrs[0].HostKind != HostGitLab || mrs[0].Number <= 0 || mrs[0].HTMLURL == "" {
		t.Fatalf("unexpected MR shape: %+v", mrs[0])
	}

	// 2. Public gitlab.com nested subgroup repo (3-segment path: %2F encoding verified on wire!)
	subRef, subProv, err := reg.Resolve(ctx, "https://gitlab.com/gitlab-org/editor-extensions/gitlab-lsp.git", AuthContext{AllowAnonymous: true})
	if err != nil {
		t.Fatalf("Resolve nested subgroup: %v", err)
	}
	subInfo, err := subProv.RepoInfo(ctx, subRef, AuthContext{AllowAnonymous: true})
	if err != nil {
		t.Fatalf("RepoInfo nested subgroup: %v", err)
	}
	if subInfo.Ref.RepoPath != "gitlab-org/editor-extensions/gitlab-lsp" || subInfo.DefaultBranch == "" {
		t.Fatalf("unexpected nested subgroup RepoInfo: %+v", subInfo)
	}

	// 3. Unauthenticated ProbeHost against gitlab.com confirms HostGitLab via 401 signature.
	probe, err := reg.GitLab().ProbeHost(ctx, "gitlab.com", "", "")
	if err != nil {
		t.Fatalf("ProbeHost(gitlab.com): %v", err)
	}
	if !probe.Detected || probe.HostKind != HostGitLab {
		t.Fatalf("expected gitlab.com probe to detect HostGitLab, got %+v", probe)
	}
}
