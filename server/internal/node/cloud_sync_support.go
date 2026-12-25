package node

import (
	"context"
	"errors"
	"time"

	"github.com/SnowingFox/ton618/server/internal/cloudsync"
	"github.com/SnowingFox/ton618/server/internal/selfupdate"
)

// lastWithoutCloudSync is the last published daemon from before node.cloud_sync (#164). It drops the request without a word,
// so a caller would wait for its whole time.
var lastWithoutCloudSync = selfupdate.Version{Major: 0, Minor: 2, Patch: 1}

// cloudSyncAnswerTime is how long a daemon has to answer the harmless question of CloudSyncProblem.
var cloudSyncAnswerTime = 5 * time.Second

// CloudSyncProblem says at once why a device can't hand work over, "" when it can (TON-372). Ask it before a request that may
// take minutes. A published version is known; a build of somebody's own is asked to close a transfer that doesn't exist, which
// every daemon that knows the request answers.
func CloudSyncProblem(ctx context.Context, rt CloudSyncRuntime) string {
	if n, ok := rt.(NodeRuntime); ok {
		if version := n.Info().Version; selfupdate.IsRelease(version) {
			if v, _ := selfupdate.Parse(version); selfupdate.Compare(v, lastWithoutCloudSync) <= 0 {
				return "ton618 there is too old for this (" + version + "). Update it on that computer first"
			}
		}
	}
	asked, cancel := context.WithTimeout(ctx, cloudSyncAnswerTime)
	defer cancel()
	_, err := rt.CloudSync(asked, cloudsync.Request{Action: "close"})
	if err != nil && ctx.Err() == nil && errors.Is(asked.Err(), context.DeadlineExceeded) {
		return "ton618 there doesn't answer. It may need an update on that computer"
	}
	return "" // it answered, or the connection is gone and the request itself will say so
}
