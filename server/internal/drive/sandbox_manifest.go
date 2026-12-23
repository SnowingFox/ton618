package drive

import (
	"encoding/json"
	"strings"
)

type syncManifest struct {
	CaptainID string            `json:"captainId"`
	Files     map[string]string `json:"files"`
}

func newSyncManifest(captainID string) syncManifest {
	return syncManifest{
		CaptainID: strings.TrimSpace(captainID),
		Files:     make(map[string]string),
	}
}

func parseSyncManifest(raw string) syncManifest {
	m, _ := parseSyncManifestChecked(raw)
	return m
}

// parseSyncManifestChecked decodes .ton618-sync.json and reports corrupt=true when raw is non-empty
// but cannot be decoded as a valid manifest object (truncated write, invalid JSON, non-object value).
func parseSyncManifestChecked(raw string) (syncManifest, bool) {
	out := newSyncManifest("")
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" {
		return out, false
	}
	if trimmed == "null" {
		return out, true
	}
	var top map[string]json.RawMessage
	if err := json.Unmarshal([]byte(trimmed), &top); err != nil || top == nil {
		return out, true
	}
	_, hasCaptainKey := top["captainId"]
	_, hasFilesKey := top["files"]
	if hasCaptainKey || hasFilesKey {
		corrupt := false
		if rawCap, ok := top["captainId"]; ok {
			var capID string
			if err := json.Unmarshal(rawCap, &capID); err == nil {
				out.CaptainID = strings.TrimSpace(capID)
			} else {
				corrupt = true
			}
		}
		if rawFiles, ok := top["files"]; ok {
			var files map[string]string
			if err := json.Unmarshal(rawFiles, &files); err == nil && files != nil {
				for k, v := range files {
					clean, err := NormalizePath(k, false)
					sha := strings.ToLower(strings.TrimSpace(v))
					if err == nil && !shouldIgnoreSandboxPath(clean) && len(sha) == 64 {
						out.Files[clean] = sha
					}
				}
			} else {
				corrupt = true
			}
		}
		return out, corrupt
	}
	// Backwards compatibility for legacy flat map[path]sha256 manifests.
	for k, rawVal := range top {
		var v string
		if err := json.Unmarshal(rawVal, &v); err != nil {
			continue
		}
		clean, err := NormalizePath(k, false)
		sha := strings.ToLower(strings.TrimSpace(v))
		if err == nil && !shouldIgnoreSandboxPath(clean) && len(sha) == 64 {
			out.Files[clean] = sha
		}
	}
	return out, false
}

type sandboxLocalFile struct {
	Path   string `json:"path"`
	SHA256 string `json:"sha256"`
	Size   int64  `json:"size"`
}

type sandboxScan struct {
	Files           map[string]sandboxLocalFile
	Manifest        syncManifest
	ManifestExists  bool
	ManifestCorrupt bool
	Skipped         []string // what a copy to Drive leaves out: links, unreadable entries, names that Drive doesn't take
}

func shouldIgnoreSandboxPath(rel string) bool {
	if rel == "" || isReservedSandboxSegment(rel) {
		return true
	}
	for _, seg := range strings.Split(rel, "/") {
		if seg == "" || isReservedSandboxSegment(seg) || seg == ".DS_Store" {
			return true
		}
	}
	return false
}
