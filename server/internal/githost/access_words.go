package githost

import (
	"fmt"
	"strings"

	"github.com/SnowingFox/ton618/server/internal/protocol"
)

// nameFor is how a sentence calls the host: you is for somebody who reads about their own account.
func (i Integration) nameFor(you bool) string {
	if you && i.YourName != "" {
		return i.YourName
	}
	return i.Name
}

// Called names the account a person uses on the host, person being "Ada's" or "your".
func (i Integration) Called(person, login string) string {
	out := person + " " + i.Account
	if login != "" {
		out += " (@" + login + ")"
	}
	return out
}

// PushHelp tells an agent what to do when a push there is refused.
func (i Integration) PushHelp() string {
	out := i.PushNote
	if out != "" {
		out += " "
	}
	if i.Tokens {
		out += fmt.Sprintf("If %s refuses the sign-in itself, don't try again: tell the user to replace their token for it in %s.", i.Name, i.Page)
	} else {
		out += fmt.Sprintf("If %s refuses the sign-in itself, run the same command once more: that uses a new token. If it is refused again, stop and tell the user to reconnect %s in %s.", i.Name, i.Name, i.Page)
	}
	out += " If it says permission denied (403), don't try again: the user needs write access to the repository"
	if i.App != "" {
		out += ", and the " + i.App + " has to be installed for it (same page)"
	}
	return out + "."
}

// ButtonFor is the button for a fix that Line named: the host's own one when it is about connecting it.
func (a Access) ButtonFor(fix string) *protocol.FixButton {
	if fix == "" || fix != a.About.Fix || a.About.Button == (protocol.FixButton{}) {
		return nil
	}
	b := a.About.Button
	return &b
}

// Code is the API's error code for missing access.
func (i Integration) Code(state AccessState) string {
	switch state {
	case AccessNotConnected, AccessReconnect:
		return or(i.Codes.NotConnected, "git_host_auth_missing")
	case AccessNotForShared:
		return "sandbox_token_disallowed"
	case AccessPersonLeft:
		return "git_person_left"
	case AccessNone:
		return or(i.Codes.NoRepository, "git_repo_unavailable")
	}
	return or(i.Codes.NoAccess, "git_host_auth_missing")
}

// CodeRefused is the code for a request on the host that was refused, whatever the reason.
func (i Integration) CodeRefused(state AccessState) string {
	if i.Codes.Refused != "" {
		return i.Codes.Refused
	}
	return i.Code(state)
}

// CodeFailed is the code for a host that gave no usable answer.
func (i Integration) CodeFailed() string { return or(i.Codes.Failed, "git_host_error") }

// CodeNoToken is the code for a host that takes no saved token.
func (i Integration) CodeNoToken() string { return or(i.Codes.NoToken, "git_host_no_token") }

func or(code, general string) string {
	if code == "" {
		return general
	}
	return code
}

// Line says in one sentence what is missing and what to do, plus the fix that a thread offers for it ("" when there is
// nothing to fix). person and account are who has to act, with you for the reader themself.
func (a Access) Line(person, account string, you bool) (message, fix string) {
	about := a.About
	if about.Name == "" {
		about = builtIn.About(a.Ref)
	}
	if about.Words != nil {
		if message, fix = about.Words(a, person, account, you); message != "" {
			return message, fix
		}
	}
	repo, owner := a.Ref.RepoPath, a.Ref.Owner
	// say picks the wording for the reader themself, or the one that names the person.
	say := func(toYou, named string) string {
		if you {
			return toYou
		}
		return named
	}
	host, page, app := about.nameFor(you), about.Page, about.App
	whose, cannot := say("Your", person+"'s"), say("You", account)+" can't"
	either := say(", or "+account+" has no access to it", ", or that account has no access to it")
	if a.Certain {
		either = ""
	}
	switch a.State {
	case AccessNotConnected:
		return say("Connect ", person+" has to connect ") + fmt.Sprintf("%s to use %s: %s", host, repo, page), about.Fix
	case AccessReconnect:
		if about.Tokens {
			return fmt.Sprintf("%s %s token expired or isn't accepted any more. Replace it to use %s: %s", whose, host, repo, page), about.Fix
		}
		return fmt.Sprintf("%s %s connection expired. Reconnect it to use %s: %s", whose, host, repo, page), about.Fix
	case AccessAppMissing:
		return fmt.Sprintf("%s use %s: the %s isn't installed on %s%s", cannot, repo, app, owner, either), protocol.CheckoutFixInstallApp
	case AccessAppRequested:
		return fmt.Sprintf("%s asked an owner of %s to install the %s. %s can be used once they approve it", person, owner, app, repo), protocol.CheckoutFixRetry
	case AccessPersonLeft:
		return fmt.Sprintf("%s no longer in this workspace, so this can't use %s as %s. Start it again as someone who has access",
			say("You are", person+" is"), repo, say("you", "them")), protocol.CheckoutFixRetry
	case AccessAppSuspended:
		return fmt.Sprintf("The %s is suspended on %s. An owner of %s has to unsuspend it on %s", app, owner, owner, host), protocol.CheckoutFixRepoAccess
	case AccessNotIncluded:
		return fmt.Sprintf("%s use %s: the %s on %s doesn't include it%s", cannot, repo, app, owner, either), protocol.CheckoutFixRepoAccess
	case AccessNone:
		return fmt.Sprintf("%s has no access to %s, or it doesn't exist", say("Y"+strings.TrimPrefix(account, "y"), account), repo), protocol.CheckoutFixRetry
	case AccessReadOnly:
		allowed, fix := "", protocol.CheckoutFixRetry
		if app != "" {
			allowed, fix = ", and the "+app+" has to be allowed to write", protocol.CheckoutFixRepoAccess
		}
		return fmt.Sprintf("%s change %s: %s needs write access there%s. Ask an owner of %s", cannot, repo, say(account, "it"), allowed, owner), fix
	case AccessNotForShared:
		return fmt.Sprintf("%s %s token may only be used on %s own computer. Allow it for the cloud and shared computers in %s", whose, host, say("your", "their"), page), about.Fix
	case AccessNotConfigured:
		return host + " isn't set up on this server, so private repositories can't be used in the cloud or on shared computers", protocol.CheckoutFixRetry
	case AccessPublic:
		if app == "" || a.Login == "" {
			return fmt.Sprintf("%s is public, so it can be cloned. To push, %s %s: %s", repo, say("connect", person+" has to connect"), host, page), about.Fix
		}
		return fmt.Sprintf("%s is public, so it can be cloned. To push as %s, the %s has to be installed on %s", repo, account, app, owner), protocol.CheckoutFixInstallApp
	}
	return "", ""
}
