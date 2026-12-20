package main

import (
	"encoding/json"
	"fmt"
	"os"
	"strconv"
	"strings"
	"sync"
	"time"
)

type TemplateCapabilities struct {
	PTY         bool `json:"pty"`
	Desktop     bool `json:"desktop"`
	Ports       bool `json:"ports"`
	DesktopPort int  `json:"desktopPort,omitempty"`
}

type TemplateDef struct {
	Image        string                `json:"image"`
	CPU          int                   `json:"cpuCount,omitempty"`
	MemMB        int                   `json:"memoryMB,omitempty"`
	DiskMB       int                   `json:"diskSizeMB,omitempty"`
	OS           string                `json:"os,omitempty"`
	Capabilities *TemplateCapabilities `json:"capabilities,omitempty"`
}

const defaultDesktopPort = 6080

// EffectiveCapabilities returns the template's declared capabilities, defaulting to
// PTY + Ports (envd + port proxy) and Desktop=false for templates that declare none.
func (t TemplateDef) EffectiveCapabilities() TemplateCapabilities {
	if t.Capabilities == nil {
		return TemplateCapabilities{PTY: true, Ports: true}
	}
	c := *t.Capabilities
	if c.Desktop && c.DesktopPort <= 0 {
		c.DesktopPort = defaultDesktopPort
	}
	return c
}

type Config struct {
	Listen        string
	Domain        string
	StateDir      string
	KeysFile      string
	TemplatesFile string
	DockerSock    string

	Network         string // internet-enabled sandbox network
	Subnet          string
	Bridge          string
	NetworkInternal string // no-egress network for allow_internet_access=false
	SubnetInternal  string
	BridgeInternal  string

	DefaultCPU, DefaultMemMB, DefaultDiskMB int

	// Runtime is the OCI runtime for NEW sandboxes ("runc" or "runsc"); running ones keep theirs.
	Runtime          string
	DefaultHostname  string
	MaxCPU, MaxMemMB int

	MaxRunning  int
	CPUBudget   int
	MemBudgetMB int
	MaxPaused   int

	SnapshotCapBytes  int64
	SnapshotUnusedTTL time.Duration // 0 = never expire on the service side

	DataPath   string
	MinFreePct float64

	MaxInstanceLength      time.Duration
	DefaultPausedRetention time.Duration // used when a sandbox sets none; 0 = keep forever
	MaxPausedRetention     time.Duration // upper bound; 0 = none

	Passthrough map[string]string // Host -> upstream base URL

	tmplMu    sync.Mutex
	tmplMtime time.Time
	templates map[string]TemplateDef
}

func env(k, def string) string {
	if v := strings.TrimSpace(os.Getenv(k)); v != "" {
		return v
	}
	return def
}

func envInt(k string, def int) int {
	if v := os.Getenv(k); v != "" {
		if n, err := strconv.Atoi(v); err == nil {
			return n
		}
	}
	return def
}

func envDur(k string, def time.Duration) time.Duration {
	if v := os.Getenv(k); v != "" {
		if d, err := time.ParseDuration(v); err == nil {
			return d
		}
	}
	return def
}

func envFloat(k string, def float64) float64 {
	if v := os.Getenv(k); v != "" {
		if f, err := strconv.ParseFloat(v, 64); err == nil {
			return f
		}
	}
	return def
}

func LoadConfig() (*Config, error) {
	c := &Config{
		Listen:        env("E2BD_LISTEN", ":8080"),
		Domain:        env("E2BD_DOMAIN", "localhost"),
		StateDir:      env("E2BD_STATE_DIR", "/var/lib/e2bd/state"),
		KeysFile:      env("E2BD_API_KEYS_FILE", "/etc/e2bd/api-keys"),
		TemplatesFile: env("E2BD_TEMPLATES_FILE", "/etc/e2bd/templates.json"),
		DockerSock:    env("E2BD_DOCKER_SOCK", "/var/run/docker.sock"),

		Network:         env("E2BD_NETWORK", "e2b-sandboxes"),
		Subnet:          env("E2BD_SUBNET", "172.31.0.0/16"),
		Bridge:          env("E2BD_BRIDGE", "e2b0"),
		NetworkInternal: env("E2BD_NETWORK_INTERNAL", "e2b-sandboxes-offline"),
		SubnetInternal:  env("E2BD_SUBNET_INTERNAL", "172.29.0.0/16"),
		BridgeInternal:  env("E2BD_BRIDGE_INTERNAL", "e2b1"),

		Runtime:         env("E2BD_RUNTIME", "runc"),
		DefaultHostname: env("E2BD_DEFAULT_HOSTNAME", "cloud"),
		DefaultCPU:      envInt("E2BD_DEFAULT_CPU", 4),
		DefaultMemMB:    envInt("E2BD_DEFAULT_MEMORY_MB", 8192),
		DefaultDiskMB:   envInt("E2BD_DEFAULT_DISK_MB", 40960),
		MaxCPU:          envInt("E2BD_MAX_CPU", 16),
		MaxMemMB:        envInt("E2BD_MAX_MEMORY_MB", 65536),

		MaxRunning:  envInt("E2BD_MAX_RUNNING", 32),
		CPUBudget:   envInt("E2BD_CPU_BUDGET", 64),
		MemBudgetMB: envInt("E2BD_MEMORY_BUDGET_MB", 128*1024),
		MaxPaused:   envInt("E2BD_MAX_PAUSED", 128),

		SnapshotCapBytes:  int64(envInt("E2BD_SNAPSHOT_CAP_GB", 512)) << 30,
		SnapshotUnusedTTL: envDur("E2BD_SNAPSHOT_UNUSED_TTL", 8*24*time.Hour),

		DataPath:   env("E2BD_DATA_PATH", "/var/lib/docker"),
		MinFreePct: envFloat("E2BD_MIN_FREE_PCT", 15),

		MaxInstanceLength:      envDur("E2BD_MAX_INSTANCE_LENGTH", 24*time.Hour),
		DefaultPausedRetention: envDur("E2BD_DEFAULT_PAUSED_RETENTION", 7*24*time.Hour),
		MaxPausedRetention:     envDur("E2BD_MAX_PAUSED_RETENTION", 30*24*time.Hour),

		Passthrough: map[string]string{},
	}
	// E2BD_PASSTHROUGH="host1=http://127.0.0.1:8618,host2=http://..."
	for _, kv := range strings.Split(os.Getenv("E2BD_PASSTHROUGH"), ",") {
		kv = strings.TrimSpace(kv)
		if kv == "" {
			continue
		}
		h, u, ok := strings.Cut(kv, "=")
		if !ok {
			return nil, fmt.Errorf("bad E2BD_PASSTHROUGH entry %q", kv)
		}
		c.Passthrough[strings.ToLower(strings.TrimSpace(h))] = strings.TrimSpace(u)
	}
	if _, err := c.Templates(); err != nil {
		return nil, err
	}
	return c, nil
}

// Templates returns the static template table, reloaded when the file changes.
func (c *Config) Templates() (map[string]TemplateDef, error) {
	c.tmplMu.Lock()
	defer c.tmplMu.Unlock()
	st, err := os.Stat(c.TemplatesFile)
	if err != nil {
		if c.templates != nil {
			return c.templates, nil
		}
		return nil, fmt.Errorf("templates file: %w", err)
	}
	if c.templates != nil && st.ModTime().Equal(c.tmplMtime) {
		return c.templates, nil
	}
	b, err := os.ReadFile(c.TemplatesFile)
	if err != nil {
		return nil, err
	}
	m := map[string]TemplateDef{}
	if err := json.Unmarshal(b, &m); err != nil {
		if c.templates != nil {
			return c.templates, nil
		}
		return nil, fmt.Errorf("templates file: %w", err)
	}
	c.templates, c.tmplMtime = m, st.ModTime()
	return m, nil
}
