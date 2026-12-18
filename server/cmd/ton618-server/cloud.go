package main

import (
	"context"
	"encoding/json"
	"fmt"
	"log"
	"os"
	"path/filepath"
	"strings"

	"github.com/SnowingFox/ton618/server/internal/api"
	"github.com/SnowingFox/ton618/server/internal/auth"
	"github.com/SnowingFox/ton618/server/internal/billing"
	"github.com/SnowingFox/ton618/server/internal/config"
	"github.com/SnowingFox/ton618/server/internal/db"
	"github.com/SnowingFox/ton618/server/internal/node"
	"github.com/SnowingFox/ton618/server/internal/protocol"
	"github.com/SnowingFox/ton618/server/internal/sandbox"
	"github.com/SnowingFox/ton618/server/internal/sandbox/providers/e2b"
	"github.com/SnowingFox/ton618/server/internal/sandbox/providers/fake"
)

// Cloud = sandboxes (TON-203, docs/cloud/CONTRACT.md). Off unless TON618_CLOUD_PROVIDER (or the
// E2B_* env, or an operator-added service) configures a provider.

// cloudNodes reports whether a sandbox's daemon is connected.
type cloudNodes struct{ hub *node.NodeHub }

func (n cloudNodes) Connected(nodeID string) bool {
	if n.hub == nil {
		return false
	}
	_, ok := n.hub.GetNode(nodeID)
	return ok
}

// cloudDriverFactories builds drivers for service rows.
func cloudDriverFactories(cfg sandbox.Config, fakeRoot string) map[sandbox.ProviderID]sandbox.DriverFactory {
	return map[sandbox.ProviderID]sandbox.DriverFactory{
		sandbox.ProviderE2B: func(row db.CloudServiceRow) (sandbox.Driver, error) {
			var c protocol.CloudServiceE2BConfig
			if len(row.Config) > 0 {
				if err := json.Unmarshal(row.Config, &c); err != nil {
					return nil, fmt.Errorf("service config: %w", err)
				}
			}
			if strings.TrimSpace(row.APIKey) == "" {
				return nil, fmt.Errorf("no API key")
			}
			ec := e2b.Config{APIKey: row.APIKey, APIURL: c.APIURL, SandboxURL: c.SandboxURL, Domain: c.Domain,
				MemorySnapshots: c.MemorySnapshots, CAPEM: c.CAPEM, Template: firstNonEmptyStr(c.Template, cfg.Template),
				UserAgent: "ton618/" + api.ServerVersion}
			if row.Source == "env" {
				ec.CAFile = cfg.EnvE2B.CAFile
			}
			return e2b.New(ec)
		},
		sandbox.ProviderFake: func(db.CloudServiceRow) (sandbox.Driver, error) {
			return fake.New(fake.Options{Root: fakeRoot}), nil
		},
	}
}

func firstNonEmptyStr(v ...string) string {
	for _, s := range v {
		if strings.TrimSpace(s) != "" {
			return strings.TrimSpace(s)
		}
	}
	return ""
}

// newCloudService builds the sandbox service from config, or nil when Cloud can't run here.
// The fake provider runs agents as child processes of this server: only in local auth mode
// without a public URL (a developer's own computer).
func newCloudService(cfg config.Config, store *db.DB, authSvc *auth.Service, hub *node.NodeHub, ledger *billing.Ledger, logger *log.Logger, serverBaseURL string) *sandbox.Service {
	sc, err := sandbox.LoadConfig(os.Getenv)
	if err != nil {
		logger.Printf("cloud: %v", err)
	}
	if sc.Provider == "off" {
		return nil
	}
	base := cfg.CloudBaseURL()
	daemonCmd := []string{"ton618-daemon", "sandbox"}
	noPrepare := false
	if sc.Provider == string(sandbox.ProviderFake) {
		if cfg.AuthMode == "jwt" || strings.TrimSpace(cfg.PublicURL) != "" {
			logger.Printf("cloud: the fake provider runs agents on this server's own host; refused (jwt mode or a public URL). Use e2b.")
			return nil
		}
		if base == "" {
			base = serverBaseURL
		}
		// The local fake runs the daemon built next to this server.
		if exe, err := os.Executable(); err == nil {
			if d := filepath.Join(filepath.Dir(exe), "ton618-daemon"); fileExists(d) {
				daemonCmd = []string{d, "sandbox"}
			}
		}
		noPrepare = true
	}
	home, _ := os.UserHomeDir()
	scope := "ton618-" + firstNonEmptyStr(os.Getenv("TON618_CLOUD_SCOPE"), config.DatabaseName(cfg.DatabaseURL))
	svc := sandbox.New(sandbox.Options{
		Store:     store,
		Config:    sc,
		Factories: cloudDriverFactories(sc, filepath.Join(home, ".ton618", "fake-sandboxes")),
		Billing:   billing.NewCloudBilling(ledger),
		Tokens:    authSvc,
		Nodes:     cloudNodes{hub: hub},
		Scope:     scope,
		// Sandboxes reach the server at TON618_CLOUD_SERVER_URL (default the public URL).
		ServerWSURL:   config.WSURLFor(base),
		ServerBaseURL: base,
		PublicURLMissing: func(provider string) bool {
			return provider != string(sandbox.ProviderFake) && base == ""
		},
		Logger:        logger,
		DaemonCommand: daemonCmd,
		NoPrepare:     noPrepare,
	})
	ctx, cancel := context.WithTimeout(context.Background(), 15e9)
	defer cancel()
	if err := svc.LoadServices(ctx); err != nil {
		logger.Printf("cloud: load services: %v", err)
	}
	if !svc.Enabled() {
		if sc.Provider != "" {
			logger.Printf("cloud: provider %q configured but no usable service (check E2B_API_KEY)", sc.Provider)
		}
		// Operators may still add services from the admin page: keep the service (it reports off).
	}
	if base == "" && sc.Provider != string(sandbox.ProviderFake) && svc.Enabled() {
		logger.Printf("cloud: no TON618_CLOUD_SERVER_URL or TON618_PUBLIC_URL: sandboxes can't reach this server; Cloud reports unavailable")
	}
	return svc
}

func fileExists(p string) bool {
	st, err := os.Stat(p)
	return err == nil && !st.IsDir()
}
