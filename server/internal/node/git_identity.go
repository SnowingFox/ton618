package node

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
)

// Git identity (W14): a machine daemon asks the server which GitHub account commits should be
// attributed to, and sets git's global user.name / user.email from the answer.
const (
	FrameGitIdentity       = "node.git_identity" // daemon → server request (GitIdentityRequestPayload)
	FrameGitIdentityResult = "node.git_identity.result"
)

// GitIdentityRequestPayload asks for the identity of a thread's commits (ThreadID optional:
// without it the machine's owner / the workspace account decides).
type GitIdentityRequestPayload struct {
	ThreadID string `json:"threadId,omitempty"`
	Repo     string `json:"repo,omitempty"` // owner/name, optional
}

// GitIdentityPayload is the answer. Empty Name means "no GitHub identity applies".
type GitIdentityPayload struct {
	Name   string `json:"name,omitempty"`
	Email  string `json:"email,omitempty"`
	Login  string `json:"login,omitempty"`
	ID     int64  `json:"id,omitempty"`
	Source string `json:"source,omitempty"`
	Reason string `json:"reason,omitempty"` // why there is none
}

// isRequestFrame reports whether an unsolicited daemon frame expects a `<type>.result`.
func isRequestFrame(t string) bool {
	return t == FrameCredential || t == FrameGitIdentity
}

// RequestGitIdentity asks the server for the commit identity (node.git_identity), waiting up
// to ctx for a connection when the daemon is between reconnects.
func (c *DaemonClient) RequestGitIdentity(ctx context.Context, req GitIdentityRequestPayload) (GitIdentityPayload, error) {
	for {
		c.sessMu.Lock()
		sess, changed := c.sess, c.sessChange
		c.sessMu.Unlock()
		if sess != nil {
			resp, err := sess.call(ctx, FrameGitIdentity, req)
			if err != nil {
				return GitIdentityPayload{}, err
			}
			var out GitIdentityPayload
			if err := json.Unmarshal(resp.Payload, &out); err != nil {
				return GitIdentityPayload{}, fmt.Errorf("decode git identity: %w", err)
			}
			return out, nil
		}
		select {
		case <-ctx.Done():
			return GitIdentityPayload{}, fmt.Errorf("%w: %v", ErrNotConnected, ctx.Err())
		case <-changed:
		}
	}
}

// GitIdentityRequester forwards a git identity request to the server.
type GitIdentityRequester func(ctx context.Context, req GitIdentityRequestPayload) (GitIdentityPayload, error)

// DaemonSocketHandlers answers local helper requests on the daemon socket.
type DaemonSocketHandlers struct {
	Credential  CredentialRequester
	GitIdentity GitIdentityRequester
}

// RequestGitIdentityViaSocket asks the local machine daemon for the commit identity.
func RequestGitIdentityViaSocket(ctx context.Context, path string, req GitIdentityRequestPayload) (GitIdentityPayload, error) {
	var resp socketResponse
	if err := socketRoundTrip(ctx, path, socketRequest{Op: "git_identity", GitIdentity: &req}, &resp); err != nil {
		return GitIdentityPayload{}, err
	}
	if resp.Error != "" {
		return GitIdentityPayload{}, fmt.Errorf("%s", resp.Error)
	}
	if resp.GitIdentity == nil {
		return GitIdentityPayload{}, fmt.Errorf("daemon returned no git identity")
	}
	return *resp.GitIdentity, nil
}

// RepoFromRemoteURL returns owner/name for a github.com remote URL (https, ssh or scp-like),
// "" otherwise.
func RepoFromRemoteURL(raw string) string {
	s := strings.TrimSpace(raw)
	switch {
	case strings.HasPrefix(s, "git@github.com:"):
		s = strings.TrimPrefix(s, "git@github.com:")
	case strings.Contains(s, "://"):
		_, rest, _ := strings.Cut(s, "://")
		host, path, ok := strings.Cut(rest, "/")
		if at := strings.LastIndex(host, "@"); at >= 0 {
			host = host[at+1:]
		}
		if h, _, ok := strings.Cut(host, ":"); ok {
			host = h
		}
		if !ok || !strings.EqualFold(host, "github.com") {
			return ""
		}
		s = path
	default:
		return ""
	}
	return RepoFromCredentialPath(s)
}
