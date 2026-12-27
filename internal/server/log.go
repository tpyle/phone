package server

import (
	"errors"
	"log/slog"
	"sync/atomic"
	"time"

	"github.com/coder/websocket"

	"github.com/tpyle/phone/internal/game"
)

// Reasons for the end of a connection, besides the error codes of sessions.
const (
	reasonNoPong = "no_answer"
	reasonLost   = "connection_lost"
	reasonClosed = "device_closed"
	reasonTooBig = "message_too_big"
)

const (
	// maxRefusals limits the log lines that a device without a seat can cause.
	maxRefusals = 5
	// Limits on logged text that comes from devices, in bytes.
	maxLoggedCode  = 16
	maxLoggedAgent = 256
)

// connLog logs the life of one connection. To protect the players, it leaves out
// names, tokens, addresses and content. Network errors contain addresses, so
// they are classified instead of being logged.
type connLog struct {
	log       *slog.Logger
	userAgent string

	refusals int    // used by the receiving goroutine only
	via      string // type of the request that led to the seat; set before it is used

	// since is set when the player is connected. The sending goroutine sets it,
	// and it is read after that goroutine has finished.
	since time.Time

	// reason is the first cause given for the end. The others are consequences.
	reason atomic.Pointer[string]
}

func newConnLog(log *slog.Logger, number int64, userAgent string) *connLog {
	return &connLog{log: log.With("conn", number), userAgent: truncate(userAgent, maxLoggedAgent)}
}

// connected logs that the device has a seat.
func (l *connLog) connected(code string, player game.PlayerID) {
	l.since = time.Now()
	l.log = l.log.With("room", code, "player", player)
	l.log.Info("player connected", "via", l.via, "user_agent", l.userAgent)
}

// refused logs that a request for a seat failed.
func (l *connLog) refused(m ClientMessage, err error) {
	if l.refusals++; l.refusals > maxRefusals {
		return
	}
	l.log.Info("seat refused", "request", truncate(m.Type, maxLoggedCode), "room", truncate(m.Code, maxLoggedCode),
		"reason", errorCode(err), "user_agent", l.userAgent)
}

// ending records why the connection is about to end. It is safe for concurrent
// use.
func (l *connLog) ending(reason string) {
	l.reason.CompareAndSwap(nil, &reason)
}

// disconnected logs the end of the connection if the device had a seat.
func (l *connLog) disconnected() {
	if l.since.IsZero() {
		return
	}
	reason := reasonLost
	if r := l.reason.Load(); r != nil {
		reason = *r
	}
	l.log.Info("player disconnected", "reason", reason, "after", time.Since(l.since).Round(time.Second))
}

// readFailure classifies an error from reading a message.
func readFailure(err error) string {
	switch {
	case errors.Is(err, websocket.ErrMessageTooBig):
		return reasonTooBig
	case websocket.CloseStatus(err) != -1:
		return reasonClosed
	default:
		return reasonLost
	}
}

func truncate(s string, n int) string {
	if len(s) > n {
		return s[:n] + "..."
	}
	return s
}
