// Command phone serves the drawing telephone game.
package main

import (
	"context"
	"errors"
	"flag"
	"log/slog"
	"math/rand/v2"
	"net"
	"net/http"
	"os"
	"os/signal"
	"syscall"
	"time"

	"phone/internal/room"
	"phone/internal/server"
	"phone/internal/web"
)

func main() {
	addr := flag.String("addr", "localhost:8080", "address to listen on")
	trustProxy := flag.Bool("trust-proxy", false,
		"take client addresses from X-Forwarded-For; use only behind a reverse proxy that sets it")
	flag.Parse()

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	ln, err := net.Listen("tcp", *addr)
	if err == nil {
		slog.Info("listening", "url", "http://"+ln.Addr().String())
		opts := server.DefaultOptions()
		opts.TrustProxy = *trustProxy
		err = serve(ctx, ln, server.New(room.NewHub(room.DefaultConfig(), rand.Shuffle), opts))
	}
	if err != nil {
		slog.Error("server failed", "error", err)
		os.Exit(1)
	}
}

// serve offers the web client and games on ln until ctx is done, then shuts
// down gracefully.
func serve(ctx context.Context, ln net.Listener, games *server.Server) error {
	mux := http.NewServeMux()
	mux.Handle("/", web.Handler())
	mux.Handle("GET /ws", games)
	srv := &http.Server{Handler: mux, ReadHeaderTimeout: 10 * time.Second}
	failed := make(chan error, 1)
	go func() { failed <- srv.Serve(ln) }()
	select {
	case err := <-failed:
		return err
	case <-ctx.Done():
	}
	timeout, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	// Shutdown does not know about websockets, so they are closed separately.
	if err := errors.Join(games.Close(timeout), srv.Shutdown(timeout)); err != nil {
		return err
	}
	if err := <-failed; !errors.Is(err, http.ErrServerClosed) {
		return err
	}
	return nil
}
