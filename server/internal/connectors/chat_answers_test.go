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

// A server that dies between the claim and the end of the send: the next one goes on with the message that is
// not noted as sent, with the same key, so Lark drops it if it did arrive.
func TestAnswerAfterACrash(t *testing.T) {
	g := newChatGroup(t)
	ctx := context.Background()
	g.end(g.turn(), threeParts())
	taken, err := g.store.TakeChatAnswers(ctx, answerClaim, 100)
	if err != nil || len(taken) != 1 {
		t.Fatalf("%d taken, %v", len(taken), err)
	}
	dead, next := g.server(), g.server()
	g.round(next)
	g.said() // still claimed
	var keys []string
	g.lark.onReply = func(content, key string) error {
		keys = append(keys, key)
		if strings.Contains(content, "TWO") && len(keys) == 2 {
			return errors.New("it died here, and Lark has the message")
		}
		return nil
	}
	if err := dead.answerChat(ctx, &taken[0]); err == nil {
		t.Fatal("want the error of the send")
	}
	g.due()
	g.round(next)
	g.said("ONE", "TWO", "THREE")
	if len(keys) != 4 || keys[1] != keys[2] || keys[0] == keys[1] || keys[2] == keys[3] || len(keys[0]) == 0 || len(keys[0]) > 50 {
		t.Fatalf("keys %q", keys)
	}
	// It was only slow: it must not send on.
	if err := dead.answerChat(ctx, &taken[0]); !errors.Is(err, errAnswerTaken) || len(keys) != 4 {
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
	want := []string{"answer_not_delivered: This answer is not confirmed (0 of 1 messages are): the bot is not in the group"}
	if got := g.lines(tr); tries != len(answerWaits)+1 || !slices.Equal(got, want) {
		t.Fatalf("%d tries, the thread says %q, want %q", tries, got, want)
	}
}

func (g *chatGroup) reply(m *Manager, tr protocol.TurnRecord, text string, files ...ReplyFile) (string, error) {
	res, err := m.ReplyWith(context.Background(), g.conv.ID, ReplyInput{Text: text, Files: files, TurnID: tr.ID, ReplyToMessageID: tr.Source.ExternalMessageID})
	var cut *ReplyIncomplete
	if errors.As(err, &cut) {
		return cut.ReplyID, err
	}
	return res.ReplyID, err
}

// keepsFirst makes the group like Lark: it posts once per key, and what it posted first stays. fails says
// which request gets no answer; the message is there all the same.
func (g *chatGroup) keepsFirst(fails func(content string) bool) (posted func() []string) {
	byKey := map[string]bool{}
	var out []string
	g.lark.onReply = func(content, key string) error {
		if !byKey[key] {
			byKey[key] = true
			out = append(out, content)
		}
		if fails(content) {
			return errors.New("no answer from lark")
		}
		return nil
	}
	return func() []string { return out }
}

// The captain's own reply of three messages breaks at the second. The final text is not added. A retry sends
// the rest; without one the thread says that a part is missing.
func TestOwnReplyThatBrokeOff(t *testing.T) {
	for name, retry := range map[string]bool{"retried": true, "left as it is": false} {
		t.Run(name, func(t *testing.T) {
			g := newChatGroup(t)
			m := g.server()
			tr := g.turn()
			broken := true
			posted := g.keepsFirst(func(content string) bool { return broken && strings.Contains(content, "TWO") })
			id, err := g.reply(m, tr, threeParts())
			if err == nil || id == "" || !strings.Contains(err.Error(), "1 of 3 messages") || !strings.Contains(err.Error(), "--retry "+id) {
				t.Fatalf("reply %q: %v", id, err)
			}
			broken = false
			want := []string{"ONE", "TWO"}
			if retry {
				for range 2 { // the second time it is complete already
					if res, err := m.RetryReply(context.Background(), g.conv.ID, id); err != nil || !res.OK || res.ReplyID != id {
						t.Fatalf("%+v, %v", res, err)
					}
				}
				want = append(want, "THREE")
			}
			g.end(tr, "I sent the report.")
			g.round(m)
			if got := posted(); !slices.EqualFunc(got, want, strings.Contains) {
				t.Fatalf("the group has %.200q, want %q", got, want)
			}
			if got := g.lines(tr); (len(got) == 0) != retry {
				t.Fatalf("the thread says %q", got)
			}
		})
	}
}

// A retry never builds the reply again: the picture was refused at first and goes out as the file it became.
func TestRetrySendsWhatWasStored(t *testing.T) {
	g := newChatGroup(t)
	m := g.server()
	tr := g.turn()
	g.lark.imageErr = errors.New("images are away")
	lost := true
	posted := g.keepsFirst(func(string) bool { return lost })
	png := append([]byte("\x89PNG\r\n\x1a\n"), make([]byte, 32)...)
	id, err := g.reply(m, tr, "The report", ReplyFile{Name: "a.png", Data: png})
	if err == nil {
		t.Fatal("want an error")
	}
	g.lark.imageErr, lost = nil, false
	if _, err := m.RetryReply(context.Background(), g.conv.ID, id); err != nil {
		t.Fatal(err)
	}
	if got := posted(); !slices.EqualFunc(got, []string{"The report", "file_key"}, strings.Contains) {
		t.Fatalf("the group has %q", got)
	}
}

// Each reply is its own delivery: the same words twice are two messages, also after one that got no answer.
func TestSeveralOwnReplies(t *testing.T) {
	g := newChatGroup(t)
	m := g.server()
	tr := g.turn()
	lost := false
	posted := g.keepsFirst(func(string) bool { return lost })
	for _, text := range []string{"on it", "on it"} {
		if _, err := g.reply(m, tr, text); err != nil {
			t.Fatal(err)
		}
	}
	lost = true
	if _, err := g.reply(m, tr, "Original"); err == nil {
		t.Fatal("want an error")
	}
	lost = false
	if _, err := g.reply(m, tr, threeParts()); err != nil {
		t.Fatal(err)
	}
	g.end(tr, "I sent the report.")
	g.round(m)
	if got := posted(); !slices.EqualFunc(got, []string{"on it", "on it", "Original", "ONE", "TWO", "THREE"}, strings.Contains) {
		t.Fatalf("the group has %.300q", got)
	}
	if got := g.lines(tr); len(got) != 1 || !strings.Contains(got[0], "own reply is not confirmed (0 of 1") {
		t.Fatalf("the thread says %q", got)
	}
}

// A reply that begins while nothing of the turn's text is out goes alone. Once messages of that text are
// stored, both go out, and neither mixes with the other. A reply after the end fails: the thread says so.
func TestOwnReplyAndTheTextOfTheTurn(t *testing.T) {
	for name, tc := range map[string]struct {
		begun, refused bool
		want           []string
	}{
		"before its first message": {want: []string{"own words"}},
		"after it":                 {begun: true, want: []string{"also done", "own words"}},
		"after it, and refused":    {begun: true, refused: true, want: []string{"also done"}},
	} {
		t.Run(name, func(t *testing.T) {
			g := newChatGroup(t)
			m := g.server()
			tr := g.turn()
			g.end(tr, "also done")
			taken, err := g.store.TakeChatAnswers(context.Background(), answerClaim, 100)
			if err != nil || len(taken) != 1 {
				t.Fatalf("%d taken, %v", len(taken), err)
			}
			if tc.begun {
				m.sendAnswer(taken[0])
			}
			g.lark.onReply = func(string, string) error {
				if tc.refused {
					return errors.New("refused")
				}
				return nil
			}
			if _, err := g.reply(m, tr, "own words"); (err != nil) != tc.refused {
				t.Fatal(err)
			}
			if !tc.begun {
				m.sendAnswer(taken[0]) // it was taken before the reply began
			}
			for range 2 {
				g.due()
				g.round(m)
			}
			g.said(tc.want...)
			if got := g.lines(tr); (len(got) == 1) != tc.refused {
				t.Fatalf("the thread says %q", got)
			}
		})
	}
}

// awayStore is a database in which some notes of sent messages fail: before they are written, or after.
type awayStore struct {
	Store
	fails, answersLost int
}

func (s *awayStore) ChatMessagesSent(ctx context.Context, id string, n int) error {
	if s.fails > 0 {
		s.fails--
		return errors.New("the database is away")
	}
	err := s.Store.ChatMessagesSent(ctx, id, n)
	if s.answersLost > 0 {
		s.answersLost--
		return errors.New("the database answers no more")
	}
	return err
}

// The progress can't be saved: nothing more goes out, and the next try repeats the message with its key.
func TestProgressThatCannotBeSaved(t *testing.T) {
	for name, store := range map[string]*awayStore{"away for good": {fails: 3}, "one answer lost": {answersLost: 1}} {
		t.Run(name, func(t *testing.T) {
			g := newChatGroup(t)
			m := g.server()
			store.Store = g.store
			m.deps.Store = store
			posted := g.keepsFirst(func(string) bool { return false })
			tr := g.turn()
			id, err := g.reply(m, tr, threeParts())
			if (err != nil) != (name == "away for good") || len(posted()) != map[bool]int{true: 1, false: 3}[err != nil] {
				t.Fatalf("%d messages, %v", len(posted()), err)
			}
			if _, err := g.reply(m, tr, "Second update"); err != nil {
				t.Fatal(err)
			}
			if _, err := m.RetryReply(context.Background(), g.conv.ID, id); err != nil {
				t.Fatal(err)
			}
			got := posted()
			slices.Sort(got)
			if len(got) != 4 || !strings.Contains(strings.Join(got, " "), "Second update") {
				t.Fatalf("the group has %d messages %.300q", len(got), got)
			}
		})
	}
}

// The turn ends while the captain's reply is still being sent. Clean-up leaves what is open, however old.
func TestOpenAnswersStay(t *testing.T) {
	g := newChatGroup(t)
	m := g.server()
	ctx := context.Background()
	tr := g.turn()
	reply, err := g.store.BeginChatReply(ctx, db.ChatAnswer{TurnID: tr.ID, ConversationID: g.conv.ID, Text: "x"}, answerClaim)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := g.store.SaveChatMessages(ctx, reply, []string{"x"}); err != nil {
		t.Fatal(err)
	}
	if _, err := m.RetryReply(ctx, g.conv.ID, reply.ID); !errors.Is(err, db.ErrChatReplyRunning) {
		t.Fatalf("retry of a running reply: %v", err)
	}
	if _, err := m.RetryReply(ctx, g.conv.ID, "nope"); !errors.Is(err, db.ErrNotFound) {
		t.Fatalf("retry of nothing: %v", err)
	}
	g.end(tr, "I sent it.")
	g.round(m)
	g.said() // the reply counts, whatever becomes of it
	if got := g.lines(tr); len(got) != 0 {
		t.Fatalf("the thread says %q while the reply is being sent", got)
	}
	if _, err := g.store.Pool().Exec(ctx, `UPDATE chat_answers SET created_at = created_at - INTERVAL '8 days'`); err != nil {
		t.Fatal(err)
	}
	if err := g.store.PruneChatAnswers(ctx, answersKept); err != nil {
		t.Fatal(err)
	}
	g.due() // its server is gone
	g.round(m)
	if got := g.lines(tr); len(got) != 1 || !strings.Contains(got[0], "the server stopped while it was being sent") {
		t.Fatalf("the thread says %q", got)
	}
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
// only posted again by a retry.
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
	_, err = m.ReplyWith(ctx, conv.ID, in)
	var cut *ReplyIncomplete
	if !errors.As(err, &cut) || cut.Sent != 1 || len(gh.posts()) != 1 {
		t.Fatalf("%v after %d comments", err, len(gh.posts()))
	}
	gh.failAt = ""
	if _, err := m.RetryReply(ctx, conv.ID, cut.ReplyID); err != nil {
		t.Fatal(err)
	}
	posts := gh.posts()
	if len(posts) != 3 || !strings.Contains(posts[1].stdin, "TWO") || !strings.Contains(posts[2].stdin, "THREE") {
		t.Fatalf("%d comments", len(posts))
	}
}
