package main

import (
	"context"
	"math/rand/v2"
	"net"
	"net/http"
	"path/filepath"
	"testing"
	"time"

	"github.com/coder/websocket"

	"github.com/tpyle/phone/internal/room"
	"github.com/tpyle/phone/internal/server"
)

func listen(t *testing.T) net.Listener {
	t.Helper()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	return ln
}

func games(t *testing.T) *server.Server {
	t.Helper()
	hub, err := room.NewHub(room.DefaultConfig(), rand.Shuffle, nil)
	if err != nil {
		t.Fatal(err)
	}
	return server.New(hub, server.DefaultOptions())
}

func TestRun(t *testing.T) {
	for _, db := range []string{"", filepath.Join(t.TempDir(), "phone.db")} {
		ctx, cancel := context.WithTimeout(t.Context(), 100*time.Millisecond)
		defer cancel()
		if err := run(ctx, "127.0.0.1:0", db, server.DefaultOptions()); err != nil {
			t.Errorf("database %q: %v", db, err)
		}
	}
	if err := run(t.Context(), "127.0.0.1:0", filepath.Join(t.TempDir(), "missing", "x.db"), server.DefaultOptions()); err == nil {
		t.Error("no error for an unusable database")
	}
	if err := run(t.Context(), "nonsense", "", server.DefaultOptions()); err == nil {
		t.Error("no error for an unusable address")
	}
}

func TestServeUntilCanceled(t *testing.T) {
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	ln := listen(t)
	done := make(chan error, 1)
	go func() { done <- serve(ctx, ln, games(t)) }()

	resp, err := http.Get("http://" + ln.Addr().String())
	if err != nil {
		t.Fatal(err)
	}
	_ = resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		t.Errorf("status = %d", resp.StatusCode)
	}

	ws, _, err := websocket.Dial(t.Context(), "ws://"+ln.Addr().String()+"/ws", nil)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = ws.CloseNow() }()
	cancel()
	if _, _, err := ws.Read(t.Context()); websocket.CloseStatus(err) != websocket.StatusGoingAway {
		t.Errorf("websocket closed with %v", err)
	}
	if err := <-done; err != nil {
		t.Errorf("serve returned %v", err)
	}
}

func TestServeReportsListenerFailure(t *testing.T) {
	ln := listen(t)
	_ = ln.Close()
	if err := serve(t.Context(), ln, games(t)); err == nil {
		t.Error("no error for a closed listener")
	}
}
