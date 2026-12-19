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

// Server is the web UI.
type Server struct {
	cfg          *config.Config
	st           *store.Store
	hub          *hub
	watch        *watcher
	version      string
	epoch        string
	hosts        []string
	passwordFile string
	loopback     bool // only this machine can connect; set by Serve
	limiter      loginLimiter
	undo         undoList
	runner       *runner
	instrDir     string // the AI instruction files
}

// mlxClient is what the queue sends jobs to: mlx-serve's image and chat
// APIs (an *mlx.Client; a fake in tests).
type mlxClient interface {
	gen.Client
	ai.Client
}

// New builds a server over an open store.
func New(cfg *config.Config, st *store.Store, version, passwordFile string) *Server {
	h := newHub()
	s := &Server{
		cfg:          cfg,
		st:           st,
		hub:          h,
		watch:        newWatcher(h, st.Stamp),
		version:      version,
		epoch:        strconv.FormatInt(time.Now().UnixNano(), 36),
		hosts:        cfg.Web.Hosts,
		passwordFile: passwordFile,
	}
	s.runner = newRunner(s, &mlx.Client{Endpoint: cfg.Endpoint, APIKey: cfg.APIKey})
	if p := cfg.Path(); p != "" {
		s.instrDir = ai.InstructionsDir(filepath.Dir(p))
	} else {
		s.instrDir = ai.InstructionsDir(st.Dir)
	}
	return s
}

// uploadsDir holds images uploaded to be described, until their job ends.
func (s *Server) uploadsDir() string { return filepath.Join(s.st.Dir, "uploads") }

// stash is the data folder when it is not the default one, for the page to
// show which sloppator this is.
func (s *Server) stash() string {
	if def, err := config.Dir(); err == nil && s.st.Dir == def {
		return ""
	}
	return s.st.Dir
}

// settle runs a watcher pass now, after a change made by a request.
func (s *Server) settle() { s.watch.tick() }

// SetClient replaces the mlx-serve client the queue uses (tests).
func (s *Server) SetClient(c mlxClient) { s.runner = newRunner(s, c) }

// Serve listens on addr until SIGINT/SIGTERM.
func (s *Server) Serve(out io.Writer, addr string) error {
	ln, err := net.Listen("tcp", addr)
	if err != nil {
		return err
	}
	defer ln.Close()
	tcp, ok := ln.Addr().(*net.TCPAddr)
	s.loopback = ok && tcp.IP.IsLoopback()
	if !s.noPassword() {
		if _, err := readPasswordHash(s.passwordFile); err != nil {
			return err
		}
	}
	// Undo does not survive a restart: files parked by a deleted image go.
	if err := s.st.PurgeUndo(); err != nil {
		return err
	}
	if err := ai.EnsureInstructions(s.instrDir); err != nil {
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
	go s.runner.run(ctx)
	go func() {
		<-ctx.Done()
		shut, c := context.WithTimeout(context.Background(), 3*time.Second)
		defer c()
		_ = server.Shutdown(shut)
	}()
	fmt.Fprintf(out, "sloppator web UI listening on http://%s\n", ln.Addr())
	if s.noPassword() {
		fmt.Fprintln(out, "no password: open to everyone on this machine (set one with --web=NEWPASSWORD)")
	}
	if !s.loopback {
		fmt.Fprintln(out, "warning: other machines can connect, and without an HTTPS proxy the password and images travel unencrypted")
	}
	if err := server.Serve(ln); !errors.Is(err, http.ErrServerClosed) {
		return err
	}
	return nil
}
