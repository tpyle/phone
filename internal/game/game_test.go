package game_test

import (
	"encoding/json"
	"errors"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/tpyle/phone/internal/game"
)

func TestNewRejectsBadConfig(t *testing.T) {
	tests := map[string]func(*game.Config){
		"one player":     func(c *game.Config) { c.MinPlayers = 1 },
		"max below min":  func(c *game.Config) { c.MaxPlayers = c.MinPlayers - 1 },
		"one round":      func(c *game.Config) { c.MaxRounds = 1 },
		"no write time":  func(c *game.Config) { c.WriteTime = 0 },
		"no draw time":   func(c *game.Config) { c.DrawTime = 0 },
		"negative time":  func(c *game.Config) { c.DescribeTime = -1 },
		"no skip grace":  func(c *game.Config) { c.SkipGrace = 0 },
		"no return time": func(c *game.Config) { c.ReturnTime = 0 },
	}
	for name, change := range tests {
		t.Run(name, func(t *testing.T) {
			cfg := game.DefaultConfig()
			change(&cfg)
			if _, err := game.New(cfg, noShuffle); !errors.Is(err, game.ErrInvalidConfig) {
				t.Fatalf("err = %v", err)
			}
		})
	}
	if _, err := game.New(game.DefaultConfig(), nil); !errors.Is(err, game.ErrInvalidConfig) {
		t.Fatalf("nil shuffler: err = %v", err)
	}
}

func TestJoin(t *testing.T) {
	tests := []struct {
		name     string
		id       game.PlayerID
		nickname string
		err      error
	}{
		{"ok", "x", "Alice", nil},
		{"empty id", "", "Alice", game.ErrUnknownPlayer},
		{"duplicate id", "p0", "Alice", game.ErrDuplicatePlayer},
		{"same name, other case and spacing", "x", " player  0 ", game.ErrNameTaken},
		{"blank name", "x", "  ", game.ErrInvalidName},
		{"long name", "x", strings.Repeat("a", game.MaxNameLen+1), game.ErrInvalidName},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if err := lobby(t, 2).Join(tt.id, tt.nickname); !errors.Is(err, tt.err) {
				t.Fatalf("err = %v, want %v", err, tt.err)
			}
		})
	}
	t.Run("full", func(t *testing.T) {
		g := lobby(t, game.DefaultConfig().MaxPlayers)
		if err := g.Join("x", "Alice"); !errors.Is(err, game.ErrGameFull) {
			t.Fatalf("err = %v", err)
		}
	})
	t.Run("during game", func(t *testing.T) {
		if err := started(t, 3).Join("x", "Alice"); !errors.Is(err, game.ErrWrongPhase) {
			t.Fatalf("err = %v", err)
		}
	})
}

func TestStart(t *testing.T) {
	if err := lobby(t, 3).Start(pid(1), t0); !errors.Is(err, game.ErrNotHost) {
		t.Errorf("non-host: err = %v", err)
	}
	if err := lobby(t, 3).Start("x", t0); !errors.Is(err, game.ErrUnknownPlayer) {
		t.Errorf("stranger: err = %v", err)
	}
	if err := lobby(t, 2).Start(pid(0), t0); !errors.Is(err, game.ErrNotEnoughPlayers) {
		t.Errorf("two players: err = %v", err)
	}
	if err := started(t, 3).Start(pid(0), t0); !errors.Is(err, game.ErrWrongPhase) {
		t.Errorf("twice: err = %v", err)
	}
}

func TestHostFollowsConnections(t *testing.T) {
	g := lobby(t, 3)
	check := func(want game.PlayerID) {
		t.Helper()
		if got := g.Host(); got != want {
			t.Fatalf("host = %q, want %q", got, want)
		}
	}
	check(pid(0))
	must(t, g.Disconnect(pid(0), t0))
	check(pid(1))
	must(t, g.Disconnect(pid(1), t0))
	must(t, g.Disconnect(pid(2), t0))
	check(pid(0))
	must(t, g.Reconnect(pid(2), t0))
	check(pid(2))
	must(t, g.Reconnect(pid(0), t0))
	check(pid(0))
	for i := range 3 {
		must(t, g.Remove(pid(i), pid(i), t0))
	}
	check("")
}

// TestFullGame checks for every size that nobody works on a chain twice,
// that sources are handed over correctly, and that the reveal shows everything.
func TestFullGame(t *testing.T) {
	for n := 3; n <= game.DefaultConfig().MaxPlayers; n++ {
		g := started(t, n)
		rounds := min(n, game.DefaultConfig().MaxRounds)
		if got := view(t, g, pid(0), t0).Rounds; got != rounds {
			t.Fatalf("n=%d: %d rounds, want %d", n, got, rounds)
		}
		for round := range rounds {
			if got := g.Turn(); got != (game.TurnID{Game: 1, Round: round}) {
				t.Fatalf("n=%d: turn = %+v, want round %d", n, got, round)
			}
			for i := range n {
				tv := task(t, g, pid(i), t0)
				want := game.KindWrite
				if round > 0 {
					want = []game.Kind{game.KindDescribe, game.KindDraw}[round%2]
				}
				if tv.Kind != want {
					t.Fatalf("n=%d round %d: kind = %s, want %s", n, round, tv.Kind, want)
				}
				if (tv.Source == nil) != (round == 0) {
					t.Fatalf("n=%d round %d: source = %v", n, round, tv.Source)
				}
				if round > 0 {
					from := (round-1)*100 + (i-1+n)%n
					if want == game.KindDraw && tv.Source.Text != answer(game.KindWrite, from).Text ||
						want == game.KindDescribe && tv.Source.Drawing.Strokes[0].Points[0][0] != from {
						t.Fatalf("n=%d round %d: player %d got the wrong source", n, round, i)
					}
				}
			}
			for i := range n {
				submit(t, g, i, t0)
			}
		}

		revealed := 1 // the first entry is shown at once
		for g.Phase() == game.PhaseReveal {
			must(t, g.RevealNext(pid(0)))
			revealed++
		}
		if revealed != n*rounds+1 {
			t.Errorf("n=%d: %d reveal steps, want %d", n, revealed-1, n*rounds)
		}
		v := view(t, g, pid(1), t0)
		if v.Phase != game.PhaseFinished || v.Reveal.Total != n || v.Reveal.Index != n-1 {
			t.Fatalf("n=%d: phase %s with reveal %+v", n, v.Phase, v.Reveal)
		}
		for i := range n {
			c, err := g.Chain(i)
			must(t, err)
			authors := map[game.PlayerID]bool{}
			for _, e := range c.Entries {
				authors[e.Author] = true
			}
			if len(authors) != rounds || c.Entries[0].Author != c.Owner {
				t.Errorf("n=%d: chain of %s has authors %v", n, c.Owner, authors)
			}
		}
	}
}

func TestSetMaxRounds(t *testing.T) {
	g := lobby(t, 4)
	if err := g.SetMaxRounds(pid(1), 3); !errors.Is(err, game.ErrNotHost) {
		t.Errorf("non-host: err = %v", err)
	}
	for _, n := range []int{-1, game.MinRounds - 1, game.DefaultConfig().MaxPlayers + 1} {
		if err := g.SetMaxRounds(pid(0), n); !errors.Is(err, game.ErrInvalidConfig) {
			t.Errorf("%d rounds: err = %v", n, err)
		}
	}
	must(t, g.SetMaxRounds(pid(0), 2))
	must(t, g.Start(pid(0), t0))
	if err := g.SetMaxRounds(pid(0), 3); !errors.Is(err, game.ErrWrongPhase) {
		t.Errorf("while playing: err = %v", err)
	}
	finish(t, g, 4)
	if got := g.Turn().Round; got != 1 {
		t.Errorf("last round = %d, want 1", got)
	}
	must(t, g.PlayAgain(pid(0)))
	if got := view(t, g, pid(0), t0).MaxRounds; got != 2 {
		t.Errorf("limit after playing again = %d, want 2", got)
	}
}

func TestShuffleDecidesSeats(t *testing.T) {
	reverse := func(n int, swap func(i, j int)) {
		for i := range n / 2 {
			swap(i, n-1-i)
		}
	}
	g, err := game.New(game.DefaultConfig(), reverse)
	must(t, err)
	for i := range 3 {
		must(t, g.Join(pid(i), string(pid(i))))
	}
	must(t, g.Start(pid(0), t0))
	for i := range 3 {
		submit(t, g, i, t0)
	}
	// Seats are p2, p1, p0, so p1 receives the chain that p2 started.
	if got := task(t, g, pid(1), t0).Source.Text; got != "text-2" {
		t.Fatalf("source = %q", got)
	}
}

func TestViewKeepsSecrets(t *testing.T) {
	g := started(t, 4)
	must(t, g.Submit(pid(1), g.Turn(), text("secret one"), t0))
	must(t, g.SaveDraft(pid(2), g.Turn(), text("secret two")))
	contains := func(id game.PlayerID, s string) bool {
		b, err := json.Marshal(view(t, g, id, t0))
		must(t, err)
		return strings.Contains(string(b), s)
	}
	if contains(pid(0), "secret") {
		t.Error("player 0 sees other players' work")
	}
	if !contains(pid(1), "secret one") || !contains(pid(2), "secret two") {
		t.Error("players do not see their own work")
	}
	for _, i := range []int{0, 2, 3} {
		must(t, g.Submit(pid(i), g.Turn(), text("other"), t0))
	}
	if !contains(pid(2), "secret one") || contains(pid(3), "secret one") {
		t.Error("only the next player should see the prompt")
	}
	finish(t, g, 4)
	if contains(pid(0), "secret one") {
		t.Error("chain 1 is visible while chain 0 is being revealed")
	}
}

func TestViewUnknownPlayer(t *testing.T) {
	if _, err := lobby(t, 3).View("x", t0); !errors.Is(err, game.ErrUnknownPlayer) {
		t.Fatalf("err = %v", err)
	}
}

func TestRemove(t *testing.T) {
	t.Run("lobby", func(t *testing.T) {
		g := lobby(t, 3)
		if err := g.Remove(pid(1), pid(2), t0); !errors.Is(err, game.ErrNotHost) {
			t.Fatalf("err = %v", err)
		}
		must(t, g.Remove(pid(0), pid(1), t0))
		if n := len(view(t, g, pid(0), t0).Players); n != 2 {
			t.Fatalf("%d players left", n)
		}
		must(t, g.Join("x", "Player 1")) // the name is free again
	})
	t.Run("during game", func(t *testing.T) {
		g := started(t, 3)
		submit(t, g, 0, t0)
		submit(t, g, 1, t0)
		must(t, g.Remove(pid(2), pid(2), t0)) // completes the round
		if g.Turn().Round != 1 {
			t.Fatalf("round = %d", g.Turn().Round)
		}
		if err := g.Reconnect(pid(2), t0); !errors.Is(err, game.ErrUnknownPlayer) {
			t.Fatalf("removed player reconnected: %v", err)
		}
		// Player 0 inherits the chain player 2 never started.
		if k := task(t, g, pid(0), t0).Kind; k != game.KindWrite {
			t.Fatalf("kind = %s", k)
		}
		finish(t, g, 2)
		if g.Phase() != game.PhaseReveal {
			t.Fatalf("phase = %s", g.Phase())
		}
	})
	t.Run("everyone", func(t *testing.T) {
		g := started(t, 3)
		for i := range 3 {
			must(t, g.Remove(pid(i), pid(i), t0))
		}
		if g.Phase() != game.PhaseFinished {
			t.Fatalf("phase = %s", g.Phase())
		}
	})
}

func TestReveal(t *testing.T) {
	g := started(t, 3)
	if err := g.RevealNext(pid(0)); !errors.Is(err, game.ErrWrongPhase) {
		t.Errorf("while playing: err = %v", err)
	}
	finish(t, g, 3)
	if err := g.RevealNext(pid(1)); !errors.Is(err, game.ErrNotHost) {
		t.Errorf("non-host: err = %v", err)
	}
	if _, err := g.Chain(1); !errors.Is(err, game.ErrNotRevealed) {
		t.Errorf("chain 1 is available early: %v", err)
	}
	var shown []int
	for g.Phase() == game.PhaseReveal {
		r := view(t, g, pid(2), t0).Reveal
		shown = append(shown, r.Index*10+len(r.Chain.Entries))
		must(t, g.RevealNext(pid(0)))
	}
	if want := []int{1, 2, 3, 11, 12, 13, 21, 22, 23}; !slices.Equal(shown, want) {
		t.Errorf("entries shown = %v, want %v", shown, want)
	}
	for _, i := range []int{-1, 3} {
		if _, err := g.Chain(i); !errors.Is(err, game.ErrNotRevealed) {
			t.Errorf("chain %d: err = %v", i, err)
		}
	}
	if _, err := lobby(t, 3).Chain(0); !errors.Is(err, game.ErrWrongPhase) {
		t.Errorf("in the lobby: err = %v", err)
	}
}

func TestRevealWithoutEntries(t *testing.T) {
	g := started(t, 3)
	for g.Phase() == game.PhasePlaying {
		next, _ := g.NextDeadline()
		g.Tick(next)
	}
	v := view(t, g, pid(0), t0)
	if v.Phase != game.PhaseFinished || v.Reveal.Index != 0 || len(v.Reveal.Chain.Entries) != 0 {
		t.Fatalf("view = %+v, reveal = %+v", v, v.Reveal)
	}
}

func TestPlayAgain(t *testing.T) {
	g := started(t, 4)
	if err := g.PlayAgain(pid(0)); !errors.Is(err, game.ErrWrongPhase) {
		t.Fatalf("while playing: err = %v", err)
	}
	old := g.Turn()
	must(t, g.Remove(pid(0), pid(3), t0))
	finish(t, g, 3)
	if err := g.PlayAgain(pid(1)); !errors.Is(err, game.ErrNotHost) {
		t.Fatalf("non-host: err = %v", err)
	}
	must(t, g.PlayAgain(pid(0)))
	v := view(t, g, pid(0), t0)
	if v.Phase != game.PhaseLobby || len(v.Players) != 3 || v.Rounds != 0 || v.Reveal != nil {
		t.Fatalf("view after reset = %+v", v)
	}
	must(t, g.Start(pid(0), t0))
	if err := g.Submit(pid(0), old, text("late"), t0); !errors.Is(err, game.ErrStaleTurn) {
		t.Fatalf("answer from the previous game: err = %v", err)
	}
}

func BenchmarkFullGame(b *testing.B) {
	for b.Loop() {
		finish(b, started(b, 12), 12)
	}
}

func BenchmarkView(b *testing.B) {
	g := started(b, 12)
	finish(b, g, 12)
	for g.Phase() == game.PhaseReveal {
		must(b, g.RevealNext(pid(0)))
	}
	for b.Loop() {
		if _, err := g.View(pid(3), t0.Add(time.Second)); err != nil {
			b.Fatal(err)
		}
	}
}
