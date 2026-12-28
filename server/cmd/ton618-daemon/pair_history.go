package main

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"strings"
)

// The pairings this computer replaced (another server, `pair --force`), newest first, beside
// daemon.json (TON-367). Pairing again with one of those servers sends that server's own earlier
// tokens back as proof that this is the same computer, so it keeps its device id and with it its
// projects and threads. The file holds tokens: mode 0600, removed by `uninstall`, and a token
// only ever goes to the server it came from.

const (
	// maxPreviousTokens is how many earlier tokens one pairing sends (the server reads no more).
	maxPreviousTokens = 4
	// maxPairingHistory bounds the file across all servers.
	maxPairingHistory = 16
)

func pairingHistoryPath(configPath string) string {
	return strings.TrimSuffix(configPath, ".json") + ".previous.json"
}

// loadPairingHistory returns the replaced pairings, none when the file is missing or damaged.
func loadPairingHistory(configPath string) []savedConfig {
	raw, err := os.ReadFile(pairingHistoryPath(configPath))
	if err != nil {
		return nil
	}
	var list []savedConfig
	if json.Unmarshal(raw, &list) != nil {
		return nil
	}
	return list
}

// rememberPairing adds a pairing that is about to be replaced.
func rememberPairing(configPath string, old savedConfig) error {
	if old.Server == "" || old.Token == "" {
		return nil
	}
	list := []savedConfig{old}
	perServer := map[string]int{}
	key := func(c savedConfig) string {
		if canonical, ok := canonicalServerURL(c.Server); ok {
			return canonical
		}
		return c.Server
	}
	perServer[key(old)] = 1
	for _, c := range loadPairingHistory(configPath) {
		if c.Token == old.Token || len(list) == maxPairingHistory || perServer[key(c)] == maxPreviousTokens {
			continue
		}
		perServer[key(c)]++
		list = append(list, c)
	}
	raw, err := json.MarshalIndent(list, "", "  ")
	if err != nil {
		return err
	}
	return writePrivateFile(pairingHistoryPath(configPath), raw)
}

// replacePairing saves next as this computer's pairing and keeps the one it replaces. The old one
// is written first, so a crash in between never loses the proof.
func replacePairing(configPath string, next savedConfig) error {
	if old, err := loadSavedConfig(configPath); err == nil && old.Token != next.Token {
		if err := rememberPairing(configPath, old); err != nil {
			return fmt.Errorf("keep the earlier pairing: %w", err)
		}
	}
	return writeSavedConfig(configPath, next)
}

// previousTokens are the tokens serverURL itself issued to this computer earlier, newest first.
func previousTokens(configPath, serverURL string) []string {
	var tokens []string
	seen := map[string]bool{}
	all := loadPairingHistory(configPath)
	if current, err := loadSavedConfig(configPath); err == nil {
		all = append([]savedConfig{current}, all...)
	}
	if legacy := defaultConfigPath(); legacy != configPath {
		all = append(all, loadPairingHistory(legacy)...)
	}
	for _, c := range all {
		if len(tokens) == maxPreviousTokens {
			break
		}
		if c.Token != "" && !seen[c.Token] && (c.Kind == "" || c.Kind == "device") && sameServer(c.Server, serverURL) {
			seen[c.Token] = true
			tokens = append(tokens, c.Token)
		}
	}
	return tokens
}

// removePairingFiles forgets this computer's pairing and every earlier one.
func removePairingFiles(configPath string) error {
	updateLock := strings.TrimSuffix(configPath, ".json") + ".update.lock"
	for _, p := range []string{configPath, pairingHistoryPath(configPath), statePathFor(configPath), lockPathFor(configPath), updatePathFor(configPath), updateLock} {
		if err := os.Remove(p); err != nil && !errors.Is(err, os.ErrNotExist) {
			return fmt.Errorf("remove %s: %w", p, err)
		}
	}
	return nil
}

// printPairingOutcome says whether the computer kept its device entry. hadPairing: it was paired
// with this server before.
func printPairingOutcome(out io.Writer, res pairPollResponse, hadPairing bool) {
	switch {
	case res.Reconnected:
		who := map[string]string{
			"personal": " Only you can use it.",
			"shared":   " Everyone in the workspace can use it.",
			"selected": " The people it is shared with and workspace admins can use it.",
		}[res.Access]
		fmt.Fprintf(out, "This is the same device as before: its projects and threads are kept.%s\n", who)
	case hadPairing:
		fmt.Fprintln(out, "Added as a new device: the server couldn't confirm the earlier pairing (removed, unused for 30 days, or another account).")
		fmt.Fprintln(out, "To use a project here, open Projects in Ton618, expand it and choose Add a machine.")
	}
}
