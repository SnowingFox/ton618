package turn

import (
	"context"
	"errors"
	"testing"

	"github.com/SnowingFox/ton618/server/internal/db"
	"github.com/SnowingFox/ton618/server/internal/protocol"
)

type threadMap map[string]protocol.Thread

func (m threadMap) GetThread(_ context.Context, id string) (protocol.Thread, error) {
	if th, ok := m[id]; ok {
		return th, nil
	}
	if id == "unreadable" {
		return protocol.Thread{}, errors.New("database is down")
	}
	return protocol.Thread{}, db.ErrNotFound
}

func TestGitPerson(t *testing.T) {
	threads := threadMap{
		"captain":    {ID: "captain", WorkspaceID: "w", IsCaptain: true, CreatedByUserID: "ada"},
		"stream":     {ID: "stream", WorkspaceID: "w", IsCaptain: true, CaptainKind: protocol.CaptainKindWorkstream, CreatedByUserID: "ada"},
		"foreign":    {ID: "foreign", WorkspaceID: "other", IsCaptain: true, CreatedByUserID: "mallory"},
		"plain":      {ID: "plain", WorkspaceID: "w", CreatedByUserID: "ada"},
		"crew-bob":   {ID: "crew-bob", WorkspaceID: "w", CaptainID: "stream", CreatedByUserID: "bob"},
		"crew-bob-2": {ID: "crew-bob-2", WorkspaceID: "w", CaptainID: "stream", CreatedByUserID: "bob"},
		"crew-cy":    {ID: "crew-cy", WorkspaceID: "w", CaptainID: "stream", CreatedByUserID: "cy"},
	}
	report := func(ids ...string) *protocol.MessageSource {
		src := &protocol.MessageSource{Kind: protocol.MessageSourceCrewUpdate}
		for _, id := range ids {
			src.Items = append(src.Items, protocol.MessageSourceItem{ThreadID: id})
		}
		return src
	}
	started := func(captainID, by string) protocol.Thread {
		return protocol.Thread{ID: "x", WorkspaceID: "w", CaptainID: captainID, CreatedByUserID: by}
	}
	for _, c := range []struct {
		name   string
		thread protocol.Thread
		sender string
		source *protocol.MessageSource
		want   string
	}{
		{"own thread, own message", threads["plain"], "ada", nil, "ada"},
		{"another member's message in a plain thread", threads["plain"], "bob", nil, "bob"},
		{"nobody sent it", threads["plain"], "", nil, "ada"},
		{"captain, owner", threads["captain"], "ada", nil, "ada"},
		{"captain, another member writes", threads["captain"], "bob", nil, "ada"},
		{"captain, crew report", threads["captain"], "", report("crew-bob"), "ada"},
		{"crew started for another member", started("captain", "bob"), "bob", nil, "ada"},
		{"chat thread that speaks for a captain", protocol.Thread{WorkspaceID: "w", IntegrationBotID: "captain", CreatedByUserID: "ada"}, "bob", nil, "ada"},
		{"workstream, a member writes", threads["stream"], "bob", nil, "bob"},
		{"workstream, one person's crew report", threads["stream"], "", report("crew-bob", "crew-bob-2"), "bob"},
		{"workstream, two people's crew report", threads["stream"], "", report("crew-bob", "crew-cy"), "ada"},
		{"workstream, nobody's message", threads["stream"], "", nil, "ada"},
		{"workstream crew keep who started them", threads["crew-bob"], "cy", nil, "bob"},
		{"workstream crew woken by the server", threads["crew-bob"], "", nil, "bob"},
		{"parent is an ordinary thread", started("plain", "bob"), "", nil, "bob"},
		{"captain of another workspace", started("foreign", "bob"), "", nil, "bob"},
		{"side thread of an ordinary thread", protocol.Thread{WorkspaceID: "w", ParentThreadID: "plain", CreatedByUserID: "bob"}, "", nil, "bob"},
		{"side thread of a captain", protocol.Thread{WorkspaceID: "w", ParentThreadID: "captain", CreatedByUserID: "bob"}, "bob", nil, "ada"},
		{"captain was deleted", started("gone", "bob"), "bob", nil, "bob"},
		{"captain can't be read", started("unreadable", "bob"), "bob", nil, ""},
		{"automation on another person's captain", threads["captain"], "bob", &protocol.MessageSource{Kind: protocol.MessageSourceAutomation}, "bob"},
		{"message in a thread an automation started", protocol.Thread{WorkspaceID: "w", AutomationID: "au", CaptainID: "captain", CreatedByUserID: "bob"}, "cy", nil, "bob"},
	} {
		if got := GitPerson(context.Background(), threads, c.thread, c.sender, c.source); got != c.want {
			t.Errorf("%s: %q, want %q", c.name, got, c.want)
		}
	}
}
