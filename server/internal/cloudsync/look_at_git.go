package cloudsync

import (
	"context"
	"strings"
	"time"
)

// LookAtGit says what a Git handoff of q.Dir would carry, or returns why the device refuses it (Refusal). The device packs as
// for a real handoff, so the two can't disagree. The archive is thrown away there: nothing is sent.
func LookAtGit(ctx context.Context, call Call, q Request) (Summary, error) {
	q.Action, q.Kind, q.Limits = "pack", Git, q.Limits.Normalized()
	resp, err := call(ctx, q)
	if err != nil {
		return Summary{}, err
	}
	if resp.ID != "" {
		cctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 10*time.Second)
		defer cancel()
		_, _ = call(cctx, Request{Action: "close", ID: resp.ID}) // else the device does it after 15 minutes
	}
	return resp.Summary, nil
}

// refusals are the answers of bundle that a person can do something about. They come from the device as text, also from older
// agents, so its words are matched.
var refusals = []struct{ text, reason string }{
	{"finish the Git operation", "a merge, rebase or similar isn't finished there"},
	{"resolve index conflicts", "there are conflicts to resolve"},
	{"local history includes a secret", "an unpushed commit contains a secret file"},
	{"fetch the project on the device", "its commits have nothing in common with the remote yet; run git fetch there"},
	{"select the root of a Git checkout", "the project's folder isn't the root of a Git repository"},
	{"archive exceeds transfer limit", "the changes are too large"},
}

// Refusal is why a device doesn't pack its Git work, in words for the person, or "" for any other error.
func Refusal(err error) string {
	if err == nil {
		return ""
	}
	msg := err.Error()
	for _, r := range refusals {
		if strings.Contains(msg, r.text) {
			return r.reason
		}
	}
	if _, rest, ok := strings.Cut(msg, "commit submodule "); ok {
		if name, _, ok := strings.Cut(rest, " separately"); ok {
			return "the submodule " + name + " has to be committed first"
		}
	}
	return ""
}
