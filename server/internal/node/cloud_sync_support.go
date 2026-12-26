package node

import (
	"context"
	"time"

	"github.com/SnowingFox/ton618/server/internal/cloudsync"
	"github.com/SnowingFox/ton618/server/internal/protocol"
)

// CapabilityCloudSync is advertised by a daemon that can hand local work over and take it back (node.cloud_sync). One without
// it drops the request and never answers, so it is not asked at all (TON-372).
const CapabilityCloudSync = "cloud-sync"

// CapabilityGitReturn is advertised by a daemon that can put Git work back into the folder it left (cloudsync.GitReturn).
const CapabilityGitReturn = "git-return"

// CloudSyncUpdate is how the person gets a ton618 on that computer that can do it, "" when it can already.
func CloudSyncUpdate(info protocol.NodeInfo) string {
	if HasCapability(info, CapabilityCloudSync) {
		return ""
	}
	switch mode := info.UpdateMode; {
	case mode == "auto":
		return "Update it from Devices"
	case mode == "desktop", mode == "" && info.RunsAs == "desktop":
		return "Update the ton618 app on it"
	case mode == "off", mode == "terminal":
		return "Run ton618-daemon update on it"
	case mode == "managed":
		return "Update it with the package manager there"
	case mode == "dev":
		return "It runs a development build, so build it again"
	}
	return "Run the install command from Add a device on it once"
}

// Each request to a person's device ends in time, whatever time its caller has. Packing and unpacking read a whole folder.
var (
	deviceWorkTime   = 2 * time.Minute
	deviceAnswerTime = 30 * time.Second
)

// DeviceCloudSync is a device whose cloud sync requests have these limits.
type DeviceCloudSync struct {
	NodeRuntime
	sync CloudSyncRuntime
}

// OnDevice returns rt with the limits. ok is false for a kind of device that can't do it, such as an SSH host.
func OnDevice(rt NodeRuntime) (d DeviceCloudSync, ok bool) {
	sync, ok := rt.(CloudSyncRuntime)
	return DeviceCloudSync{rt, sync}, ok
}

func (d DeviceCloudSync) CloudSync(ctx context.Context, q cloudsync.Request) (cloudsync.Response, error) {
	limit := deviceAnswerTime
	if q.Action == "pack" || q.Action == "finish" {
		limit = deviceWorkTime
	}
	ctx, cancel := context.WithTimeout(ctx, limit)
	defer cancel()
	return d.sync.CloudSync(ctx, q)
}
