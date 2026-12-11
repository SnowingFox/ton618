package machines

import (
	"strings"
	"time"

	"github.com/SnowingFox/ton618/server/internal/config"
)

// PolicyFromConfig returns DefaultPolicy with the TON618_MACHINE_* duration overrides applied
// (idle sleep, wind-down, hibernate, reclaim, reconcile interval). Unparseable or non-positive
// values keep the default, so a typo never makes machines sleep instantly.
func PolicyFromConfig(c config.MachinesConfig) Policy {
	p := DefaultPolicy()
	set := func(dst *time.Duration, raw string, floor time.Duration) {
		raw = strings.TrimSpace(raw)
		if raw == "" {
			return
		}
		d, err := time.ParseDuration(raw)
		if err != nil || d <= 0 {
			return
		}
		if d < floor {
			d = floor
		}
		*dst = d
	}
	set(&p.IdleSleepAfter, c.IdleSleepAfter, time.Second)
	set(&p.WindDown, c.WindDown, time.Second)
	set(&p.HibernateAfter, c.HibernateAfter, time.Second)
	set(&p.ReclaimAfter, c.ReclaimAfter, time.Second)
	set(&p.ReconcileInterval, c.ReconcileEvery, time.Second)
	set(&p.CheckpointTTL, c.CheckpointTTL, time.Minute)
	return p
}
