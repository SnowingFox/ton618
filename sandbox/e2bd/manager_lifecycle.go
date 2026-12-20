package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"net/http"
	"sort"
	"strings"
	"time"
)

type NewSandboxReq struct {
	TemplateID      string                  `json:"templateID"`
	Hostname        string                  `json:"hostname,omitempty"`
	Timeout         *int                    `json:"timeout"`
	CPUCount        *int                    `json:"cpuCount"`
	MemoryMB        *int                    `json:"memoryMB"`
	AutoPause       *bool                   `json:"autoPause"`
	AutoPauseMemory *bool                   `json:"autoPauseMemory"`
	AutoResume      *struct{ Enabled bool } `json:"autoResume"`
	PausedRetention *int64                  `json:"pausedRetentionSeconds"`
	AllowInternet   *bool                   `json:"allow_internet_access"`
	Network         *struct {
		AllowPublicTraffic *bool `json:"allowPublicTraffic"`
	} `json:"network"`
	Metadata map[string]string `json:"metadata"`
	EnvVars  map[string]string `json:"envVars"`
	Secure   *bool             `json:"secure"`
}

func (m *Manager) Create(ctx context.Context, req *NewSandboxReq, idemKey, idemHash string) (*Sandbox, bool, *APIError) {
	if idemKey != "" {
		m.store.mu.Lock()
		for _, s := range m.store.data.Sandboxes {
			if s.IdemKey == idemKey {
				m.store.mu.Unlock()
				if s.IdemHash != idemHash {
					return nil, false, &APIError{Code: 409, ErrorCode: "idempotency_request_mismatch", Message: "the Idempotency-Key was used with a different request"}
				}
				return s, true, nil
			}
		}
		m.store.mu.Unlock()
		unlock := m.lock("idem:" + idemKey)
		defer unlock()
		m.store.mu.Lock()
		for _, s := range m.store.data.Sandboxes {
			if s.IdemKey == idemKey {
				m.store.mu.Unlock()
				return s, true, nil
			}
		}
		m.store.mu.Unlock()
	}

	r, aerr := m.resolve(req.TemplateID)
	if aerr != nil {
		return nil, false, aerr
	}
	cpu := firstPos(r.CPU, m.cfg.DefaultCPU)
	mem := firstPos(r.Mem, m.cfg.DefaultMemMB)
	disk := firstPos(r.Disk, m.cfg.DefaultDiskMB)
	if req.CPUCount != nil {
		cpu = *req.CPUCount
	}
	if req.MemoryMB != nil {
		mem = *req.MemoryMB
	}
	if cpu < 1 || cpu > m.cfg.MaxCPU {
		return nil, false, apiErr(400, "cpuCount must be between 1 and %d", m.cfg.MaxCPU)
	}
	if mem < 512 || mem > m.cfg.MaxMemMB {
		return nil, false, apiErr(400, "memoryMB must be between 512 and %d", m.cfg.MaxMemMB)
	}
	timeout := 300
	if req.Timeout != nil {
		timeout = *req.Timeout
	}
	if timeout < 1 {
		return nil, false, apiErr(400, "timeout must be at least 1 second")
	}
	if time.Duration(timeout)*time.Second > m.cfg.MaxInstanceLength {
		timeout = int(m.cfg.MaxInstanceLength / time.Second)
	}
	var retention int64
	if req.PausedRetention != nil {
		retention = *req.PausedRetention
		if retention < 0 {
			return nil, false, apiErr(400, "pausedRetentionSeconds must not be negative")
		}
	}
	if len(req.Metadata) > 64 {
		return nil, false, apiErr(400, "too many metadata entries")
	}

	id := randID()
	release, aerr := m.admit(id, cpu, mem)
	if aerr != nil {
		return nil, false, aerr
	}
	defer release()

	now := time.Now().UTC()
	hostname := resolveHostname(req.Hostname, req.Metadata, m.cfg.DefaultHostname)
	sb := &Sandbox{
		ID: id, TemplateID: r.TemplateID, Alias: r.Alias, Hostname: hostname, Image: r.Image,
		State: "running", CPU: cpu, MemMB: mem, DiskMB: disk,
		Metadata: req.Metadata, EnvVars: req.EnvVars,
		EnvdToken: randHex(32),
		Internet:  req.AllowInternet == nil || *req.AllowInternet,
		AutoPause: req.AutoPause != nil && *req.AutoPause,
		Retention: retention,
		StartedAt: now, CreatedAt: now,
		EndAt:   now.Add(time.Duration(timeout) * time.Second),
		IdemKey: idemKey, IdemHash: idemHash, Execution: 1,
	}
	if req.AutoResume != nil {
		sb.AutoResume = req.AutoResume.Enabled
	}
	if req.Network != nil && req.Network.AllowPublicTraffic != nil && !*req.Network.AllowPublicTraffic {
		sb.TrafficTok = randHex(24)
	}
	unlock := m.lock(id)
	defer unlock()
	if err := m.startContainer(ctx, sb, true); err != nil {
		log.Printf("sandbox=%s create failed: %v", id, err)
		if sb.ContainerID != "" {
			_ = m.docker.Remove(context.Background(), sb.ContainerID)
		}
		return nil, false, &APIError{Code: 500, ErrorCode: "sandbox_create_failed", Message: "Failed to create sandbox: " + shortErr(err)}
	}
	m.store.mu.Lock()
	m.store.data.Sandboxes[id] = sb
	err := m.store.saveLocked()
	m.store.mu.Unlock()
	if err != nil {
		log.Printf("sandbox=%s state save: %v", id, err)
	}
	log.Printf("sandbox=%s created template=%s image=%s cpu=%d mem=%d timeout=%ds runtime=%s", id, r.TemplateID, r.Image, cpu, mem, timeout, m.cfg.Runtime)
	m.sampleAsync(sb)
	return sb, false, nil
}

func firstPos(v, def int) int {
	if v > 0 {
		return v
	}
	return def
}

func validHostname(s string) bool {
	if len(s) == 0 || len(s) > 63 {
		return false
	}
	for i := 0; i < len(s); i++ {
		c := s[i]
		ok := (c >= 'a' && c <= 'z') || (c >= '0' && c <= '9') || (c == '-' && i > 0 && i < len(s)-1)
		if !ok {
			return false
		}
	}
	return true
}

func resolveHostname(reqHostname string, meta map[string]string, def string) string {
	for _, cand := range []string{reqHostname, meta["ton618.hostname"], def, "cloud"} {
		h := strings.ToLower(strings.TrimSpace(cand))
		if validHostname(h) {
			return h
		}
	}
	return "cloud"
}

func shortErr(err error) string {
	s := err.Error()
	if len(s) > 300 {
		s = s[:300]
	}
	return s
}

// startContainer creates (when create is true) and starts the container, waits
// for envd and initializes it. It fills ContainerID and IP.
func (m *Manager) startContainer(ctx context.Context, sb *Sandbox, create bool) error {
	if create {
		netName := m.cfg.Network
		if !sb.Internet {
			netName = m.cfg.NetworkInternal
		}
		hosts := m.fw.ExtraHosts()
		hostname := resolveHostname(sb.Hostname, sb.Metadata, m.cfg.DefaultHostname)
		cfg := map[string]any{
			"Image":      sb.Image,
			"Hostname":   hostname,
			"Env":        []string{"ENVD_FORWARD_IP=auto"},
			"Cmd":        []string{"/usr/local/bin/envd", "-isnotfc", "-no-cgroups", "-port", fmt.Sprint(envdPort)},
			"Entrypoint": []string{},
			"WorkingDir": "/",
			"User":       "0",
			"Labels": map[string]string{
				labelSandbox: sb.ID,
				labelManaged: "1",
			},
			"StopSignal":  "SIGTERM",
			"StopTimeout": 5,
			"HostConfig": map[string]any{
				"Runtime":        m.cfg.Runtime,
				"NetworkMode":    netName,
				"Init":           true,
				"Privileged":     false,
				"ReadonlyRootfs": false,
				"CapDrop":        []string{"ALL"},
				"CapAdd":         []string{"CHOWN", "DAC_OVERRIDE", "FOWNER", "FSETID", "KILL", "SETGID", "SETUID", "NET_BIND_SERVICE", "AUDIT_WRITE"},
				"SecurityOpt":    []string{"no-new-privileges:true"},
				"NanoCpus":       int64(sb.CPU) * 1_000_000_000,
				"CpuShares":      1024 * sb.CPU,
				"Memory":         int64(sb.MemMB) << 20,
				"MemorySwap":     int64(sb.MemMB) << 20,
				"OomScoreAdj":    100,
				"PidsLimit":      4096,
				"Ulimits":        []map[string]any{{"Name": "nofile", "Soft": 65536, "Hard": 65536}, {"Name": "nproc", "Soft": 65536, "Hard": 65536}},
				"StorageOpt":     map[string]string{"size": fmt.Sprintf("%dM", sb.DiskMB)},
				"Dns":            m.fw.DNS(),
				"ExtraHosts":     hosts,
				"Sysctls":        map[string]string{"net.ipv6.conf.all.disable_ipv6": "1", "net.ipv6.conf.default.disable_ipv6": "1"},
				"RestartPolicy":  map[string]any{"Name": "no"},
				"LogConfig":      map[string]any{"Type": "json-file", "Config": map[string]string{"max-size": "10m", "max-file": "2"}},
				"Tmpfs":          map[string]string{"/run": "rw,nosuid,nodev,size=64m"},
				"ShmSize":        int64(1) << 30,
				"MaskedPaths":    []string{"/proc/asound", "/proc/acpi", "/proc/kcore", "/proc/keys", "/proc/latency_stats", "/proc/timer_list", "/proc/timer_stats", "/proc/sched_debug", "/proc/scsi", "/sys/firmware", "/sys/devices/virtual/powercap"},
			},
		}
		cid, err := m.docker.CreateContainer(ctx, "e2b-"+sb.ID, cfg)
		if err != nil {
			return fmt.Errorf("create container: %w", err)
		}
		sb.ContainerID = cid
	}
	if err := m.docker.Start(ctx, sb.ContainerID); err != nil && !IsDockerStatus(err, http.StatusNotModified) {
		return fmt.Errorf("start container: %w", err)
	}
	ci, err := m.docker.Inspect(ctx, sb.ContainerID)
	if err != nil {
		return err
	}
	sb.IP = ""
	for _, n := range ci.NetworkSettings.Networks {
		if n.IPAddress != "" {
			sb.IP = n.IPAddress
		}
	}
	if sb.IP == "" {
		return errors.New("container has no IP address")
	}
	return m.initEnvd(ctx, sb)
}

func (m *Manager) envdURL(sb *Sandbox, path string) string {
	return fmt.Sprintf("http://%s:%d%s", sb.IP, envdPort, path)
}

func (m *Manager) initEnvd(ctx context.Context, sb *Sandbox) error {
	deadline := time.Now().Add(30 * time.Second)
	for {
		req, _ := http.NewRequestWithContext(ctx, http.MethodGet, m.envdURL(sb, "/health"), nil)
		resp, err := m.envd.Do(req)
		if err == nil {
			resp.Body.Close()
			if resp.StatusCode < 300 {
				break
			}
		}
		if time.Now().After(deadline) {
			return fmt.Errorf("envd did not become healthy: %v", err)
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(50 * time.Millisecond):
		}
	}
	if m.cfg.Runtime == "runsc" {
		// gVisor's netstack doesn't see Docker's embedded DNS (127.0.0.11 is iptables NAT in
		// the container netns), so point the resolver at the allowed public DNS directly.
		if err := m.writeResolvConf(ctx, sb); err != nil {
			return fmt.Errorf("write resolv.conf: %w", err)
		}
	}
	body := map[string]any{
		"accessToken":    sb.EnvdToken,
		"defaultUser":    defaultUser,
		"defaultWorkdir": defaultWorkdr,
		"timestamp":      time.Now().UTC().Format(time.RFC3339Nano),
	}
	ev := map[string]string{"E2B_SANDBOX": "true", "E2B_SANDBOX_ID": sb.ID, "E2B_TEMPLATE_ID": sb.TemplateID}
	// envd builds each process's environment itself, so the image's ENV doesn't reach
	// commands. Pass the template's env through /init, as E2B does for template env.
	for k, v := range m.imageEnv(ctx, sb.Image) {
		ev[k] = v
	}
	for k, v := range sb.EnvVars {
		ev[k] = v
	}
	body["envVars"] = ev
	b, _ := json.Marshal(body)
	var lastErr error
	for i := 0; i < 20; i++ {
		req, _ := http.NewRequestWithContext(ctx, http.MethodPost, m.envdURL(sb, "/init"), bytes.NewReader(b))
		req.Header.Set("Content-Type", "application/json")
		req.Header.Set("X-Access-Token", sb.EnvdToken)
		resp, err := m.envd.Do(req)
		if err == nil {
			msg, _ := io.ReadAll(io.LimitReader(resp.Body, 4096))
			resp.Body.Close()
			if resp.StatusCode < 300 {
				return nil
			}
			lastErr = fmt.Errorf("envd init %d: %s", resp.StatusCode, msg)
		} else {
			lastErr = err
		}
		time.Sleep(100 * time.Millisecond)
	}
	return lastErr
}

func (m *Manager) Get(id string) (*Sandbox, bool) {
	m.store.mu.Lock()
	defer m.store.mu.Unlock()
	s, ok := m.store.data.Sandboxes[id]
	if !ok {
		return nil, false
	}
	cp := *s
	return &cp, true
}

func (m *Manager) List(states map[string]bool, meta map[string]string) []*Sandbox {
	m.store.mu.Lock()
	defer m.store.mu.Unlock()
	var out []*Sandbox
	for _, s := range m.store.data.Sandboxes {
		if len(states) > 0 && !states[s.State] {
			continue
		}
		match := true
		for k, v := range meta {
			if s.Metadata[k] != v {
				match = false
				break
			}
		}
		if !match {
			continue
		}
		cp := *s
		out = append(out, &cp)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].StartedAt.After(out[j].StartedAt) })
	return out
}

func (m *Manager) SetTimeout(id string, seconds int, allowShorter bool) *APIError {
	m.store.mu.Lock()
	defer m.store.mu.Unlock()
	s, ok := m.store.data.Sandboxes[id]
	if !ok {
		return apiErr(404, "sandbox \"%s\" doesn't exist or you don't have access to it", id)
	}
	if s.State != "running" {
		return apiErr(404, "sandbox \"%s\" is not running", id)
	}
	end := time.Now().UTC().Add(time.Duration(seconds) * time.Second)
	if maxEnd := s.StartedAt.Add(m.cfg.MaxInstanceLength); end.After(maxEnd) {
		if !time.Now().Before(maxEnd) {
			return apiErr(400, "Max instance length exceeded")
		}
		end = maxEnd
	}
	if !allowShorter && end.Before(s.EndAt) {
		return nil
	}
	s.EndAt = end
	_ = m.store.saveLocked()
	return nil
}

func (m *Manager) Kill(ctx context.Context, id, reason string) *APIError {
	unlock := m.lock(id)
	defer unlock()
	m.store.mu.Lock()
	s, ok := m.store.data.Sandboxes[id]
	m.store.mu.Unlock()
	if !ok {
		return apiErr(404, "sandbox \"%s\" doesn't exist or you don't have access to it", id)
	}
	if err := m.docker.Remove(ctx, s.ContainerID); err != nil {
		log.Printf("sandbox=%s remove container: %v", id, err)
		return apiErr(500, "failed to kill sandbox")
	}
	m.store.mu.Lock()
	delete(m.store.data.Sandboxes, id)
	m.metrics.Delete(id)
	_ = m.store.saveLocked()
	m.store.mu.Unlock()
	log.Printf("sandbox=%s killed reason=%s ran=%s", id, reason, time.Since(s.CreatedAt).Round(time.Second))
	return nil
}

func (m *Manager) Pause(ctx context.Context, id string) *APIError {
	unlock := m.lock(id)
	defer unlock()
	m.store.mu.Lock()
	s, ok := m.store.data.Sandboxes[id]
	if ok && s.State == "paused" {
		m.store.mu.Unlock()
		return apiErr(409, "sandbox \"%s\" is already paused", id)
	}
	paused := 0
	for _, x := range m.store.data.Sandboxes {
		if x.State == "paused" {
			paused++
		}
	}
	m.store.mu.Unlock()
	if !ok {
		return apiErr(404, "sandbox \"%s\" doesn't exist or you don't have access to it", id)
	}
	if paused >= m.cfg.MaxPaused {
		return apiErr(503, "too many paused sandboxes on this host; kill some and retry")
	}
	if err := m.docker.Stop(ctx, s.ContainerID, 5); err != nil {
		log.Printf("sandbox=%s stop: %v", id, err)
		return apiErr(500, "failed to pause sandbox")
	}
	m.store.mu.Lock()
	s.State = "paused"
	s.PausedAt = time.Now().UTC()
	s.IP = ""
	m.metrics.Delete(id)
	_ = m.store.saveLocked()
	m.store.mu.Unlock()
	log.Printf("sandbox=%s paused mode=filesystem", id)
	return nil
}

// Resume starts a paused sandbox. Returns (sandbox, resumed).
func (m *Manager) Resume(ctx context.Context, id string, timeout int, mustBePaused bool) (*Sandbox, bool, *APIError) {
	unlock := m.lock(id)
	defer unlock()
	m.store.mu.Lock()
	s, ok := m.store.data.Sandboxes[id]
	m.store.mu.Unlock()
	if !ok {
		return nil, false, apiErr(404, "sandbox \"%s\" doesn't exist or you don't have access to it", id)
	}
	if s.State == "running" {
		if mustBePaused {
			return nil, false, apiErr(409, "sandbox \"%s\" is already running", id)
		}
		if aerr := m.SetTimeout(id, timeout, false); aerr != nil {
			return nil, false, aerr
		}
		cp, _ := m.Get(id)
		return cp, false, nil
	}
	release, aerr := m.admit("resume:"+id, s.CPU, s.MemMB)
	if aerr != nil {
		return nil, false, aerr
	}
	defer release()
	m.store.mu.Lock()
	cp := *s
	m.store.mu.Unlock()
	if err := m.startContainer(ctx, &cp, false); err != nil {
		log.Printf("sandbox=%s resume failed: %v", id, err)
		_ = m.docker.Stop(context.Background(), cp.ContainerID, 2)
		return nil, false, &APIError{Code: 500, Message: "Failed to resume sandbox: " + shortErr(err)}
	}
	now := time.Now().UTC()
	m.store.mu.Lock()
	s.State = "running"
	s.IP = cp.IP
	s.StartedAt = now
	s.PausedAt = time.Time{}
	s.EndAt = now.Add(time.Duration(timeout) * time.Second)
	s.Execution++
	_ = m.store.saveLocked()
	out := *s
	m.store.mu.Unlock()
	log.Printf("sandbox=%s resumed timeout=%ds", id, timeout)
	m.sampleAsync(&out)
	return &out, true, nil
}

func (m *Manager) EnvdMetrics(ctx context.Context, sb *Sandbox) (map[string]any, error) {
	req, _ := http.NewRequestWithContext(ctx, http.MethodGet, m.envdURL(sb, "/metrics"), nil)
	req.Header.Set("X-Access-Token", sb.EnvdToken)
	resp, err := m.envd.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	if resp.StatusCode >= 300 {
		return nil, fmt.Errorf("envd metrics %d", resp.StatusCode)
	}
	var out map[string]any
	err = json.NewDecoder(resp.Body).Decode(&out)
	return out, err
}

// imageEnv returns the image's ENV entries that commands should see (everything
// except what envd sets itself).
func (m *Manager) imageEnv(ctx context.Context, image string) map[string]string {
	out := map[string]string{}
	ii, err := m.docker.InspectImage(ctx, image)
	if err != nil {
		return out
	}
	for _, kv := range ii.Config.Env {
		k, v, ok := strings.Cut(kv, "=")
		if !ok {
			continue
		}
		switch k {
		case "PATH", "HOME", "USER", "HOSTNAME", "DEBIAN_FRONTEND", "ENVD_FORWARD_IP":
			continue
		}
		out[k] = v
	}
	return out
}

// writeResolvConf writes /etc/resolv.conf as root through envd's file API. It runs before
// /init, while envd has no access token yet, so no token is needed.
func (m *Manager) writeResolvConf(ctx context.Context, sb *Sandbox) error {
	var b strings.Builder
	b.WriteString("# written by the sandbox service (gVisor runtime)\n")
	for _, d := range m.fw.DNS() {
		b.WriteString("nameserver " + d + "\n")
	}
	b.WriteString("options timeout:2 attempts:2 rotate\n")
	req, _ := http.NewRequestWithContext(ctx, http.MethodPost, m.envdURL(sb, "/files?path=/etc/resolv.conf&username=root"), strings.NewReader(b.String()))
	req.Header.Set("Content-Type", "application/octet-stream")
	resp, err := m.envd.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode >= 300 {
		msg, _ := io.ReadAll(io.LimitReader(resp.Body, 512))
		return fmt.Errorf("envd /files %d: %s", resp.StatusCode, msg)
	}
	return nil
}
