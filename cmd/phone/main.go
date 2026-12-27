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

	"github.com/tpyle/phone/internal/room"
	"github.com/tpyle/phone/internal/server"
	"github.com/tpyle/phone/internal/store"
	"github.com/tpyle/phone/internal/web"
)

// lockWait is how long to wait for another server to release the database. It
// is longer than the time that server has to shut down.
const lockWait = 15 * time.Second

func main() {
	addr := flag.String("addr", "localhost:8080", "address to listen on")
	db := flag.String("db", "phone.db", "database file for running games; empty keeps them in memory only")
	trustProxy := flag.Bool("trust-proxy", false,
		"take client addresses from X-Forwarded-For; use only behind a reverse proxy that sets it")
	flag.Parse()

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	opts := server.DefaultOptions()
	opts.TrustProxy = *trustProxy
	if err := run(ctx, *addr, *db, opts); err != nil {
		slog.Error("server failed", "error", err)
		os.Exit(1)
	}
}

// run serves games on addr until ctx is done, and keeps them in the database
// file db unless it is empty.
func run(ctx context.Context, addr, db string, opts server.Options) (err error) {
	var rooms room.Store // stays a nil interface without a database
	if db != "" {
		s, openErr := store.Open(db, lockWait)
		if openErr != nil {
			return openErr
		}
		defer func() { err = errors.Join(err, s.Close()) }()
		rooms = s
	}
	hub, err := room.NewHub(room.DefaultConfig(), rand.Shuffle, rooms)
	if err != nil {
		return err
	}
	defer hub.Close() // before the database

	ln, err := net.Listen("tcp", addr)
	if err != nil {
		return err
	}
	slog.Info("listening", "url", "http://"+ln.Addr().String())
	return serve(ctx, ln, server.New(hub, opts))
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
