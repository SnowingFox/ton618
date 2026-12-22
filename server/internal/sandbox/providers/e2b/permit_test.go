package e2b_test

import (
	"github.com/SnowingFox/ton618/server/internal/db"
	"github.com/SnowingFox/ton618/server/internal/protocol"
	"github.com/SnowingFox/ton618/server/internal/sandbox"
)

// permitOn is the permit to delete a sandbox, as a row carries it.
func permitOn(ref string) sandbox.EndPermit {
	p, err := sandbox.PermitOf(db.CloudSandboxRow{State: protocol.CloudSandboxKilling, ProviderRef: ref, EndPermit: db.CloudPermitUnused, EndPermitRef: ref})
	if err != nil {
		panic(err)
	}
	return p
}
