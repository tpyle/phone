package server_test

import (
	"bytes"
	"compress/flate"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"math/rand/v2"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/coder/websocket"

	"github.com/tpyle/phone/internal/game"
	"github.com/tpyle/phone/internal/room"
	"github.com/tpyle/phone/internal/server"
)

func must(tb testing.TB, err error) {
	tb.Helper()
	if err != nil {
		tb.Fatal(err)
	}
}

func token(i int) string { return fmt.Sprintf("%032d", i) }

// serve starts a server and returns it with its websocket URL.
func serve(tb testing.TB, opts server.Options) (*server.Server, string) {
	tb.Helper()
	if opts.Log == nil {
		opts.Log = slog.New(slog.DiscardHandler)
	}
	hub, err := room.NewHub(room.DefaultConfig(), rand.Shuffle, nil)
	must(tb, err)
	srv := server.New(hub, opts)
	ts := httptest.NewServer(srv)
	tb.Cleanup(func() {
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		if err := srv.Close(ctx); err != nil {
			tb.Errorf("close: %v", err)
		}
		ts.Close()
	})
	return srv, "ws" + strings.TrimPrefix(ts.URL, "http")
}

// device is a test client.
type device struct {
	tb testing.TB
	ws *websocket.Conn
}

func dial(tb testing.TB, url string) *device {
	tb.Helper()
	ws, _, err := websocket.Dial(tb.Context(), url, &websocket.DialOptions{
		CompressionMode: websocket.CompressionNoContextTakeover,
	})
	must(tb, err)
	ws.SetReadLimit(-1)
	tb.Cleanup(func() { _ = ws.CloseNow() })
	return &device{tb: tb, ws: ws}
}

func (d *device) send(m server.ClientMessage) {
	d.tb.Helper()
	data, err := json.Marshal(m)
	must(d.tb, err)
	must(d.tb, d.ws.Write(d.tb.Context(), websocket.MessageText, data))
}

func (d *device) next() (server.ServerMessage, error) {
	ctx, cancel := context.WithTimeout(d.tb.Context(), 10*time.Second)
	defer cancel()
	var m server.ServerMessage
	_, data, err := d.ws.Read(ctx)
	if err == nil {
		err = json.Unmarshal(data, &m)
	}
	return m, err
}

// until returns the first message that ok accepts.
func (d *device) until(ok func(server.ServerMessage) bool) server.ServerMessage {
	d.tb.Helper()
	for {
		m, err := d.next()
		must(d.tb, err)
		if ok(m) {
			return m
		}
	}
}

// view waits for a view that ok accepts.
func (d *device) view(ok func(*game.View) bool) server.ServerMessage {
	d.tb.Helper()
	return d.until(func(m server.ServerMessage) bool { return m.Type == server.TypeView && ok(m.View) })
}

// ask sends m and returns the error code of the reply, or "".
func (d *device) ask(m server.ClientMessage) string {
	d.tb.Helper()
	m.ID = rand.Int64N(1<<50) + 1
	d.send(m)
	return d.until(func(r server.ServerMessage) bool { return r.ID == m.ID }).Error
}

// closed waits for the connection to end.
func (d *device) closed() (websocket.StatusCode, string) {
	d.tb.Helper()
	for {
		if _, err := d.next(); err != nil {
			var ce websocket.CloseError
			if !errors.As(err, &ce) {
				d.tb.Fatalf("connection failed: %v", err)
			}
			return ce.Code, ce.Reason
		}
	}
}

func party(tb testing.TB, url string, n int) (code string, ds []*device) {
	tb.Helper()
	for i := range n {
		d := dial(tb, url)
		m := server.ClientMessage{Type: server.TypeJoin, Code: code, Name: fmt.Sprintf("P%d", i), Token: token(i)}
		if i == 0 {
			m.Type = server.TypeCreate
		}
		d.send(m)
		code = d.until(func(m server.ServerMessage) bool { return m.Type == server.TypeJoined }).Code
		ds = append(ds, d)
	}
	return code, ds
}

func playing(v *game.View) bool { return v.Phase == game.PhasePlaying }

func TestSeatRequests(t *testing.T) {
	_, url := serve(t, server.DefaultOptions())
	code, _ := party(t, url, 1)
	d := dial(t, url)
	// All of this happens on one connection, as a person would correct a typo.
	for _, tt := range []struct {
		msg  server.ClientMessage
		want string
	}{
		{server.ClientMessage{Type: server.TypePing}, ""},
		{server.ClientMessage{Type: "dance"}, "bad_message"},
		{server.ClientMessage{Type: server.TypeStart}, "bad_message"},
		{server.ClientMessage{Type: server.TypeJoin, Code: "XXXXX", Name: "Bob", Token: token(1)}, "no_room"},
		{server.ClientMessage{Type: server.TypeJoin, Code: code, Name: "p0", Token: token(1)}, "name_taken"},
		{server.ClientMessage{Type: server.TypeJoin, Code: code, Name: "Bob", Token: "short"}, "invalid_token"},
		{server.ClientMessage{Type: server.TypeResume, Code: code, Token: token(1)}, "no_seat"},
		{server.ClientMessage{Type: server.TypeCreate, Name: "", Token: token(1)}, "invalid_name"},
		{server.ClientMessage{Type: server.TypeJoin, Code: strings.ToLower(code), Name: "Bob", Token: token(1)}, ""},
		{server.ClientMessage{Type: server.TypeJoin, Code: code, Name: "Bob", Token: token(1)}, "bad_message"},
		{server.ClientMessage{Type: server.TypePing}, ""},
	} {
		if got := d.ask(tt.msg); got != tt.want {
			t.Errorf("%s: error %q, want %q", tt.msg.Type, got, tt.want)
		}
	}
}

func TestMalformedMessage(t *testing.T) {
	_, url := serve(t, server.DefaultOptions())
	d := dial(t, url)
	must(t, d.ws.Write(t.Context(), websocket.MessageText, []byte("{nope")))
	if m, err := d.next(); err != nil || m.Error != "bad_message" {
		t.Errorf("reply = %+v, %v", m, err)
	}
}

func TestOversizedHello(t *testing.T) {
	_, url := serve(t, server.DefaultOptions())
	d := dial(t, url)
	d.send(server.ClientMessage{Type: server.TypeCreate, Name: strings.Repeat("x", 5000)})
	if code, _ := d.closed(); code != websocket.StatusMessageTooBig {
		t.Errorf("close code = %d", code)
	}
}

func TestLargestDrawingFits(t *testing.T) {
	_, url := serve(t, server.DefaultOptions())
	_, ds := party(t, url, 3)
	ds[0].send(server.ClientMessage{Type: server.TypeStart})
	for _, d := range ds {
		v := d.view(playing).View
		if e := d.ask(server.ClientMessage{Type: server.TypeSubmit, Turn: v.Task.Turn, Content: game.Content{Text: "x"}}); e != "" {
			t.Fatal(e)
		}
	}
	strokes := make([]game.Stroke, game.MaxStrokes)
	for i := range strokes {
		pts := make([]game.Point, game.MaxPoints/game.MaxStrokes)
		for j := range pts {
			pts[j] = game.Point{game.CanvasWidth, game.CanvasHeight}
		}
		strokes[i] = game.Stroke{Color: "#ffffff", Width: game.MaxStrokeWidth, Points: pts}
	}
	second := func(v *game.View) bool { return playing(v) && v.Task.Turn.Round == 1 }
	turn := ds[0].view(second).View.Task.Turn
	if e := ds[0].ask(server.ClientMessage{Type: server.TypeSubmit, Turn: turn, Content: game.Content{Drawing: &game.Drawing{Strokes: strokes}}}); e != "" {
		t.Errorf("error %q", e)
	}
}

// TestFullGame plays from the lobby to the end and on to the next game.
func TestFullGame(t *testing.T) {
	_, url := serve(t, server.DefaultOptions())
	_, ds := party(t, url, 4)
	if e := ds[1].ask(server.ClientMessage{Type: server.TypeStart}); e != "not_host" {
		t.Errorf("start by guest: %q", e)
	}
	if e := ds[0].ask(server.ClientMessage{Type: server.TypeSetMaxRounds, MaxRounds: 3}); e != "" {
		t.Errorf("set rounds: %q", e)
	}
	ds[0].send(server.ClientMessage{Type: server.TypeStart})

	var wg sync.WaitGroup
	for _, d := range ds {
		wg.Go(func() {
			for round := range 3 {
				v := d.view(func(v *game.View) bool { return playing(v) && v.Task.Turn.Round == round }).View
				c := game.Content{Text: "words"}
				if v.Task.Kind == game.KindDraw {
					c = game.Content{Drawing: &game.Drawing{Strokes: []game.Stroke{{Color: "#000000", Width: 1, Points: []game.Point{{1, 1}}}}}}
				}
				d.send(server.ClientMessage{Type: server.TypeDraft, Turn: v.Task.Turn, Content: c})
				d.send(server.ClientMessage{Type: server.TypeSubmit, Turn: v.Task.Turn, Content: c})
			}
			d.view(func(v *game.View) bool { return v.Phase == game.PhaseReveal })
		})
	}
	wg.Wait()
	if t.Failed() {
		return
	}
	for range 4 * 3 {
		if e := ds[0].ask(server.ClientMessage{Type: server.TypeRevealNext}); e != "" {
			t.Fatalf("reveal: %q", e)
		}
	}
	v := ds[3].view(func(v *game.View) bool { return v.Phase == game.PhaseFinished }).View
	if v.Reveal.Total != 4 || v.Reveal.Index != 3 || len(v.Reveal.Chain.Entries) != 3 {
		t.Errorf("reveal = %+v", v.Reveal)
	}
	ds[3].send(server.ClientMessage{Type: server.TypeGetChain, Chain: 1, ID: 7})
	if m := ds[3].until(func(m server.ServerMessage) bool { return m.ID == 7 }); m.Type != server.TypeChain || len(m.Chain.Entries) != 3 {
		t.Errorf("chain 1 = %+v", m)
	}
	if e := ds[3].ask(server.ClientMessage{Type: server.TypeGetChain, Chain: 4}); e != "not_revealed" {
		t.Errorf("chain 4: %q", e)
	}
	if e := ds[0].ask(server.ClientMessage{Type: server.TypePlayAgain}); e != "" {
		t.Errorf("play again: %q", e)
	}
	ds[3].view(func(v *game.View) bool { return v.Phase == game.PhaseLobby })
}

func TestDropAndResume(t *testing.T) {
	_, url := serve(t, server.DefaultOptions())
	code, ds := party(t, url, 3)
	ds[0].send(server.ClientMessage{Type: server.TypeStart})
	turn := ds[2].view(playing).View.Task.Turn
	if e := ds[2].ask(server.ClientMessage{Type: server.TypeDraft, Turn: turn, Content: game.Content{Text: "half"}}); e != "" {
		t.Fatal(e)
	}
	_ = ds[2].ws.CloseNow()
	v := ds[0].view(func(v *game.View) bool { return playing(v) && !v.Players[2].Connected }).View
	if e := ds[0].ask(server.ClientMessage{Type: server.TypeSkip, Turn: turn, Player: v.Players[2].ID}); e != "cannot_skip" {
		t.Errorf("early skip: %q", e)
	}

	back := dial(t, url)
	back.send(server.ClientMessage{Type: server.TypeResume, Code: code, Token: token(2)})
	if got := back.view(playing).View.Task.Work.Text; got != "half" {
		t.Errorf("draft after resuming = %q", got)
	}
	ds[0].view(func(v *game.View) bool { return playing(v) && v.Players[2].Connected })

	// A second tab takes over from the first, which must not fight back.
	tab := dial(t, url)
	tab.send(server.ClientMessage{Type: server.TypeResume, Code: code, Token: token(2)})
	if status, reason := back.closed(); status != server.StatusEnded || reason != "replaced" {
		t.Errorf("first tab closed with %d %q", status, reason)
	}
}

func TestSilentDeviceIsNoticed(t *testing.T) {
	opts := server.DefaultOptions()
	opts.PingInterval, opts.PingTimeout = 20*time.Millisecond, 200*time.Millisecond
	_, url := serve(t, opts)
	_, ds := party(t, url, 2)
	// Pings are only answered while reading, so device 1 now acts like a phone
	// that went to sleep, while device 0 stays connected.
	ds[0].view(func(v *game.View) bool { return len(v.Players) == 2 && !v.Players[1].Connected })
}

func TestHelloTimeout(t *testing.T) {
	opts := server.DefaultOptions()
	opts.HelloTimeout = 50 * time.Millisecond
	_, url := serve(t, opts)
	if _, err := dial(t, url).next(); err == nil || t.Context().Err() != nil {
		t.Error("silent connection was kept")
	}
	_, ds := party(t, url, 1)
	time.Sleep(3 * opts.HelloTimeout)
	if e := ds[0].ask(server.ClientMessage{Type: server.TypeStart}); e != "not_enough_players" {
		t.Errorf("seated device: %q", e)
	}
}

func TestClaimSeat(t *testing.T) {
	_, url := serve(t, server.DefaultOptions())
	code, ds := party(t, url, 3)
	ds[0].send(server.ClientMessage{Type: server.TypeStart})
	_ = ds[2].ws.CloseNow()
	ds[0].view(func(v *game.View) bool { return playing(v) && !v.Players[2].Connected })

	claim := func(i int) *device {
		d := dial(t, url)
		d.send(server.ClientMessage{Type: server.TypeLook, Code: code})
		info := d.until(func(m server.ServerMessage) bool { return m.Type == server.TypeRoom }).Room
		if len(info.Away) != 1 || info.Away[0].Name != "P2" {
			t.Fatalf("info = %+v", info)
		}
		if e := d.ask(server.ClientMessage{Type: server.TypeClaim, Code: code, Player: info.Away[0].ID, Token: token(i)}); e != "" {
			t.Fatalf("claim: %q", e)
		}
		return d
	}
	answer := func(approve bool) {
		m := ds[0].until(func(m server.ServerMessage) bool { return len(m.Claims) == 1 })
		if e := ds[0].ask(server.ClientMessage{Type: server.TypeAnswerClaim, Claim: m.Claims[0].ID, Approve: approve}); e != "" {
			t.Fatalf("answer: %q", e)
		}
	}
	d := claim(8)
	if e := d.ask(server.ClientMessage{Type: server.TypeLeave}); e != "pending" {
		t.Errorf("acting before approval: %q", e)
	}
	answer(false)
	if status, reason := d.closed(); status != server.StatusEnded || reason != "claim_denied" {
		t.Errorf("denied claim closed with %d %q", status, reason)
	}
	d = claim(9)
	answer(true)
	d.until(func(m server.ServerMessage) bool { return m.Type == server.TypeJoined })
	if v := d.view(playing).View; v.You != v.Players[2].ID {
		t.Error("claimant got the wrong seat")
	}
}

func TestLeaveAndRemove(t *testing.T) {
	_, url := serve(t, server.DefaultOptions())
	_, ds := party(t, url, 3)
	ds[1].send(server.ClientMessage{Type: server.TypeLeave})
	if status, reason := ds[1].closed(); status != server.StatusEnded || reason != "removed" {
		t.Errorf("closed with %d %q", status, reason)
	}
	v := ds[0].view(func(v *game.View) bool { return len(v.Players) == 2 && v.Players[1].Name == "P2" }).View
	ds[0].send(server.ClientMessage{Type: server.TypeRemove, Player: v.Players[1].ID})
	if _, reason := ds[2].closed(); reason != "removed" {
		t.Errorf("closed with %q", reason)
	}
}

func TestGuessingIsLimited(t *testing.T) {
	_, url := serve(t, server.DefaultOptions())
	code, _ := party(t, url, 1)
	d := dial(t, url)
	look := func(code string) string {
		m := server.ClientMessage{Type: server.TypeLook, Code: code, ID: 1}
		d.send(m)
		return d.until(func(r server.ServerMessage) bool { return r.ID == 1 }).Error
	}
	for range 50 {
		if e := look(code); e != "" {
			t.Fatalf("looking at an existing room: %q", e)
		}
	}
	for range 20 {
		if e := look("XXXXX"); e != "no_room" {
			t.Fatalf("wrong code: %q", e)
		}
	}
	if e := look("XXXXX"); e != "rate_limited" {
		t.Errorf("after many wrong codes: %q", e)
	}
	// Players on the same network can still get back to their seats.
	if e := d.ask(server.ClientMessage{Type: server.TypeResume, Code: code, Token: token(0)}); e != "" {
		t.Errorf("resume: %q", e)
	}
}

func TestCreatingIsLimited(t *testing.T) {
	_, url := serve(t, server.DefaultOptions())
	for i := range 11 {
		e := dial(t, url).ask(server.ClientMessage{Type: server.TypeCreate, Name: "A", Token: token(i)})
		if want := map[bool]string{true: "rate_limited"}[i == 10]; e != want {
			t.Errorf("room %d: %q, want %q", i, e, want)
		}
	}
}

func TestOtherOriginsAreRefused(t *testing.T) {
	_, url := serve(t, server.DefaultOptions())
	_, resp, err := websocket.Dial(t.Context(), url, &websocket.DialOptions{
		HTTPHeader: http.Header{"Origin": {"https://evil.example"}},
	})
	if err == nil || resp == nil || resp.StatusCode != http.StatusForbidden {
		t.Errorf("response = %v, %v", resp, err)
	}
}

func TestClose(t *testing.T) {
	srv, url := serve(t, server.DefaultOptions())
	_, ds := party(t, url, 1)
	ds = append(ds, dial(t, url)) // without a seat
	var wg sync.WaitGroup
	for _, d := range ds {
		wg.Go(func() {
			if status, reason := d.closed(); status != websocket.StatusGoingAway || reason != "shutting_down" {
				t.Errorf("closed with %d %q", status, reason)
			}
		})
	}
	must(t, srv.Close(t.Context()))
	wg.Wait()
	if _, resp, err := websocket.Dial(t.Context(), url, nil); err == nil || resp.StatusCode != http.StatusServiceUnavailable {
		t.Errorf("dial after close: %v", err)
	}
}

// TestCloseDoesNotWaitForSilentDevices matters for updates, during which some
// phones are always asleep.
func TestCloseDoesNotWaitForSilentDevices(t *testing.T) {
	t.Parallel()
	srv, url := serve(t, server.DefaultOptions())
	party(t, url, 3) // nobody reads from these connections any more
	begin := time.Now()
	must(t, srv.Close(t.Context()))
	if d := time.Since(begin); d > 4*time.Second {
		t.Errorf("closing took %v", d)
	}
}

// BenchmarkEncodeRevealView measures a typical large view: a complete chain of 8
// entries with 3000 points in each drawing.
func BenchmarkEncodeRevealView(b *testing.B) {
	r := rand.New(rand.NewPCG(1, 1))
	draw := func() game.Content {
		d := &game.Drawing{}
		for range 60 {
			s := game.Stroke{Color: "#1f6feb", Width: 8}
			x, y := r.IntN(game.CanvasWidth), r.IntN(game.CanvasHeight)
			for range 50 {
				x = min(max(x+r.IntN(25)-12, 0), game.CanvasWidth)
				y = min(max(y+r.IntN(25)-12, 0), game.CanvasHeight)
				s.Points = append(s.Points, game.Point{x, y})
			}
			d.Strokes = append(d.Strokes, s)
		}
		return game.Content{Drawing: d}
	}
	v := &game.View{Phase: game.PhaseReveal, Reveal: &game.RevealView{Total: 12}}
	for i := range 8 {
		e := game.Entry{Kind: game.KindDescribe, Content: game.Content{Text: "a short description of something"}}
		if i%2 == 1 {
			e = game.Entry{Kind: game.KindDraw, Content: draw()}
		}
		v.Reveal.Chain.Entries = append(v.Reveal.Chain.Entries, e)
	}
	var data []byte
	for b.Loop() {
		var err error
		data, err = json.Marshal(server.ServerMessage{Type: server.TypeView, View: v})
		must(b, err)
	}
	b.ReportMetric(float64(len(data)), "bytes/view")
	b.ReportMetric(float64(deflated(b, data)), "deflated-bytes/view")
}

func deflated(tb testing.TB, data []byte) int {
	tb.Helper()
	var buf bytes.Buffer
	w, err := flate.NewWriter(&buf, flate.BestSpeed)
	must(tb, err)
	_, err = w.Write(data)
	must(tb, err)
	must(tb, w.Close())
	return buf.Len()
}
