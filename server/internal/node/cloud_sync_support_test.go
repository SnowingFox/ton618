package node

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/SnowingFox/ton618/server/internal/cloudsync"
	"github.com/SnowingFox/ton618/server/internal/protocol"
)

// What counts is what the daemon announces. Its version says nothing: people run their own builds.
func TestCloudSyncIsWhatTheDaemonAnnounces(t *testing.T) {
	for _, c := range []struct {
		info protocol.NodeInfo
		want string
	}{
		{protocol.NodeInfo{Version: "v0.2.1", Capabilities: []string{"local", CapabilityCloudSync}}, ""},
		{protocol.NodeInfo{Version: "v9.0.0", Capabilities: []string{"local"}}, "install command"},
		{protocol.NodeInfo{RunsAs: "service"}, "install command"}, // v0.2.1 announces no update mode
		{protocol.NodeInfo{RunsAs: "desktop"}, "ton618 app"},
		{protocol.NodeInfo{UpdateMode: "desktop"}, "ton618 app"},
		{protocol.NodeInfo{UpdateMode: "auto"}, "from Devices"},
		{protocol.NodeInfo{UpdateMode: "off"}, "ton618-daemon update"},
		{protocol.NodeInfo{UpdateMode: "terminal"}, "ton618-daemon update"},
		{protocol.NodeInfo{UpdateMode: "managed"}, "package manager"},
		{protocol.NodeInfo{UpdateMode: "dev"}, "development build"},
	} {
		if got := CloudSyncUpdate(c.info); (c.want == "") != (got == "") || !strings.Contains(got, c.want) {
			t.Errorf("%+v: %q, want %q", c.info, got, c.want)
		}
	}
}

// A paired device and the server's own computer announce it.
func TestADeviceAnnouncesCloudSync(t *testing.T) {
	_, _, remote := startTestDaemonOnHub(t, DaemonConfig{})
	for name, info := range map[string]protocol.NodeInfo{"a paired device": remote.Info(), "the server's own": NewEmbeddedLocalNode("n", "w", "", t.TempDir()).Info()} {
		if CloudSyncUpdate(info) != "" {
			t.Errorf("%s: %v", name, info.Capabilities)
		}
	}
}

type silentDevice struct{ NodeRuntime }

func (silentDevice) CloudSync(ctx context.Context, _ cloudsync.Request) (cloudsync.Response, error) {
	<-ctx.Done()
	return cloudsync.Response{}, ctx.Err()
}

// A device that stops answering in the middle doesn't hold the thread, although the thread has more time.
func TestARequestToADeviceEndsInTime(t *testing.T) {
	work, answer := deviceWorkTime, deviceAnswerTime
	deviceWorkTime, deviceAnswerTime = 60*time.Millisecond, 20*time.Millisecond
	t.Cleanup(func() { deviceWorkTime, deviceAnswerTime = work, answer })
	d, ok := OnDevice(silentDevice{})
	if !ok {
		t.Fatal("not a device")
	}
	ctx, cancel := context.WithTimeout(t.Context(), time.Hour)
	defer cancel()
	for _, action := range []string{"pack", "read", "receive", "write", "finish", "close"} {
		begun := time.Now()
		if _, err := d.CloudSync(ctx, cloudsync.Request{Action: action}); !errors.Is(err, context.DeadlineExceeded) || time.Since(begun) > 10*time.Second {
			t.Errorf("%s: %v after %s", action, err, time.Since(begun))
		}
	}
}
