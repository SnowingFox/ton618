package config

import (
	"os"
	"strings"
)

// CodeProvider is TON618_CODE_PROVIDER: the one Git host this server works with (TON-534). "github" is the default, "none" is
// none, anything else the id of a host that this build adds. The server doesn't start with an id it doesn't know.
func (Config) CodeProvider() string {
	if id := strings.ToLower(strings.TrimSpace(os.Getenv("TON618_CODE_PROVIDER"))); id != "" {
		return id
	}
	return "github"
}
