package main

import (
	"context"
	"errors"
	"fmt"
	"log"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/SnowingFox/ton618/server/internal/automations"
	"github.com/SnowingFox/ton618/server/internal/db"
)

// One server owns a database: starting a server ends the turns it takes for left over, and they
// would be the running turns of the other one (TON-374). The claim is a Postgres lock on a
// connection of its own, taken before anything is written and kept while the process serves.
//
// Everyone who serves holds it shared, so a hot reload overlaps: the successor has it before the old
// process gives it up. A cold start needs it exclusively for a moment, so it finds out about any
// other server, and turns it into a shared one without letting go.
const ownerLockID int64 = 618000374

// schedulerLockID is how servers from before this lock show themselves: they only hold the
// scheduler's.
const schedulerLockID = automations.LeaderLockID

// respawnedEnv marks a successor that a draining server starts after the first one crashed. It has
// an inherited listener, but nobody serves beside it, so it claims the database like a cold start.
const respawnedEnv = "TON618_RESPAWNED"

type ownerTiming struct {
	patience time.Duration // for a server that is shutting down
	settle   time.Duration // for a server that lost its connection and asks for the lock again
	takeover time.Duration // the same while turns are stored as running; an older server takes up to 5 s
	retry    time.Duration
}

var defaultOwnerTiming = ownerTiming{patience: 10 * time.Second, settle: time.Second, takeover: 7 * time.Second, retry: 200 * time.Millisecond}

type databaseOwner struct {
	store  *db.DB
	timing ownerTiming
	logger *log.Logger
	stop   context.CancelFunc
	done   chan struct{}
}

// claimDatabase claims the database for this process. beside: the server that started this one still
// serves (a hot reload).
func claimDatabase(ctx context.Context, store *db.DB, beside bool, timing ownerTiming, logger *log.Logger) (*databaseOwner, error) {
	o := &databaseOwner{store: store, timing: timing, logger: logger, done: make(chan struct{})}
	conn, err := o.connect(ctx)
	if err != nil {
		return nil, err
	}
	if beside {
		_, err = conn.Exec(ctx, `SELECT pg_advisory_lock_shared($1)`, ownerLockID)
	} else {
		err = o.claimAlone(ctx, conn)
	}
	if err != nil {
		_ = conn.Close(context.Background())
		return nil, err
	}
	keepCtx, stop := context.WithCancel(context.Background())
	o.stop = stop
	go o.keep(keepCtx, conn)
	return o, nil
}

// release gives the database up. The caller must not serve any more, or its successor does.
func (o *databaseOwner) release() {
	o.stop()
	<-o.done
}

func (o *databaseOwner) connect(ctx context.Context) (*pgx.Conn, error) {
	conn, err := pgx.ConnectConfig(ctx, o.store.Pool().Config().ConnConfig.Copy())
	if err != nil {
		return nil, fmt.Errorf("connect to claim the database: %w", err)
	}
	if err := db.NoticeLostHost(ctx, conn); err != nil {
		_ = conn.Close(context.Background())
		return nil, err
	}
	return conn, nil
}

func lockCall(ctx context.Context, conn *pgx.Conn, call string, id int64) (bool, error) {
	var ok bool
	if err := conn.QueryRow(ctx, `SELECT `+call+`($1)`, id).Scan(&ok); err != nil {
		return false, fmt.Errorf("%s: %w", call, err)
	}
	return ok, nil
}

// claimAlone waits until no other server uses the database and claims it, or says who does. It keeps
// the exclusive lock while it makes sure, so of two cold starts only one gets here.
func (o *databaseOwner) claimAlone(ctx context.Context, conn *pgx.Conn) error {
	started := time.Now()
	var alone bool
	var sureAt time.Time
	for {
		if !alone {
			var err error
			if alone, err = lockCall(ctx, conn, "pg_try_advisory_lock", ownerLockID); err != nil {
				return err
			}
			if alone {
				wait := o.timing.settle
				active, err := o.store.HasActiveTurns(ctx)
				if err != nil {
					return err
				}
				if active {
					wait = o.timing.takeover
					o.logger.Printf("turns are stored as running; making sure for %s that no other server runs them", wait)
				}
				sureAt = time.Now().Add(wait)
			}
		}
		other, err := o.otherServer(ctx, conn)
		if err != nil {
			return err
		}
		if alone && other == 0 && !time.Now().Before(sureAt) {
			return share(ctx, conn)
		}
		if other != 0 {
			if alone { // it serves and waits for this lock, or it is an older server
				if _, err := lockCall(ctx, conn, "pg_advisory_unlock", ownerLockID); err != nil {
					return err
				}
				alone = false
			}
			if time.Since(started) >= o.timing.patience {
				return otherServerError(other)
			}
		}
		if err := pause(ctx, o.timing.retry); err != nil {
			return err
		}
	}
}

// share turns the exclusive lock into a shared one. There is no moment without a lock.
func share(ctx context.Context, conn *pgx.Conn) error {
	if ok, err := lockCall(ctx, conn, "pg_try_advisory_lock_shared", ownerLockID); err != nil || !ok {
		return errors.Join(errors.New("could not keep the claim on the database"), err)
	}
	_, err := lockCall(ctx, conn, "pg_advisory_unlock", ownerLockID)
	return err
}

func otherServerError(session int32) error {
	return fmt.Errorf("another ton618-server is using this database (database session %d). Stop it first, reload it instead (`make reload`), or give this one its own DATABASE_URL", session)
}

// otherServer returns a database session of another server, 0 when there is none.
func (o *databaseOwner) otherServer(ctx context.Context, conn *pgx.Conn) (int32, error) {
	holding, waiting, err := o.store.LockSessions(ctx, ownerLockID)
	if err != nil {
		return 0, err
	}
	// Only a server that serves waits for the lock: it lost its connection and wants to have it back.
	for _, session := range append(holding, waiting...) {
		if session != int32(conn.PgConn().PID()) {
			return session, nil
		}
	}
	older, _, err := o.store.LockSessions(ctx, schedulerLockID)
	if err != nil || len(older) == 0 {
		return 0, err
	}
	return older[0], nil
}

// endLeftovers runs end, which ends the turns stored as running, unless an older server came up since
// the claim: that one asks nobody, so the claim does not keep it away. It can't take the scheduler
// over while end runs.
func (o *databaseOwner) endLeftovers(ctx context.Context, end func()) error {
	conn, err := o.connect(ctx)
	if err != nil {
		return err
	}
	defer func() { _ = conn.Close(context.Background()) }()
	free, err := lockCall(ctx, conn, "pg_try_advisory_lock", schedulerLockID)
	if err != nil {
		return err
	}
	if !free {
		older, _, _ := o.store.LockSessions(ctx, schedulerLockID)
		return otherServerError(append(older, 0)[0])
	}
	end()
	return nil
}

// keep holds the claim until release and takes it again when the connection is lost.
//
// A server that starts just then: while turns run it waits long enough to see this one ask again, and
// gives up. Only when this server can't reach the database for longer can another one start. Then
// both run, this one ends nothing, and it says so in the log.
func (o *databaseOwner) keep(ctx context.Context, conn *pgx.Conn) {
	defer close(o.done)
	for {
		err := untilLost(ctx, conn)
		_ = conn.Close(context.Background())
		if ctx.Err() != nil {
			return
		}
		o.logger.Printf("lost the connection that claims the database (%v); claiming it again", err)
		for conn = nil; conn == nil; {
			if conn, err = o.claimAgain(ctx); err != nil && pause(ctx, o.timing.retry) != nil {
				return
			}
		}
	}
}

func (o *databaseOwner) claimAgain(ctx context.Context) (*pgx.Conn, error) {
	conn, err := o.connect(ctx)
	if err != nil {
		return nil, err
	}
	alone, err := lockCall(ctx, conn, "pg_try_advisory_lock", ownerLockID)
	switch {
	case err != nil:
	case alone:
		err = share(ctx, conn)
	default:
		_, err = conn.Exec(ctx, `SELECT pg_advisory_lock_shared($1)`, ownerLockID)
	}
	if err != nil {
		_ = conn.Close(context.Background())
		return nil, err
	}
	if other, _ := o.otherOwner(ctx, conn); other != 0 {
		o.logger.Printf("WARNING: another ton618-server uses this database too (database session %d); outside of a reload, stop one of them", other)
	} else {
		o.logger.Printf("claimed the database again")
	}
	return conn, nil
}

func (o *databaseOwner) otherOwner(ctx context.Context, conn *pgx.Conn) (int32, error) {
	holding, _, err := o.store.LockSessions(ctx, ownerLockID)
	for _, session := range holding {
		if session != int32(conn.PgConn().PID()) {
			return session, err
		}
	}
	return 0, err
}

// untilLost returns when the connection is lost: at once when it is closed, and otherwise when it
// stops answering.
func untilLost(ctx context.Context, conn *pgx.Conn) error {
	for ctx.Err() == nil {
		quiet, cancel := context.WithTimeout(ctx, 15*time.Second)
		_, err := conn.WaitForNotification(quiet)
		timedOut := quiet.Err() != nil
		cancel()
		if err != nil && !timedOut {
			return err
		}
		answer, cancel := context.WithTimeout(ctx, 30*time.Second)
		err = conn.Ping(answer)
		cancel()
		if err != nil {
			return err
		}
	}
	return ctx.Err()
}

func pause(ctx context.Context, d time.Duration) error {
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-time.After(d):
		return nil
	}
}
