package game_test

import (
	"errors"
	"strings"
	"testing"

	"github.com/tpyle/phone/internal/game"
)

func TestSubmitTextNormalization(t *testing.T) {
	tests := []struct {
		name, in, want string
		err            error
	}{
		{name: "plain", in: "a cat", want: "a cat"},
		{name: "whitespace", in: "  a \n\t cat ", want: "a cat"},
		{name: "control characters", in: "a \x00 c\x07at", want: "a cat"},
		{name: "joined emoji survive", in: "\U0001F468\u200D\U0001F469", want: "\U0001F468\u200D\U0001F469"},
		{name: "limit counts runes", in: strings.Repeat("\u00e9", game.MaxTextLen), want: strings.Repeat("\u00e9", game.MaxTextLen)},
		{name: "too long", in: strings.Repeat("a", game.MaxTextLen+1), err: game.ErrInvalidContent},
		{name: "not utf-8", in: "\xff", err: game.ErrInvalidContent},
		{name: "empty", in: "", err: game.ErrEmptyContent},
		{name: "only whitespace", in: " \n ", err: game.ErrEmptyContent},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			g := started(t, 3)
			err := g.Submit(pid(0), g.Turn(), text(tt.in), t0)
			if !errors.Is(err, tt.err) {
				t.Fatalf("err = %v, want %v", err, tt.err)
			}
			tv := task(t, g, pid(0), t0)
			if tv.Work.Text != tt.want || tv.Done != (tt.err == nil) {
				t.Errorf("work = %q, done = %v; want %q", tv.Work.Text, tv.Done, tt.want)
			}
		})
	}
}

func TestSubmitDrawingValidation(t *testing.T) {
	stroke := func(color string, width int, pts ...game.Point) game.Content {
		return game.Content{Drawing: &game.Drawing{Strokes: []game.Stroke{{Color: color, Width: width, Points: pts}}}}
	}
	dot := game.Point{1, 1}
	tests := []struct {
		name string
		in   game.Content
		err  error
	}{
		{"dot", stroke("#00ff99", 1, dot), nil},
		{"canvas corners", stroke("#000000", game.MaxStrokeWidth, game.Point{0, 0}, game.Point{game.CanvasWidth, game.CanvasHeight}), nil},
		{"most points", stroke("#000000", 1, make([]game.Point, game.MaxPoints)...), nil},
		{"too many points", stroke("#000000", 1, make([]game.Point, game.MaxPoints+1)...), game.ErrInvalidContent},
		{"too many strokes", game.Content{Drawing: &game.Drawing{Strokes: make([]game.Stroke, game.MaxStrokes+1)}}, game.ErrInvalidContent},
		{"no points", stroke("#000000", 1), game.ErrInvalidContent},
		{"left of canvas", stroke("#000000", 1, game.Point{-1, 0}), game.ErrInvalidContent},
		{"below canvas", stroke("#000000", 1, game.Point{0, game.CanvasHeight + 1}), game.ErrInvalidContent},
		{"zero width", stroke("#000000", 0, dot), game.ErrInvalidContent},
		{"too wide", stroke("#000000", game.MaxStrokeWidth+1, dot), game.ErrInvalidContent},
		{"named color", stroke("red", 1, dot), game.ErrInvalidContent},
		{"color injection", stroke("#00;}*{", 1, dot), game.ErrInvalidContent},
		{"uppercase color", stroke("#FFFFFF", 1, dot), game.ErrInvalidContent},
		{"text instead", text("a cat"), game.ErrInvalidContent},
		{"nothing", game.Content{}, game.ErrEmptyContent},
		{"no strokes", game.Content{Drawing: &game.Drawing{}}, game.ErrEmptyContent},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			g := started(t, 3)
			for i := range 3 {
				submit(t, g, i, t0)
			}
			if err := g.Submit(pid(0), g.Turn(), tt.in, t0); !errors.Is(err, tt.err) {
				t.Fatalf("err = %v, want %v", err, tt.err)
			}
		})
	}
}

func TestDrawingRejectedForText(t *testing.T) {
	g := started(t, 3)
	if err := g.Submit(pid(0), g.Turn(), drawing(1), t0); !errors.Is(err, game.ErrInvalidContent) {
		t.Fatalf("err = %v", err)
	}
}

func TestSubmittedDrawingIsCopied(t *testing.T) {
	g := started(t, 3)
	for i := range 3 {
		submit(t, g, i, t0)
	}
	c := drawing(5)
	must(t, g.Submit(pid(0), g.Turn(), c, t0))
	c.Drawing.Strokes[0].Points[0] = game.Point{999, 999}
	if got := task(t, g, pid(0), t0).Work.Drawing.Strokes[0].Points[0]; got != (game.Point{5, 0}) {
		t.Fatalf("stored drawing changed to %v", got)
	}
}
