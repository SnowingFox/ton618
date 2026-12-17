package config

import (
	"log"
	"os"
	"sort"
	"strings"
)

// Environment variables were renamed from TON618_* to GALAXIA_* in TON-187. Every process
// (galaxia-server, galaxia-daemon, galaxia-gateway) calls NormalizeLegacyEnv first thing in
// main, so existing prod/local/self-host configs that still set TON618_* keep working: each
// TON618_<X> whose GALAXIA_<X> is unset is copied to GALAXIA_<X> and one deprecation line
// names the legacy variables. Code only ever reads GALAXIA_*.
const (
	EnvPrefix       = "GALAXIA_"
	LegacyEnvPrefix = "TON618_"
)

// LegacyEnvAliases computes the GALAXIA_* variables to set for TON618_* entries in environ.
// It returns the aliases (new name → value; a new name already present in environ is never
// overwritten, the new variable wins) and the sorted legacy variable names that were mapped.
func LegacyEnvAliases(environ []string) (aliases map[string]string, legacy []string) {
	present := make(map[string]bool, len(environ))
	for _, kv := range environ {
		if i := strings.IndexByte(kv, '='); i > 0 {
			present[kv[:i]] = true
		}
	}
	aliases = make(map[string]string)
	for _, kv := range environ {
		i := strings.IndexByte(kv, '=')
		if i <= 0 {
			continue
		}
		name, value := kv[:i], kv[i+1:]
		if !strings.HasPrefix(name, LegacyEnvPrefix) || len(name) == len(LegacyEnvPrefix) {
			continue
		}
		newName := EnvPrefix + name[len(LegacyEnvPrefix):]
		if present[newName] {
			continue
		}
		if _, dup := aliases[newName]; dup {
			continue
		}
		aliases[newName] = value
		legacy = append(legacy, name)
	}
	sort.Strings(legacy)
	return aliases, legacy
}

// NormalizeLegacyEnv applies LegacyEnvAliases to the process environment (os.Environ /
// os.Setenv) and logs one deprecation line when any legacy variable was used. It returns the
// legacy names it mapped. logf defaults to log.Printf when nil.
func NormalizeLegacyEnv(logf func(format string, args ...any)) []string {
	aliases, legacy := LegacyEnvAliases(os.Environ())
	for name, value := range aliases {
		_ = os.Setenv(name, value)
	}
	if len(legacy) > 0 {
		if logf == nil {
			logf = log.Printf
		}
		logf("deprecated: %s* environment variables are renamed to %s*; still reading %s for this release (update your config)",
			LegacyEnvPrefix, EnvPrefix, strings.Join(legacy, ", "))
	}
	return legacy
}
