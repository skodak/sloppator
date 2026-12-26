package webui

import (
	"context"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"regexp"
	"strings"
	"testing"
	"time"
)

// Every route but the login and the static files asks for the password, whatever the method and whoever asks.
func TestEveryRouteIsPrivate(t *testing.T) {
	s, _ := newTestServer(t)
	h := s.Handler()
	src, err := os.ReadFile("views.go")
	if err != nil {
		t.Fatal(err)
	}
	routes := regexp.MustCompile(`"(GET|POST) (/[^"]*)"`).FindAllStringSubmatch(string(src), -1)
	if len(routes) < 150 {
		t.Fatalf("only %d routes found", len(routes))
	}
	id := regexp.MustCompile(`\{[^}]*\}`)
	for _, m := range routes {
		path := id.ReplaceAllString(strings.TrimSuffix(m[2], "{$}"), "1")
		if path == "/col/" {
			path += "folders"
		}
		if path == "/login" || path == "/static/" {
			continue
		}
		for _, method := range []string{m[1], http.MethodHead} {
			for _, header := range []string{"", "HX-Request", "X-Forwarded-For"} {
				r := httptest.NewRequest(method, path, nil)
				r.Host = "localhost:8090"
				if header != "" {
					r.Header.Set(header, "127.0.0.1")
				}
				w := httptest.NewRecorder()
				h.ServeHTTP(w, r)
				if w.Code != http.StatusUnauthorized && w.Header().Get("Location") != "/login" && (method == m[1] || w.Code != http.StatusMethodNotAllowed) {
					t.Errorf("%s %s %s: %d", method, path, header, w.Code)
				}
			}
		}
	}
}

// Many guesses at once are no faster than one after another, and the right one does not stand out.
func TestLoginLimiter(t *testing.T) {
	var l loginLimiter
	begin := time.Now()
	if !l.wait(t.Context()) || time.Since(begin) > loginEvery/2 {
		t.Error("the first one waits")
	}
	gone, cancel := context.WithCancel(t.Context())
	cancel()
	for range int(loginQueue / loginEvery) {
		if l.wait(gone) {
			t.Error("not one after another")
		}
	}
	if l.wait(t.Context()) || time.Since(begin) > loginEvery/2 {
		t.Error("too many are not refused at once")
	}

	s, _ := newTestServer(t)
	c := newClient(t, s.Handler())
	c.get("/login")
	form := url.Values{"csrf": {c.cookies[csrfCookie]}, "password": {"secret"}}
	s.limiter.next = time.Now().Add(time.Minute)
	if rec := c.post("/login", form, ""); rec.Code != http.StatusTooManyRequests || !strings.Contains(rec.Body.String(), "Too many logins") {
		t.Errorf("the right one among many: %d", rec.Code)
	}
	s.limiter.next = time.Time{}
	form.Set("csrf", strings.Repeat("x", maxLogin)+c.cookies[csrfCookie])
	if rec := c.post("/login", form, ""); rec.Code != http.StatusForbidden {
		t.Errorf("a huge form: %d", rec.Code)
	}
}
