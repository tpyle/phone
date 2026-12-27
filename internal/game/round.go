package game

import "time"

// Submit finishes a player's turn. Submitting again replaces the earlier answer
// for as long as others are still working on the round, which also makes it safe
// to resend a submission whose acknowledgement was lost.
func (g *Game) Submit(id PlayerID, turn TurnID, c Content, now time.Time) error {
	t, c, err := g.accept(id, turn, c)
	if err != nil {
		return err
	}
	if c.empty() {
		return ErrEmptyContent
	}
	t.finish(id, c)
	g.advance(now)
	return nil
}

// SaveDraft stores unfinished work. It is shown to the player if they return on
// another device, and is used as their answer if they run out of time or are
// skipped. Drafts for a turn that is already done are ignored.
func (g *Game) SaveDraft(id PlayerID, turn TurnID, c Content) error {
	t, c, err := g.accept(id, turn, c)
	if err != nil {
		return err
	}
	if !t.Done {
		t.Draft = c
	}
	return nil
}

// accept finds the turn that content is meant for and normalizes the content.
func (g *Game) accept(id PlayerID, turn TurnID, c Content) (*turn, Content, error) {
	if _, err := g.player(id); err != nil {
		return nil, Content{}, err
	}
	if g.s.Phase != PhasePlaying || turn != g.s.Turn {
		return nil, Content{}, ErrStaleTurn
	}
	t := g.turnOf(id)
	c, err := c.normalize(t.Kind)
	if err != nil {
		return nil, Content{}, err
	}
	return t, c, nil
}

// Skip ends the turn of a player who has been away for at least
// [Config.SkipGrace], using their draft if they left one. Only the host can do
// this.
func (g *Game) Skip(by, target PlayerID, turn TurnID, now time.Time) error {
	if err := g.requireHost(by); err != nil {
		return err
	}
	p, err := g.player(target)
	if err != nil {
		return err
	}
	if g.s.Phase != PhasePlaying || turn != g.s.Turn {
		return ErrStaleTurn
	}
	t := g.turnOf(target)
	if t.Done || p.Connected || now.Before(p.AwaySince.Add(g.s.Config.SkipGrace)) {
		return ErrCannotSkip
	}
	t.finish(target, t.Draft)
	g.advance(now)
	return nil
}

// Tick ends the turns of connected players whose time is up, using their drafts,
// and reports whether anything changed.
func (g *Game) Tick(now time.Time) bool {
	if g.s.Phase != PhasePlaying {
		return false
	}
	changed := false
	for i, t := range g.s.Turns {
		if t.running() && !now.Before(t.Deadline) {
			t.finish(g.s.Seats[i], t.Draft)
			changed = true
		}
	}
	if changed {
		g.advance(now)
	}
	return changed
}

// NextDeadline returns the earliest time at which [Game.Tick] will have an
// effect. It returns false if no clock is running.
func (g *Game) NextDeadline() (time.Time, bool) {
	var next time.Time
	if g.s.Phase != PhasePlaying {
		return next, false
	}
	for _, t := range g.s.Turns {
		if t.running() && (next.IsZero() || t.Deadline.Before(next)) {
			next = t.Deadline
		}
	}
	return next, !next.IsZero()
}

// running reports whether the turn is unfinished and its clock is not paused.
func (t *turn) running() bool { return !t.Done && !t.Deadline.IsZero() }

// RevealNext shows the next entry, moving on to the next chain or finishing the
// game as needed. Skipped entries are passed over. Only the host can do this.
func (g *Game) RevealNext(by PlayerID) error {
	if g.s.Phase != PhaseReveal {
		return ErrWrongPhase
	}
	if err := g.requireHost(by); err != nil {
		return err
	}
	g.revealNext()
	return nil
}

func (g *Game) revealNext() {
	for g.s.RevealChain < len(g.s.Chains) {
		chain := g.s.Chains[g.s.RevealChain]
		for g.s.RevealCount < len(chain) {
			g.s.RevealCount++
			if !chain[g.s.RevealCount-1].Skipped {
				return
			}
		}
		g.s.RevealChain++
		g.s.RevealCount = 0
	}
	g.s.Phase = PhaseFinished
}

// turnOf returns the current turn of a player, or nil outside a round.
func (g *Game) turnOf(id PlayerID) *turn {
	for i, t := range g.s.Turns {
		if g.s.Seats[i] == id {
			return t
		}
	}
	return nil
}

// deal hands each seat its chain for the current round.
//
// The kind of turn depends on the last usable entry of the chain, not on the
// round number, so a skipped turn never leaves the next player with nothing to
// work from. Players in the same round may therefore get different kinds.
func (g *Game) deal(now time.Time) {
	n := len(g.s.Seats)
	g.s.Turns = make([]*turn, n)
	for seat, id := range g.s.Seats {
		chain := (seat - g.s.Turn.Round + n) % n
		t := &turn{Chain: chain, Kind: nextKind(g.s.Chains[chain])}
		g.s.Turns[seat] = t

		limit := g.s.Config.turnTime(t.Kind)
		switch p, err := g.player(id); {
		case err != nil: // removed
			t.finish(id, Content{})
		case p.Connected:
			t.Deadline = now.Add(limit)
		default:
			t.Remaining = limit
		}
	}
}

// advance closes the round if every turn is done, then deals the next round or
// begins the reveal. Rounds in which nobody is left to play close immediately.
func (g *Game) advance(now time.Time) {
	for g.s.Phase == PhasePlaying {
		for _, t := range g.s.Turns {
			if !t.Done {
				return
			}
		}
		for _, t := range g.s.Turns {
			g.s.Chains[t.Chain] = append(g.s.Chains[t.Chain], t.Result)
		}
		if g.s.Turn.Round+1 == len(g.s.Seats) {
			g.s.Turns = nil
			g.s.Phase = PhaseReveal
			g.revealNext()
			return
		}
		g.s.Turn.Round++
		g.deal(now)
	}
}

// lastUsable returns the most recent entry that was not skipped, or nil.
func lastUsable(chain []Entry) *Entry {
	for i := len(chain) - 1; i >= 0; i-- {
		if !chain[i].Skipped {
			return &chain[i]
		}
	}
	return nil
}

func nextKind(chain []Entry) Kind {
	switch last := lastUsable(chain); {
	case last == nil:
		return KindWrite
	case last.Kind == KindDraw:
		return KindDescribe
	default:
		return KindDraw
	}
}
