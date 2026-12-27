package api

import (
	"context"
	"errors"
	"net/http"
	"net/url"

	"github.com/SnowingFox/ton618/server/internal/auth"
	"github.com/SnowingFox/ton618/server/internal/protocol"
	"github.com/SnowingFox/ton618/server/internal/sandbox"
)

// errCodePeopleOnly refuses what a person does in the web or the desktop app.
const errCodePeopleOnly = "people_only"

// appAction is something that is done in the app only: "only a person can <what>. <do> in the app: <address of page>".
type appAction struct{ what, do, page string }

// requirePerson lets a person in the web or the desktop app go on (TON-555). It has answered the request when it returns false.
func (s *Server) requirePerson(w http.ResponseWriter, r *http.Request, a appAction) bool {
	if decidesInApp(r) {
		return true
	}
	s.auditDenied(r, auth.FromContext(r.Context()), "only a person can "+a.what)
	where := a.do + " in the app"
	if base := s.serverURL(r); base != "" {
		where += ": " + base + a.page
	}
	writeError(w, http.StatusForbidden, errCodePeopleOnly, "only a person can "+a.what+". "+where)
	return false
}

// decidesInApp reports whether a person asks in the web or the desktop app. A server without sign-in goes by the kind of client.
func decidesInApp(r *http.Request) bool {
	if namesItsThread(r) {
		return false
	}
	p := auth.FromContext(r.Context())
	if p.Kind == auth.PrincipalLocalOwner {
		return sentByPage(r)
	}
	return p.SignIn().InApp()
}

// sentByPage: a browser adds Origin to every change, the desktop app Sec-Fetch-Site. Node adds Sec-Fetch-Mode, so that says nothing.
func sentByPage(r *http.Request) bool {
	return r.Header.Get("Origin") != "" || r.Header.Get("Sec-Fetch-Site") != ""
}

func captainPage(id string) string { return "/captains/" + url.PathEscape(id) }

func outcomePage(o protocol.Outcome) string {
	return "/captains/outcomes/" + url.PathEscape(firstNonEmpty(o.Code, o.ID))
}

func approveBudget(o protocol.Outcome) appAction {
	return appAction{"approve a budget", "Approve it", outcomePage(o)}
}

func demoteCaptain(id string) appAction {
	return appAction{"make a captain a plain thread", "Change it", captainPage(id)}
}

func automationPage(id string) string { return "/automations/" + url.PathEscape(id) }

func switchOnAutomation(id string) appAction {
	return appAction{"switch on an automation", "Switch it on", automationPage(id)}
}

// draftingCaptain is the captain's thread that a request outside of the app names, "" when there is none. A draft shows its card
// there, and the decision goes back to it.
func (s *Server) draftingCaptain(r *http.Request) string {
	if auth.FromContext(r.Context()).Kind == auth.PrincipalTurn || decidesInApp(r) {
		return ""
	}
	if th, ok := s.steerAgentThread(r); ok && (th.IsCaptain || th.IntegrationBotID != "") {
		return th.ID
	}
	return ""
}

// changeCreditsPolicy: what happens when the credits are used up.
var changeCreditsPolicy = appAction{"change what happens without credits", "Change it", "/settings/billing"}

// raisesCrewLimit: a config that leaves the limit out has the highest one.
func raisesCrewLimit(bot protocol.Thread, next *protocol.BotConfig) bool {
	return next != nil && botMaxConcurrentCrew(protocol.Thread{BotConfig: next}) > botMaxConcurrentCrew(bot)
}

// mayDeleteThread asks for a person when more than the thread goes: a captain with everything it keeps, or a cloud sandbox. It
// has answered the request when it returns false.
func (s *Server) mayDeleteThread(w http.ResponseWriter, r *http.Request, th protocol.Thread, missing string) bool {
	if th.IsCaptain {
		return s.requirePerson(w, r, appAction{"delete a captain", "Delete it", captainPage(th.ID)})
	}
	if disk, err := s.cloudDiskGoesWith(r.Context(), th.ID); err != nil {
		handleDBError(w, err, missing)
		return false
	} else if disk {
		return s.requirePerson(w, r, appAction{"delete a thread with a cloud sandbox", "Delete it", "/threads/" + url.PathEscape(th.ID)})
	}
	return true
}

// cloudDiskGoesWith reports whether work of a thread, or of one that is deleted with it, is in a cloud sandbox.
func (s *Server) cloudDiskGoesWith(ctx context.Context, threadID string) (bool, error) {
	threads, err := s.db.ThreadsDeletedWith(ctx, threadID)
	for _, id := range threads {
		disks, derr := s.db.CloudDisksOfThread(ctx, id)
		if derr != nil || len(disks) > 0 {
			return len(disks) > 0, derr
		}
	}
	return false, err
}

// planChangeWaits reports whether a change to the plan of a running outcome is a proposal for a person: an agent's always, and
// whatever isn't done in the app.
func (s *Server) planChangeWaits(r *http.Request) bool { return s.isFlowAgent(r) || !decidesInApp(r) }

// endsUnsavedWork reports whether err refused to end a sandbox only because its work can't be saved first, and not because it
// has changed since seen.
func endsUnsavedWork(seen sandbox.Seen, err error) bool {
	var used *sandbox.DisksInUseError
	return errors.As(err, &used) && len(used.Disks) == 1 && seen.Disk.Covers(used.Disks[0])
}
