package config

import (
	"os"
	"strings"
)

// GitHostAllowPrivateHosts returns TON618_GIT_HOST_ALLOW_PRIVATE_HOSTS: a comma-separated list of
// hostnames or leading-dot suffixes (e.g. "git.example.org,.scm.example.net") allowed to resolve
// to private RFC1918/CGNAT addresses for the Git host of a build that adds one. Empty = public
// internet only (netguard default).
func (Config) GitHostAllowPrivateHosts() string {
	return strings.TrimSpace(os.Getenv("TON618_GIT_HOST_ALLOW_PRIVATE_HOSTS"))
}
