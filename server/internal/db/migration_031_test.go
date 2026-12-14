package db_test

import (
	"context"
	"os"
	"testing"

	"github.com/SnowingFox/ton618/server/internal/db"
	"github.com/SnowingFox/ton618/server/internal/protocol"
)

// TestMigration031DetachesMainThreadConversations replays 031 against rows an older server left:
// a Lark DM that ran in the captain's main thread (detached, legacy thread recorded, id kept,
// last message seeded in the log), two group conversations of one chat keyed per @-mention root
// (merged into one per chat) and a group topic (rekeyed to its topic).
func TestMigration031DetachesMainThreadConversations(t *testing.T) {
	d := openTestDB(t)
	ctx := context.Background()
	captain, err := d.CreateThread(ctx, protocol.Thread{Title: "Cap", IsCaptain: true, WorkspaceID: db.DefaultWorkspaceID, TargetID: db.DefaultLocalTargetID, Harness: protocol.HarnessClaudeCode})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = d.DeleteThread(context.Background(), captain.ID) })
	if _, err := d.Pool().Exec(ctx, `INSERT INTO connectors (id, workspace_id, kind, name, bot_id, config, enabled)
		VALUES ('conn-031', $1, 'lark', 'L', $2, '{"appId":"cli","appSecret":"s","domain":"feishu"}', TRUE)`, db.DefaultWorkspaceID, captain.ID); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = d.DeleteConnector(context.Background(), "conn-031") })

	up := func(key string, meta protocol.ExternalConversationMeta) protocol.ExternalConversation {
		c, err := d.UpsertExternalConversation(ctx, protocol.ExternalConversation{ConnectorID: "conn-031", ExternalKey: key, ThreadID: captain.ID, Meta: meta})
		if err != nil {
			t.Fatal(err)
		}
		return c
	}
	dm := up("lark:oc_dm", protocol.ExternalConversationMeta{ChatID: "oc_dm", ChatType: "p2p", Sender: "ou_a", LastMessageText: "hi", LastMessageID: "lark:om_1", LastMessageAt: "2026-12-14T03:47:33Z"})
	up("lark:oc_grp:om_a", protocol.ExternalConversationMeta{ChatID: "oc_grp", ChatType: "group", RootMessageID: "om_a"})
	newer := up("lark:oc_grp:om_b", protocol.ExternalConversationMeta{ChatID: "oc_grp", ChatType: "group", RootMessageID: "om_b"})
	topic := up("lark:oc_grp:om_c", protocol.ExternalConversationMeta{ChatID: "oc_grp", ChatType: "group", RootMessageID: "om_c", ThreadID: "omt_7"})

	sql, err := os.ReadFile("migrations/031_integration_threads.sql")
	if err != nil {
		t.Fatal(err)
	}
	for i := 0; i < 2; i++ { // idempotent
		if _, err := d.Pool().Exec(ctx, string(sql)); err != nil {
			t.Fatalf("run 031 (pass %d): %v", i+1, err)
		}
	}

	gotDM, err := d.GetExternalConversation(ctx, dm.ID)
	if err != nil {
		t.Fatalf("dm conversation must keep its id: %v", err)
	}
	if gotDM.ThreadID != "" || gotDM.LegacyThreadID != captain.ID {
		t.Fatalf("dm should be detached from the main thread with its history pointer: thread=%q legacy=%q", gotDM.ThreadID, gotDM.LegacyThreadID)
	}
	msgs, err := d.ListConversationMessages(ctx, dm.ID, 10)
	if err != nil || len(msgs) != 1 || msgs[0].Text != "hi" || msgs[0].Direction != "in" {
		t.Fatalf("last message not seeded into the log: %+v %v", msgs, err)
	}

	grp, err := d.GetExternalConversationByKey(ctx, "conn-031", "lark:oc_grp")
	if err != nil {
		t.Fatalf("group chat not merged into one conversation: %v", err)
	}
	if grp.ID != newer.ID {
		t.Fatalf("group merge should keep the newest row (%s), kept %s", newer.ID, grp.ID)
	}
	if _, err := d.GetExternalConversationByKey(ctx, "conn-031", "lark:oc_grp:om_a"); err == nil {
		t.Fatalf("older per-mention group row should be gone")
	}
	gotTopic, err := d.GetExternalConversationByKey(ctx, "conn-031", "lark:oc_grp:topic:omt_7")
	if err != nil || gotTopic.ID != topic.ID {
		t.Fatalf("topic not rekeyed: %+v %v", gotTopic, err)
	}

	// The repository round-trips the new columns.
	th, err := d.CreateThread(ctx, protocol.Thread{Title: "Lark · Ann", WorkspaceID: db.DefaultWorkspaceID, TargetID: db.DefaultLocalTargetID, Harness: protocol.HarnessClaudeCode, IntegrationBotID: captain.ID})
	if err != nil {
		t.Fatal(err)
	}
	if th.IntegrationBotID != captain.ID || th.CrewOfCaptain {
		t.Fatalf("integration thread fields: %+v", th)
	}
	linked, err := d.SetConversationThread(ctx, dm.ID, th.ID, "")
	if err != nil || linked != th.ID {
		t.Fatalf("link thread: %q %v", linked, err)
	}
	if again, _ := d.SetConversationThread(ctx, dm.ID, "other", ""); again != th.ID {
		t.Fatalf("a second link must not steal the conversation: %q", again)
	}
	crew, err := d.CreateThread(ctx, protocol.Thread{Title: "crew", WorkspaceID: db.DefaultWorkspaceID, TargetID: db.DefaultLocalTargetID, Harness: protocol.HarnessClaudeCode, CaptainID: captain.ID, OriginThreadID: th.ID})
	if err != nil {
		t.Fatal(err)
	}
	list, err := d.ListThreads(ctx, db.ThreadFilter{WorkspaceID: db.DefaultWorkspaceID, OriginThreadID: th.ID})
	if err != nil || len(list) != 1 || list[0].ID != crew.ID || !list[0].CrewOfCaptain {
		t.Fatalf("origin filter: %+v %v", list, err)
	}
	ints, err := d.ListThreads(ctx, db.ThreadFilter{WorkspaceID: db.DefaultWorkspaceID, IntegrationBotID: captain.ID})
	if err != nil || len(ints) != 1 || ints[0].ID != th.ID {
		t.Fatalf("integration filter: %+v %v", ints, err)
	}
	muted := true
	upd, err := d.UpdateConversationFlags(ctx, dm.ID, &muted, nil, true)
	if err != nil || !upd.Muted || upd.Paused || upd.ReadAt == "" {
		t.Fatalf("flags: %+v %v", upd, err)
	}
}
