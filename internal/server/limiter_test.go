package server

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"sync"
	"sync/atomic"
	"testing"
	"testing/synctest"
	"time"

	"github.com/tpyle/phone/internal/room"
)

func TestLimiter(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		l := newLimiter(3, time.Second)
		drain := func() (n int) {
			for l.take("a") {
				n++
			}
			return n
		}
		if n := drain(); n != 3 {
			t.Errorf("burst = %d", n)
		}
		if !l.take("b") {
			t.Error("keys share a bucket")
		}
		l.refund("a")
		if n := drain(); n != 1 {
			t.Errorf("%d after a refund", n)
		}
		time.Sleep(2 * time.Second)
		if n := drain(); n != 2 {
			t.Errorf("%d after two seconds", n)
		}
		time.Sleep(time.Hour)
		l.refund("a")
		if n := drain(); n != 3 {
			t.Errorf("%d after an hour, want no more than the burst", n)
		}
		time.Sleep(time.Hour)
		l.take("c")
		if len(l.full) != 1 {
			t.Errorf("%d entries kept", len(l.full))
		}
	})
}

func TestLimiterConcurrent(t *testing.T) {
	l := newLimiter(100, time.Hour)
	var taken atomic.Int64
	var wg sync.WaitGroup
	for range 20 {
		wg.Go(func() {
			for range 20 {
				if l.take("a") {
					taken.Add(1)
				}
			}
		})
	}
	wg.Wait()
	if n := taken.Load(); n != 100 {
		t.Errorf("%d tokens taken", n)
	}
}

func TestClientKey(t *testing.T) {
	tests := []struct {
		remote    string
		forwarded []string
		trust     bool
		want      string
	}{
		{"192.0.2.1:1234", nil, false, "192.0.2.1"},
		{"192.0.2.1:1234", []string{"198.51.100.1"}, false, "192.0.2.1"},
		{"192.0.2.1:1234", []string{"198.51.100.1"}, true, "198.51.100.1"},
		{"192.0.2.1:1234", []string{"spoofed, 198.51.100.1"}, true, "198.51.100.1"},
		{"192.0.2.1:1234", []string{"spoofed", "198.51.100.1"}, true, "198.51.100.1"},
		{"192.0.2.1:1234", nil, true, "192.0.2.1"},
		{"[2001:db8:1:2:3:4:5:6]:1234", nil, false, "2001:db8:1:2::/64"},
		{"[::ffff:192.0.2.1]:1234", nil, false, "192.0.2.1"},
		{"[fe80::1%eth0]:1234", nil, false, "fe80::/64"},
		{"odd", nil, false, "odd"},
	}
	for _, tt := range tests {
		r := httptest.NewRequest(http.MethodGet, "/ws", nil)
		r.RemoteAddr = tt.remote
		for _, f := range tt.forwarded {
			r.Header.Add("X-Forwarded-For", f)
		}
		if got := clientKey(r, tt.trust); got != tt.want {
			t.Errorf("%+v: got %q", tt, got)
		}
	}
}

func TestErrorCodes(t *testing.T) {
	seen := map[string]bool{}
	for _, e := range errorCodes {
		if seen[e.code] {
			t.Errorf("code %q is used twice", e.code)
		}
		seen[e.code] = true
		if got := errorCode(fmt.Errorf("wrapped: %w", e.err)); got != e.code {
			t.Errorf("code of %v = %q", e.err, got)
		}
	}
	if got := errorCode(http.ErrBodyNotAllowed); got != "internal" {
		t.Errorf("unknown error: %q", got)
	}
	if errorCode(room.ErrNoRoom) == errorCode(room.ErrNoSeat) {
		t.Error("codes are not distinct")
	}
}
