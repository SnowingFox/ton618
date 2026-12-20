package main

import (
	"context"
	"flag"
	"log"
	"net"
	"net/http"
	"os"
	"os/signal"
	"strings"
	"syscall"
	"time"
)

// envdVersion is reported to SDKs. It matches the vendored envd built into template images.
var envdVersion = "0.14.0"

// reap enforces timeouts and retention without any client call.
func (m *Manager) reap(ctx context.Context) {
	now := time.Now()
	type job struct {
		id    string
		pause bool
		why   string
	}
	var jobs []job
	m.store.mu.Lock()
	for id, s := range m.store.data.Sandboxes {
		switch s.State {
		case "running":
			if now.After(s.EndAt) {
				jobs = append(jobs, job{id, s.AutoPause, "timeout"})
			} else if now.Sub(s.StartedAt) > m.cfg.MaxInstanceLength {
				jobs = append(jobs, job{id, s.AutoPause, "max_instance_length"})
			}
		case "paused":
			ret := m.cfg.DefaultPausedRetention
			if s.Retention > 0 {
				ret = time.Duration(s.Retention) * time.Second
				if m.cfg.MaxPausedRetention > 0 && ret > m.cfg.MaxPausedRetention {
					ret = m.cfg.MaxPausedRetention
				}
			}
			if ret > 0 && now.Sub(s.PausedAt) > ret {
				jobs = append(jobs, job{id, false, "paused_retention"})
			}
		}
	}
	m.store.mu.Unlock()
	for _, j := range jobs {
		if j.pause {
			if aerr := m.Pause(ctx, j.id); aerr == nil {
				log.Printf("sandbox=%s auto-paused reason=%s", j.id, j.why)
				continue
			} else {
				log.Printf("sandbox=%s auto-pause failed (%s); killing", j.id, aerr.Message)
			}
		}
		_ = m.Kill(ctx, j.id, j.why)
	}
	m.enforceSnapshotCap(ctx)
	// Deferred image removals.
	m.pendingGC.Range(func(k, _ any) bool {
		m.releaseImage(ctx, k.(string))
		return true
	})
}

// reconcile matches the store with docker after a restart: containers that
// are not in the store are removed; store entries whose container is gone are
// dropped; running entries whose container stopped are restarted or paused.
func (m *Manager) reconcile(ctx context.Context) {
	cs, err := m.docker.ListContainers(ctx, labelManaged+"=1")
	if err != nil {
		log.Printf("reconcile: list containers: %v", err)
		return
	}
	byID := map[string]ContainerSummary{}
	for _, c := range cs {
		byID[c.ID] = c
	}
	m.store.mu.Lock()
	known := map[string]bool{}
	var restart []string
	for id, s := range m.store.data.Sandboxes {
		c, ok := byID[s.ContainerID]
		if !ok {
			log.Printf("reconcile: sandbox=%s has no container; dropping", id)
			delete(m.store.data.Sandboxes, id)
			m.metrics.Delete(id)
			continue
		}
		known[c.ID] = true
		if s.State == "running" && c.State != "running" {
			restart = append(restart, id)
		}
		if s.State == "paused" && c.State == "running" {
			log.Printf("reconcile: sandbox=%s is paused but its container runs; stopping", id)
			go func(cid string) { _ = m.docker.Stop(context.Background(), cid, 5) }(c.ID)
		}
	}
	_ = m.store.saveLocked()
	m.store.mu.Unlock()
	for _, c := range cs {
		if !known[c.ID] {
			log.Printf("reconcile: orphan container %s (%v); removing", c.ID[:12], c.Names)
			_ = m.docker.Remove(ctx, c.ID)
		}
	}
	for _, id := range restart {
		m.store.mu.Lock()
		s := m.store.data.Sandboxes[id]
		cp := *s
		m.store.mu.Unlock()
		if err := m.startContainer(ctx, &cp, false); err != nil {
			log.Printf("reconcile: sandbox=%s restart failed (%v); marking paused", id, err)
			_ = m.docker.Stop(ctx, cp.ContainerID, 2)
			m.store.mu.Lock()
			s.State, s.PausedAt, s.IP = "paused", time.Now().UTC(), ""
			m.metrics.Delete(id)
			_ = m.store.saveLocked()
			m.store.mu.Unlock()
			continue
		}
		m.store.mu.Lock()
		s.IP = cp.IP
		_ = m.store.saveLocked()
		m.store.mu.Unlock()
		log.Printf("reconcile: sandbox=%s restarted (filesystem kept, processes restarted)", id)
	}
	// Refresh IPs of running sandboxes (Docker may reassign on daemon restart).
	m.store.mu.Lock()
	ids := []string{}
	for id, s := range m.store.data.Sandboxes {
		if s.State == "running" {
			ids = append(ids, id)
		}
	}
	m.store.mu.Unlock()
	for _, id := range ids {
		m.store.mu.Lock()
		s := m.store.data.Sandboxes[id]
		cid := s.ContainerID
		m.store.mu.Unlock()
		ci, err := m.docker.Inspect(ctx, cid)
		if err != nil {
			continue
		}
		for _, n := range ci.NetworkSettings.Networks {
			if n.IPAddress != "" {
				m.store.mu.Lock()
				s.IP = n.IPAddress
				m.store.mu.Unlock()
			}
		}
	}
	// Snapshot images that Docker has but the store doesn't know are orphans.
	imgs, err := m.docker.ListImages(ctx, labelSnapshot)
	if err == nil {
		m.store.mu.Lock()
		have := map[string]bool{}
		for _, sn := range m.store.data.Snapshots {
			have[sn.Image] = true
		}
		for _, s := range m.store.data.Sandboxes {
			have[s.Image] = true
		}
		m.store.mu.Unlock()
		for _, im := range imgs {
			for _, t := range im.RepoTags {
				if strings.HasPrefix(t, "e2b-snap/") && !have[t] {
					log.Printf("reconcile: orphan snapshot image %s; removing", t)
					m.releaseImage(ctx, t)
				}
			}
		}
	}
	m.store.mu.Lock()
	_ = m.store.saveLocked()
	m.store.mu.Unlock()
}

func main() {
	flag.Parse()
	log.SetFlags(log.LstdFlags | log.Lmicroseconds | log.LUTC)
	cfg, err := LoadConfig()
	if err != nil {
		log.Fatalf("config: %v", err)
	}
	if v := os.Getenv("E2BD_ENVD_VERSION"); v != "" {
		envdVersion = v
	}
	d := NewDocker(cfg.DockerSock)
	store, err := OpenStore(cfg.StateDir)
	if err != nil {
		log.Fatalf("state: %v", err)
	}
	fw := NewFirewall(cfg)
	relays := parseRelays(os.Getenv("E2BD_RELAYS"))
	_, sub, _ := net.ParseCIDR(cfg.Subnet)
	prefixes := splitList(env("E2BD_RELAY_PATHS", "/ws/nodes,/api/*,/gateway/*"))
	for i := range relays {
		relays[i].Subnet = sub
		// A relay without its own "paths=" option gets the default list (the ton618 paths).
		// "paths=*" allows every path (read-only relays such as a package mirror).
		if relays[i].Prefixes == nil {
			relays[i].Prefixes = prefixes
		} else if len(relays[i].Prefixes) == 1 && relays[i].Prefixes[0] == "*" {
			relays[i].Prefixes = nil
		}
		fw.relayPorts = append(fw.relayPorts, relays[i].Port())
	}
	cr, err := parseConnectRelay(os.Getenv("E2BD_CONNECT_RELAY"), os.Getenv("E2BD_CONNECT_UPSTREAM"), os.Getenv("E2BD_CONNECT_ALLOW"))
	if err != nil {
		log.Fatalf("connect relay: %v", err)
	}
	if cr != nil {
		cr.Subnet = sub
		fw.relayPorts = append(fw.relayPorts, cr.Port())
	}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	if err := d.EnsureNetwork(ctx, cfg.Network, cfg.Subnet, cfg.Bridge); err != nil {
		log.Fatalf("network %s: %v", cfg.Network, err)
	}
	if err := d.EnsureNetwork(ctx, cfg.NetworkInternal, cfg.SubnetInternal, cfg.BridgeInternal); err != nil {
		log.Fatalf("network %s: %v", cfg.NetworkInternal, err)
	}
	if os.Getenv("E2BD_SKIP_FIREWALL") != "1" {
		if err := fw.Apply(ctx); err != nil {
			log.Fatalf("firewall: %v", err)
		}
	}
	for _, r := range relays {
		go r.Serve()
	}
	if cr != nil {
		go cr.Serve()
	}
	m := NewManager(cfg, d, store, fw)
	m.reconcile(ctx)
	go m.runMetricsSampler(ctx)

	interval := envDur("E2BD_REAP_INTERVAL", 5*time.Second)
	fwEvery := envDur("E2BD_FIREWALL_REFRESH", 60*time.Second)
	go func() {
		t := time.NewTicker(interval)
		defer t.Stop()
		lastFW := time.Now()
		for {
			select {
			case <-ctx.Done():
				return
			case <-t.C:
				m.reap(ctx)
				if os.Getenv("E2BD_SKIP_FIREWALL") != "1" && time.Since(lastFW) > fwEvery {
					if err := fw.Apply(ctx); err != nil {
						log.Printf("firewall refresh: %v", err)
					}
					lastFW = time.Now()
				}
			}
		}
	}()

	srv := &http.Server{
		Addr:              cfg.Listen,
		Handler:           NewServer(cfg, m),
		ReadHeaderTimeout: 15 * time.Second,
		IdleTimeout:       620 * time.Second,
	}
	go func() {
		c := make(chan os.Signal, 1)
		signal.Notify(c, syscall.SIGTERM, syscall.SIGINT)
		<-c
		log.Printf("shutting down (sandboxes keep running; reconciled on next start)")
		sctx, sc := context.WithTimeout(context.Background(), 10*time.Second)
		defer sc()
		_ = srv.Shutdown(sctx)
		cancel()
	}()
	c := m.Capacity()
	log.Printf("e2bd listening on %s domain=%s runtime=%s running=%d paused=%d snapshots=%d cap: %d sandboxes / %d vCPU / %d MiB",
		cfg.Listen, cfg.Domain, cfg.Runtime, c.Running, c.Paused, c.Snapshots, cfg.MaxRunning, cfg.CPUBudget, cfg.MemBudgetMB)
	if err := srv.ListenAndServe(); err != nil && err != http.ErrServerClosed {
		log.Fatalf("listen: %v", err)
	}
}
