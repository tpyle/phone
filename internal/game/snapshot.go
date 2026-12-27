package game

import (
	"encoding/json"
	"errors"
	"fmt"
	"time"
)

// ErrBadSnapshot is wrapped by errors that report an unusable snapshot.
var ErrBadSnapshot = errors.New("bad snapshot")

const snapshotVersion = 1

type snapshot struct {
	Version int       `json:"version"`
	SavedAt time.Time `json:"saved_at"`
	State   state     `json:"state"`
}

// Snapshot serializes the game for [Restore]. The result contains every
// player's work and must not be sent to clients.
func (g *Game) Snapshot(now time.Time) ([]byte, error) {
	return json.Marshal(snapshot{Version: snapshotVersion, SavedAt: now, State: g.s})
}

// Restore recreates a game from a snapshot. All players start out disconnected
// with their clocks paused, so time that passed since the snapshot was taken
// does not count against anyone, and everyone gets the full [Config.SkipGrace]
// to return. Snapshots are expected to come from trusted
// storage and are only checked for basic consistency.
func Restore(data []byte, shuffle Shuffler, now time.Time) (*Game, error) {
	var snap snapshot
	if err := json.Unmarshal(data, &snap); err != nil {
		return nil, fmt.Errorf("%w: %w", ErrBadSnapshot, err)
	}
	if snap.Version != snapshotVersion {
		return nil, fmt.Errorf("%w: unsupported version %d", ErrBadSnapshot, snap.Version)
	}
	g, err := New(snap.State.Config, shuffle)
	if err != nil {
		return nil, fmt.Errorf("%w: %w", ErrBadSnapshot, err)
	}
	g.s = snap.State
	if err := g.s.check(); err != nil {
		return nil, fmt.Errorf("%w: %w", ErrBadSnapshot, err)
	}
	for _, p := range g.s.Players {
		g.disconnect(p, snap.SavedAt)
		if !p.Removed {
			p.AwaySince = now
		}
	}
	return g, nil
}

// check verifies the relationships that other methods index by.
func (s *state) check() error {
	for _, p := range s.Players {
		if p == nil {
			return errors.New("null player")
		}
	}
	n := len(s.Seats)
	if len(s.Chains) != n {
		return errors.New("seats and chains differ in number")
	}
	switch s.Phase {
	case PhaseLobby:
		return nil
	case PhasePlaying:
		if len(s.Turns) != n || s.Turn.Round < 0 || s.Turn.Round >= s.rounds() {
			return errors.New("turns do not match seats")
		}
		for _, t := range s.Turns {
			if t == nil || t.Chain < 0 || t.Chain >= n {
				return errors.New("turn without a chain")
			}
		}
		return nil
	case PhaseReveal, PhaseFinished:
		if s.RevealChain < 0 || s.RevealChain > n || s.RevealCount < 0 ||
			(s.RevealChain < n && s.RevealCount > len(s.Chains[s.RevealChain])) {
			return errors.New("reveal position out of range")
		}
		return nil
	default:
		return fmt.Errorf("unknown phase %q", s.Phase)
	}
}
