package game_test

import (
	"fmt"
	"testing"
	"time"

	"github.com/tpyle/phone/internal/game"
)

// t0 is an arbitrary start time.
var t0 = time.Date(2030, 1, 1, 12, 0, 0, 0, time.UTC)

// noShuffle seats players in joining order.
func noShuffle(int, func(i, j int)) {}

func pid(i int) game.PlayerID { return game.PlayerID(fmt.Sprintf("p%d", i)) }

func text(s string) game.Content { return game.Content{Text: s} }

func drawing(x int) game.Content {
	return game.Content{Drawing: &game.Drawing{Strokes: []game.Stroke{
		{Color: "#000000", Width: 8, Points: []game.Point{{x, 0}, {x, 100}}},
	}}}
}

// answer returns valid content for k that is recognizable by n.
func answer(k game.Kind, n int) game.Content {
	if k == game.KindDraw {
		return drawing(n)
	}
	return text(fmt.Sprintf("text-%d", n))
}

func must(tb testing.TB, err error) {
	tb.Helper()
	if err != nil {
		tb.Fatal(err)
	}
}

func lobby(tb testing.TB, n int) *game.Game {
	tb.Helper()
	g, err := game.New(game.DefaultConfig(), noShuffle)
	must(tb, err)
	for i := range n {
		must(tb, g.Join(pid(i), fmt.Sprintf("Player %d", i)))
	}
	return g
}

func started(tb testing.TB, n int) *game.Game {
	tb.Helper()
	g := lobby(tb, n)
	must(tb, g.Start(pid(0), t0))
	return g
}

func view(tb testing.TB, g *game.Game, id game.PlayerID, now time.Time) game.View {
	tb.Helper()
	v, err := g.View(id, now)
	must(tb, err)
	return v
}

func task(tb testing.TB, g *game.Game, id game.PlayerID, now time.Time) *game.TaskView {
	tb.Helper()
	v := view(tb, g, id, now)
	if v.Task == nil {
		tb.Fatalf("%s has no task in phase %s", id, v.Phase)
	}
	return v.Task
}

// submit answers the current turn of player i. The content encodes the round
// and the player.
func submit(tb testing.TB, g *game.Game, i int, now time.Time) {
	tb.Helper()
	k := task(tb, g, pid(i), now).Kind
	must(tb, g.Submit(pid(i), g.Turn(), answer(k, g.Turn().Round*100+i), now))
}

// finish plays all remaining rounds of a game with n players.
func finish(tb testing.TB, g *game.Game, n int) {
	tb.Helper()
	for g.Phase() == game.PhasePlaying {
		for i := range n {
			submit(tb, g, i, t0)
		}
	}
}
