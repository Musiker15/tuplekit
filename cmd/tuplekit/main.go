// SPDX-License-Identifier: AGPL-3.0-only

// Command tuplekit runs the Tuplekit web dashboard and its maintenance commands.
package main

import (
	"context"
	"flag"
	"fmt"
	"io"
	"log/slog"
	"net"
	"net/http"
	"os"
	"os/signal"
	"strings"
	"syscall"
	"time"

	"github.com/Musiker15/tuplekit/internal/config"
	"github.com/Musiker15/tuplekit/internal/server"
	"github.com/Musiker15/tuplekit/internal/version"
	"github.com/Musiker15/tuplekit/web"
)

const usage = `Usage: tuplekit [command] [flags]

Commands:
  serve          Start the web server (default)
  doctor         Check configuration, key, database, audit log and identity provider
  rotate-key     Re-encrypt stored credentials with a new master key
  audit-verify   Check the hash chain of the audit log
  healthcheck    Exit 0 if the local server answers on /healthz
  version        Print version information

Flags:
  -config path  Configuration file (default %s, env TUPLEKIT_CONFIG)
`

func main() {
	os.Exit(run(os.Args[1:], os.Stdout, os.Stderr))
}

func run(args []string, stdout, stderr io.Writer) int {
	cmd := "serve"
	if len(args) > 0 && !strings.HasPrefix(args[0], "-") {
		cmd, args = args[0], args[1:]
	}
	fset := flag.NewFlagSet(cmd, flag.ContinueOnError)
	fset.SetOutput(stderr)
	fset.Usage = func() { _, _ = fmt.Fprintf(stderr, usage, config.DefaultPath) }
	defaultPath := config.DefaultPath
	if env := os.Getenv("TUPLEKIT_CONFIG"); env != "" {
		defaultPath = env
	}
	cfgPath := fset.String("config", defaultPath, "configuration file")
	newKey := fset.String("new-key", "", "rotate-key: file for the new master key (created if missing)")
	if err := fset.Parse(args); err != nil {
		return 2
	}

	switch cmd {
	case "version":
		_, _ = fmt.Fprintln(stdout, version.String())
		return 0
	case "help", "-h", "--help":
		fset.Usage()
		return 0
	}

	cfg, err := config.Load(*cfgPath)
	if err != nil {
		_, _ = fmt.Fprintln(stderr, "tuplekit:", err)
		return 1
	}
	log := newLogger(stderr, cfg.LogLevel)

	switch cmd {
	case "serve":
		return serve(&cfg, log)
	case "healthcheck":
		return healthcheck(&cfg, stderr)
	case "doctor":
		return doctor(&cfg, stdout)
	case "rotate-key":
		return rotateKey(&cfg, *newKey, stdout, stderr)
	case "audit-verify":
		return auditVerify(&cfg, stdout, stderr)
	default:
		_, _ = fmt.Fprintf(stderr, "tuplekit: unknown command %q\n", cmd)
		fset.Usage()
		return 2
	}
}

func newLogger(w io.Writer, level string) *slog.Logger {
	var l slog.Level
	_ = l.UnmarshalText([]byte(level))
	return slog.New(slog.NewTextHandler(w, &slog.HandlerOptions{Level: l}))
}

func serve(cfg *config.Config, log *slog.Logger) int {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	log.Info("starting", "version", version.Version, "commit", version.Commit)
	if !cfg.ListenIsLocal() {
		log.Warn("listening on a non-local address; put a reverse proxy in front and restrict access", "address", cfg.Listen)
	}
	svc, err := openServices(ctx, cfg, log)
	if err != nil {
		log.Error("startup failed", "error", err)
		return 1
	}
	defer svc.db.Close()
	go housekeeping(ctx, cfg, svc, log)
	go svc.api.RunBackupSchedules(ctx)
	go svc.pools.Run(ctx)
	files := web.Dist()
	if cfg.Dev.WebDir != "" {
		files = os.DirFS(cfg.Dev.WebDir)
	}
	if err := server.New(cfg, log, files, svc.api.Handler()).Run(ctx); err != nil {
		log.Error("server stopped", "error", err)
		return 1
	}
	return 0
}

// healthcheck lets the Docker image check itself without curl or a shell.
func healthcheck(cfg *config.Config, stderr io.Writer) int {
	client := &http.Client{Timeout: 3 * time.Second}
	target := "http://localhost"
	if sock, ok := strings.CutPrefix(cfg.Listen, "unix:"); ok {
		client.Transport = &http.Transport{DialContext: func(ctx context.Context, _, _ string) (net.Conn, error) {
			var d net.Dialer
			return d.DialContext(ctx, "unix", sock)
		}}
	} else {
		host, port, _ := net.SplitHostPort(cfg.Listen)
		if host == "" || host == "0.0.0.0" || host == "::" {
			host = "127.0.0.1"
		}
		target = "http://" + net.JoinHostPort(host, port)
	}
	target += cfg.BasePath() + "/healthz"
	req, err := http.NewRequestWithContext(context.Background(), http.MethodGet, target, http.NoBody) //nolint:gosec // local listen address from the configuration
	if err != nil {
		_, _ = fmt.Fprintln(stderr, "unhealthy:", err)
		return 1
	}
	resp, err := client.Do(req) //nolint:gosec // the target is the local listen address from the configuration
	if err != nil {
		_, _ = fmt.Fprintln(stderr, "unhealthy:", err)
		return 1
	}
	_ = resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		_, _ = fmt.Fprintln(stderr, "unhealthy: status", resp.StatusCode)
		return 1
	}
	return 0
}
