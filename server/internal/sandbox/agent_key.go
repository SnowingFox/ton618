package sandbox

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"github.com/SnowingFox/ton618/server/internal/sandbox/agentkey"
)

// Where the sandbox user can't become root, the agent's token is in no command line and no environment (TON-436): root
// makes it in the sandbox, and starts the agent with the file it is in. See cmd/ton618-daemon,
// sandbox_key.go.

// errOldAgent: the agent in the sandbox is from before it could make a key.
var errOldAgent = errors.New("the agent in this sandbox can't make a key")

// rootPath is the PATH for the agent's own commands as root.
const rootPath = "/opt/ton618/bin:/usr/local/sbin:/usr/local/bin:/usr/sbin:/usr/bin:/sbin:/bin"

const makeKeyScript = `PATH=` + rootPath + `; export PATH; exec ton618-daemon ` + agentkey.Command

// withToken gives the agent that spec starts its token.
func (s *Service) withToken(ctx context.Context, st *Started, e *svcEntry, spec ExecSpec) (ExecSpec, error) {
	ttl := s.cfg.PausedRetention + s.cfg.MaxRun
	if !s.noPrepare && e.driver.Capabilities().RootApart {
		key, err := s.makeAgentKey(ctx, st, e)
		if err == nil {
			err = s.tokens.AcceptSandboxNodeToken(ctx, st.Row.WorkspaceID, st.NodeID, st.Row.ID, int64(st.Row.ExecutionSeq), ttl, key.Token)
		}
		if err == nil {
			spec.Cmd = []string{key.Program, "sandbox", "--key", key.File, "--user", strconv.Itoa(agentkey.UserID)}
			spec.User, spec.UserEnv = "root", true
			return spec, nil
		}
		if !errors.Is(err, errOldAgent) {
			return spec, fmt.Errorf("make the agent's key: %w", err)
		}
		s.logSandbox(st.Row, "the agent in it is from before sandbox-key: it gets its token in the environment")
	}
	tok, err := s.tokens.IssueSandboxNodeToken(ctx, st.Row.WorkspaceID, st.NodeID, st.Row.ID, int64(st.Row.ExecutionSeq), ttl)
	if err != nil {
		return spec, fmt.Errorf("issue node token: %w", err)
	}
	spec.Env["TON618_NODE_TOKEN"] = tok
	return spec, nil
}

func (s *Service) makeAgentKey(ctx context.Context, st *Started, e *svcEntry) (key agentkey.Key, err error) {
	ctx, cancel := context.WithTimeout(ctx, 40*time.Second)
	defer cancel()
	res, err := e.driver.Exec(ctx, CallMeta{RequestID: st.Row.RequestID}, st.Conn,
		ExecSpec{Cmd: []string{"/bin/sh", "-c", makeKeyScript}, User: "root", Cwd: "/", Timeout: 30 * time.Second})
	switch {
	case err != nil:
		return key, err
	case res.ExitCode == agentkey.UnknownCommand && strings.TrimSpace(res.Stdout) == "":
		return key, errOldAgent
	case res.ExitCode != 0:
		return key, fmt.Errorf("exit %d: %s", res.ExitCode, lastLine(strings.TrimSpace(res.Stderr)))
	}
	if json.Unmarshal([]byte(res.Stdout), &key) != nil || !agentkey.Valid(key.Token) || !filepath.IsAbs(key.File) || !filepath.IsAbs(key.Program) {
		return agentkey.Key{}, errors.New("its answer can't be read") // never the answer itself: it can hold the token
	}
	return key, nil
}

// outdatedAgent reports whether a sandbox that was just woken runs another build of the agent than this server has for it.
// Only at a wake, when nobody works there yet, and until one start has settled the file for this version: a template can
// bring an agent of its own, which stays. What failed is tried again at the next wake.
func (s *Service) outdatedAgent(st *Started) bool {
	v, ok := s.nodes.(AgentVersions)
	e := s.entry(st.Row.ServiceID)
	if !ok || !st.Resumed || !s.agentPinned || s.agentVersion == nil || e == nil || e.driver == nil || !e.driver.Capabilities().RootApart {
		return false
	}
	has, wants := v.AgentVersion(st.NodeID), s.agentVersion()
	settled, _ := s.exchanged.Load(st.Row.ID)
	return has != "" && wants != "" && has != wants && settled != wants
}
