// Package agentkey is what the server and the agent in a sandbox agree on about the agent's key (TON-436).
package agentkey

import (
	"regexp"
	"strconv"
)

const (
	// Command of the agent makes a Key. An agent from before it answers with UnknownCommand.
	Command        = "sandbox-key"
	UnknownCommand = 2
	Prefix         = "ton_nt_"
	RandomLen      = 43 // more than 256 bits in base 62
	// UserID is the sandbox user, in every template.
	UserID = 1000
)

// Key is the answer of Command.
type Key struct {
	Token   string `json:"token"`
	File    string `json:"file"`    // only root can read it
	Program string `json:"program"` // the agent's own path
}

var token = regexp.MustCompile(`^` + Prefix + `[0-9A-Za-z]{` + strconv.Itoa(RandomLen) + `}$`)

// Valid reports whether s can be a key.
func Valid(s string) bool { return token.MatchString(s) }
