package target

import (
	"path"
	"strings"

	"golang.org/x/text/cases"
)

// Places on a computer that no request reads, whatever folder it may use (TON-504).

// privateHomePlaces are the places in a home folder that hold sign-ins, keys or sessions. Of a place with a list, only what
// is on the list can be read; the place itself can be opened, without the rest.
var privateHomePlaces = map[string][]string{
	".ssh":                            nil,
	".aws":                            nil,
	".azure":                          nil,
	".docker":                         nil,
	".gnupg":                          nil,
	".kube":                           nil,
	".password-store":                 nil,
	".netrc":                          nil,
	"_netrc":                          nil,
	".gitconfig":                      nil,
	".git-credentials":                nil,
	".npmrc":                          nil,
	".pypirc":                         nil,
	".pgpass":                         nil,
	".vault-token":                    nil,
	".terraform.d":                    nil,
	".terraformrc":                    nil,
	".rclone.conf":                    nil,
	".cargo/credentials":              nil,
	".cargo/credentials.toml":         nil,
	".gradle/gradle.properties":       nil,
	".m2/settings.xml":                nil,
	".m2/settings-security.xml":       nil,
	".bash_history":                   nil,
	".zsh_history":                    nil,
	".mysql_history":                  nil,
	".node_repl_history":              nil,
	".psql_history":                   nil,
	".python_history":                 nil,
	".rediscli_history":               nil,
	".sqlite_history":                 nil,
	".mozilla":                        nil,
	".config/bravesoftware":           nil,
	".config/chromium":                nil,
	".config/code":                    nil,
	".config/cursor":                  nil,
	".config/glab-cli":                nil,
	".config/google-chrome":           nil,
	".config/microsoft-edge":          nil,
	".config/rclone":                  nil,
	".config/gcloud":                  nil,
	".config/gh":                      nil,
	".config/magpie":                  nil, // more than deniedMagpieFiles (node.go): no request needs the others here
	".config/git":                     nil,
	".config/op":                      nil,
	".local/share/keyrings":           nil,
	".local/share/opencode":           nil,
	"library/keychains":               nil,
	"library/cookies":                 nil,
	"library/safari":                  nil,
	"library/application support/arc": nil,
	"library/application support/bravesoftware":  nil,
	"library/application support/chromium":       nil,
	"library/application support/code":           nil,
	"library/application support/cursor":         nil,
	"library/application support/firefox":        nil,
	"library/application support/glab-cli":       nil,
	"library/application support/google":         nil,
	"library/application support/microsoft edge": nil,
	".cursor":          {"commands", "plans", "rules", "skills", "worktrees"},
	".gemini":          {"commands", "gemini.md", "skills"},
	".claude.json":     nil,
	".claude":          {"agents", "claude.md", "commands", "hooks", "image-cache", "output-styles", "plans", "rules", "skills", "worktrees"},
	".codex":           {"agents.md", "generated_images", "prompts", "rules", "skills", "worktrees"},
	".config/opencode": {"agent", "agents", "agents.md", "command", "commands", "skills"},
	".ton618":          {"bots", "workbench", "worktrees"},
}

// privateNamePrefixes start the names of our own temporary folders that hold keys.
var privateNamePrefixes = []string{"ton618-mcp.", "ton618-key-"}

// privatePlace reports whether p, a path without links, is in a place that nobody reads. homes are the home folders of the
// computer that are known; the usual ones are always looked at. Letter case never matters: some disks ignore it.
func privatePlace(p string, homes ...string) bool {
	if !strings.HasPrefix(p, "/") {
		return true
	}
	p = plainPath(p)
	segs := strings.Split(strings.TrimPrefix(p, "/"), "/")
	switch segs[0] {
	case "proc", "sys", "dev":
		return true
	case "run":
		return len(segs) < 3 || segs[1] != "media" // disks that a person plugs in
	case "var":
		if len(segs) > 1 && segs[1] == "run" {
			return true
		}
	case "home", "users":
		if len(segs) > 1 {
			homes = append([]string{"/" + segs[0] + "/" + segs[1]}, homes...)
		}
	case "root":
		homes = append([]string{"/root"}, homes...)
	case "workspace":
		if len(segs) > 1 && segs[1] == ".ton618" { // sign-ins and sessions on a cloud machine
			return true
		}
	}
	for _, s := range segs {
		if s == ".git" { // its settings can hold a token
			return true
		}
		for _, prefix := range privateNamePrefixes {
			if strings.HasPrefix(s, prefix) {
				return true
			}
		}
	}
	for _, home := range homes {
		if strings.HasPrefix(home, "/") && privateInHome(p, plainPath(home)) {
			return true
		}
	}
	return false
}

func privateInHome(p, home string) bool {
	if p == home || !insideFolder(p, home) {
		return false
	}
	segs := strings.Split(strings.TrimPrefix(strings.TrimPrefix(p, home), "/"), "/")
	for n := 1; n <= len(segs) && n <= 3; n++ {
		place := strings.Join(segs[:n], "/")
		readable, private := privateHomePlaces[place]
		if !private {
			if n == 1 && strings.HasPrefix(place, ".claude.json") { // its backups
				return true
			}
			continue
		}
		if len(readable) == 0 {
			return true
		}
		if len(segs) == n {
			return false
		}
		// Pictures that Codex made with a sign-in from Settings.
		if place == ".ton618" && len(segs) > 4 && segs[1] == "codex-subscriptions" && segs[3] == "generated_images" {
			return false
		}
		for _, name := range readable {
			if segs[n] == name {
				return false
			}
		}
		return true
	}
	return false
}

// plainPath is p without letter case, by its usual name on a Mac, where the same folder has several.
func plainPath(p string) string {
	p = cases.Fold().String(path.Clean(p)) // as a Mac's disk compares names
	for _, alias := range []string{"/system/volumes/data", "/private"} {
		if rest := strings.TrimPrefix(p, alias); strings.HasPrefix(rest, "/") {
			p = rest
		}
	}
	return p
}

// insideFolder reports whether p is folder or lies in it. Both are clean absolute paths without links.
func insideFolder(p, folder string) bool {
	return p == folder || strings.HasPrefix(p, strings.TrimRight(folder, "/")+"/")
}
