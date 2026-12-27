package server

import (
	"net"
	"net/http"
	"net/netip"
	"strings"
	"sync"
	"time"
)

// limiter is a token bucket per key. It is safe for concurrent use.
type limiter struct {
	burst int
	every time.Duration // time to regain one token

	mu sync.Mutex
	// full holds the time at which each key's bucket is full again. Keys with
	// a full bucket need no entry.
	full      map[string]time.Time
	nextSweep time.Time
}

func newLimiter(burst int, every time.Duration) *limiter {
	return &limiter{burst: burst, every: every, full: map[string]time.Time{}}
}

// take uses up one token and reports whether there was one.
func (l *limiter) take(key string) bool {
	l.mu.Lock()
	defer l.mu.Unlock()
	now := time.Now()
	l.sweep(now)
	full := l.full[key]
	if full.Before(now) {
		full = now
	}
	full = full.Add(l.every)
	if full.Sub(now) > time.Duration(l.burst)*l.every {
		return false
	}
	l.full[key] = full
	return true
}

// refund returns a token taken earlier.
func (l *limiter) refund(key string) {
	l.mu.Lock()
	defer l.mu.Unlock()
	if full, ok := l.full[key]; ok {
		l.full[key] = full.Add(-l.every)
	}
}

// sweep drops full buckets from time to time.
func (l *limiter) sweep(now time.Time) {
	if now.Before(l.nextSweep) {
		return
	}
	l.nextSweep = now.Add(time.Duration(l.burst) * l.every)
	for k, full := range l.full {
		if !full.After(now) {
			delete(l.full, k)
		}
	}
}

// clientKey identifies the network a request came from: an IPv4 address, or an
// IPv6 /64 prefix, since a single device usually controls a whole prefix. With
// trustProxy, the address is the last one in X-Forwarded-For, which is the one
// added by the proxy in front of this server.
func clientKey(r *http.Request, trustProxy bool) string {
	host, _, err := net.SplitHostPort(r.RemoteAddr)
	if err != nil {
		host = r.RemoteAddr
	}
	if trustProxy {
		if all := r.Header.Values("X-Forwarded-For"); len(all) > 0 {
			last := all[len(all)-1]
			host = strings.TrimSpace(last[strings.LastIndex(last, ",")+1:])
		}
	}
	addr, err := netip.ParseAddr(host)
	if err != nil {
		return host
	}
	addr = addr.Unmap().WithZone("")
	if addr.Is6() {
		if p, err := addr.Prefix(64); err == nil {
			return p.String()
		}
	}
	return addr.String()
}
