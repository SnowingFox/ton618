package billing

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"math"
	"strings"
	"time"

	"github.com/SnowingFox/ton618/server/internal/db"
)

// Free Official models (TON-490): every person has an allowance a month, over all their workspaces, that pays before credits
// do. The cap of the service is about something else: what all Official calls of a month cost us, whoever pays. From the
// moment a call may run until it is settled, the cap counts its whole hold, also when the hold grows and after a crash. Then
// the final cost takes its place, or nothing, or, where nobody knows the cost, the whole hold. No call runs whose hold
// doesn't fit, so the sum stays under the cap, unless a provider asks for more than was held: that is booked as it is.

// ModelFreeLimits is what the server allows. Without PersonMicros nothing is free, and the cap still holds. Without
// ServiceMicros there is no cap, and nothing is free either.
type ModelFreeLimits struct {
	PersonMicros  int64 // free per person and calendar month (UTC)
	ServiceMicros int64 // the most that all calls together may cost, per calendar month (UTC)
	// Against abuse, for calls that no credits stand behind (0 = no limit):
	Calls           int64 // at once
	CallsPerMinute  int64
	MaxOutputTokens int64 // of one call
}

// freeDregs: with less than a cent left, a call that doesn't fit reads "used up", not "pick a cheaper model".
const freeDregs = MicrosPerUSD / 100

// SetModelFree sets what the server allows.
func (l *Ledger) SetModelFree(m ModelFreeLimits) { l.freeModels.Store(&m) }

// modelFreeLimits are those for a call of userID. A call of nobody has no allowance, and still counts for the cap.
func (l *Ledger) modelFreeLimits(userID string) (ModelFreeLimits, bool) {
	m := l.freeModels.Load()
	if m == nil || !l.enforce || m.ServiceMicros <= 0 {
		return ModelFreeLimits{}, false
	}
	limits := *m
	if strings.TrimSpace(userID) == "" {
		limits.PersonMicros = 0
	}
	return limits, true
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

// holdUnderCap divides call h between the allowance and credits, within what the cap leaves. Together they have to cover at
// least p.need; refused says why the call may not run. The caller stores the hold in the same transaction.
func holdUnderCap(ctx context.Context, tx *db.BillingTx, m ModelFreeLimits, h db.ModelFreeHold, p funds, now time.Time) (free, credits int64, refused string, err error) {
	st, err := tx.LockModelFree(ctx, h.UserID, h.Person, h.Month, now)
	if err != nil {
		return 0, 0, "", err
	}
	person, service := max(0, m.PersonMicros-st.PersonTaken), max(0, m.ServiceMicros-st.ServiceTaken)
	free = min(p.want, person, service)
	credits = min(p.want-free, p.credits, service-free)
	if free+credits < p.need {
		// What there would be if the calls that run now cost nothing.
		service, own := m.ServiceMicros-st.ServiceTaken+st.ServiceRunning, max(0, m.PersonMicros-st.PersonTaken+st.PersonRunning)+p.all
		switch few := min(p.need, freeDregs); {
		case service < few: // first: at the cap, credits don't help
			return 0, 0, CodeFreeModelsUsedUp, nil
		case own < few:
			return 0, 0, CodeOutOfCredits, nil
		case min(own, service) < p.need:
			return 0, 0, CodeFreeModelsTooLittle, nil
		}
		return 0, 0, CodeRateLimited, nil // calls that run hold the rest, and may give some of it back
	}
	// Who can pay for all of it with credits isn't slowed down.
	if free > 0 && p.credits < p.want && (m.Calls > 0 && st.OpenCalls >= m.Calls || m.CallsPerMinute > 0 && st.MinuteCalls >= m.CallsPerMinute) {
		return 0, 0, CodeRateLimited, nil
	}
	return free, credits, "", nil
}

// freeRoom is what is left beyond every hold for call f: of the person's allowance, and under the cap.
func (l *Ledger) freeRoom(ctx context.Context, tx *db.BillingTx, f db.ModelFreeHold, now time.Time) (person, service int64, err error) {
	m, on := l.modelFreeLimits(f.UserID)
	if !on {
		return 0, math.MaxInt64, nil
	}
	st, err := tx.LockModelFree(ctx, f.UserID, f.Person, f.Month, now)
	return max(0, m.PersonMicros-st.PersonTaken), max(0, m.ServiceMicros-st.ServiceTaken), err
}

// freeRefusal is what a person reads when a call may not run.
func freeRefusal(code string, freeOn bool, now time.Time) string {
	switch code {
	case CodeFreeModelsUsedUp:
		return "Free models are used up for this month"
	case CodeFreeModelsTooLittle:
		return "This call costs more than what is left this month"
	case CodeRateLimited:
		return "Too many calls at once. Try again in a moment"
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
}

// ModelFreeService is what all calls of the month cost, whoever paid, against the cap: for the operator.
type ModelFreeService struct {
	CapMicros  int64     `json:"capMicros"`
	UsedMicros int64     `json:"usedMicros"`
	HeldMicros int64     `json:"heldMicros"` // by calls that run now
	ResetsAt   time.Time `json:"resetsAt"`
}

// UsedUp: the cap is reached. No Official model runs until ResetsAt, also not with credits and where nothing is free.
func (s *ModelFreeService) UsedUp() bool { return s != nil && s.CapMicros-s.UsedMicros < freeDregs }

// ModelFree returns both: the first is nil when nothing is free for userID, the second when there is no cap.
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
	service := &ModelFreeService{CapMicros: m.ServiceMicros, UsedMicros: serviceUsed, HeldMicros: held, ResetsAt: again}
	if m.PersonMicros <= 0 {
		return nil, service, nil
	}
	return &ModelFree{Micros: m.PersonMicros, Left: max(0, m.PersonMicros-used), ResetsAt: again}, service, nil
}
