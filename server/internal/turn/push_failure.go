package turn

import (
	"regexp"

	"github.com/SnowingFox/ton618/server/internal/target"
)

// workflowRefusalRe is GitHub's answer to a push that changes a workflow file with a token that
// lacks the workflows permission. ton618 never asks for it: a pushed workflow can read the
// repository's Actions secrets.
var workflowRefusalRe = regexp.MustCompile("(?i)refusing to allow .+ to create or update workflow `?([^`\\s]+)`? without `?workflows?`? (?:permission|scope)")

// pushFailure is why a push by ton618 failed, in words a person can act on.
func pushFailure(res *target.ExecResult) string {
	if m := workflowRefusalRe.FindStringSubmatch(res.Stderr + "\n" + res.Stdout); m != nil {
		return "GitHub refused the push because it changes " + m[1] + ". ton618 doesn't ask for permission to change workflow files, so push that file yourself"
	}
	return execFailure(res)
}
