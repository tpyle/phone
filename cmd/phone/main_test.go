package main

import (
	"context"
	"math/rand/v2"
	"net"
	"net/http"
	"testing"

	"github.com/coder/websocket"

	"phone/internal/room"
	"phone/internal/server"
)

func listen(t *testing.T) net.Listener {
	t.Helper()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	return ln
}

func games() *server.Server {
	return server.New(room.NewHub(room.DefaultConfig(), rand.Shuffle), server.DefaultOptions())
}

func TestServeUntilCanceled(t *testing.T) {
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	ln := listen(t)
	done := make(chan error, 1)
	go func() { done <- serve(ctx, ln, games()) }()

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
	if err := serve(t.Context(), ln, games()); err == nil {
		t.Error("no error for a closed listener")
	}
}
