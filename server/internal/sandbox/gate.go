package sandbox

import (
	"errors"
	"os"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/SnowingFox/ton618/server/internal/protocol"
)

// Who may use Cloud (TON-418). TON618_CLOUD_ONLY_USERS names people by their user id, or "*" for everybody. For anybody
// else Cloud is off: every start, wake and build asks here, and so do the routes that show it.

// OnlyUsers is that list. The zero value has no list.
type OnlyUsers struct {
	set, all bool
	ids      []string
}

// ParseOnlyUsers reads the setting: user ids separated by commas or spaces, or "*".
func ParseOnlyUsers(raw string) OnlyUsers {
	ids := strings.FieldsFunc(raw, func(r rune) bool { return r == ',' || r == ' ' || r == '\t' || r == '\n' })
	return OnlyUsers{set: len(ids) > 0, all: slices.Contains(ids, "*"), ids: ids}
}

// Allows reports whether this person may use Cloud. Nobody in particular ("") may not, when there is a list.
func (o OnlyUsers) Allows(userID string) bool {
	userID = strings.TrimSpace(userID)
	return !o.set || o.all || (userID != "" && slices.Contains(o.ids, userID))
}

// gateFile reads the list again from TON618_CLOUD_ONLY_USERS_FILE while the server runs. A file that can't be read or
// names nobody changes nothing: the list stays as it was.
type gateFile struct {
	mu   sync.Mutex
	path string
	list OnlyUsers
	next time.Time
}

const gateFileEvery = 5 * time.Second

func (g *gateFile) now() OnlyUsers {
	g.mu.Lock()
	defer g.mu.Unlock()
	if g.path != "" && !time.Now().Before(g.next) {
		g.next = time.Now().Add(gateFileEvery)
		if raw, err := os.ReadFile(g.path); err == nil {
			if l := ParseOnlyUsers(string(raw)); l.set {
				g.list = l
			}
		}
	}
	return g.list
}

// EnvAgent37 is the service from TON618_AGENT37_*. The key stays in the environment: the database never gets it.
type EnvAgent37 struct{ APIKey, APIURL, ExecURL, Template string }

// EnvAgent37ServiceID is the id of that service.
const EnvAgent37ServiceID = "svc_env_agent37"

// agent37Shapes are the sizes Agent37 has for its default type: vCPU, memory in GB and the largest disk in GB.
var agent37Shapes = [][3]int{{2, 4, 12}, {4, 8, 20}, {4, 16, 40}, {4, 32, 80}}

func agent37Has(s Size) bool {
	return s.MemoryMB%1024 == 0 && s.DiskMB%1024 == 0 && slices.ContainsFunc(agent37Shapes, func(h [3]int) bool {
		return s.VCPU == h[0] && s.MemoryMB == h[1]*1024 && s.DiskMB >= 2*1024 && s.DiskMB <= h[2]*1024
	})
}

// Agent37's list prices: 0.80 USD per vCPU and 0.70 USD per GB of memory for a month of 730 hours.
const (
	agent37RateVCPUSecondNanos = 304
	agent37RateGiBSecondNanos  = 266
)

// loadGate reads the list and the Agent37 settings, and returns what is wrong with them. Agent37 spends a prepaid balance
// and public servers have open sign-up, so without a list, or with a size it doesn't have, Cloud stays off.
func (c *Config) loadGate(get func(string) string) (errs []string) {
	c.OnlyUsers, c.OnlyUsersFile = ParseOnlyUsers(get("TON618_CLOUD_ONLY_USERS")), get("TON618_CLOUD_ONLY_USERS_FILE")
	if c.Provider != string(ProviderAgent37) {
		return nil
	}
	c.EnvAgent37 = EnvAgent37{APIKey: get("TON618_AGENT37_API_KEY"), APIURL: get("TON618_AGENT37_API_URL"), ExecURL: get("TON618_AGENT37_EXEC_URL"), Template: get("TON618_AGENT37_TEMPLATE")}
	if len(c.Sizes) == 0 {
		c.Sizes = []Size{{ID: "small", Label: "Small", VCPU: 2, MemoryMB: 4096, DiskMB: 8192}}
	}
	if get("TON618_CLOUD_DEFAULT_SIZE") == "" {
		c.DefaultSize = c.Sizes[0].ID
	}
	if !c.RatesSet {
		c.RateVCPUSecondNanos, c.RateGiBSecondNanos = agent37RateVCPUSecondNanos, agent37RateGiBSecondNanos
	}
	if !c.OnlyUsers.set {
		errs = append(errs, `TON618_CLOUD_ONLY_USERS is not set: Cloud on agent37 stays off ("*" is everybody)`)
	}
	if get("TON618_CLOUD_SIZES") != "" {
		for _, s := range c.Sizes {
			if !agent37Has(s) {
				errs = append(errs, "TON618_CLOUD_SIZES: agent37 has no size like "+s.ID)
			}
		}
	}
	if len(errs) > 0 {
		c.Provider = "off"
	}
	return errs
}

// ErrNotForYou is ErrCloudOff for a person who is not on the list.
var ErrNotForYou = errors.New("Cloud is not enabled on this server")

// Allows reports whether this person may use Cloud here.
func (s *Service) Allows(userID string) bool { return s != nil && s.gate.now().Allows(userID) }

// AllowsEverybody reports whether nobody is left out.
func (s *Service) AllowsEverybody() bool {
	if s == nil {
		return false
	}
	l := s.gate.now()
	return !l.set || l.all
}

// refuse is the error for the first of these people who may not use Cloud.
func (s *Service) refuse(people ...string) error {
	for _, id := range people {
		if !s.Allows(id) {
			return &GateError{Code: protocol.CloudErrUnavailable, Err: ErrNotForYou}
		}
	}
	return nil
}
