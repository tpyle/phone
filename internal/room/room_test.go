package room_test

import (
	"errors"
	"fmt"
	"math/rand/v2"
	"strings"
	"sync"
	"testing"
	"testing/synctest"
	"time"

	"github.com/tpyle/phone/internal/game"
	"github.com/tpyle/phone/internal/room"
)

func must(tb testing.TB, err error) {
	tb.Helper()
	if err != nil {
		tb.Fatal(err)
	}
}

func token(i int) string { return fmt.Sprintf("%032d", i) }

func newHub() *room.Hub { return savingHub(nil) }

// savingHub returns a hub that uses store.
func savingHub(store room.Store) *room.Hub {
	h, err := room.NewHub(room.DefaultConfig(), rand.Shuffle, store)
	if err != nil {
		panic(err)
	}
	return h
}

// fill creates a room with n connected players. Player i uses token(i).
func fill(tb testing.TB, h *room.Hub, n int) (code string, s []*room.Session) {
	tb.Helper()
	first, err := h.Create("Player 0", token(0))
	must(tb, err)
	s = append(s, first)
	code = update(tb, first).Code
	for i := 1; i < n; i++ {
		next, err := h.Join(code, fmt.Sprintf("Player %d", i), token(i))
		must(tb, err)
		s = append(s, next)
	}
	return code, s
}

func update(tb testing.TB, s *room.Session) room.Update {
	tb.Helper()
	u, err := s.Update()
	must(tb, err)
	return u
}

func start(s *room.Session) error {
	return s.Do(func(g *game.Game, now time.Time) error { return g.Start(s.Player(), now) })
}

func submit(s *room.Session) error {
	u, err := s.Update()
	if err != nil {
		return err
	}
	if u.View.Task == nil {
		return game.ErrStaleTurn
	}
	c := game.Content{Text: "words"}
	if u.View.Task.Kind == game.KindDraw {
		c = game.Content{Drawing: &game.Drawing{Strokes: []game.Stroke{{Color: "#000000", Width: 1, Points: []game.Point{{1, 1}}}}}}
	}
	return s.Do(func(g *game.Game, now time.Time) error {
		return g.Submit(s.Player(), u.View.Task.Turn, c, now)
	})
}

// notified reports whether an update is waiting, and consumes it.
func notified(s *room.Session) bool {
	select {
	case <-s.Updates():
		return true
	default:
		return false
	}
}

func wantEnd(tb testing.TB, s *room.Session, want error) {
	tb.Helper()
	if err := s.Err(); !errors.Is(err, want) {
		tb.Errorf("session ended with %v, want %v", err, want)
	}
	if _, err := s.Update(); !errors.Is(err, want) {
		tb.Errorf("update after the end: %v, want %v", err, want)
	}
}

func TestCreateAndJoin(t *testing.T) {
	h := newHub()
	code, s := fill(t, h, 2)
	if len(code) != room.CodeLen || strings.ContainsAny(code, "AEIOUYL01") {
		t.Errorf("code = %q", code)
	}
	if v := update(t, s[1]).View; len(v.Players) != 2 || v.Host != s[0].Player() || v.You != s[1].Player() {
		t.Errorf("view = %+v", v)
	}
	if _, err := h.Join(" "+strings.ToLower(code)+" ", "Sloppy typist", token(9)); err != nil {
		t.Errorf("lowercase code: %v", err)
	}
	if _, err := h.Join(code, "player 1", token(8)); !errors.Is(err, game.ErrNameTaken) {
		t.Errorf("same name: %v", err)
	}
	if _, err := h.Join("nope", "X", token(8)); !errors.Is(err, room.ErrNoRoom) {
		t.Errorf("unknown code: %v", err)
	}
	for _, bad := range []string{"", strings.Repeat("x", room.MinTokenLen-1), strings.Repeat("x", room.MaxTokenLen+1)} {
		_, e1 := h.Create("X", bad)
		_, e2 := h.Join(code, "X", bad)
		_, e3 := h.Resume(code, bad)
		_, e4 := h.Claim(code, s[0].Player(), bad)
		for _, err := range []error{e1, e2, e3, e4} {
			if !errors.Is(err, room.ErrInvalidToken) {
				t.Errorf("token of length %d: %v", len(bad), err)
			}
		}
	}
	if _, err := h.Create(" ", token(1)); !errors.Is(err, game.ErrInvalidName) {
		t.Errorf("blank name: %v", err)
	}
}

func TestRoomLimit(t *testing.T) {
	cfg := room.DefaultConfig()
	cfg.MaxRooms = 1
	h, err := room.NewHub(cfg, rand.Shuffle, nil)
	must(t, err)
	s, err := h.Create("A", token(0))
	must(t, err)
	if _, err := h.Create("B", token(1)); !errors.Is(err, room.ErrServerFull) {
		t.Fatalf("second room: %v", err)
	}
	// The room disappears with its last player, which makes space.
	must(t, s.Do(func(g *game.Game, now time.Time) error { return g.Remove(s.Player(), s.Player(), now) }))
	wantEnd(t, s, room.ErrRemoved)
	if _, err := h.Create("B", token(1)); err != nil {
		t.Fatal(err)
	}
}

func TestRepeatedJoinReturnsSameSeat(t *testing.T) {
	h := newHub()
	code, s := fill(t, h, 2)
	again, err := h.Join(code, "Player 1", token(1))
	must(t, err)
	if again.Player() != s[1].Player() || len(update(t, again).View.Players) != 2 {
		t.Error("joining twice created another player")
	}
	wantEnd(t, s[1], room.ErrReplaced)
	s[1].Close() // must not affect the new session
	if again.Err() != nil || !update(t, s[0]).View.Players[1].Connected {
		t.Error("closing the old session disconnected the new one")
	}
}

func TestResumeAfterDrop(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		h := newHub()
		code, s := fill(t, h, 3)
		must(t, start(s[0]))
		turn := update(t, s[2]).View.Task.Turn
		must(t, s[2].SaveDraft(turn, game.Content{Text: "half"}))
		time.Sleep(20 * time.Second)
		s[2].Close()
		wantEnd(t, s[2], room.ErrClosed)
		if update(t, s[0]).View.Players[2].Connected {
			t.Error("others do not see the drop")
		}

		time.Sleep(time.Hour) // the clocks of players 0 and 1 run out
		back, err := h.Resume(code, token(2))
		must(t, err)
		task := update(t, back).View.Task
		if task.Turn != turn || task.Work.Text != "half" || task.RemainingMS != 40_000 {
			t.Errorf("task after return = %+v", task)
		}
		if _, err := h.Resume(code, token(9)); !errors.Is(err, room.ErrNoSeat) {
			t.Errorf("unknown token: %v", err)
		}
		if _, err := h.Resume("nope", token(2)); !errors.Is(err, room.ErrNoSeat) {
			t.Errorf("unknown room: %v", err)
		}
		h.Close()
	})
}

func TestReplacingDeadConnectionGrantsReturnTime(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		h := newHub()
		code, s := fill(t, h, 3)
		must(t, start(s[0]))
		time.Sleep(59 * time.Second)
		back, err := h.Resume(code, token(2)) // s[2] was never closed
		must(t, err)
		if got := update(t, back).View.Task.RemainingMS; got != 20_000 {
			t.Errorf("%d ms left", got)
		}
		h.Close()
	})
}

func TestDeadlineEndsRound(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		h := newHub()
		_, s := fill(t, h, 3)
		must(t, start(s[0]))
		for _, x := range s {
			notified(x)
		}
		time.Sleep(time.Minute - time.Nanosecond)
		synctest.Wait()
		if notified(s[1]) {
			t.Fatal("update before the deadline")
		}
		time.Sleep(time.Nanosecond)
		synctest.Wait()
		if !notified(s[1]) || update(t, s[1]).View.Task.Turn.Round != 1 {
			t.Fatal("the round did not end at the deadline")
		}
		// Nobody does anything, and the game still ends.
		time.Sleep(time.Hour)
		synctest.Wait()
		if p := update(t, s[0]).View.Phase; p != game.PhaseFinished {
			t.Fatalf("phase = %s", p)
		}
		h.Close()
	})
}

func TestIdleRoomExpires(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		h := newHub()
		ttl := room.DefaultConfig().IdleTTL
		code, s := fill(t, h, 1)
		time.Sleep(3 * ttl)
		if s[0].Err() != nil {
			t.Fatal("a room in use expired")
		}
		s[0].Close()
		time.Sleep(ttl - time.Nanosecond)
		back, err := h.Resume(code, token(0))
		must(t, err)
		time.Sleep(ttl)
		if back.Err() != nil {
			t.Fatal("returning did not stop the expiry")
		}
		back.Close()
		pending, err := h.Claim(code, back.Player(), token(1))
		must(t, err)
		time.Sleep(ttl)
		synctest.Wait()
		if _, err := h.Look(code); !errors.Is(err, room.ErrNoRoom) {
			t.Errorf("look at expired room: %v", err)
		}
		wantEnd(t, pending, room.ErrNoRoom)
	})
}

func TestRemovedPlayerIsDisconnected(t *testing.T) {
	h := newHub()
	code, s := fill(t, h, 3)
	must(t, start(s[0]))
	must(t, s[0].Do(func(g *game.Game, now time.Time) error { return g.Remove(s[0].Player(), s[2].Player(), now) }))
	wantEnd(t, s[2], room.ErrRemoved)
	if _, err := h.Resume(code, token(2)); !errors.Is(err, room.ErrNoSeat) {
		t.Errorf("resume: %v", err)
	}
	if info, err := h.Look(code); err != nil || len(info.Away) != 0 {
		t.Errorf("removed player is listed as away: %+v, %v", info, err)
	}
}

func TestFailedActionCausesNoUpdate(t *testing.T) {
	_, s := fill(t, newHub(), 2)
	for _, x := range s {
		notified(x)
	}
	if err := start(s[1]); !errors.Is(err, game.ErrNotHost) {
		t.Fatalf("err = %v", err)
	}
	if notified(s[0]) || notified(s[1]) {
		t.Error("failed action caused an update")
	}
}

func TestDraftCausesNoUpdate(t *testing.T) {
	_, s := fill(t, newHub(), 3)
	must(t, start(s[0]))
	for _, x := range s {
		notified(x)
	}
	must(t, s[1].SaveDraft(update(t, s[1]).View.Task.Turn, game.Content{Text: "a"}))
	if notified(s[0]) || notified(s[1]) {
		t.Error("draft caused an update")
	}
	if got := update(t, s[1]).View.Task.Work.Text; got != "a" {
		t.Errorf("draft = %q", got)
	}
}

func TestClaim(t *testing.T) {
	// setup returns a running game in which player 2 is away.
	setup := func(t *testing.T) (*room.Hub, string, []*room.Session) {
		h := newHub()
		code, s := fill(t, h, 3)
		must(t, start(s[0]))
		s[2].Close()
		return h, code, s
	}

	t.Run("approve", func(t *testing.T) {
		h, code, s := setup(t)
		info, err := h.Look(code)
		must(t, err)
		if len(info.Away) != 1 || info.Away[0].Name != "Player 2" || info.Phase != game.PhasePlaying {
			t.Fatalf("info = %+v", info)
		}
		c, err := h.Claim(code, info.Away[0].ID, token(9))
		must(t, err)
		rival, err := h.Claim(code, info.Away[0].ID, token(8))
		must(t, err)
		if _, err := c.Update(); !errors.Is(err, room.ErrPending) {
			t.Errorf("view before approval: %v", err)
		}
		if err := submit(c); !errors.Is(err, room.ErrPending) {
			t.Errorf("submit before approval: %v", err)
		}
		if n := len(update(t, s[1]).Claims); n != 0 {
			t.Error("claims are shown to a player who is not the host")
		}
		claims := update(t, s[0]).Claims
		if len(claims) != 2 || claims[0].Player != s[2].Player() {
			t.Fatalf("claims = %+v", claims)
		}
		if err := s[1].AnswerClaim(claims[0].ID, true); !errors.Is(err, game.ErrNotHost) {
			t.Errorf("answer by non-host: %v", err)
		}
		must(t, s[0].AnswerClaim(claims[0].ID, true))
		if !notified(c) || update(t, c).View.You != s[2].Player() {
			t.Error("claimant did not get the seat")
		}
		wantEnd(t, rival, room.ErrSeatInUse)
		if err := s[0].AnswerClaim(claims[0].ID, true); !errors.Is(err, room.ErrNoSeat) {
			t.Errorf("answering twice: %v", err)
		}
		if _, err := h.Resume(code, token(2)); !errors.Is(err, room.ErrNoSeat) {
			t.Errorf("the old token still works: %v", err)
		}
		if _, err := h.Resume(code, token(9)); err != nil {
			t.Errorf("the new token does not work: %v", err)
		}
	})
	t.Run("decline", func(t *testing.T) {
		h, code, s := setup(t)
		c, err := h.Claim(code, s[2].Player(), token(9))
		must(t, err)
		must(t, s[0].AnswerClaim(update(t, s[0]).Claims[0].ID, false))
		wantEnd(t, c, room.ErrClaimDenied)
		if _, err := h.Resume(code, token(2)); err != nil {
			t.Errorf("the owner lost the seat: %v", err)
		}
	})
	t.Run("owner returns", func(t *testing.T) {
		h, code, s := setup(t)
		c, err := h.Claim(code, s[2].Player(), token(9))
		must(t, err)
		_, err = h.Resume(code, token(2))
		must(t, err)
		wantEnd(t, c, room.ErrSeatInUse)
	})
	t.Run("owner is removed", func(t *testing.T) {
		h, code, s := setup(t)
		c, err := h.Claim(code, s[2].Player(), token(9))
		must(t, err)
		must(t, s[0].Do(func(g *game.Game, now time.Time) error { return g.Remove(s[0].Player(), s[2].Player(), now) }))
		wantEnd(t, c, room.ErrRemoved)
	})
	t.Run("withdraw", func(t *testing.T) {
		h, code, s := setup(t)
		c, err := h.Claim(code, s[2].Player(), token(9))
		must(t, err)
		c.Close()
		wantEnd(t, c, room.ErrClosed)
		if n := len(update(t, s[0]).Claims); n != 0 {
			t.Errorf("%d claims left", n)
		}
	})
	t.Run("one token cannot get two seats", func(t *testing.T) {
		h, code, s := setup(t)
		s[1].Close()
		_, err := h.Claim(code, s[1].Player(), token(9))
		must(t, err)
		second, err := h.Claim(code, s[2].Player(), token(9))
		must(t, err)
		claims := update(t, s[0]).Claims
		must(t, s[0].AnswerClaim(claims[0].ID, true))
		must(t, s[0].AnswerClaim(claims[1].ID, true))
		wantEnd(t, second, room.ErrHasSeat)
	})
	t.Run("refused", func(t *testing.T) {
		h, code, s := setup(t)
		for _, tt := range []struct {
			code   string
			player game.PlayerID
			token  string
			want   error
		}{
			{"nope", s[2].Player(), token(9), room.ErrNoRoom},
			{code, "nobody", token(9), game.ErrUnknownPlayer},
			{code, s[1].Player(), token(9), room.ErrSeatInUse},
			{code, s[2].Player(), token(1), room.ErrHasSeat},
		} {
			if _, err := h.Claim(tt.code, tt.player, tt.token); !errors.Is(err, tt.want) {
				t.Errorf("err = %v, want %v", err, tt.want)
			}
		}
		var err error
		for i := 0; err == nil && i < 100; i++ {
			_, err = h.Claim(code, s[2].Player(), token(100+i))
		}
		if !errors.Is(err, room.ErrTooManyClaims) {
			t.Errorf("many claims: %v", err)
		}
	})
}

func TestHubClose(t *testing.T) {
	h := newHub()
	code, s := fill(t, h, 3)
	s[2].Close()
	c, err := h.Claim(code, s[2].Player(), token(9))
	must(t, err)
	h.Close()
	h.Close()
	wantEnd(t, s[0], room.ErrShuttingDown)
	wantEnd(t, c, room.ErrShuttingDown)
	s[0].Close()
	if _, err := h.Create("X", token(5)); !errors.Is(err, room.ErrShuttingDown) {
		t.Errorf("create: %v", err)
	}
	if _, err := h.Join(code, "X", token(5)); !errors.Is(err, room.ErrNoRoom) {
		t.Errorf("join: %v", err)
	}
}

// TestConcurrentJoin has many devices race for few seats, each sending its
// request twice.
func TestConcurrentJoin(t *testing.T) {
	h := newHub()
	code, s := fill(t, h, 1)
	var wg sync.WaitGroup
	for i := 1; i <= 30; i++ {
		for range 2 {
			wg.Go(func() {
				_, err := h.Join(code, fmt.Sprintf("Player %d", i), token(i))
				if err != nil && !errors.Is(err, game.ErrGameFull) {
					t.Errorf("join: %v", err)
				}
			})
		}
	}
	wg.Wait()
	if n := len(update(t, s[0]).View.Players); n != room.DefaultConfig().Game.MaxPlayers {
		t.Errorf("%d players", n)
	}
}

// TestConcurrentPlay lets devices drop, return, submit and read views at the
// same time until the game is over.
func TestConcurrentPlay(t *testing.T) {
	h := newHub()
	const n = 8
	code, s := fill(t, h, n)
	must(t, start(s[0]))
	var wg sync.WaitGroup
	for i := range n {
		wg.Go(func() {
			r := rand.New(rand.NewPCG(uint64(i), 0))
			me := s[i]
			for {
				u, err := me.Update()
				if err != nil {
					t.Errorf("player %d: %v", i, err)
					return
				}
				// Read the shared parts of the view while others play on.
				if tk := u.View.Task; tk != nil && tk.Source != nil && tk.Source.Drawing != nil {
					_ = len(tk.Source.Drawing.Strokes[0].Points)
				}
				if u.View.Phase != game.PhasePlaying {
					return
				}
				if r.IntN(3) == 0 {
					if r.IntN(2) == 0 {
						me.Close()
					}
					if me, err = h.Resume(code, token(i)); err != nil {
						t.Errorf("player %d: %v", i, err)
						return
					}
				}
				if !u.View.Task.Done {
					if err := submit(me); err != nil && !errors.Is(err, game.ErrStaleTurn) {
						t.Errorf("player %d: %v", i, err)
						return
					}
				}
				select {
				case <-me.Updates():
				case <-time.After(10 * time.Millisecond):
				}
			}
		})
	}
	wg.Wait()
}

// TestConcurrentClose shuts the hub down while rooms are used and created.
func TestConcurrentClose(t *testing.T) {
	for range 50 {
		h := newHub()
		code, s := fill(t, h, 4)
		var wg sync.WaitGroup
		wg.Go(h.Close)
		wg.Go(func() { _ = start(s[0]) })
		wg.Go(s[1].Close)
		wg.Go(func() { _, _ = h.Join(code, "X", token(9)) })
		wg.Go(func() { _, _ = h.Create("X", token(9)) })
		wg.Wait()
		for i, x := range s {
			if x.Err() == nil {
				t.Fatalf("session %d is still open", i)
			}
		}
	}
}

func BenchmarkSubmitAndFanOut(b *testing.B) {
	_, s := fill(b, newHub(), 12)
	must(b, start(s[0]))
	turn := update(b, s[0]).View.Task.Turn
	for b.Loop() {
		// Replacing an answer keeps the round open.
		must(b, s[0].Do(func(g *game.Game, now time.Time) error {
			return g.Submit(s[0].Player(), turn, game.Content{Text: "again"}, now)
		}))
		for _, x := range s {
			update(b, x)
		}
	}
}
