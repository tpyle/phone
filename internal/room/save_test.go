package room_test

import (
	"errors"
	"maps"
	"strings"
	"sync"
	"testing"
	"testing/synctest"
	"time"

	"github.com/tpyle/phone/internal/game"
	"github.com/tpyle/phone/internal/room"
)

// memory is a Store that can be told to fail.
type memory struct {
	mu    sync.Mutex
	rooms map[string][]byte
	saves int
	err   error
}

func newMemory() *memory { return &memory{rooms: map[string][]byte{}} }

func (m *memory) Load() (map[string][]byte, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	return maps.Clone(m.rooms), m.err
}

func (m *memory) Save(code string, data []byte) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.saves++
	if m.err == nil {
		m.rooms[code] = data
	}
	return m.err
}

func (m *memory) Delete(code string) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.err == nil {
		delete(m.rooms, code)
	}
	return m.err
}

func (m *memory) fail(err error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.err = err
}

// crashed returns a store with what would be left if the server died now.
func (m *memory) crashed() *memory {
	rooms, _ := m.Load()
	return &memory{rooms: rooms}
}

func TestRestart(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		m := newMemory()
		h := savingHub(m)
		code, s := fill(t, h, 3)
		must(t, start(s[0]))
		must(t, submit(s[0]))
		turn := update(t, s[1]).View.Task.Turn
		must(t, s[1].SaveDraft(turn, game.Content{Text: "half"}))
		time.Sleep(10 * time.Second)
		h.Close()
		wantEnd(t, s[0], room.ErrShuttingDown)
		if strings.Contains(string(m.rooms[code]), token(1)) {
			t.Error("a token was saved in the clear")
		}

		time.Sleep(time.Hour)
		h = savingHub(m)
		defer h.Close()
		if _, err := h.Resume(code, token(9)); !errors.Is(err, room.ErrNoSeat) {
			t.Errorf("wrong token: %v", err)
		}
		back, err := h.Resume(code, token(1))
		must(t, err)
		v := update(t, back).View
		if v.Task.Turn != turn || v.Task.Work.Text != "half" || v.Task.RemainingMS != 50_000 {
			t.Errorf("task after the restart = %+v", v.Task)
		}
		if !v.Players[0].Done || v.Players[0].Connected {
			t.Errorf("player 0 after the restart = %+v", v.Players[0])
		}
	})
}

func TestCrashLosesAtMostTheSaveDelay(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		m := newMemory()
		h := savingHub(m)
		defer h.Close()
		code, s := fill(t, h, 3)
		must(t, start(s[0]))
		turn := update(t, s[1]).View.Task.Turn
		must(t, s[1].SaveDraft(turn, game.Content{Text: "saved"}))
		time.Sleep(room.DefaultConfig().SaveDelay)
		synctest.Wait()
		must(t, s[1].SaveDraft(turn, game.Content{Text: "too late"}))

		h2 := savingHub(m.crashed())
		defer h2.Close()
		back, err := h2.Resume(code, token(1))
		must(t, err)
		if got := update(t, back).View.Task.Work.Text; got != "saved" {
			t.Errorf("draft after the crash = %q", got)
		}
	})
}

func TestChangesAreSavedTogether(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		m := newMemory()
		h := savingHub(m)
		defer h.Close()
		_, s := fill(t, h, 10)
		must(t, start(s[0]))
		time.Sleep(time.Minute - time.Second)
		synctest.Wait()
		if m.saves != 1 {
			t.Errorf("saved %d times", m.saves)
		}
	})
}

func TestEndedRoomsAreDeleted(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		m := newMemory()
		h := savingHub(m)
		_, s := fill(t, h, 1)
		time.Sleep(time.Minute)
		synctest.Wait()
		if len(m.rooms) != 1 {
			t.Fatalf("%d rooms saved", len(m.rooms))
		}
		// Change the room right before it ends, so that both are pending.
		must(t, s[0].Do(func(g *game.Game, _ time.Time) error { return g.SetMaxRounds(s[0].Player(), 5) }))
		must(t, s[0].Do(func(g *game.Game, now time.Time) error { return g.Remove(s[0].Player(), s[0].Player(), now) }))
		h.Close()
		if len(m.rooms) != 0 {
			t.Error("the room is still saved")
		}
	})
}

func TestRestoredRoomExpires(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		m := newMemory()
		h := savingHub(m)
		code, _ := fill(t, h, 1)
		h.Close()

		h = savingHub(m)
		defer h.Close()
		time.Sleep(room.DefaultConfig().IdleTTL - time.Second)
		if _, err := h.Look(code); err != nil {
			t.Errorf("the room expired early: %v", err)
		}
		time.Sleep(time.Minute)
		synctest.Wait()
		if _, err := h.Look(code); !errors.Is(err, room.ErrNoRoom) || len(m.rooms) != 0 {
			t.Errorf("the room did not expire: %v", err)
		}
	})
}

func TestSavingIsRetried(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		m := newMemory()
		h := savingHub(m)
		defer h.Close()
		m.fail(errors.New("disk full"))
		_, s := fill(t, h, 1)
		time.Sleep(10 * time.Second)
		if s[0].Err() != nil || len(m.crashed().rooms) != 0 {
			t.Fatal("a failure to save affected the game")
		}
		m.fail(nil)
		time.Sleep(2 * time.Second)
		synctest.Wait()
		if len(m.crashed().rooms) != 1 {
			t.Error("the room was not saved after the disk recovered")
		}
	})
}

func TestUnusableRoomsAreDropped(t *testing.T) {
	m := newMemory()
	h := savingHub(m)
	good, _ := fill(t, h, 2)
	h.Close()
	data := string(m.rooms[good])
	id := data[strings.Index(data, `"seats":{"`)+len(`"seats":{"`):][:12]
	for code, bad := range map[string]string{
		"BAAAA": "nonsense",
		"BBBBB": "{}",
		"BCCCC": `{"version":1,"seats":{},"game":{}}`,
		"BDDDD": strings.Replace(data, `"version":1`, `"version":2`, 1),
		"BFFFF": strings.Replace(data, `"seats":{"`+id, `"seats":{"stranger`, 1),
		"BGGGG": data[:strings.Index(data, `"seats":{`)] + `"seats":{},` + data[strings.Index(data, `"game":`):],
	} {
		m.rooms[code] = []byte(bad)
	}
	h = savingHub(m)
	defer h.Close()
	if _, err := h.Look(good); err != nil {
		t.Errorf("good room: %v", err)
	}
	if rooms := m.crashed().rooms; len(rooms) != 1 {
		t.Errorf("%d rooms are left", len(rooms))
	}
}

func TestLoadFailure(t *testing.T) {
	m := newMemory()
	m.fail(errors.New("broken"))
	if _, err := room.NewHub(room.DefaultConfig(), nil, m); !errors.Is(err, m.err) {
		t.Errorf("err = %v", err)
	}
}

// TestConcurrentSaving keeps changing rooms while they are saved, and checks
// that the last state is the one that remains.
func TestConcurrentSaving(t *testing.T) {
	m := newMemory()
	cfg := room.DefaultConfig()
	cfg.SaveDelay = time.Microsecond
	h, err := room.NewHub(cfg, noShuffle, m)
	must(t, err)
	var wg sync.WaitGroup
	codes := make([]string, 8)
	for i := range codes {
		wg.Go(func() {
			s, err := h.Create("Host", token(i))
			if err != nil {
				t.Error(err)
				return
			}
			u, _ := s.Update()
			codes[i] = u.Code
			for n := range 200 {
				if err := s.Do(func(g *game.Game, _ time.Time) error { return g.SetMaxRounds(s.Player(), 2+n%10) }); err != nil {
					t.Error(err)
				}
			}
			if i%2 == 1 {
				_ = s.Do(func(g *game.Game, now time.Time) error { return g.Remove(s.Player(), s.Player(), now) })
			}
		})
	}
	wg.Go(func() {
		for range 20 {
			_, _ = h.Look("BCDFG")
		}
	})
	wg.Wait()
	h.Close()
	h.Close()

	h, err = room.NewHub(cfg, noShuffle, m)
	must(t, err)
	defer h.Close()
	for i, code := range codes {
		s, err := h.Resume(code, token(i))
		if i%2 == 1 {
			if !errors.Is(err, room.ErrNoSeat) {
				t.Errorf("room %d came back: %v", i, err)
			}
			continue
		}
		must(t, err)
		if got := update(t, s).View.MaxRounds; got != 2+199%10 {
			t.Errorf("room %d has an old state: %d rounds", i, got)
		}
	}
}

func noShuffle(int, func(i, j int)) {}
