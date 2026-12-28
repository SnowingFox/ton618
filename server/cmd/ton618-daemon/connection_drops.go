package main

import (
	"errors"
	"strings"
	"time"

	"github.com/gorilla/websocket"

	"github.com/SnowingFox/ton618/server/internal/node"
)

// maxRecordedDrops bounds the record in the state file.
const maxRecordedDrops = 200

// connectionDrop is one lost connection, kept in the state file for 24 hours.
type connectionDrop struct {
	At     time.Time `json:"at"`
	Reason string    `json:"reason"`
}

func recentDrops(drops []connectionDrop, now time.Time) []connectionDrop {
	kept := make([]connectionDrop, 0, len(drops))
	for _, d := range drops {
		if now.Sub(d.At) < 24*time.Hour {
			kept = append(kept, d)
		}
	}
	if len(kept) > maxRecordedDrops {
		kept = kept[len(kept)-maxRecordedDrops:]
	}
	return kept
}

func summarizeDrops(drops []connectionDrop, now time.Time) *node.ConnectionDrops {
	drops = recentDrops(drops, now)
	if len(drops) == 0 {
		return nil
	}
	last := drops[len(drops)-1]
	return &node.ConnectionDrops{Last24h: len(drops), LastAt: last.At.UTC().Format(time.RFC3339), LastReason: last.Reason}
}

// dropReason says in plain words why a connection was lost.
func dropReason(err error) string {
	if err == nil {
		return "unknown"
	}
	var closed *websocket.CloseError
	if errors.As(err, &closed) && closed.Code != websocket.CloseAbnormalClosure {
		if text := strings.TrimSpace(closed.Text); text != "" {
			return text
		}
		return "closed by the server or a proxy"
	}
	msg := err.Error()
	switch {
	case strings.HasPrefix(msg, "nothing from the server") ||
		strings.Contains(msg, "did not answer heartbeat probe") ||
		strings.Contains(msg, "didn't survive a sleep"):
		return "no answer (sleep or network change)"
	case strings.Contains(msg, "timed out") || strings.Contains(msg, "timeout"):
		return "the network timed out"
	case strings.Contains(msg, "unexpected EOF") || strings.Contains(msg, "reset by peer") || strings.Contains(msg, "broken pipe"):
		return "cut without a reason"
	}
	return msg
}
