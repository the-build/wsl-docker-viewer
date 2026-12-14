// Command wsl-docker-viewer serves a small web UI for a local Docker Engine:
// containers, logs, and the source repositories each container points at.
package main

import (
	"context"
	"embed"
	"errors"
	"flag"
	"fmt"
	"io/fs"
	"log"
	"net"
	"net/http"
	"os"
	"os/signal"
	"strings"
	"syscall"
	"time"
)

//go:embed web
var webFS embed.FS

var version = "dev"

func main() {
	addr := flag.String("addr", "127.0.0.1:8765", "listen address (host:port)")
	sock := flag.String("socket", defaultSocket(), "Docker Engine unix socket path")
	gitBin := flag.String("git", "git", "git executable used to read repository state")
	allow := flag.String("allow-host", "", "extra Host header names to accept, comma separated (e.g. a hostname when -addr is not loopback)")
	showVersion := flag.Bool("version", false, "print version and exit")
	flag.Parse()

	if *showVersion {
		fmt.Println(version)
		return
	}

	dk := NewDocker(*sock)
	app := &App{
		docker: dk,
		repos:  NewRepoProber(*gitBin),
	}

	sub, err := fs.Sub(webFS, "web")
	if err != nil {
		log.Fatal(err)
	}

	mux := http.NewServeMux()
	mux.Handle("/", http.FileServer(http.FS(sub)))
	mux.HandleFunc("/api/engine", app.handleEngine)
	mux.HandleFunc("/api/containers", app.handleContainers)
	mux.HandleFunc("/api/stats", app.handleStats)
	mux.HandleFunc("/api/containers/", app.handleContainer)

	guard, err := newHostGuard(*addr, *allow)
	if err != nil {
		log.Fatal(err)
	}

	srv := &http.Server{
		Addr:              *addr,
		Handler:           guard.wrap(securityHeaders(mux)),
		ReadHeaderTimeout: 10 * time.Second,
	}

	ln, err := net.Listen("tcp", *addr)
	if err != nil {
		log.Fatal(err)
	}
	log.Printf("wsl-docker-viewer %s listening on http://%s (docker socket %s)", version, ln.Addr(), *sock)
	if guard.open {
		log.Printf("warning: %s is not a loopback address; anyone who can reach it can start/stop containers", *addr)
	}

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	go func() {
		<-ctx.Done()
		sctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
		defer cancel()
		_ = srv.Shutdown(sctx)
	}()
	if err := srv.Serve(ln); err != nil && !errors.Is(err, http.ErrServerClosed) {
		log.Fatal(err)
	}
}

func defaultSocket() string {
	if h := os.Getenv("DOCKER_HOST"); strings.HasPrefix(h, "unix://") {
		return strings.TrimPrefix(h, "unix://")
	}
	return "/var/run/docker.sock"
}

// hostGuard rejects requests whose Host header is not one we serve, which
// blocks DNS-rebinding pages from talking to the loopback listener.
// Requests that change state must also carry a custom header, which a
// cross-origin page cannot send without a CORS preflight we never answer.
type hostGuard struct {
	open  bool // listening on a non-loopback address: skip the Host check
	hosts map[string]bool
}

func newHostGuard(addr, extra string) (*hostGuard, error) {
	host, _, err := net.SplitHostPort(addr)
	if err != nil {
		return nil, fmt.Errorf("bad -addr %q: %w", addr, err)
	}
	g := &hostGuard{hosts: map[string]bool{"localhost": true, "127.0.0.1": true, "::1": true}}
	if host != "" {
		g.hosts[strings.Trim(host, "[]")] = true
	}
	ip := net.ParseIP(strings.Trim(host, "[]"))
	if host == "" || (ip != nil && !ip.IsLoopback()) {
		g.open = true
	}
	for _, h := range strings.Split(extra, ",") {
		if h = strings.TrimSpace(h); h != "" {
			g.hosts[strings.ToLower(h)] = true
		}
	}
	return g, nil
}

func (g *hostGuard) wrap(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if !g.open {
			h := r.Host
			if hh, _, err := net.SplitHostPort(h); err == nil {
				h = hh
			}
			if !g.hosts[strings.ToLower(strings.Trim(h, "[]"))] {
				http.Error(w, "host not allowed", http.StatusForbidden)
				return
			}
		}
		if r.Method != http.MethodGet && r.Method != http.MethodHead {
			if r.Header.Get("X-WDV") != "1" {
				http.Error(w, "missing X-WDV header", http.StatusForbidden)
				return
			}
			if o := r.Header.Get("Origin"); o != "" && o != "http://"+r.Host {
				http.Error(w, "cross-origin request refused", http.StatusForbidden)
				return
			}
		}
		next.ServeHTTP(w, r)
	})
}

func securityHeaders(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		h := w.Header()
		h.Set("Content-Security-Policy", "default-src 'self'; script-src 'self' 'unsafe-inline'; style-src 'self' 'unsafe-inline'; img-src 'self' data:; connect-src 'self'; frame-ancestors 'none'; base-uri 'none'; form-action 'none'")
		h.Set("X-Content-Type-Options", "nosniff")
		h.Set("Referrer-Policy", "no-referrer")
		next.ServeHTTP(w, r)
	})
}
