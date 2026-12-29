package billing_test

import (
	"context"
	"fmt"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/SnowingFox/ton618/server/internal/billing"
	"github.com/SnowingFox/ton618/server/internal/db"
)

// Free Official models (TON-490). Each test has a month of its own: the cap is one row for the whole database.

var freeMonth atomic.Int64

type freeRig struct {
	*testing.T
	store *db.DB
	l     *billing.Ledger
	clk   *clock
	ws    string
}

func newFreeRig(t *testing.T, m billing.ModelFreeLimits) *freeRig {
	store := openTestDB(t)
	clk := newClock(time.Date(2040, time.Month(1+3*freeMonth.Add(1)), 10, 12, 0, 0, 0, time.UTC))
	l := newLedger(store, billing.Options{Now: clk.Now})
	l.SetModelFree(m)
	r := &freeRig{T: t, store: store, l: l, clk: clk, ws: newWorkspace(t, store)}
	clean := func() {
		for _, table := range []string{"model_free_use", "model_free_holds", "model_free_months"} {
			_, _ = store.Pool().Exec(context.Background(), `DELETE FROM `+table+` WHERE month >= '2040-01-01'`)
		}
	}
	clean()
	t.Cleanup(clean)
	return r
}

// user makes an account; an address with "!" at the end is not verified.
func (r *freeRig) user(email string) string {
	r.Helper()
	id := "usr-" + uuid.NewString()[:8]
	verified := !strings.HasSuffix(email, "!")
	if _, err := r.store.Pool().Exec(context.Background(), `INSERT INTO users (id, workspace_id, email, name, email_verified_at)
		VALUES ($1, $2, $3, $1, CASE WHEN $4 THEN NOW() END)`, id, r.ws, strings.TrimSuffix(email, "!"), verified); err != nil {
		r.Fatal(err)
	}
	return id
}

func (r *freeRig) reserve(ws, user, req string, want, need int64) (billing.ModelHold, string) {
	r.Helper()
	h, adm := r.l.ReserveModel(context.Background(), ws, user, "", req, want, need)
	if adm.Allowed != (adm.Code == "") {
		r.Fatalf("%s: %+v", req, adm)
	}
	return h, adm.Code
}

func (r *freeRig) settle(ws, user, req string, cost int64) int64 {
	r.Helper()
	charged, err := r.l.SettleModel(context.Background(), req, billing.ModelUsage{WorkspaceID: ws, UserID: user, ModelKey: "official/zai/glm-5.4", InputTokens: 1, CostMicros: cost})
	if err != nil {
		r.Fatal(err)
	}
	return charged
}

func (r *freeRig) left(user string) (mine, usedByAll int64) {
	r.Helper()
	m, all, err := r.l.ModelFree(context.Background(), user)
	if err != nil || m == nil {
		r.Fatalf("%+v %v", m, err)
	}
	return m.Left, all.UsedMicros
}

func (r *freeRig) want(what string, got, want any) {
	r.Helper()
	if got != want {
		r.Errorf("%s: %v, want %v", what, got, want)
	}
}

func TestFreeModelsPayBeforeCredits(t *testing.T) {
	r := newFreeRig(t, billing.ModelFreeLimits{PersonMicros: 100_000, ServiceMicros: 1_000_000, MaxOutputTokens: 500})
	u := r.user("lee@example.com")
	h, code := r.reserve(r.ws, u, "a", 60_000, 1)
	r.want("refused", code, "")
	r.want("free part", h.FreeMicros, int64(60_000))
	r.want("bound of the answer", h.MaxOutputTokens, int64(500))
	if again, _ := r.reserve(r.ws, u, "a", 60_000, 1); again.Micros != h.Micros || again.MaxOutputTokens != 500 {
		r.Errorf("the same request again: %+v", again)
	}
	r.want("charged", r.settle(r.ws, u, "a", 40_000), int64(0))
	r.want("charged twice", r.settle(r.ws, u, "a", 40_000), int64(0))
	mine, all := r.left(u)
	r.want("left", mine, int64(60_000))
	r.want("given away", all, int64(40_000))
	if _, code := r.reserve(r.ws, u, "a", 1, 1); code != billing.CodeUnavailable {
		r.Errorf("a settled request ran again: %q", code)
	}

	// Another workspace of the same person has the same allowance; credits pay only what is over it.
	paid := newWorkspace(t, r.store)
	if _, err := r.l.TopUp(context.Background(), paid, 1_000_000, "", billing.Actor{}, ""); err != nil {
		r.Fatal(err)
	}
	h, _ = r.reserve(paid, u, "b", 100_000, 1)
	r.want("free part beside credits", h.FreeMicros, int64(60_000))
	r.want("bound beside credits", h.MaxOutputTokens, int64(0))
	r.want("charged over the allowance", r.settle(paid, u, "b", 90_000), int64(30_000))
	r.want("balance", account(t, r.l, paid).BalanceMicros, int64(970_000))
	if got := balanceFromLedger(ledger(t, r.l, paid)); got != 970_000 {
		r.Errorf("the ledger says %d", got)
	}
	mine, all = r.left(u)
	r.want("left", mine, int64(0))
	r.want("the cost of all calls, whoever paid", all, int64(130_000))
	_, code = r.reserve(r.ws, u, "c", 10, 1)
	r.want("nothing left", code, billing.CodeOutOfCredits)
	if h, code := r.reserve(paid, u, "d", 10, 1); code != "" || h.FreeMicros != 0 {
		r.Errorf("credits go on: %+v %q", h, code)
	}
	if h, _ := r.reserve(r.ws, r.user("noa@example.com"), "e", 10, 1); h.FreeMicros != 10 {
		r.Errorf("somebody else: %+v", h)
	}
}

func TestFreeModelsAreHeldOnceUnderParallelCalls(t *testing.T) {
	r := newFreeRig(t, billing.ModelFreeLimits{PersonMicros: 100_000, ServiceMicros: 250_000})
	other := newLedger(r.store, billing.Options{Now: r.clk.Now}) // a second server on the same database
	other.SetModelFree(billing.ModelFreeLimits{PersonMicros: 100_000, ServiceMicros: 250_000})
	var wg sync.WaitGroup
	var held [4]atomic.Int64
	for p := range held {
		u, spaces := r.user(fmt.Sprintf("p%d@example.com", p)), []string{newWorkspace(t, r.store), newWorkspace(t, r.store)}
		for i := range 12 {
			wg.Add(1)
			go func() {
				defer wg.Done()
				l, ws, req := []*billing.Ledger{r.l, other}[i%2], spaces[i/2%2], fmt.Sprintf("%d-%d", p, i)
				h, adm := l.ReserveModel(context.Background(), ws, u, "", req, 30_000, 1)
				if !adm.Allowed {
					return
				}
				held[p].Add(h.FreeMicros)
				if got, err := l.ExtendModelReservation(context.Background(), ws, req, 45_000); err == nil {
					held[p].Add(got - h.Micros)
				}
			}()
		}
	}
	wg.Wait()
	var all int64
	for p := range held {
		if n := held[p].Load(); n > 100_000 {
			r.Errorf("person %d holds %d", p, n)
		}
		all += held[p].Load()
	}
	r.want("held by everybody", all, int64(250_000))
	_, code := r.reserve(r.ws, r.user("late@example.com"), "late", 10, 1)
	r.want("the rest is held", code, billing.CodeRateLimited)
}

func TestFreeModelsCapOfTheService(t *testing.T) {
	r := newFreeRig(t, billing.ModelFreeLimits{PersonMicros: 100_000, ServiceMicros: 150_000})
	a, b := r.user("a@example.com"), r.user("b@example.com")
	r.reserve(r.ws, a, "a", 100_000, 1)
	r.settle(r.ws, a, "a", 100_000)
	h, _ := r.reserve(r.ws, b, "b", 100_000, 1)
	r.want("what the cap leaves", h.Micros, int64(50_000))
	// The provider took more than was held. That is no reason to hide it: the real cost is booked, also over the cap.
	r.want("charged", r.settle(r.ws, b, "b", 80_000), int64(0))
	mine, all := r.left(b)
	r.want("left of theirs", mine, int64(20_000))
	r.want("the cost of all calls", all, int64(180_000))
	_, adm := r.l.ReserveModel(context.Background(), r.ws, b, "", "c", 10, 1)
	if adm.Code != billing.CodeFreeModelsUsedUp || adm.Message != "Free models are used up for this month" {
		r.Errorf("at the cap: %+v", adm)
	}
	if _, s, _ := r.l.ModelFree(context.Background(), b); !s.UsedUp() {
		r.Errorf("%+v", s)
	}
	// Credits don't help: the cap is about what the calls cost us, and nobody can be sure that a call's cost arrives.
	paid := newWorkspace(t, r.store)
	if _, err := r.l.TopUp(context.Background(), paid, 1_000_000, "", billing.Actor{}, ""); err != nil {
		r.Fatal(err)
	}
	for _, user := range []string{b, ""} {
		_, code := r.reserve(paid, user, "with-credits-"+user, 10, 1)
		r.want("credits at the cap", code, billing.CodeFreeModelsUsedUp)
	}
	r.clk.Add(31 * 24 * time.Hour)
	if h, code := r.reserve(r.ws, b, "d", 100_000, 1); code != "" || h.FreeMicros != 100_000 {
		r.Errorf("a new month: %+v %q", h, code)
	}
}

func TestFreeModelsComeBackOnce(t *testing.T) {
	r := newFreeRig(t, billing.ModelFreeLimits{PersonMicros: 100_000, ServiceMicros: 1_000_000})
	u := r.user("lee@example.com")
	r.reserve(r.ws, u, "failed", 100_000, 1)
	_, code := r.reserve(r.ws, u, "second", 10_000, 1)
	r.want("while the first holds it all", code, billing.CodeRateLimited)
	for range 2 {
		if err := r.l.ReleaseModel(context.Background(), r.ws, "failed"); err != nil {
			r.Fatal(err)
		}
	}
	mine, all := r.left(u)
	r.want("after a release", mine, int64(100_000))
	r.want("given away", all, int64(0))

	// A call that nobody ends (a crash): the service counts it, also when its workspace is deleted, and the person gets theirs back.
	gone := newWorkspace(t, r.store)
	r.reserve(gone, u, "lost", 30_000, 1)
	if _, err := r.store.Pool().Exec(context.Background(), `DELETE FROM workspaces WHERE id = $1`, gone); err != nil {
		r.Fatal(err)
	}
	r.clk.Add(billing.HoldTTL + time.Second)
	mine, all = r.left(u)
	r.want("after a crash", mine, int64(100_000))
	r.want("given away", all, int64(30_000))

	// A call over the end of a month belongs to the month it began in.
	month := r.clk.Now()
	end := time.Date(month.Year(), month.Month()+1, 1, 0, 0, 0, 0, time.UTC)
	r.clk.Add(end.Sub(month) - time.Minute)
	r.reserve(r.ws, u, "midnight", 100_000, 1)
	r.clk.Add(2 * time.Minute)
	if got, err := r.l.ExtendModelReservation(context.Background(), r.ws, "midnight", 120_000); err != nil || got != 100_000 {
		r.Errorf("it grew out of the new month: %d %v", got, err)
	}
	r.settle(r.ws, u, "midnight", 70_000)
	mine, _ = r.left(u)
	r.want("the new month", mine, int64(100_000))
}

// The price of a call arrives after its hold has expired. The person may have used their part since, so it isn't there twice.
func TestALatePriceTakesNoAllowanceTwice(t *testing.T) {
	r := newFreeRig(t, billing.ModelFreeLimits{PersonMicros: 100_000, ServiceMicros: 1_000_000})
	u := r.user("lee@example.com")
	r.reserve(r.ws, u, "late", 60_000, 1)
	r.clk.Add(billing.HoldTTL + time.Second)
	r.reserve(r.ws, u, "since", 70_000, 1)
	r.settle(r.ws, u, "since", 70_000)
	r.want("charged", r.settle(r.ws, u, "late", 50_000), int64(0))
	now := r.clk.Now()
	used, all, _, err := r.store.ModelFreeUsed(context.Background(), u, "", time.Date(now.Year(), now.Month(), 1, 0, 0, 0, 0, time.UTC), now)
	if err != nil || used != 100_000 || all != 120_000 {
		r.Errorf("the person used %d, want 100000; all calls cost %d, want 120000; %v", used, all, err)
	}
}

func TestFreeModelsAgainstAbuse(t *testing.T) {
	r := newFreeRig(t, billing.ModelFreeLimits{PersonMicros: 100_000, ServiceMicros: 1_000_000, Calls: 2, CallsPerMinute: 3})
	first, same := r.user("Lee.Park+one@gmail.com"), r.user("leepark@googlemail.com")
	unproved := r.user("lee.park+two@gmail.com!")
	r.reserve(r.ws, first, "1", 10_000, 1)
	r.reserve(r.ws, same, "2", 10_000, 1)
	_, code := r.reserve(r.ws, same, "3", 10_000, 1)
	r.want("a third call at once", code, billing.CodeRateLimited)
	r.settle(r.ws, first, "1", 10_000)
	r.settle(r.ws, same, "2", 10_000)
	mine, _ := r.left(first)
	r.want("two accounts of one mailbox", mine, int64(80_000))
	mine, _ = r.left(unproved)
	r.want("an address that nobody has proved", mine, int64(100_000))
	r.reserve(r.ws, first, "4", 10_000, 1)
	r.settle(r.ws, first, "4", 0)
	_, code = r.reserve(r.ws, first, "5", 10_000, 1)
	r.want("a fourth call in a minute", code, billing.CodeRateLimited)
	r.clk.Add(time.Minute)
	_, code = r.reserve(r.ws, first, "5", 10_000, 1)
	r.want("a minute later", code, "")
	var stored string
	if err := r.store.Pool().QueryRow(context.Background(), `SELECT person FROM model_free_use WHERE user_id = $1`, first).Scan(&stored); err != nil || stored == "" || strings.Contains(stored, "lee") {
		r.Errorf("what is stored about the person: %q %v", stored, err)
	}
}

func TestFreeModelsSayWhenACallDoesNotFit(t *testing.T) {
	r := newFreeRig(t, billing.ModelFreeLimits{PersonMicros: 100_000, ServiceMicros: 1_000_000})
	u := r.user("lee@example.com")
	_, adm := r.l.ReserveModel(context.Background(), r.ws, u, "", "big", 400_000, 200_000)
	r.want("an expensive call", adm.Code, billing.CodeFreeModelsTooLittle)
	// A few credits don't open the door to a call that is far bigger than what there is.
	few := newWorkspace(t, r.store)
	if _, err := r.l.TopUp(context.Background(), few, 50, "", billing.Actor{}, ""); err != nil {
		r.Fatal(err)
	}
	_, code := r.reserve(few, u, "big-with-credits", 400_000, 200_000)
	r.want("an expensive call with few credits", code, billing.CodeFreeModelsTooLittle)
	if h, code := r.reserve(r.ws, u, "cheap", 5_000, 2_000); code != "" || h.FreeMicros != 5_000 {
		r.Errorf("a cheap one: %+v %q", h, code)
	}
	r.settle(r.ws, u, "cheap", 95_000) // more than was held: the allowance still pays
	mine, _ := r.left(u)
	r.want("left", mine, int64(5_000))
	_, code = r.reserve(r.ws, u, "again", 400_000, 200_000)
	r.want("with next to nothing left", code, billing.CodeOutOfCredits)
}

func TestFreeModelsOff(t *testing.T) {
	for name, m := range map[string]billing.ModelFreeLimits{"person": {ServiceMicros: 100_000}, "service": {PersonMicros: 1}} {
		r := newFreeRig(t, m)
		u := r.user(name + "@example.com")
		_, adm := r.l.ReserveModel(context.Background(), r.ws, u, "", "off-"+name, 10, 1)
		if adm.Code != billing.CodeOutOfCredits || adm.Message != "Out of credits" {
			r.Errorf("%s: %+v", name, adm)
		}
		if mine, all, err := r.l.ModelFree(context.Background(), u); mine != nil || (all != nil) != (m.ServiceMicros > 0) || err != nil {
			r.Errorf("%s: %+v %+v %v", name, mine, all, err)
		}
		// The cap holds also where nothing is free.
		if _, err := r.l.TopUp(context.Background(), r.ws, 1_000_000, "", billing.Actor{}, ""); err != nil {
			r.Fatal(err)
		}
		want := int64(300_000)
		if m.ServiceMicros > 0 {
			want = m.ServiceMicros
		}
		if h, code := r.reserve(r.ws, u, "paid-"+name, 300_000, 1); code != "" || h.Micros != want || h.FreeMicros != 0 {
			r.Errorf("%s: paid with credits: %+v %q", name, h, code)
		}
	}
	r := newFreeRig(t, billing.ModelFreeLimits{PersonMicros: 100, ServiceMicros: 100})
	if _, code := r.reserve(r.ws, "", "nobody", 10, 1); code != billing.CodeOutOfCredits {
		r.Errorf("free for nobody: %q", code)
	}
}

// Nobody knows what the call cost: the person pays nothing, whoever would have paid, and the service counts the whole hold.
func TestAnUnknownCostIsTheServices(t *testing.T) {
	r := newFreeRig(t, billing.ModelFreeLimits{PersonMicros: 100_000, ServiceMicros: 1_000_000})
	u, ctx := r.user("lee@example.com"), context.Background()
	if _, err := r.l.TopUp(ctx, r.ws, 500_000, "", billing.Actor{}, ""); err != nil {
		r.Fatal(err)
	}
	h, _ := r.reserve(r.ws, u, "broken", 300_000, 1)
	r.want("free part", h.FreeMicros, int64(100_000))
	for range 2 {
		if err := r.l.WriteOffModel(ctx, "broken", billing.ModelUsage{WorkspaceID: r.ws, UserID: u, ModelKey: "official/zai/glm-5.4"}); err != nil {
			r.Fatal(err)
		}
	}
	r.want("charged afterwards", r.settle(r.ws, u, "broken", 50_000), int64(0))
	mine, all := r.left(u)
	r.want("left of theirs", mine, int64(100_000))
	r.want("balance", account(t, r.l, r.ws).BalanceMicros, int64(500_000))
	r.want("counted by the service", all, int64(300_000))

	// The same after a crash, with the part that credits would have paid.
	r.reserve(r.ws, u, "crash", 300_000, 1)
	r.clk.Add(billing.HoldTTL + time.Second)
	mine, all = r.left(u)
	r.want("left after a crash", mine, int64(100_000))
	r.want("counted after a crash", all, int64(600_000))
	if h, code := r.reserve(r.ws, u, "next", 500_000, 1); code != "" || h.FreeMicros != 100_000 {
		r.Errorf("credits after a crash: %+v %q", h, code)
	}
}
