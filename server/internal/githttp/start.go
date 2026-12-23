package githttp

import (
	"bytes"
	"strconv"
	"strings"
)

type verdict int

const (
	more verdict = iota // can't tell yet
	yes
	no
)

// start judges the first bytes of a 200 answer. A sign-in page is never Git, whatever is in it.
func start(contentType string, body []byte) verdict {
	ct := strings.ToLower(contentType)
	if strings.Contains(ct, "text/html") || strings.Contains(ct, "application/xhtml") {
		return no
	}
	smart, dumb := smartStart(body), dumbStart(body)
	switch {
	case smart == yes || dumb == yes:
		return yes
	case smart == no && dumb == no:
		return no
	}
	return more
}

// smartStart: version 2 names itself, with or without the service line before it. Version 1 always
// has the service line, and then the first ref, or the end when the repository is empty.
func smartStart(body []byte) verdict {
	line, rest, v := packet(body)
	if v != yes || line == "version 2" {
		return v
	}
	if line != "# service=git-upload-pack" {
		return no
	}
	if line, rest, v = packet(rest); v != yes {
		return v
	}
	if line != flush {
		return no
	}
	if line, _, v = packet(rest); v != yes || line == flush || line == "version 2" {
		return v
	}
	if hash, ref, ok := strings.Cut(line, " "); ok && isHash(hash) && isRef(ref) {
		return yes
	}
	return no
}

// dumbStart: a server without Git behind it sends a file with lines of hash, tab and ref.
func dumbStart(body []byte) verdict {
	line, _, whole := bytes.Cut(body, []byte("\n"))
	hash, ref, tab := strings.Cut(strings.TrimRight(string(line), "\r"), "\t")
	switch {
	case whole && tab && isHash(hash) && isRef(ref):
		return yes
	case whole || !isHex(hash) || len(line) > 4096:
		return no
	}
	return more
}

// flush stands for the packet "0000", which has no text.
const flush = "\x00flush"

// packet reads one packet: four hex digits with its length, those included, and its text.
func packet(body []byte) (line string, rest []byte, v verdict) {
	if len(body) < 4 {
		if !isHex(string(body)) {
			return "", nil, no
		}
		return "", nil, more
	}
	n, err := strconv.ParseUint(string(body[:4]), 16, 16)
	switch {
	case err != nil || (n > 0 && n < 4) || n > 65520:
		return "", nil, no
	case n == 0:
		return flush, body[4:], yes
	case int(n) > len(body):
		return "", nil, more
	}
	return strings.TrimRight(string(body[4:n]), "\r\n"), body[n:], yes
}

func isHex(s string) bool { return strings.Trim(s, "0123456789abcdefABCDEF") == "" }

func isHash(s string) bool { return (len(s) == 40 || len(s) == 64) && isHex(s) }

func isRef(s string) bool {
	name, _, _ := strings.Cut(s, "\x00")
	return name == "HEAD" || name == "capabilities^{}" || strings.HasPrefix(name, "refs/")
}
