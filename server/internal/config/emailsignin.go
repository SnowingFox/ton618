package config

import "strings"

// InternetFacing reports whether this server can be reached from beyond this computer, or is
// a production deployment: GALAXIA_ENV=production, a GALAXIA_ADDR that binds anything but
// loopback (0.0.0.0, a LAN address), or a GALAXIA_PUBLIC_URL with a non-loopback host (a
// tunnel or reverse proxy in front of a loopback listener, as on Lighthouse).
func (c Config) InternetFacing() bool {
	switch strings.ToLower(strings.TrimSpace(c.Env)) {
	case "production", "prod":
		return true
	}
	addr := strings.TrimSpace(c.Addr)
	if addr == "" {
		addr = DefaultAddr
	}
	if !loopbackListenAddr(addr) {
		return true
	}
	if pub := strings.TrimSpace(c.PublicURL); pub != "" && !loopbackURL(pub) {
		return true
	}
	return false
}

// LocalDevServer reports whether this is a developer's own server that nobody else can reach:
// the only place the dev_log mailer may print sign-in codes.
func (c Config) LocalDevServer() bool { return !c.InternetFacing() }

// EmailSignIn resolves GALAXIA_EMAIL_SIGNIN into whether email-code sign-in runs, and why.
//
//   - off: never.
//   - auto (default): on with a real mail provider (cf_email, resend, smtp). With the dev_log
//     fallback, which prints codes to the server log, only on a local-auth-mode server nobody
//     else can reach (make server); never in jwt mode or on an internet-facing server.
//   - on: on with a real mail provider. With dev_log it is still refused on an
//     internet-facing server (anyone who can read the log could sign in as anyone); a loopback
//     developer server (make dev-auth) may use it.
func (c Config) EmailSignIn() (enabled bool, reason string) {
	mode := normalizeEmailSignIn(c.Email.SignIn)
	if mode == EmailSignInOff {
		return false, "GALAXIA_EMAIL_SIGNIN=off"
	}
	if c.Email.RealProvider() {
		return true, "mail provider " + c.Email.Provider
	}
	if c.InternetFacing() {
		return false, "no mail provider (dev_log) on an internet-facing server; set GALAXIA_EMAIL_PROVIDER to cf_email, resend or smtp"
	}
	if mode == EmailSignInOn {
		return true, "GALAXIA_EMAIL_SIGNIN=on with dev_log on a local server"
	}
	if c.AuthMode == "jwt" {
		return false, "no mail provider (dev_log) in jwt mode; set GALAXIA_EMAIL_SIGNIN=on for a local test server"
	}
	return true, "dev_log on a local server"
}
