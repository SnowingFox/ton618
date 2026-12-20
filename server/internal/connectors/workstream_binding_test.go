package connectors

import (
	"context"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/SnowingFox/ton618/server/internal/db"
	"github.com/SnowingFox/ton618/server/internal/protocol"
	"github.com/SnowingFox/ton618/server/internal/turn"
)

type memBindingStore struct {
	*integrationStore
	bmu      sync.Mutex
	bindings map[string]protocol.ChatBinding // threadID -> binding
}

func (s *memBindingStore) GetChatBindingByConnector(_ context.Context, connectorID string) (protocol.ChatBinding, error) {
	s.bmu.Lock()
	defer s.bmu.Unlock()
	for _, b := range s.bindings {
		if b.ConnectorID == connectorID {
			return b, nil
		}
	}
	return protocol.ChatBinding{}, db.ErrNotFound
}

func (s *memBindingStore) GetChatBindingByConnectorAndChat(_ context.Context, connectorID, externalChatID string) (protocol.ChatBinding, error) {
	s.bmu.Lock()
	defer s.bmu.Unlock()
	for _, b := range s.bindings {
		if b.ConnectorID == connectorID && b.ExternalChatID == externalChatID {
			return b, nil
		}
	}
	return protocol.ChatBinding{}, db.ErrNotFound
}

func (s *memBindingStore) GetChatBindingByThread(_ context.Context, threadID string) (protocol.ChatBinding, error) {
	s.bmu.Lock()
	defer s.bmu.Unlock()
	if b, ok := s.bindings[threadID]; ok {
		return b, nil
	}
	return protocol.ChatBinding{}, db.ErrNotFound
}

type fakeQueueSender struct {
	mu      sync.Mutex
	queued  bool
	calls   []capturedSend
	ch      chan capturedSend
	turnSeq int
}

func newFakeQueueSender() *fakeQueueSender {
	return &fakeQueueSender{ch: make(chan capturedSend, 16)}
}

func (s *fakeQueueSender) SendOrSteer(context.Context, string, turn.StartTurnInput) (turn.SendResult, error) {
	panic("Workstream delivery should use SendOrQueue when QueueSender is implemented")
}

func (s *fakeQueueSender) SendOrQueue(_ context.Context, threadID string, in turn.StartTurnInput) (turn.QueueResult, error) {
	s.mu.Lock()
	s.turnSeq++
	tid := "turn-q"
	wasQueued := s.queued
	item := capturedSend{threadID: threadID, input: in}
	s.calls = append(s.calls, item)
	s.mu.Unlock()
	s.ch <- item
	if wasQueued {
		return turn.QueueResult{
			Queued: &protocol.QueuedMessage{
				ID:           "q-1",
				ThreadID:     threadID,
				SenderUserID: in.UserID,
				Message:      in.Message,
				Source:       in.Source,
			},
		}, nil
	}
	return turn.QueueResult{
		SendResult: turn.SendResult{Turn: &protocol.TurnRecord{ID: tid, ThreadID: threadID, Source: in.Source}},
	}, nil
}

func (s *fakeQueueSender) wait(t *testing.T) capturedSend {
	t.Helper()
	select {
	case got := <-s.ch:
		return got
	case <-time.After(3 * time.Second):
		t.Fatal("timed out waiting for SendOrQueue call")
		return capturedSend{}
	}
}

func TestWorkstreamLarkBindingEnforcesMembersAndUsesSendOrQueue(t *testing.T) {
	qs := newFakeQueueSender()
	var bs *memBindingStore
	ids := newMemIdentities()
	ids.links["conn-lark|ou_owner"] = "user-owner"
	ids.links["conn-lark|ou_ada"] = "user-ada"
	ids.links["conn-lark|ou_outsider"] = "user-outsider"
	ids.members["ws-1|user-owner"] = true
	ids.members["ws-1|user-ada"] = true
	ids.members["ws-1|user-outsider"] = true // workspace member, NOT workstream member

	h, c := newLarkHarnessWith(t, protocol.LarkConnectorConfig{
		AppID:     "cli_ws",
		AppSecret: "sec_ws",
		Domain:    "lark",
	}, func(d *Deps) {
		ts := &threadStore{memStore: d.Store.(*memStore), threads: map[string]protocol.Thread{}}
		is := &integrationStore{threadStore: ts}
		bs = &memBindingStore{integrationStore: is, bindings: map[string]protocol.ChatBinding{}}
		d.Store = bs
		d.Sender = qs
		d.Identities = ids
		d.PublicURL = "https://ton.example"
	})

	wsThread := protocol.Thread{
		ID:              c.BotID,
		WorkspaceID:     "ws-1",
		IsCaptain:       true,
		CaptainKind:     protocol.CaptainKindWorkstream,
		Title:           "Payments Migration",
		CreatedByUserID: "user-owner",
		EditorUserIDs:   []string{"user-ada"},
	}
	bs.setThread(wsThread)

	stream := h.start(t)

	// 1. Before binding a group, Workstream refuses Lark messages cleanly.
	stream.push(t, larkEvent("ev-unbound", "om_0", "oc_team", "group", "ou_owner", "text", `{"text":"@_user_1 hi"}`, botMentionJSON))
	waitFor(t, "unbound workstream notice", func() bool { return h.api.replyCount() == 1 })
	if !strings.Contains(replyText(t, h.api.lastReply(t)), "hasn't bound") {
		t.Fatalf("unexpected unbound notice: %q", replyText(t, h.api.lastReply(t)))
	}

	// 2. Bind oc_team in chat_bindings (DB store takes precedence even without config.BoundGroupID).
	bs.bmu.Lock()
	bs.bindings[wsThread.ID] = protocol.ChatBinding{
		ID:               "bind-1",
		WorkspaceID:      "ws-1",
		ThreadID:         wsThread.ID,
		ConnectorID:      c.ID,
		Provider:         protocol.ConnectorKindLark,
		ExternalChatID:   "oc_team",
		ExternalChatName: "Payments Team",
	}
	bs.bmu.Unlock()

	// 3. Linked workspace member who is NOT a Workstream member is refused.
	stream.push(t, larkEvent("ev-out", "om_out", "oc_team", "group", "ou_outsider", "text", `{"text":"@_user_1 secret?"}`, botMentionJSON))
	waitFor(t, "non-member workstream refusal", func() bool { return h.api.replyCount() == 2 })
	if !strings.Contains(replyText(t, h.api.lastReply(t)), "not a member of this workstream") {
		t.Fatalf("unexpected non-member refusal: %q", replyText(t, h.api.lastReply(t)))
	}

	// 4. Workstream member (Ada) @-mention routes via SendOrQueue directly to wsThread.ID.
	stream.push(t, larkEvent("ev-ada", "om_ada", "oc_team", "group", "ou_ada", "text", `{"text":"@_user_1 start migration"}`, botMentionJSON))
	gotAda := qs.wait(t)
	if gotAda.threadID != wsThread.ID || gotAda.input.UserID != "user-ada" ||
		gotAda.input.Source == nil || gotAda.input.Source.Title != "Payments Team" || gotAda.input.Source.ExternalMessageID != "om_ada" {
		t.Fatalf("unexpected SendOrQueue delivery for Ada: %+v", gotAda)
	}

	// 5. While Ada's turn is running, Owner sends two queued messages (merged on drain).
	qs.mu.Lock()
	qs.queued = true
	qs.mu.Unlock()
	stream.push(t, larkEvent("ev-q1", "om_q1", "oc_team", "group", "ou_owner", "text", `{"text":"@_user_1 also check fees"}`, botMentionJSON))
	gotQ1 := qs.wait(t)
	stream.push(t, larkEvent("ev-q2", "om_q2", "oc_team", "group", "ou_owner", "text", `{"text":"@_user_1 and taxes"}`, botMentionJSON))
	gotQ2 := qs.wait(t)

	// Queued messages must NOT overwrite the live turn's ReplyToMessageID on conv.Meta.
	conv, _ := h.store.convByKey("lark:oc_team")
	if conv.Meta.ReplyToMessageID != "om_ada" {
		t.Fatalf("queued messages clobbered active turn ReplyToMessageID: got %q, want om_ada", conv.Meta.ReplyToMessageID)
	}

	// Simulate DrainThreadQueue merging om_q1 + om_q2 into one turn (MergedMessageIDs = ["om_q1"], ExternalMessageID = "om_q2").
	mergedSrc := *gotQ2.input.Source
	mergedSrc.MergedMessageIDs = []string{gotQ1.input.Source.ExternalMessageID}
	h.m.NotifyTurnCompleted(wsThread, protocol.TurnRecord{
		ID: "turn-ada", ThreadID: wsThread.ID, Source: gotAda.input.Source,
	}, protocol.TurnStatusCompleted, "Migration started.")
	h.m.NotifyTurnCompleted(wsThread, protocol.TurnRecord{
		ID: "turn-owner-merged", ThreadID: wsThread.ID, Source: &mergedSrc,
	}, protocol.TurnStatusCompleted, "Checked fees and taxes.")

	if h.api.liveReactions() != 0 {
		t.Fatalf("expected all typing reactions (om_ada, om_q1, om_q2) cleared, got %d left", h.api.liveReactions())
	}
	if last := h.api.lastReply(t); last.messageID != "om_q2" || !strings.Contains(last.content, "Checked fees and taxes.") {
		t.Fatalf("merged queued reply went to wrong target: %+v", last)
	}
}

func TestWorkstreamChatBindingOverridesDisabledGroupSwitchAndClearsMergedLaunchFailure(t *testing.T) {
	qs := newFakeQueueSender()
	var bs *memBindingStore
	ids := newMemIdentities()
	ids.links["conn-lark|ou_owner"] = "user-owner"
	ids.members["ws-1|user-owner"] = true

	// Config has GroupChats=false and empty BoundGroupID, while chat_bindings binds oc_team.
	h, c := newLarkHarnessWith(t, protocol.LarkConnectorConfig{
		AppID:     "cli_ws",
		AppSecret: "sec_ws",
		Domain:    "lark",
		Access:    &protocol.LarkAccessPolicy{Mode: protocol.LarkAccessAllowlist, GroupChats: boolPtr(false)},
	}, func(d *Deps) {
		ts := &threadStore{memStore: d.Store.(*memStore), threads: map[string]protocol.Thread{}}
		is := &integrationStore{threadStore: ts}
		bs = &memBindingStore{integrationStore: is, bindings: map[string]protocol.ChatBinding{}}
		d.Store = bs
		d.Sender = qs
		d.Identities = ids
	})
	wsThread := protocol.Thread{
		ID: c.BotID, WorkspaceID: "ws-1", IsCaptain: true,
		CaptainKind: protocol.CaptainKindWorkstream, Title: "Payments", CreatedByUserID: "user-owner",
	}
	bs.setThread(wsThread)
	bs.bindings[wsThread.ID] = protocol.ChatBinding{
		ID: "b1", WorkspaceID: "ws-1", ThreadID: wsThread.ID, ConnectorID: c.ID,
		Provider: protocol.ConnectorKindLark, ExternalChatID: "oc_team", ExternalChatName: "Payments",
	}

	stream := h.start(t)
	stream.push(t, larkEvent("ev-1", "om_1", "oc_team", "group", "ou_owner", "text", `{"text":"@_user_1 part 1"}`, botMentionJSON))
	got1 := qs.wait(t)
	qs.mu.Lock()
	qs.queued = true
	qs.mu.Unlock()
	stream.push(t, larkEvent("ev-2", "om_2", "oc_team", "group", "ou_owner", "text", `{"text":"@_user_1 part 2"}`, botMentionJSON))
	got2 := qs.wait(t)

	// Launch failure on merged turn clears typing reactions for BOTH om_1 and om_2.
	mergedSrc := *got2.input.Source
	mergedSrc.MergedMessageIDs = []string{got1.input.Source.ExternalMessageID}
	h.m.NotifyTurnLaunchFailed(wsThread, protocol.TurnRecord{
		ID: "turn-fail", ThreadID: wsThread.ID, Source: &mergedSrc,
	}, "sandbox_error", db.ErrNotFound)

	if h.api.liveReactions() != 0 {
		t.Fatalf("expected all merged typing reactions cleared on launch failure, got %d", h.api.liveReactions())
	}

	// Dropped queued message clears typing reaction and posts failure notice when requested.
	stream.push(t, larkEvent("ev-3", "om_3", "oc_team", "group", "ou_owner", "text", `{"text":"@_user_1 dropped msg"}`, botMentionJSON))
	got3 := qs.wait(t)
	beforeDrop := h.api.replyCount()
	h.m.NotifyMessagesDropped(wsThread, []*protocol.MessageSource{got3.input.Source}, true, "validation error")
	if h.api.liveReactions() != 0 {
		t.Fatalf("expected dropped message typing reaction cleared, got %d", h.api.liveReactions())
	}
	if h.api.replyCount() != beforeDrop+1 || !strings.Contains(h.api.lastReply(t).content, chatTurnFailedText) {
		t.Fatalf("expected generic failure notice on dropped turn, got %+v", h.api.lastReply(t))
	}
}

func TestWorkspaceWorkstreamsLarkBotRoutesMultipleWorkstreams1To1(t *testing.T) {
	qs := newFakeQueueSender()
	var bs *memBindingStore
	ids := newMemIdentities()
	ids.links["conn-lark|ou_ana"] = "user-ana"
	ids.links["conn-lark|ou_ben"] = "user-ben"
	ids.members["ws-1|user-ana"] = true
	ids.members["ws-1|user-ben"] = true

	h, c := newLarkHarnessWith(t, protocol.LarkConnectorConfig{
		AppID:     "cli_workspace_ws",
		AppSecret: "sec_workspace_ws",
		Domain:    "lark",
	}, func(d *Deps) {
		ts := &threadStore{memStore: d.Store.(*memStore), threads: map[string]protocol.Thread{}}
		is := &integrationStore{threadStore: ts}
		bs = &memBindingStore{integrationStore: is, bindings: map[string]protocol.ChatBinding{}}
		d.Store = bs
		d.Sender = qs
		d.Identities = ids
		d.PublicURL = "https://ton.example"
	})

	// Convert the connector to the workspace-level Workstreams Lark bot (Scope="workstreams", BotID="").
	c.Scope = protocol.ConnectorScopeWorkstreams
	c.BotID = ""
	bs.memStore.mu.Lock()
	bs.memStore.connectors[c.ID] = c
	bs.memStore.mu.Unlock()

	wsPayments := protocol.Thread{
		ID: "ws-payments", WorkspaceID: "ws-1", IsCaptain: true,
		CaptainKind: protocol.CaptainKindWorkstream, Title: "Payments",
		CreatedByUserID: "user-ana",
	}
	wsInfra := protocol.Thread{
		ID: "ws-infra", WorkspaceID: "ws-1", IsCaptain: true,
		CaptainKind: protocol.CaptainKindWorkstream, Title: "Infra",
		CreatedByUserID: "user-ben",
	}
	bs.setThread(wsPayments)
	bs.setThread(wsInfra)
	bs.bindings[wsPayments.ID] = protocol.ChatBinding{
		ID: "b-pay", WorkspaceID: "ws-1", ThreadID: wsPayments.ID, ConnectorID: c.ID,
		Provider: protocol.ConnectorKindLark, ExternalChatID: "oc_payments", ExternalChatName: "Payments Group",
	}
	bs.bindings[wsInfra.ID] = protocol.ChatBinding{
		ID: "b-inf", WorkspaceID: "ws-1", ThreadID: wsInfra.ID, ConnectorID: c.ID,
		Provider: protocol.ConnectorKindLark, ExternalChatID: "oc_infra", ExternalChatName: "Infra Group",
	}

	stream := h.start(t)

	// 1. DM to workspace Workstreams bot is refused cleanly.
	stream.push(t, larkEvent("ev-dm", "om_dm", "oc_dm", "p2p", "ou_ana", "text", `{"text":"hello"}`, ""))
	waitFor(t, "dm refusal", func() bool { return h.api.replyCount() == 1 })
	if !strings.Contains(replyText(t, h.api.lastReply(t)), "bind that group to a workstream") {
		t.Fatalf("unexpected DM refusal: %q", replyText(t, h.api.lastReply(t)))
	}

	// 2. @mention in an unbound group is refused cleanly.
	stream.push(t, larkEvent("ev-unbound", "om_unb", "oc_other", "group", "ou_ana", "text", `{"text":"@_user_1 hi"}`, botMentionJSON))
	waitFor(t, "unbound group refusal", func() bool { return h.api.replyCount() == 2 })
	if !strings.Contains(replyText(t, h.api.lastReply(t)), "isn't bound to a workstream") {
		t.Fatalf("unexpected unbound group refusal: %q", replyText(t, h.api.lastReply(t)))
	}

	// 3. Non-@mention in a bound group is silently ignored.
	stream.push(t, larkEvent("ev-nomention", "om_no", "oc_payments", "group", "ou_ana", "text", `{"text":"just chatting"}`, ""))
	time.Sleep(80 * time.Millisecond)
	if h.api.replyCount() != 2 {
		t.Fatalf("expected non-mention ignored, got %d replies", h.api.replyCount())
	}

	// 4. Ben (member of Infra, NOT Payments) is refused in oc_payments.
	stream.push(t, larkEvent("ev-ben-pay", "om_bp", "oc_payments", "group", "ou_ben", "text", `{"text":"@_user_1 status?"}`, botMentionJSON))
	waitFor(t, "cross-workstream non-member refusal", func() bool { return h.api.replyCount() == 3 })
	if !strings.Contains(replyText(t, h.api.lastReply(t)), "not a member of this workstream") {
		t.Fatalf("unexpected non-member refusal: %q", replyText(t, h.api.lastReply(t)))
	}

	// 5. Ana in oc_payments routes to wsPayments; Ben in oc_infra routes to wsInfra — through the SAME workspace bot.
	stream.push(t, larkEvent("ev-ana-pay", "om_ap", "oc_payments", "group", "ou_ana", "text", `{"text":"@_user_1 audit webhooks"}`, botMentionJSON))
	gotPay := qs.wait(t)
	if gotPay.threadID != wsPayments.ID || gotPay.input.UserID != "user-ana" || gotPay.input.Source.Title != "Payments Group" {
		t.Fatalf("unexpected Payments routing: %+v", gotPay)
	}

	stream.push(t, larkEvent("ev-ben-inf", "om_bi", "oc_infra", "group", "ou_ben", "text", `{"text":"@_user_1 check nodes"}`, botMentionJSON))
	gotInf := qs.wait(t)
	if gotInf.threadID != wsInfra.ID || gotInf.input.UserID != "user-ben" || gotInf.input.Source.Title != "Infra Group" {
		t.Fatalf("unexpected Infra routing: %+v", gotInf)
	}

	// 6. Completed turns mirror back to each workstream's own bound group.
	h.m.NotifyTurnCompleted(wsPayments, protocol.TurnRecord{ID: "t-pay", ThreadID: wsPayments.ID, Source: gotPay.input.Source}, protocol.TurnStatusCompleted, "Webhooks audited.")
	if last := h.api.lastReply(t); last.messageID != "om_ap" || !strings.Contains(last.content, "Webhooks audited.") {
		t.Fatalf("Payments reply went to wrong target: %+v", last)
	}
	h.m.NotifyTurnCompleted(wsInfra, protocol.TurnRecord{ID: "t-inf", ThreadID: wsInfra.ID, Source: gotInf.input.Source}, protocol.TurnStatusCompleted, "Nodes healthy.")
	if last := h.api.lastReply(t); last.messageID != "om_bi" || !strings.Contains(last.content, "Nodes healthy.") {
		t.Fatalf("Infra reply went to wrong target: %+v", last)
	}

	// 7. Unbinding wsPayments stops future turn completions from leaking back to oc_payments.
	repliesBeforeUnbind := h.api.replyCount()
	bs.bmu.Lock()
	delete(bs.bindings, wsPayments.ID)
	bs.bmu.Unlock()
	h.m.NotifyTurnCompleted(wsPayments, protocol.TurnRecord{ID: "t-pay-2", ThreadID: wsPayments.ID, Source: &protocol.MessageSource{
		Kind: protocol.MessageSourceConnector, Via: "lark", ConversationID: gotPay.input.Source.ConversationID, ExternalMessageID: "om_ap_2",
	}}, protocol.TurnStatusCompleted, "Should not leak.")
	if h.api.replyCount() != repliesBeforeUnbind {
		t.Fatalf("reply leaked to unbound group after unbind")
	}

	// 8. DeliverLinkedChat works through the workspace Workstreams Lark bot after linking.
	if err := h.m.DeliverLinkedChat(context.Background(), c.ID, ChatMessage{
		Provider: protocol.ConnectorKindLark, MessageID: "om_linked", ChatID: "oc_infra",
		ChatKind: ChatKindGroup, ChatType: "group", SenderID: "ou_ben", Text: "check certs", MentionsBot: true,
	}, "user-ben"); err != nil {
		t.Fatalf("DeliverLinkedChat on workspace bot: %v", err)
	}
	gotLinked := qs.wait(t)
	if gotLinked.threadID != wsInfra.ID || gotLinked.input.UserID != "user-ben" {
		t.Fatalf("DeliverLinkedChat routed wrong: %+v", gotLinked)
	}
}
