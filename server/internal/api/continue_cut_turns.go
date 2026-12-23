package api

import (
	"context"
	"errors"
	"log"
	"time"

	"github.com/SnowingFox/ton618/server/internal/db"
	"github.com/SnowingFox/ton618/server/internal/errkind"
	"github.com/SnowingFox/ton618/server/internal/protocol"
	"github.com/SnowingFox/ton618/server/internal/turn"
)

// continueMessage is what the agent of a cut turn is told. Its first line marks it for the app and for other
// agents, like the other wake headers.
const continueMessage = `[server restart]
The ton618 server was restarted while you were working, so your last turn was cut off. Go on with it.

- First check what is already done. A command may have been cut in the middle: look at its state before you run it again.
- Something you started may still run, for example a dev server or a test database: look before you start it again.
- Don't repeat anything that changes something outside (a deploy, a merge, a push, a message, a migration) without looking whether it already happened.
- What you wrote or were asked in the last moments may be missing here. If you were waiting for an answer, ask again.
- If everything was already finished, say so in one line and stop.`

// Threads go on a few at a time, so a restart does not start every agent at once.
const (
	continuesAtOnce = 2
	continueGap     = 5 * time.Second
)

var errDeviceAway = errors.New("the device is not connected")

// ContinueCutTurns lets threads go on whose turn a planned stop of a server cut (TON-374), until ctx ends. With
// on false (the operator's choice) they wait for a person, for good.
func (s *Server) ContinueCutTurns(ctx context.Context, on bool) {
	for {
		if s.automations != nil && s.automations.IsLeader() {
			if err := s.continueCutTurns(ctx, on); err != nil && ctx.Err() == nil {
				log.Printf("restart: cut threads: %s", errkind.Of(err))
			}
		}
		select {
		case <-ctx.Done():
			return
		case <-time.After(continueGap):
		}
	}
}

func (s *Server) continueCutTurns(ctx context.Context, on bool) error {
	if !on {
		return s.db.DontContinueAny(ctx)
	}
	waiting, err := s.db.TurnsToContinue(ctx)
	if err != nil {
		return err
	}
	started := 0
	for _, cut := range waiting {
		if started == continuesAtOnce || ctx.Err() != nil {
			return nil
		}
		switch err := s.goOn(ctx, cut); {
		case err == nil:
			started++
			log.Printf("restart: thread %s goes on by itself", cut.ThreadID)
		case errors.Is(err, errDeviceAway), errors.Is(err, db.ErrTurnsHeld), errors.Is(err, turn.ErrTurnAlreadyActive), ctx.Err() != nil:
			// later
		default:
			log.Printf("restart: thread %s waits for a person: %s", cut.ThreadID, errkind.Of(err))
			if err := s.db.DontContinue(ctx, cut.ThreadID); err != nil {
				return err
			}
		}
	}
	return nil
}

// goOn starts the next turn of a cut thread in the same session, as the person the cut turn acted as. Whether
// it still may is decided in the transaction that starts it (db.takeContinue).
func (s *Server) goOn(ctx context.Context, cut db.TurnToContinue) error {
	th, err := s.db.GetThread(ctx, cut.ThreadID)
	if err != nil {
		return err
	}
	tr, err := s.db.GetTurn(ctx, cut.TurnID)
	if err != nil {
		return err
	}
	tgt, err := s.db.GetTarget(ctx, cut.TargetID)
	if err != nil {
		return err
	}
	if _, online := s.nodeHub.GetNode(tgt.NodeID); !online {
		return errDeviceAway
	}
	if err := s.checkWakeupSender(ctx, db.WakeupRow{ThreadWakeup: protocol.ThreadWakeup{CreatedByUserID: cut.UserID}}, th); err != nil {
		return err
	}
	if reason, err := s.outcomeThreadGate(ctx, th); err != nil {
		return err
	} else if reason != "" {
		return errors.New(reason)
	}
	if th.IsCaptain && !s.coordinator.CanAutoWakeCaptain(ctx, th.ID) {
		return errors.New("the captain is not woken automatically now")
	}
	source := &protocol.MessageSource{Kind: protocol.MessageSourceRestart}
	if from := tr.Source; from != nil && from.ConversationID != "" { // the answer still belongs to that chat message
		source.Via, source.Author, source.Title = from.Via, from.Author, from.Title
		source.ConversationID, source.ExternalMessageID, source.MergedMessageIDs = from.ConversationID, from.ExternalMessageID, from.MergedMessageIDs
	}
	if _, err := s.coordinator.StartTurn(ctx, th.ID, turn.StartTurnInput{Message: continueMessage, UserID: cut.UserID, AutoWake: true, Source: source}); err != nil {
		return err
	}
	if th.IsCaptain {
		s.coordinator.CountAutoWake(th.ID)
	}
	return nil
}
