package game_test

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"math/rand/v2"
	"strings"
	"testing"
	"time"

	"github.com/tpyle/phone/internal/game"
)

func TestRestoreMidRound(t *testing.T) {
	g := started(t, 3)
	submit(t, g, 0, t0)
	must(t, g.SaveDraft(pid(1), g.Turn(), text("draft")))
	must(t, g.Disconnect(pid(2), t0))
	data, err := g.Snapshot(t0.Add(10 * time.Second))
	must(t, err)

	back := t0.Add(time.Hour)
	g, err = game.Restore(data, noShuffle, back)
	must(t, err)
	if _, ok := g.NextDeadline(); ok {
		t.Error("a clock is running before anyone reconnected")
	}
	if err := g.Skip(pid(0), pid(2), g.Turn(), back); !errors.Is(err, game.ErrCannotSkip) {
		t.Errorf("downtime counted towards the grace period: err = %v", err)
	}
	must(t, g.Reconnect(pid(1), back))
	if tv := task(t, g, pid(1), back); tv.RemainingMS != 50_000 || tv.Work.Text != "draft" {
		t.Errorf("task after restore = %+v", tv)
	}
	if !task(t, g, pid(0), back).Done {
		t.Error("submission was lost")
	}
}

func TestRestoreRejectsBadData(t *testing.T) {
	encode := func(g *game.Game) string {
		b, err := g.Snapshot(t0)
		must(t, err)
		return string(b)
	}
	playing := encode(started(t, 3))
	rg := started(t, 3)
	finish(t, rg, 3)
	reveal := encode(rg)

	tests := map[string]string{
		"empty":         "",
		"not json":      "nope",
		"no version":    "{}",
		"future":        strings.Replace(playing, `"version":1`, `"version":2`, 1),
		"bad config":    strings.Replace(playing, `"min_players":3`, `"min_players":0`, 1),
		"unknown phase": strings.Replace(playing, `"phase":"playing"`, `"phase":"x"`, 1),
		"bad round":     strings.Replace(playing, `"round":0`, `"round":3`, 1),
		"bad chain":     strings.Replace(playing, `"chain":0`, `"chain":-1`, 1),
		"missing seat":  strings.Replace(playing, `"seats":["p0",`, `"seats":[`, 1),
		"null player":   strings.Replace(playing, `"players":[`, `"players":[null,`, 1),
		"bad reveal":    strings.Replace(reveal, `"reveal_count":1`, `"reveal_count":4`, 1),
	}
	for name, data := range tests {
		t.Run(name, func(t *testing.T) {
			if data == playing || data == reveal {
				t.Fatal("test case did not alter the snapshot")
			}
			if _, err := game.Restore([]byte(data), noShuffle, t0); !errors.Is(err, game.ErrBadSnapshot) {
				t.Fatalf("err = %v", err)
			}
		})
	}
}

// TestRandomPlay drives games with random, often invalid, actions while time
// passes. It checks that snapshots are lossless at every step, that failed
// calls change nothing, and that every game with
// players left can still be brought to an end.
func TestRandomPlay(t *testing.T) {
	for seed := range uint64(150) {
		t.Run(fmt.Sprint(seed), func(t *testing.T) {
			t.Parallel()
			r := rand.New(rand.NewPCG(seed, 0))
			n := 3 + r.IntN(5)
			g, err := game.New(game.DefaultConfig(), r.Shuffle)
			must(t, err)
			for i := range n {
				must(t, g.Join(pid(i), string(pid(i))))
			}
			must(t, g.Start(pid(0), t0))
			now := t0
			state := func() string {
				b, err := g.Snapshot(t0)
				must(t, err)
				return string(b)
			}

			after := state()
			for range 300 {
				now = now.Add(time.Duration(r.IntN(8000)) * time.Millisecond)
				a, b, turn := pid(r.IntN(n)), pid(r.IntN(n)), g.Turn()
				if r.IntN(10) == 0 {
					turn.Round--
				}
				c := answer([]game.Kind{game.KindWrite, game.KindDraw}[r.IntN(2)], 1)
				before := after
				var err error
				switch k := r.IntN(40); {
				case k < 14:
					err = g.Submit(a, turn, c, now)
				case k < 18:
					err = g.SaveDraft(a, turn, c)
				case k < 23:
					err = g.Disconnect(a, now)
				case k < 30:
					err = g.Reconnect(a, now)
				case k < 34:
					err = g.Skip(a, b, turn, now)
				case k < 36:
					err = g.RevealNext(a)
				case k < 37:
					err = g.Remove(a, b, now)
				default:
					g.Tick(now)
				}
				after = state()
				if err != nil && before != after {
					t.Fatalf("failed call changed the game: %v", err)
				}
				restored, err := game.Restore([]byte(after), r.Shuffle, now)
				must(t, err)
				raw, err := restored.Snapshot(now)
				must(t, err)
				if !bytes.Equal(chains(t, []byte(after)), chains(t, raw)) {
					t.Fatal("restore changed the chains")
				}
				for i := range n {
					if v, err := g.View(pid(i), now); err == nil && (v.Task != nil) != (v.Phase == game.PhasePlaying) {
						t.Fatalf("task presence does not match phase %s", v.Phase)
					}
				}
			}

			if g.Host() == "" {
				return // everyone was removed, so nobody is left to finish
			}
			for i := range n {
				_ = g.Reconnect(pid(i), now) // fails for removed players
			}
			for range n * n * 2 {
				if next, ok := g.NextDeadline(); ok {
					g.Tick(next)
				}
				if g.Phase() == game.PhaseReveal {
					must(t, g.RevealNext(g.Host()))
				}
			}
			if g.Phase() != game.PhaseFinished {
				t.Fatalf("game is stuck in phase %s, turn %+v", g.Phase(), g.Turn())
			}
		})
	}
}

// chains returns the encoded chains of a snapshot.
func chains(tb testing.TB, snapshot []byte) []byte {
	tb.Helper()
	var s struct {
		State struct {
			Chains json.RawMessage `json:"chains"`
		} `json:"state"`
	}
	must(tb, json.Unmarshal(snapshot, &s))
	return s.State.Chains
}
