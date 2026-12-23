package api

import (
	"errors"
	"net/http"

	"github.com/SnowingFox/ton618/server/internal/connectors"
	"github.com/SnowingFox/ton618/server/internal/db"
	"github.com/SnowingFox/ton618/server/internal/protocol"
)

// writeReplyResult answers a reply to an external conversation, or its retry. notFound is the message for
// db.ErrNotFound.
func writeReplyResult(w http.ResponseWriter, res protocol.ConnectorReplyResult, err error, notFound string) {
	var incomplete *connectors.ReplyIncomplete
	switch {
	case err == nil:
		writeJSON(w, http.StatusOK, res)
	case errors.As(err, &incomplete):
		writeJSON(w, http.StatusBadGateway, map[string]any{"code": "reply_incomplete", "error": err.Error(), "message": err.Error(), "replyId": incomplete.ReplyID})
	case errors.Is(err, db.ErrNotFound):
		writeError(w, http.StatusNotFound, "not_found", notFound)
	case errors.Is(err, connectors.ErrConnectorDisabled):
		writeError(w, http.StatusConflict, "connector_disabled", err.Error())
	case errors.Is(err, db.ErrChatReplyRunning):
		writeError(w, http.StatusConflict, "reply_running", err.Error())
	default:
		writeError(w, http.StatusBadGateway, "reply_failed", err.Error())
	}
}
