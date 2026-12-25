package api

import (
	"errors"
	"net/http"

	"github.com/SnowingFox/ton618/server/internal/db"
	"github.com/SnowingFox/ton618/server/internal/protocol"
	"github.com/SnowingFox/ton618/server/internal/turn"
)

// writeSendTurnError maps a SendOrSteer / SendOrQueue failure to its HTTP error.
func writeSendTurnError(w http.ResponseWriter, err error) {
	switch {
	case errors.Is(err, db.ErrNotFound):
		writeError(w, http.StatusNotFound, "not_found", "thread not found")
	case errors.Is(err, turn.ErrSenderNotDeviceOwner):
		writeError(w, http.StatusForbidden, errCodePersonalDevice, personalDeviceMessage)
	case errors.Is(err, turn.ErrSideThreadHarnessLocked):
		writeError(w, http.StatusBadRequest, "side_thread_harness_locked", err.Error())
	case errors.Is(err, turn.ErrParentThreadUnavailable):
		writeError(w, http.StatusConflict, "parent_thread_unavailable", err.Error())
	case errors.Is(err, turn.ErrWorkstreamNotMember):
		writeError(w, http.StatusForbidden, protocol.ErrCodeWorkstreamNotMember, err.Error())
	case errors.Is(err, turn.ErrWaitsWithoutFiles):
		writeError(w, http.StatusConflict, "waits_without_files", err.Error())
	case errors.Is(err, turn.ErrNeedsPerson):
		writeError(w, http.StatusConflict, "needs_person", err.Error())
	case errors.Is(err, turn.ErrWorkstreamCloudOnly):
		writeError(w, http.StatusBadRequest, protocol.ErrCodeWorkstreamCloudOnly, protocol.WorkstreamCloudOnlyMessage)
	case errors.Is(err, db.ErrQueueFull):
		writeError(w, http.StatusTooManyRequests, "queue_full", err.Error())
	case errors.Is(err, turn.ErrPlanNeedsIdle):
		writeError(w, http.StatusConflict, "plan_needs_idle", err.Error())
	case errors.Is(err, turn.ErrTurnAlreadyActive):
		writeTurnBusy(w, err)
	case db.Away(err):
		writeError(w, http.StatusServiceUnavailable, errCodeDatabaseAway, databaseAwayMessage)
	default:
		writeError(w, http.StatusInternalServerError, "start_turn_failed", err.Error())
	}
}
