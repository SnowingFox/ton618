package billing

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/SnowingFox/ton618/server/internal/db"
)

// Free Official models (TON-490): every person has an allowance a month, over all their workspaces, that pays before credits
// do. The service gives away at most ServiceMicros a month, counted on what the calls cost us. Both are held before a call
// runs, like credits, and a hold that is never settled stays counted: the call may have cost us that much.

// ModelFreeLimits is what the server gives away. PersonMicros or ServiceMicros of 0 switches it off.
type ModelFreeLimits struct {
	PersonMicros  int64 // per person and calendar month (UTC)
	ServiceMicros int64 // for everybody together, per calendar month (UTC)
	// Against abuse, for calls that no credits stand behind (0 = no limit):
	Calls           int64 // at once
	CallsPerMinute  int64
	MaxOutputTokens int64 // of one call
}

// freeDregs: with less than a cent left, a call that doesn't fit reads "used up", not "pick a cheaper model".
const freeDregs = MicrosPerUSD / 100

// SetModelFree sets what the server gives away.
func (l *Ledger) SetModelFree(m ModelFreeLimits) { l.freeModels.Store(&m) }

func (l *Ledger) modelFreeLimits(userID string) (ModelFreeLimits, bool) {
	m := l.freeModels.Load()
	if m == nil || !l.enforce || m.PersonMicros <= 0 || m.ServiceMicros <= 0 || strings.TrimSpace(userID) == "" {
		return ModelFreeLimits{}, false
	}
	return *m, true
}

// person is the same for accounts whose verified addresses are one mailbox, and "" when nothing is known.
func (l *Ledger) person(ctx context.Context, userID string) (string, error) {
	u, err := l.store.GetUser(ctx, userID)
	if errors.Is(err, db.ErrNotFound) {
		return "", nil
	}
	if err != nil || u.EmailVerifiedAt == "" {
		return "", err
	}
	return mailbox(u.Email), nil
}

// mailbox is a hash of the mailbox an address belongs to: name+tag@ is name@, and Gmail ignores dots.
func mailbox(email string) string {
	name, domain, ok := strings.Cut(strings.ToLower(strings.TrimSpace(email)), "@")
	name, _, _ = strings.Cut(name, "+")
	if domain == "googlemail.com" {
		domain = "gmail.com"
	}
	if domain == "gmail.com" {
		name = strings.ReplaceAll(name, ".", "")
	}
	if !ok || name == "" || domain == "" {
		return ""
	}
	sum := sha256.Sum256([]byte(name + "@" + domain))
	return hex.EncodeToString(sum[:16])
}

// funds is what a call asks for and what the workspace could pay of it.
type funds struct {
	want, need int64
	credits    int64 // beyond what other calls hold
	all        int64 // if those calls cost nothing
}

// holdFree holds up to p.want of the allowance for call h. Allowance and credits together have to cover at least p.need.
// refused says why it may not run at all.
func holdFree(ctx context.Context, tx *db.BillingTx, m ModelFreeLimits, h db.ModelFreeHold, p funds, now time.Time) (got int64, refused string, err error) {
	st, err := tx.LockModelFree(ctx, h.UserID, h.Person, h.Month, now)
	if err != nil {
		return 0, "", err
	}
	need := p.need
	h.Micros = max(0, min(p.want, m.PersonMicros-st.PersonTaken, m.ServiceMicros-st.ServiceTaken))
	have := h.Micros + p.credits
	// What there would be if the calls that run now cost nothing.
	person := m.PersonMicros - st.PersonTaken + st.PersonRunning + p.all
	service := m.ServiceMicros - st.ServiceTaken + st.ServiceRunning + p.all
	switch {
	case p.credits >= p.want:
		// They can pay for it themselves, so nothing slows them down.
	case have < need && person < min(need, freeDregs):
		return 0, CodeOutOfCredits, nil
	case have < need && service < min(need, freeDregs):
		return 0, CodeFreeModelsUsedUp, nil
	case have < need && min(person, service) < need:
		return 0, CodeFreeModelsTooLittle, nil
	case have < need: // calls that run hold the rest, and may give some of it back
		return 0, CodeRateLimited, nil
	case h.Micros == 0: // credits pay for all of it
	case m.Calls > 0 && st.OpenCalls >= m.Calls, m.CallsPerMinute > 0 && st.MinuteCalls >= m.CallsPerMinute:
		return 0, CodeRateLimited, nil
	}
	return h.Micros, "", tx.InsertModelFreeHold(ctx, h, now)
}

// moreFree is what call f could still get of the allowance beyond its hold.
func (l *Ledger) moreFree(ctx context.Context, tx *db.BillingTx, f db.ModelFreeHold, now time.Time) (int64, error) {
	m, on := l.modelFreeLimits(f.UserID)
	if !on {
		return 0, nil
	}
	st, err := tx.LockModelFree(ctx, f.UserID, f.Person, f.Month, now)
	return max(0, min(m.PersonMicros-st.PersonTaken, m.ServiceMicros-st.ServiceTaken)), err
}

// freeRefusal is what a person reads when a call may not run.
func freeRefusal(code string, freeOn bool, now time.Time) string {
	switch code {
	case CodeFreeModelsUsedUp:
		return "Free models are used up for this month"
	case CodeFreeModelsTooLittle:
		return "This call costs more than what is left of your free models"
	case CodeRateLimited:
		if !freeOn {
			return "Calls that run now hold the rest of your credits. Try again in a moment"
		}
		return "Too many calls at once on the free models. Try again in a moment"
	}
	if freeOn {
		return fmt.Sprintf("Your free Official models are used up until %s", cloudFreeMonth(now).AddDate(0, 1, 0).Format("Jan 2"))
	}
	return "Out of credits"
}

// ModelFree is a person's free Official models this month, in micro-USD.
type ModelFree struct {
	Micros   int64     `json:"micros"`
	Left     int64     `json:"left"`
	ResetsAt time.Time `json:"resetsAt"`
	// ServiceUsedUp: the service gives nothing more this month, whatever is left of theirs.
	ServiceUsedUp bool `json:"serviceUsedUp,omitempty"`
}

// ModelFreeService is the same for everybody together, for the operator.
type ModelFreeService struct {
	CapMicros  int64     `json:"capMicros"`
	UsedMicros int64     `json:"usedMicros"`
	HeldMicros int64     `json:"heldMicros"` // by calls that run now
	ResetsAt   time.Time `json:"resetsAt"`
}

// ModelFree returns both, or nil when this server gives nothing or nobody is known.
func (l *Ledger) ModelFree(ctx context.Context, userID string) (*ModelFree, *ModelFreeService, error) {
	m, on := l.modelFreeLimits(userID)
	if !on {
		return nil, nil, nil
	}
	person, err := l.person(ctx, userID)
	if err != nil {
		return nil, nil, err
	}
	month := cloudFreeMonth(l.now())
	used, serviceUsed, held, err := l.store.ModelFreeUsed(ctx, userID, person, month, l.now())
	if err != nil {
		return nil, nil, err
	}
	again := month.AddDate(0, 1, 0)
	return &ModelFree{Micros: m.PersonMicros, Left: max(0, m.PersonMicros-used), ResetsAt: again, ServiceUsedUp: m.ServiceMicros-serviceUsed < freeDregs},
		&ModelFreeService{CapMicros: m.ServiceMicros, UsedMicros: serviceUsed, HeldMicros: held, ResetsAt: again}, nil
}
