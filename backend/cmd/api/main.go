// Comando api: inicia la API HTTP de reservas de cine.
//
//	api              inicia el servidor (migra la base de datos antes)
//	api healthcheck  termina con 0 si el servidor local está sano (lo usa Docker,
//	                 porque la imagen distroless no trae curl ni shell)
package main

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"os"
	"os/signal"
	"syscall"
	"time"

	"proyecto-cine/backend/internal/auth"
	"proyecto-cine/backend/internal/config"
	"proyecto-cine/backend/internal/httpapi"
	"proyecto-cine/backend/internal/service"
	"proyecto-cine/backend/internal/store/postgres"
)

// bcryptCost 12 tarda ~250 ms por hash: lento para atacantes, aceptable para usuarios.
const bcryptCost = 12

func main() {
	if len(os.Args) > 1 && os.Args[1] == "healthcheck" {
		os.Exit(healthcheck())
	}

	logger := slog.New(slog.NewJSONHandler(os.Stdout, nil))
	if err := run(logger); err != nil {
		logger.Error("api stopped", "err", err)
		os.Exit(1)
	}
}

func run(logger *slog.Logger) error {
	cfg, err := config.Load(os.Getenv)
	if err != nil {
		return err
	}

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	connectCtx, cancel := context.WithTimeout(ctx, 15*time.Second)
	defer cancel()
	pool, err := postgres.Connect(connectCtx, cfg.DatabaseURL)
	if err != nil {
		return err
	}
	defer pool.Close()

	if err := postgres.Migrate(ctx, pool); err != nil {
		return err
	}
	logger.Info("database ready")

	tokens := auth.NewTokens(cfg.JWTSecret, cfg.JWTTTL)

	srv := &http.Server{
		Addr: ":" + cfg.Port,
		Handler: httpapi.NewRouter(httpapi.Deps{
			DB:            pool,
			Logger:        logger,
			Auth:          service.NewAuthService(postgres.NewUserRepo(pool), tokens, bcryptCost),
			Tokens:        tokens,
			Catalog:       service.NewCatalogService(postgres.NewCatalogRepo(pool)),
			Reservations:  service.NewReservationService(postgres.NewReservationRepo(pool)),
			Admin:         service.NewAdminService(postgres.NewAdminRepo(pool)),
			AllowedOrigin: cfg.FrontendOrigin,
		}),
		ReadHeaderTimeout: 5 * time.Second,
		ReadTimeout:       10 * time.Second,
		WriteTimeout:      15 * time.Second,
		IdleTimeout:       60 * time.Second,
		MaxHeaderBytes:    1 << 20,
	}

	errCh := make(chan error, 1)
	go func() {
		logger.Info("listening", "addr", srv.Addr)
		if err := srv.ListenAndServe(); err != nil && !errors.Is(err, http.ErrServerClosed) {
			errCh <- err
		}
		close(errCh)
	}()

	select {
	case err := <-errCh:
		return err
	case <-ctx.Done():
	}

	logger.Info("shutting down")
	shutdownCtx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	return srv.Shutdown(shutdownCtx)
}

func healthcheck() int {
	port := os.Getenv("API_PORT")
	if port == "" {
		port = "8080"
	}
	client := http.Client{Timeout: 3 * time.Second}
	resp, err := client.Get("http://127.0.0.1:" + port + "/api/healthz")
	if err != nil {
		fmt.Fprintln(os.Stderr, "unhealthy:", err)
		return 1
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		fmt.Fprintln(os.Stderr, "unhealthy: status", resp.StatusCode)
		return 1
	}
	return 0
}
