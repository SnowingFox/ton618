package protocol

import "strings"

// SignIn is how a person was signed in when they caused a turn (TON-528). The server takes it from the credential of the
// request, never from what the caller says about itself.
type SignIn string

const (
	SignInUnknown SignIn = ""     // or it can't be told apart for sure
	SignInChat    SignIn = "chat" // a message in a connected chat, by the person whose account there is linked
	SignInAPIKey  SignIn = "api_key"
	SignInCLI     SignIn = "cli"
	SignInDesktop SignIn = "desktop"
	SignInWeb     SignIn = "web"
)

func (s SignIn) strength() int {
	switch s {
	case SignInWeb, SignInDesktop:
		return 4
	case SignInCLI:
		return 3
	case SignInAPIKey:
		return 2
	case SignInChat:
		return 1
	}
	return 0
}

// Weaker is the weaker one of two: web and desktop, then cli, api_key and chat, then not known.
func (s SignIn) Weaker(o SignIn) SignIn {
	if o.strength() < s.strength() {
		return o
	}
	if s.strength() == 0 {
		return SignInUnknown // also a value that this server doesn't know
	}
	return s
}

// InApp reports whether it is the web or the desktop app.
func (s SignIn) InApp() bool { return s == SignInWeb || s == SignInDesktop }

// Cause is who is confirmed to have caused something (TurnRecord.CausedBy), how they were signed in, and whether it is
// their own message or decision. "Started by the person, in the app" is Directly and Via.InApp(). "Goes back to such a
// turn" is Via.InApp() alone.
type Cause struct {
	By       string // "" = not known, and then nothing else is
	Via      SignIn
	Directly bool
}

// Follows is the cause of what follows from c: crew, wakes, timers, automations, a turn that goes on.
func (c Cause) Follows() Cause {
	c.Directly = false
	return c
}

// Checked is c as it is stored: with nobody there is nothing else, and a sign-in that this server doesn't know is not known.
func (c Cause) Checked() Cause {
	if c.By = strings.TrimSpace(c.By); c.By == "" {
		return Cause{}
	}
	c.Via = c.Via.Weaker(c.Via)
	return c
}

// With is the cause of a turn of c after input of o has joined it. It is still the turn of c.By, and never gets stronger.
func (c Cause) With(o Cause) Cause {
	if c.By == "" || o.By != c.By {
		return Cause{By: c.By}
	}
	return Cause{By: c.By, Via: c.Via.Weaker(o.Via), Directly: c.Directly && o.Directly}
}

// Backs reports whether c confirms the person of o, with a sign-in that is at least as good.
func (c Cause) Backs(o Cause) bool {
	return o.By != "" && c.By == o.By && c.Via.strength() >= o.Via.strength()
}

// Cause is who caused the turn, and how.
func (t TurnRecord) Cause() Cause {
	return Cause{By: t.CausedBy, Via: t.CausedVia, Directly: t.CausedDirectly}
}

// Cause is who caused the message, and how.
func (q QueuedMessage) Cause() Cause {
	return Cause{By: q.CausedBy, Via: q.CausedVia, Directly: q.CausedDirectly}
}
