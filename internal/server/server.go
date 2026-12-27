// Package server connects devices to rooms over websockets.
//
// Devices send [ClientMessage] values and receive [ServerMessage] values, both
// encoded as JSON text messages. A device first gets a seat by creating,
// joining, resuming or claiming one, and may retry on the same connection if
// that fails. From then on it receives a complete view after every change.
package server

import (
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"net/http"
	"sync"
	"sync/atomic"
	"time"

	"github.com/coder/websocket"

	"github.com/tpyle/phone/internal/game"
	"github.com/tpyle/phone/internal/room"
)

const (
	// Message size limits before and after a device has a seat. The latter
	// leaves room for the largest drawing.
	helloReadLimit = 4 << 10
	gameReadLimit  = 1 << 20

	writeTimeout = 30 * time.Second
	// closeTimeout is how long a device may take to confirm that the connection
	// is closed. It is short, because sleeping devices would otherwise hold up
	// the shutdown of the server.
	closeTimeout = 2 * time.Second
)

// Options configures a [Server].
type Options struct {
	// TrustProxy takes client addresses from X-Forwarded-For. Set it only if
	// every request passes through a proxy that sets this header.
	TrustProxy bool
	// PingInterval is the pause between checks that a device is still there,
	// and PingTimeout how long it may take to answer.
	PingInterval, PingTimeout time.Duration
	// HelloTimeout is how long a device without a seat may stay silent.
	HelloTimeout time.Duration
	// Log receives a record of connections. If it is nil, slog.Default is used.
	Log *slog.Logger
}

// DefaultOptions returns the standard settings.
func DefaultOptions() Options {
	return Options{PingInterval: 10 * time.Second, PingTimeout: 15 * time.Second, HelloTimeout: 5 * time.Minute}
}

// Server is an [http.Handler] for websocket connections.
type Server struct {
	hub  *room.Hub
	opts Options

	// lookups limits attempts to find a room by its code, and creates limits
	// new rooms. Successful lookups are free, because everyone at a party may
	// share one address.
	lookups, creates *limiter

	lastConn atomic.Int64 // number of the latest connection, for the log

	mu      sync.Mutex
	closed  bool
	closing chan struct{}
	conns   sync.WaitGroup
}

// New returns a server for the rooms in hub.
func New(hub *room.Hub, opts Options) *Server {
	if opts.Log == nil {
		opts.Log = slog.Default()
	}
	return &Server{
		hub:     hub,
		opts:    opts,
		lookups: newLimiter(20, 6*time.Second),
		creates: newLimiter(10, time.Minute),
		closing: make(chan struct{}),
	}
}

// Close closes the hub and all connections, and waits until they are finished
// or ctx is done.
func (s *Server) Close(ctx context.Context) error {
	s.mu.Lock()
	if !s.closed {
		s.closed = true
		close(s.closing)
	}
	s.mu.Unlock()
	s.hub.Close()

	finished := make(chan struct{})
	go func() {
		s.conns.Wait()
		close(finished)
	}()
	select {
	case <-finished:
		return nil
	case <-ctx.Done():
		return ctx.Err()
	}
}

// begin registers a connection, unless the server is closing.
func (s *Server) begin() bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.closed {
		return false
	}
	s.conns.Add(1)
	return true
}

// ServeHTTP upgrades the request and serves the connection until it ends.
// Requests from pages of another origin are refused.
func (s *Server) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	if !s.begin() {
		http.Error(w, room.ErrShuttingDown.Error(), http.StatusServiceUnavailable)
		return
	}
	defer s.conns.Done()
	ws, err := websocket.Accept(w, r, &websocket.AcceptOptions{
		CompressionMode: websocket.CompressionNoContextTakeover,
	})
	if err != nil {
		return // Accept has replied
	}
	defer func() { _ = ws.CloseNow() }()
	c := &conn{
		srv:    s,
		ws:     ws,
		client: clientKey(r, s.opts.TrustProxy),
		seated: make(chan *room.Session, 1),
		log:    newConnLog(s.opts.Log, s.lastConn.Add(1), r.UserAgent()),
	}
	c.serve(r.Context())
}

// conn is one websocket connection. One goroutine reads and answers requests,
// and another sends views and pings.
type conn struct {
	srv    *Server
	ws     *websocket.Conn
	client string // rate limiting key

	session *room.Session      // used by the reading goroutine only
	seated  chan *room.Session // hands session to the sending goroutine

	abort context.CancelFunc // breaks the connection

	log *connLog
}

func (c *conn) serve(ctx context.Context) {
	ctx, cancel := context.WithCancel(ctx)
	c.abort = cancel
	sent := make(chan struct{})
	go func() {
		defer close(sent)
		defer cancel()
		c.send(ctx)
	}()
	c.receive(ctx)
	if c.session != nil {
		c.session.Close()
	}
	cancel()
	<-sent
	c.log.disconnected()
}

// receive handles requests until the connection fails.
func (c *conn) receive(ctx context.Context) {
	c.ws.SetReadLimit(helloReadLimit)
	for {
		data, err := c.read(ctx)
		if err != nil {
			c.log.ending(readFailure(err))
			return
		}
		var m ClientMessage
		reply := ServerMessage{Type: TypeOK}
		if json.Unmarshal(data, &m) != nil {
			err = errBadMessage
		} else if m.Type == TypePing {
			// The reply is all there is to it.
		} else if c.session == nil {
			if reply, err = c.hello(m); err != nil {
				c.log.refused(m, err)
			}
		} else if m.Type == TypeGetChain {
			var chain game.ChainView
			chain, err = c.session.Chain(m.Chain)
			reply = ServerMessage{Type: TypeChain, Chain: &chain}
		} else {
			err = c.play(m)
		}
		if err != nil {
			reply = ServerMessage{Type: TypeError, Error: errorCode(err), Message: err.Error()}
		}
		reply.ID = m.ID
		if c.write(ctx, reply) != nil {
			c.log.ending(reasonLost)
			return
		}
	}
}

func (c *conn) read(ctx context.Context) ([]byte, error) {
	if c.session == nil {
		var cancel context.CancelFunc
		ctx, cancel = context.WithTimeout(ctx, c.srv.opts.HelloTimeout)
		defer cancel()
	}
	_, data, err := c.ws.Read(ctx)
	return data, err
}

func (c *conn) write(ctx context.Context, m ServerMessage) error {
	data, err := json.Marshal(m)
	if err != nil {
		return err
	}
	ctx, cancel := context.WithTimeout(ctx, writeTimeout)
	defer cancel()
	return c.ws.Write(ctx, websocket.MessageText, data)
}

// hello handles the requests of a device that has no seat.
func (c *conn) hello(m ClientMessage) (ServerMessage, error) {
	ok := ServerMessage{Type: TypeOK}
	hub := c.srv.hub
	switch m.Type {
	case TypeCreate:
		if !c.srv.creates.take(c.client) {
			return ok, errRateLimited
		}
		s, err := hub.Create(m.Name, m.Token)
		if err != nil {
			c.srv.creates.refund(c.client)
		}
		return ok, c.seat(m, s, err)
	case TypeResume:
		s, err := hub.Resume(m.Code, m.Token)
		return ok, c.seat(m, s, err)
	case TypeJoin, TypeLook, TypeClaim:
	default:
		return ok, errBadMessage
	}

	if !c.srv.lookups.take(c.client) {
		return ok, errRateLimited
	}
	var err error
	switch m.Type {
	case TypeJoin:
		var s *room.Session
		s, err = hub.Join(m.Code, m.Name, m.Token)
		err = c.seat(m, s, err)
	case TypeLook:
		var info room.Info
		info, err = hub.Look(m.Code)
		ok = ServerMessage{Type: TypeRoom, Room: &info}
	case TypeClaim:
		// Claims interrupt the host, so they always count against the limit.
		s, err := hub.Claim(m.Code, m.Player, m.Token)
		return ok, c.seat(m, s, err)
	}
	if !errors.Is(err, room.ErrNoRoom) {
		c.srv.lookups.refund(c.client)
	}
	return ok, err
}

// seat adopts the session that m asked for, unless err is set.
func (c *conn) seat(m ClientMessage, s *room.Session, err error) error {
	if err != nil {
		return err
	}
	c.session = s
	c.log.via = m.Type
	c.seated <- s
	c.ws.SetReadLimit(gameReadLimit)
	return nil
}

// play handles the requests of a device that has a seat.
func (c *conn) play(m ClientMessage) error {
	s := c.session
	me := s.Player()
	var action func(g *game.Game, now time.Time) error
	switch m.Type {
	case TypeDraft:
		return s.SaveDraft(m.Turn, m.Content)
	case TypeAnswerClaim:
		return s.AnswerClaim(m.Claim, m.Approve)
	case TypeStart:
		action = func(g *game.Game, now time.Time) error { return g.Start(me, now) }
	case TypeSetMaxRounds:
		action = func(g *game.Game, _ time.Time) error { return g.SetMaxRounds(me, m.MaxRounds) }
	case TypeSubmit:
		action = func(g *game.Game, now time.Time) error { return g.Submit(me, m.Turn, m.Content, now) }
	case TypeSkip:
		action = func(g *game.Game, now time.Time) error { return g.Skip(me, m.Player, m.Turn, now) }
	case TypeRevealNext:
		action = func(g *game.Game, _ time.Time) error { return g.RevealNext(me) }
	case TypePlayAgain:
		action = func(g *game.Game, _ time.Time) error { return g.PlayAgain(me) }
	case TypeRemove:
		action = func(g *game.Game, now time.Time) error { return g.Remove(me, m.Player, now) }
	case TypeLeave:
		action = func(g *game.Game, now time.Time) error { return g.Remove(me, me, now) }
	default:
		return errBadMessage
	}
	return s.Do(action)
}

// send pushes views and pings until the connection fails or the session ends.
//
// Pings share this goroutine with views so that a ping never waits behind a
// large view on a slow connection and times out because of it.
func (c *conn) send(ctx context.Context) {
	ping := time.NewTicker(c.srv.opts.PingInterval)
	defer ping.Stop()
	var (
		session *room.Session
		updates <-chan struct{}
		done    <-chan struct{}
		joined  bool
	)
	for {
		var err error
		select {
		case <-ctx.Done():
			return
		case <-c.srv.closing:
			c.log.ending(errorCode(room.ErrShuttingDown))
			c.close(websocket.StatusGoingAway, errorCode(room.ErrShuttingDown))
			return
		case <-done:
			c.end(session.Err())
			return
		case session = <-c.seated:
			updates, done = session.Updates(), session.Done()
		case <-updates:
			joined, err = c.sendUpdate(ctx, session, joined)
		case <-ping.C:
			err = c.ping(ctx)
		}
		if err != nil {
			if errors.Is(err, errNoPong) {
				c.log.ending(reasonNoPong)
			} else {
				c.log.ending(reasonLost)
			}
			return
		}
	}
}

// sendUpdate sends the current view, preceded by the news that the device has a
// seat if joined is false. It returns the new value of joined.
func (c *conn) sendUpdate(ctx context.Context, s *room.Session, joined bool) (bool, error) {
	u, err := s.Update()
	if err != nil {
		return joined, nil // pending, or ended and about to be handled as such
	}
	if !joined {
		c.log.connected(u.Code, s.Player())
		if err := c.write(ctx, ServerMessage{Type: TypeJoined, Code: u.Code, Player: s.Player()}); err != nil {
			return false, err
		}
	}
	return true, c.write(ctx, ServerMessage{Type: TypeView, View: &u.View, Claims: u.Claims})
}

// errNoPong is returned by conn.ping if the device does not answer in time.
var errNoPong = errors.New("no answer to a ping")

func (c *conn) ping(ctx context.Context) error {
	ctx, cancel := context.WithTimeout(ctx, c.srv.opts.PingTimeout)
	defer cancel()
	err := c.ws.Ping(ctx)
	if err != nil && errors.Is(ctx.Err(), context.DeadlineExceeded) {
		return errNoPong
	}
	return err
}

// end closes the connection after its session ended for the given reason.
func (c *conn) end(reason error) {
	c.log.ending(errorCode(reason))
	code := websocket.StatusCode(StatusEnded)
	if errors.Is(reason, room.ErrShuttingDown) {
		code = websocket.StatusGoingAway
	}
	c.close(code, errorCode(reason))
}

// close tells the device that the connection is over and why.
func (c *conn) close(code websocket.StatusCode, reason string) {
	// The library waits longer than that, and CloseNow has no effect while it
	// does. Aborting the pending read breaks the connection instead.
	defer time.AfterFunc(closeTimeout, c.abort).Stop()
	_ = c.ws.Close(code, reason)
}
