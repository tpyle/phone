package room

import (
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"time"

	"github.com/tpyle/phone/internal/game"
)

const savedRoomVersion = 1

// savedRoom is the stored form of a room. Open claims are not part of it, since
// the devices that made them repeat them.
type savedRoom struct {
	Version int `json:"version"`
	// Seats holds the hash of each seat's token.
	Seats map[game.PlayerID][]byte `json:"seats"`
	Game  json.RawMessage          `json:"game"`
}

// restoreRoom recreates a room with nobody connected. It starts no timers.
func restoreRoom(h *Hub, code string, data []byte) (*Room, error) {
	var saved savedRoom
	if err := json.Unmarshal(data, &saved); err != nil {
		return nil, err
	}
	if saved.Version != savedRoomVersion {
		return nil, fmt.Errorf("unsupported version %d", saved.Version)
	}
	g, err := game.Restore(saved.Game, h.shuffle, time.Now())
	if err != nil {
		return nil, err
	}
	r := &Room{hub: h, code: code, game: g, seats: map[game.PlayerID]*seat{}}
	for id, key := range saved.Seats {
		if len(key) != len(tokenKey{}) || !g.Has(id) {
			return nil, errors.New("seat without a player or token")
		}
		r.seats[id] = &seat{key: tokenKey(key)}
	}
	for _, p := range g.Players(time.Now()) {
		if !p.Removed && r.seats[p.ID] == nil {
			return nil, errors.New("player without a seat")
		}
	}
	if len(r.seats) == 0 {
		return nil, errors.New("no players")
	}
	return r, nil
}

// resumeExpiry gives the players of a restored room time to come back.
func (r *Room) resumeExpiry() {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.scheduleExpiry(false)
}

// save has the room saved soon. It requires r.mu to be held.
func (r *Room) save() {
	r.hub.mu.Lock()
	defer r.hub.mu.Unlock()
	// A room that is still being created has no code to be saved under.
	if r.code != "" {
		r.hub.markUnsaved(r)
	}
}

// encode returns the stored form of the room, or nil if the room has ended.
func (r *Room) encode() ([]byte, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.ended {
		return nil, nil
	}
	g, err := r.game.Snapshot(time.Now())
	if err != nil {
		return nil, err
	}
	saved := savedRoom{Version: savedRoomVersion, Seats: map[game.PlayerID][]byte{}, Game: g}
	for id, st := range r.seats {
		saved.Seats[id] = st.key[:]
	}
	return json.Marshal(saved)
}

// markUnsaved puts a room on the list for saving. It requires h.mu to be held.
func (h *Hub) markUnsaved(r *Room) {
	if h.store == nil || r.unsaved {
		return
	}
	r.unsaved = true
	h.unsaved = append(h.unsaved, r)
	select {
	case h.wake <- struct{}{}:
	default:
	}
}

// saveLoop saves changed rooms until the hub is closed. It is the only user of
// the store, so that an old state can never overwrite a newer one.
func (h *Hub) saveLoop() {
	defer close(h.stopped)
	for {
		select {
		case <-h.wake:
		case <-h.stop:
			h.saveChanged()
			return
		}
		select {
		case <-time.After(h.cfg.SaveDelay):
		case <-h.stop:
		}
		h.saveChanged()
	}
}

// saveChanged saves or deletes the listed rooms. Rooms for which this fails are
// put back on the list.
func (h *Hub) saveChanged() {
	h.mu.Lock()
	rooms := h.unsaved
	h.unsaved = nil
	for _, r := range rooms {
		r.unsaved = false // changes from now on need another round
	}
	h.mu.Unlock()

	for _, r := range rooms {
		if err := h.saveRoom(r); err != nil {
			slog.Error("cannot save room", "error", err)
			h.mu.Lock()
			// The code of an ended room may be in use again, so its leftovers
			// must not be touched later.
			if h.rooms[r.code] == r || h.rooms[r.code] == nil {
				h.markUnsaved(r)
			}
			h.mu.Unlock()
		}
	}
}

func (h *Hub) saveRoom(r *Room) error {
	data, err := r.encode()
	if err != nil {
		return err
	}
	if data == nil {
		return h.store.Delete(r.code)
	}
	return h.store.Save(r.code, data)
}
