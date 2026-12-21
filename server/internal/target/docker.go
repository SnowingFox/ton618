package target

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"strings"
	"time"

	"github.com/SnowingFox/ton618/server/internal/protocol"
)

// DockerTarget executes commands inside a running Docker container via the Docker CLI.
type DockerTarget struct {
	GitOps
	Container    string
	User         string
	WorkDir      string
	BaseEnv      map[string]string
	WorktreeRoot string
	DockerBin    string
}

// NewDockerTarget constructs a DockerTarget from DockerTargetConfig.
func NewDockerTarget(cfg *protocol.DockerTargetConfig, defaultCwd string, baseEnv map[string]string, worktreeRoot string) (*DockerTarget, error) {
	if cfg == nil {
		return nil, errors.New("docker target requires docker configuration")
	}
	if err := ValidateDockerTargetConfig(cfg); err != nil {
		return nil, err
	}
	container := strings.TrimSpace(cfg.ContainerID)
	if container == "" {
		container = strings.TrimSpace(cfg.ContainerName)
	}
	if container == "" {
		return nil, errors.New("docker target requires containerId or containerName")
	}
	workdir := strings.TrimSpace(cfg.Workdir)
	if workdir == "" {
		workdir = strings.TrimSpace(defaultCwd)
	}
	d := &DockerTarget{
		Container: container,
		User:      strings.TrimSpace(cfg.User),
		WorkDir:   workdir,
		BaseEnv:   baseEnv,
		// Container-local path; the server's TON618_WORKTREE_ROOT does not exist inside it.
		WorktreeRoot: WorktreeRootForKind(protocol.TargetKindDocker, ""),
		DockerBin:    "docker",
	}
	d.GitOps = NewGitOps(d.ExecOnce, d.WorktreeRoot)
	return d, nil
}

func (d *DockerTarget) Kind() string {
	return string(protocol.TargetKindDocker)
}

func (d *DockerTarget) bin() string {
	if d.DockerBin != "" {
		return d.DockerBin
	}
	return "docker"
}

func (d *DockerTarget) buildExecCmd(req ExecRequest) *exec.Cmd {
	args := []string{"exec", "-i"}
	if d.User != "" {
		args = append(args, "-u", d.User)
	}
	cwd := strings.TrimSpace(req.Cwd)
	if cwd == "" {
		cwd = d.WorkDir
	}
	if cwd != "" {
		args = append(args, "-w", cwd)
	}

	env := make(map[string]string, len(d.BaseEnv)+len(req.Env))
	for k, v := range d.BaseEnv {
		env[k] = v
	}
	for k, v := range req.Env {
		env[k] = v
	}
	// Values are passed by name (`-e KEY`, read from the docker CLI's own environment) so secrets
	// such as subscription tokens never show up in the host's process list. Variables the docker
	// CLI itself reads (DOCKER_*, HOME, PATH, proxies) stay inline so a target's env can never
	// point the CLI at another daemon. Names that are not POSIX identifiers are dropped like on
	// the other target kinds.
	var envNames []string
	for k, v := range env {
		if !isValidEnvKey(k) {
			continue
		}
		if dockerClientReads(k) {
			args = append(args, "-e", k+"="+v)
			continue
		}
		args = append(args, "-e", k)
		envNames = append(envNames, k)
	}

	// "--" ends docker's options: the container name and the command can never be read as flags.
	args = append(args, "--", d.Container)
	if req.Shell {
		args = append(args, "sh", "-lc", req.Command)
	} else {
		args = append(args, SanitizeRemoteCommand(req.Command))
		args = append(args, req.Args...)
	}

	cmd := exec.Command(d.bin(), args...)
	cmd.Env = dockerClientEnv(env, envNames)
	ConfigureProcessGroup(cmd)
	return cmd
}

// dockerClientReads reports environment variables that change how the docker CLI itself runs
// (which daemon, config, TLS, proxy); they are never placed in its environment from a target.
func dockerClientReads(k string) bool {
	u := strings.ToUpper(k)
	if strings.HasPrefix(u, "DOCKER_") || strings.HasPrefix(u, "XDG_") || strings.HasPrefix(u, "SSL_") {
		return true
	}
	switch u {
	case "HOME", "PATH", "TMPDIR", "USER", "HTTP_PROXY", "HTTPS_PROXY", "NO_PROXY", "ALL_PROXY":
		return true
	}
	return false
}

// dockerClientEnv is the docker CLI's own environment: the server's (minus its private settings,
// see serverPrivateEnvVars) plus the variables forwarded into the container by name.
func dockerClientEnv(env map[string]string, names []string) []string {
	out := make([]string, 0, len(names)+32)
	forwarded := make(map[string]bool, len(names))
	for _, k := range names {
		forwarded[k] = true
	}
	for _, entry := range os.Environ() {
		k, _, ok := strings.Cut(entry, "=")
		if !ok || isServerPrivateEnv(k) || forwarded[k] {
			continue
		}
		out = append(out, entry)
	}
	for _, k := range names {
		out = append(out, k+"="+env[k])
	}
	return out
}

func (d *DockerTarget) CheckHealth(ctx context.Context) HealthStatus {
	start := time.Now()
	info, err := InspectContainer(ctx, d.Container)
	latency := time.Since(start).Milliseconds()
	if err != nil {
		return HealthStatus{
			Healthy:   false,
			LatencyMS: latency,
			Message:   err.Error(),
			CheckedAt: time.Now().UTC(),
		}
	}
	if strings.ToLower(info.State) != "running" {
		return HealthStatus{
			Healthy:   false,
			LatencyMS: latency,
			Message:   fmt.Sprintf("container %s state is %s", d.Container, info.State),
			CheckedAt: time.Now().UTC(),
		}
	}
	return HealthStatus{
		Healthy:   true,
		LatencyMS: latency,
		Message:   "container running",
		CheckedAt: time.Now().UTC(),
	}
}

func (d *DockerTarget) ExecOnce(ctx context.Context, req ExecRequest) (*ExecResult, error) {
	if req.Timeout > 0 {
		var cancel context.CancelFunc
		ctx, cancel = context.WithTimeout(ctx, req.Timeout)
		defer cancel()
	}

	start := time.Now()
	cmd := d.buildExecCmd(req)

	var stdout, stderr bytes.Buffer
	cmd.Stdout = &stdout
	cmd.Stderr = &stderr
	if len(req.Stdin) > 0 {
		cmd.Stdin = bytes.NewReader(req.Stdin)
	}

	if err := cmd.Start(); err != nil {
		return nil, fmt.Errorf("start docker exec: %w", err)
	}

	done := make(chan struct{})
	var waitErr error
	go func() {
		waitErr = cmd.Wait()
		close(done)
	}()

	select {
	case <-done:
	case <-ctx.Done():
		_ = GracefulKillCmd(cmd, done, DefaultGracePeriod)
		<-done
		return &ExecResult{
			Stdout:   stdout.String(),
			Stderr:   stderr.String(),
			ExitCode: extractExitCode(waitErr),
			Duration: time.Since(start),
		}, ctx.Err()
	}

	return &ExecResult{
		Stdout:   stdout.String(),
		Stderr:   stderr.String(),
		ExitCode: extractExitCode(waitErr),
		Duration: time.Since(start),
	}, nil
}

func (d *DockerTarget) ExecStream(ctx context.Context, req ExecRequest) (*StreamProcess, error) {
	cmd := d.buildExecCmd(req)
	return startStreamingCmd(ctx, cmd)
}

func (d *DockerTarget) ProbeHarnesses(ctx context.Context) map[protocol.HarnessID]protocol.HarnessProbeInfo {
	return ProbeHarnessesViaExec(ctx, d.ExecOnce)
}

func (d *DockerTarget) ListFiles(ctx context.Context, cwd, query string, limit int) ([]string, error) {
	return ListFilesViaExec(ctx, d.ExecOnce, cwd, query, limit)
}

func (d *DockerTarget) ListDirs(ctx context.Context, query string, limit int) ([]protocol.DirEntry, error) {
	return ListDirsViaExec(ctx, d.ExecOnce, query, limit)
}

func (d *DockerTarget) ListBranches(ctx context.Context, cwd string) (*protocol.BranchList, error) {
	return ListBranchesViaExec(ctx, d.ExecOnce, cwd)
}

func (d *DockerTarget) GitStatusAndDiff(ctx context.Context, cwd string) (*protocol.GitStatusAndDiff, error) {
	return GitStatusAndDiffViaExec(ctx, d.ExecOnce, cwd)
}

// DiscoverContainers lists local Docker containers via `docker ps -a --format '{{json .}}'`.
func DiscoverContainers(ctx context.Context) ([]protocol.DockerContainerInfo, error) {
	runCtx, cancel := context.WithTimeout(ctx, 8*time.Second)
	defer cancel()

	cmd := exec.CommandContext(runCtx, "docker", "ps", "-a", "--format", "{{json .}}")
	out, err := cmd.Output()
	if err != nil {
		return nil, fmt.Errorf("docker ps: %w", err)
	}

	containers := make([]protocol.DockerContainerInfo, 0)
	for _, line := range strings.Split(strings.TrimSpace(string(out)), "\n") {
		line = strings.TrimSpace(line)
		if line == "" {
			continue
		}
		var raw struct {
			ID        string `json:"ID"`
			Names     string `json:"Names"`
			Image     string `json:"Image"`
			State     string `json:"State"`
			Status    string `json:"Status"`
			Ports     string `json:"Ports"`
			Labels    string `json:"Labels"`
			CreatedAt string `json:"CreatedAt"`
		}
		if err := json.Unmarshal([]byte(line), &raw); err != nil {
			continue
		}
		name := strings.TrimPrefix(raw.Names, "/")
		// Hide ton618-managed cloud machine and legacy cloud-devbox containers from BYO discovery;
		// users manage cloud machines in the Cloud machines section, and connect their own containers here.
		if strings.HasPrefix(name, "ton618-m-") || strings.HasPrefix(name, "ton618-devbox-") ||
			strings.Contains(raw.Labels, "ton618.managed=true") {
			continue
		}
		var ports []string
		for _, p := range strings.Split(raw.Ports, ",") {
			if t := strings.TrimSpace(p); t != "" {
				ports = append(ports, t)
			}
		}
		containers = append(containers, protocol.DockerContainerInfo{
			ID:        raw.ID,
			Name:      name,
			Image:     raw.Image,
			State:     raw.State,
			Status:    raw.Status,
			Ports:     ports,
			CreatedAt: raw.CreatedAt,
		})
	}
	return containers, nil
}

// StartContainer starts a stopped Docker container.
func StartContainer(ctx context.Context, idOrName string) error {
	runCtx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	out, err := exec.CommandContext(runCtx, "docker", "start", "--", idOrName).CombinedOutput()
	if err != nil {
		return fmt.Errorf("docker start %s: %w (%s)", idOrName, err, strings.TrimSpace(string(out)))
	}
	return nil
}

// StopContainer stops a running Docker container.
func StopContainer(ctx context.Context, idOrName string) error {
	runCtx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	out, err := exec.CommandContext(runCtx, "docker", "stop", "--", idOrName).CombinedOutput()
	if err != nil {
		return fmt.Errorf("docker stop %s: %w (%s)", idOrName, err, strings.TrimSpace(string(out)))
	}
	return nil
}

// RestartContainer restarts a Docker container.
func RestartContainer(ctx context.Context, idOrName string) error {
	runCtx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	out, err := exec.CommandContext(runCtx, "docker", "restart", "--", idOrName).CombinedOutput()
	if err != nil {
		return fmt.Errorf("docker restart %s: %w (%s)", idOrName, err, strings.TrimSpace(string(out)))
	}
	return nil
}

// InspectContainer fetches basic state, labels, and Workdir metadata for a Docker container.
func InspectContainer(ctx context.Context, idOrName string) (protocol.DockerContainerInfo, error) {
	runCtx, cancel := context.WithTimeout(ctx, 8*time.Second)
	defer cancel()
	out, err := exec.CommandContext(runCtx, "docker", "inspect", "--", idOrName).Output()
	if err != nil {
		return protocol.DockerContainerInfo{}, fmt.Errorf("docker inspect %s: %w", idOrName, err)
	}
	var items []struct {
		ID      string `json:"Id"`
		Name    string `json:"Name"`
		Created string `json:"Created"`
		State   struct {
			Status string `json:"Status"`
		} `json:"State"`
		Config struct {
			Image      string            `json:"Image"`
			WorkingDir string            `json:"WorkingDir"`
			Labels     map[string]string `json:"Labels"`
		} `json:"Config"`
	}
	if err := json.Unmarshal(out, &items); err != nil || len(items) == 0 {
		return protocol.DockerContainerInfo{}, fmt.Errorf("parse docker inspect output for %s", idOrName)
	}
	it := items[0]
	shortID := it.ID
	if len(shortID) > 12 {
		shortID = shortID[:12]
	}
	return protocol.DockerContainerInfo{
		ID:        shortID,
		Name:      strings.TrimPrefix(it.Name, "/"),
		Image:     it.Config.Image,
		State:     it.State.Status,
		Status:    it.State.Status,
		Workdir:   it.Config.WorkingDir,
		CreatedAt: it.Created,
		Labels:    it.Config.Labels,
	}, nil
}
