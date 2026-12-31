package turn

import (
	"context"
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/SnowingFox/ton618/server/internal/auth"
	"github.com/SnowingFox/ton618/server/internal/bothome"
	"github.com/SnowingFox/ton618/server/internal/db"
	"github.com/SnowingFox/ton618/server/internal/gitperson"
	"github.com/SnowingFox/ton618/server/internal/harness"
	"github.com/SnowingFox/ton618/server/internal/protocol"
	"github.com/SnowingFox/ton618/server/internal/target"
)

// launchRouteContext holds the resolved model route, gateway relay state, acting user IDs,
// MCP servers, and turn-token issuer closure for a turn launch.
type launchRouteContext struct {
	ownerUserID       string
	actingUserID      string
	subscriptionOwner string
	routeInfo         RouteInfo
	usedPlatformRelay bool
	mcpServers        []protocol.MCPServer
	issueTurnTok      func(routeID, routeKind string) (string, error)
}

// launchPromptAndEnv holds the assembled prompt prefixes, system instructions, environment
// variables, and mode flags handed to the harness TurnRequest.
type launchPromptAndEnv struct {
	workstreamPrefix   string
	botPromptPrefix    string
	briefNote          string // behind the captain's brief (TON-428)
	systemInstructions string
	extraEnv           map[string]string
	mode               string
	readOnly           bool
	git                GitSettings // what the Git host hands to git for this turn
}

// resolveLaunchRoute resolves model routing metadata for the acting user, runs preflight,
// rewrites gateway/relay URLs with turn-scoped tokens when required, and loads MCP servers.
func (c *Coordinator) resolveLaunchRoute(
	ctx context.Context,
	l turnLaunch,
	thread protocol.Thread,
	cloud *cloudLaunch,
	res *turnResources,
	tokens TurnTokenIssuer,
) (launchRouteContext, bool) {
	tgtCfg, input := l.tgtCfg, l.input

	// Resolve model routing metadata (Magpie/BYOK baseURL + key + providerModelId) for the user
	// the turn acts as: the sender, else the owner. A personal route serves only its owner, so a
	// member's message on someone else's thread never runs on that person's key (TON-107).
	ownerUserID := strings.TrimSpace(thread.CreatedByUserID)
	actingUserID := TurnActingUser(thread, input.UserID)
	// Subscriptions keep the TON-70 rule: only the owner's own turns carry the owner's web
	// sign-in. Availability, like route selection, is checked for the acting user.
	subscriptionOwner := ownerUserID
	if subscriptionOwner == "" {
		subscriptionOwner = actingUserID
	}
	routeInfo := c.resolveRouteForActor(ctx, thread, input.UserID)
	viaGateway, denied := c.modelDeviceAccess(ctx, tgtCfg, actingUserID, ownerUserID, routeInfo.RouteKind)
	if denied != nil {
		c.failLaunch(l, denied.Code, denied)
		return launchRouteContext{}, false
	}
	// Pickers never gate on connection state: a route that can't run fails here, before the
	// harness starts, with a classified error the thread renders with a fix action.
	if !c.routeUsable(ctx, l, thread, &routeInfo, cloud != nil, res) {
		return launchRouteContext{}, false
	}
	if routeInfo.RouteKind == protocol.RouteKindMagpie && tgtCfg.Kind != protocol.TargetKindLocal {
		c.cfgMu.RLock()
		relayFn := c.relayResolver
		c.cfgMu.RUnlock()
		if relayFn != nil {
			if relayURL := strings.TrimSpace(relayFn(ctx, tgtCfg.Kind)); relayURL != "" {
				routeInfo.Meta.BaseURL = relayURL
			}
		}
	}
	// The turn token acts as the turn's user: the gateway serves only that user's personal
	// routes, and the `ton` CLI reads only what that user may read.
	issueTurnTok := func(routeID, routeKind string) (string, error) {
		// Held until the token is there: what joins the turn meanwhile weakens it too (letCauseJoin).
		l.m.causeMu.Lock()
		defer l.m.causeMu.Unlock()
		ctx := auth.WithCauseOf(ctx, l.m.cause)
		if ui, ok := tokens.(UserTurnTokenIssuer); ok {
			return ui.IssueTurnTokenForUser(ctx, thread.WorkspaceID, actingUserID, thread.ID, l.turnRecord.ID, routeID, routeKind, 8*time.Hour)
		}
		return tokens.IssueTurnToken(ctx, thread.WorkspaceID, thread.ID, l.turnRecord.ID, routeID, routeKind, 8*time.Hour)
	}
	requiresRelay := viaGateway && (routeInfo.RouteKind == protocol.RouteKindBYOK || routeInfo.RouteKind == protocol.RouteKindMagpie)
	// The owner's own turn on a second computer of theirs, with Magpie on another one (TON-378).
	magpieElsewhere := false
	if !viaGateway {
		var rerr *RouteError
		if magpieElsewhere, rerr = c.placeMagpie(ctx, thread.WorkspaceID, actingUserID, tgtCfg, &routeInfo); rerr != nil {
			res.addSpan("route.magpie", time.Now(), rerr, map[string]any{"code": rerr.Code, "nodeId": tgtCfg.NodeID})
			c.failLaunch(l, rerr.Code, rerr)
			return launchRouteContext{}, false
		}
		viaGateway = magpieElsewhere
	}
	// Brain/hands: a cloud machine never holds provider credentials. Magpie/BYOK/official
	// routes are proxied by the server gateway, authenticated with a turn-scoped token. The
	// official gateway needs that token on every target (it is the turn's credential).
	usedPlatformRelay := false
	if viaGateway && tokens != nil && routeInfo.RouteKind != protocol.RouteKindSubscription {
		if tok, err := issueTurnTok(routeInfo.Meta.RouteID, string(routeInfo.RouteKind)); err == nil && tok != "" {
			res.token, res.tokens = tok, tokens
			serverBase := ResolveWorkspaceAPIURL(c.serverAPIURLSnapshot(), tgtCfg.Kind)
			if cloud != nil {
				serverBase = c.cloudServerBase()
			} else if tgtCfg.MachineID != "" {
				// Live server machine listener URL wins over any older port saved in tgtCfg.Env.
				if live := c.machineServerBase(); live != "" {
					serverBase = live
				} else {
					serverBase = MachineServerURL(c.serverAPIURLSnapshot(), tgtCfg)
				}
			}
			routeInfo.Meta.BaseURL = MachineGatewayURL(serverBase, routeInfo.RouteKind, routeInfo.Meta.RouteID)
			routeInfo.Meta.APIKey = tok
			routeInfo.Meta.Headers = nil
			usedPlatformRelay = true
		}
	}
	if requiresRelay && !usedPlatformRelay {
		// Fail closed: without a gateway token the key would land on another member's computer.
		rerr := &RouteError{Code: "route_unavailable", Message: "Couldn't route your model through ton618 for this thread. Pick another model, or try again."}
		res.addSpan("route.gateway", time.Now(), rerr, map[string]any{"routeId": routeInfo.Meta.RouteID})
		c.failLaunch(l, rerr.Code, rerr)
		return launchRouteContext{}, false
	}
	if magpieElsewhere && !usedPlatformRelay {
		// Without a turn token the only address left is another computer's loopback.
		rerr := MagpieUnavailable(thread.ModelKey)
		c.failLaunch(l, rerr.Code, rerr)
		return launchRouteContext{}, false
	}
	c.mu.Lock()
	l.m.usedPlatformRelay = usedPlatformRelay
	c.mu.Unlock()
	if routeInfo.Meta.Provider != "" {
		l.norm.setProvider(routeInfo.Meta.Provider)
	}
	var mcpServers []protocol.MCPServer
	if us, ok := c.store.(UserMCPStore); ok {
		mcpServers, _ = us.ListMCPServersForUser(ctx, thread.WorkspaceID, actingUserID, thread.ProjectID)
	} else {
		mcpServers, _ = c.store.ListMCPServers(ctx, thread.WorkspaceID, thread.ProjectID)
	}

	return launchRouteContext{
		ownerUserID:       ownerUserID,
		actingUserID:      actingUserID,
		subscriptionOwner: subscriptionOwner,
		routeInfo:         routeInfo,
		usedPlatformRelay: usedPlatformRelay,
		mcpServers:        mcpServers,
		issueTurnTok:      issueTurnTok,
	}, true
}

// assembleLaunchPromptAndEnv builds agent env vars, credentials, prompt prefixes, and
// captain/integration/crew/cloud system instructions. Pending setup messages are drained later in
// launchTurn (after prepareCarryover) so slow carry-over never triggers liveTurn's launchWait.
func (c *Coordinator) assembleLaunchPromptAndEnv(
	ctx context.Context,
	l turnLaunch,
	thread protocol.Thread,
	input *StartTurnInput,
	ws launchWorkspace,
	rc *launchRouteContext,
	cloud *cloudLaunch,
	machineCLI machineCLIPath,
	res *turnResources,
	tokens TurnTokenIssuer,
) (launchPromptAndEnv, bool) {
	tgtCfg, execTarget := l.tgtCfg, l.execTarget
	systemInstructions := ws.systemInstructions
	effectiveCwd := ws.effectiveCwd

	mode := "normal"
	if thread.PlanMode {
		mode = "plan"
	}
	// A side thread (TON-163) is read-only on every turn, whatever the client asked: it shares
	// its parent's checkout and must never change it.
	readOnly := strings.TrimSpace(thread.ParentThreadID) != ""
	if readOnly {
		mode = "normal"
	}

	// A workstream hears who wrote each message (TON-228): "[from Alice]" before it (applied in
	// launchTurn once pending messages are folded, never in front of a slash command).
	wsPeople, wsSenderName := c.workstreamPeopleFor(ctx, thread, input.UserID)
	workstreamPrefix := workstreamMessagePrefix(wsPeople, input.UserID)
	extraEnv := make(map[string]string, len(tgtCfg.Env)+4)
	for k, v := range tgtCfg.Env {
		extraEnv[k] = v
	}

	// Crew threads inherit non-secret botConfig.EnvVars (never overwriting TON618_*),
	// the owning bot's CREW.md rules, and any assigned/linked issues.
	var crewExtras []string
	if !thread.IsCaptain && strings.TrimSpace(thread.CaptainID) != "" {
		// Only a bot of the thread's own workspace hands down env vars and CREW.md (TON-114).
		if bot, bErr := c.store.GetThread(ctx, thread.CaptainID); bErr == nil && bot.WorkspaceID == thread.WorkspaceID {
			if bot.BotConfig != nil && len(bot.BotConfig.EnvVars) > 0 {
				for k, v := range bot.BotConfig.EnvVars {
					k = strings.TrimSpace(k)
					if k == "" || strings.HasPrefix(strings.ToUpper(k), "TON618_") {
						continue
					}
					extraEnv[k] = v
				}
			}
			if rules := c.loadCrewRulesFromBot(ctx, bot, thread.TargetID, execTarget); rules != "" {
				botName := strings.TrimSpace(bot.Title)
				if botName == "" {
					botName = "Bot"
				}
				crewExtras = append(crewExtras, fmt.Sprintf("## Crew Rules (from %s)\n\n%s", botName, rules))
			}
			if bot.BotConfig != nil && bot.BotConfig.PRDefaultDraft != nil && *bot.BotConfig.PRDefaultDraft {
				crewExtras = append(crewExtras, CrewPRDraftNote)
			}
		}
	}

	// Cloud machines: the synced `ton` CLI wins on PATH (after the bot env, which may set PATH).
	machineCLI.apply(extraEnv)

	// Self-awareness env for every thread (who/where am I, how to reach the API); target Env wins for the URL.
	c.cfgMu.RLock()
	apiBase := c.serverAPIURL
	fleetFn := c.fleetProvider
	c.cfgMu.RUnlock()

	effectiveAPIURL := strings.TrimSpace(extraEnv["TON618_API_URL"])
	switch {
	case cloud != nil:
		// Everything inside a sandbox reaches the server at TON618_CLOUD_SERVER_URL.
		effectiveAPIURL = c.cloudServerBase()
	case tgtCfg.MachineID != "" && c.machineServerBase() != "":
		// Keep cloud machine turns pointed at the server's live machine listener even if the
		// machine's target row was created before a port change.
		effectiveAPIURL = c.machineServerBase()
	case effectiveAPIURL != "":
	case tgtCfg.MachineID != "":
		effectiveAPIURL = MachineServerURL(c.machineServerBase(), tgtCfg)
	default:
		effectiveAPIURL = ResolveWorkspaceAPIURL(apiBase, tgtCfg.Kind)
	}
	for k, v := range AgentEnv(thread, effectiveAPIURL) {
		extraEnv[k] = v
	}
	if turnID := strings.TrimSpace(l.turnRecord.ID); turnID != "" {
		extraEnv["TON618_TURN_ID"] = turnID
	}
	// A captain's project checkout, only once it exists (TON-140): its tools can cd there.
	if p := strings.TrimSpace(ws.botCheckout.path); p != "" {
		extraEnv["TON618_PROJECT_DIR"] = p
	}
	if !thread.IsCaptain {
		crew := thread.CaptainID != "" || isCaptainDispatch(l.turnRecord.Source)
		if crew {
			delete(extraEnv, "TON618_ISSUE_CODE")
			delete(extraEnv, "TON618_FLOW_CODE")
			delete(extraEnv, "TON618_FLOW_STEP")
		}
		issues, primary := c.launchIssues(ctx, thread, l.turnRecord)
		if primary.Code != "" {
			extraEnv["TON618_ISSUE_CODE"] = primary.Code
		}
		if section := AssignedIssuesSection(issues, primary.Code); section != "" {
			crewExtras = append(crewExtras, section)
		}
		if fs, ok := c.store.(FlowStepStore); ok {
			fctx, cancelFlows := context.WithTimeout(ctx, 3*time.Second)
			refs, fErr := fs.ListFlowStepsForThread(fctx, thread.ID)
			cancelFlows()
			if crew {
				threadOnly := (len(issues) == 0 || primary.ID != "") && !isIssueDispatch(thread, l.turnRecord.Source)
				refs = crewLaunchSteps(refs, primary.ID, threadOnly)
			}
			if fErr == nil && len(refs) > 0 {
				extraEnv["TON618_FLOW_CODE"] = refs[0].FlowCode
				extraEnv["TON618_FLOW_STEP"] = refs[0].StepKey
				crewExtras = append(crewExtras, CrewFlowBrief(refs))
			}
		}
	}
	sharedSection, briefNote := c.sharedContextSection(ctx, thread, TurnActingUser(thread, input.UserID), input.Source)
	if sharedSection != "" {
		crewExtras = append(crewExtras, sharedSection)
	}
	if section := c.relatedThreadsSection(ctx, thread); section != "" {
		crewExtras = append(crewExtras, section)
	}
	if section := ProjectFoldersBrief(ws.folders.PrimaryName, firstNonEmptyStr(ws.folders.PrimaryPath, effectiveCwd), strings.TrimSpace(thread.WorktreePath) != "", ws.folders.CwdNotPrimary, ws.folders.Extras); section != "" {
		crewExtras = append(crewExtras, section)
	}
	routeIDForCreds := strings.TrimSpace(rc.routeInfo.Meta.RouteID)
	if routeIDForCreds == "" {
		routeIDForCreds = strings.TrimSpace(thread.RouteID)
	}
	// Only legacy Codex device-code connections can place auth.json on a
	// computer. New subscriptions use the per-launch permit, never a sandbox.
	if cloud == nil && c.applySubscriptionCredential(ctx, thread.Harness, rc.routeInfo.RouteKind, routeIDForCreds, SubscriptionCredentialUser(rc.subscriptionOwner, input.UserID), execTarget, extraEnv, res) {
		c.mu.Lock()
		l.m.webSignIn = true
		c.mu.Unlock()
	}
	if cloud != nil {
		// In a cloud sandbox the harness runs only on the thread's ton618 route through the
		// gateway (TON-209). Checked before the sandbox started; this is the backstop for a route
		// whose gateway token couldn't be issued.
		if rerr := cloudRouteError(thread.Harness, thread.RouteID, rc.routeInfo, rc.usedPlatformRelay); rerr != nil {
			res.addSpan("route.cloud", time.Now(), rerr, map[string]any{"routeId": thread.RouteID, "kind": string(rc.routeInfo.RouteKind)})
			c.failLaunch(l, rerr.Code, rerr)
			return launchPromptAndEnv{}, false
		}
		for k, v := range cloudHarnessLock(thread.Harness) {
			extraEnv[k] = v
		}
	}
	actsForOther := rc.ownerUserID != "" && rc.actingUserID != rc.ownerUserID
	if res.token == "" && tokens != nil && (remoteTarget(tgtCfg) || tgtCfg.Kind == protocol.TargetKindDocker || actsForOther || c.cliNeedsTurnToken(tgtCfg)) {
		// Containers are not the local owner (the server refuses tokenless callers that reach
		// it through host.docker.internal), so the `ton` CLI there gets a turn token without a
		// model route: the turn-token API allowlist, no gateway access. A turn acting for someone
		// other than the thread's owner (a Lark message, TON-134; another member, TON-107) gets
		// one on every target, so the CLI reads as that person and never as whoever is signed in
		// on the machine (the local owner's secret). So does every turn on a multi-tenant server
		// and every turn on a paired device (TON-140): there is no local owner secret for them,
		// and whatever login the device's CLI has is not this server's.
		if tok, err := rc.issueTurnTok("", ""); err == nil && tok != "" {
			res.token, res.tokens = tok, tokens
		}
	}
	if res.token != "" {
		// The `ton` CLI authenticates with the turn token (threads and read access only).
		extraEnv["TON618_TOKEN"] = res.token
	}
	// Git acts as the turn's person (TON-371). A side thread is read-only but reads as them too.
	pushID := c.pushIdentityFor(ctx, PushIdentityInput{Thread: thread, Target: l.gitTarget, PersonID: gitperson.From(ctx), Turn: gitTurnFrom(ctx)})
	if readOnly {
		pushID.Git = GitSettings{}
	} else { // a side thread never gets a credential
		var ok bool
		if pushID, ok = c.checkGitHelper(ctx, l, thread, pushID, extraEnv["PATH"], res); !ok {
			return launchPromptAndEnv{}, false
		}
	}
	hostGit := pushID.Git
	pushID = withHelperToken(pushID, res, rc.issueTurnTok, tokens)
	for k, v := range gitEnv(pushID, extraEnv["GIT_CONFIG_PARAMETERS"]) {
		extraEnv[k] = v
	}

	// Inject concise workspace CLI brief into non-Captain threads, and full Captain supervision brief into Captains.
	var brief string
	var botPromptPrefix string
	persona, isIntegration := c.integrationPersona(ctx, thread)
	if thread.IsCaptain || isIntegration {
		var fleetSnap *protocol.FleetSummary
		if fleetFn != nil {
			if snap, err := fleetFn(ctx, thread.WorkspaceID, rc.actingUserID); err == nil {
				fleetSnap = snap
			}
		}
		// Captains are bots: home folder, SOUL.md, MEMORY.md and the bot preamble (fleet snapshot kept).
		// An integration thread runs as its captain (same files and preamble) in its own session.
		var bot botTurn
		if isIntegration {
			bot = c.prepareIntegrationTurn(ctx, thread, persona, execTarget, effectiveCwd, l.turnRecord.TurnIndex, fleetSnap, effectiveAPIURL, ws.botCheckout)
		} else {
			bot = c.prepareBotTurn(ctx, thread, execTarget, effectiveCwd, l.turnRecord.TurnIndex, fleetSnap, effectiveAPIURL, input.Message, ws.botCheckout, wsPeople, wsSenderName)
		}
		brief = bot.brief
		botPromptPrefix = bot.promptPrefix
	} else {
		briefOpts := WorkspaceBriefOptions{}
		if own := ownCheckout(thread); strings.TrimSpace(thread.CaptainID) != "" && own != "" && strings.TrimSpace(thread.Branch) != "" {
			briefOpts.Stacked = c.isBranchInStack(ctx, execTarget, own, thread.Branch)
		}
		brief = BuildWorkspaceCLIBriefWithOptions(thread, effectiveAPIURL, briefOpts)
	}
	if strings.TrimSpace(brief) != "" {
		if strings.TrimSpace(systemInstructions) != "" {
			systemInstructions = strings.TrimSpace(systemInstructions) + "\n\n" + brief
		} else {
			systemInstructions = brief
		}
	}
	for _, extra := range crewExtras {
		if strings.TrimSpace(extra) != "" {
			systemInstructions = strings.TrimSpace(systemInstructions) + "\n\n" + strings.TrimSpace(extra)
		}
	}
	if l.turnRecord.TurnIndex > 1 {
		systemInstructions = strings.TrimSpace(systemInstructions + "\n\n" + readOriginalNote)
	}
	if readOnly {
		systemInstructions = strings.TrimSpace(systemInstructions + "\n\n" + harness.ReadOnlySideThreadNote)
		if cloud != nil {
			systemInstructions = strings.TrimSpace(systemInstructions + "\n\n" + CloudSideThreadNote)
			if cloud.folderMode && cloud.folderBrief != "" {
				systemInstructions = strings.TrimSpace(systemInstructions + "\n\n" + cloud.folderBrief)
			}
			if cloud.codeNote != "" {
				systemInstructions = strings.TrimSpace(systemInstructions + "\n" + cloud.codeNote)
			}
		}
	} else {
		systemInstructions = strings.TrimSpace(systemInstructions + "\n\n" + CommitAttributionNote)
		if note := PushIdentityNote(pushID); note != "" {
			systemInstructions = strings.TrimSpace(systemInstructions + "\n\n" + note)
		}
		if cloud != nil {
			switch {
			case cloud.folderMode && cloud.folderBrief != "":
				systemInstructions = strings.TrimSpace(systemInstructions + "\n\n" + cloud.folderBrief)
			case cloud.gitImported:
				systemInstructions = strings.TrimSpace(systemInstructions + "\n\n" + CloudImportedGitNote)
			default:
				systemInstructions = strings.TrimSpace(systemInstructions + "\n\n" + CloudPushNote)
			}
			if cloud.codeNote != "" {
				// No code in the sandbox: say why, once, so the agent tells the user instead of
				// guessing (TON-209).
				systemInstructions = strings.TrimSpace(systemInstructions + "\n" + cloud.codeNote)
			}
		}
	}

	return launchPromptAndEnv{
		workstreamPrefix:   workstreamPrefix,
		botPromptPrefix:    botPromptPrefix,
		git:                hostGit,
		briefNote:          briefNote,
		systemInstructions: systemInstructions,
		extraEnv:           extraEnv,
		mode:               mode,
		readOnly:           readOnly,
	}, true
}

// launchIssues uses the assignment stored with this crew turn, not the thread's
// current first issue. A link alone is not an assignment for a crew update.
func (c *Coordinator) launchIssues(ctx context.Context, thread protocol.Thread, tr protocol.TurnRecord) ([]protocol.Issue, protocol.Issue) {
	user := TurnActingUser(thread, tr.UserID)
	ctx = db.WithIssueViewer(ctx, user, thread.ID)
	if thread.CaptainID != "" {
		if iss, ok := c.crewTurnIssue(ctx, thread.ID, tr.ID); ok {
			return []protocol.Issue{iss}, iss
		}
	}
	if isIssueDispatch(thread, tr.Source) {
		return nil, protocol.Issue{}
	}
	store, ok := c.store.(IssueStore)
	if !ok {
		return nil, protocol.Issue{}
	}
	ctx, cancel := context.WithTimeout(ctx, 4*time.Second)
	defer cancel()
	issues, err := store.ListIssuesForThread(ctx, thread.WorkspaceID, thread.ID)
	if err != nil {
		return nil, protocol.Issue{}
	}
	issues = slices.DeleteFunc(issues, func(iss protocol.Issue) bool {
		return (iss.ProjectOnlyUserID != "" && iss.ProjectOnlyUserID != user) ||
			(thread.CaptainID != "" && iss.CaptainID != "" && iss.CaptainID != thread.CaptainID)
	})
	// Only standalone threads use the old primary issue rule. For crew these
	// links are context, even if only one remains by the time the runner starts.
	if thread.CaptainID == "" && len(issues) > 0 {
		for _, iss := range issues {
			if iss.AssignedThreadID == thread.ID {
				return issues, iss
			}
		}
		return issues, issues[0]
	}
	return issues, protocol.Issue{}
}

// A lone thread-only step still works without an explicit assignment. Two
// matches do not establish which step to report on, even for the same issue.
func crewLaunchSteps(refs []db.FlowStepRef, issueID string, threadOnly bool) []db.FlowStepRef {
	if threadOnly && len(refs) == 1 && refs[0].IssueID == "" {
		return refs
	}
	if issueID == "" {
		return nil
	}
	var match []db.FlowStepRef
	for _, ref := range refs {
		if ref.IssueID == issueID {
			if len(match) != 0 {
				return nil
			}
			match = append(match, ref)
		}
	}
	return match
}

func (c *Coordinator) loadCrewRulesFromBot(
	ctx context.Context,
	bot protocol.Thread,
	crewTargetID string,
	crewExecTarget target.ExecutionTarget,
) string {
	home := strings.TrimSpace(bot.BotHome)
	if home == "" {
		return ""
	}
	botExec := crewExecTarget
	if bot.TargetID != crewTargetID || botExec == nil {
		tgtCfg, err := c.store.GetTarget(ctx, bot.TargetID)
		if err != nil {
			return ""
		}
		rt, err := c.resolveThreadNode(ctx, bot, tgtCfg.NodeID)
		if err != nil {
			return ""
		}
		built, err := rt.Target(tgtCfg)
		if err != nil {
			return ""
		}
		botExec = built
	}
	if botExec == nil {
		return ""
	}
	readCtx, cancel := context.WithTimeout(ctx, 4*time.Second)
	defer cancel()
	content, found, err := bothome.ReadFile(readCtx, botExec, home, bothome.CrewRulesFile)
	if err != nil || !found {
		return ""
	}
	trimmed := strings.TrimSpace(content)
	if trimmed == "" || trimmed == strings.TrimSpace(bothome.CrewRulesSeed) {
		return ""
	}
	return trimmed
}
