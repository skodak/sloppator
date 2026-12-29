package webui

import (
	"bufio"
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/skodak/sloppator/go/internal/config"
	"github.com/skodak/sloppator/go/internal/store"
)

// partOf is the part of a prompt of a test, where each has one.
func partOf(prompt string) string {
	n, _ := strconv.ParseInt(prompt, 10, 64)
	return itoa(n + 1000)
}

func partID(prompt int64) store.PartID { return store.PartID(prompt + 1000) }

func promptOf(part store.PartID) int64 { return int64(part) - 1000 }

// otherParts gives parts ids that are none of prompts, so that a mix-up is seen (partOf).
func otherParts(t *testing.T, st *store.Store) {
	t.Helper()
	if _, err := st.DB.Exec(`INSERT INTO sqlite_sequence (name, seq) VALUES ('prompt_parts', 1000)`); err != nil {
		t.Fatal(err)
	}
}

func newTestServer(t *testing.T) (*Server, *store.Store) {
	t.Helper()
	dir := t.TempDir()
	st, err := store.Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	otherParts(t, st)
	t.Cleanup(func() { st.Close() })
	pw := filepath.Join(dir, "password")
	if err := SetPassword(pw, "secret"); err != nil {
		t.Fatal(err)
	}
	cfg := &config.Config{Web: config.Web{Hosts: []string{"*.mpd.test", "exact.example"}}}
	return New(cfg, st, "test", pw), st
}

// client is a cookie-keeping browser stand-in.
type client struct {
	t       *testing.T
	h       http.Handler
	host    string
	cookies map[string]string
}

func newClient(t *testing.T, h http.Handler) *client {
	return &client{t: t, h: h, host: "sloppator.222.mpd.test", cookies: map[string]string{}}
}

func (c *client) do(req *http.Request) *httptest.ResponseRecorder {
	req.Host = c.host
	for k, v := range c.cookies {
		req.AddCookie(&http.Cookie{Name: k, Value: v})
	}
	rec := httptest.NewRecorder()
	c.h.ServeHTTP(rec, req)
	for _, ck := range rec.Result().Cookies() {
		if ck.MaxAge < 0 {
			delete(c.cookies, ck.Name)
		} else {
			c.cookies[ck.Name] = ck.Value
		}
	}
	return rec
}

func (c *client) get(path string) *httptest.ResponseRecorder {
	return c.do(httptest.NewRequest("GET", path, nil))
}

func (c *client) post(path string, form url.Values, origin string) *httptest.ResponseRecorder {
	req := httptest.NewRequest("POST", path, strings.NewReader(form.Encode()))
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	if origin != "" {
		req.Header.Set("Origin", origin)
	}
	return c.do(req)
}

func (c *client) login(t *testing.T) {
	t.Helper()
	c.get("/login")
	rec := c.post("/login", url.Values{"csrf": {c.cookies[csrfCookie]}, "password": {"secret"}}, "https://"+c.host)
	if rec.Code != http.StatusSeeOther || c.cookies[sessionCookie] == "" {
		t.Fatalf("login: %d %s", rec.Code, rec.Body)
	}
}

func TestHostAllowList(t *testing.T) {
	s, _ := newTestServer(t)
	for host, want := range map[string]bool{
		"127.0.0.1:8090":          true,
		"[::1]:8090":              true,
		"localhost:8090":          true,
		"sloppator.222.mpd.test":  true,
		"SLOPPATOR.222.MPD.TEST.": true,
		"exact.example":           true,
		"sub.exact.example":       false,
		"mpd.test":                false,
		"evil.example":            false,
		"evilmpd.test":            false,
		"":                        false,
	} {
		if got := s.hostAllowed(host); got != want {
			t.Errorf("hostAllowed(%q) = %v, want %v", host, got, want)
		}
	}
	c := newClient(t, s.Handler())
	c.host = "evil.example"
	if rec := c.get("/login"); rec.Code != http.StatusForbidden {
		t.Errorf("foreign host: %d", rec.Code)
	}
}

func TestLoginFlow(t *testing.T) {
	s, _ := newTestServer(t)
	c := newClient(t, s.Handler())

	if rec := c.get("/"); rec.Code != http.StatusSeeOther || rec.Header().Get("Location") != "/login" {
		t.Fatalf("anonymous /: %d %q", rec.Code, rec.Header().Get("Location"))
	}
	req := httptest.NewRequest("GET", "/col/folders", nil)
	req.Header.Set("HX-Request", "true")
	if rec := c.do(req); rec.Code != http.StatusUnauthorized || rec.Header().Get("HX-Redirect") != "/login" {
		t.Fatalf("anonymous htmx: %d %q", rec.Code, rec.Header().Get("HX-Redirect"))
	}

	rec := c.get("/login")
	if rec.Code != 200 || !strings.Contains(rec.Body.String(), `name="csrf" value="`+c.cookies[csrfCookie]+`"`) {
		t.Fatalf("login page: %d", rec.Code)
	}
	if !strings.Contains(rec.Header().Get("Content-Security-Policy"), "script-src 'self'") {
		t.Error("no CSP")
	}

	// Wrong CSRF, then wrong password, then right.
	if rec := c.post("/login", url.Values{"csrf": {"x"}, "password": {"secret"}}, ""); rec.Code != http.StatusForbidden {
		t.Errorf("bad csrf: %d", rec.Code)
	}
	if rec := c.post("/login", url.Values{"csrf": {c.cookies[csrfCookie]}, "password": {"nope"}}, ""); rec.Code != http.StatusUnauthorized {
		t.Errorf("bad password: %d", rec.Code)
	}
	c.login(t)

	rec = c.get("/?folder=0") // "/" opens Settings while there are no models
	if rec.Code != 200 || !strings.Contains(rec.Body.String(), `hx-headers='{"X-CSRF-Token":"`+c.cookies[csrfCookie]+`"}'`) {
		t.Fatalf("home: %d %s", rec.Code, rec.Body)
	}

	// Cross-site logout is refused; same-site works and ends the session.
	if rec := c.post("/logout", url.Values{"csrf": {c.cookies[csrfCookie]}}, "https://evil.example"); rec.Code != http.StatusForbidden {
		t.Errorf("cross-site logout: %d", rec.Code)
	}
	token := c.cookies[sessionCookie]
	if rec := c.post("/logout", url.Values{"csrf": {c.cookies[csrfCookie]}}, "https://"+c.host); rec.Code != http.StatusSeeOther {
		t.Errorf("logout: %d", rec.Code)
	}
	c.cookies[sessionCookie] = token // a stolen copy no longer works
	if rec := c.get("/"); rec.Code != http.StatusSeeOther {
		t.Errorf("after logout: %d", rec.Code)
	}
}

func TestColumns(t *testing.T) {
	s, st := newTestServer(t)
	comic, _ := st.CreateFolder(0, "Comic")
	f, err := st.CreateFolder(comic.ID, "ch1")
	if err != nil {
		t.Fatal(err)
	}
	if _, _, err := newPrompt(st, f.ID, "A <b>lighthouse</b>"); err != nil {
		t.Fatal(err)
	}
	c := newClient(t, s.Handler())
	c.login(t)
	body := c.get("/?folder=" + itoa(f.ID)).Body.String()
	for _, want := range []string{"Comic/ch1", `class="row d1 on"`, "A &lt;b&gt;lighthouse&lt;/b&gt;", "0 img"} {
		if !strings.Contains(body, want) {
			t.Errorf("home lacks %q", want)
		}
	}
	if rec := c.get("/?folder=999"); rec.Code != 200 {
		t.Errorf("unknown folder: %d", rec.Code)
	}
	if rec := c.get("/static/htmx.min.js"); rec.Code != 200 {
		t.Errorf("static: %d", rec.Code)
	}
}

func itoa(n int64) string { return strconv.FormatInt(n, 10) }

func TestEventsStream(t *testing.T) {
	s, st := newTestServer(t)
	srv := httptest.NewServer(s.Handler())
	defer srv.Close()

	// Log in through the recorder client, then reuse its cookies.
	c := newClient(t, s.Handler())
	c.host = strings.TrimPrefix(srv.URL, "http://")
	c.login(t)

	w := newWatcher(s.hub, st.Stamp)
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	req, _ := http.NewRequestWithContext(ctx, "GET", srv.URL+"/events?e="+s.epoch, nil)
	req.Header.Set("Accept", "text/event-stream")
	req.AddCookie(&http.Cookie{Name: sessionCookie, Value: c.cookies[sessionCookie]})
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != 200 {
		t.Fatalf("events: %d", resp.StatusCode)
	}
	sc := bufio.NewScanner(resp.Body)
	for _, want := range []string{"retry: 2000", "event: hello", "data:", ""} {
		if sc.Scan(); sc.Text() != want {
			t.Errorf("%q, not %q", sc.Text(), want)
		}
	}

	// A change made by another process reaches the stream through the watcher.
	if _, err := st.CreateFolder(0, "New"); err != nil {
		t.Fatal(err)
	}
	for i := 0; i < 50 && len(s.hub.subs) == 0; i++ {
		time.Sleep(10 * time.Millisecond)
	}
	w.tick()
	if !sc.Scan() || sc.Text() != "event: prompts" {
		t.Fatalf("got %q", sc.Text())
	}

	// Without a login: 401.
	req2, _ := http.NewRequestWithContext(ctx, "GET", srv.URL+"/events", nil)
	req2.Header.Set("Accept", "text/event-stream")
	if resp2, err := http.DefaultClient.Do(req2); err != nil || resp2.StatusCode != http.StatusUnauthorized {
		t.Fatalf("anonymous events: %v %v", err, resp2.StatusCode)
	}
}

// Behind a proxy that holds the stream back each answer ends, and nothing is lost between two of them.
func TestSingleEvents(t *testing.T) {
	defer func(d time.Duration) { heartbeat = d }(heartbeat)
	heartbeat = 200 * time.Millisecond
	s, _ := newTestServer(t)
	c := newClient(t, s.Handler())
	c.login(t)
	next := func(page, last string) string {
		t.Helper()
		req := httptest.NewRequest("GET", "/events?e="+s.epoch+"&once="+page, nil)
		if last != "" {
			req.Header.Set("Last-Event-ID", last)
		}
		rec := c.do(req)
		if rec.Code != 200 {
			t.Fatal(rec.Code)
		}
		return rec.Body.String()
	}
	if got := next("a", ""); !strings.Contains(got, "id: 1\n") || strings.Count(got, "event: ") != len(topicOrder)-1 {
		t.Errorf("a new page: %q", got)
	}
	s.hub.notify(event{Topic: evImages}, event{Topic: evJob, Data: "7"})
	if got := next("a", "1"); got != "retry: 100\nid: 2\nevent: job\ndata: 7\n\nevent: images\ndata: \n\n" {
		t.Errorf("between two: %q", got)
	}
	if got := next("a", "2"); got != "retry: 100\n\n" {
		t.Errorf("nothing new: %q", got)
	}
	if got := next("a", "1"); strings.Count(got, "event: ") != len(topicOrder)-1 {
		t.Errorf("one was lost: %q", got)
	}
	time.Sleep(4 * heartbeat)
	next("b", "")
	if len(s.hub.subs) != 1 || len(s.hub.kept) != 1 {
		t.Error("a page that is gone is kept")
	}
}

// Two stashes in one browser, on two ports or taking turns on one: cookies
// are shared between ports, so a login must not end the other's.
func TestTwoStashesTwoLogins(t *testing.T) {
	for _, port := range []string{"8090", "8091"} {
		twoLogins(t, port)
	}
}

func twoLogins(t *testing.T, port string) {
	a, sa := newTestServer(t)
	b, sb := newTestServer(t)
	a.cfg().Web.Listen, b.cfg().Web.Listen = "127.0.0.1:8090", "[::1]:"+port
	c := newClient(t, a.Handler())
	for _, s := range []*Server{a, b} {
		c.h = s.Handler()
		c.get("/login")
		rec := c.post("/login", url.Values{"csrf": {c.cookies[s.cookie(csrfCookie)]}, "password": {"secret"}}, "https://"+c.host)
		if rec.Code != http.StatusSeeOther {
			t.Fatalf("login: %d", rec.Code)
		}
	}
	if len(c.cookies) != 4 { // a session and a CSRF cookie each
		t.Errorf("cookies: %v", c.cookies)
	}
	for s, st := range map[*Server]*store.Store{a: sa, b: sb} {
		c.h = s.Handler()
		// About names the folder.
		if rec := c.get("/?settings=about"); rec.Code != 200 || !strings.Contains(rec.Body.String(), "<code>"+st.Dir+"</code>") {
			t.Errorf("port %s: %d", s.cfg().Web.Listen, rec.Code)
		}
	}
	// A moved stash keeps its login.
	name := a.cookie(sessionCookie)
	if a.st.Dir = "/moved"; a.cookie(sessionCookie) != name {
		t.Error("the cookie depends on the folder")
	}
}

// Without a password the UI is open, but only on loopback and to localhost.
func TestNoPassword(t *testing.T) {
	s, _ := newTestServer(t)
	s.loopback = true
	local := newClient(t, s.Handler())
	local.host = "localhost:8090"
	if rec := local.get("/"); rec.Code != http.StatusSeeOther {
		t.Errorf("loopback with a password: %d, want the login", rec.Code)
	}
	if err := os.Remove(s.passwordFile); err != nil {
		t.Fatal(err)
	}
	if rec := local.get("/?folder=0"); rec.Code != 200 || strings.Contains(rec.Body.String(), "Log out") || !strings.Contains(rec.Body.String(), "Stop Sloppator…") {
		t.Errorf("no password: %d, or a logout button", rec.Code)
	}
	form := url.Values{"name": {"Comic"}, "parent": {"0"}}
	if rec := local.post("/folders", form, "http://localhost:8090"); rec.Code != http.StatusForbidden {
		t.Errorf("no CSRF token: %d", rec.Code)
	}
	if rec := newClient(t, s.Handler()).get("/"); rec.Code != http.StatusForbidden {
		t.Errorf("proxy host name: %d", rec.Code)
	}
	req := httptest.NewRequest("GET", "/", nil)
	req.Header.Set("X-Forwarded-For", "192.0.2.1")
	if rec := local.do(req); rec.Code != http.StatusForbidden {
		t.Errorf("proxied to localhost: %d", rec.Code)
	}
	local.host = "192.0.2.1:8090"
	if rec := local.get("/"); rec.Code != http.StatusForbidden {
		t.Errorf("other address: %d", rec.Code)
	}

	s.loopback = false
	local.host = "localhost:8090"
	if rec := local.get("/"); rec.Code != http.StatusSeeOther {
		t.Errorf("no password beyond loopback: %d, want the login", rec.Code)
	}
	if err := s.Serve(io.Discard, "0.0.0.0:0"); err == nil || !strings.Contains(err.Error(), "required") {
		t.Errorf("Serve on every network without a password: %v", err)
	}
}

// Stopping from the page ends Serve, and only with the CSRF token.
func TestStop(t *testing.T) {
	s, _ := newTestServer(t)
	c := newClient(t, s.Handler())
	if rec := c.post("/stop", url.Values{}, "https://"+c.host); rec.Code == http.StatusNoContent {
		t.Error("stopped without a login")
	}
	c.login(t)
	must(t, c.get("/?folder=0"), 200, "Log out…")
	must(t, c.get("/dlg/leave"), 200, `action="/logout"`, `hx-post="/stop"`, "for all browsers")
	if rec := c.post("/stop", url.Values{}, "https://"+c.host); rec.Code != http.StatusForbidden {
		t.Errorf("no CSRF token: %d", rec.Code)
	}
	done := make(chan error, 1)
	go func() { done <- s.Serve(io.Discard, "127.0.0.1:0") }()
	select {
	case err := <-done:
		t.Fatal("ended by itself: ", err)
	case <-time.After(100 * time.Millisecond):
	}
	rec := c.act("/stop", nil)
	if must(t, rec, 204); !strings.Contains(rec.Header().Get("HX-Trigger"), "mig:stopped") {
		t.Error(rec.Header())
	}
	must(t, c.act("/stop", nil), 204) // a second click
	select {
	case err := <-done:
		if err != nil {
			t.Error(err)
		}
	case <-time.After(5 * time.Second):
		t.Error("still running")
	}
}

// newPrompt makes a prompt with text as its rev1.
func newPrompt(st *store.Store, folderID int64, text string) (store.Prompt, store.Revision, error) {
	p, err := st.CreateEmptyPrompt(folderID)
	if err != nil {
		return p, store.Revision{}, err
	}
	v, err := st.AddRevision(p.Part, text, "edit", "")
	return p, v, err
}

// Every script is loaded, and every one loaded is there.
func TestScripts(t *testing.T) {
	head, err := templateFS.ReadFile("templates/head.html")
	if err != nil {
		t.Fatal(err)
	}
	radio, err := templateFS.ReadFile("templates/radio.html") // a page of its own
	if err != nil {
		t.Fatal(err)
	}
	head = append(head, radio...)
	files, err := staticFS.ReadDir("static/js")
	if err != nil {
		t.Fatal(err)
	}
	for _, f := range files {
		if n := strings.Count(string(head), `<script src="/static/js/`+f.Name()+`" defer></script>`); n != 1 && f.Name() != "stream.js" { // the radio has it too
			t.Errorf("%s is loaded %d times", f.Name(), n)
		}
	}
	if n := strings.Count(string(head), "/static/js/"); n != len(files)+1 {
		t.Errorf("%d scripts loaded, %d there", n, len(files))
	}
}

// Every skin of the radio in the list has its block, but the first, which is what stands in :root.
func TestRadioSkins(t *testing.T) {
	page, _ := templateFS.ReadFile("templates/radio.html")
	css, _ := staticFS.ReadFile("static/radio.css")
	_, list, _ := strings.Cut(string(page), `<select id="skin"`)
	list, _, _ = strings.Cut(list, "</select>")
	names := strings.Split(list, `<option value="`)[1:]
	if len(names) < 2 {
		t.Fatal("no skins")
	}
	for _, x := range names[1:] {
		if name, _, _ := strings.Cut(x, `"`); !strings.Contains(string(css), "[data-skin="+name+"]{--case:") {
			t.Errorf("%s has no look", name)
		}
	}
}

// What the terminal says about mlx-serve at the start.
func TestModelsLine(t *testing.T) {
	s, _, _ := settingsServer(t)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/v1/models" {
			http.NotFound(w, r)
			return
		}
		_, _ = w.Write([]byte(`{"data":[{"id":"a","capabilities":["image"]},{"id":"b","capabilities":["image"]},{"id":"c","capabilities":["chat"]},{"id":"d","capabilities":["audio"]}]}`))
	}))
	s.cfg().Endpoint = srv.URL
	if got, want := s.modelsLine(t.Context()), "mlx-serve at "+srv.URL+": 4 models (2 image, 0 video, 1 speech, 1 chat)"; got != want {
		t.Errorf("%q, want %q", got, want)
	}
	if info, _, at := s.lastInfo(); at.IsZero() || len(info.Models) != 4 {
		t.Error("the pages do not know the list")
	}
	srv.Close()
	if got := s.modelsLine(t.Context()); !strings.HasSuffix(got, "Is mlx-serve running?") {
		t.Errorf("off: %q", got)
	}
}
