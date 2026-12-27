package server_test

import (
	"bytes"
	"context"
	"encoding/json"
	"log/slog"
	"net/http"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/coder/websocket"

	"github.com/tpyle/phone/internal/game"
	"github.com/tpyle/phone/internal/server"
)

// logBuffer collects JSON log lines.
type logBuffer struct {
	mu  sync.Mutex
	buf bytes.Buffer
}

func (b *logBuffer) Write(p []byte) (int, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.buf.Write(p)
}

func (b *logBuffer) String() string {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.buf.String()
}

// lines returns the records with the given message.
func (b *logBuffer) lines(tb testing.TB, msg string) []map[string]any {
	tb.Helper()
	var out []map[string]any
	for line := range strings.Lines(b.String()) {
		var m map[string]any
		must(tb, json.Unmarshal([]byte(line), &m))
		if m["msg"] == msg {
			out = append(out, m)
		}
	}
	return out
}

// wait returns the first n records with the given message once they exist.
func (b *logBuffer) wait(tb testing.TB, msg string, n int) []map[string]any {
	tb.Helper()
	for end := time.Now().Add(10 * time.Second); time.Now().Before(end); time.Sleep(5 * time.Millisecond) {
		if l := b.lines(tb, msg); len(l) >= n {
			return l
		}
	}
	tb.Fatalf("no %d lines %q in:\n%s", n, msg, b)
	return nil
}

func logged(opts server.Options) (server.Options, *logBuffer) {
	b := &logBuffer{}
	opts.Log = slog.New(slog.NewJSONHandler(b, nil))
	return opts, b
}

func TestLogReasons(t *testing.T) {
	fast := server.DefaultOptions()
	fast.PingInterval, fast.PingTimeout = 20*time.Millisecond, 100*time.Millisecond
	tests := []struct {
		reason string
		opts   server.Options
		end    func(t *testing.T, srv *server.Server, url, code string, d *device)
	}{
		{"device_closed", server.DefaultOptions(), func(_ *testing.T, _ *server.Server, _, _ string, d *device) {
			_ = d.ws.Close(websocket.StatusGoingAway, "")
		}},
		{"connection_lost", server.DefaultOptions(), func(_ *testing.T, _ *server.Server, _, _ string, d *device) {
			_ = d.ws.CloseNow()
		}},
		{"no_answer", fast, func(*testing.T, *server.Server, string, string, *device) {
			// Nobody reads from the connection, so pings are not answered.
		}},
		{"message_too_big", server.DefaultOptions(), func(t *testing.T, _ *server.Server, _, _ string, d *device) {
			_ = d.ws.Write(t.Context(), websocket.MessageText, make([]byte, 2<<20))
		}},
		{"replaced", server.DefaultOptions(), func(t *testing.T, _ *server.Server, url, code string, d *device) {
			dial(t, url).send(server.ClientMessage{Type: server.TypeResume, Code: code, Token: token(0)})
			d.closed()
		}},
		{"removed", server.DefaultOptions(), func(_ *testing.T, _ *server.Server, _, _ string, d *device) {
			d.send(server.ClientMessage{Type: server.TypeLeave})
			d.closed()
		}},
		{"shutting_down", server.DefaultOptions(), func(t *testing.T, srv *server.Server, _, _ string, d *device) {
			go func() { _ = srv.Close(context.WithoutCancel(t.Context())) }()
			d.closed()
		}},
	}
	for _, tt := range tests {
		t.Run(tt.reason, func(t *testing.T) {
			t.Parallel()
			opts, log := logged(tt.opts)
			srv, url := serve(t, opts)
			code, ds := party(t, url, 1)
			tt.end(t, srv, url, code, ds[0])
			out := log.wait(t, "player disconnected", 1)[0]
			if out["reason"] != tt.reason {
				t.Errorf("reason = %v", out["reason"])
			}
			in := log.lines(t, "player connected")[0]
			if in["via"] != "create" || in["room"] != code || in["player"] != out["player"] || in["conn"] != out["conn"] {
				t.Errorf("lines do not match:\n%v\n%v", in, out)
			}
		})
	}
}

func TestLogRefusals(t *testing.T) {
	t.Parallel()
	opts, log := logged(server.DefaultOptions())
	_, url := serve(t, opts)
	d := dial(t, url)
	for range 10 {
		d.ask(server.ClientMessage{Type: server.TypeResume, Code: strings.Repeat("X", 1000), Token: token(1)})
	}
	lines := log.lines(t, "seat refused")
	if len(lines) != 5 {
		t.Fatalf("%d lines", len(lines))
	}
	if l := lines[0]; l["reason"] != "no_seat" || l["request"] != "resume" || len(l["room"].(string)) > 30 {
		t.Errorf("line = %v", l)
	}
	_ = d.ws.CloseNow()
	if n := len(log.lines(t, "player disconnected")); n != 0 {
		t.Error("a device without a seat was logged as a player")
	}
}

// TestLogIsPrivate plays a little and checks what the log has and has not.
func TestLogIsPrivate(t *testing.T) {
	t.Parallel()
	opts, log := logged(server.DefaultOptions())
	srv, url := serve(t, opts)
	ws, _, err := websocket.Dial(t.Context(), url, &websocket.DialOptions{
		HTTPHeader: http.Header{"User-Agent": {"Test Phone\nmsg=forged " + strings.Repeat("x", 1000)}},
	})
	if err == nil {
		_ = ws.CloseNow()
		t.Fatal("a header with a line break was sent")
	}
	ws, _, err = websocket.Dial(t.Context(), url, &websocket.DialOptions{
		HTTPHeader: http.Header{"User-Agent": {"Test Phone " + strings.Repeat("x", 1000)}},
	})
	must(t, err)
	host := &device{tb: t, ws: ws}
	host.send(server.ClientMessage{Type: server.TypeCreate, Name: "Secretname", Token: token(77)})
	code := host.until(func(m server.ServerMessage) bool { return m.Type == server.TypeJoined }).Code
	for i := range 2 {
		d := dial(t, url)
		if e := d.ask(server.ClientMessage{Type: server.TypeJoin, Code: code, Name: "secretname", Token: token(i)}); e != "name_taken" {
			t.Fatal(e)
		}
		if e := d.ask(server.ClientMessage{Type: server.TypeJoin, Code: code, Name: "Guest" + token(i)[:3+i], Token: token(i)}); e != "" {
			t.Fatal(e)
		}
	}
	host.send(server.ClientMessage{Type: server.TypeStart})
	turn := host.view(playing).View.Task.Turn
	host.ask(server.ClientMessage{Type: server.TypeSubmit, Turn: turn, Content: game.Content{Text: "Secrettext"}})
	go func() { _ = srv.Close(context.WithoutCancel(t.Context())) }()
	host.closed()
	log.wait(t, "player disconnected", 3)

	text := log.String()
	for _, secret := range []string{"ecretname", "Guest", "Secrettext", token(77), "127.0.0.1"} {
		if strings.Contains(text, secret) {
			t.Errorf("the log contains %q:\n%s", secret, text)
		}
	}
	agent, _ := log.lines(t, "player connected")[0]["user_agent"].(string)
	if !strings.HasPrefix(agent, "Test Phone") || len(agent) > 300 {
		t.Errorf("user agent = %q", agent)
	}
}
