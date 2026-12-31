package turn

import (
	"context"

	"github.com/SnowingFox/ton618/server/internal/db"
	"github.com/SnowingFox/ton618/server/internal/harness"
	"github.com/SnowingFox/ton618/server/internal/protocol"
	"github.com/SnowingFox/ton618/server/internal/target"
)

// CopySessionForTest copies a session as at the end of a turn in a sandbox, whose disk is dir.
func (c *Coordinator) CopySessionForTest(dir string, thread protocol.Thread, turnID string) {
	c.copySession(&cloudLaunch{exec: target.NewLocalTarget(dir, "", nil)}, thread, turnID)
}

// RestoreCopyForTest puts the copy on the disk dir, for an agent that works in cwd.
func (c *Coordinator) RestoreCopyForTest(dir string, thread protocol.Thread, s db.AgentSession, cwd string) bool {
	return c.restoreCopy(context.Background(), thread, s, target.NewLocalTarget(dir, "", nil), harness.TurnRequest{Cwd: cwd, ExtraEnv: map[string]string{"CLAUDE_CONFIG_DIR": dir}})
}
