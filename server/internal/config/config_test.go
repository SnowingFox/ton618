package config_test

import (
	"testing"

	"github.com/SnowingFox/ton618/server/internal/config"
)

func TestResolveMachineAddr(t *testing.T) {
	for _, tc := range []struct{ raw, main, want string }{
		{"", "127.0.0.1:8618", "127.0.0.1:8628"},
		{"", "0.0.0.0:9000", "0.0.0.0:9010"},
		{"", "[::1]:8618", "[::1]:8628"},
		{"", "garbage", "127.0.0.1:8628"},
		{"127.0.0.1:8671", "127.0.0.1:8661", "127.0.0.1:8671"},
		{"off", "127.0.0.1:8618", ""},
		{" OFF ", "127.0.0.1:8618", ""},
		{"none", "127.0.0.1:8618", ""},
		{"false", "127.0.0.1:8618", ""},
	} {
		if got := config.ResolveMachineAddr(tc.raw, tc.main); got != tc.want {
			t.Fatalf("ResolveMachineAddr(%q, %q) = %q, want %q", tc.raw, tc.main, got, tc.want)
		}
	}
}

func TestMachineURLs(t *testing.T) {
	for _, tc := range []struct {
		name          string
		cfg           config.Config
		wantHTTP, wsU string
	}{
		{"machine listener on loopback", config.Config{Addr: "127.0.0.1:8618", MachineAddr: "127.0.0.1:8628"},
			"http://host.docker.internal:8628", "ws://host.docker.internal:8628/ws/nodes"},
		{"wildcard bind", config.Config{Addr: "0.0.0.0:8618", MachineAddr: "0.0.0.0:8628"},
			"http://host.docker.internal:8628", "ws://host.docker.internal:8628/ws/nodes"},
		{"localhost", config.Config{Addr: "localhost:8618", MachineAddr: "localhost:8628"},
			"http://host.docker.internal:8628", "ws://host.docker.internal:8628/ws/nodes"},
		{"explicit LAN address kept", config.Config{Addr: "127.0.0.1:8618", MachineAddr: "10.0.0.5:8628"},
			"http://10.0.0.5:8628", "ws://10.0.0.5:8628/ws/nodes"},
		{"listener off falls back to main", config.Config{Addr: "127.0.0.1:8618"},
			"http://host.docker.internal:8618", "ws://host.docker.internal:8618/ws/nodes"},
		{"public URL wins (remote/cloudflare machines)", config.Config{Addr: "127.0.0.1:8618", MachineAddr: "127.0.0.1:8628", PublicURL: "https://ton.example.com/"},
			"https://ton.example.com", "wss://ton.example.com/ws/nodes"},
	} {
		if got := tc.cfg.MachineBaseURL(); got != tc.wantHTTP {
			t.Fatalf("%s: MachineBaseURL = %q, want %q", tc.name, got, tc.wantHTTP)
		}
		if got := tc.cfg.MachineWSURL(); got != tc.wsU {
			t.Fatalf("%s: MachineWSURL = %q, want %q", tc.name, got, tc.wsU)
		}
	}
	cfg := config.Config{Addr: "127.0.0.1:8618", MachineAddr: "127.0.0.1:8628"}
	cfg.Machines.ServerWSURL = "ws://custom:1/ws/nodes"
	if got := cfg.MachineWSURL(); got != "ws://custom:1/ws/nodes" {
		t.Fatalf("TON618_MACHINE_SERVER_WS override: %q", got)
	}
}

func TestLoadMachineAddr(t *testing.T) {
	t.Setenv("TON618_ADDR", "127.0.0.1:8661")
	t.Setenv("TON618_MACHINE_ADDR", "")
	if got := config.Load().MachineAddr; got != "127.0.0.1:8671" {
		t.Fatalf("default: %q", got)
	}
	t.Setenv("TON618_MACHINE_ADDR", "off")
	if got := config.Load().MachineAddr; got != "" {
		t.Fatalf("off: %q", got)
	}
}
