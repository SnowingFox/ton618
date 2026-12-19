package hotreload

import (
	"net"
	"time"

	"github.com/SnowingFox/ton618/server/internal/handoff"
)

// The listener handoff itself lives in internal/handoff (stdlib only, shared with
// galaxia-gateway, TON-145). These names keep the server's existing call sites.

const (
	EnvInheritedListenerFD        = handoff.EnvInheritedListenerFD
	EnvInheritedMachineListenerFD = handoff.EnvInheritedMachineListenerFD
	EnvInheritedMachineAddr       = handoff.EnvInheritedMachineAddr
	EnvReadyFD                    = handoff.EnvReadyFD
	EnvReloadBin                  = handoff.EnvReloadBin
	EnvHotReloadDir               = handoff.EnvHotReloadDir
)

// ReloadResult summarizes a completed hot-reload handoff.
type ReloadResult = handoff.ReloadResult

// Child is a spawned server generation (see handoff.Child).
type Child = handoff.Child

func DirFor(addr, dbURL string) string          { return handoff.DirFor(addr, dbURL) }
func PeerSocketPath(dir string, pid int) string { return handoff.PeerSocketPath(dir, pid) }
func ActivePIDPath(dir string) string           { return handoff.ActivePIDPath(dir) }
func EnsureDir(dir string) error                { return handoff.EnsureDir(dir) }
func WriteActivePID(dir string, pid int) error  { return handoff.WriteActivePID(dir, pid) }
func ResolveExecutable() string                 { return handoff.ResolveExecutable() }
func SignalReady()                              { handoff.SignalReady() }

func AcquireListener(addr string) (net.Listener, bool, error) { return handoff.AcquireListener(addr) }

func AcquireMachineListener() (net.Listener, string, bool, error) {
	return handoff.AcquireMachineListener()
}

func SpawnAndHandoff(execPath string, args []string, ln net.Listener, extraEnv map[string]string, readyTimeout time.Duration) (int, error) {
	return handoff.SpawnAndHandoff(execPath, args, ln, extraEnv, readyTimeout)
}

func SpawnAndHandoffWithMachine(execPath string, args []string, ln, machineLn net.Listener, machineAddr string, extraEnv map[string]string, readyTimeout time.Duration) (int, error) {
	return handoff.SpawnAndHandoffWithMachine(execPath, args, ln, machineLn, machineAddr, extraEnv, readyTimeout)
}

func SpawnChild(execPath string, args []string, ln, machineLn net.Listener, machineAddr string, extraEnv map[string]string, readyTimeout time.Duration) (*Child, error) {
	return handoff.SpawnChild(execPath, args, ln, machineLn, machineAddr, extraEnv, readyTimeout)
}
