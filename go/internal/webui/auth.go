package webui

// Access control. The web UI listens on loopback by default, for a browser on
// the same machine or a local HTTPS proxy; --listen can open it to the network.
// So:
//
//   - a password login: bcrypt hash in the file password of the stash, set with
//     `sloppator --password`; a login is a random token in an HttpOnly
//     cookie, kept 30 days, stored only as its sha256 (store/sessions.go).
//     Without a password file there is no login, but only on loopback and
//     never through a proxy (noPassword, direct);
//   - a CSRF token in a SameSite=Strict, HttpOnly cookie, echoed by every
//     state-changing request (form field "csrf" or header X-CSRF-Token —
//     htmx sends the header from hx-headers on <body>), plus Origin and
//     Fetch Metadata checks on the same requests;
//   - a Host allow-list (IP literals, localhost, config web.hosts), which is
//     what stops DNS rebinding;
//   - a Content-Security-Policy that allows no inline script or style.

import (
	"context"
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"errors"
	"net"
	"net/http"
	"net/url"
	"os"
	"strings"
	"sync"
	"time"

	"golang.org/x/crypto/bcrypt"

	"github.com/skodak/sloppator/go/internal/safefile"
)

const (
	csrfCookie    = "sloppator_csrf"
	sessionCookie = "sloppator_session"
	tokenBytes    = 32
	sessionTTL    = 30 * 24 * time.Hour
)

type ctxKey int

const csrfCtxKey ctxKey = iota

func randomToken() string {
	b := make([]byte, tokenBytes)
	if _, err := rand.Read(b); err != nil {
		panic(err) // the kernel CSPRNG failing is not recoverable
	}
	return base64.RawURLEncoding.EncodeToString(b)
}

// validToken screens a cookie value: only something this server could have
// minted is trusted.
func validToken(v string) bool {
	b, err := base64.RawURLEncoding.DecodeString(v)
	return err == nil && len(b) == tokenBytes
}

// IsPassword reports whether password is the one set already.
func IsPassword(file, password string) bool {
	h, err := readPasswordHash(file)
	return err == nil && bcrypt.CompareHashAndPassword(h, []byte(password)) == nil
}

// SetPassword stores a new bcrypt hash in file (mode 0600).
func SetPassword(file, password string) error {
	if password == "" {
		return errors.New("the password must not be empty")
	}
	h, err := bcrypt.GenerateFromPassword([]byte(password), bcrypt.DefaultCost)
	if err != nil {
		return err
	}
	return safefile.Write(file, append(h, '\n'))
}

// NeedsPassword reports whether other machines could connect to addr while no
// password is set.
func NeedsPassword(addr, file string) bool {
	if _, err := os.Stat(file); !errors.Is(err, os.ErrNotExist) {
		return false
	}
	tcp, err := net.ResolveTCPAddr("tcp", addr)
	return err == nil && !tcp.IP.IsLoopback() // Serve tells about a bad address
}

// readPasswordHash loads the stored hash; a missing file is an error that
// says how to set one.
func readPasswordHash(file string) ([]byte, error) {
	b, err := os.ReadFile(file)
	if errors.Is(err, os.ErrNotExist) {
		return nil, errors.New("no web password yet, and it is required to listen beyond this machine: set one with sloppator --password")
	}
	if err != nil {
		return nil, err
	}
	h := []byte(strings.TrimSpace(string(b)))
	if _, err := bcrypt.Cost(h); err != nil {
		return nil, errors.New(file + " is not a bcrypt hash: set a new password with sloppator --password")
	}
	return h, nil
}

const csp = "default-src 'none'; script-src 'self'; style-src 'self'; img-src 'self' data: blob:; media-src 'self'; " +
	"connect-src 'self'; form-action 'self'; frame-ancestors 'none'; base-uri 'none'"

// secureHeaders sets the browser hardening headers on every response.
func secureHeaders(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		h := w.Header()
		h.Set("X-Content-Type-Options", "nosniff")
		h.Set("Referrer-Policy", "same-origin")
		h.Set("X-Frame-Options", "DENY")
		h.Set("Cross-Origin-Opener-Policy", "same-origin")
		h.Set("Permissions-Policy", "camera=(), microphone=(), geolocation=()")
		h.Set("Content-Security-Policy", csp)
		next.ServeHTTP(w, r)
	})
}

// secure reports whether the browser reached us over HTTPS: directly, or
// through a proxy, which says so in X-Forwarded-Proto. A client that
// lies only changes the Secure flag of its own cookies.
func secure(r *http.Request) bool {
	return r.TLS != nil || r.Header.Get("X-Forwarded-Proto") == "https"
}

// noPassword reports whether the UI is open without a login: no password was
// ever set (or its file was deleted) and only this machine can connect. Any
// other trouble with the file keeps the login on.
func (s *Server) noPassword() bool {
	if !s.loopback {
		return false
	}
	_, err := os.Stat(s.passwordFile)
	return errors.Is(err, os.ErrNotExist)
}

// direct reports whether a request was made to this machine by its own name,
// not passed on by a proxy that may serve others.
func direct(r *http.Request) bool {
	for _, h := range []string{"Forwarded", "X-Forwarded-For", "X-Forwarded-Host", "X-Forwarded-Proto", "X-Real-Ip", "Via"} {
		if r.Header.Get(h) != "" {
			return false
		}
	}
	host := hostName(r.Host)
	ip := net.ParseIP(host)
	return ip != nil && ip.IsLoopback() || host == "localhost" || strings.HasSuffix(host, ".localhost")
}

// guard wraps the whole mux: the Host check, then a CSRF cookie for the
// templates to render and for csrfOK to check.
func (s *Server) guard(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if !s.hostAllowed(r.Host) {
			http.Error(w, "sloppator does not answer to the host "+r.Host+
				" (add it with sloppator --hosts)", http.StatusForbidden)
			return
		}
		if s.noPassword() && !direct(r) {
			http.Error(w, "without a password sloppator answers only to localhost, not through a proxy"+
				" (set one with sloppator --password)", http.StatusForbidden)
			return
		}
		token := ""
		if c, err := r.Cookie(s.cookie(csrfCookie)); err == nil && validToken(c.Value) {
			token = c.Value
		} else {
			token = randomToken()
			http.SetCookie(w, &http.Cookie{
				Name:     s.cookie(csrfCookie),
				Value:    token,
				Path:     "/",
				HttpOnly: true,
				Secure:   secure(r),
				SameSite: http.SameSiteStrictMode,
			})
		}
		next.ServeHTTP(w, r.WithContext(context.WithValue(r.Context(), csrfCtxKey, token)))
	})
}

// cookie adds the listen port and a mark of the stash to a cookie's name.
// Browsers share cookies between the ports of a host, and stashes may take
// turns on one port: without it, they would log each other out. The mark
// comes from the password hash, which is salted: it says nothing about the
// stash, not even to somebody who guesses its folder. Without a password
// there is no login to keep apart.
func (s *Server) cookie(name string) string {
	_, port, err := net.SplitHostPort(s.cfg().Web.Listen)
	if err != nil || port == "" {
		return name
	}
	name += "_" + port
	if hash, err := readPasswordHash(s.passwordFile); err == nil {
		sum := sha256.Sum256(append([]byte("cookie name:"), hash...))
		name += "_" + hex.EncodeToString(sum[:4])
	}
	return name
}

// csrfToken is the token guard settled on for this request.
func csrfToken(r *http.Request) string {
	token, _ := r.Context().Value(csrfCtxKey).(string)
	return token
}

// csrfOK verifies a state-changing request: same origin, and the token from
// this browser's cookie echoed back.
func (s *Server) csrfOK(r *http.Request) bool {
	if !sameOriginOK(r) {
		return false
	}
	c, err := r.Cookie(s.cookie(csrfCookie))
	if err != nil || !validToken(c.Value) {
		return false
	}
	sent := r.Header.Get("X-CSRF-Token")
	if sent == "" {
		sent = r.PostFormValue("csrf")
	}
	return hmac.Equal([]byte(sent), []byte(c.Value))
}

// hostName is the name in a Host header, without port, brackets and final dot.
func hostName(hostport string) string {
	host := hostport
	if h, _, err := net.SplitHostPort(hostport); err == nil {
		host = h
	}
	return strings.ToLower(strings.TrimSuffix(strings.Trim(host, "[]"), "."))
}

// hostAllowed is the DNS rebinding defence: IP literals and localhost need
// no resolver, and the configured names are ours.
func (s *Server) hostAllowed(hostport string) bool {
	host := hostName(hostport)
	if host == "" {
		return false
	}
	if net.ParseIP(host) != nil || host == "localhost" || strings.HasSuffix(host, ".localhost") {
		return true
	}
	for _, h := range s.hosts {
		h = strings.ToLower(h)
		if suffix, ok := strings.CutPrefix(h, "*."); ok {
			if strings.HasSuffix(host, "."+suffix) {
				return true
			}
		} else if host == h {
			return true
		}
	}
	return false
}

// sameOriginOK rejects requests whose Fetch Metadata, Origin or Referer say
// they came from another site.
func sameOriginOK(r *http.Request) bool {
	switch r.Header.Get("Sec-Fetch-Site") {
	case "", "same-origin", "none":
	default:
		return false
	}
	check := func(raw string) bool {
		u, err := url.Parse(raw)
		return err == nil && u.Host == r.Host
	}
	if o := r.Header.Get("Origin"); o != "" && o != "null" {
		return check(o)
	}
	if ref := r.Header.Get("Referer"); ref != "" {
		return check(ref)
	}
	return true
}

// loggedIn reports whether the request carries a live session, or needs none.
func (s *Server) loggedIn(r *http.Request) bool {
	if s.noPassword() {
		return direct(r)
	}
	c, err := r.Cookie(s.cookie(sessionCookie))
	if err != nil || !validToken(c.Value) {
		return false
	}
	ok, err := s.st.SessionValid(c.Value)
	return err == nil && ok
}

// private wraps a handler that needs a login; state-changing methods also
// need the CSRF checks. A page load goes to /login; an htmx request is told
// to go there (HX-Redirect); anything else gets 401.
func (s *Server) private(next http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if !s.loggedIn(r) {
			switch {
			case r.Header.Get("HX-Request") != "":
				w.Header().Set("HX-Redirect", "/login")
				w.WriteHeader(http.StatusUnauthorized)
			case r.Method == http.MethodGet && r.Header.Get("Accept") != "text/event-stream":
				http.Redirect(w, r, "/login", http.StatusSeeOther)
			default:
				http.Error(w, "log in first", http.StatusUnauthorized)
			}
			return
		}
		if r.Method != http.MethodGet && r.Method != http.MethodHead && !s.csrfOK(r) {
			http.Error(w, "cross-site request rejected", http.StatusForbidden)
			return
		}
		next(w, r)
	}
}

// loginLimiter slows password guessing: passwords are checked at least a second
// apart, process-wide (one user, one password). They wait before the check, right
// ones too: else many guesses at once would find the right one by its quick answer.
type loginLimiter struct {
	mu   sync.Mutex
	next time.Time
}

const (
	loginEvery = time.Second
	loginQueue = 10 * loginEvery // the longest anybody waits; more are refused at once
	maxLogin   = 16 << 10        // bytes of the form
)

// wait returns false when too many are waiting, or the browser is gone.
func (l *loginLimiter) wait(ctx context.Context) bool {
	l.mu.Lock()
	now := time.Now()
	at := l.next
	if at.Before(now) {
		at = now
	}
	if at.Sub(now) > loginQueue {
		l.mu.Unlock()
		return false
	}
	l.next = at.Add(loginEvery)
	l.mu.Unlock()
	select {
	case <-time.After(at.Sub(now)):
		return true
	case <-ctx.Done():
		return false
	}
}

func (s *Server) handleLoginPage(w http.ResponseWriter, r *http.Request) {
	if s.loggedIn(r) {
		http.Redirect(w, r, "/", http.StatusSeeOther)
		return
	}
	s.render(w, http.StatusOK, "login", s.baseView(r))
}

func (s *Server) handleLogin(w http.ResponseWriter, r *http.Request) {
	r.Body = http.MaxBytesReader(w, r.Body, maxLogin) // anybody can send it
	if !s.csrfOK(r) {
		http.Error(w, "cross-site request rejected", http.StatusForbidden)
		return
	}
	hash, err := readPasswordHash(s.passwordFile)
	if err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}
	if !s.limiter.wait(r.Context()) {
		v := s.baseView(r)
		v.Error = "Too many logins at once. Wait a few seconds and try again."
		s.render(w, http.StatusTooManyRequests, "login", v)
		return
	}
	if bcrypt.CompareHashAndPassword(hash, []byte(r.PostFormValue("password"))) != nil {
		v := s.baseView(r)
		v.Error = "Wrong password."
		s.render(w, http.StatusUnauthorized, "login", v)
		return
	}
	token := randomToken()
	if err := s.st.CreateSession(token, sessionTTL); err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}
	_ = s.st.DeleteSessions(false) // tidy expired ones
	http.SetCookie(w, &http.Cookie{
		Name:     s.cookie(sessionCookie),
		Value:    token,
		Path:     "/",
		MaxAge:   int(sessionTTL / time.Second),
		HttpOnly: true,
		Secure:   secure(r),
		SameSite: http.SameSiteLaxMode,
	})
	http.Redirect(w, r, "/", http.StatusSeeOther)
}

// handleLeaveDialog asks what to leave: this login or, for good, the program.
func (s *Server) handleLeaveDialog(w http.ResponseWriter, r *http.Request) {
	v := s.baseView(r)
	q, err := s.queue(false, 0)
	if err != nil {
		serverError(w, err)
		return
	}
	v.Queue = q
	s.render(w, http.StatusOK, "leavedialog", v)
}

// handleStop ends the program, as Ctrl+C in its terminal does.
func (s *Server) handleStop(w http.ResponseWriter, r *http.Request) {
	trigger(w, "mig:stopped", nil)
	w.WriteHeader(http.StatusNoContent)
	// The process may be gone before the server would send this by itself.
	_ = http.NewResponseController(w).Flush()
	s.stop()
}

// stop ends Serve.
func (s *Server) stop() { s.quitOnce.Do(func() { close(s.quit) }) }

func (s *Server) handleLogout(w http.ResponseWriter, r *http.Request) {
	if c, err := r.Cookie(s.cookie(sessionCookie)); err == nil {
		_ = s.st.DeleteSession(c.Value)
	}
	http.SetCookie(w, &http.Cookie{Name: s.cookie(sessionCookie), Value: "", Path: "/", MaxAge: -1,
		HttpOnly: true, Secure: secure(r), SameSite: http.SameSiteLaxMode})
	http.Redirect(w, r, "/login", http.StatusSeeOther)
}
