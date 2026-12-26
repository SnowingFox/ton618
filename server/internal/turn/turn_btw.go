package turn

import (
	"context"
	"errors"
	"strings"
	"time"

	"github.com/google/uuid"

	"github.com/SnowingFox/ton618/server/internal/auth"
	"github.com/SnowingFox/ton618/server/internal/harness"
	"github.com/SnowingFox/ton618/server/internal/hiddentoken"
	"github.com/SnowingFox/ton618/server/internal/protocol"
	"github.com/SnowingFox/ton618/server/internal/target"
)

// AskBtw answers a quick /btw side question using the thread's context without creating turns,
// mutating thread history, or interrupting an active turn. Image attachments ride along to the
// harness the same way they do on normal turns.
func (c *Coordinator) AskBtw(ctx context.Context, threadID, question string, attachments []protocol.TurnAttachment) (protocol.BtwAnswer, error) {
	question = strings.TrimSpace(question)
	if question == "" && len(attachments) == 0 {
		return protocol.BtwAnswer{}, errors.New("question is required")
	}
	if err := harness.ValidateAttachments(attachments); err != nil {
		return protocol.BtwAnswer{}, err
	}
	if question == "" {
		question = "Describe the attached image."
	}
	hasAttachments := len(attachments) > 0

	thread, err := c.store.GetThread(ctx, threadID)
	if err != nil {
		return protocol.BtwAnswer{}, err
	}

	// Side questions can use a live turn or a draining peer without building an aux request.
	// Validate the thread's current route before every dispatch path so a cloud subscription
	// (explicit or resolved), missing cloud route, or foreign personal key fails closed with
	// its classified route error.
	ri := c.resolveRouteForActor(ctx, thread, SenderFrom(ctx))
	if ri.RouteKind == protocol.RouteKindSubscription && !c.isCloudThread(ctx, thread) {
		tgt, err := c.store.GetTarget(ctx, thread.TargetID)
		if err != nil {
			return protocol.BtwAnswer{}, err
		}
		if rerr := c.checkAuxSubscription(ctx, thread, tgt, &ri); rerr != nil {
			return protocol.BtwAnswer{}, rerr
		}
	}
	if c.isCloudThread(ctx, thread) {
		c.cfgMu.RLock()
		hasTokens := c.turnTokens != nil
		c.cfgMu.RUnlock()
		if rerr := cloudRouteError(thread.Harness, thread.RouteID, ri, hasTokens); rerr != nil {
			return protocol.BtwAnswer{}, rerr
		}
	} else if ri.ForeignPersonal {
		return protocol.BtwAnswer{}, PersonalRouteNotYours()
	}

	start := time.Now()
	btwCtx, cancel := context.WithTimeout(ctx, 120*time.Second)
	defer cancel()

	var answer string
	var callErr error

	// 1. If a live turn supports in-band `side_question` (Claude Code), ask it directly without interrupting the turn.
	// The in-band control request carries text only, so questions with attachments go to the forked call below.
	// Only the turn's own user asks it in-band (it answers with that user's model and session);
	// anyone else gets the forked call below (TON-107).
	inBand := c.checkTurnJoin(threadID, SenderFrom(ctx), auth.CauseFrom(ctx)) == nil
	if active := c.ActiveHarnessTurn(threadID); active != nil {
		if sq, ok := active.(harness.SideQuestionProvider); ok && !hasAttachments && inBand {
			if ans, err := sq.AskSideQuestion(btwCtx, question); err == nil && strings.TrimSpace(ans) != "" {
				answer = strings.TrimSpace(ans)
			}
		}
	} else if p := c.peerProxy(); p != nil && p.ActiveTurnID(threadID) != "" {
		// A draining older server may not resolve uploaded blobs: send it inline image bytes.
		if peerAtts, cleanupPeer, hErr := c.hydrateForThread(btwCtx, threadID, SenderFrom(btwCtx), nil, attachments); hErr == nil {
			defer cleanupPeer(context.Background())
			if ans, err := p.AskBtw(btwCtx, threadID, question, peerAtts); err == nil && strings.TrimSpace(ans.Answer) != "" {
				ans.Answer = hiddentoken.Hide(ans.Answer)
				return ans, nil
			}
		}
	}

	// 2. Otherwise dispatch an ephemeral forked/side-question call against the thread's harness & route.
	if answer == "" {
		execTarget, _, turnReq, folderErr := c.auxTurnRequest(btwCtx, thread)
		if folderErr != nil {
			return protocol.BtwAnswer{}, folderErr
		}
		if execTarget == nil {
			return protocol.BtwAnswer{}, errors.New("execution target unavailable")
		}
		// The side question runs the thread's model like a turn: never one its route can't serve.
		if rerr := RouteCoherence(thread.Harness, thread.RouteID, thread.ModelKey, RouteInfo{RouteKind: turnReq.RouteKind, Meta: turnReq.RouteMeta}); rerr != nil {
			return protocol.BtwAnswer{}, rerr
		}
		if thread.HarnessSessionID == "" {
			// No session to fork: answer from the carried-over conversation (TON-141). No
			// summarization here: a side question must answer quickly; a stored summary is
			// reused when there is one.
			turnReq.SystemInstructions = c.buildCarryover(btwCtx, thread, "", turnReq.RouteMeta.ContextWindow, carryoverReasonSideChat, nil).Section
		}
		hydratedAtts, cleanupBtwAtts, hydErr := c.hydrateAttachmentsForHarness(btwCtx, thread, SenderFrom(btwCtx), execTarget, attachments)
		if hydErr != nil {
			cleanupBtwAtts(context.Background())
			return protocol.BtwAnswer{}, hydErr
		}
		defer cleanupBtwAtts(context.Background())
		turnReq.Attachments = hydratedAtts
		switch thread.Harness {
		case protocol.HarnessCodex:
			answer, callErr = harness.AskCodexSideQuestion(btwCtx, execTarget, turnReq, question)
		case protocol.HarnessOpenCode:
			answer, callErr = harness.AskOpenCodeSideQuestion(btwCtx, execTarget, turnReq, question)
		default:
			answer, callErr = harness.AskClaudeSideQuestion(btwCtx, execTarget, turnReq, question)
		}
		if callErr != nil {
			return protocol.BtwAnswer{}, callErr
		}
	}

	dur := time.Since(start).Milliseconds()
	ans := protocol.BtwAnswer{
		ID:         uuid.NewString(),
		ThreadID:   threadID,
		Question:   question,
		Answer:     hiddentoken.Hide(strings.TrimSpace(answer)),
		Model:      thread.ModelKey,
		DurationMS: &dur,
		CreatedAt:  time.Now().UTC().Format(time.RFC3339Nano),
	}
	if btwStore, ok := c.store.(BtwStore); ok {
		if saved, saveErr := btwStore.CreateBtwEntry(context.Background(), ans); saveErr == nil {
			ans = saved
		}
	}
	return ans, nil
}

// LacksMagpie reports whether req is on a Magpie route no Magpie serves. A model call with it
// would run on the harness's own login.
func LacksMagpie(req harness.TurnRequest) bool {
	return req.RouteKind == protocol.RouteKindMagpie && strings.TrimSpace(req.RouteMeta.BaseURL) == ""
}

// completeOutOfTurn answers prompt once on the thread's own harness, model and machine.
func (c *Coordinator) completeOutOfTurn(ctx context.Context, th protocol.Thread, prompt string) (string, error) {
	ctx, cancel := context.WithCancel(ctx) // ends the call's token
	defer cancel()
	execTarget, _, req := c.buildAuxTurnRequest(ctx, th)
	if execTarget == nil {
		return "", errors.New("execution target unavailable")
	}
	if LacksMagpie(req) {
		return "", MagpieUnavailable(th.ModelKey)
	}
	return harness.CompleteOnce(ctx, th.Harness, execTarget, req, prompt, carryoverSummaryTimeout)
}

// BuildAuxTurnRequest resolves execution target, effective CWD, and route metadata for out-of-band
// thread operations (context probe, /btw, rewind, auto-titling).
func (c *Coordinator) BuildAuxTurnRequest(ctx context.Context, thread protocol.Thread) (target.ExecutionTarget, string, harness.TurnRequest) {
	return c.buildAuxTurnRequest(ctx, thread)
}

func (c *Coordinator) buildAuxTurnRequest(ctx context.Context, thread protocol.Thread) (target.ExecutionTarget, string, harness.TurnRequest) {
	execTarget, cwd, req, _ := c.auxTurnRequest(ctx, thread)
	return execTarget, cwd, req
}

// auxTurnRequest is buildAuxTurnRequest with the reason when the thread's project has no folder
// to run in (*ProjectFolderError) or a model cannot use this device (*RouteError).
func (c *Coordinator) auxTurnRequest(ctx context.Context, thread protocol.Thread) (target.ExecutionTarget, string, harness.TurnRequest, error) {
	tgtCfg, err := c.store.GetTarget(ctx, thread.TargetID)
	if err != nil {
		return nil, "", harness.TurnRequest{}, nil
	}
	var owner protocol.Thread
	cloud := isCloudTarget(tgtCfg) || isCloudThreadTarget(thread)
	if cloud {
		// A cloud thread's out-of-band work runs in its (or its parent's) running sandbox (never resumes one).
		var oerr error
		owner, _, oerr = c.cloudSandboxOwner(ctx, thread)
		if oerr != nil {
			return nil, "", harness.TurnRequest{}, nil
		}
		node := c.runningSandboxNode(ctx, owner.ID)
		if node == "" {
			return nil, "", harness.TurnRequest{}, nil
		}
		tgtCfg.NodeID = node
		tgtCfg.Kind = protocol.TargetKindLocal
	}
	rt, err := c.resolveThreadNode(ctx, thread, tgtCfg.NodeID)
	if err != nil {
		return nil, "", harness.TurnRequest{}, nil
	}
	execTarget, err := rt.Target(tgtCfg)
	if err != nil {
		return nil, "", harness.TurnRequest{}, nil
	}

	effectiveCwd := namedFolder(thread)
	if owner.ID != "" && owner.ID != thread.ID {
		// For a cloud side thread, prefer the parent's live sandbox worktree/cwd so stale side
		// paths never shadow a parent worktree created or updated since the side thread opened.
		effectiveCwd = firstNonEmptyStr(namedFolder(owner), effectiveCwd)
	}
	if !cloud {
		// The folder its turns use, or none at all (TON-367).
		folder, ferr := c.CheckedThreadFolder(ctx, thread, tgtCfg, execTarget)
		if ferr != nil {
			return nil, "", harness.TurnRequest{}, ferr
		}
		if folder.CloneFirst {
			return nil, "", harness.TurnRequest{}, folderError(protocol.CheckoutFixRetry, "This thread's project isn't cloned on %s yet: send a message first", deviceName(tgtCfg))
		}
		effectiveCwd = folder.Cwd
	}
	if effectiveCwd == "" {
		effectiveCwd = strings.TrimSpace(tgtCfg.DefaultCwd)
	}

	routeInfo := c.resolveRouteForActor(ctx, thread, SenderFrom(ctx))
	if routeInfo.ForeignPersonal {
		return nil, "", harness.TurnRequest{}, nil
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

	// A running sandbox may predate a route change. Do not start a CLI there for a
	// context probe, summary or side question that a normal cloud turn would refuse.
	if cloud && cloudRouteError(thread.Harness, thread.RouteID, routeInfo, true) != nil {
		return nil, "", harness.TurnRequest{}, nil
	}
	ownerUserID := strings.TrimSpace(thread.CreatedByUserID)
	actingUserID := TurnActingUser(thread, SenderFrom(ctx))
	viaGateway := cloud
	if !cloud && routeInfo.RouteKind == protocol.RouteKindSubscription {
		if rerr := c.checkAuxSubscription(ctx, thread, tgtCfg, &routeInfo); rerr != nil {
			return nil, "", harness.TurnRequest{}, rerr
		}
	} else if !cloud {
		var denied *RouteError
		viaGateway, denied = c.modelDeviceAccess(ctx, tgtCfg, actingUserID, ownerUserID, routeInfo.RouteKind)
		if denied != nil {
			return nil, "", harness.TurnRequest{}, denied
		}
	}
	magpieElsewhere := false
	if !viaGateway {
		var rerr *RouteError
		if magpieElsewhere, rerr = c.placeMagpie(ctx, thread.WorkspaceID, actingUserID, tgtCfg, &routeInfo); rerr != nil {
			// Rewind needs the device but no model, so the target stays. Callers that do call a
			// model check LacksMagpie or RouteCoherence first.
			routeInfo.Meta.BaseURL = ""
		}
		viaGateway = magpieElsewhere
	}
	if viaGateway && routeInfo.RouteKind != protocol.RouteKindSubscription {
		// Brain/hands: provider keys never enter a cloud sandbox, machine, or another member's
		// computer, for out-of-band work either. Proxy through the gateway with a short-lived token.
		c.cfgMu.RLock()
		tokens := c.turnTokens
		c.cfgMu.RUnlock()
		tok := ""
		if ui, ok := tokens.(UserTurnTokenIssuer); ok {
			tok, _ = ui.IssueTurnTokenForUser(ctx, thread.WorkspaceID, actingUserID, thread.ID, "", routeInfo.Meta.RouteID, string(routeInfo.RouteKind), 15*time.Minute)
		} else if tokens != nil {
			tok, _ = tokens.IssueTurnToken(ctx, thread.WorkspaceID, thread.ID, "", routeInfo.Meta.RouteID, string(routeInfo.RouteKind), 15*time.Minute)
		}
		if tok == "" && !magpieElsewhere {
			return nil, "", harness.TurnRequest{}, nil
		}
		if tok != "" {
			// The token ends with this one call: ctx is the caller's, cancelled when it returns.
			context.AfterFunc(ctx, func() {
				rctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 10*time.Second)
				defer cancel()
				tokens.RevokeTurnToken(rctx, tok)
			})
		}
		base := ResolveWorkspaceAPIURL(c.serverAPIURLSnapshot(), tgtCfg.Kind)
		if cloud {
			base = c.cloudServerBase()
		} else if tgtCfg.MachineID != "" {
			if live := c.machineServerBase(); live != "" {
				base = live
			} else {
				base = MachineServerURL(c.serverAPIURLSnapshot(), tgtCfg)
			}
		}
		routeInfo.Meta.BaseURL = MachineGatewayURL(base, routeInfo.RouteKind, routeInfo.Meta.RouteID)
		if tok == "" {
			routeInfo.Meta.BaseURL = "" // as above: no way to this Magpie
		}
		routeInfo.Meta.APIKey = tok
		routeInfo.Meta.Headers = nil
	}

	extraEnv := make(map[string]string, len(tgtCfg.Env))
	for k, v := range tgtCfg.Env {
		extraEnv[k] = v
	}
	if cloud {
		for k, v := range cloudHarnessLock(thread.Harness, routeInfo) {
			extraEnv[k] = v
		}
		if thread.Harness == protocol.HarnessOpenCode {
			if m := cloudOpenCodeModel(routeInfo); m != "" {
				routeInfo.Meta.ProviderModelID = m
			}
		}
	}
	if tgtCfg.MachineID != "" {
		c.cachedMachineCLIPath(tgtCfg).apply(extraEnv)
	}
	codexCommand, shellEnv := "", map[string]string(nil)
	if !cloud && tgtCfg.MachineID == "" {
		codexCommand, shellEnv = c.lastRuntimeCLI(tgtCfg).apply(thread.Harness, extraEnv)
	}

	return execTarget, effectiveCwd, harness.TurnRequest{
		ThreadID:          thread.ID,
		TargetID:          thread.TargetID,
		Model:             thread.ModelKey,
		RouteKind:         routeInfo.RouteKind,
		RouteMeta:         routeInfo.Meta,
		Effort:            thread.Effort,
		Cwd:               effectiveCwd,
		ProviderSessionID: thread.HarnessSessionID,
		PermissionMode:    thread.PermissionMode,
		ExtraEnv:          extraEnv,
		CodexCommand:      codexCommand,
		ShellEnv:          shellEnv,
	}, nil
}
