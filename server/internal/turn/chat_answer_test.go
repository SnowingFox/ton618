package turn_test

import (
	"context"
	"errors"
	"io"
	"log"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/google/uuid"
	larkim "github.com/larksuite/oapi-sdk-go/v3/service/im/v1"

	"github.com/SnowingFox/ton618/server/internal/connectors"
	"github.com/SnowingFox/ton618/server/internal/db"
	"github.com/SnowingFox/ton618/server/internal/harness"
	"github.com/SnowingFox/ton618/server/internal/protocol"
	"github.com/SnowingFox/ton618/server/internal/testdb"
	"github.com/SnowingFox/ton618/server/internal/turn"
)

// silentStream is a connection on which nobody writes. Without one a manager connects to Lark.
type silentStream struct{}

func (silentStream) Start(ctx context.Context) error { <-ctx.Done(); return nil }

type groupChat struct {
	connectors.NopLarkAPI
	mu   sync.Mutex
	said []string
}

func (g *groupChat) BotInfo(context.Context) (connectors.LarkBot, error) {
	return connectors.LarkBot{OpenID: "ou_bot"}, nil
}

func (g *groupChat) Reply(_ context.Context, messageID, _, content string, _ bool, _ string) (string, error) {
	g.mu.Lock()
	defer g.mu.Unlock()
	g.said = append(g.said, messageID+" "+content)
	return "om_" + uuid.NewString(), nil
}

func (g *groupChat) got() []string {
	g.mu.Lock()
	defer g.mu.Unlock()
	return slices.Clone(g.said)
}

// TON-395: a Lark group asks, the server is reloaded while the turn runs, and the turn ends in the old
// process. The group gets the answer once.
func TestChatGetsTheAnswerOfATurnThatOutlivesItsServer(t *testing.T) {
	ends := map[string]struct {
		run  func(ctx context.Context) (*harness.TurnOutcome, error)
		stop bool // the old process is told to stop while the turn runs
		want string
	}{
		"completed": {run: func(context.Context) (*harness.TurnOutcome, error) {
			return &harness.TurnOutcome{FinalText: "All green."}, nil
		}, want: "All green."},
		"completed with a note": {run: func(context.Context) (*harness.TurnOutcome, error) {
			return &harness.TurnOutcome{FinalText: "All green.\n\n[no-reply]"}, nil
		}, want: "All green."},
		"failed": {run: func(context.Context) (*harness.TurnOutcome, error) {
			return &harness.TurnOutcome{ErrorMessage: "no route"}, nil
		}, want: "Sorry"},
		"completed as the server stops": {run: func(ctx context.Context) (*harness.TurnOutcome, error) {
			<-ctx.Done()
			return &harness.TurnOutcome{FinalText: "Just done."}, nil
		}, stop: true, want: "Just done."},
	}
	for name, tc := range ends {
		t.Run(name, func(t *testing.T) {
			ctx := context.Background()
			store, err := db.Open(ctx, testdb.DSN(t))
			if err != nil {
				t.Fatal(err)
			}
			t.Cleanup(store.Close)
			if err := errors.Join(store.Migrate(ctx), store.SeedLocalDefaults(ctx)); err != nil {
				t.Fatal(err)
			}
			captain, err := store.CreateThread(ctx, protocol.Thread{WorkspaceID: db.DefaultWorkspaceID, TargetID: db.DefaultLocalTargetID, Title: "Payments", Cwd: t.TempDir(),
				BotHome: t.TempDir(), Harness: protocol.HarnessCodex, IsCaptain: true, CreatedByUserID: db.DefaultUserID})
			if err != nil {
				t.Fatal(err)
			}
			t.Cleanup(func() { _ = store.DeleteThread(ctx, captain.ID) })
			conn, err := store.CreateConnector(ctx, protocol.Connector{WorkspaceID: db.DefaultWorkspaceID, Kind: protocol.ConnectorKindLark, Name: "Lark", BotID: captain.ID, Enabled: true,
				Lark: &protocol.LarkConnectorConfig{AppID: "cli_" + uuid.NewString()[:8], AppSecret: "s", BoundGroupID: "oc_group"}})
			if err != nil {
				t.Fatal(err)
			}
			conv, err := store.UpsertExternalConversation(ctx, protocol.ExternalConversation{ConnectorID: conn.ID, ExternalKey: "lark:oc_group", ThreadID: captain.ID,
				Meta: protocol.ExternalConversationMeta{ChatID: "oc_group", ChatType: "group"}})
			if err != nil {
				t.Fatal(err)
			}
			group := &groupChat{}
			started, finish := make(chan struct{}), make(chan struct{})
			reg := harness.NewRegistry(nil)
			reg.Register(&fakeRunner{id: protocol.HarnessCodex, run: func(ctx context.Context, _ harness.TurnRequest, _ harness.Callbacks) (*harness.TurnOutcome, error) {
				close(started)
				if !tc.stop {
					<-finish
				}
				return tc.run(ctx)
			}})
			coord := turn.NewCoordinator(store, stubNodeResolver{rt: &stubNodeRuntime{tgt: &stubTarget{}}}, reg, nil, nil)
			server := func() *connectors.Manager {
				m := connectors.NewManager(connectors.Deps{Store: store, Sender: coord, Logger: log.New(io.Discard, "", 0),
					NewLarkAPI: func(protocol.LarkConnectorConfig) connectors.LarkAPI { return group },
					NewLarkStream: func(protocol.LarkConnectorConfig, func(context.Context, *larkim.P2MessageReceiveV1) error, connectors.LarkStreamHooks) connectors.LarkStream {
						return silentStream{}
					}})
				t.Cleanup(func() { m.Close(context.Background()) })
				return m
			}
			old := server()
			wireAnswers(coord, old)
			if _, err := coord.StartTurn(ctx, captain.ID, turn.StartTurnInput{Message: "status?", Source: &protocol.MessageSource{Kind: protocol.MessageSourceConnector,
				Via: "lark", ConversationID: conv.ID, ExternalMessageID: "om_asked"}}); err != nil {
				t.Fatal(err)
			}
			<-started
			old.Close(ctx)
			server().Start(ctx)
			if tc.stop {
				coord.Shutdown(ctx)
			}
			close(finish)
			if err := coord.WaitAllIdle(ctx); err != nil {
				t.Fatal(err)
			}
			for end := time.Now().Add(6 * time.Second); len(group.got()) == 0 && time.Now().Before(end); time.Sleep(10 * time.Millisecond) {
			}
			time.Sleep(300 * time.Millisecond)
			if got := group.got(); len(got) != 1 || !strings.HasPrefix(got[0], "om_asked ") || !strings.Contains(got[0], tc.want) || strings.Contains(got[0], "no-reply") {
				t.Fatalf("the group got %q, want %q once", got, tc.want)
			}
		})
	}
}

func wireAnswers(coord *turn.Coordinator, m *connectors.Manager) {
	coord.SetOnChatAnswers(m.SendAnswers)
}
