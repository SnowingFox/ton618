package connectors

import (
	"context"
	"errors"
	"fmt"
	"io"
	"log"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/SnowingFox/ton618/server/internal/db"
	"github.com/SnowingFox/ton618/server/internal/protocol"
	"github.com/SnowingFox/ton618/server/internal/testdb"
)

// chatGroup is a captain bound to a Lark group, on Postgres. Each manager is a server of its own.
type chatGroup struct {
	t       *testing.T
	store   *db.DB
	lark    *fakeLarkAPI
	captain protocol.Thread
	conv    protocol.ExternalConversation
}

func newChatGroup(t *testing.T) *chatGroup {
	t.Helper()
	ctx := context.Background()
	store, err := db.Open(ctx, testdb.DSN(t))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(store.Close)
	if err := errors.Join(store.Migrate(ctx), store.SeedLocalDefaults(ctx)); err != nil {
		t.Fatal(err)
	}
	g := &chatGroup{t: t, store: store, lark: &fakeLarkAPI{bot: LarkBot{OpenID: "ou_bot"}}}
	g.captain, err = store.CreateThread(ctx, protocol.Thread{WorkspaceID: db.DefaultWorkspaceID, TargetID: db.DefaultLocalTargetID, Title: "Payments",
		Harness: protocol.HarnessClaudeCode, IsCaptain: true, CreatedByUserID: db.DefaultUserID})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = store.DeleteThread(ctx, g.captain.ID) })
	c, err := store.CreateConnector(ctx, protocol.Connector{WorkspaceID: db.DefaultWorkspaceID, Kind: protocol.ConnectorKindLark, Name: "Lark", BotID: g.captain.ID, Enabled: true,
		Lark: &protocol.LarkConnectorConfig{AppID: "cli_" + uuid.NewString()[:8], AppSecret: "s", BoundGroupID: "oc_group"}})
	if err != nil {
		t.Fatal(err)
	}
	g.conv, err = store.UpsertExternalConversation(ctx, protocol.ExternalConversation{ConnectorID: c.ID, ExternalKey: "lark:oc_group", ThreadID: g.captain.ID,
		Meta: protocol.ExternalConversationMeta{ChatID: "oc_group", ChatType: "group", ReplyToMessageID: "om_1"}})
	if err != nil {
		t.Fatal(err)
	}
	return g
}

func (g *chatGroup) server() *Manager {
	m := NewManager(Deps{Store: g.store, Sender: newFakeSender(), Logger: log.New(io.Discard, "", 0), SendRetryDelay: time.Millisecond,
		NewLarkAPI: func(protocol.LarkConnectorConfig) LarkAPI { return g.lark }})
	g.t.Cleanup(func() { m.Close(context.Background()) })
	return m
}

func (g *chatGroup) turn() protocol.TurnRecord {
	g.t.Helper()
	tr, err := g.store.CreateTurn(context.Background(), protocol.TurnRecord{ThreadID: g.captain.ID, UserMessage: "hi", Status: protocol.TurnStatusCompleted,
		Source: &protocol.MessageSource{Kind: protocol.MessageSourceConnector, ConversationID: g.conv.ID, ExternalMessageID: "om_" + uuid.NewString()[:8]}})
	if err != nil {
		g.t.Fatal(err)
	}
	return tr
}

func (g *chatGroup) end(tr protocol.TurnRecord, text string) {
	g.t.Helper()
	if err := g.store.PutChatAnswers(context.Background(), db.ChatAnswersFor(g.captain, tr.ID, db.ChatAnswerCompleted, text, "", tr.Source)); err != nil {
		g.t.Fatal(err)
	}
}

// round is one look for answers, until everything found is sent.
func (g *chatGroup) round(m *Manager) {
	m.takeAnswers()
	for m.answers.sending.Load() > 0 {
		time.Sleep(time.Millisecond)
	}
}

// due makes everything that waits, or is claimed, due now.
func (g *chatGroup) due() {
	g.t.Helper()
	if _, err := g.store.Pool().Exec(context.Background(), `UPDATE chat_answers SET try_at = clock_timestamp() - INTERVAL '1 second' WHERE settled_at IS NULL AND conversation_id = $1`, g.conv.ID); err != nil {
		g.t.Fatal(err)
	}
}

func (g *chatGroup) said(want ...string) {
	g.t.Helper()
	g.lark.mu.Lock()
	defer g.lark.mu.Unlock()
	var got []string
	for _, r := range g.lark.replies {
		got = append(got, r.content)
	}
	if !slices.EqualFunc(got, want, strings.Contains) {
		g.t.Fatalf("the group got %d messages %.300q, want %.300q", len(got), got, want)
	}
}

func (g *chatGroup) lines(tr protocol.TurnRecord) (out []string) {
	g.t.Helper()
	blocks, err := g.store.ListBlocks(context.Background(), g.captain.ID)
	if err != nil {
		g.t.Fatal(err)
	}
	for _, b := range blocks {
		if b.TurnID == tr.ID && b.Kind == protocol.BlockKindError {
			out = append(out, b.Code+": "+b.Message)
		}
	}
	return out
}

// Three messages of the largest size a Lark text part has.
func threeParts() (text string) {
	for _, name := range []string{"ONE", "TWO", "THREE"} {
		text += name + strings.Repeat("x", larkTextLimit-len(name)-2) + "\n\n"
	}
	return text
}

// A turn that ends in a server which gave its chats to the next one: the next one sends the answer, once.
func TestAnswerOfADrainingServerIsSentByTheNext(t *testing.T) {
	g := newChatGroup(t)
	ctx := context.Background()
	old, next := g.server(), g.server()
	old.Start(ctx)
	tr := g.turn()
	old.Close(ctx)
	g.end(tr, "All \x00green.") // a character that Postgres refuses
	old.SendAnswers()
	time.Sleep(50 * time.Millisecond)
	g.said()
	next.Start(ctx)
	waitFor(t, "the answer", func() bool { return g.lark.replyCount() == 1 })
	g.end(tr, "All green.") // stored again after a lost answer from the database
	g.round(next)
	g.said("All green.")
}

// Two servers look at the same time, as in a hot reload.
func TestTwoServersSendAnAnswerOnce(t *testing.T) {
	g := newChatGroup(t)
	a, b := g.server(), g.server()
	var want []string
	for i := range 20 {
		text := fmt.Sprintf("answer %02d", i)
		g.end(g.turn(), text)
		want = append(want, text)
	}
	var wg sync.WaitGroup
	for _, m := range []*Manager{a, b, a, b, a, b} {
		wg.Go(func() { g.round(m) })
	}
	wg.Wait()
	for range 5 {
		g.round(a)
	}
	slices.SortFunc(g.lark.replies, func(x, y larkReply) int { return strings.Compare(x.content, y.content) })
	g.said(want...)
}

// A server that dies between the claim and the end of the send: the next one sends what is not noted as
// sent, with the same key, so Lark drops a message that did arrive.
func TestAnswerAfterACrash(t *testing.T) {
	g := newChatGroup(t)
	ctx := context.Background()
	g.end(g.turn(), threeParts())
	var dead db.ChatAnswer
	taken, err := g.store.TakeChatAnswers(ctx, partClaim, 100)
	for _, a := range taken {
		if a.ConversationID == g.conv.ID {
			dead = a
		}
	}
	if err != nil || dead.ID == "" {
		t.Fatalf("take: %+v, %v", taken, err)
	}
	next := g.server()
	g.round(next)
	g.said() // still claimed
	if err := g.store.ChatPartsSent(ctx, dead.ID, []string{"text:0"}); err != nil {
		t.Fatal(err)
	}
	var keys []string
	g.lark.onReply = func(_, key string) error { keys = append(keys, key); return nil }
	// The dead server had sent the second part, but could not note it.
	lost := &ReplyProgress{m: next, answer: dead, tries: 1}
	var sentKey string
	if _, err := lost.Send(ctx, []string{"text:1"}, func(_ context.Context, key string) (string, error) {
		sentKey = key
		return "", errors.New("it died here")
	}); err == nil {
		t.Fatal("want the error of the send")
	}
	g.due()
	g.round(next)
	g.said("TWO", "THREE")
	if len(keys) != 2 || keys[0] != sentKey || keys[0] == keys[1] || len(sentKey) == 0 || len(sentKey) > 50 {
		t.Fatalf("keys %q, the dead server used %q", keys, sentKey)
	}
	// The dead one was only slow: it must not send on.
	if _, err := lost.Send(ctx, []string{"text:2"}, func(context.Context, string) (string, error) { t.Error("sent without the claim"); return "", nil }); !errors.Is(err, errAnswerTaken) {
		t.Fatalf("send after losing the claim: %v", err)
	}
}

// The second of three messages fails: the next try sends the second and the third.
func TestAnswerGoesOnAfterTheFailedPart(t *testing.T) {
	g := newChatGroup(t)
	m := g.server()
	tr := g.turn()
	g.end(tr, threeParts())
	failures := 2
	g.lark.onReply = func(content, _ string) error {
		if strings.Contains(content, "TWO") && failures > 0 {
			failures--
			return errors.New("lark is busy")
		}
		return nil
	}
	g.round(m)
	g.said("ONE")
	g.round(m) // not before the pause is over
	g.said("ONE")
	g.due()
	g.round(m)
	g.due()
	g.round(m)
	g.said("ONE", "TWO", "THREE")
	if got := g.lines(tr); len(got) != 0 {
		t.Fatalf("the thread complains about an answer that arrived: %q", got)
	}
}

// After the last try the thread says it, once.
func TestAnswerThatNeverArrivesIsSaidInTheThread(t *testing.T) {
	g := newChatGroup(t)
	m := g.server()
	tr := g.turn()
	g.end(tr, "All green.")
	tries := 0
	g.lark.onReply = func(string, string) error { tries++; return errors.New("the bot is not in the group") }
	for range len(answerWaits) + 3 {
		g.round(m)
		g.due()
	}
	g.said()
	want := []string{"answer_not_delivered: It didn't reach the chat: the bot is not in the group"}
	if got := g.lines(tr); tries != len(answerWaits)+1 || !slices.Equal(got, want) {
		t.Fatalf("%d tries, the thread says %q, want %q", tries, got, want)
	}
}

// The captain's own reply of three messages breaks at the second. What the turn ends with is not added, the
// thread says that a part is missing, and the same reply again sends only the rest.
func TestOwnReplyThatBrokeOff(t *testing.T) {
	for name, again := range map[string]bool{"sent again": true, "left as it is": false} {
		t.Run(name, func(t *testing.T) {
			g := newChatGroup(t)
			m := g.server()
			tr := g.turn()
			broken := true
			g.lark.onReply = func(content, _ string) error {
				if broken && strings.Contains(content, "TWO") {
					return errors.New("lark is busy")
				}
				return nil
			}
			in := ReplyInput{Text: threeParts(), TurnID: tr.ID, ReplyToMessageID: tr.Source.ExternalMessageID}
			if _, err := m.ReplyWith(context.Background(), g.conv.ID, in); err == nil || !strings.Contains(err.Error(), "only a part") {
				t.Fatalf("reply: %v", err)
			}
			broken = false
			want := []string{"ONE"}
			if again {
				if _, err := m.ReplyWith(context.Background(), g.conv.ID, in); err != nil {
					t.Fatal(err)
				}
				want = append(want, "TWO", "THREE")
			}
			g.end(tr, "I sent the report.")
			g.round(m)
			g.said(want...)
			if got := g.lines(tr); (len(got) == 0) != again {
				t.Fatalf("the thread says %q", got)
			}
		})
	}
}

// The captain's reply is still being sent when the turn ends, or none of it arrived.
func TestAnswerWaitsForTheOwnReply(t *testing.T) {
	g := newChatGroup(t)
	m := g.server()
	ctx := context.Background()
	for _, arrived := range []bool{true, false} {
		tr := g.turn()
		reply, err := g.store.BeginChatReply(ctx, db.ChatAnswer{TurnID: tr.ID, ConversationID: g.conv.ID, ContentKey: "k"}, replyClaim)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := g.store.BeginChatReply(ctx, db.ChatAnswer{TurnID: tr.ID, ConversationID: g.conv.ID, ContentKey: "k"}, replyClaim); !errors.Is(err, db.ErrChatReplyRunning) {
			t.Fatalf("the same reply at the same time: %v", err)
		}
		g.end(tr, "I sent the report.")
		g.round(m)
		g.said()
		if arrived {
			err = g.store.SettleChatAnswer(ctx, reply.ID, "")
		} else {
			err = g.store.ReleaseChatAnswer(ctx, reply.ID, reply.Tries, 0, "refused")
		}
		if err != nil {
			t.Fatal(err)
		}
		g.round(m)
		if arrived {
			g.said()
		}
	}
	g.said("I sent the report.") // of the reply that did not arrive
}

// Of a reply with a picture and a file only the picture arrived: again, only the file goes out.
func TestOwnReplyWithFilesGoesOnWithTheRest(t *testing.T) {
	g := newChatGroup(t)
	m := g.server()
	broken := true
	g.lark.onReply = func(content, _ string) error {
		if broken && strings.Contains(content, "file_key") {
			return errors.New("lark is busy")
		}
		return nil
	}
	png := append([]byte("\x89PNG\r\n\x1a\n"), make([]byte, 32)...)
	in := ReplyInput{Text: "The report", TurnID: g.turn().ID, Files: []ReplyFile{{Name: "a.png", Data: png}, {Name: "a.csv", Data: []byte("1")}}}
	if _, err := m.ReplyWith(context.Background(), g.conv.ID, in); err == nil {
		t.Fatal("want an error")
	}
	broken = false
	if _, err := m.ReplyWith(context.Background(), g.conv.ID, in); err != nil {
		t.Fatal(err)
	}
	g.said("img_key", "file_key")
	if _, err := m.ReplyWith(context.Background(), g.conv.ID, in); err != nil { // it was complete: this is a new one
		t.Fatal(err)
	}
	g.said("img_key", "file_key", "img_key", "file_key")
}

type brokenGH struct {
	*fakeGH
	failAt string
}

func (g *brokenGH) Run(ctx context.Context, args []string, stdin []byte) (string, error) {
	if g.failAt != "" && strings.Contains(string(stdin), g.failAt) {
		return "", errors.New("HTTP 502")
	}
	return g.fakeGH.Run(ctx, args, stdin)
}

// A GitHub reply of three comments uses the same path. GitHub has no key against doubles, so a comment is
// not sent again by itself, only when the captain repeats the reply.
func TestGitHubReplyGoesOnAfterTheFailedComment(t *testing.T) {
	g := newChatGroup(t)
	ctx := context.Background()
	c, err := g.store.CreateConnector(ctx, protocol.Connector{WorkspaceID: db.DefaultWorkspaceID, Kind: protocol.ConnectorKindGitHub, Name: "GitHub", BotID: g.captain.ID, Enabled: true,
		GitHub: &protocol.GitHubConnectorConfig{Repos: []string{"acme/api"}}})
	if err != nil {
		t.Fatal(err)
	}
	conv, err := g.store.UpsertExternalConversation(ctx, protocol.ExternalConversation{ConnectorID: c.ID, ExternalKey: "gh:acme/api#7", ThreadID: g.captain.ID,
		Meta: protocol.ExternalConversationMeta{Repo: "acme/api", Number: 7}})
	if err != nil {
		t.Fatal(err)
	}
	gh := &brokenGH{fakeGH: &fakeGH{}, failAt: "TWO"}
	m := g.server()
	m.deps.GH = gh
	text := ""
	for _, name := range []string{"ONE", "TWO", "THREE"} {
		text += name + strings.Repeat("x", githubCommentLimit-len(name)-2) + "\n\n"
	}
	in := ReplyInput{Text: text, TurnID: g.turn().ID}
	if _, err := m.ReplyWith(ctx, conv.ID, in); err == nil || len(gh.posts()) != 1 {
		t.Fatalf("%v after %d comments", err, len(gh.posts()))
	}
	gh.failAt = ""
	if _, err := m.ReplyWith(ctx, conv.ID, in); err != nil {
		t.Fatal(err)
	}
	posts := gh.posts()
	if len(posts) != 3 || !strings.Contains(posts[1].stdin, "TWO") || !strings.Contains(posts[2].stdin, "THREE") {
		t.Fatalf("%d comments", len(posts))
	}
}
