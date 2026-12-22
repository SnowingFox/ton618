package node

import (
	"encoding/json"

	"github.com/SnowingFox/ton618/server/internal/protocol"
	"github.com/SnowingFox/ton618/server/internal/target"
)

// Daemon WebSocket frame types exchanged between ton618-daemon and ton618-server (/ws/nodes).
const (
	FrameNodeRegister   = "node.register"
	FrameNodeRegistered = "node.registered"

	FrameExecOnce       = "node.exec_once"
	FrameExecOnceResult = "node.exec_once.result"

	FrameExecStreamStart   = "node.exec_stream.start"
	FrameExecStreamStarted = "node.exec_stream.started"
	FrameExecStreamStdin   = "node.exec_stream.stdin"
	FrameExecStreamStdout  = "node.exec_stream.stdout"
	FrameExecStreamStderr  = "node.exec_stream.stderr"
	FrameExecStreamCancel  = "node.exec_stream.cancel"
	FrameExecStreamExit    = "node.exec_stream.exit"
	// FrameExecStreamAck (both ways, no reply): Frame.Seq is the last message of the stream the
	// sender has handled (TON-374). Only between peers that both announce StreamResume.
	FrameExecStreamAck = "node.exec_stream.ack"
	// FrameExecStreamStdinFailed (daemon -> server): the process did not take its input (it
	// closed it). Input that is not confirmed did not reach it.
	FrameExecStreamStdinFailed = "node.exec_stream.stdin_failed"
	// Takeover by a new server process: adopt (server -> daemon) asks for a running stream,
	// adopted is the answer, release (server -> daemon) says its result is saved.
	FrameExecStreamAdopt   = "node.exec_stream.adopt"
	FrameExecStreamAdopted = "node.exec_stream.adopted"
	FrameExecStreamRelease = "node.exec_stream.release"

	FrameReadFile       = "node.read_file"
	FrameReadFileResult = "node.read_file.result"

	FrameHTTPGetLocal       = "node.http_get_local"
	FrameHTTPGetLocalResult = "node.http_get_local.result"

	FrameHTTPProxy       = "node.http_proxy"
	FrameHTTPProxyResult = "node.http_proxy.result"
	FrameHTTPProxyHead   = "node.http_proxy.head"
	FrameHTTPProxyChunk  = "node.http_proxy.chunk"
	FrameHTTPProxyEnd    = "node.http_proxy.end"
	FrameHTTPProxyCancel = "node.http_proxy.cancel"

	FrameDiscoverDocker       = "node.discover_docker"
	FrameDiscoverDockerResult = "node.discover_docker.result"

	// Machines round: daemon → server telemetry and credential brokering.
	FrameNodeMetrics       = "node.metrics"    // daemon → server, no reply (MetricsPayload)
	FrameNodeEvent         = "node.event"      // daemon → server, no reply (NodeEventPayload)
	FrameCredential        = "node.credential" // daemon → server request (CredentialRequestPayload)
	FrameCredentialResult  = "node.credential.result"
	FrameReadFileAbs       = "node.read_file_abs" // server → machine daemon: any path under allowed roots
	FrameReadFileAbsResult = "node.read_file_abs.result"

	// FrameNodeDrain (server → daemon, no reply): this server generation is handing over to a
	// new one (hot reload / zero-downtime deploy, TON-145). The daemon opens a fresh session,
	// which reaches the new generation, and keeps this one only until its in-flight streams
	// and proxied requests finish. Older daemons ignore it and reconnect when the old
	// generation closes their socket.
	FrameNodeDrain = "node.drain"

	// FrameUpdateCheck (server → daemon request, TON-198): check for a new release now and
	// install it (the "Update now" action on a device). The daemon answers at once with
	// node.update_check.result (UpdateCheckResultPayload) and reports progress as node.event
	// "update.status". Only daemons that register an UpdateMode understand it.
	FrameUpdateCheck       = "node.update_check"
	FrameUpdateCheckResult = "node.update_check.result"

	// FrameCloudSync (server → daemon request, TON-213): pack/receive/read/write/finish/close
	// for user-initiated folder copies, git bundle overlays, and cloud change sets.
	FrameCloudSync       = "node.cloud_sync"
	FrameCloudSyncResult = "node.cloud_sync.result"

	// Interactive device PTY frames (TON-246): server ⇄ daemon interactive terminal over /ws/nodes.
	// Frame.ID identifies one PTY session; payloads carrying terminal bytes are NEVER logged.
	FramePTYStart   = "node.pty.start"
	FramePTYStarted = "node.pty.started"
	FramePTYInput   = "node.pty.input"
	FramePTYOutput  = "node.pty.output"
	FramePTYResize  = "node.pty.resize"
	FramePTYSignal  = "node.pty.signal"
	FramePTYClose   = "node.pty.close"
	FramePTYExit    = "node.pty.exit"

	FramePing  = "ping"
	FramePong  = "pong"
	FrameError = "error"
)

// Frame is the JSON-RPC / WebSocket envelope between ton618-daemon and ton618-server.
type Frame struct {
	ID      string          `json:"id,omitempty"`
	Type    string          `json:"type"`
	Payload json.RawMessage `json:"payload,omitempty"`
	Error   string          `json:"error,omitempty"`
	// Seq numbers the messages of one stream, per direction, from 1 (TON-374). 0: not numbered.
	Seq uint64 `json:"seq,omitempty"`
}

// closeDaemonStopped is the WebSocket close code of a daemon that shuts down. Proxies send the
// standard codes (1001) on their own restarts, so those say nothing about the device.
const closeDaemonStopped = 4001

// ConnectionDrops is how often a daemon lost its connection, sent in node.register so the Devices
// page can show it.
type ConnectionDrops struct {
	Last24h    int    `json:"last24h"`
	LastAt     string `json:"lastAt,omitempty"`
	LastReason string `json:"lastReason,omitempty"`
}

// Answers in StreamAckPayload.Missing for a stream the server lists and the daemon does not run.
const (
	streamNeverSeen = "never" // no message of it arrived: the server may send the start
	streamGone      = "gone"  // it ran here and was given up: the server must not start it again
)

// streamBusy: the stream's own server is still connected (StreamAdoptedPayload.Missing).
const streamBusy = "busy"

// StreamAdoptPayload asks for a stream from message From on (1 is the first).
type StreamAdoptPayload struct {
	From uint64 `json:"from,omitempty"`
}

// StreamAdoptedPayload answers it: the number of the last input message the daemon has, and the
// tags of the tagged ones. Missing: it can't be taken over (gone), or not now (busy).
type StreamAdoptedPayload struct {
	Input   uint64   `json:"input,omitempty"`
	Tags    []string `json:"tags,omitempty"`
	Missing string   `json:"missing,omitempty"`
}

// UnknownServerPayload comes with unknown_server: the streams of that server process this one
// takes over. The daemon stops the others.
type UnknownServerPayload struct {
	Adopt []string `json:"adopt,omitempty"`
}

// StreamAckPayload is set on a confirmation only for a stream the daemon does not run.
type StreamAckPayload struct {
	Missing string `json:"missing,omitempty"`
}

// StreamPosition is a stream the server still holds and the last message it has of it.
type StreamPosition struct {
	ID       string `json:"id"`
	Received uint64 `json:"received"`
}

// RegisterPayload is sent by ton618-daemon immediately after opening /ws/nodes.
type RegisterPayload struct {
	NodeID       string   `json:"nodeId"`
	WorkspaceID  string   `json:"workspaceId,omitempty"`
	Name         string   `json:"name"`
	Hostname     string   `json:"hostname"`
	OS           string   `json:"os"`
	Arch         string   `json:"arch"`
	Capabilities []string `json:"capabilities,omitempty"`
	// Machines round. Token is also accepted as `Authorization: Bearer` on the upgrade request.
	Token      string `json:"token,omitempty"`
	Kind       string `json:"kind,omitempty"` // daemon (default) | device | pool | machine
	MachineID  string `json:"machineId,omitempty"`
	Generation int64  `json:"generation,omitempty"`
	Version    string `json:"version,omitempty"`
	// RunsAs is how the daemon is kept running (TON-143): service | desktop | terminal.
	RunsAs string `json:"runsAs,omitempty"`
	// UpdateMode is how this daemon gets new versions (TON-198): auto (it updates itself),
	// desktop (the desktop app updates it), off (TON618_DAEMON_AUTO_UPDATE=0), managed (a
	// package manager, or a directory it can't write), dev (a development build) or terminal (a
	// foreground run). Empty for daemons from before self-update; only "auto" accepts
	// node.update_check.
	UpdateMode string `json:"updateMode,omitempty"`
	// StreamResume: this daemon numbers stream messages and continues streams after a reconnect
	// (TON-374). StreamGraceMS is how long it keeps their processes without a connection.
	StreamResume  bool  `json:"streamResume,omitempty"`
	StreamGraceMS int64 `json:"streamGraceMs,omitempty"`
	// ResumeServerID: this connection is for the streams of that server process only (one that
	// drains). Another process passes the connection on to it or answers unknown_server.
	ResumeServerID string `json:"resumeServerId,omitempty"`
	// DaemonInstance names this daemon process. A start that was sent to one process and not
	// confirmed is never sent to another: it may have run.
	DaemonInstance string `json:"daemonInstance,omitempty"`
	// StreamAdopt: the daemon keeps a journal of durable processes, so another server process can
	// take them over.
	StreamAdopt bool `json:"streamAdopt,omitempty"`
	// Drops is this daemon's own record of lost connections.
	Drops *ConnectionDrops `json:"drops,omitempty"`
}

// UpdateCheckPayload is node.update_check (server → daemon).
type UpdateCheckPayload struct {
	// RequestedBy is the user who asked (logged on the device).
	RequestedBy string `json:"requestedBy,omitempty"`
}

// UpdateCheckResultPayload is the daemon's immediate answer to node.update_check.
type UpdateCheckResultPayload struct {
	Accepted bool   `json:"accepted"`
	Mode     string `json:"mode,omitempty"`
	// State is what the daemon is doing now: checking, or installed (a new version is in place
	// and the daemon restarts on it once no agent is running).
	State   string `json:"state,omitempty"`
	Version string `json:"version,omitempty"`
	Message string `json:"message,omitempty"`
}

// MetricsPayload is a periodic resource sample from a daemon (machine mode: cgroup v2 of the
// container; other modes: host totals).
type MetricsPayload struct {
	TS             string  `json:"ts"`
	CPUPercent     float64 `json:"cpuPercent"`
	MemUsedBytes   int64   `json:"memUsedBytes"`
	MemLimitBytes  int64   `json:"memLimitBytes"`
	DiskUsedBytes  int64   `json:"diskUsedBytes"`
	DiskTotalBytes int64   `json:"diskTotalBytes"`
	Processes      int     `json:"processes"`
	OOMKills       int64   `json:"oomKills"`
	NetRxBytes     int64   `json:"netRxBytes"`
	NetTxBytes     int64   `json:"netTxBytes"`
}

// NodeEventPayload is a lifecycle note from a daemon (e.g. "boot.ready", "process.oom").
type NodeEventPayload struct {
	Type string         `json:"type"`
	Data map[string]any `json:"data,omitempty"`
}

// CredentialRequestPayload is a git-credential-helper style request from a machine daemon.
type CredentialRequestPayload struct {
	Protocol string `json:"protocol"` // https
	Host     string `json:"host"`     // github.com
	Path     string `json:"path"`     // owner/repo(.git)
	Purpose  string `json:"purpose"`  // git-credential | gh-api
	ThreadID string `json:"threadId,omitempty"`
	// Action is the daemon's hint: "read" (clone, fetch, gh reads) asks only for read access
	// (the narrowest token); "write" or "" asks for write first, then read.
	Action string `json:"action,omitempty"`
}

// CredentialResultPayload carries short-lived credential material (never persisted on disk
// by the daemon; handed straight to git via the credential helper protocol).
type CredentialResultPayload struct {
	Username  string `json:"username,omitempty"`
	Password  string `json:"password,omitempty"`
	ExpiresAt string `json:"expiresAt,omitempty"`
}

// RegisteredPayload is returned by ton618-server upon accepting registration.
type RegisteredPayload struct {
	Node protocol.NodeInfo `json:"node"`
	// StreamResume, ServerID and Streams (TON-374): the server continues streams, which process
	// it is, and the streams it still holds for this daemon. The daemon stops the others.
	StreamResume bool             `json:"streamResume,omitempty"`
	ServerID     string           `json:"serverId,omitempty"`
	Streams      []StreamPosition `json:"streams,omitempty"`
}

// WireTarget carries a target config to a daemon with its real environment values.
// protocol.ExecutionTarget masks env in JSON (client-facing, TON-108); this conversion drops
// its MarshalJSON so the daemon gets what it needs to run commands.
type WireTarget protocol.ExecutionTarget

// ExecOncePayload asks a remote daemon to execute a command on a specific target config.
type ExecOncePayload struct {
	Target  WireTarget         `json:"target"`
	Request target.ExecRequest `json:"request"`
}

// ExecOnceResultPayload carries buffered command output back from the daemon.
type ExecOnceResultPayload struct {
	Result target.ExecResult `json:"result"`
	// TimedOut: the command ran into Request.Timeout and was stopped.
	TimedOut bool `json:"timedOut,omitempty"`
}

// ExecStreamStartPayload starts a long-lived streaming command on the daemon.
type ExecStreamStartPayload struct {
	Target  WireTarget         `json:"target"`
	Request target.ExecRequest `json:"request"`
	// Once: run it to the end and answer with one node.exec_once.result on the stream, so a
	// setup command survives a lost connection like a turn does. Only for resuming daemons.
	// Request.Timeout is the command's own running time, counted on the device.
	Once bool `json:"once,omitempty"`
}

// StreamChunkPayload carries raw bytes (base64 encoded in JSON) for stdin/stdout/stderr.
type StreamChunkPayload struct {
	Data []byte `json:"data,omitempty"`
	EOF  bool   `json:"eof,omitempty"`
	// Tag names a piece of input (stdin only), see target.TaggedWriter.
	Tag string `json:"tag,omitempty"`
}

// StreamExitPayload notifies the server that a streamed remote process has terminated.
type StreamExitPayload struct {
	ExitCode int    `json:"exitCode"`
	Error    string `json:"error,omitempty"`
}

// ReadFilePayload requests an allowlisted host file from the daemon.
type ReadFilePayload struct {
	Path string `json:"path"`
}

// ReadFileResultPayload carries file bytes back from the daemon.
type ReadFileResultPayload struct {
	Data []byte `json:"data"`
}

// HTTPGetLocalPayload requests a localhost-scoped HTTP GET on the daemon host.
type HTTPGetLocalPayload struct {
	URL string `json:"url"`
}

// HTTPGetLocalResultPayload carries the HTTP status code and body back from the daemon.
type HTTPGetLocalResultPayload struct {
	StatusCode int    `json:"statusCode"`
	Body       []byte `json:"body"`
}

// HTTPProxyHeadPayload carries the HTTP status code and response headers starting a streamed proxy response.
type HTTPProxyHeadPayload struct {
	StatusCode int               `json:"statusCode"`
	Headers    map[string]string `json:"headers,omitempty"`
}

// HTTPProxyChunkPayload carries a streamed chunk of response body bytes (base64 in JSON).
type HTTPProxyChunkPayload struct {
	Data []byte `json:"data,omitempty"`
}

// HTTPProxyEndPayload signals the end of a streamed proxy response, optionally with an error.
type HTTPProxyEndPayload struct {
	Error string `json:"error,omitempty"`
}

// DiscoverDockerResultPayload carries discovered Docker containers on the daemon host.
type DiscoverDockerResultPayload struct {
	Containers []protocol.DockerContainerInfo `json:"containers"`
}

func marshalFrame(id, typ string, payload any, errMsg string) (Frame, error) {
	var raw json.RawMessage
	if payload != nil {
		b, err := json.Marshal(payload)
		if err != nil {
			return Frame{}, err
		}
		raw = b
	}
	return Frame{
		ID:      id,
		Type:    typ,
		Payload: raw,
		Error:   errMsg,
	}, nil
}

// config returns the target config the daemon builds a target from.
func (t WireTarget) config() protocol.ExecutionTarget { return protocol.ExecutionTarget(t) }
