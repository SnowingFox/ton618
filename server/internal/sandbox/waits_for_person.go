package sandbox

import (
	"context"
	"errors"
	"strings"
	"time"

	"github.com/SnowingFox/ton618/server/internal/db"
	"github.com/SnowingFox/ton618/server/internal/protocol"
)

// Some Git hosts let only the person themself push (TON-505). A save without them can't work there, so it isn't tried: it is
// no failure, nothing is tried again, and no sandbox is woken for it. The sandbox still ends like any other whose work can't
// be saved: at its date, and at least 72 hours after its person first saw what isn't pushed.

// ErrWaitsForPerson is in the error of a save that only the person can make.
var ErrWaitsForPerson = errors.New("waits for the person")

const maxReason = 200

type waitsForPerson struct{ text string }

func (e waitsForPerson) Error() string { return e.text }
func (e waitsForPerson) Unwrap() error { return ErrWaitsForPerson }

// Pushed is what a checkout knows about its work without asking the remote.
type Pushed int

const (
	PushedUnknown Pushed = iota // nobody could look
	PushedNot
	PushedAll // everything, except files that are never saved
)

// WaitsForPerson is that error. reason is the Git host's, and has to stay the same as long as nothing changes for the person:
// another text is another problem, which needs its own 72 hours. left names files that are never saved.
func WaitsForPerson(reason string, pushed Pushed, left []string) error {
	text := "ton618 can't tell whether everything in it is pushed"
	switch {
	case pushed == PushedNot:
		text = "Work in it isn't pushed"
	case pushed == PushedAll && len(left) > 0:
		text = "Everything but " + FileNames(left) + " was pushed when ton618 last looked"
	case pushed == PushedAll:
		text = "Everything was pushed when ton618 last looked"
	}
	return waitsForPerson{strings.TrimSuffix(text+". "+oneLine(reason), ".")}
}

// oneLine keeps a host's reason short enough for the line in the thread.
func oneLine(s string) string {
	s = strings.Join(strings.Fields(s), " ")
	if r := []rune(s); len(r) > maxReason {
		s = strings.TrimSpace(string(r[:maxReason])) + "…"
	}
	return s
}

// PushAsker is a WorkSaver that knows whether a save can push now.
type PushAsker interface {
	// WaitsForPerson returns nil when the work of one of the threads can be pushed now, for whom SaveBy names, and
	// ErrWaitsForPerson when that needs somebody else. Any other error: nobody can tell.
	WaitsForPerson(ctx context.Context, threadIDs []string) error
}

type saveByKey struct{}

// withSaveBy records who asks for a save. Without it ton618 saves by itself.
func withSaveBy(ctx context.Context, actor Actor) context.Context {
	return context.WithValue(ctx, saveByKey{}, actor)
}

// SaveBy is who asked for the save that runs with ctx, "" when nobody did.
func SaveBy(ctx context.Context) (userID string) {
	if a, _ := ctx.Value(saveByKey{}).(Actor); a.Kind == protocol.CloudActorUser {
		return a.ID
	}
	return ""
}

// SaveByAgent reports whether an agent asked for it: that is not the person themself.
func SaveByAgent(ctx context.Context) bool {
	a, ok := ctx.Value(saveByKey{}).(Actor)
	return ok && a.Kind != protocol.CloudActorUser
}

// waits asks whether a save of r has to wait for its person. It doesn't touch the sandbox.
func (s *Service) waits(ctx context.Context, r db.CloudSandboxRow) error {
	ask, ok := s.workSaver().(PushAsker)
	if !ok || r.ThreadID == "" || r.Kind != string(protocol.CloudSandboxKindThread) {
		return nil
	}
	unsaved, alone, err := s.unsavedMembers(ctx, r)
	if err != nil {
		return err
	}
	ids := []string{r.ThreadID}
	if !alone {
		ids = nil
		for _, m := range unsaved {
			ids = append(ids, m.ThreadID)
		}
	}
	if len(ids) == 0 {
		return nil
	}
	if !alone {
		ctx = withSharedDisk(ctx)
	}
	ctx, cancel := context.WithTimeout(ctx, 40*time.Second)
	defer cancel()
	return ask.WaitsForPerson(ctx, ids)
}

// noteWaits records that the work of r's last use waits for its person, without a look into the sandbox. What is known about
// it already stays, word for word.
func (s *Service) noteWaits(ctx context.Context, r db.CloudSandboxRow, why error) db.CloudSandboxRow {
	text := notSavedText(why)
	if r.StateReason == protocol.CloudStateWaits && r.Error != "" {
		text = r.Error
	}
	out, err := s.db.FinishCloudSave(ctx, r.ID, db.CloudSaveResult{Use: r.UseCount, Outcome: db.CloudSaveWaits, Why: text})
	if err != nil {
		s.logSandbox(r, "record that its work waits for its person: %v", err)
		return r
	}
	s.emit(out)
	return out
}

// endWaiting ends a sandbox at its date when its work waits for its person, who has known that for 72 hours. A save right
// before the end would wake it and could change nothing. When the host lets ton618 push by now, the usual last save looks.
func (s *Service) endWaiting(ctx context.Context, r db.CloudSandboxRow) {
	if !s.pastDate(r) || r.SaveOutcome != db.CloudSaveWaits || r.WarnedAt == nil || s.now().Sub(*r.WarnedAt) < db.CloudWarnTime {
		return
	}
	switch why := s.waits(ctx, r); {
	case why == nil:
		if err := s.db.SaveMayWork(ctx, r.ID); err != nil {
			s.logSandbox(r, "%v", err)
		}
	case errors.Is(why, ErrWaitsForPerson):
		if _, err := s.endAt(ctx, r.ID, r.StateVersion, db.CloudPermitDate, db.CloudDiskUse{}, Actor{Kind: protocol.CloudActorPolicy}, protocol.CloudEndRetention); err != nil && !errors.Is(err, db.ErrCloudStateConflict) {
			s.logSandbox(r, "end it at its date: %v", err)
		}
	}
}
