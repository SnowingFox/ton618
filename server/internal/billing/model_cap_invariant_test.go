package billing_test

import (
	"context"
	"fmt"
	"math/rand/v2"
	"sync"
	"testing"
	"time"

	"github.com/SnowingFox/ton618/server/internal/billing"
)

// The cap in one sentence (TON-490): from the moment a call may run until it is settled, the cap counts its whole hold,
// whoever pays, also when it grows, on every server and after a crash; then the final cost takes its place, or nothing, or
// the whole hold. So the recorded sum never passes the cap.

const capTest = 1_000_000

type capRig struct {
	*freeRig
	servers [2]*billing.Ledger
	month   time.Time
	users   []string
	spaces  []string // without credits, with few, with many
}

func newCapRig(t *testing.T) *capRig {
	m := billing.ModelFreeLimits{PersonMicros: 200_000, ServiceMicros: capTest}
	r := &capRig{freeRig: newFreeRig(t, m)}
	other := newLedger(openTestDB(t), billing.Options{Now: r.clk.Now}) // its own pool
	other.SetModelFree(m)
	r.servers = [2]*billing.Ledger{r.l, other}
	now := r.clk.Now()
	r.month = time.Date(now.Year(), now.Month(), 1, 0, 0, 0, 0, time.UTC)
	for i := range 4 {
		r.users = append(r.users, r.user(fmt.Sprintf("cap%d@example.com", i)))
	}
	for _, credits := range []int64{0, 150_000, 5_000_000} {
		ws := newWorkspace(t, r.store)
		if credits > 0 {
			if _, err := r.l.TopUp(t.Context(), ws, credits, "", billing.Actor{}, ""); err != nil {
				t.Fatal(err)
			}
		}
		r.spaces = append(r.spaces, ws)
	}
	return r
}

// recorded is what the month says in one look: settled calls and whole holds. The person with the most must fit as well.
func (r *capRig) recorded() (sum, person int64, err error) {
	err = r.store.Pool().QueryRow(context.Background(), `SELECT
		(SELECT COALESCE(SUM(micros), 0) FROM model_free_months WHERE month = $1::date)::bigint
			+ (SELECT COALESCE(SUM(micros + credits), 0) FROM model_free_holds WHERE month = $1::date)::bigint,
		(SELECT COALESCE(MAX(micros), 0) FROM (SELECT SUM(micros) AS micros FROM (
			SELECT user_id, micros FROM model_free_use WHERE month = $1::date
			UNION ALL SELECT user_id, micros FROM model_free_holds WHERE month = $1::date AND expires_at > $2) parts GROUP BY user_id) people)::bigint
	`, r.month, r.clk.Now()).Scan(&sum, &person)
	return sum, person, err
}

type capCall struct {
	id, ws, user string
	held         int64
	expires      time.Time
}

// end ends c in one of the ways there are, and returns what the cap has to count for it from now on.
func (r *capRig) end(l *billing.Ledger, c capCall, rnd *rand.Rand) (int64, error) {
	u := billing.ModelUsage{WorkspaceID: c.ws, UserID: c.user, ModelKey: "official/zai/glm-5.4", InputTokens: 1}
	switch rnd.IntN(4) {
	case 0:
		return 0, l.ReleaseModel(context.Background(), c.ws, c.id)
	case 1:
		return c.held, l.WriteOffModel(context.Background(), c.id, u)
	}
	u.CostMicros = rnd.Int64N(c.held + 1)
	_, err := l.SettleModel(context.Background(), c.id, u)
	return u.CostMicros, err
}

// One step after the other on two servers, and after each step the exact sum.
func TestTheCapCountsEveryHoldWhole(t *testing.T) {
	var refused, grown, crashed, deleted, late, full int
	for seed := range uint64(6) {
		t.Run(fmt.Sprintf("seed_%d", seed), func(t *testing.T) {
			r := newCapRig(t)
			rnd := rand.New(rand.NewPCG(seed, 490))
			var open []capCall
			var settled, abandoned int64
			for step := range 120 {
				l := r.servers[rnd.IntN(2)]
				what := ""
				pick := -1
				if len(open) > 0 {
					pick = rnd.IntN(len(open))
				}
				switch n := rnd.IntN(100); {
				case n < 45 || pick < 0:
					c := capCall{id: fmt.Sprintf("cap-%s-%d", r.ws, step), ws: r.spaces[rnd.IntN(len(r.spaces))], user: r.users[rnd.IntN(len(r.users))]}
					want := 1 + rnd.Int64N(150_000)
					h, a := l.ReserveModel(t.Context(), c.ws, c.user, "", c.id, want, 1+rnd.Int64N(want))
					what = fmt.Sprintf("reserve %d: held %d %s", want, h.Micros, a.Code)
					if !a.Allowed {
						refused++
						break
					}
					c.held, c.expires = h.Micros, r.clk.Now().Add(billing.HoldTTL)
					open = append(open, c)
				case n < 65:
					c := &open[pick]
					total := c.held + rnd.Int64N(200_000)
					got, err := l.ExtendModelReservation(t.Context(), c.ws, c.id, total)
					what = fmt.Sprintf("extend %d to %d: %d %v", c.held, total, got, err)
					if !r.clk.Now().Before(c.expires) {
						if err == nil {
							t.Fatal("an expired hold grew")
						}
						break
					}
					if err != nil || got < c.held || got > total {
						t.Fatal(what)
					}
					if got > c.held {
						grown++
					}
					c.held, c.expires = got, r.clk.Now().Add(billing.HoldTTL)
				case n < 83:
					c := open[pick]
					if !r.clk.Now().Before(c.expires) {
						late++
					}
					cost, err := r.end(l, c, rnd)
					what = fmt.Sprintf("end a hold of %d with %d: %v", c.held, cost, err)
					if err != nil {
						t.Fatal(what)
					}
					settled += cost
					if again, err := r.end(r.servers[rnd.IntN(2)], c, rnd); err != nil {
						t.Fatalf("ending it twice (%d): %v", again, err)
					}
					open = append(open[:pick], open[pick+1:]...)
				case n < 87: // nobody ever ends it
					abandoned += open[pick].held
					crashed++
					what = "crash"
					open = append(open[:pick], open[pick+1:]...)
				case n < 89: // its workspace goes, with every call in it
					gone := rnd.IntN(len(r.spaces))
					if _, err := r.store.Pool().Exec(t.Context(), `DELETE FROM workspaces WHERE id = $1`, r.spaces[gone]); err != nil {
						t.Fatal(err)
					}
					kept := open[:0]
					for _, c := range open {
						if c.ws == r.spaces[gone] {
							abandoned += c.held
						} else {
							kept = append(kept, c)
						}
					}
					open, r.spaces[gone] = kept, newWorkspace(t, r.store)
					deleted++
					what = "delete a workspace"
				default:
					r.clk.Add(time.Duration(1+rnd.IntN(40)) * time.Minute)
					what = "time passes"
				}
				want := settled + abandoned
				for _, c := range open {
					want += c.held
				}
				sum, person, err := r.recorded()
				if err != nil {
					t.Fatal(err)
				}
				if sum != want || sum > capTest || person > 200_000 {
					t.Fatalf("step %d, %s: the month says %d, want %d, cap %d; one person %d of 200000", step, what, sum, want, capTest, person)
				}
				if sum == capTest {
					full++
				}
			}
			_, all, err := r.l.ModelFree(t.Context(), r.users[0])
			if err != nil || all.UsedMicros+all.HeldMicros > all.CapMicros {
				t.Errorf("the operator reads %+v %v", all, err)
			}
		})
	}
	t.Logf("%d refused, %d grown, %d crashed, %d workspaces deleted, %d ended late, %d steps exactly at the cap", refused, grown, crashed, deleted, late, full)
	if refused == 0 || grown == 0 || crashed == 0 || deleted == 0 || late == 0 || full == 0 {
		t.Error("the sequences don't reach every case")
	}
}

// The same at the same time from both servers, while somebody reads the sum again and again.
func TestTheCapHoldsUnderParallelCalls(t *testing.T) {
	for seed := range uint64(4) {
		t.Run(fmt.Sprintf("seed_%d", seed), func(t *testing.T) {
			r := newCapRig(t)
			stop := make(chan struct{})
			looks := 0
			var reader, callers sync.WaitGroup
			reader.Go(func() {
				for {
					select {
					case <-stop:
						return
					default:
					}
					sum, person, err := r.recorded()
					if err != nil || sum > capTest || person > 200_000 {
						t.Errorf("the month says %d of %d, one person %d of 200000, %v", sum, capTest, person, err)
						return
					}
					looks++
				}
			})
			var mu sync.Mutex
			var counted int64
			for w := range 8 {
				callers.Go(func() {
					rnd := rand.New(rand.NewPCG(seed, uint64(w)))
					for i := range 25 {
						l := r.servers[(w+i)%2]
						c := capCall{id: fmt.Sprintf("par-%s-%d-%d", r.ws, w, i), ws: r.spaces[rnd.IntN(len(r.spaces))], user: r.users[rnd.IntN(len(r.users))]}
						h, a := l.ReserveModel(t.Context(), c.ws, c.user, "", c.id, 1+rnd.Int64N(150_000), 1)
						if !a.Allowed {
							continue
						}
						c.held = h.Micros
						got, err := r.servers[rnd.IntN(2)].ExtendModelReservation(t.Context(), c.ws, c.id, c.held+rnd.Int64N(150_000))
						if err != nil || got < c.held {
							t.Errorf("extend: %d %v", got, err)
							return
						}
						c.held = got
						cost := c.held
						if rnd.IntN(10) > 0 { // else nobody ends it
							if cost, err = r.end(r.servers[rnd.IntN(2)], c, rnd); err != nil {
								t.Error(err)
								return
							}
						}
						mu.Lock()
						counted += cost
						mu.Unlock()
					}
				})
			}
			callers.Wait()
			close(stop)
			reader.Wait()
			sum, _, err := r.recorded()
			if err != nil || sum != counted {
				t.Errorf("the month says %d, want %d %v", sum, counted, err)
			}
			t.Logf("%d of %d counted, read %d times on the way", sum, capTest, looks)
		})
	}
}
