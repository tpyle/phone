package room

import (
	"slices"
	"time"

	"github.com/tpyle/phone/internal/game"
)

// Session is one device's connection to a seat. It ends when the device
// disconnects, when the seat is used from elsewhere, or when the player leaves.
type Session struct {
	room    *Room
	player  game.PlayerID
	updates chan struct{} // holds at most one signal
	done    chan struct{}
	err     error // set before done is closed
}

func newSession(r *Room, player game.PlayerID) *Session {
	return &Session{room: r, player: player, updates: make(chan struct{}, 1), done: make(chan struct{})}
}

// Update is everything a device needs to show the current state of the room.
type Update struct {
	Code string
	View game.View
	// Claims lists requests to take over a seat. Only the host receives them.
	Claims []Claim
}

// Claim is a request to take over the seat of a disconnected player.
type Claim struct {
	ID     string        `json:"id"`
	Player game.PlayerID `json:"player"`
}

// Player returns the player this session belongs to.
func (s *Session) Player() game.PlayerID { return s.player }

// Updates returns a channel that signals when [Session.Update] has something
// new. Changes that happen before the signal is received are combined into one,
// so a slow device skips states instead of falling behind.
func (s *Session) Updates() <-chan struct{} { return s.updates }

// Done returns a channel that is closed when the session ends.
func (s *Session) Done() <-chan struct{} { return s.done }

// Err returns why the session ended, or nil if it has not.
func (s *Session) Err() error {
	select {
	case <-s.done:
		return s.err
	default:
		return nil
	}
}

// Update returns the current state of the room as seen by the player. It must
// not be modified.
func (s *Session) Update() (Update, error) {
	r := s.room
	r.mu.Lock()
	defer r.mu.Unlock()
	if err := s.check(); err != nil {
		return Update{}, err
	}
	v, err := r.game.View(s.player, time.Now())
	if err != nil {
		return Update{}, err
	}
	u := Update{Code: r.code, View: v}
	if v.Host == s.player {
		for _, c := range r.claims {
			u.Claims = append(u.Claims, Claim{ID: c.id, Player: c.session.player})
		}
	}
	return u, nil
}

// Do runs action on the game and informs all players if it succeeds. The game
// must not be used after action returns.
func (s *Session) Do(action func(g *game.Game, now time.Time) error) error {
	return s.run(action, s.room.changed)
}

// run calls action with the game, and then, if it succeeds, calls after with the
// room still locked. A nil after is for actions that change nothing.
func (s *Session) run(action func(g *game.Game, now time.Time) error, after func()) error {
	r := s.room
	r.mu.Lock()
	defer r.mu.Unlock()
	if err := s.check(); err != nil {
		return err
	}
	if err := action(r.game, time.Now()); err != nil {
		return err
	}
	if after != nil {
		after()
	}
	return nil
}

// SaveDraft stores the player's unfinished work. Unlike [Session.Do], it does
// not cause updates, since only the sender could see the difference.
func (s *Session) SaveDraft(turn game.TurnID, c game.Content) error {
	return s.run(func(g *game.Game, _ time.Time) error { return g.SaveDraft(s.player, turn, c) }, s.room.save)
}

// Chain returns a revealed chain. See [game.Game.Chain].
func (s *Session) Chain(index int) (chain game.ChainView, err error) {
	err = s.run(func(g *game.Game, _ time.Time) error {
		chain, err = g.Chain(index)
		return err
	}, nil)
	return chain, err
}

// AnswerClaim approves or declines a request to take over a seat. Only the host
// can do this. It returns [ErrNoSeat] if the request is no longer open.
func (s *Session) AnswerClaim(id string, approve bool) error {
	r := s.room
	r.mu.Lock()
	defer r.mu.Unlock()
	if err := s.check(); err != nil {
		return err
	}
	if r.game.Host() != s.player {
		return game.ErrNotHost
	}
	i := slices.IndexFunc(r.claims, func(c *claim) bool { return c.id == id })
	if i < 0 {
		return ErrNoSeat
	}
	c := r.claims[i]
	r.claims = slices.Delete(r.claims, i, i+1)
	switch _, seated := r.holder(c.key); {
	case !approve:
		c.session.end(ErrClaimDenied)
		r.changed()
	case seated: // the device got a seat in another way in the meantime
		c.session.end(ErrHasSeat)
		r.changed()
	default:
		r.seats[c.session.player].key = c.key
		r.attach(c.session)
	}
	return nil
}

// Close disconnects the device. The player keeps their seat. Closing a session
// that has ended has no effect.
func (s *Session) Close() {
	r := s.room
	r.mu.Lock()
	defer r.mu.Unlock()
	switch s.check() {
	case nil:
		r.seats[s.player].session = nil
		_ = r.game.Disconnect(s.player, time.Now()) // the player exists
	case ErrPending:
		r.claims = slices.DeleteFunc(r.claims, func(c *claim) bool { return c.session == s })
	default:
		return
	}
	s.end(ErrClosed)
	r.changed()
}

// The methods below require the room's mu to be held.

// check returns nil if s may act for its player.
func (s *Session) check() error {
	if err := s.Err(); err != nil {
		return err
	}
	if s.room.seats[s.player].session != s {
		return ErrPending
	}
	return nil
}

func (s *Session) notify() {
	select {
	case s.updates <- struct{}{}:
	default:
	}
}

// end closes the session. The caller has to detach it from the room.
func (s *Session) end(reason error) {
	s.err = reason
	close(s.done)
}
