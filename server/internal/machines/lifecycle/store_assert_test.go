package lifecycle_test

import (
	"github.com/SnowingFox/ton618/server/internal/db"
	"github.com/SnowingFox/ton618/server/internal/machines/lifecycle"
)

// *db.DB is the production Store.
var _ lifecycle.Store = (*db.DB)(nil)
