package checkpoint_test

import (
	"github.com/SnowingFox/ton618/server/internal/checkpoint"
	"github.com/SnowingFox/ton618/server/internal/db"
)

// *db.DB is the production Store.
var _ checkpoint.Store = (*db.DB)(nil)
