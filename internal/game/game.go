package game

import (
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"
)

// Errors returned by [Game] methods. Compare with [errors.Is].
var (
	ErrWrongPhase       = errors.New("not possible in this phase of the game")
	ErrUnknownPlayer    = errors.New("unknown player")
	ErrDuplicatePlayer  = errors.New("player ID already in use")
	ErrNameTaken        = errors.New("name already taken")
	ErrInvalidName      = errors.New("invalid name")
	ErrGameFull         = errors.New("game is full")
	ErrNotEnoughPlayers = errors.New("not enough players")
	ErrNotHost          = errors.New("only the host can do that")
	ErrStaleTurn        = errors.New("that turn is over")
	ErrEmptyContent     = errors.New("nothing was submitted")
	ErrCannotSkip       = errors.New("player cannot be skipped")
	ErrNotRevealed      = errors.New("not revealed yet")
	ErrInvalidConfig    = errors.New("invalid config")
)

// PlayerID identifies a player within a game. Callers choose the IDs. They are
// visible to all players, so they must not double as credentials.
type PlayerID string

// Phase is the stage a game is in.
type Phase string

const (
	// PhaseLobby is when players join, before the host starts the game.
	PhaseLobby Phase = "lobby"
	// PhasePlaying is when players write, draw and describe.
	PhasePlaying Phase = "playing"
	// PhaseReveal is when the host steps through the finished chains.
	PhaseReveal Phase = "reveal"
	// PhaseFinished is when every chain has been revealed.
	PhaseFinished Phase = "finished"
)

// Config holds the rules of a game. All durations must be positive.
type Config struct {
	MinPlayers int `json:"min_players"`
	MaxPlayers int `json:"max_players"`
	// MaxRounds caps the length of a game, and is at least [MinRounds]. Games
	// with fewer players than this have one round per player. The host can
	// change it with [Game.SetMaxRounds].
	MaxRounds int `json:"max_rounds"`

	// WriteTime, DrawTime and DescribeTime limit each kind of turn.
	WriteTime    time.Duration `json:"write_time"`
	DrawTime     time.Duration `json:"draw_time"`
	DescribeTime time.Duration `json:"describe_time"`

	// SkipGrace is how long a player must be away before the host can skip them.
	SkipGrace time.Duration `json:"skip_grace"`
	// ReturnTime is the least time left on the clock of a player who reconnects
	// during a turn. It is granted once per turn, so that reconnecting
	// repeatedly cannot prolong a turn forever.
	ReturnTime time.Duration `json:"return_time"`
}

// MinRounds is the smallest allowed value of [Config.MaxRounds]: one round to
// write and one to draw.
const MinRounds = 2

// DefaultConfig returns the standard rules.
func DefaultConfig() Config {
	return Config{
		MinPlayers:   3,
		MaxPlayers:   12,
		MaxRounds:    8,
		WriteTime:    60 * time.Second,
		DrawTime:     120 * time.Second,
		DescribeTime: 60 * time.Second,
		SkipGrace:    30 * time.Second,
		ReturnTime:   20 * time.Second,
	}
}

func (c Config) validate() error {
	if c.MinPlayers < 2 || c.MaxPlayers < c.MinPlayers {
		return fmt.Errorf("%w: need 2 <= MinPlayers <= MaxPlayers", ErrInvalidConfig)
	}
	if c.MaxRounds < MinRounds {
		return fmt.Errorf("%w: need MaxRounds >= %d", ErrInvalidConfig, MinRounds)
	}
	for _, d := range []time.Duration{c.WriteTime, c.DrawTime, c.DescribeTime, c.SkipGrace, c.ReturnTime} {
		if d <= 0 {
			return fmt.Errorf("%w: durations must be positive", ErrInvalidConfig)
		}
	}
	return nil
}

func (c Config) turnTime(k Kind) time.Duration {
	switch k {
	case KindDraw:
		return c.DrawTime
	case KindDescribe:
		return c.DescribeTime
	default:
		return c.WriteTime
	}
}

// Shuffler randomizes the order of n elements by calling swap. The Shuffle
// function in math/rand/v2 is a suitable implementation.
type Shuffler func(n int, swap func(i, j int))

// Entry is one finished step of a chain.
type Entry struct {
	Author PlayerID `json:"author"`
	Kind   Kind     `json:"kind"`
	Content
	// Skipped marks a turn that produced nothing. Its content is empty.
	Skipped bool `json:"skipped,omitempty"`
}

// TurnID names one round of one game. Clients echo it when they submit, so that
// a delayed message cannot be mistaken for an answer to a later turn.
type TurnID struct {
	// Game counts the games started in this lobby, from 1.
	Game int `json:"game"`
	// Round counts the rounds of a game, from 0.
	Round int `json:"round"`
}

// player is a participant. The fields are exported for serialization.
type player struct {
	ID        PlayerID  `json:"id"`
	Name      string    `json:"name"`
	Connected bool      `json:"connected"`
	AwaySince time.Time `json:"away_since,omitzero"`
	// Removed players keep their record so that their entries can be credited.
	Removed bool `json:"removed,omitempty"`
}

// turn is the work of one seat in the current round.
type turn struct {
	Chain int  `json:"chain"`
	Kind  Kind `json:"kind"`
	// Deadline applies while the player is connected, Remaining while not.
	Deadline  time.Time     `json:"deadline,omitzero"`
	Remaining time.Duration `json:"remaining,omitempty"`
	// ToppedUp records that ReturnTime was already granted.
	ToppedUp bool    `json:"topped_up,omitempty"`
	Draft    Content `json:"draft"`
	Done     bool    `json:"done"`
	// Result is meaningful once Done is set.
	Result Entry `json:"result"`
}

// finish completes the turn with c. Empty content counts as skipped.
func (t *turn) finish(author PlayerID, c Content) {
	if c.empty() {
		c = Content{}
	}
	t.Done = true
	t.Draft = Content{}
	t.Result = Entry{Author: author, Kind: t.Kind, Content: c, Skipped: c.empty()}
}

// state is everything about a game that survives serialization.
type state struct {
	Config  Config    `json:"config"`
	Phase   Phase     `json:"phase"`
	Turn    TurnID    `json:"turn"`
	Players []*player `json:"players"` // in joining order

	// Seats fixes the rotation order for a game. Turns runs parallel to it.
	// Chains[i] was started by Seats[i].
	Seats  []PlayerID `json:"seats,omitempty"`
	Turns  []*turn    `json:"turns,omitempty"`
	Chains [][]Entry  `json:"chains,omitempty"`

	// RevealChain and RevealCount say how much has been revealed: all chains
	// before RevealChain, and the first RevealCount entries of that chain.
	RevealChain int `json:"reveal_chain"`
	RevealCount int `json:"reveal_count"`
}

// rounds returns the number of rounds in the current game, or 0 in the lobby.
func (s *state) rounds() int { return min(len(s.Seats), s.Config.MaxRounds) }

// Game is the state of one lobby and the games played in it. Create one with
// [New] or [Restore]. Methods that return an error leave the game unchanged
// when they do.
type Game struct {
	s       state
	shuffle Shuffler
}

// New returns a game in [PhaseLobby] with no players. shuffle decides the
// seating order each time a game starts.
func New(cfg Config, shuffle Shuffler) (*Game, error) {
	if err := cfg.validate(); err != nil {
		return nil, err
	}
	if shuffle == nil {
		return nil, fmt.Errorf("%w: nil shuffler", ErrInvalidConfig)
	}
	return &Game{s: state{Config: cfg, Phase: PhaseLobby}, shuffle: shuffle}, nil
}

// Phase returns the current phase.
func (g *Game) Phase() Phase { return g.s.Phase }

// Turn returns the current turn. It is only meaningful in [PhasePlaying].
func (g *Game) Turn() TurnID { return g.s.Turn }

// Host returns the player with host rights: the earliest to join among those
// connected, or among all players if nobody is connected. A host who drops thus
// hands over at once and gets the role back on return. Host returns the empty
// ID if there are no players.
func (g *Game) Host() PlayerID {
	var fallback PlayerID
	for _, p := range g.s.Players {
		if p.Removed {
			continue
		}
		if p.Connected {
			return p.ID
		}
		if fallback == "" {
			fallback = p.ID
		}
	}
	return fallback
}

// Join adds a connected player to the lobby. Names must be unique, ignoring
// case, so that players can tell each other apart.
func (g *Game) Join(id PlayerID, name string) error {
	if g.s.Phase != PhaseLobby {
		return ErrWrongPhase
	}
	if id == "" {
		return ErrUnknownPlayer
	}
	name, err := cleanText(name, MaxNameLen)
	if err != nil {
		return fmt.Errorf("%w: %w", ErrInvalidName, err)
	}
	if name == "" {
		return fmt.Errorf("%w: name is empty", ErrInvalidName)
	}
	for _, p := range g.s.Players {
		if p.ID == id {
			return ErrDuplicatePlayer
		}
		if strings.EqualFold(p.Name, name) {
			return ErrNameTaken
		}
	}
	if len(g.s.Players) >= g.s.Config.MaxPlayers {
		return ErrGameFull
	}
	g.s.Players = append(g.s.Players, &player{ID: id, Name: name, Connected: true})
	return nil
}

// Disconnect records that a player lost their connection and pauses their
// clock. It has no effect on a player who is already disconnected.
func (g *Game) Disconnect(id PlayerID, now time.Time) error {
	p, err := g.player(id)
	if err != nil {
		return err
	}
	g.disconnect(p, now)
	return nil
}

// disconnect marks p as away since at and pauses their clock as of then.
func (g *Game) disconnect(p *player, at time.Time) {
	if !p.Connected {
		return
	}
	p.Connected = false
	p.AwaySince = at
	if t := g.turnOf(p.ID); t != nil && !t.Done {
		t.Remaining = max(0, t.Deadline.Sub(at))
		t.Deadline = time.Time{}
	}
}

// Reconnect records that a player is back and resumes their clock, leaving them
// at least [Config.ReturnTime] the first time this happens in a turn. It has no
// effect on a player who is already connected.
func (g *Game) Reconnect(id PlayerID, now time.Time) error {
	p, err := g.player(id)
	if err != nil {
		return err
	}
	if p.Connected {
		return nil
	}
	p.Connected = true
	p.AwaySince = time.Time{}
	if t := g.turnOf(id); t != nil && !t.Done {
		if !t.ToppedUp && t.Remaining < g.s.Config.ReturnTime {
			t.Remaining = g.s.Config.ReturnTime
			t.ToppedUp = true
		}
		t.Deadline = now.Add(t.Remaining)
		t.Remaining = 0
	}
	return nil
}

// Remove takes a player out for good. Players may remove themselves, and the
// host may remove anyone. During a game their finished entries stay, and their
// current and future turns are skipped.
func (g *Game) Remove(by, target PlayerID, now time.Time) error {
	p, err := g.player(target)
	if err != nil {
		return err
	}
	if by != target {
		if err := g.requireHost(by); err != nil {
			return err
		}
	}
	if g.s.Phase == PhaseLobby {
		g.s.Players = slices.DeleteFunc(g.s.Players, func(q *player) bool { return q == p })
		return nil
	}
	p.Removed = true
	p.Connected = false
	p.AwaySince = time.Time{}
	if t := g.turnOf(target); t != nil && !t.Done {
		t.finish(target, Content{})
		g.advance(now)
	}
	return nil
}

// SetMaxRounds changes [Config.MaxRounds] for the following games. n must be
// between [MinRounds] and [Config.MaxPlayers]. Only the host can do this, and
// only in the lobby.
func (g *Game) SetMaxRounds(by PlayerID, n int) error {
	if g.s.Phase != PhaseLobby {
		return ErrWrongPhase
	}
	if err := g.requireHost(by); err != nil {
		return err
	}
	if n < MinRounds || n > g.s.Config.MaxPlayers {
		return fmt.Errorf("%w: rounds must be from %d to %d", ErrInvalidConfig, MinRounds, g.s.Config.MaxPlayers)
	}
	g.s.Config.MaxRounds = n
	return nil
}

// Start begins a game with everyone in the lobby. Only the host can do this.
func (g *Game) Start(by PlayerID, now time.Time) error {
	if g.s.Phase != PhaseLobby {
		return ErrWrongPhase
	}
	if err := g.requireHost(by); err != nil {
		return err
	}
	if len(g.s.Players) < g.s.Config.MinPlayers {
		return ErrNotEnoughPlayers
	}
	seats := make([]PlayerID, len(g.s.Players))
	for i, p := range g.s.Players {
		seats[i] = p.ID
	}
	g.shuffle(len(seats), func(i, j int) { seats[i], seats[j] = seats[j], seats[i] })

	g.s.Seats = seats
	g.s.Chains = make([][]Entry, len(seats))
	g.s.Phase = PhasePlaying
	g.s.Turn = TurnID{Game: g.s.Turn.Game + 1}
	g.deal(now)
	g.advance(now)
	return nil
}

// PlayAgain returns to the lobby after a game, keeping all players who were not
// removed. Only the host can do this.
func (g *Game) PlayAgain(by PlayerID) error {
	if g.s.Phase != PhaseReveal && g.s.Phase != PhaseFinished {
		return ErrWrongPhase
	}
	if err := g.requireHost(by); err != nil {
		return err
	}
	g.s = state{
		Config:  g.s.Config,
		Phase:   PhaseLobby,
		Turn:    g.s.Turn,
		Players: slices.DeleteFunc(g.s.Players, func(p *player) bool { return p.Removed }),
	}
	return nil
}

// player returns the record of a player who has not been removed.
func (g *Game) player(id PlayerID) (*player, error) {
	for _, p := range g.s.Players {
		if p.ID == id && !p.Removed {
			return p, nil
		}
	}
	return nil, ErrUnknownPlayer
}

func (g *Game) requireHost(id PlayerID) error {
	if _, err := g.player(id); err != nil {
		return err
	}
	if g.Host() != id {
		return ErrNotHost
	}
	return nil
}
