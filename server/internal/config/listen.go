package config

import (
	"encoding/json"
	"fmt"
	"net"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
)

var publishedMachineAddr atomic.Value // string

// PublishMachineAddr records the address the machine listener is bound to; MachineBaseURL and
// MachineWSURL use it when Config.MachineAddr has port 0 (a copy of the config taken before
// the bind still resolves the real port).
func PublishMachineAddr(addr string) { publishedMachineAddr.Store(strings.TrimSpace(addr)) }

// PublishedMachineAddr is the address PublishMachineAddr recorded ("" before the bind).
func PublishedMachineAddr() string {
	v, _ := publishedMachineAddr.Load().(string)
	return v
}

// ListenMachine binds the machine listener at addr. With port 0 it first tries the address it
// remembered for mainAddr in stateFile (machines created earlier keep that URL in their
// environment, so a restart must not move it), else takes an ephemeral port, and remembers
// the result. It returns the listener and the address to publish (addr's host, the bound
// port).
func ListenMachine(addr, mainAddr, stateFile string) (net.Listener, string, error) {
	host, port, err := net.SplitHostPort(strings.TrimSpace(addr))
	if err != nil {
		return nil, "", fmt.Errorf("machine listener address %q: %w", addr, err)
	}
	if port != "0" {
		ln, err := net.Listen("tcp", addr)
		if err != nil {
			return nil, "", err
		}
		return ln, addr, nil
	}
	remembered := readMachineAddrs(stateFile)
	if prev := remembered[mainAddr]; prev != "" {
		if h, _, err := net.SplitHostPort(prev); err == nil && h == host {
			if ln, err := net.Listen("tcp", prev); err == nil {
				return ln, prev, nil
			}
		}
	}
	ln, err := net.Listen("tcp", addr)
	if err != nil {
		return nil, "", err
	}
	bound := net.JoinHostPort(host, fmt.Sprint(ln.Addr().(*net.TCPAddr).Port))
	if stateFile != "" {
		remembered[mainAddr] = bound
		if err := writeMachineAddrs(stateFile, remembered); err != nil {
			_ = ln.Close()
			return nil, "", fmt.Errorf("remember machine listener address: %w", err)
		}
	}
	return ln, bound, nil
}

func readMachineAddrs(path string) map[string]string {
	out := map[string]string{}
	if path == "" {
		return out
	}
	if raw, err := os.ReadFile(path); err == nil {
		_ = json.Unmarshal(raw, &out)
	}
	return out
}

func writeMachineAddrs(path string, m map[string]string) error {
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return err
	}
	raw, _ := json.MarshalIndent(m, "", "  ")
	tmp := path + ".tmp"
	if err := os.WriteFile(tmp, raw, 0o600); err != nil {
		return err
	}
	return os.Rename(tmp, path)
}
