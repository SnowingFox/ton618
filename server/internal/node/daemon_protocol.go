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

	FrameReadFile       = "node.read_file"
	FrameReadFileResult = "node.read_file.result"

	FrameHTTPGetLocal       = "node.http_get_local"
	FrameHTTPGetLocalResult = "node.http_get_local.result"

	FrameHTTPProxy       = "node.http_proxy"
	FrameHTTPProxyResult = "node.http_proxy.result"

	FrameDiscoverSSH       = "node.discover_ssh"
	FrameDiscoverSSHResult = "node.discover_ssh.result"

	FrameDiscoverDocker       = "node.discover_docker"
	FrameDiscoverDockerResult = "node.discover_docker.result"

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
}

// RegisteredPayload is returned by ton618-server upon accepting registration.
type RegisteredPayload struct {
	Node protocol.NodeInfo `json:"node"`
}

// ExecOncePayload asks a remote daemon to execute a command on a specific target config.
type ExecOncePayload struct {
	Target  protocol.ExecutionTarget `json:"target"`
	Request target.ExecRequest       `json:"request"`
}

// ExecOnceResultPayload carries buffered command output back from the daemon.
type ExecOnceResultPayload struct {
	Result target.ExecResult `json:"result"`
}

// ExecStreamStartPayload starts a long-lived streaming command on the daemon.
type ExecStreamStartPayload struct {
	Target  protocol.ExecutionTarget `json:"target"`
	Request target.ExecRequest       `json:"request"`
}

// StreamChunkPayload carries raw bytes (base64 encoded in JSON) for stdin/stdout/stderr.
type StreamChunkPayload struct {
	Data []byte `json:"data,omitempty"`
	EOF  bool   `json:"eof,omitempty"`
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

// DiscoverSSHResultPayload carries discovered SSH hosts from ~/.ssh/config on the daemon host.
type DiscoverSSHResultPayload struct {
	Hosts []protocol.SSHConfigHost `json:"hosts"`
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
