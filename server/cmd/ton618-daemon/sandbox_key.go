package main

import (
	"crypto/rand"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"math/big"
	"os"
	"path/filepath"
	"strings"

	"github.com/SnowingFox/ton618/server/internal/sandbox/agentkey"
)

// The key of a sandbox's agent (TON-436). The node token belongs to the agent alone, so it is in no environment and no
// command line. Root makes it with "sandbox-key" in a file that only root can read, and the server
// learns it from the answer. Then root starts the agent, which reads and deletes the file, hides itself, and only after
// that becomes the sandbox user.

func init() {
	registerCommand(agentkey.Command, "Make the key for a cloud sandbox's agent (root in the sandbox; used by the server)", runSandboxKey)
}

// keyPlaces are tried in this order. The last one is in memory, so a full disk doesn't stop the agent. The others belong to
// root alone.
var keyPlaces = []string{"/run", "/opt/ton618", "/dev/shm"}

const keyDir = "ton618-key-"

func runSandboxKey(args []string) int {
	if len(args) != 0 {
		return 2
	}
	k, err := makeSandboxKey(keyPlaces)
	if err != nil {
		return fatalf("make the key: %v", err)
	}
	if k.Program, err = os.Executable(); err != nil {
		return fatalf("find this program: %v", err)
	}
	if err := json.NewEncoder(os.Stdout).Encode(k); err != nil {
		return 1
	}
	return 0
}

func makeSandboxKey(places []string) (agentkey.Key, error) {
	const alphabet = "0123456789ABCDEFGHIJKLMNOPQRSTUVWXYZabcdefghijklmnopqrstuvwxyz"
	b := make([]byte, agentkey.RandomLen)
	for i := range b {
		n, err := rand.Int(rand.Reader, big.NewInt(int64(len(alphabet))))
		if err != nil {
			return agentkey.Key{}, err
		}
		b[i] = alphabet[n.Int64()]
	}
	k := agentkey.Key{Token: agentkey.Prefix + string(b)}
	for _, place := range places { // left by a start that failed; its key is revoked
		old, _ := filepath.Glob(filepath.Join(place, keyDir+"*"))
		for _, dir := range old {
			_ = os.RemoveAll(dir)
		}
	}
	var errs []error
	for _, place := range places {
		dir, err := os.MkdirTemp(place, keyDir) // new, and only for its owner
		if err == nil {
			k.File = filepath.Join(dir, "key")
			if err = os.WriteFile(k.File, []byte(k.Token), 0o600); err == nil {
				return k, nil
			}
			_ = os.RemoveAll(dir)
		}
		errs = append(errs, err)
	}
	return agentkey.Key{}, errors.Join(errs...)
}

// takeSandboxKey reads the key and deletes it with its folder. A key that can't be deleted is not used.
func takeSandboxKey(file string) (string, error) {
	if !strings.HasPrefix(filepath.Base(filepath.Dir(file)), keyDir) {
		return "", errors.New("not a folder of " + agentkey.Command) // root deletes the folder
	}
	f, err := os.Open(file)
	if err != nil {
		return "", err
	}
	raw, err := io.ReadAll(io.LimitReader(f, 256))
	_ = f.Close()
	if rerr := os.RemoveAll(filepath.Dir(file)); err == nil {
		err = rerr
	}
	if tok := strings.TrimSpace(string(raw)); err == nil && !agentkey.Valid(tok) {
		err = errors.New("there is no key in the file")
	}
	return strings.TrimSpace(string(raw)), err
}

// sandboxKeyFlags are "sandbox --key <file> --user <uid>", with which root starts the agent.
type sandboxKeyFlags struct {
	file string
	uid  int
}

func (k *sandboxKeyFlags) register(fs *flag.FlagSet) {
	fs.StringVar(&k.file, "key", "", "File with the node token, only with --user (made by "+agentkey.Command+")")
	fs.IntVar(&k.uid, "user", 0, "User id the agent becomes after it has read its key")
}

// take turns root's process with the key into the hidden agent of the sandbox user. Without --key it does nothing.
func (k sandboxKeyFlags) take() (token string, err error) {
	if k.file == "" {
		return "", nil
	}
	if k.uid <= 0 {
		return "", errors.New("--key needs --user")
	}
	if err := hideProcess(); err != nil { // before the key is in memory
		return "", fmt.Errorf("hide this process: %w", err)
	}
	if token, err = takeSandboxKey(k.file); err != nil {
		return "", fmt.Errorf("read the key: %w", err)
	}
	if err := becomeUser(k.uid); err != nil {
		return "", fmt.Errorf("become user %d: %w", k.uid, err)
	}
	return token, nil
}
