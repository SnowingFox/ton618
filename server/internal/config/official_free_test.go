package config

import "testing"

func TestOfficialFreeSettings(t *testing.T) {
	env := map[string]string{}
	load := func() OfficialGatewayConfig {
		return LoadOfficialGatewayConfig(func(k string) string { return env[k] })
	}
	if c := load(); c.FreeMicros != 1_000_000 || c.FreeCapMicros != 10_000_000 || c.FreeCalls != 4 || c.FreeCallsPerMinute != 20 || c.FreeMaxOutput != 16_000 {
		t.Errorf("defaults: %+v", c)
	}
	env["TON618_OFFICIAL_FREE_USD"], env["TON618_OFFICIAL_FREE_CAP_USD"], env["TON618_OFFICIAL_FREE_CALLS"] = "0", "2.5", "1"
	if c := load(); c.FreeMicros != 0 || c.FreeCapMicros != 2_500_000 || c.FreeCalls != 1 {
		t.Errorf("set: %+v", c)
	}
	// A typo must not give away more than the default.
	env["TON618_OFFICIAL_FREE_USD"], env["TON618_OFFICIAL_FREE_CAP_USD"] = "1,5", "-3"
	if c := load(); c.FreeMicros != 1_000_000 || c.FreeCapMicros != 10_000_000 {
		t.Errorf("not a number: %+v", c)
	}
}
