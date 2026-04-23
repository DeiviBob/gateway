// cmd/gateway/main.go
package main

import (
	"context"
	"net/http"
	"os"
	"os/signal"
	"syscall"
	"time"
	"log/slog"

	"github.com/go-chi/chi/v5"
	"github.com/redis/go-redis/v9"

	"github.com/deivi/gateway/internal/config"
	"github.com/deivi/gateway/internal/db"
	"github.com/deivi/gateway/internal/pipeline"
	"github.com/deivi/gateway/internal/registry"
	"github.com/deivi/gateway/internal/store"
	"github.com/deivi/gateway/internal/logger"
	"github.com/prometheus/client_golang/prometheus"
    "github.com/prometheus/client_golang/prometheus/promhttp"
    "github.com/deivi/gateway/internal/metrics"
	"github.com/prometheus/client_golang/prometheus/collectors"
	"github.com/deivi/gateway/internal/admin"
)

func main() {
	cfg := config.Load()
	log := logger.New()

	// Prometheus registry — use a custom one instead of the default
	// so we don't accidentally expose Go runtime metrics we don't want
	promReg := prometheus.NewRegistry()
	// Add Go runtime metrics (memory, GC, goroutines) — useful for debugging
	promReg.MustRegister(
		collectors.NewGoCollector(),
		collectors.NewProcessCollector(collectors.ProcessCollectorOpts{}),
	)
	m := metrics.New(promReg)

	pool, err := db.Connect(cfg.PostgresDSN)
	if err != nil {
		log.Error("postgres connection failed", slog.String("error", err.Error()))
		os.Exit(1)
	}
	defer pool.Close()

	// main.go — esto ya está así, no cambia
	if err := db.Migrate(pool); err != nil {
		log.Error("migrate failed", slog.String("error", err.Error()))
		os.Exit(1)
	}

	rdb := redis.NewClient(&redis.Options{
		Addr:     cfg.RedisAddr,
		Password: cfg.RedisPass,
	})
	if err := rdb.Ping(context.Background()).Err(); err != nil {
		log.Error("redis connection failed", slog.String("error", err.Error()))
	}
	defer rdb.Close()

	// --- In-memory route table ---
	table := store.NewRouteTable()

	// --- Registry (cold path) ---
	regSvc := registry.NewService(pool, table, log, m, rdb)  
	regHandler := registry.NewHandler(regSvc)

	// --- Graceful shutdown ---
	// Both servers run concurrently. On SIGTERM/SIGINT, drain in-flight requests
	// before exiting — critical in Kubernetes to avoid dropped connections.
	ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGTERM, syscall.SIGINT)
	defer stop()

	poller := registry.NewHealthPoller(regSvc, log, 30*time.Second)
	poller.Start(ctx)

	// Load existing routes from DB on startup
	if err := regSvc.LoadAll(context.Background()); err != nil {
		log.Error("load routes failed", slog.String("error", err.Error()))
		os.Exit(1)
	}

	providers := map[store.AuthType]pipeline.AuthProvider{
    store.AuthJWT: &pipeline.JWTProvider{
        Secret: []byte(cfg.JWTSecret),
    },
    store.AuthAPIKey: &pipeline.APIKeyProvider{
        DB: pool,
		Redis: rdb,
    },
    // store.AuthJWKS: &pipeline.JWKSProvider{...} ← futuro
    // store.AuthOAuth2: &pipeline.OAuth2Provider{...} ← futuro
}

	// --- Pipeline (hot path) ---
	// Order matters: match → limit → auth → filter → proxy
	cbRegistry := pipeline.NewCircuitBreakerRegistry()
	chain := pipeline.NewChain(
		pipeline.CORS(pipeline.CORSConfig{
			AllowedOrigins: cfg.CORSOrigins,
		}),
		pipeline.SizeLimit(cfg.MaxBodyBytes),
		pipeline.Logging(log, m),   
		pipeline.RouteMatch(table),
		pipeline.RateLimit(rdb),
		pipeline.Auth(providers), 
		pipeline.Filters(),
		pipeline.Proxy(cbRegistry, m),
	)

	// --- Hot path server (public, handles all traffic) ---
	proxyServer := &http.Server{
		Addr:         ":" + cfg.Port,
		Handler:      chain,
		ReadTimeout:  10 * time.Second,
		WriteTimeout: 60 * time.Second,
		IdleTimeout:  120 * time.Second,
	}

	// --- Admin server (internal, never expose publicly) ---
	adminRouter := chi.NewRouter()
	adminRouter.Use(admin.TokenAuth(cfg.AdminToken))
	adminRouter.Post("/gateway/register", regHandler.Register)
	adminRouter.Get("/gateway/routes", regHandler.ListRoutes)
	adminRouter.Delete("/gateway/services/{name}", regHandler.Deregister)
	adminRouter.Post("/gateway/services/{name}/deactivate", regHandler.Deactivate)
	adminRouter.Get("/healthz", func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusOK)
	})
	// Metrics endpoint — only on admin port, never expose publicly
	adminRouter.Handle("/metrics", promhttp.HandlerFor(promReg, promhttp.HandlerOpts{}))
	adminRouter.Post("/gateway/apikeys", regHandler.CreateAPIKey)
	adminRouter.Get("/gateway/apikeys", regHandler.ListAPIKeys)
	adminRouter.Delete("/gateway/apikeys/{id}", regHandler.RevokeAPIKey)
	adminRouter.Patch("/gateway/routes/{id}/weight", regHandler.UpdateWeight)
	adminRouter.Patch("/gateway/routes/{id}/rate-limit", regHandler.UpdateRateLimit)
	adminRouter.Put("/gateway/routes/{id}/upstreams", regHandler.UpdateUpstreams)

	adminServer := &http.Server{
		Addr:        ":9090",
    	Handler: http.MaxBytesHandler(adminRouter, cfg.MaxBodyBytes),
		ReadTimeout: 5 * time.Second,
	}

	go func() {
    log.Info("proxy server listening", slog.String("addr", ":"+cfg.Port))
		if err := proxyServer.ListenAndServe(); err != http.ErrServerClosed {
			log.Error("proxy server error", slog.String("error", err.Error()))
			os.Exit(1)
		}
	}()

	go func() {
		log.Info("admin server listening", slog.String("addr", ":9090"))
		if err := adminServer.ListenAndServe(); err != http.ErrServerClosed {
			log.Error("admin server error", slog.String("error", err.Error()))
			os.Exit(1)
		}
	}()

	<-ctx.Done()
	log.Info("shutting down...")

	shutdownCtx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()

	proxyServer.Shutdown(shutdownCtx)
	adminServer.Shutdown(shutdownCtx)

	log.Info("shutdown complete")
}
