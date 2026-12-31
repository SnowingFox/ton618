package api

import (
	"testing"

	"github.com/SnowingFox/ton618/server/internal/db"
	"github.com/SnowingFox/ton618/server/internal/protocol"
)

// Who only reads a thread learns that files are only in its sandbox, but neither their names nor why (TON-639).
func TestReadersLearnThatFilesAreLeftWithoutTheirNames(t *testing.T) {
	for name, tc := range map[string]struct {
		in   protocol.CloudSandbox
		want string
	}{
		"all but .env is pushed": {protocol.CloudSandbox{StateReason: protocol.CloudStateWaits, Pushed: db.CloudPushedAll, Files: []string{".env"}, FilesCount: 1, Error: "Everything but .env"}, protocol.CloudStateLeftOut},
		"all is pushed":          {protocol.CloudSandbox{StateReason: protocol.CloudStateWaits, Pushed: db.CloudPushedAll}, protocol.CloudStateWaits},
		"work isn't pushed":      {protocol.CloudSandbox{StateReason: protocol.CloudStateWaits, Pushed: db.CloudPushedNot, Files: []string{".env"}, FilesCount: 1, Error: "Everything but .env"}, protocol.CloudStateWaits},
		"a push failed":          {protocol.CloudSandbox{StateReason: protocol.CloudStateNotPushed, Pushed: db.CloudPushedNot, SaveReason: "secret", Error: "Not pushed: secret"}, protocol.CloudStateNotPushed},
	} {
		if out := stateOnly(tc.in); out.StateReason != tc.want || out.Pushed != tc.in.Pushed || out.Files != nil || out.FilesCount != 0 || out.SaveReason != "" || out.Error != "" {
			t.Errorf("%s: %+v", name, out)
		}
	}
}
