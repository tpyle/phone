package game

import "time"

// View is what one player is allowed to see. It is complete: a client can draw
// its whole screen from a single View, whether it just connected or not.
//
// Times are given as milliseconds from now, so clients do not need a clock that
// agrees with the server's.
type View struct {
	Phase   Phase        `json:"phase"`
	You     PlayerID     `json:"you"`
	Host    PlayerID     `json:"host"`
	Players []PlayerView `json:"players"`
	// Rounds is the number of rounds in this game, or 0 in the lobby.
	Rounds int `json:"rounds"`
	// MaxRounds is the round limit chosen by the host.
	MaxRounds int `json:"max_rounds"`
	// MinPlayers and MaxPlayers bound the number of players in a game.
	MinPlayers int `json:"min_players"`
	MaxPlayers int `json:"max_players"`
	// Task is set in [PhasePlaying].
	Task *TaskView `json:"task,omitempty"`
	// Reveal is set in [PhaseReveal] and [PhaseFinished].
	Reveal *RevealView `json:"reveal,omitempty"`
}

// PlayerView describes a player to the others.
type PlayerView struct {
	ID        PlayerID `json:"id"`
	Name      string   `json:"name"`
	Connected bool     `json:"connected"`
	Removed   bool     `json:"removed,omitempty"`
	// Done reports whether the player has finished the current round.
	Done bool `json:"done"`
	// SkippableInMS is set for players the round is waiting on who are away. It
	// is the time until the host may skip them, and 0 if that is possible now.
	SkippableInMS *int64 `json:"skippable_in_ms,omitempty"`
}

// TaskView is a player's own work in the current round. While Turn is unchanged,
// clients must not overwrite what the player is working on.
type TaskView struct {
	Turn TurnID `json:"turn"`
	Kind Kind   `json:"kind"`
	// Source is the entry to draw or describe. It is nil for [KindWrite]. Its
	// author is withheld until the reveal.
	Source *Content `json:"source,omitempty"`
	// Work is the submitted answer if Done is set, and the saved draft if not.
	Work        Content `json:"work"`
	Done        bool    `json:"done"`
	RemainingMS int64   `json:"remaining_ms"`
}

// RevealView is the chain being shown to everyone. Chains shown earlier are left
// out to keep views small. They are available from [Game.Chain].
type RevealView struct {
	// Game is the number of the game, as in [TurnID].
	Game int `json:"game"`
	// Index is the position of Chain among the Total chains of the game.
	Index int       `json:"index"`
	Total int       `json:"total"`
	Chain ChainView `json:"chain"`
}

// ChainView is the revealed part of a chain.
type ChainView struct {
	Owner PlayerID `json:"owner"`
	// Entries omits skipped turns.
	Entries []Entry `json:"entries"`
}

// View returns the game as seen by one player. The result shares drawings with
// the game and must not be modified. It stays valid, and safe to read from other
// goroutines, while the game goes on.
func (g *Game) View(id PlayerID, now time.Time) (View, error) {
	me, err := g.player(id)
	if err != nil {
		return View{}, err
	}
	v := View{
		Phase:     g.s.Phase,
		You:       id,
		Host:      g.Host(),
		Players:   g.Players(now),
		Rounds:    g.s.rounds(),
		MaxRounds: g.s.Config.MaxRounds,

		MinPlayers: g.s.Config.MinPlayers,
		MaxPlayers: g.s.Config.MaxPlayers,
	}
	switch g.s.Phase {
	case PhasePlaying:
		v.Task = g.task(me, now)
	case PhaseReveal, PhaseFinished:
		v.Reveal = g.reveal()
	}
	return v, nil
}

// Players describes everyone in the game in joining order, including those who
// were removed while it was being played.
func (g *Game) Players(now time.Time) []PlayerView {
	out := make([]PlayerView, len(g.s.Players))
	for i, p := range g.s.Players {
		pv := PlayerView{ID: p.ID, Name: p.Name, Connected: p.Connected, Removed: p.Removed}
		if t := g.turnOf(p.ID); t != nil {
			pv.Done = t.Done
			if !t.Done && !p.Connected {
				ms := millisUntil(p.AwaySince.Add(g.s.Config.SkipGrace), now)
				pv.SkippableInMS = &ms
			}
		}
		out[i] = pv
	}
	return out
}

// Has reports whether id is a player who has not been removed.
func (g *Game) Has(id PlayerID) bool {
	_, err := g.player(id)
	return err == nil
}

func (g *Game) task(p *player, now time.Time) *TaskView {
	t := g.turnOf(p.ID)
	tv := &TaskView{Turn: g.s.Turn, Kind: t.Kind, Work: t.Draft, Done: t.Done}
	if src := lastUsable(g.s.Chains[t.Chain]); src != nil {
		tv.Source = &src.Content
	}
	switch {
	case t.Done:
		tv.Work = t.Result.Content
	case p.Connected:
		tv.RemainingMS = millisUntil(t.Deadline, now)
	default:
		tv.RemainingMS = t.Remaining.Milliseconds()
	}
	return tv
}

// reveal describes the current chain, or the last one that has any entries once
// the game is finished.
func (g *Game) reveal() *RevealView {
	i := min(g.s.RevealChain, len(g.s.Chains)-1)
	for i > 0 && lastUsable(g.s.Chains[i]) == nil {
		i--
	}
	return &RevealView{Game: g.s.Turn.Game, Index: i, Total: len(g.s.Chains), Chain: g.chain(i)}
}

// Chain returns what has been revealed of a chain. It fails with
// [ErrNotRevealed] if the reveal has not reached that chain. The result must
// not be modified.
func (g *Game) Chain(index int) (ChainView, error) {
	if g.s.Phase != PhaseReveal && g.s.Phase != PhaseFinished {
		return ChainView{}, ErrWrongPhase
	}
	if index < 0 || index >= len(g.s.Chains) || index > g.s.RevealChain {
		return ChainView{}, ErrNotRevealed
	}
	return g.chain(index), nil
}

// chain returns the revealed entries of a chain the reveal has reached.
func (g *Game) chain(index int) ChainView {
	entries := g.s.Chains[index]
	if index == g.s.RevealChain {
		entries = entries[:g.s.RevealCount]
	}
	cv := ChainView{Owner: g.s.Seats[index], Entries: []Entry{}}
	for _, e := range entries {
		if !e.Skipped {
			cv.Entries = append(cv.Entries, e)
		}
	}
	return cv
}

// millisUntil returns the time from now until t, or 0 if t has passed.
func millisUntil(t, now time.Time) int64 {
	return max(0, t.Sub(now).Milliseconds())
}
