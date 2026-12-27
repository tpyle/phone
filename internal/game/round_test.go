package game_test

import (
	"errors"
	"testing"
	"time"

	"github.com/tpyle/phone/internal/game"
)

func TestSubmitErrors(t *testing.T) {
	g := started(t, 3)
	if err := g.Submit("x", g.Turn(), text("a"), t0); !errors.Is(err, game.ErrUnknownPlayer) {
		t.Errorf("stranger: err = %v", err)
	}
	if err := g.Submit(pid(0), game.TurnID{Game: 1, Round: 1}, text("a"), t0); !errors.Is(err, game.ErrStaleTurn) {
		t.Errorf("wrong round: err = %v", err)
	}
	if err := lobby(t, 3).Submit(pid(0), game.TurnID{}, text("a"), t0); !errors.Is(err, game.ErrStaleTurn) {
		t.Errorf("lobby: err = %v", err)
	}
}

func TestResubmitReplacesAnswer(t *testing.T) {
	g := started(t, 3)
	first := g.Turn()
	must(t, g.Submit(pid(0), first, text("one"), t0))
	must(t, g.Submit(pid(0), first, text("two"), t0))
	must(t, g.SaveDraft(pid(0), first, text("ignored")))
	submit(t, g, 1, t0)
	submit(t, g, 2, t0)
	if got := task(t, g, pid(1), t0).Source.Text; got != "two" {
		t.Errorf("source = %q", got)
	}
	if err := g.Submit(pid(0), first, text("three"), t0); !errors.Is(err, game.ErrStaleTurn) {
		t.Errorf("after the round: err = %v", err)
	}
}

func TestTimeUpUsesDraftOrSkips(t *testing.T) {
	g := started(t, 3)
	submit(t, g, 0, t0)
	must(t, g.SaveDraft(pid(1), g.Turn(), text("half a tho")))

	end := t0.Add(game.DefaultConfig().WriteTime)
	if next, ok := g.NextDeadline(); !ok || !next.Equal(end) {
		t.Fatalf("next deadline = %v, %v", next, ok)
	}
	if g.Tick(end.Add(-1)) {
		t.Fatal("ticked early")
	}
	if !g.Tick(end) || g.Turn().Round != 1 {
		t.Fatal("round did not end on time")
	}
	if got := task(t, g, pid(2), end).Source.Text; got != "half a tho" {
		t.Errorf("draft was not used: %q", got)
	}
	// Player 2 wrote nothing, so player 0 starts that chain and gets the time
	// limit for writing, while the others get the longer one for drawing.
	tv := task(t, g, pid(0), end)
	if tv.Kind != game.KindWrite || tv.RemainingMS != game.DefaultConfig().WriteTime.Milliseconds() {
		t.Errorf("task after a skipped turn = %+v", tv)
	}
}

func TestDisconnectPausesClock(t *testing.T) {
	g := started(t, 3)
	submit(t, g, 0, t0)
	submit(t, g, 1, t0)
	must(t, g.SaveDraft(pid(2), g.Turn(), text("draft")))
	must(t, g.Disconnect(pid(2), t0.Add(10*time.Second)))
	must(t, g.Disconnect(pid(2), t0.Add(20*time.Second))) // no effect

	later := t0.Add(time.Hour)
	if _, ok := g.NextDeadline(); ok || g.Tick(later) {
		t.Fatal("clock is running without the player")
	}
	must(t, g.Reconnect(pid(2), later))
	must(t, g.Reconnect(pid(2), later.Add(time.Second))) // no effect
	tv := task(t, g, pid(2), later)
	if tv.RemainingMS != 50_000 || tv.Work.Text != "draft" {
		t.Fatalf("task on return = %+v", tv)
	}
}

func TestReturnTimeIsGrantedOncePerTurn(t *testing.T) {
	g := started(t, 3)
	now := t0.Add(59 * time.Second)
	bounce := func() int64 {
		must(t, g.Disconnect(pid(2), now))
		must(t, g.Reconnect(pid(2), now))
		return task(t, g, pid(2), now).RemainingMS
	}
	if got := bounce(); got != 20_000 {
		t.Fatalf("first return: %d ms", got)
	}
	now = now.Add(15 * time.Second)
	if got := bounce(); got != 5_000 {
		t.Fatalf("second return: %d ms", got)
	}
}

func TestSkip(t *testing.T) {
	grace := game.DefaultConfig().SkipGrace
	g := started(t, 3)
	turn := g.Turn()
	must(t, g.SaveDraft(pid(2), turn, text("draft")))
	if err := g.Skip(pid(0), pid(2), turn, t0.Add(grace)); !errors.Is(err, game.ErrCannotSkip) {
		t.Errorf("connected player: err = %v", err)
	}
	must(t, g.Disconnect(pid(2), t0))
	if ms := view(t, g, pid(0), t0.Add(10*time.Second)).Players[2].SkippableInMS; ms == nil || *ms != 20_000 {
		t.Errorf("skippable in %v ms", ms)
	}
	if err := g.Skip(pid(0), pid(2), turn, t0.Add(grace-1)); !errors.Is(err, game.ErrCannotSkip) {
		t.Errorf("too early: err = %v", err)
	}
	if err := g.Skip(pid(1), pid(2), turn, t0.Add(grace)); !errors.Is(err, game.ErrNotHost) {
		t.Errorf("non-host: err = %v", err)
	}
	if err := g.Skip(pid(0), "x", turn, t0.Add(grace)); !errors.Is(err, game.ErrUnknownPlayer) {
		t.Errorf("stranger: err = %v", err)
	}
	if err := g.Skip(pid(0), pid(2), game.TurnID{}, t0.Add(grace)); !errors.Is(err, game.ErrStaleTurn) {
		t.Errorf("stale turn: err = %v", err)
	}
	must(t, g.Skip(pid(0), pid(2), turn, t0.Add(grace)))
	if err := g.Skip(pid(0), pid(2), turn, t0.Add(grace)); !errors.Is(err, game.ErrCannotSkip) {
		t.Errorf("twice: err = %v", err)
	}

	submit(t, g, 0, t0)
	submit(t, g, 1, t0)
	if got := task(t, g, pid(0), t0).Source.Text; got != "draft" {
		t.Errorf("draft of skipped player was not used: %q", got)
	}
	// Someone away since an earlier round can be skipped without a new wait.
	must(t, g.Skip(pid(0), pid(2), g.Turn(), t0.Add(grace)))
}

func TestSkippedPlayerCanStillAnswer(t *testing.T) {
	g := started(t, 3)
	must(t, g.Disconnect(pid(2), t0))
	now := t0.Add(game.DefaultConfig().SkipGrace)
	must(t, g.Skip(pid(0), pid(2), g.Turn(), now))
	must(t, g.Reconnect(pid(2), now))
	must(t, g.Submit(pid(2), g.Turn(), text("made it"), now))
	submit(t, g, 0, now)
	submit(t, g, 1, now)
	if got := task(t, g, pid(0), now).Source.Text; got != "made it" {
		t.Fatalf("source = %q", got)
	}
}

func TestHostDropDoesNotStallGame(t *testing.T) {
	g := started(t, 3)
	must(t, g.Disconnect(pid(0), t0))
	submit(t, g, 1, t0)
	submit(t, g, 2, t0)
	must(t, g.Skip(pid(1), pid(0), g.Turn(), t0.Add(time.Minute)))
	if g.Turn().Round != 1 {
		t.Fatalf("round = %d", g.Turn().Round)
	}
}
