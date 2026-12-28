package main

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"log"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/SnowingFox/ton618/server/internal/api"
	"github.com/SnowingFox/ton618/server/internal/auth"
	"github.com/SnowingFox/ton618/server/internal/billing"
	"github.com/SnowingFox/ton618/server/internal/config"
	"github.com/SnowingFox/ton618/server/internal/db"
	"github.com/SnowingFox/ton618/server/internal/errkind"
	"github.com/SnowingFox/ton618/server/internal/netguard"
	"github.com/SnowingFox/ton618/server/internal/node"
	"github.com/SnowingFox/ton618/server/internal/protocol"
	"github.com/SnowingFox/ton618/server/internal/sandbox"
	"github.com/SnowingFox/ton618/server/internal/sandbox/providers/agent37"
	"github.com/SnowingFox/ton618/server/internal/sandbox/providers/e2b"
	"github.com/SnowingFox/ton618/server/internal/sandbox/providers/fake"
	"github.com/SnowingFox/ton618/server/internal/sandbox/providers/open"
	"github.com/SnowingFox/ton618/server/internal/savedwork"
	"github.com/SnowingFox/ton618/server/internal/savestore"
	"github.com/SnowingFox/ton618/server/internal/selfupdate"
)

// Cloud = sandboxes (TON-203, docs/cloud/CONTRACT.md). Off unless TON618_CLOUD_PROVIDER (or the
// E2B_* env, or an operator-added service) configures a provider.

// cloudNodes reports whether a sandbox's daemon is connected and closes it when the sandbox ends.
type cloudNodes struct{ hub *node.NodeHub }

func (n cloudNodes) Connected(nodeID string) bool {
	if n.hub == nil {
		return false
	}
	_, ok := n.hub.GetNode(nodeID)
	return ok
}

// AgentVersion implements sandbox.AgentVersions.
func (n cloudNodes) AgentVersion(nodeID string) string {
	if n.hub == nil {
		return ""
	}
	rt, ok := n.hub.GetNode(nodeID)
	if !ok {
		return ""
	}
	return rt.Info().Version
}

func (n cloudNodes) Disconnect(nodeID string) {
	if n.hub != nil {
		n.hub.Disconnect(nodeID)
	}
}

func (n cloudNodes) Drop(nodeID, reason string) {
	if n.hub != nil {
		n.hub.Drop(nodeID, reason)
	}
}

// cloudDriverFactories builds drivers for service rows.
func cloudDriverFactories(cfg sandbox.Config, fakeRoot, scope string, privateOK bool) map[sandbox.ProviderID]sandbox.DriverFactory {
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
				MemorySnapshots: c.MemorySnapshots, Desktop: firstNonEmptyStr(c.Desktop, cfg.EnvE2B.Desktop), DesktopPort: c.DesktopPort, CAPEM: c.CAPEM,
				Template: firstNonEmptyStr(c.Template, cfg.Template), UserAgent: "ton618/" + api.ServerVersion}
			if row.Source == "env" {
				ec.CAFile = cfg.EnvE2B.CAFile
			}
			d, err := e2b.New(ec)
			if err != nil {
				return nil, err
			}
			return d, nil
		},
		sandbox.ProviderOpen: func(row db.CloudServiceRow) (sandbox.Driver, error) {
			var c protocol.CloudServiceOpenConfig
			if err := json.Unmarshal(row.Config, &c); err != nil {
				return nil, fmt.Errorf("service config: %w", err)
			}
			address, err := checkProviderURL(c.URL, privateOK)
			if err != nil {
				return nil, err
			}
			oc := open.Config{URL: address, APIKey: row.APIKey, Image: c.Image, UserAgent: "ton618/" + api.ServerVersion}
			if !privateOK {
				oc.Transport = netguard.NewTransport()
			}
			return open.New(oc)
		},
		sandbox.ProviderAgent37: func(row db.CloudServiceRow) (sandbox.Driver, error) {
			a := cfg.EnvAgent37
			return agent37.New(agent37.Config{APIKey: a.APIKey, APIURL: a.APIURL, ExecURL: a.ExecURL, Template: a.Template,
				UserAgent: "ton618/" + api.ServerVersion, Logf: log.Printf, Scope: scope, KeyChanged: sandbox.Agent37KeyChanged(row, a.APIKey)})
		},
		sandbox.ProviderFake: func(db.CloudServiceRow) (sandbox.Driver, error) {
			desktopOn := isEnvTruthy(os.Getenv("TON618_FAKE_SANDBOX_DESKTOP"))
			return fake.New(fake.Options{
				Root:    fakeRoot,
				Path:    strings.TrimSpace(os.Getenv("TON618_FAKE_SANDBOX_PATH")),
				Desktop: desktopOn,
				Ports:   desktopOn,
			}), nil
		},
	}
}

// checkProviderURL checks the address of a provider with the open protocol. The key and the agent's token go there, so it needs
// https and a public address, unless this server may use its own network (netguard checks the address at every connection).
func checkProviderURL(raw string, privateOK bool) (string, error) {
	address, err := open.ParseURL(raw)
	if err == nil && !privateOK && !strings.HasPrefix(address, "https://") {
		err = fmt.Errorf("the provider's address must begin with https:// (%s=true allows http and private addresses)", privateProvidersEnv)
	}
	return address, err
}

// privateProvidersEnv lets providers with the open protocol be in the server's own network.
const privateProvidersEnv = "TON618_CLOUD_PRIVATE_PROVIDERS"

func firstNonEmptyStr(v ...string) string {
	for _, s := range v {
		if strings.TrimSpace(s) != "" {
			return strings.TrimSpace(s)
		}
	}
	return ""
}

func isEnvTruthy(s string) bool {
	switch strings.ToLower(strings.TrimSpace(s)) {
	case "1", "true", "yes", "on":
		return true
	}
	return false
}

// newCloudService builds the sandbox service from config, or nil when Cloud can't run here.
// The fake provider runs agents as child processes of this server: only in local auth mode
// without a public URL (a developer's own computer).
func newCloudService(cfg config.Config, store *db.DB, authSvc *auth.Service, hub *node.NodeHub, ledger *billing.Ledger, logger *log.Logger, serverBaseURL string) (*sandbox.Service, *savestore.Keeper) {
	sc, err := sandbox.LoadConfig(os.Getenv)
	if err != nil {
		logger.Printf("cloud: %v", err)
	}
	if sc.Provider == "off" {
		return nil, nil
	}
	base := cfg.CloudBaseURL()
	daemonCmd := []string{"ton618-daemon", "sandbox"}
	noPrepare := false
	if sc.Provider == string(sandbox.ProviderFake) {
		if cfg.AuthMode == "jwt" || strings.TrimSpace(cfg.PublicURL) != "" {
			logger.Printf("cloud: the fake provider runs agents on this server's own host; refused (jwt mode or a public URL). Use e2b.")
			return nil, nil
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
	privateOK := isEnvTruthy(os.Getenv(privateProvidersEnv))
	svc := sandbox.New(sandbox.Options{
		Store:            store,
		Config:           sc,
		Factories:        cloudDriverFactories(sc, filepath.Join(home, ".ton618", "fake-sandboxes"), scope, privateOK),
		CheckProviderURL: func(raw string) (string, error) { return checkProviderURL(raw, privateOK) },
		Billing:          billing.NewCloudBilling(ledger),
		Tokens:           authSvc,
		Nodes:            cloudNodes{hub: hub},
		Scope:            scope,
		// Sandboxes reach the server at TON618_CLOUD_SERVER_URL (default the public URL).
		ServerWSURL:   config.WSURLFor(base),
		ServerBaseURL: base,
		PublicURLMissing: func(provider string) bool {
			return provider != string(sandbox.ProviderFake) && base == ""
		},
		Logger:        logger,
		DaemonCommand: daemonCmd,
		NoPrepare:     noPrepare,
		AgentBinary:   hostedAgentBinary(cfg),
		AgentPinned:   cfg.CloudAgentDir != "",
		AgentVersion: func() string {
			rel, _ := selfupdate.FromDir(cfg.CloudAgentDir, "", "linux", "amd64")
			return rel.Version
		},
	})
	saves, err := newCloudSaves(cfg, sc, store)
	switch {
	case err != nil:
		logger.Printf("cloud: no copies of disks: %v", err)
	case saves == nil && sc.Copies:
		logger.Printf("cloud: TON618_CLOUD_COPIES is on, but TON618_CLOUD_SAVES_DIR names no folder for them: no copies")
	case saves != nil:
		svc.SetCopySweep(saves.Sweep) // also when no new ones are made: the old ones have their date
	}
	if saves != nil && sc.Copies {
		svc.SetDiskCopier(savestore.Copier{Keeper: saves, Agent: hub.CloudSyncCall})
	}
	if ledger != nil {
		ledger.SetCloudFree(int64(sc.Person.FreeMinutes))
	}
	ctx, cancel := context.WithTimeout(context.Background(), 15e9)
	defer cancel()
	if err := svc.LoadServices(ctx); err != nil {
		logger.Printf("cloud: load services: %s", errkind.Of(err))
	}
	if !svc.Enabled() {
		if sc.Provider != "" {
			logger.Printf("cloud: provider %q configured but no usable service (check its API key)", sc.Provider)
		}
		// Operators may still add services from the admin page: keep the service (it reports off).
	}
	if base == "" && sc.Provider != string(sandbox.ProviderFake) && svc.Enabled() {
		logger.Printf("cloud: no TON618_CLOUD_SERVER_URL or TON618_PUBLIC_URL: sandboxes can't reach this server; Cloud reports unavailable")
	}
	return svc, saves
}

func fileExists(p string) bool {
	st, err := os.Stat(p)
	return err == nil && !st.IsDir()
}

// hostedAgentBinary reads the linux agent this server has for sandboxes (TON618_CLOUD_AGENT_DIR, else
// TON618_DOWNLOADS_DIR/daemon, the files /api/daemon/release offers), checked against its checksums file.
func hostedAgentBinary(cfg config.Config) func(arch string) ([]byte, error) {
	ddir := cfg.SandboxAgentDir()
	if ddir == "" {
		return nil
	}
	return func(arch string) ([]byte, error) {
		rel, ok := selfupdate.FromDir(ddir, "", "linux", arch)
		if !ok || rel.AssetName == "" {
			return nil, fmt.Errorf("no hosted linux/%s agent", arch)
		}
		b, err := os.ReadFile(filepath.Join(ddir, rel.AssetName))
		if err != nil {
			return nil, err
		}
		if rel.SHA256 != "" {
			sum := sha256.Sum256(b)
			if hex.EncodeToString(sum[:]) != strings.ToLower(rel.SHA256) {
				return nil, fmt.Errorf("hosted agent %s fails its checksum", rel.AssetName)
			}
		}
		return b, nil
	}
}

// startCloudEventRetention periodically empties old cloud_sandbox_events.data payloads in bounded
// batches when Cloud itself is disabled so historical event rows still obey retention (TON-304).
func startCloudEventRetention(ctx context.Context, store *db.DB, logger *log.Logger) {
	if store == nil {
		return
	}
	sc, _ := sandbox.LoadConfig(os.Getenv)
	retain := sc.EventDataRetains
	if retain <= 0 {
		return
	}
	go func() {
		sweep := func() {
			sweepCtx, cancel := context.WithTimeout(ctx, 2*time.Minute)
			defer cancel()
			_, err := store.WithCloudReconcileLock(sweepCtx, func(lctx context.Context) {
				cutoff := time.Now().UTC().Add(-retain)
				var total int64
				for i := 0; i < 5; i++ {
					if lctx.Err() != nil {
						break
					}
					n, perr := store.PruneCloudSandboxEventDataBatch(lctx, cutoff, db.DefaultCloudEventPruneBatch)
					total += n
					if perr != nil {
						logger.Printf("cloud: prune sandbox event data: %s", errkind.Of(perr))
						break
					}
					if n < db.DefaultCloudEventPruneBatch {
						break
					}
				}
				if total > 0 {
					logger.Printf("cloud: pruned event data on %d sandbox event(s) older than %s", total, cutoff.Format(time.RFC3339))
				}
			})
			if err != nil && ctx.Err() == nil {
				logger.Printf("cloud: event retention lock: %s", errkind.Of(err))
			}
		}
		initial := time.NewTimer(2 * time.Minute)
		defer initial.Stop()
		select {
		case <-ctx.Done():
			return
		case <-initial.C:
			sweep()
		}
		ticker := time.NewTicker(time.Hour)
		defer ticker.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case <-ticker.C:
				sweep()
			}
		}
	}()
}

// saveTakes is how long one save may take, with its way to this server and its check.
const saveTakes = 15 * time.Minute

// newCloudSaves returns what keeps the checked saves of sandboxes, or nil when this server has no folder for them. The
// folder must not be the one for attachments, or inside it: the backup and the storage sweep would take it for theirs.
func newCloudSaves(cfg config.Config, sc sandbox.Config, store *db.DB) (*savestore.Keeper, error) {
	if sc.SavesDir == "" || store == nil {
		return nil, nil
	}
	dir, err := filepath.Abs(config.ExpandHome(sc.SavesDir))
	if err != nil {
		return nil, err
	}
	if cfg.BlobDir != "" {
		blobs, err := filepath.Abs(config.ExpandHome(cfg.BlobDir))
		if err != nil {
			return nil, err
		}
		if in, err := filepath.Rel(blobs, dir); err != nil || in == "." || !strings.HasPrefix(in, "..") {
			return nil, fmt.Errorf("TON618_CLOUD_SAVES_DIR must not be in the folder for attachments")
		}
	}
	const mb = 1 << 20
	files := savestore.Files{Dir: dir, MinFree: int64(sc.SavesMinFreeMB) * mb}
	limit := savedwork.Limits{Bytes: int64(sc.SaveMaxMB) * mb, FileBytes: int64(min(sc.SaveFileMaxMB, sc.SaveMaxMB)) * mb}
	return savestore.NewKeeper(store, files, limit, int64(sc.SavesMaxMB)*mb, saveTakes), nil
}
