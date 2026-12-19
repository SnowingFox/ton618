// Package selfupdate is what galaxia-daemon's self-update (TON-198) and the server share:
// release versions, the names of the daemon's release assets and their checksum files.
package selfupdate

import (
	"regexp"
	"strconv"
	"strings"
)

// Version is a parsed daemon version: a release tag (v0.2.1, 0.3.0-rc.1) or a `git describe`
// of a local build (v0.2.1-3-gabc1234, …-dirty).
type Version struct {
	Major, Minor, Patch int
	Pre                 string // prerelease, e.g. "rc.1"
	Ahead               int    // commits past the tag (git describe)
	Dirty               bool   // built from a modified checkout
}

var (
	describeRE = regexp.MustCompile(`-(\d+)-g[0-9a-f]{4,40}$`)
	semverRE   = regexp.MustCompile(`^v?(\d+)\.(\d+)\.(\d+)(?:-([0-9A-Za-z.-]+))?$`)
)

// Parse reads a version. ok is false for anything that is not one (dev, a bare commit hash).
func Parse(s string) (Version, bool) {
	s = strings.TrimSpace(s)
	if i := strings.IndexByte(s, '+'); i >= 0 {
		s = s[:i]
	}
	var v Version
	if strings.HasSuffix(s, "-dirty") {
		v.Dirty = true
		s = strings.TrimSuffix(s, "-dirty")
	}
	if m := describeRE.FindStringSubmatch(s); m != nil {
		v.Ahead, _ = strconv.Atoi(m[1])
		s = s[:len(s)-len(m[0])]
	}
	m := semverRE.FindStringSubmatch(s)
	if m == nil {
		return Version{}, false
	}
	v.Major, _ = strconv.Atoi(m[1])
	v.Minor, _ = strconv.Atoi(m[2])
	v.Patch, _ = strconv.Atoi(m[3])
	v.Pre = m[4]
	return v, true
}

// IsRelease reports whether s is a published release (not a local or modified build). Only a
// daemon running a release updates itself: a development build is replaced by whoever built it.
func IsRelease(s string) bool {
	v, ok := Parse(s)
	return ok && !v.Dirty && v.Ahead == 0
}

// Compare orders two versions: <0 when a is older than b, 0 when equal, >0 when newer.
func Compare(a, b Version) int {
	for _, d := range []int{a.Major - b.Major, a.Minor - b.Minor, a.Patch - b.Patch} {
		if d != 0 {
			return d
		}
	}
	if c := comparePre(a.Pre, b.Pre); c != 0 {
		return c
	}
	return a.Ahead - b.Ahead
}

// comparePre: no prerelease is newer than any prerelease; identifiers compare numerically
// when both are numbers, else as strings (semver §11).
func comparePre(a, b string) int {
	switch {
	case a == b:
		return 0
	case a == "":
		return 1
	case b == "":
		return -1
	}
	as, bs := strings.Split(a, "."), strings.Split(b, ".")
	for i := 0; i < len(as) && i < len(bs); i++ {
		an, aErr := strconv.Atoi(as[i])
		bn, bErr := strconv.Atoi(bs[i])
		switch {
		case aErr == nil && bErr == nil:
			if an != bn {
				return an - bn
			}
		case aErr == nil:
			return -1
		case bErr == nil:
			return 1
		default:
			if c := strings.Compare(as[i], bs[i]); c != 0 {
				return c
			}
		}
	}
	return len(as) - len(bs)
}

// IsNewer reports whether latest is a newer version than current. False when either does not
// parse.
func IsNewer(latest, current string) bool {
	l, ok1 := Parse(latest)
	c, ok2 := Parse(current)
	return ok1 && ok2 && Compare(l, c) > 0
}

// Same reports whether a and b name the same version (v0.2.1 and 0.2.1 do).
func Same(a, b string) bool {
	av, ok1 := Parse(a)
	bv, ok2 := Parse(b)
	if !ok1 || !ok2 {
		return strings.TrimSpace(a) == strings.TrimSpace(b)
	}
	return av == bv
}

// Display is a version as shown to people: v0.2.1.
func Display(s string) string {
	s = strings.TrimSpace(s)
	if _, ok := Parse(s); ok && !strings.HasPrefix(s, "v") {
		return "v" + s
	}
	return s
}
