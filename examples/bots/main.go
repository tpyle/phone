// Command bots plays games over websockets with simulated players.
//
// Without flags it starts its own server and plays a game in which one player
// loses the connection in every round:
//
//	go run ./examples/bots
//
// With -url and -code, the bots join a room on a running server, which is handy
// for trying things out alone:
//
//	go run ./examples/bots -url ws://localhost:8080/ws -code BCDFG -n 3
package main

import (
	"context"
	"crypto/rand"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"log"
	"log/slog"
	mathrand "math/rand/v2"
	"net/http/httptest"
	"os"
	"os/signal"
	"strings"
	"time"

	"github.com/coder/websocket"

	"github.com/tpyle/phone/internal/game"
	"github.com/tpyle/phone/internal/room"
	"github.com/tpyle/phone/internal/server"
)

func main() {
	url := flag.String("url", "", "websocket URL of a running server; empty starts one")
	code := flag.String("code", "", "room to join; empty creates one")
	n := flag.Int("n", 4, "number of bots")
	flag.Parse()
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt)
	defer stop()
	if err := run(ctx, *url, *code, *n); err != nil {
		log.Fatal(err)
	}
}

func run(ctx context.Context, url, code string, n int) error {
	if n < 1 {
		return errors.New("need at least one bot")
	}
	if url == "" {
		hub, err := room.NewHub(room.DefaultConfig(), mathrand.Shuffle, nil)
		if err != nil {
			return err
		}
		opts := server.DefaultOptions()
		opts.Log = slog.New(slog.DiscardHandler)
		srv := server.New(hub, opts)
		ts := httptest.NewServer(srv)
		defer ts.Close()
		defer func() { _ = srv.Close(context.Background()) }()
		url = "ws" + strings.TrimPrefix(ts.URL, "http")
	}

	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	results := make(chan error, n)
	codes := make(chan string, n)
	for i := range n {
		b := &bot{
			url: url, code: code, name: fmt.Sprintf("Bot %d", i+1), token: rand.Text() + rand.Text(),
			players: n, flaky: i == n-1, onJoin: func(c string) { codes <- c },
		}
		go func() { results <- b.play(ctx) }()
		// Waiting for each bot lets the others learn the code from the first.
		select {
		case code = <-codes:
		case err := <-results:
			return err
		case <-ctx.Done():
			return ctx.Err()
		}
	}
	for range n {
		if err := <-results; err != nil {
			return err
		}
	}
	return nil
}

// bot is a player that reacts to views, and remembers only what a browser would
// keep in local storage: the room code and its token.
type bot struct {
	url, code, name, token string
	players                int  // start the game once this many have joined
	flaky                  bool // drop the connection once per round
	onJoin                 func(code string)

	seated  bool
	views   int // number of views received
	dropped map[game.TurnID]bool
	chains  map[int]game.ChainView // as revealed so far
}

// errDrop makes the bot reconnect.
var errDrop = errors.New("connection lost")

func (b *bot) play(ctx context.Context) error {
	b.dropped = map[game.TurnID]bool{}
	b.chains = map[int]game.ChainView{}
	for failures := 0; ; {
		seen := b.views
		err := b.connect(ctx)
		if !errors.Is(err, errDrop) {
			return err
		}
		if b.views > seen {
			failures = 0
		} else if failures++; failures > 100 {
			return fmt.Errorf("%s: giving up: %w", b.name, err)
		}
		fmt.Printf("%s lost the connection and is coming back\n", b.name)
		select {
		case <-time.After(time.Duration(min(failures, 10)) * 100 * time.Millisecond):
		case <-ctx.Done():
			return ctx.Err()
		}
	}
}

// connect plays over one connection. It returns nil when the game is finished.
func (b *bot) connect(ctx context.Context) error {
	ws, _, err := websocket.Dial(ctx, b.url, nil)
	if err != nil {
		return b.lost(err)
	}
	defer func() { _ = ws.CloseNow() }()
	ws.SetReadLimit(-1)
	send := func(m server.ClientMessage) error {
		data, err := json.Marshal(m)
		if err != nil {
			return err
		}
		return ws.Write(ctx, websocket.MessageText, data)
	}

	hello := server.ClientMessage{Type: server.TypeJoin, Code: b.code, Name: b.name, Token: b.token}
	if b.seated {
		hello.Type = server.TypeResume
	} else if b.code == "" {
		hello.Type = server.TypeCreate
	}
	if err := send(hello); err != nil {
		return err
	}
	for {
		_, data, err := ws.Read(ctx)
		if err != nil {
			return b.lost(err)
		}
		var m server.ServerMessage
		if err := json.Unmarshal(data, &m); err != nil {
			return err
		}
		switch m.Type {
		case server.TypeError:
			// Repeating a request that a newer view made obsolete is harmless.
			if !b.seated {
				return fmt.Errorf("%s: %s", b.name, m.Message)
			}
		case server.TypeJoined:
			if !b.seated {
				b.seated, b.code = true, m.Code
				fmt.Printf("%s joined room %s\n", b.name, m.Code)
				b.onJoin(m.Code)
			}
		case server.TypeView:
			b.views++
			if r := m.View.Reveal; r != nil {
				b.chains[r.Index] = r.Chain
			}
			if m.View.Phase == game.PhaseFinished {
				if m.View.Host == m.View.You {
					printChains(m.View, b.chains)
				}
				return nil
			}
			req, err := b.react(m.View)
			if err != nil {
				return err
			}
			if req != nil {
				if err := send(*req); err != nil {
					return b.lost(err)
				}
			}
		}
	}
}

// lost turns a connection error into errDrop if it makes sense to reconnect.
func (b *bot) lost(err error) error {
	if !b.seated || websocket.CloseStatus(err) == server.StatusEnded {
		return fmt.Errorf("%s: %w", b.name, err)
	}
	return fmt.Errorf("%w: %w", errDrop, err)
}

// react decides what to do about a view, if anything.
func (b *bot) react(v *game.View) (*server.ClientMessage, error) {
	host := v.Host == v.You
	switch v.Phase {
	case game.PhaseLobby:
		if host && len(v.Players) >= b.players {
			return &server.ClientMessage{Type: server.TypeStart}, nil
		}
	case game.PhaseReveal:
		if host {
			return &server.ClientMessage{Type: server.TypeRevealNext}, nil
		}
	case game.PhasePlaying:
		t := v.Task
		if t.Done {
			return nil, nil
		}
		if b.flaky && !b.dropped[t.Turn] {
			b.dropped[t.Turn] = true
			return nil, errDrop
		}
		return &server.ClientMessage{Type: server.TypeSubmit, Turn: t.Turn, Content: b.answer(t)}, nil
	}
	return nil, nil
}

func (b *bot) answer(t *game.TaskView) game.Content {
	switch t.Kind {
	case game.KindDraw:
		x := mathrand.IntN(game.CanvasWidth)
		return game.Content{Drawing: &game.Drawing{Strokes: []game.Stroke{
			{Color: "#1f6feb", Width: 12, Points: []game.Point{{x, 0}, {game.CanvasWidth - x, game.CanvasHeight}}},
		}}}
	case game.KindDescribe:
		return game.Content{Text: fmt.Sprintf("%d blue line(s), says %s", len(t.Source.Drawing.Strokes), b.name)}
	default:
		return game.Content{Text: fmt.Sprintf("whatever %s was thinking at %s", b.name, time.Now().Format(time.TimeOnly))}
	}
}

func printChains(v *game.View, chains map[int]game.ChainView) {
	names := map[game.PlayerID]string{}
	for _, p := range v.Players {
		names[p.ID] = p.Name
	}
	for i := range v.Reveal.Total {
		c := chains[i]
		fmt.Printf("\n%s's chain\n", names[c.Owner])
		for _, e := range c.Entries {
			what := e.Text
			if e.Drawing != nil {
				what = "[drawing]"
			}
			fmt.Printf("  %-8s by %s: %s\n", e.Kind, names[e.Author], what)
		}
	}
}
