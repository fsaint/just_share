package server

import (
	"net"
	"net/http"
	"strconv"
	"sync"
	"time"

	"golang.org/x/time/rate"
)

// Limits configures per-client-IP token buckets. A zero value means DefaultLimits;
// PerSec < 0 disables all limiting.
type Limits struct {
	PerSec         float64 // sustained requests per second, any endpoint
	Burst          int
	AuthFailPerMin float64 // failed bearer-token attempts per minute
	AuthFailBurst  int
}

// DefaultLimits leaves room for a video player scrubbing (dozens of Range requests).
var DefaultLimits = Limits{PerSec: 20, Burst: 120, AuthFailPerMin: 10, AuthFailBurst: 10}

const limiterIdle = 10 * time.Minute

// clientIP is the socket peer, or CF-Connecting-IP when trustCF is set and the peer is
// loopback (cloudflared runs on the same box). A remote client can't spoof the header.
func clientIP(r *http.Request, trustCF bool) string {
	host, _, err := net.SplitHostPort(r.RemoteAddr)
	if err != nil {
		host = r.RemoteAddr
	}
	if trustCF {
		if ip := net.ParseIP(host); ip != nil && ip.IsLoopback() {
			if cf := net.ParseIP(r.Header.Get("CF-Connecting-IP")); cf != nil {
				return cf.String()
			}
		}
	}
	return host
}

type ipEntry struct {
	lim  *rate.Limiter
	last time.Time
}

type ipLimiter struct {
	mu    sync.Mutex
	every rate.Limit
	burst int
	m     map[string]*ipEntry
	calls int
}

func newIPLimiter(every rate.Limit, burst int) *ipLimiter {
	return &ipLimiter{every: every, burst: burst, m: map[string]*ipEntry{}}
}

func (l *ipLimiter) get(ip string) *rate.Limiter {
	now := time.Now()
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.calls++; l.calls%1024 == 0 {
		for k, e := range l.m {
			if now.Sub(e.last) > limiterIdle {
				delete(l.m, k)
			}
		}
	}
	e, ok := l.m[ip]
	if !ok {
		e = &ipEntry{lim: rate.NewLimiter(l.every, l.burst)}
		l.m[ip] = e
	}
	e.last = now
	return e.lim
}

// allow consumes one token for ip.
func (l *ipLimiter) allow(ip string) bool { return l.get(ip).Allow() }

// blocked reports whether ip has no token left, without consuming one.
func (l *ipLimiter) blocked(ip string) bool { return l.get(ip).Tokens() < 1 }

func tooMany(w http.ResponseWriter, retry time.Duration) {
	w.Header().Set("Retry-After", strconv.Itoa(max(1, int(retry.Seconds()+0.5))))
	writeErr(w, http.StatusTooManyRequests, "rate limited")
}

func (s *server) setupLimits() {
	l := s.cfg.Limits
	if l == (Limits{}) {
		l = DefaultLimits
	}
	if l.PerSec < 0 {
		return
	}
	if l.Burst <= 0 {
		l.Burst = DefaultLimits.Burst
	}
	if l.AuthFailPerMin <= 0 {
		l.AuthFailPerMin, l.AuthFailBurst = DefaultLimits.AuthFailPerMin, DefaultLimits.AuthFailBurst
	}
	s.cfg.Limits = l
	s.reqLim = newIPLimiter(rate.Limit(l.PerSec), l.Burst)
	s.authLim = newIPLimiter(rate.Limit(l.AuthFailPerMin/60), l.AuthFailBurst)
	s.writeLim = newIPLimiter(rate.Limit(collabWritesPerMin/60.0), collabWritesPerMin)
}
