package main

import (
	"testing"

	"github.com/SnowingFox/ton618/server/internal/config"
	"github.com/SnowingFox/ton618/server/internal/provider"
)

// TON-200: the Official catalog source is registered by default and left out entirely with
// GALAXIA_OFFICIAL_ROUTES=off, so no models/providers API can list it.
func TestModelSourcesOfficialFlag(t *testing.T) {
	official := provider.NewOfficialSource("http://127.0.0.1:1", "")
	has := func(off bool) bool {
		cfg := config.Config{OfficialRoutesOff: off}
		for _, src := range modelSources(cfg, nil, official) {
			if src.ID() == provider.OfficialRouteID {
				return true
			}
		}
		return false
	}
	if !has(false) {
		t.Fatal("Official source missing with the flag unset")
	}
	if has(true) {
		t.Fatal("Official source registered with GALAXIA_OFFICIAL_ROUTES=off")
	}
}
