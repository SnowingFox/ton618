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
	larkim "github.com/larksuite/oapi-sdk-go/v3/service/im/v1"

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

// silentStream is a connection on which nobody writes. Without one a manager connects to Lark.
type silentStream struct{}

func (silentStream) Start(ctx context.Context) error { <-ctx.Done(); return nil }

func (g *chatGroup) server() *Manager {
	m := NewManager(Deps{Store: g.store, Sender: newFakeSender(), Logger: log.New(io.Discard, "", 0), SendRetryDelay: time.Millisecond,
		NewLarkAPI: func(protocol.LarkConnectorConfig) LarkAPI { return g.lark },
		NewLarkStream: func(protocol.LarkConnectorConfig, func(context.Context, *larkim.P2MessageReceiveV1) error, LarkStreamHooks) LarkStream {
			return silentStream{}
		}})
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
	if err := g.store.EndTurnWithAnswers(context.Background(), tr.ID, protocol.TurnStatusCompleted, "", "", nil,
		db.ChatAnswersFor(g.captain, tr.ID, db.ChatAnswerCompleted, text, "", tr.Source)); err != nil {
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
	taken, err := g.store.TakeChatAnswers(ctx, partClaim, 100)
	if err != nil || len(taken) != 1 {
		t.Fatalf("%d taken, %v", len(taken), err)
	}
	next := g.server()
	g.round(next)
	g.said() // still claimed
	names := partNames(splitText(threeParts(), larkTextLimit))
	dead := &ReplyProgress{m: next, answer: taken[0], tries: 1}
	var used []string
	send := func(err error) func(context.Context, string) (string, error) {
		return func(_ context.Context, key string) (string, error) { used = append(used, key); return "om", err }
	}
	if _, err := dead.Send(ctx, names[:1], send(nil)); err != nil {
		t.Fatal(err)
	}
	// It had sent the second message too, but could not note it.
	if _, err := dead.Send(ctx, names[1:2], send(errors.New("it died here"))); err == nil {
		t.Fatal("want the error of the send")
	}
	var keys []string
	g.lark.onReply = func(_, key string) error { keys = append(keys, key); return nil }
	g.due()
	g.round(next)
	g.said("TWO", "THREE")
	if len(keys) != 2 || keys[0] != used[1] || keys[0] == used[0] || keys[0] == keys[1] || len(keys[0]) == 0 || len(keys[0]) > 50 {
		t.Fatalf("keys %q, the dead server used %q", keys, used)
	}
	// It was only slow: it must not send on.
	if _, err := dead.Send(ctx, names[2:], send(nil)); !errors.Is(err, errAnswerTaken) || len(used) != 2 {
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
	for name, failure := range map[string]string{"arrived": "", "refused": "refused"} {
		t.Run(name, func(t *testing.T) {
			g := newChatGroup(t)
			m := g.server()
			ctx := context.Background()
			tr := g.turn()
			ask := db.ChatAnswer{ConversationID: g.conv.ID, MessageIDs: []string{tr.Source.ExternalMessageID}}
			reply, err := g.store.BeginChatReply(ctx, ask, "same", replyClaim)
			if err != nil {
				t.Fatal(err)
			}
			if _, err := g.store.BeginChatReply(ctx, ask, "same", replyClaim); !errors.Is(err, db.ErrChatReplyRunning) {
				t.Fatalf("the same reply at the same time: %v", err)
			}
			if _, err := g.store.BeginChatReply(ctx, ask, "other", replyClaim); !errors.Is(err, db.ErrChatBusy) {
				t.Fatalf("another reply at the same time: %v", err)
			}
			g.end(tr, "I sent the report.")
			g.round(m)
			g.said()
			if failure == "" {
				err = g.store.ChatPartSent(ctx, reply.ID, reply.Entry("x"))
			}
			if err = errors.Join(err, g.store.EndChatReply(ctx, reply, failure)); err != nil {
				t.Fatal(err)
			}
			g.round(m)
			if failure == "" {
				g.said()
			} else {
				g.said("I sent the report.")
			}
		})
	}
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
	tr := g.turn()
	in := ReplyInput{Text: "The report", TurnID: tr.ID, ReplyToMessageID: tr.Source.ExternalMessageID, Files: []ReplyFile{{Name: "a.png", Data: png}, {Name: "a.csv", Data: []byte("1")}}}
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

// Lark posted the captain's reply, but its answer got lost each time. What the turn ends with goes out with
// the same key, so the group reads one message.
func TestAnswerAfterALostAcknowledgementHasTheSameKey(t *testing.T) {
	g := newChatGroup(t)
	m := g.server()
	posts := map[string]int{}
	lose := true
	g.lark.onReply = func(_, key string) error {
		posts[key]++
		if lose {
			return errors.New("timeout")
		}
		return nil
	}
	tr := g.turn()
	if _, err := m.ReplyWith(context.Background(), g.conv.ID, ReplyInput{Text: "done", TurnID: tr.ID, ReplyToMessageID: tr.Source.ExternalMessageID}); err == nil {
		t.Fatal("want an error")
	}
	lose = false
	g.end(tr, "I said that it is done.")
	g.round(m)
	if len(posts) != 1 {
		t.Fatalf("%d messages in the group, want 1", len(posts))
	}
}

// A captain may answer several times, also with the same words. After a reply that broke off, a changed one
// adds what is not there yet.
func TestSeveralOwnRepliesToOneMessage(t *testing.T) {
	g := newChatGroup(t)
	m := g.server()
	ctx := context.Background()
	tr := g.turn()
	keys := map[string]bool{}
	broken := ""
	g.lark.onReply = func(content, key string) error {
		if broken != "" && strings.Contains(content, broken) {
			return errors.New("lark is busy")
		}
		keys[key] = true
		return nil
	}
	reply := func(text string) error {
		_, err := m.ReplyWith(ctx, g.conv.ID, ReplyInput{Text: text, TurnID: tr.ID, ReplyToMessageID: tr.Source.ExternalMessageID})
		return err
	}
	if err := errors.Join(reply("on it"), reply("on it")); err != nil {
		t.Fatal(err)
	}
	broken = "TWO"
	if err := reply(threeParts()); err == nil {
		t.Fatal("want an error")
	}
	broken = ""
	if err := reply(strings.Replace(threeParts(), "TWO", "NEW", 1)); err != nil {
		t.Fatal(err)
	}
	g.end(tr, "I sent the report.")
	g.round(m)
	g.said("on it", "on it", "ONE", "NEW", "THREE")
	if len(keys) != 5 || len(g.lines(tr)) != 0 {
		t.Fatalf("%d keys for 5 messages, the thread says %q", len(keys), g.lines(tr))
	}
}

// Nothing of the captain's reply arrived: the text of the turn goes out, and the thread says so once.
func TestRefusedOwnReplyIsSaidInTheThread(t *testing.T) {
	g := newChatGroup(t)
	m := g.server()
	tr := g.turn()
	g.lark.onReply = func(string, string) error { return errors.New("refused") }
	if _, err := m.ReplyWith(context.Background(), g.conv.ID, ReplyInput{Text: "report", TurnID: tr.ID, ReplyToMessageID: tr.Source.ExternalMessageID}); err == nil {
		t.Fatal("want an error")
	}
	g.end(tr, "I sent the report.")
	g.round(m) // the first try fails too
	g.lark.onReply = nil
	g.due()
	g.round(m)
	g.said("I sent the report.")
	if got := g.lines(tr); len(got) != 1 || !strings.Contains(got[0], "own reply could not be sent: refused") {
		t.Fatalf("the thread says %q", got)
	}
}

// A server has taken what the turn ended with, and then the captain's own reply comes in: before the first
// message it goes first and alone, while messages go out it waits.
func TestOwnReplyAfterTheAnswerWasTaken(t *testing.T) {
	for name, sending := range map[string]bool{"before the first message": false, "while it is sent": true} {
		t.Run(name, func(t *testing.T) {
			g := newChatGroup(t)
			m := g.server()
			ctx := context.Background()
			tr := g.turn()
			g.end(tr, "also done")
			taken, err := g.store.TakeChatAnswers(ctx, partClaim, 100)
			if err != nil || len(taken) != 1 {
				t.Fatalf("%d taken, %v", len(taken), err)
			}
			done := make(chan error, 1)
			reply := func() {
				_, err := m.ReplyWith(ctx, g.conv.ID, ReplyInput{Text: "own words", TurnID: tr.ID, ReplyToMessageID: tr.Source.ExternalMessageID})
				done <- err
			}
			want := []string{"own words"}
			if sending {
				g.lark.onReply = func(content, _ string) error {
					if strings.Contains(content, "also done") {
						go reply()
						time.Sleep(300 * time.Millisecond)
					}
					return nil
				}
				want = []string{"also done", "own words"}
			} else {
				reply()
			}
			m.sendAnswer(taken[0])
			if err := <-done; err != nil {
				t.Fatal(err)
			}
			g.due()
			g.round(m)
			g.said(want...)
			if got := g.lines(tr); len(got) != 0 {
				t.Fatalf("the thread says %q", got)
			}
		})
	}
}
