// Package webui is `sloppator --web`: an htmx UI over the store, with live
// updates over server-sent events.
package webui

import (
	"context"
	"embed"
	"errors"
	"fmt"
	"html/template"
	"io"
	"log"
	"net"
	"net/http"
	"os"
	"os/signal"
	"path/filepath"
	"strconv"
	"sync"
	"sync/atomic"
	"syscall"
	"time"

	"github.com/skodak/sloppator/go/internal/ai"
	"github.com/skodak/sloppator/go/internal/config"
	"github.com/skodak/sloppator/go/internal/gen"
	"github.com/skodak/sloppator/go/internal/mlx"
	"github.com/skodak/sloppator/go/internal/store"
)

//go:embed templates
var templateFS embed.FS

//go:embed static
var staticFS embed.FS

// page holds every template; each named template is addressable alone,
// which is what htmx fetches to refresh one column.
var page = template.Must(template.New("page").Funcs(funcs).ParseFS(templateFS, "templates/*.html"))

type Server struct {
	conf         atomic.Pointer[config.Config] // read with cfg(), replaced by saveConfig
	confMu       sync.Mutex
	st           *store.Store
	hub          *hub
	watch        *watcher
	version      string
	epoch        string
	hosts        []string
	passwordFile string
	loopback     bool // only this machine can connect; set by Serve
	// Extra makes the demo beside the queue, until it is done or Sloppator stops; changed tells the
	// queue and the pages to look at the database again.
	Extra          func(ctx context.Context, changed func()) error
	LastLine       string // for the terminal, after all that is told at the start
	Sandbox        bool   // in the sandbox of mlx-serve, where only its Mac can connect
	limiter        loginLimiter
	undo           undoList[*store.DeletedImage]
	arcUndo        undoList[store.ArchiveFile]
	srcUndo        undoList[*store.DeletedSource]
	draftUndo      undoList[*store.Before]
	mateUndo       undoList[ai.Mate]
	aiUndo         sync.Map     // the last AI answer that went, by prompt id: a store.Proposal
	runner         *runner      // images
	chatRunner     *runner      // "Ask AI"
	instrDir       string       // the AI instruction files
	noLoadProgress atomicString // the address of a server without /v1/load-progress
	models         modelList
	quit           chan struct{} // closed by stop
	quitOnce       sync.Once
}

// cfg is the configuration now. Do not keep it: Settings replaces it.
func (s *Server) cfg() *config.Config { return s.conf.Load() }

// saveConfig changes config.json and uses the result from the next job on.
func (s *Server) saveConfig(change func(*config.Config) (*config.Config, error)) error {
	s.confMu.Lock()
	defer s.confMu.Unlock()
	n, err := change(s.cfg())
	if n != nil { // also with an error from after the file was written
		s.conf.Store(n)
	}
	return err
}

// mlx is a client for the mlx-serve of the current configuration.
func (s *Server) mlx() *mlx.Client {
	c := s.cfg()
	return &mlx.Client{Endpoint: c.Endpoint, APIKey: c.APIKey}
}

// liveClient sends every job to where the configuration points at that time.
type liveClient struct{ s *Server }

func (l liveClient) GenerateImage(ctx context.Context, req mlx.ImageRequest, onProgress func(mlx.Progress)) ([]byte, error) {
	return l.s.mlx().GenerateImage(ctx, req, onProgress)
}

func (l liveClient) GenerateVideo(ctx context.Context, req mlx.VideoRequest, onProgress func(mlx.Progress), frame func(*mlx.Video, int, []byte) error) (*mlx.Video, error) {
	return l.s.mlx().GenerateVideo(ctx, req, onProgress, frame)
}

func (l liveClient) GenerateSound(ctx context.Context, req mlx.SoundRequest, onProgress func(mlx.Progress)) ([]byte, error) {
	return l.s.mlx().GenerateSound(ctx, req, onProgress)
}

func (l liveClient) Chat(ctx context.Context, req mlx.ChatRequest, onDelta func(string)) (string, error) {
	return l.s.mlx().Chat(ctx, req, onDelta)
}

// mlxClient is what the queue sends jobs to: mlx-serve's image,
// video and chat APIs (an *mlx.Client; a fake in tests).
type mlxClient interface {
	gen.Client
	ai.Client
}

// New builds a server over an open store.
func New(cfg *config.Config, st *store.Store, version, passwordFile string) *Server {
	h := newHub()
	s := &Server{
		st:           st,
		hub:          h,
		watch:        newWatcher(h, st.Stamp),
		version:      version,
		epoch:        strconv.FormatInt(time.Now().UnixNano(), 36),
		hosts:        cfg.Web.Hosts,
		passwordFile: passwordFile,
		undo: undoList[*store.DeletedImage]{
			parked: func(d *store.DeletedImage) string { return d.File }, drop: st.ForgetDeleted},
		mateUndo: undoList[ai.Mate]{drop: func(ai.Mate) {}}, // it is only in memory
		arcUndo: undoList[store.ArchiveFile]{
			parked: func(f store.ArchiveFile) string { return f.File }, drop: st.ForgetArchiveFile},
		draftUndo: undoList[*store.Before]{drop: func(*store.Before) {}}, // as mateUndo
		srcUndo: undoList[*store.DeletedSource]{
			parked: func(d *store.DeletedSource) string { return d.File }, drop: st.ForgetSource},
		quit: make(chan struct{}),
	}
	s.conf.Store(cfg)
	s.SetClient(liveClient{s})
	if p := cfg.Path(); p != "" {
		s.instrDir = ai.InstructionsDir(filepath.Dir(p))
	} else {
		s.instrDir = ai.InstructionsDir(st.Dir)
	}
	return s
}

// uploadsDir holds images uploaded to be described, until their job ends.
func (s *Server) uploadsDir() string { return filepath.Join(s.st.Dir, "uploads") }

// settle runs a watcher pass now, after a change made by a request.
func (s *Server) settle() { s.watch.tick() }

// SetClient replaces the mlx-serve client the queue uses (tests).
func (s *Server) SetClient(c mlxClient) {
	g := newGate()
	s.runner, s.chatRunner = newRunner(s, c, g, false), newRunner(s, c, g, true)
}

// poke tells both runners the queue changed.
func (s *Server) poke() {
	s.runner.poke()
	s.chatRunner.poke()
}

// Serve listens on addr until SIGINT/SIGTERM.
func (s *Server) Serve(out io.Writer, addr string) error {
	if out == os.Stderr {
		out = term // it knows about the dots
	}
	ln, err := net.Listen("tcp", addr)
	if err != nil {
		return err
	}
	defer ln.Close()
	tcp := ln.Addr().(*net.TCPAddr) // net.Listen("tcp") has no other
	s.loopback = tcp.IP.IsLoopback()
	if !s.noPassword() {
		if _, err := readPasswordHash(s.passwordFile); err != nil {
			return err
		}
	}
	// Undo does not survive a restart: files parked by a deleted image go.
	if err := s.st.PurgeUndo(); err != nil {
		return err
	}
	if n, err := s.st.RecoverJobs(); err != nil {
		return err
	} else if n > 0 {
		fmt.Fprintf(out, "%d interrupted job(s) queued again\n", n)
	}
	stop := make(chan struct{})
	go s.watch.run(stop)
	defer close(stop)

	server := &http.Server{
		Handler:           s.Handler(),
		ReadHeaderTimeout: 5 * time.Second,
		ErrorLog:          log.New(out, "sloppator: ", 0),
		// No WriteTimeout: /events never ends.
	}
	ctx, cancel := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer cancel()
	go func() {
		select {
		case <-s.quit:
			fmt.Fprintln(out, "stopped from the web UI")
			cancel()
		case <-ctx.Done():
		}
	}()
	go s.runner.run(ctx)
	go s.chatRunner.run(ctx)
	if s.Extra != nil {
		go func() {
			if err := s.Extra(ctx, func() { s.settle(); s.poke() }); ctx.Err() != nil {
				return
			} else if err != nil {
				fmt.Fprintln(term, "demo:", err)
				return
			}
			term.end("Enjoy!")
		}()
	}
	go func() {
		<-ctx.Done()
		fmt.Fprintln(out, "stopping…")
		shut, c := context.WithTimeout(context.Background(), 3*time.Second)
		defer c()
		_ = server.Shutdown(shut)
	}()
	fmt.Fprintf(out, "sloppator web UI listening on http://%s\n", ln.Addr())
	if s.noPassword() {
		fmt.Fprintln(out, "no password: open to everyone on this machine (set one with --password)")
	}
	switch {
	case s.loopback:
	case s.Sandbox:
		fmt.Fprintln(out, "in the sandbox of mlx-serve: only your Mac can connect")
	default:
		fmt.Fprintln(out, "warning: other machines can connect, and without an HTTPS proxy the password and images travel unencrypted")
	}
	go func() { // it can be off or slow: only these lines wait for it, the pages are served already
		line := s.modelsLine(ctx)
		if ctx.Err() == nil {
			fmt.Fprintf(out, "%s\nCtrl+C stops it\n\n  %s\n\n", line, browserURL(tcp))
			if s.LastLine != "" {
				fmt.Fprintf(out, "%s\n\n", s.LastLine)
				term.begin("Sloppyfying: ")
			}
		}
	}()
	if err := server.Serve(ln); !errors.Is(err, http.ErrServerClosed) {
		return err
	}
	return nil
}

// modelsLine asks mlx-serve for its models and tells in one line where it is and what it has.
func (s *Server) modelsLine(ctx context.Context) string {
	at := "mlx-serve at " + s.cfg().Endpoint + ": "
	info, why := s.askInfo(ctx)
	if why != "" {
		return at + why
	}
	n := map[string]int{}
	for _, m := range info.Models {
		n[m.Kind]++
	}
	line := fmt.Sprintf("%s%d models", at, len(info.Models))
	if len(info.Models) == 1 {
		line = at + "1 model"
	}
	sounds := ""
	if n[mlx.KindSound] > 0 {
		sounds = fmt.Sprintf("%d sound, ", n[mlx.KindSound])
	}
	if n[mlx.KindMusic] > 0 {
		sounds += fmt.Sprintf("%d music, ", n[mlx.KindMusic])
	}
	if n[mlx.KindSpeech] > 0 {
		sounds += fmt.Sprintf("%d speech, ", n[mlx.KindSpeech])
	}
	return line + fmt.Sprintf(" (%d image, %d video, %s%d chat)", n[mlx.KindImage], n[mlx.KindVideo], sounds, n[mlx.KindChat])
}

// browserURL is what to open on this machine, or on the Mac around the sandbox.
func browserURL(a *net.TCPAddr) string {
	host := "localhost"
	if !a.IP.IsUnspecified() && !a.IP.Equal(net.IPv4(127, 0, 0, 1)) {
		host = a.IP.String()
	}
	return "http://" + net.JoinHostPort(host, strconv.Itoa(a.Port)) + "/"
}

// atomicString is a string read and written from several goroutines.
type atomicString struct{ v atomic.Value }

func (a *atomicString) Load() string {
	s, _ := a.v.Load().(string)
	return s
}

func (a *atomicString) Store(s string) { a.v.Store(s) }
