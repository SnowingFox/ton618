package db

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/jackc/pgx/v5"
)

// The free monthly allowance for Official models (TON-490), counted per person over all their workspaces, and the cap for
// the whole service. A month is a calendar month in UTC and is named by its first day.

// ModelFreeState is what a month has given to one person and to everybody, used and held.
type ModelFreeState struct {
	PersonTaken  int64
	ServiceTaken int64
	// The part of it that calls hold which run now: it may come back.
	PersonRunning, ServiceRunning int64

	OpenCalls   int64 // calls of the person that run now
	MinuteCalls int64 // calls of the person begun in this minute
}

// ModelFreeHold is the free part of a call that runs.
type ModelFreeHold struct {
	ID, UserID, Person string
	Month              time.Time
	Micros             int64
	Credits            int64 // what the workspace's credits hold for the same call
	ExpiresAt          time.Time
}

// samePersonSQL: rows of the user, or of another account of the same person ($2 user, $3 person).
const samePersonSQL = `(user_id = $2 OR ($3 <> '' AND person = $3))`

func (b *BillingTx) lockModelFreeMonth(ctx context.Context, month time.Time) (micros int64, err error) {
	if _, err = b.tx.Exec(ctx, `INSERT INTO model_free_months (month) VALUES ($1::date) ON CONFLICT DO NOTHING`, month); err == nil {
		err = b.tx.QueryRow(ctx, `SELECT micros FROM model_free_months WHERE month = $1::date FOR UPDATE`, month).Scan(&micros)
	}
	if err != nil {
		return 0, fmt.Errorf("free models: %w", err)
	}
	return micros, nil
}

// LockModelFree reads the state of month and keeps every other change of it waiting until this transaction ends. The
// workspace account's lock always comes first, so two calls can't block each other.
func (b *BillingTx) LockModelFree(ctx context.Context, userID, person string, month, now time.Time) (ModelFreeState, error) {
	var s ModelFreeState
	used, err := b.lockModelFreeMonth(ctx, month)
	if err != nil {
		return s, err
	}
	var personUsed, personHeld, held int64
	if err := b.tx.QueryRow(ctx, `
		SELECT COALESCE(SUM(micros), 0)::bigint, COALESCE(SUM(minute_calls) FILTER (WHERE minute = $4), 0)::bigint
		FROM model_free_use WHERE month = $1::date AND `+samePersonSQL,
		month, userID, person, now.UTC().Truncate(time.Minute)).Scan(&personUsed, &s.MinuteCalls); err != nil {
		return s, fmt.Errorf("free models of a person: %w", err)
	}
	if err := b.tx.QueryRow(ctx, `
		SELECT COALESCE(SUM(CASE WHEN expires_at > $4 THEN micros ELSE micros + credits END), 0)::bigint,
			COALESCE(SUM(micros) FILTER (WHERE expires_at > $4 AND `+samePersonSQL+`), 0)::bigint,
			COALESCE(SUM(micros) FILTER (WHERE expires_at > $4), 0)::bigint,
			COALESCE(SUM(micros) FILTER (WHERE expires_at > $4 AND `+samePersonSQL+`), 0)::bigint
		FROM model_free_holds WHERE month = $1::date
	`, month, userID, person, now.UTC()).Scan(&held, &personHeld, &s.ServiceRunning, &s.PersonRunning); err != nil {
		return s, fmt.Errorf("free models on hold: %w", err)
	}
	// Over all months: a call that began before midnight still runs.
	if err := b.tx.QueryRow(ctx, `SELECT COUNT(*) FROM model_free_holds WHERE micros > 0 AND expires_at > $1 AND `+samePersonSQL,
		now.UTC(), userID, person).Scan(&s.OpenCalls); err != nil {
		return s, fmt.Errorf("free calls that run: %w", err)
	}
	s.PersonTaken, s.ServiceTaken = personUsed+personHeld, used+held
	return s, nil
}

// InsertModelFreeHold begins a call. With nothing of the allowance to hold it doesn't count as a free call, but it may still
// get what other calls give back until it ends. The caller holds the month's lock.
func (b *BillingTx) InsertModelFreeHold(ctx context.Context, h ModelFreeHold, now time.Time) error {
	if _, err := b.tx.Exec(ctx, `
		INSERT INTO model_free_holds (id, user_id, person, month, micros, credits, expires_at, created_at)
		VALUES ($1, $2, $3, $4::date, $5, $6, $7, $8)
	`, h.ID, h.UserID, h.Person, h.Month, h.Micros, h.Credits, h.ExpiresAt.UTC(), now.UTC()); err != nil {
		return fmt.Errorf("hold free models: %w", err)
	}
	if _, err := b.tx.Exec(ctx, `
		INSERT INTO model_free_use (user_id, month, person, minute, minute_calls) VALUES ($1, $2::date, $3, $4, $5)
		ON CONFLICT (user_id, month) DO UPDATE SET person = EXCLUDED.person, minute = EXCLUDED.minute,
			minute_calls = CASE WHEN model_free_use.minute = EXCLUDED.minute THEN model_free_use.minute_calls ELSE 0 END + EXCLUDED.minute_calls
	`, h.UserID, h.Month, h.Person, now.UTC().Truncate(time.Minute), min(1, h.Micros)); err != nil {
		return fmt.Errorf("count a free call: %w", err)
	}
	return nil
}

// GetModelFreeHold reads the free part of call id.
func (b *BillingTx) GetModelFreeHold(ctx context.Context, id string) (h ModelFreeHold, ok bool, err error) {
	err = b.tx.QueryRow(ctx, `SELECT id, user_id, person, month, micros, expires_at FROM model_free_holds WHERE id = $1`, id).
		Scan(&h.ID, &h.UserID, &h.Person, &h.Month, &h.Micros, &h.ExpiresAt)
	if errors.Is(err, pgx.ErrNoRows) {
		return ModelFreeHold{}, false, nil
	}
	if err != nil {
		return ModelFreeHold{}, false, fmt.Errorf("get free hold: %w", err)
	}
	return h, true, nil
}

// UpdateModelFreeHold sets the amounts and the expiry. To raise micros, the caller holds the month's lock.
func (b *BillingTx) UpdateModelFreeHold(ctx context.Context, id string, micros, credits int64, expires time.Time) error {
	if _, err := b.tx.Exec(ctx, `UPDATE model_free_holds SET micros = $2, credits = $3, expires_at = $4 WHERE id = $1`, id, micros, credits, expires.UTC()); err != nil {
		return fmt.Errorf("update free hold: %w", err)
	}
	return nil
}

// CloseModelFreeHold ends a call: personMicros of the person's allowance are used, and serviceMicros is what the service
// paid. Zero gives everything back. A hold that is gone already books nothing.
func (b *BillingTx) CloseModelFreeHold(ctx context.Context, h ModelFreeHold, personMicros, serviceMicros int64) error {
	if _, err := b.lockModelFreeMonth(ctx, h.Month); err != nil {
		return err
	}
	tag, err := b.tx.Exec(ctx, `DELETE FROM model_free_holds WHERE id = $1`, h.ID)
	if err != nil {
		return fmt.Errorf("close free hold: %w", err)
	}
	if tag.RowsAffected() == 0 || (personMicros <= 0 && serviceMicros <= 0) {
		return nil
	}
	if _, err := b.tx.Exec(ctx, `
		INSERT INTO model_free_use (user_id, month, person, micros) VALUES ($1, $2::date, $3, $4)
		ON CONFLICT (user_id, month) DO UPDATE SET micros = model_free_use.micros + EXCLUDED.micros
	`, h.UserID, h.Month, h.Person, max(0, personMicros)); err != nil {
		return fmt.Errorf("book free models: %w", err)
	}
	if _, err := b.tx.Exec(ctx, `UPDATE model_free_months SET micros = micros + $2 WHERE month = $1::date`, h.Month, max(0, serviceMicros)); err != nil {
		return fmt.Errorf("book free models of the service: %w", err)
	}
	return nil
}

// WriteOffModelFree ends a call whose cost nobody knows: the person's allowance comes back, and the service counts micros.
func (b *BillingTx) WriteOffModelFree(ctx context.Context, h ModelFreeHold, micros int64) error {
	if _, err := b.lockModelFreeMonth(ctx, h.Month); err != nil {
		return err
	}
	if _, err := b.tx.Exec(ctx, `DELETE FROM model_free_holds WHERE id = $1`, h.ID); err != nil {
		return fmt.Errorf("write off a free hold: %w", err)
	}
	if _, err := b.tx.Exec(ctx, `UPDATE model_free_months SET micros = micros + $2 WHERE month = $1::date`, h.Month, max(0, micros)); err != nil {
		return fmt.Errorf("write off a call: %w", err)
	}
	return nil
}

// ModelFreeUsed is what a person and the whole service have used in month. Calls that run are in held; those that nobody
// ended count as used by the service.
func (d *DB) ModelFreeUsed(ctx context.Context, userID, person string, month, now time.Time) (personUsed, serviceUsed, serviceHeld int64, err error) {
	err = d.pool.QueryRow(ctx, `
		SELECT
			(SELECT COALESCE(SUM(micros), 0) FROM model_free_use WHERE month = $1::date AND `+samePersonSQL+`)::bigint,
			(SELECT COALESCE(SUM(micros), 0) FROM model_free_months WHERE month = $1::date)::bigint
				+ (SELECT COALESCE(SUM(micros + credits), 0) FROM model_free_holds WHERE month = $1::date AND expires_at <= $4)::bigint,
			(SELECT COALESCE(SUM(micros), 0) FROM model_free_holds WHERE month = $1::date AND expires_at > $4)::bigint
	`, month, userID, person, now.UTC()).Scan(&personUsed, &serviceUsed, &serviceHeld)
	if err != nil {
		err = fmt.Errorf("free models used: %w", err)
	}
	return personUsed, serviceUsed, serviceHeld, err
}
