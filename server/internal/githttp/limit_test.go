package githttp

import (
	"fmt"
	"net/http"
	"testing"
	"time"
)

func TestWhenALimitEnds(t *testing.T) {
	now := time.Date(2026, 12, 30, 9, 0, 0, 0, time.UTC)
	reset := func(d time.Duration) string { return fmt.Sprint(now.Add(d).Unix()) }
	for name, c := range map[string]struct {
		h    map[string]string
		want time.Duration // 0 = not known
	}{
		"nothing":                {nil, 0},
		"seconds":                {map[string]string{"Retry-After": "90"}, 90 * time.Second},
		"a date":                 {map[string]string{"Retry-After": now.Add(time.Minute).Format(http.TimeFormat)}, time.Minute},
		"used up":                {map[string]string{"X-Ratelimit-Remaining": "0", "X-Ratelimit-Reset": reset(time.Hour)}, time.Hour},
		"requests left":          {map[string]string{"X-Ratelimit-Remaining": "7", "X-Ratelimit-Reset": reset(time.Hour)}, 0},
		"Retry-After goes first": {map[string]string{"Retry-After": "5", "X-Ratelimit-Remaining": "0", "X-Ratelimit-Reset": reset(time.Hour)}, 5 * time.Second},
		"over already":           {map[string]string{"X-Ratelimit-Remaining": "0", "X-Ratelimit-Reset": reset(-time.Second)}, 0},
		"no time a host means":   {map[string]string{"Retry-After": "99999999"}, 0},
		"no number":              {map[string]string{"Retry-After": "soon"}, 0},
	} {
		h := http.Header{}
		for k, v := range c.h {
			h.Set(k, v)
		}
		got := LimitedUntil(h, now)
		if c.want == 0 && !got.IsZero() || c.want != 0 && !got.Equal(now.Add(c.want)) {
			t.Errorf("%s: %s", name, got)
		}
	}
}
