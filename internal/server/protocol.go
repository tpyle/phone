package server

import (
	"errors"

	"github.com/tpyle/phone/internal/game"
	"github.com/tpyle/phone/internal/room"
)

// Types of [ClientMessage]. TypePing always works, the next group only before the
// device has a seat, and the last only after.
const (
	TypePing = "ping" // ask for a reply, to find out if the connection works

	TypeCreate = "create" // Name, Token: open a room
	TypeJoin   = "join"   // Code, Name, Token: take a new seat, or one already held
	TypeResume = "resume" // Code, Token: return to a seat
	TypeLook   = "look"   // Code: ask for a TypeRoom message
	TypeClaim  = "claim"  // Code, Player, Token: ask the host for a seat

	TypeStart        = "start"
	TypeSetMaxRounds = "set_max_rounds" // MaxRounds
	TypeSubmit       = "submit"         // Turn, Content
	TypeDraft        = "draft"          // Turn, Content
	TypeSkip         = "skip"           // Turn, Player
	TypeRevealNext   = "reveal_next"
	TypeGetChain     = "get_chain" // Chain: ask for a TypeChain message
	TypePlayAgain    = "play_again"
	TypeRemove       = "remove" // Player
	TypeLeave        = "leave"
	TypeAnswerClaim  = "answer_claim" // Claim, Approve
)

// ClientMessage is a request from a device. Type decides which of the other
// fields are used.
type ClientMessage struct {
	Type string `json:"type"`
	// ID is repeated in the direct reply to this message.
	ID int64 `json:"id,omitempty"`

	Code      string        `json:"code,omitempty"`
	Name      string        `json:"name,omitempty"`
	Token     string        `json:"token,omitempty"`
	Player    game.PlayerID `json:"player,omitempty"`
	Turn      game.TurnID   `json:"turn,omitzero"`
	Content   game.Content  `json:"content,omitzero"`
	MaxRounds int           `json:"max_rounds,omitempty"`
	Chain     int           `json:"chain,omitempty"`
	Claim     string        `json:"claim,omitempty"`
	Approve   bool          `json:"approve,omitempty"`
}

// Types of [ServerMessage]. The first group replies to a request, and the
// second is sent whenever there is something new.
const (
	TypeOK    = "ok"    // the request succeeded
	TypeError = "error" // Error, Message: the request failed
	TypeRoom  = "room"  // Room: reply to TypeLook
	TypeChain = "chain" // Chain: reply to TypeGetChain

	TypeJoined = "joined" // Code, Player: the device now has a seat
	TypeView   = "view"   // View, Claims: the complete current state
)

// ServerMessage is a message to a device.
type ServerMessage struct {
	Type string `json:"type"`
	ID   int64  `json:"id,omitempty"`

	// Error is a stable identifier, and Message explains it in English.
	Error   string `json:"error,omitempty"`
	Message string `json:"message,omitempty"`

	Code   string        `json:"code,omitempty"`
	Player game.PlayerID `json:"player,omitempty"`
	Room   *room.Info    `json:"room,omitempty"`
	View   *game.View    `json:"view,omitempty"`
	Claims []room.Claim  `json:"claims,omitempty"`

	Chain *game.ChainView `json:"chain,omitempty"`
}

// StatusEnded is the websocket close code for sessions that ended on purpose.
// The close reason is an error identifier. Devices must not reconnect on their
// own after it, but should after any other close code.
const StatusEnded = 4000

var (
	errBadMessage  = errors.New("message not understood")
	errRateLimited = errors.New("too many attempts, try again in a minute")
)

// errorCodes maps errors to the identifiers used in the protocol.
var errorCodes = []struct {
	err  error
	code string
}{
	{errBadMessage, "bad_message"},
	{errRateLimited, "rate_limited"},

	{room.ErrNoRoom, "no_room"},
	{room.ErrNoSeat, "no_seat"},
	{room.ErrInvalidToken, "invalid_token"},
	{room.ErrServerFull, "server_full"},
	{room.ErrSeatInUse, "seat_in_use"},
	{room.ErrHasSeat, "has_seat"},
	{room.ErrTooManyClaims, "too_many_claims"},
	{room.ErrPending, "pending"},
	{room.ErrClosed, "closed"},
	{room.ErrReplaced, "replaced"},
	{room.ErrRemoved, "removed"},
	{room.ErrClaimDenied, "claim_denied"},
	{room.ErrShuttingDown, "shutting_down"},

	{game.ErrWrongPhase, "wrong_phase"},
	{game.ErrUnknownPlayer, "unknown_player"},
	{game.ErrNameTaken, "name_taken"},
	{game.ErrInvalidName, "invalid_name"},
	{game.ErrGameFull, "game_full"},
	{game.ErrNotEnoughPlayers, "not_enough_players"},
	{game.ErrNotHost, "not_host"},
	{game.ErrStaleTurn, "stale_turn"},
	{game.ErrEmptyContent, "empty_content"},
	{game.ErrInvalidContent, "invalid_content"},
	{game.ErrCannotSkip, "cannot_skip"},
	{game.ErrNotRevealed, "not_revealed"},
	{game.ErrInvalidConfig, "invalid_config"},
}

func errorCode(err error) string {
	for _, e := range errorCodes {
		if errors.Is(err, e.err) {
			return e.code
		}
	}
	return "internal"
}
