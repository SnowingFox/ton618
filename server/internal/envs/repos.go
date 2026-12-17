package envs

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strings"
	"time"

	"github.com/SnowingFox/ton618/server/internal/machines"
	"github.com/SnowingFox/ton618/server/internal/node"
	"github.com/SnowingFox/ton618/server/internal/protocol"
	"github.com/SnowingFox/ton618/server/internal/target"
)

// RepoInspector reads repository state from outside any machine (the host node's git/gh).
type RepoInspector interface {
	// ResolveBranch returns branch (the remote default branch when empty) and its head commit.
	ResolveBranch(ctx context.Context, repoURL, branch string) (resolvedBranch, commit string, err error)
	// FetchSetupFile returns .galaxia/setup.json at ref; found=false when the file is absent.
	FetchSetupFile(ctx context.Context, repoURL, ref string) (data []byte, found bool, err error)
}

// ImageResolver returns the content id of a provider's base image (build-key input).
type ImageResolver interface {
	ImageID(ctx context.Context, provider machines.ProviderID, image string) (string, error)
}

// hostTarget returns a local target on the server's default node (the host).
func hostTarget(nodes node.NodeLookup) (target.ExecutionTarget, error) {
	rt, err := node.ResolveNode(nodes, "")
	if err != nil {
		return nil, err
	}
	return rt.Target(protocol.ExecutionTarget{ID: rt.Info().ID, NodeID: rt.Info().ID, Kind: protocol.TargetKindLocal})
}

// HostRepos implements RepoInspector with git and gh on the host node: `git ls-remote` for
// branch heads (private repos through the host's credentials) and the GitHub contents API via
// `gh api`, falling back to raw.githubusercontent.com for public repositories.
type HostRepos struct {
	Nodes node.NodeLookup
	// HTTP is used for the raw.githubusercontent.com fallback (default 10 s timeout client).
	HTTP *http.Client
	// RawBaseURL overrides https://raw.githubusercontent.com (tests).
	RawBaseURL string
}

func (h *HostRepos) host() (target.ExecutionTarget, error) {
	if h.Nodes == nil {
		return nil, errors.New("no host node to read repositories from")
	}
	return hostTarget(h.Nodes)
}

// ResolveBranch implements RepoInspector.
func (h *HostRepos) ResolveBranch(ctx context.Context, repoURL, branch string) (string, string, error) {
	tgt, err := h.host()
	if err != nil {
		return "", "", err
	}
	url := CloneURL(repoURL)
	if err := target.ValidateCloneSource(url); err != nil {
		return "", "", err
	}
	if branch != "" && target.ValidateBranchName(branch) != nil {
		return "", "", fmt.Errorf("%w: %q", ErrBranchNotFound, branch)
	}
	args := []string{"ls-remote", "--symref", "--", url, "HEAD"}
	if branch != "" {
		args = []string{"ls-remote", "--", url, "refs/heads/" + branch}
	}
	res, err := tgt.ExecOnce(ctx, target.ExecRequest{
		Command: "git",
		Args:    args,
		Env:     map[string]string{"GIT_TERMINAL_PROMPT": "0", "GIT_ALLOW_PROTOCOL": target.GitAllowProtocol},
		Timeout: 25 * time.Second,
	})
	if err != nil {
		return "", "", fmt.Errorf("git ls-remote %s: %w", url, err)
	}
	if res.ExitCode != 0 {
		return "", "", fmt.Errorf("git ls-remote %s: %s", url, firstLine(res.Stderr+"\n"+res.Stdout))
	}
	return ParseLsRemote(res.Stdout, branch)
}

// ErrBranchNotFound means the remote has no such branch.
var ErrBranchNotFound = errors.New("branch not found on the remote")

// ParseLsRemote extracts (branch, commit) from `git ls-remote [--symref] <url> <ref>` output.
func ParseLsRemote(out, branch string) (string, string, error) {
	resolved := branch
	var commit string
	for _, line := range strings.Split(out, "\n") {
		line = strings.TrimSpace(line)
		if line == "" {
			continue
		}
		if strings.HasPrefix(line, "ref: ") {
			ref := strings.Fields(strings.TrimPrefix(line, "ref: "))
			if len(ref) > 0 && resolved == "" {
				resolved = strings.TrimPrefix(ref[0], "refs/heads/")
			}
			continue
		}
		f := strings.Fields(line)
		if len(f) != 2 {
			continue
		}
		if (branch == "" && f[1] == "HEAD") || (branch != "" && f[1] == "refs/heads/"+branch) {
			commit = f[0]
		}
	}
	if commit == "" {
		if branch != "" {
			return "", "", fmt.Errorf("%w: %q", ErrBranchNotFound, branch)
		}
		return "", "", errors.New("the remote has no default branch")
	}
	return resolved, commit, nil
}

// FetchSetupFile implements RepoInspector. The setup file moved from .ton618/setup.json to
// .galaxia/setup.json in TON-187: a repository that only has the pre-rename file still works.
func (h *HostRepos) FetchSetupFile(ctx context.Context, repoURL, ref string) ([]byte, bool, error) {
	slug, ok := GitHubRepo(repoURL)
	if !ok {
		return nil, false, fmt.Errorf("%s is not a GitHub repository", repoURL)
	}
	data, found, err := h.fetchSetupFileAt(ctx, slug, ref, SetupFilePath)
	if err != nil || found {
		return data, found, err
	}
	return h.fetchSetupFileAt(ctx, slug, ref, LegacySetupFilePath)
}

func (h *HostRepos) fetchSetupFileAt(ctx context.Context, slug, ref, path string) ([]byte, bool, error) {
	if tgt, err := h.host(); err == nil {
		res, err := tgt.ExecOnce(ctx, target.ExecRequest{
			Command: "gh",
			Args:    []string{"api", "-H", "Accept: application/vnd.github+json", fmt.Sprintf("repos/%s/contents/%s?ref=%s", slug, path, ref)},
			Timeout: 20 * time.Second,
		})
		if err == nil && res != nil {
			if res.ExitCode == 0 {
				data, err := decodeContents(res.Stdout, path)
				return data, err == nil, err
			}
			combined := res.Stdout + res.Stderr
			if strings.Contains(combined, "Not Found") || strings.Contains(combined, "HTTP 404") {
				// 404 is either "no such file" or "no access"; the public fallback tells them apart.
				if data, found, rerr := h.fetchRaw(ctx, slug, ref, path); rerr == nil {
					return data, found, nil
				}
				return nil, false, nil
			}
		}
	}
	return h.fetchRaw(ctx, slug, ref, path)
}

func decodeContents(out, path string) ([]byte, error) {
	var payload struct {
		Type     string `json:"type"`
		Encoding string `json:"encoding"`
		Content  string `json:"content"`
		Size     int    `json:"size"`
	}
	if err := json.Unmarshal([]byte(out), &payload); err != nil {
		return nil, fmt.Errorf("decode GitHub contents response: %w", err)
	}
	if payload.Type != "" && payload.Type != "file" {
		return nil, fmt.Errorf("%s is a %s, not a file", path, payload.Type)
	}
	if payload.Size > MaxSetupFileBytes {
		return nil, fmt.Errorf("%s is larger than %d bytes", path, MaxSetupFileBytes)
	}
	if payload.Encoding != "base64" {
		return []byte(payload.Content), nil
	}
	return base64.StdEncoding.DecodeString(strings.ReplaceAll(payload.Content, "\n", ""))
}

func (h *HostRepos) fetchRaw(ctx context.Context, slug, ref, path string) ([]byte, bool, error) {
	base := strings.TrimRight(h.RawBaseURL, "/")
	if base == "" {
		base = "https://raw.githubusercontent.com"
	}
	client := h.HTTP
	if client == nil {
		client = &http.Client{Timeout: 10 * time.Second}
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, fmt.Sprintf("%s/%s/%s/%s", base, slug, ref, path), nil)
	if err != nil {
		return nil, false, err
	}
	resp, err := client.Do(req)
	if err != nil {
		return nil, false, fmt.Errorf("read %s from GitHub: %w", path, err)
	}
	defer resp.Body.Close()
	switch {
	case resp.StatusCode == http.StatusNotFound:
		return nil, false, nil
	case resp.StatusCode != http.StatusOK:
		return nil, false, fmt.Errorf("read %s from GitHub: HTTP %d", path, resp.StatusCode)
	}
	data, err := io.ReadAll(io.LimitReader(resp.Body, MaxSetupFileBytes+1))
	if err != nil {
		return nil, false, err
	}
	return data, true, nil
}

// HostImages resolves docker image ids on the host node (`docker image inspect`). Providers
// without local images (Cloudflare) use the image reference itself.
type HostImages struct {
	Nodes node.NodeLookup
}

// ImageID implements ImageResolver.
func (h *HostImages) ImageID(ctx context.Context, provider machines.ProviderID, image string) (string, error) {
	if provider != machines.ProviderDocker || h.Nodes == nil {
		return image, nil
	}
	tgt, err := hostTarget(h.Nodes)
	if err != nil {
		return "", err
	}
	res, err := tgt.ExecOnce(ctx, target.ExecRequest{
		Command: "docker",
		Args:    []string{"image", "inspect", "--format", "{{.Id}}", image},
		Timeout: 20 * time.Second,
	})
	if err != nil {
		return "", fmt.Errorf("docker image inspect %s: %w", image, err)
	}
	if res.ExitCode != 0 {
		return "", fmt.Errorf("docker image inspect %s: %s", image, firstLine(res.Stderr))
	}
	return strings.TrimSpace(res.Stdout), nil
}
