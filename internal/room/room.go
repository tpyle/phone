package room

import (
	"crypto/rand"
	"crypto/subtle"
	"slices"
	"sync"
	"time"

	"github.com/tpyle/phone/internal/game"
)

// Room is a game together with the devices that play it.
type Room struct {
	hub  *Hub
	code string // constant once the room is in the hub

	mu     sync.Mutex
	game   *game.Game
	seats  map[game.PlayerID]*seat
	claims []*claim // oldest first
	closed bool
	ended  bool // closed for good, as opposed to until the next start

	unsaved bool // whether the room is in hub.unsaved; guarded by hub.mu

	turnTimer *time.Timer // fires at the game's next deadline
	idleTimer *time.Timer // set while nobody is connected
	idleSince time.Time
}

// seat is a player's place in a room.
type seat struct {
	key     tokenKey
	session *Session // nil while disconnected
}

// claim is a request to take over a seat.
type claim struct {
	id      string
	key     tokenKey
	session *Session // pending
}

func (r *Room) join(name string, key tokenKey) (*Session, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.closed {
		return nil, ErrNoRoom
	}
	if id, ok := r.holder(key); ok {
		return r.connect(id), nil
	}
	id := game.PlayerID(rand.Text()[:12])
	if err := r.game.Join(id, name); err != nil {
		return nil, err
	}
	r.seats[id] = &seat{key: key}
	return r.connect(id), nil
}

func (r *Room) resume(key tokenKey) (*Session, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	id, ok := r.holder(key)
	if r.closed || !ok {
		return nil, ErrNoSeat
	}
	return r.connect(id), nil
}

func (r *Room) claim(player game.PlayerID, key tokenKey) (*Session, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.closed {
		return nil, ErrNoRoom
	}
	st := r.seats[player]
	switch _, seated := r.holder(key); {
	case seated:
		return nil, ErrHasSeat
	case st == nil:
		return nil, game.ErrUnknownPlayer
	case st.session != nil:
		return nil, ErrSeatInUse
	case len(r.claims) >= maxClaims:
		return nil, ErrTooManyClaims
	}
	s := newSession(r, player)
	r.claims = append(r.claims, &claim{id: rand.Text(), key: key, session: s})
	r.changed()
	return s, nil
}

func (r *Room) info() (Info, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.closed {
		return Info{}, ErrNoRoom
	}
	info := Info{Phase: r.game.Phase(), Away: []AwayPlayer{}}
	for _, p := range r.game.Players(time.Now()) {
		if !p.Connected && !p.Removed {
			info.Away = append(info.Away, AwayPlayer{ID: p.ID, Name: p.Name})
		}
	}
	return info, nil
}

func (r *Room) shutDown() {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.close(ErrShuttingDown)
}

// The methods below require r.mu to be held.

// holder returns the player whose seat has the given key.
func (r *Room) holder(key tokenKey) (game.PlayerID, bool) {
	for id, st := range r.seats {
		if subtle.ConstantTimeCompare(st.key[:], key[:]) == 1 {
			return id, true
		}
	}
	return "", false
}

// connect starts a session for an existing seat, replacing any current one.
func (r *Room) connect(id game.PlayerID) *Session {
	s := newSession(r, id)
	r.attach(s)
	return s
}

// attach makes s the session of its player's seat.
func (r *Room) attach(s *Session) {
	now := time.Now()
	st := r.seats[s.player]
	if st.session != nil {
		// The old connection was probably dead without anyone noticing. Going
		// through a disconnect gives the player their extra time for returning.
		st.session.end(ErrReplaced)
		_ = r.game.Disconnect(s.player, now)
	}
	st.session = s
	// Seats exist only for players of the game, so this cannot fail.
	_ = r.game.Reconnect(s.player, now)
	r.changed()
}

// changed brings everything else in line with the game after it changed, and
// tells all sessions to fetch an update.
func (r *Room) changed() {
	if r.closed {
		return
	}
	connected := false
	for id, st := range r.seats {
		if !r.game.Has(id) {
			if st.session != nil {
				st.session.end(ErrRemoved)
			}
			delete(r.seats, id)
		} else if st.session != nil {
			connected = true
		}
	}
	r.claims = slices.DeleteFunc(r.claims, func(c *claim) bool {
		switch st := r.seats[c.session.player]; {
		case st == nil:
			c.session.end(ErrRemoved)
		case st.session != nil:
			c.session.end(ErrSeatInUse)
		default:
			return false
		}
		return true
	})
	if len(r.seats) == 0 {
		r.close(ErrNoRoom)
		return
	}
	for _, st := range r.seats {
		if st.session != nil {
			st.session.notify()
		}
	}
	r.scheduleTurn()
	r.scheduleExpiry(connected)
	r.save()
}

func (r *Room) scheduleTurn() {
	stop(&r.turnTimer)
	if next, ok := r.game.NextDeadline(); ok {
		r.turnTimer = time.AfterFunc(time.Until(next), r.tick)
	}
}

// tick runs at a deadline. It acquires r.mu itself. A tick that comes too
// early, because the deadline moved while it waited for the lock, does no harm.
func (r *Room) tick() {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.closed {
		return
	}
	if r.game.Tick(time.Now()) {
		r.changed()
	} else {
		r.scheduleTurn()
	}
}

func (r *Room) scheduleExpiry(connected bool) {
	if connected {
		stop(&r.idleTimer)
	} else if r.idleTimer == nil {
		r.idleSince = time.Now()
		r.idleTimer = time.AfterFunc(r.hub.cfg.IdleTTL, r.expire)
	}
}

// expire closes the room if it is still idle. It acquires r.mu itself.
func (r *Room) expire() {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.idleTimer != nil && time.Since(r.idleSince) >= r.hub.cfg.IdleTTL {
		r.close(ErrNoRoom)
	}
}

// close ends all sessions for the given reason and leaves the hub.
func (r *Room) close(reason error) {
	if r.closed {
		return
	}
	r.closed = true
	stop(&r.turnTimer)
	stop(&r.idleTimer)
	for _, st := range r.seats {
		if st.session != nil {
			st.session.end(reason)
		}
	}
	for _, c := range r.claims {
		c.session.end(reason)
	}
	r.claims = nil
	if reason == ErrShuttingDown {
		r.save() // for the clocks to stop at this moment
	} else {
		r.ended = true
		r.hub.forget(r)
	}
}

func stop(t **time.Timer) {
	if *t != nil {
		(*t).Stop()
		*t = nil
	}
}
