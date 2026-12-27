package game

import (
	"errors"
	"fmt"
	"slices"
	"strings"
	"unicode"
	"unicode/utf8"
)

// Drawings use a fixed logical canvas so that they scale to any screen.
const (
	// CanvasWidth is the largest X coordinate of a [Point].
	CanvasWidth = 1600
	// CanvasHeight is the largest Y coordinate of a [Point].
	CanvasHeight = 1200
)

// Limits on player supplied content.
const (
	// MaxTextLen is the maximum length of a prompt or description, in runes.
	MaxTextLen = 200
	// MaxNameLen is the maximum length of a player name, in runes.
	MaxNameLen = 24
	// MaxStrokes is the maximum number of strokes in a drawing.
	MaxStrokes = 5000
	// MaxPoints is the maximum number of points in a drawing, over all strokes.
	MaxPoints = 50000
	// MaxStrokeWidth is the maximum stroke width in canvas units.
	MaxStrokeWidth = 200
)

// ErrInvalidContent is wrapped by every error that reports unusable content.
var ErrInvalidContent = errors.New("invalid content")

// Kind says what sort of content a turn asks for.
type Kind string

const (
	// KindWrite asks for an original prompt.
	KindWrite Kind = "write"
	// KindDraw asks for a drawing of a text.
	KindDraw Kind = "draw"
	// KindDescribe asks for a description of a drawing.
	KindDescribe Kind = "describe"
)

// Point is an X, Y position on the logical canvas.
type Point [2]int

// Stroke is a line through one or more points. A single point is a dot.
type Stroke struct {
	// Color is a lowercase "#rrggbb" value.
	Color  string  `json:"color"`
	Width  int     `json:"width"`
	Points []Point `json:"points"`
}

// Drawing is a list of strokes, painted in order.
type Drawing struct {
	Strokes []Stroke `json:"strokes"`
}

// Content is what a player produces in a turn: a drawing for [KindDraw], and
// text for the other kinds.
type Content struct {
	Text    string   `json:"text,omitempty"`
	Drawing *Drawing `json:"drawing,omitempty"`
}

// empty reports whether c holds nothing worth passing on to the next player.
func (c Content) empty() bool {
	return c.Text == "" && (c.Drawing == nil || len(c.Drawing.Strokes) == 0)
}

// normalize returns a cleaned deep copy of c, or an error if c does not suit k.
// Empty content is accepted.
func (c Content) normalize(k Kind) (Content, error) {
	if k == KindDraw {
		if c.Text != "" {
			return Content{}, fmt.Errorf("%w: expected a drawing, got text", ErrInvalidContent)
		}
		if c.Drawing == nil {
			return Content{}, nil
		}
		d, err := c.Drawing.validated()
		if err != nil {
			return Content{}, err
		}
		return Content{Drawing: d}, nil
	}
	if c.Drawing != nil {
		return Content{}, fmt.Errorf("%w: expected text, got a drawing", ErrInvalidContent)
	}
	text, err := cleanText(c.Text, MaxTextLen)
	if err != nil {
		return Content{}, err
	}
	return Content{Text: text}, nil
}

// validated returns a deep copy of d after checking it against the limits.
func (d *Drawing) validated() (*Drawing, error) {
	if len(d.Strokes) > MaxStrokes {
		return nil, fmt.Errorf("%w: more than %d strokes", ErrInvalidContent, MaxStrokes)
	}
	out := &Drawing{Strokes: make([]Stroke, len(d.Strokes))}
	total := 0
	for i, s := range d.Strokes {
		if !validColor(s.Color) {
			return nil, fmt.Errorf("%w: stroke %d: bad color", ErrInvalidContent, i)
		}
		if s.Width < 1 || s.Width > MaxStrokeWidth {
			return nil, fmt.Errorf("%w: stroke %d: bad width", ErrInvalidContent, i)
		}
		if len(s.Points) == 0 {
			return nil, fmt.Errorf("%w: stroke %d: no points", ErrInvalidContent, i)
		}
		if total += len(s.Points); total > MaxPoints {
			return nil, fmt.Errorf("%w: more than %d points", ErrInvalidContent, MaxPoints)
		}
		for _, p := range s.Points {
			if p[0] < 0 || p[0] > CanvasWidth || p[1] < 0 || p[1] > CanvasHeight {
				return nil, fmt.Errorf("%w: stroke %d: point off canvas", ErrInvalidContent, i)
			}
		}
		s.Points = slices.Clone(s.Points)
		out.Strokes[i] = s
	}
	return out, nil
}

func validColor(c string) bool {
	if len(c) != 7 || c[0] != '#' {
		return false
	}
	for _, b := range []byte(c[1:]) {
		if (b < '0' || b > '9') && (b < 'a' || b > 'f') {
			return false
		}
	}
	return true
}

// cleanText drops control characters, collapses whitespace runs to one space
// and enforces a maximum length in runes.
func cleanText(s string, limit int) (string, error) {
	if !utf8.ValidString(s) {
		return "", fmt.Errorf("%w: text is not UTF-8", ErrInvalidContent)
	}
	s = strings.Map(func(r rune) rune {
		if unicode.IsControl(r) && !unicode.IsSpace(r) {
			return -1
		}
		return r
	}, s)
	s = strings.Join(strings.Fields(s), " ")
	if utf8.RuneCountInString(s) > limit {
		return "", fmt.Errorf("%w: text is longer than %d characters", ErrInvalidContent, limit)
	}
	return s, nil
}
