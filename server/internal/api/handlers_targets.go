package api

import (
	"context"
	"errors"
	"net/http"
	"os"
	"path"
	"strconv"
	"strings"
	"time"

	"github.com/go-chi/chi/v5"

	"github.com/SnowingFox/ton618/server/internal/auth"
	"github.com/SnowingFox/ton618/server/internal/db"
	"github.com/SnowingFox/ton618/server/internal/harness"
	"github.com/SnowingFox/ton618/server/internal/protocol"
	"github.com/SnowingFox/ton618/server/internal/target"
)

func (s *Server) handleListTargets(w http.ResponseWriter, r *http.Request) {
	items, err := s.db.ListTargets(r.Context(), s.callerWorkspaceID(r))
	if err != nil {
		handleDBError(w, err, "list targets failed")
		return
	}
	writeJSON(w, http.StatusOK, s.visibleTargets(r.Context(), auth.FromContext(r.Context()), items))
}

func (s *Server) handleCreateTarget(w http.ResponseWriter, r *http.Request) {
	var in struct {
		NodeID     string                       `json:"nodeId"`
		Name       string                       `json:"name"`
		Kind       protocol.TargetKind          `json:"kind"`
		DefaultCwd string                       `json:"defaultCwd"`
		SSH        *protocol.SSHTargetConfig    `json:"ssh"`
		Docker     *protocol.DockerTargetConfig `json:"docker"`
		Env        map[string]string            `json:"env"`
		IsDefault  bool                         `json:"isDefault"`
	}
	if err := decodeJSON(r, &in); err != nil {
		writeError(w, http.StatusBadRequest, "invalid_json", err.Error())
		return
	}
	if strings.TrimSpace(in.Name) == "" {
		writeError(w, http.StatusBadRequest, "validation_error", "name is required")
		return
	}
	if protocol.HasMaskedSecret(in.Env) {
		writeError(w, http.StatusBadRequest, "validation_error", "environment values are hidden once saved; type each value again")
		return
	}
	if in.Kind == "" {
		in.Kind = protocol.TargetKindLocal
	}
	if in.Kind == protocol.TargetKindCloud {
		writeError(w, http.StatusBadRequest, "validation_error", "the cloud target is managed by the server; use runOn: \"cloud\" on a thread")
		return
	}
	if in.Kind == protocol.TargetKindSSH {
		// TON-160: an SSH host is added from Add a device (or `ton devices add-ssh`) with a key
		// the server tests and stores; never as a bare target that borrows some computer's
		// ~/.ssh/config or agent.
		writeError(w, http.StatusBadRequest, "use_add_ssh_host", "add SSH hosts from Add a device: POST /api/devices/ssh")
		return
	}
	if in.NodeID == "" {
		in.NodeID = db.DefaultLocalNodeID
	}
	in.NodeID = strings.TrimSpace(in.NodeID)
	// TON-114: a target runs everything on its node, so the node must be one the caller may use:
	// in their workspace, and a personal device only when it is theirs. 404 either way, so node
	// ids of other tenants cannot be probed.
	if !s.callerMayUseNode(r, in.NodeID) {
		writeError(w, http.StatusNotFound, "not_found", "node not found")
		return
	}
	// TON-126: the workspace default target is where everyone's new threads land.
	if in.IsDefault && !s.requireWorkspaceConfigAdmin(w, r) {
		return
	}
	// TON-127: SSH/Docker fields, paths and env names reach ssh/docker argv and the target shell.
	if err := target.ValidateTargetInput(in.Kind, in.DefaultCwd, in.SSH, in.Docker, in.Env); err != nil {
		writeError(w, http.StatusBadRequest, "validation_error", err.Error())
		return
	}

	created, err := s.db.CreateTarget(r.Context(), protocol.ExecutionTarget{
		WorkspaceID: s.callerWorkspaceID(r),
		NodeID:      in.NodeID,
		Name:        strings.TrimSpace(in.Name),
		Kind:        in.Kind,
		Status:      protocol.TargetStatusUnknown,
		DefaultCwd:  strings.TrimSpace(in.DefaultCwd),
		SSH:         in.SSH,
		Docker:      in.Docker,
		Env:         in.Env,
		IsDefault:   in.IsDefault,
	})
	if err != nil {
		handleDBError(w, err, "create target failed")
		return
	}
	if s.realtimeHub != nil {
		cp := created
		s.realtimeHub.BroadcastWorkspaceEvent(protocol.WorkspaceEvent{
			WorkspaceID: created.WorkspaceID,
			Type:        "target.status",
			TargetID:    created.ID,
			Status:      string(created.Status),
			Target:      &cp,
		})
	}
	writeJSON(w, http.StatusCreated, created)
}

func (s *Server) handleUpdateTarget(w http.ResponseWriter, r *http.Request) {
	id := strings.TrimSpace(chi.URLParam(r, "id"))
	existing, err := s.db.GetTarget(r.Context(), id)
	if err != nil || existing.WorkspaceID != s.callerWorkspaceID(r) || existing.Kind == protocol.TargetKindCloud {
		writeError(w, http.StatusNotFound, "not_found", "target not found")
		return
	}
	before := existing

	var in struct {
		Name       *string                      `json:"name"`
		DefaultCwd *string                      `json:"defaultCwd"`
		SSH        *protocol.SSHTargetConfig    `json:"ssh"`
		Docker     *protocol.DockerTargetConfig `json:"docker"`
		Env        map[string]string            `json:"env"`
		IsDefault  *bool                        `json:"isDefault"`
	}
	if err := decodeJSON(r, &in); err != nil {
		writeError(w, http.StatusBadRequest, "invalid_json", err.Error())
		return
	}

	if in.Name != nil {
		existing.Name = strings.TrimSpace(*in.Name)
	}
	if in.DefaultCwd != nil {
		existing.DefaultCwd = strings.TrimSpace(*in.DefaultCwd)
	}
	if in.SSH != nil && existing.Kind == protocol.TargetKindSSH {
		// An SSH host's address, login and keys change only through its key flow (TON-160).
		writeError(w, http.StatusBadRequest, "validation_error", "an SSH host's connection can't be edited; remove it and add it again")
		return
	}
	if in.SSH != nil {
		if existing.SSH == nil {
			existing.SSH = &protocol.SSHTargetConfig{}
		}
		if in.SSH.Host != "" {
			existing.SSH.Host = in.SSH.Host
		}
		if in.SSH.HostAlias != "" {
			existing.SSH.HostAlias = in.SSH.HostAlias
		}
		if in.SSH.Port > 0 {
			existing.SSH.Port = in.SSH.Port
		}
		if in.SSH.User != "" {
			existing.SSH.User = in.SSH.User
		}
		if in.SSH.IdentityFile != "" {
			existing.SSH.IdentityFile = in.SSH.IdentityFile
		}
		if in.SSH.ProxyJump != "" {
			existing.SSH.ProxyJump = in.SSH.ProxyJump
		}
		if in.SSH.DefaultCwd != "" {
			existing.SSH.DefaultCwd = in.SSH.DefaultCwd
		}
		if in.SSH.ControlMaster != nil {
			existing.SSH.ControlMaster = in.SSH.ControlMaster
		}
	}
	if in.Docker != nil {
		if existing.Docker == nil {
			existing.Docker = &protocol.DockerTargetConfig{}
		}
		if in.Docker.ContainerID != "" {
			existing.Docker.ContainerID = in.Docker.ContainerID
		}
		if in.Docker.ContainerName != "" {
			existing.Docker.ContainerName = in.Docker.ContainerName
		}
		if in.Docker.Image != "" {
			existing.Docker.Image = in.Docker.Image
		}
		if in.Docker.User != "" {
			existing.Docker.User = in.Docker.User
		}
		if in.Docker.Workdir != "" {
			existing.Docker.Workdir = in.Docker.Workdir
		}
		if in.Docker.ComposeFile != "" {
			existing.Docker.ComposeFile = in.Docker.ComposeFile
		}
		if in.Docker.Service != "" {
			existing.Docker.Service = in.Docker.Service
		}
	}
	if in.Env != nil {
		// Clients only see masked env values; a masked value keeps the stored one.
		merged, mErr := protocol.MergeSecretMap(existing.Env, in.Env)
		if mErr != nil {
			writeError(w, http.StatusBadRequest, "validation_error", mErr.Error())
			return
		}
		existing.Env = merged
	}
	if in.IsDefault != nil {
		existing.IsDefault = *in.IsDefault
	}
	// TON-126: a shared target's env, connection and folder decide where and how every member's
	// agents run on it (its owner, or an admin, changes them); the workspace default is where
	// everyone's new threads land, so only admins move it, even onto their own device.
	// Members can still rename non-device targets.
	if (in.DefaultCwd != nil || in.SSH != nil || in.Docker != nil || in.Env != nil || (in.Name != nil && s.workspaceDeviceTarget(r.Context(), before))) &&
		!s.callerMayChangeTarget(w, r, before) {
		return
	}
	if in.IsDefault != nil && *in.IsDefault != before.IsDefault && !s.requireWorkspaceConfigAdmin(w, r) {
		return
	}
	// TON-127: validate the merged row only when this request changes what reaches argv, so an
	// unrelated rename of a legacy target keeps working.
	if in.DefaultCwd != nil || in.SSH != nil || in.Docker != nil || in.Env != nil {
		if err := target.ValidateTargetInput(existing.Kind, existing.DefaultCwd, existing.SSH, existing.Docker, existing.Env); err != nil {
			writeError(w, http.StatusBadRequest, "validation_error", err.Error())
			return
		}
	}

	updated, err := s.db.UpdateTarget(r.Context(), existing)
	if err != nil {
		handleDBError(w, err, "target not found")
		return
	}
	if s.warmPool != nil {
		s.warmPool.EvictTarget(id)
	}
	if s.realtimeHub != nil {
		cp := updated
		s.realtimeHub.BroadcastWorkspaceEvent(protocol.WorkspaceEvent{
			Type:     "target.status",
			TargetID: updated.ID,
			Status:   string(updated.Status),
			Target:   &cp,
		})
	}
	writeJSON(w, http.StatusOK, updated)
}

func isLegacyCloudDevboxTarget(tgt protocol.ExecutionTarget) bool {
	if strings.EqualFold(strings.TrimSpace(tgt.Env["TON618_MANAGED_DEVBOX"]), "true") {
		return true
	}
	return tgt.Kind == protocol.TargetKindDocker && tgt.Docker != nil &&
		strings.HasPrefix(strings.TrimSpace(tgt.Docker.ContainerName), "ton618-devbox-")
}

func (s *Server) handleDeleteTarget(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	id := strings.TrimSpace(chi.URLParam(r, "id"))
	if id == db.DefaultLocalTargetID {
		writeError(w, http.StatusBadRequest, "cannot_delete_default", "cannot remove the built-in Local Machine target")
		return
	}
	tgt, err := s.db.GetTarget(ctx, id)
	if err != nil || tgt.WorkspaceID != s.callerWorkspaceID(r) || tgt.Kind == protocol.TargetKindCloud {
		writeError(w, http.StatusNotFound, "not_found", "target not found")
		return
	}
	if tgt.MachineID != "" {
		writeError(w, http.StatusConflict, "managed_by_machine", "this target belongs to a cloud machine; delete the cloud machine instead")
		return
	}
	if !s.callerMayChangeTarget(w, r, tgt) {
		return
	}
	if s.coordinator != nil {
		if threadIDs, err := s.db.ListThreadIDsByTarget(ctx, id); err == nil {
			for _, tid := range threadIDs {
				if s.coordinator.IsTurnActive(tid) {
					writeError(w, http.StatusConflict, "target_in_use", "stop running turns on this devbox before removing it")
					return
				}
			}
		}
	}
	if s.warmPool != nil {
		s.warmPool.EvictTarget(id)
	}
	if err := s.db.DeleteTarget(ctx, id); err != nil {
		switch {
		case errors.Is(err, db.ErrCannotDeleteDefaultTarget):
			writeError(w, http.StatusBadRequest, "cannot_delete_default", err.Error())
		case errors.Is(err, db.ErrTargetHasNoFallback):
			writeError(w, http.StatusConflict, "target_in_use", err.Error())
		default:
			handleDBError(w, err, "target not found")
		}
		return
	}

	// Best-effort cleanup of legacy ton618-managed cloud devbox containers when removed.
	if isLegacyCloudDevboxTarget(tgt) && tgt.Docker != nil {
		ctr := strings.TrimSpace(tgt.Docker.ContainerName)
		if ctr == "" {
			ctr = strings.TrimSpace(tgt.Docker.ContainerID)
		}
		if ctr != "" {
			if rt, ok := s.resolveNodeRuntime(tgt.NodeID); ok {
				if hostTarget, err := rt.Target(protocol.ExecutionTarget{ID: rt.Info().ID, Kind: protocol.TargetKindLocal}); err == nil {
					rmCtx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
					_, _ = hostTarget.ExecOnce(rmCtx, target.ExecRequest{
						Command: "docker",
						Args:    []string{"rm", "-f", ctr},
						Timeout: 12 * time.Second,
					})
					cancel()
				}
			}
		}
	}

	if s.realtimeHub != nil {
		s.realtimeHub.BroadcastWorkspaceEvent(protocol.WorkspaceEvent{
			WorkspaceID: tgt.WorkspaceID,
			Type:        "target.status",
			TargetID:    id,
			Status:      string(protocol.TargetStatusOffline),
		})
	}
	w.WriteHeader(http.StatusNoContent)
}

func (s *Server) handleProbeTarget(w http.ResponseWriter, r *http.Request) {
	id := strings.TrimSpace(chi.URLParam(r, "id"))
	if tgt, err := s.db.GetTarget(r.Context(), id); err != nil || tgt.WorkspaceID != s.callerWorkspaceID(r) {
		writeError(w, http.StatusNotFound, "not_found", "target not found")
		return
	}
	updated, err := s.probeAndPersistTarget(r.Context(), id)
	if err != nil {
		if errors.Is(err, errMachineAsleep) {
			writeMachineAsleep(w)
			return
		}
		handleDBError(w, err, "target not found")
		return
	}
	writeJSON(w, http.StatusOK, updated)
}

func (s *Server) probeAndPersistTarget(ctx context.Context, id string) (protocol.ExecutionTarget, error) {
	tgtCfg, err := s.db.GetTarget(ctx, id)
	if err != nil {
		return protocol.ExecutionTarget{}, err
	}
	if tgtCfg.MachineID != "" && s.machineAsleep(ctx, tgtCfg.ID) {
		return tgtCfg, errMachineAsleep
	}

	rt, ok := s.resolveTargetNode(tgtCfg)
	if !ok {
		updated, err := s.db.UpdateTargetProbe(ctx, id, protocol.TargetStatusOffline, "Your device is offline", tgtCfg.Harnesses)
		if err == nil && s.realtimeHub != nil {
			cp := updated
			s.realtimeHub.BroadcastWorkspaceEvent(protocol.WorkspaceEvent{
				Type:     "target.status",
				TargetID: updated.ID,
				Status:   string(updated.Status),
				Target:   &cp,
			})
		}
		return updated, err
	}

	execTarget, err := rt.Target(tgtCfg)
	if err != nil {
		updated, uerr := s.db.UpdateTargetProbe(ctx, id, protocol.TargetStatusError, err.Error(), tgtCfg.Harnesses)
		if uerr == nil && s.realtimeHub != nil {
			cp := updated
			s.realtimeHub.BroadcastWorkspaceEvent(protocol.WorkspaceEvent{
				Type:     "target.status",
				TargetID: updated.ID,
				Status:   string(updated.Status),
				Target:   &cp,
			})
		}
		return updated, uerr
	}

	probeCtx, cancel := context.WithTimeout(ctx, 20*time.Second)
	defer cancel()

	health := execTarget.CheckHealth(probeCtx)
	if !health.Healthy {
		updated, uerr := s.db.UpdateTargetProbe(ctx, id, protocol.TargetStatusOffline, health.Message, tgtCfg.Harnesses)
		if uerr == nil && s.realtimeHub != nil {
			cp := updated
			s.realtimeHub.BroadcastWorkspaceEvent(protocol.WorkspaceEvent{
				Type:     "target.status",
				TargetID: updated.ID,
				Status:   string(updated.Status),
				Target:   &cp,
			})
		}
		return updated, uerr
	}

	harnessMap := execTarget.ProbeHarnesses(probeCtx)
	harnesses := protocol.HarnessMapToSlice(harnessMap)
	updated, uerr := s.db.UpdateTargetProbe(ctx, id, protocol.TargetStatusOnline, "", harnesses)
	if uerr == nil && s.realtimeHub != nil {
		cp := updated
		s.realtimeHub.BroadcastWorkspaceEvent(protocol.WorkspaceEvent{
			Type:     "target.status",
			TargetID: updated.ID,
			Status:   string(updated.Status),
			Target:   &cp,
		})
	}
	return updated, uerr
}

func (s *Server) handleDiscoverDocker(w http.ResponseWriter, r *http.Request) {
	rt, ok := s.resolveCallerNode(r, r.URL.Query().Get("nodeId"))
	if !ok {
		writeJSON(w, http.StatusOK, []protocol.DockerContainerInfo{})
		return
	}
	containers, err := rt.DiscoverDocker(r.Context())
	if err != nil || containers == nil {
		writeJSON(w, http.StatusOK, []protocol.DockerContainerInfo{})
		return
	}
	writeJSON(w, http.StatusOK, containers)
}

func (s *Server) handleDockerAction(w http.ResponseWriter, r *http.Request) {
	id := strings.TrimSpace(chi.URLParam(r, "id"))
	tgtCfg, err := s.db.GetTarget(r.Context(), id)
	if err != nil {
		handleDBError(w, err, "target not found")
		return
	}
	if tgtCfg.Kind != protocol.TargetKindDocker || tgtCfg.Docker == nil {
		writeError(w, http.StatusBadRequest, "not_docker_target", "target is not a docker container")
		return
	}

	var in struct {
		Action string `json:"action"` // "start" | "stop" | "restart"
	}
	if err := decodeJSON(r, &in); err != nil {
		writeError(w, http.StatusBadRequest, "invalid_json", err.Error())
		return
	}

	container := strings.TrimSpace(tgtCfg.Docker.ContainerID)
	if container == "" {
		container = strings.TrimSpace(tgtCfg.Docker.ContainerName)
	}
	if container == "" {
		writeError(w, http.StatusBadRequest, "invalid_docker_config", "missing containerId or containerName")
		return
	}

	action := strings.ToLower(strings.TrimSpace(in.Action))
	if action != "start" && action != "stop" && action != "restart" {
		writeError(w, http.StatusBadRequest, "invalid_action", "action must be start, stop, or restart")
		return
	}

	rt, ok := s.resolveTargetNode(tgtCfg)
	if !ok {
		if tgtCfg.MachineID != "" && s.machineAsleep(r.Context(), tgtCfg.ID) {
			writeMachineAsleep(w)
			return
		}
		writeError(w, http.StatusServiceUnavailable, "node_unavailable", "Your device is offline")
		return
	}

	if s.warmPool != nil && (action == "stop" || action == "restart") {
		s.warmPool.EvictTarget(id)
	}

	// Execute docker start/stop/restart on the host node so remote daemon nodes work seamlessly too.
	hostTarget, err := rt.Target(protocol.ExecutionTarget{ID: tgtCfg.NodeID, Kind: protocol.TargetKindLocal})
	if err != nil {
		writeError(w, http.StatusInternalServerError, "docker_exec_failed", err.Error())
		return
	}
	res, err := hostTarget.ExecOnce(r.Context(), target.ExecRequest{
		Command: "docker",
		Args:    []string{action, container},
		Timeout: 30 * time.Second,
	})
	if err != nil || (res != nil && res.ExitCode != 0) {
		msg := ""
		if err != nil {
			msg = err.Error()
		} else if res != nil {
			msg = strings.TrimSpace(res.Stderr)
		}
		writeError(w, http.StatusInternalServerError, "docker_action_failed", msg)
		return
	}

	updated, err := s.probeAndPersistTarget(r.Context(), id)
	if err != nil {
		writeJSON(w, http.StatusOK, tgtCfg)
		return
	}
	writeJSON(w, http.StatusOK, updated)
}

func (s *Server) handleListTargetFiles(w http.ResponseWriter, r *http.Request) {
	id := strings.TrimSpace(chi.URLParam(r, "id"))
	tgtCfg, err := s.db.GetTarget(r.Context(), id)
	if err != nil {
		handleDBError(w, err, "target not found")
		return
	}
	rt, tgtCfg, ok := s.targetRuntimeFor(r, tgtCfg)
	if !ok {
		if tgtCfg.Kind == protocol.TargetKindCloud {
			writeSandboxNotRunning(w, s.cloudNotReadyReason(r))
			return
		}
		if tgtCfg.MachineID != "" && s.machineAsleep(r.Context(), tgtCfg.ID) {
			writeMachineAsleep(w)
			return
		}
		writeError(w, http.StatusServiceUnavailable, "node_unavailable", "Your device is offline")
		return
	}
	execTarget, err := rt.Target(tgtCfg)
	if err != nil {
		writeError(w, http.StatusBadRequest, "target_error", err.Error())
		return
	}

	cwd := strings.TrimSpace(r.URL.Query().Get("cwd"))
	if cwd == "" {
		cwd = tgtCfg.DefaultCwd
	}
	query := strings.TrimSpace(r.URL.Query().Get("q"))
	limit := 200
	if rawLimit := strings.TrimSpace(r.URL.Query().Get("limit")); rawLimit != "" {
		if n, err := strconv.Atoi(rawLimit); err == nil && n > 0 {
			limit = n
		}
	}

	paths, err := execTarget.ListFiles(r.Context(), cwd, query, limit)
	if err != nil {
		// A missing folder (e.g. a checkout not cloned yet, or another target's path) is 404
		// so the UI shows "workspace not ready"; listing a different folder instead would
		// return paths relative to a root the client didn't ask for.
		if errors.Is(err, os.ErrNotExist) || strings.Contains(strings.ToLower(err.Error()), "no such file or directory") || strings.Contains(strings.ToLower(err.Error()), "does not exist") {
			writeError(w, http.StatusNotFound, "cwd_not_found", err.Error())
			return
		}
		writeError(w, http.StatusInternalServerError, "list_files_failed", err.Error())
		return
	}

	entries := make([]protocol.TargetFileEntry, 0, len(paths))
	for _, p := range paths {
		entries = append(entries, protocol.TargetFileEntry{
			Path:  p,
			Name:  path.Base(strings.ReplaceAll(p, "\\", "/")),
			IsDir: false,
		})
	}
	writeJSON(w, http.StatusOK, entries)
}

func (s *Server) handleGetTargetGit(w http.ResponseWriter, r *http.Request) {
	id := strings.TrimSpace(chi.URLParam(r, "id"))
	tgtCfg, err := s.db.GetTarget(r.Context(), id)
	if err != nil {
		handleDBError(w, err, "target not found")
		return
	}
	rt, ok := s.resolveTargetNode(tgtCfg)
	if !ok {
		if tgtCfg.MachineID != "" && s.machineAsleep(r.Context(), tgtCfg.ID) {
			writeMachineAsleep(w)
			return
		}
		writeError(w, http.StatusServiceUnavailable, "node_unavailable", "Your device is offline")
		return
	}
	execTarget, err := rt.Target(tgtCfg)
	if err != nil {
		writeError(w, http.StatusBadRequest, "target_error", err.Error())
		return
	}

	cwd := strings.TrimSpace(r.URL.Query().Get("cwd"))
	if cwd == "" {
		cwd = tgtCfg.DefaultCwd
	}
	status, err := execTarget.GitStatusAndDiff(r.Context(), cwd)
	if err != nil {
		writeError(w, http.StatusInternalServerError, "git_status_failed", err.Error())
		return
	}
	writeJSON(w, http.StatusOK, status)
}

func (s *Server) handleListTargetDirs(w http.ResponseWriter, r *http.Request) {
	id := strings.TrimSpace(chi.URLParam(r, "id"))
	tgtCfg, err := s.db.GetTarget(r.Context(), id)
	if err != nil {
		handleDBError(w, err, "target not found")
		return
	}
	rt, tgtCfg, ok := s.targetRuntimeFor(r, tgtCfg)
	if !ok {
		if tgtCfg.Kind == protocol.TargetKindCloud {
			writeSandboxNotRunning(w, s.cloudNotReadyReason(r))
			return
		}
		if tgtCfg.MachineID != "" && s.machineAsleep(r.Context(), tgtCfg.ID) {
			writeMachineAsleep(w)
			return
		}
		writeError(w, http.StatusServiceUnavailable, "node_unavailable", "Your device is offline")
		return
	}
	execTarget, err := rt.Target(tgtCfg)
	if err != nil {
		writeError(w, http.StatusBadRequest, "target_error", err.Error())
		return
	}

	query := r.URL.Query().Get("q")
	limit := 25
	if rawLimit := strings.TrimSpace(r.URL.Query().Get("limit")); rawLimit != "" {
		if n, err := strconv.Atoi(rawLimit); err == nil && n > 0 {
			limit = n
		}
	}

	dirs, err := execTarget.ListDirs(r.Context(), query, limit)
	if err != nil {
		writeError(w, http.StatusInternalServerError, "list_dirs_failed", err.Error())
		return
	}
	if dirs == nil {
		dirs = []protocol.DirEntry{}
	}
	writeJSON(w, http.StatusOK, dirs)
}

func (s *Server) handleListTargetBranches(w http.ResponseWriter, r *http.Request) {
	id := strings.TrimSpace(chi.URLParam(r, "id"))
	tgtCfg, err := s.db.GetTarget(r.Context(), id)
	if err != nil {
		handleDBError(w, err, "target not found")
		return
	}
	rt, ok := s.resolveTargetNode(tgtCfg)
	if !ok {
		if tgtCfg.MachineID != "" && s.machineAsleep(r.Context(), tgtCfg.ID) {
			writeMachineAsleep(w)
			return
		}
		writeError(w, http.StatusServiceUnavailable, "node_unavailable", "Your device is offline")
		return
	}
	execTarget, err := rt.Target(tgtCfg)
	if err != nil {
		writeError(w, http.StatusBadRequest, "target_error", err.Error())
		return
	}

	cwd := strings.TrimSpace(r.URL.Query().Get("cwd"))
	if cwd == "" {
		cwd = tgtCfg.DefaultCwd
	}
	if cwd == "" {
		writeError(w, http.StatusBadRequest, "validation_error", "cwd is required")
		return
	}

	branches, err := execTarget.ListBranches(r.Context(), cwd)
	if err != nil {
		writeError(w, http.StatusInternalServerError, "list_branches_failed", err.Error())
		return
	}
	writeJSON(w, http.StatusOK, branches)
}

// handleEnableTargetBypassPermissions enables dangerous skip-permissions in Claude Code's
// settings on the target (setting skipDangerousModePermissionPrompt=true and clearing
// user-level permissions.disableBypassPermissionsMode).
func (s *Server) handleEnableTargetBypassPermissions(w http.ResponseWriter, r *http.Request) {
	id := strings.TrimSpace(chi.URLParam(r, "id"))
	var in struct {
		Cwd string `json:"cwd"`
	}
	if r.Body != nil {
		_ = decodeJSON(r, &in)
	}
	tgtCfg, execTarget, err := s.execTargetFor(r.Context(), id)
	if err != nil {
		writeTargetResolveError(w, err)
		return
	}
	if ws := s.callerWorkspaceID(r); ws != "" && tgtCfg.WorkspaceID != "" && tgtCfg.WorkspaceID != ws {
		writeError(w, http.StatusNotFound, "not_found", "target not found")
		return
	}
	cwd := strings.TrimSpace(in.Cwd)
	if cwd == "" {
		cwd = tgtCfg.DefaultCwd
	}
	res, err := harness.EnableBypassPermissionsOnTarget(r.Context(), execTarget, cwd)
	if err != nil {
		writeError(w, http.StatusInternalServerError, "enable_bypass_failed", err.Error())
		return
	}
	writeJSON(w, http.StatusOK, res)
}
