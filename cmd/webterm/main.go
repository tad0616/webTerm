package main

import (
	"context"
	"errors"
	"log"
	"net/http"
	"os"
	"os/signal"
	"strings"
	"syscall"
	"time"

	"webterm/internal/api"
	"webterm/internal/auth"
	"webterm/internal/config"
	"webterm/internal/metrics"
	"webterm/internal/sftp"
	"webterm/internal/store"
	"webterm/web"
)

func main() {
	cfg, err := config.Load()
	if err != nil {
		log.Fatalf("載入設定失敗: %v", err)
	}

	st, err := store.Open(cfg.DBPath)
	if err != nil {
		log.Fatalf("開啟資料庫失敗: %v", err)
	}
	defer st.Close()

	// Periodically prune expired sessions.
	go func() {
		ticker := time.NewTicker(1 * time.Hour)
		defer ticker.Stop()
		for range ticker.C {
			_ = st.PruneExpiredSessions()
		}
	}()

	authMgr := auth.NewManager(cfg, st)
	sftpMgr := sftp.NewManager()
	defer sftpMgr.Close()
	apiServer := api.NewServer(cfg, st, authMgr, sftpMgr)

	// Metrics collector (第二期：即時監測). Set WEBTERM_METRICS_DISABLED=true to skip.
	metricsCollector := apiServer.Metrics()
	if strings.EqualFold(os.Getenv("WEBTERM_METRICS_DISABLED"), "true") {
		log.Println("[metrics] 已由 WEBTERM_METRICS_DISABLED 停用 collector")
	} else if err := metricsCollector.Init(); err != nil {
		log.Printf("[metrics] collector 初始化失敗，未啟動: %v", err)
	} else {
		metricsCollector.Start(context.Background())
		s := metricsCollector.Settings()
		log.Printf("[metrics] collector 已啟動（監測分組 %v、排除 %d 個位址、collector %s）",
			s.MonitoredGroups, len(s.ExcludedAddresses), metrics.CollectorVersion)
	}

	mux := http.NewServeMux()
	apiServer.RegisterRoutes(mux)
	staticHandler := web.Handler()
	registerDashboardPage(mux, cfg.DashboardEnabled, authMgr)
	mux.HandleFunc("/", func(w http.ResponseWriter, r *http.Request) {
		if apiServer.TryServeFallbackProxy(w, r) {
			return
		}
		staticHandler.ServeHTTP(w, r)
	})

	srv := &http.Server{
		Addr:              cfg.Addr,
		Handler:           securityHeaders(mux),
		ReadHeaderTimeout: 10 * time.Second,
	}

	go func() {
		log.Printf("WebTerm 啟動成功，請開啟瀏覽器存取 http://localhost%s (資料目錄: %s)", cfg.Addr, cfg.DataDir)
		if err := srv.ListenAndServe(); err != nil && !errors.Is(err, http.ErrServerClosed) {
			log.Fatalf("伺服器啟動失敗: %v", err)
		}
	}()

	sigCh := make(chan os.Signal, 1)
	signal.Notify(sigCh, os.Interrupt, syscall.SIGTERM)
	<-sigCh

	log.Println("正在關閉 WebTerm...")
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	_ = srv.Shutdown(ctx)
	metricsCollector.Stop()
}

// registerDashboardPage serves the optional mobile dashboard. Disabled (the
// default): /dashboard and its files return 404, as if the feature did not
// exist. Enabled: a session is required; without one the browser is sent to
// the login page and returns here after signing in.
func registerDashboardPage(mux *http.ServeMux, enabled bool, authMgr *auth.Manager) {
	notFound := func(w http.ResponseWriter, r *http.Request) { http.NotFound(w, r) }
	mux.HandleFunc("/dashboard.html", notFound) // only reachable through /dashboard
	if !enabled {
		mux.HandleFunc("/dashboard", notFound)
		mux.HandleFunc("/dashboard/", notFound)
		mux.HandleFunc("/dashboard.webmanifest", notFound)
		mux.HandleFunc("/api/dashboard/", notFound)
		mux.HandleFunc("/dashboard-icon-192.png", notFound)
		mux.HandleFunc("/dashboard-icon-512.png", notFound)
		mux.HandleFunc("/dashboard-icon-180.png", notFound)
		return
	}
	page := func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet && r.Method != http.MethodHead {
			http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
			return
		}
		if authMgr.AuthenticateRequest(r) == nil {
			http.Redirect(w, r, "/?next=/dashboard", http.StatusFound)
			return
		}
		b, err := web.ReadFile("dashboard.html")
		if err != nil {
			http.Error(w, "dashboard not built (run npm run build in web/)", http.StatusNotFound)
			return
		}
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		w.Header().Set("Cache-Control", "no-store")
		_, _ = w.Write(b)
	}
	mux.HandleFunc("/dashboard", page)
	mux.HandleFunc("/dashboard/", page)
}

func securityHeaders(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("X-Content-Type-Options", "nosniff")
		w.Header().Set("Referrer-Policy", "same-origin")
		next.ServeHTTP(w, r)
	})
}
