package db_test

import (
	"context"
	"errors"
	"testing"

	"github.com/SnowingFox/ton618/server/internal/db"
	"github.com/SnowingFox/ton618/server/internal/protocol"
)

func TestChatBindingsUniquenessAndLifecycle(t *testing.T) {
	store := openTestDB(t)
	ctx := context.Background()

	ws1, err := store.CreateThread(ctx, protocol.Thread{
		WorkspaceID: db.DefaultWorkspaceID, TargetID: db.DefaultLocalTargetID,
		Title: "Payments Workstream", Harness: protocol.HarnessClaudeCode,
		IsCaptain: true, CaptainKind: protocol.CaptainKindWorkstream,
	})
	if err != nil {
		t.Fatalf("create ws1: %v", err)
	}
	t.Cleanup(func() { _ = store.DeleteThread(context.Background(), ws1.ID) })

	ws2, err := store.CreateThread(ctx, protocol.Thread{
		WorkspaceID: db.DefaultWorkspaceID, TargetID: db.DefaultLocalTargetID,
		Title: "Infra Workstream", Harness: protocol.HarnessClaudeCode,
		IsCaptain: true, CaptainKind: protocol.CaptainKindWorkstream,
	})
	if err != nil {
		t.Fatalf("create ws2: %v", err)
	}
	t.Cleanup(func() { _ = store.DeleteThread(context.Background(), ws2.ID) })

	conn, err := store.CreateConnector(ctx, protocol.Connector{
		WorkspaceID: db.DefaultWorkspaceID, Kind: protocol.ConnectorKindLark,
		Name: "Lark Bot", BotID: ws1.ID, Enabled: true,
		Lark: &protocol.LarkConnectorConfig{AppID: "cli_1", AppSecret: "sec", Domain: "lark"},
	})
	if err != nil {
		t.Fatalf("create connector: %v", err)
	}
	t.Cleanup(func() { _ = store.DeleteConnector(context.Background(), conn.ID) })

	// 1. Bind ws1 to oc_group_1.
	b1, err := store.UpsertChatBinding(ctx, protocol.ChatBinding{
		WorkspaceID: db.DefaultWorkspaceID, ThreadID: ws1.ID, ConnectorID: conn.ID,
		Provider: protocol.ConnectorKindLark, ExternalChatID: "oc_group_1", ExternalChatName: "Payments",
	})
	if err != nil || b1.ExternalChatID != "oc_group_1" || b1.ExternalChatName != "Payments" {
		t.Fatalf("upsert b1: %+v %v", b1, err)
	}

	// 2. Binding ws2 to the same (connector, oc_group_1) fails with ErrChatGroupAlreadyBound.
	if _, err := store.UpsertChatBinding(ctx, protocol.ChatBinding{
		WorkspaceID: db.DefaultWorkspaceID, ThreadID: ws2.ID, ConnectorID: conn.ID,
		Provider: protocol.ConnectorKindLark, ExternalChatID: "oc_group_1", ExternalChatName: "Payments",
	}); !errors.Is(err, db.ErrChatGroupAlreadyBound) {
		t.Fatalf("expected ErrChatGroupAlreadyBound, got %v", err)
	}

	// 3. Rebinding ws1 replaces its single binding (still only ONE row for ws1).
	b1Updated, err := store.UpsertChatBinding(ctx, protocol.ChatBinding{
		WorkspaceID: db.DefaultWorkspaceID, ThreadID: ws1.ID, ConnectorID: conn.ID,
		Provider: protocol.ConnectorKindLark, ExternalChatID: "oc_group_2", ExternalChatName: "Payments v2",
	})
	if err != nil || b1Updated.ID != b1.ID || b1Updated.ExternalChatID != "oc_group_2" || b1Updated.ExternalChatName != "Payments v2" {
		t.Fatalf("rebind ws1: %+v %v", b1Updated, err)
	}
	gotByThread, err := store.GetChatBindingByThread(ctx, ws1.ID)
	if err != nil || gotByThread.ExternalChatID != "oc_group_2" {
		t.Fatalf("GetChatBindingByThread: %+v %v", gotByThread, err)
	}
	gotByConn, err := store.GetChatBindingByConnector(ctx, conn.ID)
	if err != nil || gotByConn.ExternalChatID != "oc_group_2" {
		t.Fatalf("GetChatBindingByConnector: %+v %v", gotByConn, err)
	}

	// 4. Delete unbinds cleanly.
	if err := store.DeleteChatBindingByThread(ctx, ws1.ID); err != nil {
		t.Fatalf("delete binding: %v", err)
	}
	if _, err := store.GetChatBindingByThread(ctx, ws1.ID); !errors.Is(err, db.ErrNotFound) {
		t.Fatalf("expected ErrNotFound after delete, got %v", err)
	}
}

func TestQueuedRunSeparatesDifferentConnectorConversations(t *testing.T) {
	queue := []protocol.QueuedMessage{
		{ID: "q1", SenderUserID: "u-ada", Source: &protocol.MessageSource{Kind: protocol.MessageSourceConnector, Via: "lark", ConversationID: "conv-topic-a"}},
		{ID: "q2", SenderUserID: "u-ada", Source: &protocol.MessageSource{Kind: protocol.MessageSourceConnector, Via: "lark", ConversationID: "conv-topic-a"}},
		{ID: "q3", SenderUserID: "u-ada", Source: &protocol.MessageSource{Kind: protocol.MessageSourceConnector, Via: "lark", ConversationID: "conv-topic-b"}},
	}
	run := db.QueuedRun(queue)
	if len(run) != 2 || run[0].ID != "q1" || run[1].ID != "q2" {
		t.Fatalf("expected only same-conversation messages q1+q2 merged, got %+v", run)
	}
}
