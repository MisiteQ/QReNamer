package main

import (
	"context"
	"embed"
	"fmt"
	"io/fs"
	"log"
	"net"
	"net/http"
	"os"
	"os/signal"
	"runtime/debug"
	"syscall"
	"time"

	"qrenamer/server/internal/api"
)

//go:embed all:web/dist
var staticFS embed.FS

func main() {
	dist, err := fs.Sub(staticFS, "web/dist")
	if err != nil {
		log.Fatalf("static dist missing: %v", err)
	}

	mux := http.NewServeMux()

	// API
	mux.HandleFunc("/api/health", api.Health)
	mux.HandleFunc("/api/scan", api.Scan)
	mux.HandleFunc("/api/preview", api.Preview)
	mux.HandleFunc("/api/execute", api.Execute)
	mux.HandleFunc("/api/presets", api.PresetsList)
	mux.HandleFunc("/api/preset/save", api.PresetSave)
	mux.HandleFunc("/api/preset/load", api.PresetLoad)
	mux.HandleFunc("/api/preset/delete", api.PresetDelete)
	mux.HandleFunc("/api/analyze", api.Analyze)
	mux.HandleFunc("/api/browse", api.Browse)
	mux.HandleFunc("/api/undo", api.UndoLast)
	mux.HandleFunc("/api/allowed-folders", func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodGet {
			api.AllowedFolders(w, r)
		} else {
			api.SaveAllowedFolders(w, r)
		}
	})

	// Static frontend (SPA fallback)
	mux.Handle("/", http.FileServer(http.FS(spaFS{dist})))

	// Always strip /app/QReNamer prefix if present (fnOS gateway forwards
	// full path with this prefix; direct socket access also works).
	// gatewayPrefix 路径大小写必须与 appname 完全一致，否则框架不自动注册。
	// 网关转发示例: GET /app/QReNamer/api/health -> 应用内部路径 /api/health
	var handler http.Handler = http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		const prefix = "/app/QReNamer"
		p := r.URL.Path
		if p == prefix {
			// /app/QReNamer -> /
			r.URL.Path = "/"
		} else if len(p) > len(prefix) && p[:len(prefix)] == prefix && p[len(prefix)] == '/' {
			// /app/QReNamer/xxx -> /xxx（确保是目录边界匹配）
			r.URL.Path = p[len(prefix):]
		}
		// 其余情况：直接以原始路径处理（可能是直连 socket 测试）
		mux.ServeHTTP(w, r)
	})

	// === Critical: panic recovery middleware ===
	// Without this, any panic in any handler kills the whole process.
	handler = withRecovery(handler)

	srv := &http.Server{
		Handler:           handler,
		ReadHeaderTimeout: 5 * time.Second,
		// Generous timeouts so big directories / slow disks don't kill the
		// connection, but we still prevent hung goroutines forever.
		ReadTimeout:  60 * time.Second,
		WriteTimeout: 120 * time.Second,
		IdleTimeout: 120 * time.Second,
	}

	// === fnOS gateway mode: listen on unix socket (preferred) ===
	sockPath := os.Getenv("QRENAMER_SOCK")
	if sockPath == "" {
		sockPath = "./qrenamer.sock"
	}

	// Clean up stale socket file before binding — otherwise bind fails with
	// "address already in use" and the process exits (log.Fatalf).
	// Also remove on graceful shutdown.
	if sockPath != "" {
		_ = os.Remove(sockPath)
	}

	// Channel to wait for shutdown signal.
	quit := make(chan os.Signal, 1)
	signal.Notify(quit, syscall.SIGINT, syscall.SIGTERM)

	// Start server in background.
	serveErr := make(chan error, 1)
	go func() {
		if sockPath != "" {
			l, err := net.Listen("unix", sockPath)
			if err != nil {
				serveErr <- fmt.Errorf("unix listen %s: %w", sockPath, err)
				return
			}
			// Make socket writable so fnOS gateway can connect.
			_ = os.Chmod(sockPath, 0o666)
			log.Printf("QReNamer listening on unix://%s", sockPath)
			if err := srv.Serve(l); err != nil && err != http.ErrServerClosed {
				serveErr <- fmt.Errorf("server error: %w", err)
				return
			}
			serveErr <- http.ErrServerClosed
		} else {
			host := getenv("QRENAMER_HOST", "127.0.0.1")
			port := getenv("QRENAMER_PORT", "8688")
			addr := host + ":" + port
			srv.Addr = addr
			log.Printf("QReNamer listening on http://%s", addr)
			if err := srv.ListenAndServe(); err != nil && err != http.ErrServerClosed {
				serveErr <- fmt.Errorf("server error: %w", err)
				return
			}
			serveErr <- http.ErrServerClosed
		}
	}()

	// Wait for either a fatal serve error or an OS shutdown signal.
	select {
	case err := <-serveErr:
		if err != nil && err != http.ErrServerClosed {
			log.Fatalf("fatal: %v", err)
		}
		log.Printf("server stopped normally")
	case sig := <-quit:
		log.Printf("received signal %v, shutting down...", sig)
	}

	// Graceful shutdown: give in-flight requests up to 10s to finish.
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	if err := srv.Shutdown(ctx); err != nil {
		log.Printf("graceful shutdown error: %v", err)
	}

	// Remove the unix socket file on exit so the next start doesn't fail.
	if sockPath != "" {
		_ = os.Remove(sockPath)
	}
	log.Printf("QReNamer stopped")
}

// withRecovery wraps an http.Handler with a panic recoverer. If a handler
// panics, we log the stack trace and return 500 instead of letting the
// process crash. This is the single most important stability fix: a single
// bad request must never take down the whole app.
func withRecovery(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		defer func() {
			if rec := recover(); rec != nil {
				log.Printf("PANIC in handler %s %s: %v\n%s", r.Method, r.URL.Path, rec, debug.Stack())
				// If headers were already written, we can't change the status.
				// Best effort: just log. Otherwise return 500 JSON.
				w.Header().Set("Content-Type", "application/json; charset=utf-8")
				w.WriteHeader(http.StatusInternalServerError)
				_, _ = w.Write([]byte(`{"ok":false,"error":"内部错误，请求已中止但服务仍在运行"}`))
			}
		}()
		next.ServeHTTP(w, r)
	})
}

func getenv(key, def string) string {
	if v := os.Getenv(key); v != "" {
		return v
	}
	return def
}

// spaFS serves embedded static files, falling back to index.html for unknown
// paths so the Vue SPA router can take over.
type spaFS struct {
	root fs.FS
}

func (s spaFS) Open(name string) (fs.File, error) {
	f, err := s.root.Open(name)
	if os.IsNotExist(err) {
		return s.root.Open("index.html")
	}
	return f, err
}
