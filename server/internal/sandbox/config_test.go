package sandbox_test

import (
	"testing"

	"github.com/SnowingFox/ton618/server/internal/sandbox"
	"github.com/SnowingFox/ton618/server/internal/sandbox/providers/fake"
)

func TestLoadConfigDesktopAndSizes(t *testing.T) {
	envMap := map[string]string{
		"TON618_E2B_TEMPLATE":       "ubuntu-24-04",
		"TON618_E2B_DESKTOP":        "true",
		"TON618_E2B_DESKTOP_PORT":   "6081",
		"TON618_CLOUD_HOSTNAME":     "DevBox-1",
		"TON618_CLOUD_SIZES":        `[{"id":" medium ","label":" Medium ","vcpu":2,"memoryMb":4096,"diskMb":20480,"template":" ubuntu-24-04 "},{"id":"large","label":"Large","vcpu":4,"memoryMb":8192,"diskMb":40960}]`,
		"TON618_CLOUD_DEFAULT_SIZE": "medium",
	}
	cfg, err := sandbox.LoadConfig(func(k string) string { return envMap[k] })
	if err != nil {
		t.Fatalf("LoadConfig: %v", err)
	}
	if cfg.Template != "ubuntu-24-04" || cfg.Hostname != "devbox-1" || cfg.EnvE2B.Desktop != "true" || cfg.EnvE2B.DesktopPort != 6081 {
		t.Fatalf("template/desktop config: hostname=%q %+v", cfg.Hostname, cfg.EnvE2B)
	}
	if cfg.DefaultSize != "medium" || len(cfg.Sizes) != 2 || cfg.Sizes[0].ID != "medium" || cfg.Sizes[0].Label != "Medium" || cfg.Sizes[0].Template != "ubuntu-24-04" {
		t.Fatalf("sizes: %+v (default=%q)", cfg.Sizes, cfg.DefaultSize)
	}

	// Defaults when env is empty.
	def, err := sandbox.LoadConfig(func(string) string { return "" })
	if err != nil {
		t.Fatalf("default LoadConfig: %v", err)
	}
	if def.Template != "ton618-agent" || def.Hostname != sandbox.DefaultSandboxHostname || def.EnvE2B.Desktop != "auto" || def.EnvE2B.DesktopPort != 0 {
		t.Fatalf("default template/desktop: template=%q hostname=%q desktop=%q port=%d", def.Template, def.Hostname, def.EnvE2B.Desktop, def.EnvE2B.DesktopPort)
	}

	// Independent validation errors: each invalid setting must fail on its own.
	for name, envCase := range map[string]map[string]string{
		"invalid desktop mode":       {"TON618_E2B_DESKTOP": "always"},
		"desktop port too high":      {"TON618_E2B_DESKTOP_PORT": "70000"},
		"desktop port zero":          {"TON618_E2B_DESKTOP_PORT": "0"},
		"desktop port non-number":    {"TON618_E2B_DESKTOP_PORT": "abc"},
		"desktop port reserved envd": {"TON618_E2B_DESKTOP_PORT": "49983"},
		"negative diskMb":            {"TON618_CLOUD_SIZES": `[{"id":"x","vcpu":2,"memoryMb":2048,"diskMb":-1}]`},
		"invalid hostname dot":       {"TON618_CLOUD_HOSTNAME": "bad.host"},
		"invalid hostname dash":      {"TON618_CLOUD_HOSTNAME": "-cloud"},
	} {
		cfgErr, err := sandbox.LoadConfig(func(k string) string { return envCase[k] })
		if err == nil {
			t.Fatalf("%s: expected LoadConfig validation error", name)
		}
		if cfgErr.EnvE2B.DesktopPort == sandbox.EnvdPort {
			t.Fatalf("%s: reserved envd port %d must not be stored", name, sandbox.EnvdPort)
		}
	}
}

func TestFakeDriverCapabilitiesDefaultsAndOverrides(t *testing.T) {
	def := fake.New(fake.Options{Record: true})
	defer def.Close()
	c := def.Capabilities()
	if c.PTY || c.Desktop || c.Ports || c.DesktopPort != 0 {
		t.Fatalf("fake default interactive caps must be false: %+v", c)
	}

	custom := fake.New(fake.Options{Record: true, PTY: true, Desktop: true, Ports: true, Template: "ubuntu-24-04", OS: "ubuntu-24.04"})
	defer custom.Close()
	c2 := custom.Capabilities()
	if !c2.PTY || !c2.Desktop || !c2.Ports || c2.DesktopPort != sandbox.DefaultDesktopPort || c2.Template != "ubuntu-24-04" || c2.OS != "ubuntu-24.04" {
		t.Fatalf("fake overridden caps: %+v", c2)
	}
}
