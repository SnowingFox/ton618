package machines

import (
	"regexp"
	"strings"
)

var imageRe = regexp.MustCompile(`^[a-zA-Z0-9][a-zA-Z0-9._:/@-]{0,254}$`)

// ValidImage reports whether s can be the name of an image, like registry.example.com/team/base:1.2.
func ValidImage(s string) bool { return imageRe.MatchString(s) && !strings.Contains(s, "..") }
