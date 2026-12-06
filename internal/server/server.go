// SPDX-License-Identifier: AGPL-3.0-only

// Package server wires the HTTP handlers and runs the listener.
package server

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"log/slog"
	"net"
	"net/http"
	"os"
	"strings"
	"time"

	"github.com/go-chi/chi/v5"
	"github.com/go-chi/chi/v5/middleware"

	"github.com/Musiker15/tuplekit/internal/config"
)

// Server is the Tuplekit HTTP server.
type Server struct {
	cfg     *config.Config
	log     *slog.Logger
	handler http.Handler
}

// New builds the handler tree for cfg. web holds the built frontend and api
// serves /api/v1; api may be nil in tests of the static part.
func New(cfg *config.Config, log *slog.Logger, web fs.FS, api http.Handler) *Server {
	s := &Server{cfg: cfg, log: log}

	app := chi.NewRouter()
	app.Use(middleware.Recoverer)
	app.Get("/healthz", func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "text/plain; charset=utf-8")
		w.Header().Set("Cache-Control", "no-store")
		_, _ = w.Write([]byte("ok\n"))
	})
	if api != nil {
		app.Mount("/api/v1", api)
	}
	app.Handle("/*", staticHandler(web, cfg.BasePath()))

	var h http.Handler = app
	if base := cfg.BasePath(); base != "" {
		mux := http.NewServeMux()
		mux.Handle(base+"/", http.StripPrefix(base, app))
		mux.Handle(base, http.RedirectHandler(base+"/", http.StatusMovedPermanently))
		h = mux
	}
	https := strings.HasPrefix(cfg.PublicURL, "https://")
	s.handler = securityHeaders(https, h)
	return s
}

// Handler returns the root handler, mainly for tests.
func (s *Server) Handler() http.Handler { return s.handler }

// Listen opens the configured TCP address or Unix socket.
func Listen(ctx context.Context, addr string) (net.Listener, error) {
	var lc net.ListenConfig
	if sock, ok := strings.CutPrefix(addr, "unix:"); ok {
		if err := os.Remove(sock); err != nil && !errors.Is(err, os.ErrNotExist) {
			return nil, fmt.Errorf("remove stale socket: %w", err)
		}
		l, err := lc.Listen(ctx, "unix", sock)
		if err != nil {
			return nil, err
		}
		// The reverse proxy needs access; the group decides who that is.
		if err := os.Chmod(sock, 0o660); err != nil { //nolint:gosec // group access for the proxy is intended
			_ = l.Close()
			return nil, err
		}
		return l, nil
	}
	return lc.Listen(ctx, "tcp", addr)
}

// Run serves until ctx is cancelled, then shuts down gracefully.
func (s *Server) Run(ctx context.Context) error {
	l, err := Listen(ctx, s.cfg.Listen)
	if err != nil {
		return err
	}
	srv := &http.Server{
		Handler:           s.handler,
		ReadHeaderTimeout: 10 * time.Second,
		IdleTimeout:       120 * time.Second,
		MaxHeaderBytes:    1 << 20,
	}
	s.log.Info("listening", "address", s.cfg.Listen, "public_url", s.cfg.PublicURL)
	errc := make(chan error, 1)
	go func() { errc <- srv.Serve(l) }()
	select {
	case err := <-errc:
		if errors.Is(err, http.ErrServerClosed) {
			return nil
		}
		return err
	case <-ctx.Done():
		shutdownCtx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
		defer cancel()
		return srv.Shutdown(shutdownCtx)
	}
}
