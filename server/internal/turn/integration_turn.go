package turn

import (
	"context"
	"strings"
	"time"

	"github.com/SnowingFox/ton618/server/internal/bothome"
	"github.com/SnowingFox/ton618/server/internal/protocol"
	"github.com/SnowingFox/ton618/server/internal/target"
)

// Integration threads (TON-75): one external conversation (a Lark DM, group chat or topic) that a
// captain answers off its main thread. The thread is not a captain and not crew; its turns run as
// the captain: the captain's preamble, home files (SOUL.md, MEMORY.md, CREW.md, NOTES.md) and
// crew powers, in a session of their own so the owner's main chat stays clean.

// integrationPersona returns the captain an integration thread speaks for.
func (c *Coordinator) integrationPersona(ctx context.Context, thread protocol.Thread) (protocol.Thread, bool) {
	botID := strings.TrimSpace(thread.IntegrationBotID)
	if botID == "" || thread.IsCaptain {
		return protocol.Thread{}, false
	}
	bot, err := c.store.GetThread(ctx, botID)
	if err != nil || !bot.IsCaptain || bot.Archived {
		return protocol.Thread{}, false
	}
	return bot, true
}

// IntegrationThreadRules is what an integration thread's session is told on top of the bot
// preamble: which conversation it answers and where its owner is.
var IntegrationThreadRules = []string{
	"This session answers ONE external conversation (shown in its title), not your owner's main chat. Every message here comes through the connector with a `[via …]` header; answer it with `ton connectors reply <conversationId> \"...\"`, which goes back to that chat.",
	"Your owner does not read this session as a chat. Keep your final line short (what you replied or started). When you need the owner (a decision, approval or access), say so in your reply to the chat if appropriate and end your turn with a line starting `Needs you:`; ton618 shows the owner a one-line notice.",
	"Crew threads you start here (`ton threads create --crew`) report back to this session, not to your main thread. Put the conversation id in their task so they can `ton connectors reply` when useful.",
	"You share SOUL.md, MEMORY.md, CREW.md and NOTES.md with your main thread: write durable notes there as usual.",
}

// prepareIntegrationTurn builds the turn of an integration thread: the persona captain's bot
// preamble (as if the captain itself ran) plus the integration rules. File-change prompt
// prefixes are tracked per integration thread, so each session hears about edits once.
func (c *Coordinator) prepareIntegrationTurn(
	ctx context.Context,
	thread protocol.Thread,
	persona protocol.Thread,
	execTarget target.ExecutionTarget,
	cwd string,
	turnIndex int,
	fleet *protocol.FleetSummary,
	apiURL string,
) botTurn {
	out := botTurn{}
	freshSession := strings.TrimSpace(thread.HarnessSessionID) == ""
	in := BotPreambleInput{Bot: persona, Cwd: cwd, Fleet: fleet, APIURL: apiURL, HasConnectors: true}
	in.Setup = c.loadBotSetup(ctx, persona)

	c.cfgMu.RLock()
	issuesFn := c.openIssuesProvider
	c.cfgMu.RUnlock()
	if issuesFn != nil {
		issCtx, cancelIss := context.WithTimeout(ctx, 4*time.Second)
		if openIssues, err := issuesFn(issCtx, persona.WorkspaceID, persona.ProjectID, persona.ID); err == nil && len(openIssues) > 0 {
			in.OpenIssues = openIssues
		}
		cancelIss()
	}

	rules := "## This conversation\n\n- " + strings.Join(IntegrationThreadRules, "\n- ")
	if t := strings.TrimSpace(thread.Title); t != "" {
		rules += "\n- Conversation: " + t + " (thread `" + firstNonEmptyStr(thread.Code, thread.ID) + "`)."
	}

	homeCtx, cancel := context.WithTimeout(ctx, botHomeTimeout)
	files, err := bothome.Ensure(homeCtx, execTarget, bothome.Spec{
		ID:          persona.ID,
		Name:        persona.Title,
		Dir:         persona.BotHome,
		Description: persona.CaptainDescription,
	})
	cancel()
	if err != nil {
		in.Home = persona.BotHome
		in.FilesErr = err.Error()
		out.brief = BuildBotPreamble(in) + "\n\n" + rules
		return out
	}
	in.Home = files.Dir
	in.Soul = files.Soul
	in.Memory = files.Memory
	in.CrewRules = files.CrewRules
	in.Notes = files.Notes
	out.brief = BuildBotPreamble(in) + "\n\n" + rules

	ch := c.botFiles.observeAll(thread.ID, files.Soul, files.Memory, files.CrewRules, files.Notes, freshSession)
	out.promptPrefix = botFilesChangedPrefixAll(ch, files.Soul, files.Memory, files.CrewRules, files.Notes)
	_ = turnIndex
	return out
}

// absorbIntegrationFiles is absorbBotFiles for an integration thread (the persona's home).
func (c *Coordinator) absorbIntegrationFiles(thread, persona protocol.Thread, execTarget target.ExecutionTarget) {
	home := strings.TrimSpace(persona.BotHome)
	if home == "" || execTarget == nil {
		return
	}
	ctx, cancel := context.WithTimeout(context.Background(), botAbsorbTimeout)
	defer cancel()
	files, err := bothome.Ensure(ctx, execTarget, bothome.Spec{ID: persona.ID, Name: persona.Title, Dir: home, Description: persona.CaptainDescription})
	if err != nil {
		return
	}
	c.botFiles.absorbAll(thread.ID, files.Soul, files.Memory, files.CrewRules, files.Notes)
}
