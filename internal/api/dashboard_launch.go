package api

import (
	"net"
	"net/http"
	"sync"
	"time"
)

// Dashboard launch codes are independent of remote pairing. They can only
// establish a local browser cookie, never a bearer credential for the owner.
type dashboardLaunches struct {
	sync.Mutex
	pending map[string]time.Time
}

func (s *Server) createDashboardLaunch(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	// Only code issuance also accepts the private launcher listener.
	// LocalAddrContextKey comes from net/http, never from a request header.
	_, unix := r.Context().Value(http.LocalAddrContextKey).(*net.UnixAddr)
	if !loopbackHost(r.Host) || (!unix && !loopbackRemote(r.RemoteAddr)) {
		http.Error(w, "local launch only", http.StatusForbidden)
		return
	}
	if s.cfg().APIToken == "" && s.cfg().DemoScenario != "" {
		writeJSON(w, http.StatusOK, map[string]bool{"demo": true})
		return
	}
	if !requireOwner(w, r) {
		return
	}
	code, err := randomPairingToken()
	if err != nil {
		writeError(w, err)
		return
	}
	if !s.launches.issue(code, s.now()) {
		http.Error(w, "too many pending launches", http.StatusTooManyRequests)
		return
	}
	writeJSON(w, http.StatusCreated, map[string]string{"code": code})
}

func (l *dashboardLaunches) issue(code string, now time.Time) bool {
	l.Lock()
	defer l.Unlock()
	if l.pending == nil {
		l.pending = make(map[string]time.Time)
	}
	for k, expires := range l.pending {
		if !now.Before(expires) {
			delete(l.pending, k)
		}
	}
	if len(l.pending) >= 64 {
		return false
	}
	l.pending[code] = now.Add(30 * time.Second)
	return true
}

func (l *dashboardLaunches) consume(code string, now time.Time) bool {
	l.Lock()
	defer l.Unlock()
	expires, ok := l.pending[code]
	delete(l.pending, code)
	return ok && now.Before(expires)
}

// The only pre-authentication endpoints for launcher opens. Dispatch directly
// after the ordinary host and origin checks, without bypassing auth for any API.
func (s *Server) serveDashboardLaunch(w http.ResponseWriter, r *http.Request) bool {
	page := r.Method == http.MethodGet && r.URL.Path == "/launch"
	script := r.Method == http.MethodGet && r.URL.Path == "/launch.js"
	redeem := r.Method == http.MethodPost && r.URL.Path == "/v1/dashboard/launch/redeem"
	if !page && !script && !redeem {
		return false
	}
	w.Header().Set("Cache-Control", "no-store")
	if !loopbackHost(r.Host) || !loopbackRemote(r.RemoteAddr) {
		http.Error(w, "local launch only", http.StatusForbidden)
		return true
	}
	if page || script {
		w.Header().Set("Referrer-Policy", "same-origin")
		asset, mime := "dashboard/launch.html", "text/html; charset=utf-8"
		if script {
			asset, mime = "dashboard/launch.js", "text/javascript; charset=utf-8"
		}
		s.serveDashboardFile(&noStoreWriter{ResponseWriter: w}, asset, mime)
		return true
	}
	if !sameOrigin(r.Header.Get("Origin"), r) || !s.launches.consume(r.Header.Get("X-Redline-Launch"), s.now()) {
		http.Error(w, "invalid or expired launch", http.StatusUnauthorized)
		return true
	}
	p, err := s.authorized(r)
	if err != nil {
		writeError(w, err)
		return true
	}
	if p.viaCookie && p.deviceID != "" {
		s.setDashboardSessionCookie(w, r, p.token)
	} else {
		// A link grants ordinary browser access. Keep Mac settings and
		// automatic reset use behind the separate local dashboard sign-in.
		token, _, err := s.newDeviceSession(r, "Launcher browser", "browser")
		if err != nil {
			writeError(w, err)
			return true
		}
		s.setDashboardSessionCookie(w, r, token)
	}
	w.WriteHeader(http.StatusNoContent)
	return true
}
