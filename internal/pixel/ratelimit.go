package pixel

// v1 login rate limiting semantics (office_compat.py:33-34 + the login
// handler): per client ip counter, LIMIT 5 strikes; every failure extends
// the window (until = now + 15min); success pops the counter; the kiosk
// path never touches the guard (checked BEFORE limiting in login).

import (
	"net"
	"sync"
	"time"
)

const (
	LoginRateLimit    = 5
	LoginRateWindowMS = 15 * 60 * 1000
)

type loginFailure struct {
	count int64
	until int64 // unix ms
}

type LoginGuard struct {
	mu       sync.Mutex
	failures map[string]loginFailure
}

func NewLoginGuard() *LoginGuard {
	return &LoginGuard{failures: map[string]loginFailure{}}
}

// ClientHost is v1 `request.client.host` with the "unknown" fallback; the
// remote socket address is the identity — forwarded headers are never
// consulted (v1 and the mandate agree).
func ClientHost(remoteAddr string) string {
	if host, _, err := net.SplitHostPort(remoteAddr); err == nil && remoteAddr != "" {
		return host
	}
	return "unknown"
}

func (g *LoginGuard) Limited(ip string, now time.Time) bool {
	g.mu.Lock()
	defer g.mu.Unlock()
	f, ok := g.failures[ip]
	if !ok {
		return false
	}
	nowMS := now.UnixMilli()
	return f.count >= LoginRateLimit && nowMS < f.until
}

func (g *LoginGuard) RegisterFailure(ip string, now time.Time) {
	g.mu.Lock()
	defer g.mu.Unlock()
	f := g.failures[ip]
	g.failures[ip] = loginFailure{count: f.count + 1, until: now.UnixMilli() + LoginRateWindowMS}
}

func (g *LoginGuard) Clear(ip string) {
	g.mu.Lock()
	defer g.mu.Unlock()
	delete(g.failures, ip)
}

func (g *LoginGuard) Reset() {
	g.mu.Lock()
	defer g.mu.Unlock()
	g.failures = map[string]loginFailure{}
}

// DefaultLoginGuard is the process-wide guard (both stacks share it; tests
// Reset between rate-limit cases).
var DefaultLoginGuard = NewLoginGuard()
