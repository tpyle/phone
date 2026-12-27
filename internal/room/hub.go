// Package room connects devices to games.
//
// A [Hub] holds rooms, which are found by a short code. Each room runs one
// [game.Game] and gives every player a seat. A seat is held by whoever knows
// its token, a secret that the device generates before it joins. Since the
// device knows the token before the server does, it can safely repeat a join
// whose reply was lost.
//
// A [Session] is one connection to a seat. Sessions come and go, and the seat
// stays. Someone who lost their token can ask for their seat with [Hub.Claim],
// which the host has to approve.
//
// The package is independent of the transport. All exported methods are safe
// for concurrent use.
package room

import (
	"crypto/rand"
	"crypto/sha256"
	"errors"
	"fmt"
	"log/slog"
	"strings"
	"sync"
	"time"

	"github.com/tpyle/phone/internal/game"
)

// Errors returned by this package, besides those of package game.
var (
	ErrNoRoom        = errors.New("no such room")
	ErrNoSeat        = errors.New("no seat for this device")
	ErrInvalidToken  = errors.New("invalid token")
	ErrServerFull    = errors.New("too many rooms")
	ErrSeatInUse     = errors.New("that player is connected")
	ErrHasSeat       = errors.New("this device already has a seat")
	ErrTooManyClaims = errors.New("too many requests to take over a seat")
	ErrPending       = errors.New("waiting for the host to approve")
)

// Reasons for the end of a session, as returned by [Session.Err].
var (
	ErrClosed       = errors.New("session closed")
	ErrReplaced     = errors.New("connected from elsewhere")
	ErrRemoved      = errors.New("no longer in the game")
	ErrClaimDenied  = errors.New("the host said no")
	ErrShuttingDown = errors.New("server is shutting down")
)

const (
	// MinTokenLen and MaxTokenLen bound the length of a seat token in bytes.
	MinTokenLen = 32
	MaxTokenLen = 128

	// CodeLen is the length of a room code.
	CodeLen = 5
	// codeAlphabet leaves out letters that look or sound like others, and
	// vowels, so that codes do not form words.
	codeAlphabet = "BCDFGHJKMNPQRSTVWXZ"

	maxClaims = 8
)

// Config holds the settings of a [Hub].
type Config struct {
	Game game.Config
	// MaxRooms limits the number of rooms that exist at once.
	MaxRooms int
	// IdleTTL is how long a room is kept while nobody is connected.
	IdleTTL time.Duration
	// SaveDelay is how long changes are collected before they are saved. A
	// crash loses at most the changes of about this period.
	SaveDelay time.Duration
}

// DefaultConfig returns the standard settings.
func DefaultConfig() Config {
	return Config{Game: game.DefaultConfig(), MaxRooms: 1000, IdleTTL: 2 * time.Hour, SaveDelay: time.Second}
}

// Store keeps rooms across restarts. The hub calls its methods one at a time.
type Store interface {
	// Load returns the data of all saved rooms by their code.
	Load() (map[string][]byte, error)
	// Save stores the data of a room, replacing what was stored for the code.
	Save(code string, data []byte) error
	// Delete removes a room. Deleting an unknown room is not an error.
	Delete(code string) error
}

// Hub is a collection of rooms. Create one with [NewHub].
type Hub struct {
	cfg     Config
	shuffle game.Shuffler
	store   Store // nil if rooms are not saved

	wake    chan struct{} // tells the saving goroutine that unsaved is not empty
	stop    chan struct{} // tells it to finish
	stopped chan struct{} // closed when it has

	// mu may be acquired while holding a Room's mu, but not the reverse.
	mu     sync.Mutex
	rooms  map[string]*Room
	closed bool
	// unsaved lists rooms that changed or ended, in the order in which that
	// happened. Room.unsaved says whether a room is in it.
	unsaved []*Room
}

// NewHub returns a hub with the rooms found in store, in which nobody is
// connected yet. Saved rooms that cannot be used are logged and deleted. If
// store is nil, rooms are only kept in memory. shuffle must be safe for
// concurrent use. The hub must be closed to save the latest changes.
func NewHub(cfg Config, shuffle game.Shuffler, store Store) (*Hub, error) {
	h := &Hub{
		cfg:     cfg,
		shuffle: shuffle,
		store:   store,
		wake:    make(chan struct{}, 1),
		stop:    make(chan struct{}),
		stopped: make(chan struct{}),
		rooms:   map[string]*Room{},
	}
	if store == nil {
		close(h.stopped)
		return h, nil
	}
	saved, err := store.Load()
	if err != nil {
		return nil, fmt.Errorf("load rooms: %w", err)
	}
	for code, data := range saved {
		r, err := restoreRoom(h, code, data)
		if err != nil {
			slog.Error("dropping unusable room", "error", err)
			if err := store.Delete(code); err != nil {
				return nil, fmt.Errorf("delete room: %w", err)
			}
			continue
		}
		h.rooms[code] = r
	}
	// Rooms can expire from here on, which needs the lock.
	h.mu.Lock()
	rooms := h.list()
	h.mu.Unlock()
	for _, r := range rooms {
		r.resumeExpiry()
	}
	go h.saveLoop()
	return h, nil
}

// Create opens a room and seats its first player, who becomes the host.
func (h *Hub) Create(name, token string) (*Session, error) {
	key, err := hashToken(token)
	if err != nil {
		return nil, err
	}
	g, err := game.New(h.cfg.Game, h.shuffle)
	if err != nil {
		return nil, err
	}
	r := &Room{hub: h, game: g, seats: map[game.PlayerID]*seat{}}
	s, err := r.join(name, key)
	if err != nil {
		return nil, err
	}

	h.mu.Lock()
	defer h.mu.Unlock()
	if h.closed {
		return nil, ErrShuttingDown
	}
	if len(h.rooms) >= h.cfg.MaxRooms {
		return nil, ErrServerFull
	}
	for r.code == "" || h.rooms[r.code] != nil {
		r.code = newCode()
	}
	h.rooms[r.code] = r
	h.markUnsaved(r)
	return s, nil
}

// Join takes a new seat in a room. If token already holds a seat there, Join
// connects to that one and ignores name.
func (h *Hub) Join(code, name, token string) (*Session, error) {
	key, err := hashToken(token)
	if err != nil {
		return nil, err
	}
	r, err := h.room(code)
	if err != nil {
		return nil, err
	}
	return r.join(name, key)
}

// Resume connects to the seat that token holds. It returns [ErrNoSeat] whether
// or not the room exists, so that it cannot be used to search for rooms.
func (h *Hub) Resume(code, token string) (*Session, error) {
	key, err := hashToken(token)
	if err != nil {
		return nil, err
	}
	r, err := h.room(code)
	if err != nil {
		return nil, ErrNoSeat
	}
	return r.resume(key)
}

// Claim asks to take over the seat of a disconnected player. The session it
// returns is pending: its methods fail with [ErrPending] until the host agrees,
// which is announced on [Session.Updates]. If the host declines or the player
// returns, the session ends. Approval invalidates the seat's previous token.
func (h *Hub) Claim(code string, player game.PlayerID, token string) (*Session, error) {
	key, err := hashToken(token)
	if err != nil {
		return nil, err
	}
	r, err := h.room(code)
	if err != nil {
		return nil, err
	}
	return r.claim(player, key)
}

// Info is what someone who knows a room's code can see without a seat.
type Info struct {
	Phase game.Phase `json:"phase"`
	// Away lists the disconnected players, whose seats can be claimed.
	Away []AwayPlayer `json:"away"`
}

// AwayPlayer is a disconnected player.
type AwayPlayer struct {
	ID   game.PlayerID `json:"id"`
	Name string        `json:"name"`
}

// Look describes a room.
func (h *Hub) Look(code string) (Info, error) {
	r, err := h.room(code)
	if err != nil {
		return Info{}, err
	}
	return r.info()
}

// Close ends all sessions with [ErrShuttingDown] and saves all rooms. The store
// is not used after Close returns.
func (h *Hub) Close() {
	h.mu.Lock()
	first := !h.closed
	h.closed = true
	rooms := h.list()
	h.mu.Unlock()
	if !first {
		<-h.stopped
		return
	}
	for _, r := range rooms {
		r.shutDown()
	}
	close(h.stop)
	<-h.stopped
}

// list returns all rooms. It requires h.mu to be held.
func (h *Hub) list() []*Room {
	rooms := make([]*Room, 0, len(h.rooms))
	for _, r := range h.rooms {
		rooms = append(rooms, r)
	}
	return rooms
}

func (h *Hub) room(code string) (*Room, error) {
	code = strings.ToUpper(strings.TrimSpace(code))
	h.mu.Lock()
	defer h.mu.Unlock()
	if r := h.rooms[code]; r != nil {
		return r, nil
	}
	return nil, ErrNoRoom
}

// forget removes a room that ended.
func (h *Hub) forget(r *Room) {
	h.mu.Lock()
	defer h.mu.Unlock()
	if h.rooms[r.code] == r {
		delete(h.rooms, r.code)
		h.markUnsaved(r)
	}
}

// newCode returns a random room code.
func newCode() string {
	// Bytes at or above limit are discarded, as they would favor some letters.
	const limit = 256 - 256%len(codeAlphabet)
	code := make([]byte, 0, CodeLen)
	var b [1]byte
	for len(code) < CodeLen {
		_, _ = rand.Read(b[:]) // never fails
		if int(b[0]) < limit {
			code = append(code, codeAlphabet[int(b[0])%len(codeAlphabet)])
		}
	}
	return string(code)
}

// tokenKey is the hash under which a token is stored.
type tokenKey [sha256.Size]byte

func hashToken(token string) (tokenKey, error) {
	if len(token) < MinTokenLen || len(token) > MaxTokenLen {
		return tokenKey{}, ErrInvalidToken
	}
	return sha256.Sum256([]byte(token)), nil
}
