package sandbox

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"sort"
)

// InputsHash hashes setup inputs (env version, template, size, lockfile blob SHAs) stably.
func InputsHash(envVersion int, template, size string, lockfiles map[string]string) string {
	keys := make([]string, 0, len(lockfiles))
	for k := range lockfiles {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	canon := struct {
		Env   int        `json:"env"`
		Tpl   string     `json:"tpl"`
		Size  string     `json:"size"`
		Locks [][]string `json:"locks"`
	}{Env: envVersion, Tpl: template, Size: size}
	for _, k := range keys {
		canon.Locks = append(canon.Locks, []string{k, lockfiles[k]})
	}
	b, _ := json.Marshal(canon)
	sum := sha256.Sum256(b)
	return hex.EncodeToString(sum[:])
}

// LockfileNames are the files whose content changes trigger a refresh / rebuild.
var LockfileNames = []string{"package-lock.json", "pnpm-lock.yaml", "yarn.lock", "bun.lock", "bun.lockb", "go.sum",
	"Cargo.lock", "poetry.lock", "uv.lock", "requirements.txt", "Gemfile.lock", ".ton618/setup.json"}
