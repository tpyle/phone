// Command playthrough drives the game engine through a short game in which one
// player's phone goes to sleep, and prints the finished chains.
package main

import (
	"fmt"
	"log"
	"time"

	"github.com/tpyle/phone/internal/game"
)

func main() {
	if err := run(); err != nil {
		log.Fatal(err)
	}
}

func run() error {
	keepOrder := func(int, func(i, j int)) {} // use rand.Shuffle in a real game
	g, err := game.New(game.DefaultConfig(), keepOrder)
	if err != nil {
		return err
	}
	ids := []game.PlayerID{"ann", "bob", "cat"}
	for _, id := range ids {
		if err := g.Join(id, string(id)); err != nil {
			return err
		}
	}
	now := time.Now()
	if err := g.Start("ann", now); err != nil {
		return err
	}

	// Bob saves a draft, drops out for ten minutes and picks up where he was.
	if err := g.SaveDraft("bob", g.Turn(), game.Content{Text: "a very sl"}); err != nil {
		return err
	}
	if err := g.Disconnect("bob", now.Add(5*time.Second)); err != nil {
		return err
	}
	now = now.Add(10 * time.Minute)
	g.Tick(now) // ends the turns of ann and cat, but waits for bob
	if err := g.Reconnect("bob", now); err != nil {
		return err
	}
	v, err := g.View("bob", now)
	if err != nil {
		return err
	}
	fmt.Printf("bob is back with draft %q and %d seconds left\n\n", v.Task.Work.Text, v.Task.RemainingMS/1000)

	for g.Phase() == game.PhasePlaying {
		for _, id := range ids {
			v, err := g.View(id, now)
			if err != nil {
				return err
			}
			if v.Task == nil || v.Task.Done {
				continue
			}
			if err := g.Submit(id, v.Task.Turn, play(id, v.Task.Kind), now); err != nil {
				return err
			}
		}
	}
	for g.Phase() == game.PhaseReveal {
		if err := g.RevealNext(g.Host()); err != nil {
			return err
		}
	}

	for i := range ids {
		chain, err := g.Chain(i)
		if err != nil {
			return err
		}
		fmt.Printf("%s's chain\n", chain.Owner)
		for _, e := range chain.Entries {
			what := e.Text
			if e.Drawing != nil {
				what = fmt.Sprintf("[drawing with %d stroke(s)]", len(e.Drawing.Strokes))
			}
			fmt.Printf("  %-8s by %s: %s\n", e.Kind, e.Author, what)
		}
	}
	return nil
}

func play(id game.PlayerID, k game.Kind) game.Content {
	if k == game.KindDraw {
		return game.Content{Drawing: &game.Drawing{Strokes: []game.Stroke{
			{Color: "#000000", Width: 10, Points: []game.Point{{100, 100}, {800, 600}}},
		}}}
	}
	return game.Content{Text: fmt.Sprintf("%s's idea", id)}
}
